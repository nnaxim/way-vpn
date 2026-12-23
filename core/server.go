package core

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"nox/protocol/v3"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"
	"github.com/quic-go/quic-go"
	"golang.org/x/crypto/acme"
	"golang.org/x/crypto/acme/autocert"
)

// ---------- сертификат (для QUIC, самоподписанный, клиент проверяет по пину) ----------

func LoadOrCreateCert(path string) (tls.Certificate, string, error) {
	if _, err := os.Stat(path); err != nil {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return tls.Certificate{}, "", err
		}
		priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return tls.Certificate{}, "", err
		}
		tpl := &x509.Certificate{
			SerialNumber: big.NewInt(time.Now().UnixNano()),
			Subject:      pkix.Name{CommonName: "nox"},
			NotBefore:    time.Now().Add(-time.Hour),
			NotAfter:     time.Now().AddDate(10, 0, 0),
			KeyUsage:     x509.KeyUsageDigitalSignature,
			ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		}
		der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &priv.PublicKey, priv)
		if err != nil {
			return tls.Certificate{}, "", err
		}
		kb, err := x509.MarshalECPrivateKey(priv)
		if err != nil {
			return tls.Certificate{}, "", err
		}
		if err := writePEM(path, "CERTIFICATE", der); err != nil {
			return tls.Certificate{}, "", err
		}
		if err := writePEM(path+".key", "EC PRIVATE KEY", kb); err != nil {
			return tls.Certificate{}, "", err
		}
	}
	cert, err := tls.LoadX509KeyPair(path, path+".key")
	if err != nil {
		return cert, "", err
	}
	h := sha256.Sum256(cert.Certificate[0])
	return cert, hex.EncodeToString(h[:]), nil
}

func writePEM(path, typ string, der []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	return pem.Encode(f, &pem.Block{Type: typ, Bytes: der})
}

// ---------- запуск ----------

func RunServer(cfg *ServerConfig) error {
	cert, pin, err := LoadOrCreateCert(cfg.CertPath)
	if err != nil {
		return err
	}
	log.Printf("quic cert pin: %s", pin)
	errc := make(chan error, 2)
	go func() { errc <- runQUIC(cfg, cert) }()
	if cfg.WSS != nil && cfg.WSS.Domain != "" {
		go func() { errc <- runWSS(cfg) }()
	}
	return <-errc
}

func runQUIC(cfg *ServerConfig, cert tls.Certificate) error {
	pc, err := net.ListenPacket("udp", cfg.QuicListen)
	if err != nil {
		return err
	}
	bigBuf(pc)
	tr := &quic.Transport{Conn: newObfs(pc, cfg.PSK)}
	ln, err := tr.Listen(&tls.Config{
		Certificates: []tls.Certificate{cert},
		NextProtos:   []string{"h3"},
		MinVersion:   tls.VersionTLS13,
	}, quicConfig())
	if err != nil {
		return err
	}
	log.Println("quic listening on", cfg.QuicListen)
	for {
		c, err := ln.Accept(context.Background())
		if err != nil {
			return err
		}
		go serveQUIC(c, cfg.PSK)
	}
}

func serveQUIC(c quic.Connection, psk string) {
	ctx, cancel := context.WithTimeout(c.Context(), 5*time.Second)
	defer cancel()
	st, err := c.AcceptStream(ctx)
	if err != nil {
		c.CloseWithError(0, "")
		return
	}
	got, err := readN(st, 32)
	want, err2 := authTag(c, psk)
	if err != nil || err2 != nil || subtle.ConstantTimeCompare(got, want) != 1 {
		c.CloseWithError(0, "") // зондам — тишина
		return
	}
	st.Write([]byte{1})
	st.Close()
	serveSession(&quicSession{c})
}

func wssPath(psk string) string {
	m := hmac.New(sha256.New, []byte(psk))
	m.Write([]byte("nox-wss-path"))
	return "/" + hex.EncodeToString(m.Sum(nil))[:32]
}

func runWSS(cfg *ServerConfig) error {
	w := cfg.WSS
	if w.Decoy == "" {
		w.Decoy = "https://www.debian.org"
	}
	if w.CacheDir == "" {
		w.CacheDir = "/var/lib/nox/acme"
	}
	u, err := url.Parse(w.Decoy)
	if err != nil {
		return err
	}
	rp := httputil.NewSingleHostReverseProxy(u)
	d := rp.Director
	rp.Director = func(r *http.Request) { d(r); r.Host = u.Host }

	secret := wssPath(cfg.PSK)
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(rw http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.URL.Path), []byte(secret)) == 1 {
			ws, err := websocket.Accept(rw, r, nil)
			if err != nil {
				return
			}
			ws.SetReadLimit(-1)
			conn := websocket.NetConn(context.Background(), ws, websocket.MessageBinary)
			ys, err := yamux.Server(conn, yamuxConfig())
			if err != nil {
				return
			}
			serveSession(&ySession{ys}) // блокируется до конца сессии
			return
		}
		rp.ServeHTTP(rw, r) // всем остальным — обычный сайт
	})

	m := &autocert.Manager{
		Prompt:     autocert.AcceptTOS,
		HostPolicy: autocert.HostWhitelist(w.Domain),
		Cache:      autocert.DirCache(w.CacheDir),
	}
	go http.ListenAndServe(":80", m.HTTPHandler(nil))
	tc := m.TLSConfig()
	tc.NextProtos = []string{"http/1.1", acme.ALPNProto} // без h2: нужен HTTP/1.1 Upgrade
	srv := &http.Server{
		Addr:              ":443",
		Handler:           mux,
		TLSConfig:         tc,
		TLSNextProto:      map[string]func(*http.Server, *tls.Conn, http.Handler){},
		ReadHeaderTimeout: 15 * time.Second,
	}
	log.Println("wss listening on :443 for", w.Domain)
	return srv.ListenAndServeTLS("", "")
}

