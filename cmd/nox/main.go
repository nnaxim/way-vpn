package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"nox/core"
	"nox/daemon"
	"nox/provision"
	"nox/tunnel"
)

const usage = `nox — протокол для обхода блокировок

  Сервер (на VPS):
    nox server -config /etc/nox/server.json
    nox pin -cert /var/lib/nox/cert.pem

  С твоего ПК:
    nox provision -host IP [-user root] [-key ~/.ssh/id] [-pass X] [-name my]
                  [-domain d.com] [-bin bin/nox-linux] [-hop 20000-30000]
    nox test    -profile NAME|FILE|nox://...      проверка всех транспортов + выход в сеть
    nox client  -profile NAME|FILE|nox://... [-listen 127.0.0.1:1080]
    nox link    -profile NAME                      ссылка для импорта в приложение
    nox import  -link nox://... [-name N]
    nox daemon  [-listen 127.0.0.1:9090] [-proxy 127.0.0.1:1080]   API для UI`

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "ошибка:", err)
	os.Exit(1)
}

func resolve(arg string) *core.Profile {
	if strings.HasPrefix(arg, core.LinkPrefix) {
		p, err := core.ParseLink(arg)
		if err != nil {
			fatal(err)
		}
		return p
	}
	if _, err := os.Stat(arg); err == nil {
		p, err := core.LoadProfile(arg)
		if err != nil {
			fatal(err)
		}
		return p
	}
	dir, err := core.ProfilesDir()
	if err != nil {
		fatal(err)
	}
	p, err := core.LoadProfile(filepath.Join(dir, arg+".json"))
	if err != nil {
		fatal(err)
	}
	return p
}

