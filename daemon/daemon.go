// Package daemon — локальный HTTP API для UI-приложения.
// Слушает только 127.0.0.1, все запросы требуют заголовок Authorization: Bearer <token>.
package daemon

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"way/core"
)

type Daemon struct {
	dir, token, proxy string
	mu                sync.Mutex
	eng               *core.Engine
	activeProfile     string
}

var nameRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

func New(profilesDir, token, proxyListen string) *Daemon {
	return &Daemon{dir: profilesDir, token: token, proxy: proxyListen}
}

func (d *Daemon) Serve(addr string) error {
	return (&http.Server{
		Addr:              addr,
		Handler:           d.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}).ListenAndServe()
}

func (d *Daemon) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/status", d.status)
	mux.HandleFunc("GET /v1/profiles", d.list)
	mux.HandleFunc("GET /v1/profiles/{name}/link", d.link)
	mux.HandleFunc("DELETE /v1/profiles/{name}", d.remove)
	mux.HandleFunc("POST /v1/connect", d.connect)
	mux.HandleFunc("POST /v1/disconnect", d.disconnect)
	mux.HandleFunc("POST /v1/test", d.test)
	return d.auth(mux)
}

func (d *Daemon) auth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if subtle.ConstantTimeCompare([]byte(got), []byte(d.token)) != 1 {
			writeJSON(w, 401, map[string]string{"error": "unauthorized"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]string{"error": err.Error()})
}

func (d *Daemon) path(name string) (string, error) {
	if !nameRe.MatchString(name) {
		return "", errors.New("bad profile name")
	}
	return filepath.Join(d.dir, name+".json"), nil
}

func (d *Daemon) load(name string) (*core.Profile, error) {
	p, err := d.path(name)
	if err != nil {
		return nil, err
	}
	return core.LoadProfile(p)
}

func (d *Daemon) status(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.eng == nil {
		writeJSON(w, 200, core.Status{State: "stopped"})
		return
	}
	writeJSON(w, 200, d.eng.Status())
}

func (d *Daemon) list(w http.ResponseWriter, r *http.Request) {
	type item struct {
		Name       string   `json:"name"`
		Server     string   `json:"server"`
		Country    string   `json:"country,omitempty"`
		Transports []string `json:"transports"`
		Mode       string   `json:"mode"`
		Version    int      `json:"version"`
		Endpoints  []string `json:"endpoints"`
		UDPPort    string   `json:"udpPort,omitempty"`
	}
	out := []item{}
	files, _ := os.ReadDir(d.dir)
	for _, f := range files {
		n := strings.TrimSuffix(f.Name(), ".json")
		if n == f.Name() {
			continue
		}
		p, err := d.load(n)
		if err != nil {
			continue
		}
		it := item{Name: n, Server: p.Server, Country: country(p.Server), Mode: p.Routing.Mode, Version: p.Version}
		for _, t := range p.Transports {
			it.Transports = append(it.Transports, t.Type)
			if t.Type == "quic" && it.UDPPort == "" {
				it.UDPPort = t.Ports
			}
			if t.Host != "" {
				it.Endpoints = append(it.Endpoints, t.Host)
			}
			if t.Type == "wss" && t.Host == "" && t.Domain != "" {
				it.Endpoints = append(it.Endpoints, t.Domain)
			}
		}
		out = append(out, it)
	}
	writeJSON(w, 200, out)
}

func (d *Daemon) link(w http.ResponseWriter, r *http.Request) {
	p, err := d.load(r.PathValue("name"))
	if err != nil {
		fail(w, 404, err)
		return
	}
	writeJSON(w, 200, map[string]string{"link": p.Link()})
}

func (d *Daemon) remove(w http.ResponseWriter, r *http.Request) {
	path, err := d.path(r.PathValue("name"))
	if err != nil {
		fail(w, 400, err)
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.eng != nil && d.activeProfile == r.PathValue("name") {
		fail(w, 409, errors.New("Сначала отключи этот профиль."))
		return
	}
	file, err := os.Lstat(path)
	if err != nil || !file.Mode().IsRegular() {
		fail(w, 404, errors.New("Файл профиля не найден."))
		return
	}
	if err := os.Remove(path); err != nil {
		fail(w, 404, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (d *Daemon) connect(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		fail(w, 400, err)
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	p, err := d.load(in.Name)
	if err != nil {
		fail(w, 404, err)
		return
	}
	if d.eng != nil {
		d.eng.Stop()
		d.eng = nil
	}
	eng := core.NewEngine(p)
	if err := eng.Start(d.proxy); err != nil {
		fail(w, 500, err)
		return
	}
	d.eng = eng
	d.activeProfile = in.Name
	writeJSON(w, 200, eng.Status())
}

func (d *Daemon) disconnect(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.eng != nil {
		d.eng.Stop()
		d.eng = nil
	}
	writeJSON(w, 200, core.Status{State: "stopped"})
}

func (d *Daemon) test(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	json.NewDecoder(r.Body).Decode(&in)
	p, err := d.load(in.Name)
	if err != nil {
		fail(w, 404, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	writeJSON(w, 200, core.NewEngine(p).TestTransports(ctx))
}