// ---------- обработка потоков ----------

func serveSession(s Session) {
	defer s.Close()
	for {
		st, err := s.Accept()
		if err != nil {
			return
		}
		go handleStream(st)
	}
}

// Служебные адреса для встроенного теста (без сторонних сайтов).
const (
	addrSpeedDown = "nox.speed:0"
	addrSpeedUp   = "nox.up:0"
)

var errBlocked = errors.New("blocked address")

var safeDialer = &net.Dialer{
	Timeout: 10 * time.Second,
	// не даём ходить во внутренние сервисы самого VPS
	Control: func(network, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		if ip := net.ParseIP(host); ip != nil &&
			(ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsUnspecified()) {
			return errBlocked
		}
		return nil
	},
}

const v3Command = 3

func handleV3Open(st Stream) {
	frame, err := v3.ReadFrame(st)
	if err != nil || frame.StreamID != 1 || frame.Flags != 0 {
		return
	}
	if frame.Type == v3.FrameHello {
		if string(frame.Payload) == string(v3.Hello32()) {
			_ = v3.WriteFrame(st, v3.Frame{Type: v3.FrameHelloAck, StreamID: 1, Payload: v3.Hello32()})
			return
		}
		mask, ok := v3.ParseHello(frame.Payload)
		if ok {
			_ = v3.WriteFrame(st, v3.Frame{Type: v3.FrameHelloAck, StreamID: 1,
				Payload: v3.HelloPayload(mask & v3.Capabilities31)})
		}
		return
	}
	if frame.Type == v3.FramePing && len(frame.Payload) == 0 {
		_ = v3.WriteFrame(st, v3.Frame{Type: v3.FramePong, StreamID: 1})
		return
	}
	if frame.Type == v3.FrameUDPFlow && len(frame.Payload) > 0 && len(frame.Payload) <= 255 {
		dst, err := safeDialer.Dial("udp", string(frame.Payload))
		if err == nil {
			serveUDPFlow(st, dst)
		}
		return
	}
	if frame.Type != v3.FrameOpen || len(frame.Payload) == 0 || len(frame.Payload) > 255 {
		return
	}
	response := v3.Frame{Type: v3.FrameOpenResult, StreamID: 1, Payload: []byte{1}}
	dst, err := safeDialer.Dial("tcp", string(frame.Payload))
	if err != nil {
		_ = v3.WriteFrame(st, response)
		return
	}
	defer dst.Close()
	response.Payload[0] = 0
	if err := v3.WriteFrame(st, response); err != nil {
		return
	}
	Pipe(st, dst, nil)
}

func handleStream(st Stream) {
	defer st.Close()
	l, err := readN(st, 1)
	if err != nil {
		return
	}
	if l[0] == 0 {
		command, err := readN(st, 1)
		if err != nil {
			return
		}
		switch command[0] {
		case 2:
			handleUDPDatagram(st)
		case v3Command:
			handleV3Open(st)
		}
		return
	}
	ab, err := readN(st, int(l[0]))
	if err != nil {
		return
	}
	addr := string(ab)
	switch addr {
	case addrSpeedDown:
		st.Write([]byte{0})
		chunk := make([]byte, 64<<10)
		rand.Read(chunk)
		for i := 0; i < 256; i++ { // 16 МиБ
			if _, err := st.Write(chunk); err != nil {
				return
			}
		}
		st.CloseWrite()
		return
	case addrSpeedUp:
		st.Write([]byte{0})
		io.Copy(io.Discard, st)
		st.Write([]byte{0})
		st.CloseWrite()
		return
	}
	t, err := safeDialer.Dial("tcp", addr)
	if err != nil {
		st.Write([]byte{1})
		return
	}
	st.Write([]byte{0})
	Pipe(st, t, nil)
}

// handleUDPDatagram handles one framed UDP request. Wire format:
// 00 02 | address-length | host:port | payload-length(u16) | payload.
// Response: status(u8) | payload-length(u16) | payload.
func handleUDPDatagram(st Stream) {
	l, err := readN(st, 1)
	if err != nil || l[0] == 0 {
		return
	}
	addr, err := readN(st, int(l[0]))
	if err != nil {
		return
	}
	length, err := readN(st, 2)
	if err != nil {
		return
	}
	n := int(binary.BigEndian.Uint16(length))
	payload, err := readN(st, n)
	if err != nil {
		return
	}
	c, err := safeDialer.Dial("udp", string(addr))
	if err != nil {
		_, _ = st.Write([]byte{1})
		return
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(6 * time.Second))
	if _, err = c.Write(payload); err != nil {
		_, _ = st.Write([]byte{1})
		return
	}
	response := make([]byte, 65507)
	n, err = c.Read(response)
	if err != nil {
		_, _ = st.Write([]byte{1})
		return
	}
	if _, err = st.Write([]byte{0}); err != nil {
		return
	}
	var size [2]byte
	binary.BigEndian.PutUint16(size[:], uint16(n))
	if _, err = st.Write(size[:]); err != nil {
		return
	}
	_, _ = st.Write(response[:n])
}