func main() {
	if len(os.Args) < 2 {
		fmt.Println(usage)
		os.Exit(1)
	}
	args := os.Args[2:]
	switch os.Args[1] {
	case "server":
		fs := flag.NewFlagSet("server", flag.ExitOnError)
		cfgPath := fs.String("config", "/etc/nox/server.json", "server config")
		fs.Parse(args)
		cfg, err := core.LoadServerConfig(*cfgPath)
		if err != nil {
			fatal(err)
		}
		fatal(core.RunServer(cfg))

	case "pin":
		fs := flag.NewFlagSet("pin", flag.ExitOnError)
		cert := fs.String("cert", "/var/lib/nox/cert.pem", "cert path")
		fs.Parse(args)
		_, pin, err := core.LoadOrCreateCert(*cert)
		if err != nil {
			fatal(err)
		}
		fmt.Println(pin)

	case "ssh-fingerprint":
		fs := flag.NewFlagSet("ssh-fingerprint", flag.ExitOnError)
		host := fs.String("host", "", "SSH host")
		port := fs.Int("port", 22, "SSH port")
		fs.Parse(args)
		fingerprint, err := provision.ProbeHostKey(*host, *port)
		if err != nil {
			fatal(err)
		}
		fmt.Println(fingerprint)

	case "tun-helper":
		if len(args) == 0 {
			fatal(fmt.Errorf("missing tunnel endpoint"))
		}
		os.Setenv("PATH", "/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin")
		manager := tunnel.New()
		sig, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if err := manager.Start(args[0], "127.0.0.1:1080", args[1:]...); err != nil {
			fatal(err)
		}
		defer manager.Stop()
		fmt.Println("READY")
		closed := make(chan struct{})
		go func() { _, _ = io.Copy(io.Discard, os.Stdin); close(closed) }()
		select {
		case <-closed:
		case <-sig.Done():
		}

	case "provision":
		fs := flag.NewFlagSet("provision", flag.ExitOnError)
		o := provision.Options{}
		fs.StringVar(&o.Host, "host", "", "VPS IP")
		fs.IntVar(&o.Port, "port", 22, "ssh port")
		fs.StringVar(&o.User, "user", "root", "ssh user")
		fs.StringVar(&o.KeyFile, "key", "", "ssh private key")
		fs.StringVar(&o.Password, "pass", "", "ssh password")
		fs.StringVar(&o.Name, "name", "", "profile name")
		fs.StringVar(&o.Domain, "domain", "", "domain for wss transport (optional)")
		fs.StringVar(&o.Decoy, "decoy", "", "decoy site for wss")
		fs.StringVar(&o.Binary, "bin", "", "linux nox binary to upload")
		fs.StringVar(&o.Hop, "hop", "20000-30000", "UDP port-hopping range, empty to disable")
		fs.StringVar(&o.HostKeySHA256, "host-key", "", "verified SSH fingerprint")
		fs.StringVar(&o.UpgradeFrom, "upgrade-from", "", "existing profile for an in-place server upgrade")
		quiet := fs.Bool("desktop", false, "omit profile secrets and benchmark output")
		passwordStdin := fs.Bool("password-stdin", false, "read the SSH password from stdin after fingerprint verification")
		fs.Parse(args)
		verifiedInAdvance := o.HostKeySHA256 != ""
		if o.Host == "" {
			fatal(fmt.Errorf("need -host"))
		}
		if o.HostKeySHA256 == "" {
			fp, err := provision.ProbeHostKey(o.Host, o.Port)
			if err != nil {
				fatal(fmt.Errorf("SSH host key probe: %w", err))
			}
			fmt.Printf("SSH host key fingerprint: %s\n", fp)
			fmt.Print("Если это ожидаемый VPS, введи yes для продолжения: ")
			answer, _ := bufio.NewReader(os.Stdin).ReadString('\n')
			if strings.TrimSpace(answer) != "yes" {
				fatal(fmt.Errorf("SSH host key не подтверждён"))
			}
			o.HostKeySHA256 = fp
		}
		if *passwordStdin {
			if o.Password != "" || !verifiedInAdvance {
				fatal(fmt.Errorf("password-stdin requires an explicit verified host key and no -pass"))
			}
			password, err := io.ReadAll(io.LimitReader(os.Stdin, 4097))
			if err != nil || len(password) == 0 || len(password) > 4096 {
				fatal(fmt.Errorf("invalid SSH password input"))
			}
			o.Password = string(password)
		}
		o.FreshV3 = *quiet
		p, err := provision.Run(o, func(f string, a ...any) { fmt.Printf("• "+f+"\n", a...) })
		if err != nil {
			fatal(err)
		}
		if *quiet {
			return
		}
		fmt.Println("\nссылка для приложения:\n" + p.Link())
		fmt.Println("\nпроверяю с твоего ПК ...")
		runTest(p)

	case "test":
		fs := flag.NewFlagSet("test", flag.ExitOnError)
		prof := fs.String("profile", "", "profile name, file or link")
		fs.Parse(args)
		runTest(resolve(*prof))

	case "client":
		fs := flag.NewFlagSet("client", flag.ExitOnError)
		prof := fs.String("profile", "", "profile name, file or link")
		listen := fs.String("listen", "127.0.0.1:1080", "local SOCKS5+HTTP proxy")
		fs.Parse(args)
		e := core.NewEngine(resolve(*prof))
		if err := e.Start(*listen); err != nil {
			fatal(err)
		}
		log.Printf("прокси (SOCKS5 + HTTP) на %s, режим: %s", *listen, e.P.Routing.Mode)
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, os.Interrupt)
		tick := time.NewTicker(15 * time.Second)
		for {
			select {
			case <-sig:
				e.Stop()
				return
			case <-tick.C:
				s := e.Status()
				log.Printf("%s via=%s up=%dKB down=%dKB %s", s.State, s.Transport, s.Up>>10, s.Down>>10, s.Error)
			}
		}

	case "link":
		fs := flag.NewFlagSet("link", flag.ExitOnError)
		prof := fs.String("profile", "", "profile name or file")
		fs.Parse(args)
		fmt.Println(resolve(*prof).Link())

	case "import":
		fs := flag.NewFlagSet("import", flag.ExitOnError)
		link := fs.String("link", "", "nox:// link")
		name := fs.String("name", "", "override name")
		fs.Parse(args)
		p, err := core.ParseLink(*link)
		if err != nil {
			fatal(err)
		}
		if *name != "" {
			p.Name = *name
		}
		dir, _ := core.ProfilesDir()
		if err := p.Save(filepath.Join(dir, p.Name+".json")); err != nil {
			fatal(err)
		}
		fmt.Println("импортирован:", p.Name)

	case "desktop-api":
		token := os.Getenv("NOX_DESKTOP_TOKEN")
		if len(token) < 32 {
			fatal(fmt.Errorf("missing desktop token"))
		}
		dir, err := core.ProfilesDir()
		if err != nil {
			fatal(err)
		}
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			fatal(err)
		}
		fmt.Println(listener.Addr())
		fatal((&http.Server{Handler: daemon.New(dir, token, "127.0.0.1:1080").Handler(),
			ReadHeaderTimeout: 5 * time.Second}).Serve(listener))

	case "daemon":
		fs := flag.NewFlagSet("daemon", flag.ExitOnError)
		listen := fs.String("listen", "127.0.0.1:9090", "API address (держи на 127.0.0.1)")
		proxy := fs.String("proxy", "127.0.0.1:1080", "local proxy address")
		fs.Parse(args)
		dir, err := core.ProfilesDir()
		if err != nil {
			fatal(err)
		}
		tokFile := filepath.Join(filepath.Dir(dir), "daemon.token")
		tok, err := os.ReadFile(tokFile)
		if err != nil {
			b := make([]byte, 24)
			rand.Read(b)
			tok = []byte(hex.EncodeToString(b))
			os.MkdirAll(filepath.Dir(tokFile), 0700)
			os.WriteFile(tokFile, tok, 0600)
		}
		log.Printf("API на http://%s, токен в %s", *listen, tokFile)
		fatal(daemon.New(dir, strings.TrimSpace(string(tok)), *proxy).Serve(*listen))

	default:
		fmt.Println(usage)
		os.Exit(1)
	}
}

// runTest: 1) каждый транспорт отдельно (handshake/RTT/скорость), 2) реальный выход в интернет через прокси.
func runTest(p *core.Profile) {
	e := core.NewEngine(p)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	fmt.Printf("\n%-6s %-4s %10s %8s %10s %10s\n", "ТРАНСП", "OK", "HANDSHAKE", "RTT", "DOWN", "UP")
	anyOK := false
	for _, r := range e.TestTransports(ctx) {
		if r.OK {
			anyOK = true
			fmt.Printf("%-6s %-4s %8dms %6dms %7.1f Mb %7.1f Mb\n", r.Transport, "да", r.HandshakeMs, r.RTTMs, r.DownMbps, r.UpMbps)
		} else {
			fmt.Printf("%-6s %-4s %s\n", r.Transport, "нет", r.Error)
		}
	}
	if !anyOK {
		fmt.Println("\nни один транспорт не прошёл: проверь фаервол хостера (UDP 443 и диапазон, TCP 443/80) и сеть провайдера")
		os.Exit(2)
	}

	if err := e.Start("127.0.0.1:0"); err != nil {
		fatal(err)
	}
	defer e.Stop()
	proxy, _ := url.Parse("socks5://" + e.Status().Listen)
	hc := &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(proxy)}}
	for _, u := range []string{"https://www.cloudflare.com/cdn-cgi/trace", "https://ya.ru"} {
		t0 := time.Now()
		resp, err := hc.Get(u)
		if err != nil {
			fmt.Printf("GET %-45s ошибка: %v\n", u, err)
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		extra := ""
		for _, l := range strings.Split(string(body), "\n") {
			if strings.HasPrefix(l, "ip=") {
				extra = " выходной " + l
			}
		}
		fmt.Printf("GET %-45s %d за %dms%s\n", u, resp.StatusCode, time.Since(t0).Milliseconds(), extra)
	}
	fmt.Printf("\n(ya.ru идёт напрямую по правилам smart-режима, cloudflare — через туннель; server=%s)\n", p.Server)
}
