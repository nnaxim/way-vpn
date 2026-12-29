package core

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	mrand "math/rand"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"way/protocol/v3"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"
	"github.com/quic-go/quic-go"
)

// DesktopProxyAddr lets the OS allocate a private loopback port per connection.
// The TUN helper must use the bound address returned in Status.Listen.
const DesktopProxyAddr = "127.0.0.1:0"

type Status struct {
	State     string `json:"state"` // stopped | connecting | connected | error
	Profile   string `json:"profile"`
	Transport string `json:"transport"`
	Listen    string `json:"listen"`
	Up        int64  `json:"up_bytes"`
	Down      int64  `json:"down_bytes"`
	Error     string `json:"error,omitempty"`
	Protocol  int    `json:"protocol,omitempty"`
	HelloRTT  int64  `json:"hello_rtt_ms,omitempty"`
}

type TestResult struct {
	Transport   string  `json:"transport"`
	OK          bool    `json:"ok"`
	HandshakeMs int64   `json:"handshake_ms"`
	RTTMs       int64   `json:"rtt_ms"`
	DownMbps    float64 `json:"down_mbps"`
	UpMbps      float64 `json:"up_mbps"`
	Error       string  `json:"error,omitempty"`
}

type Engine struct {
	P     *Profile
	Stats Stats

	router *Router

	dialMu  sync.Mutex // сериализует установку туннеля
	lastIdx int
	qtr     *quic.Transport

	mu       sync.Mutex // защищает поля ниже
	sess     Session
	active   string
	state    string
	lastErr  string
	listen   string
	ln       net.Listener
	helloRTT int64
}

var errRemoteDial = errors.New("server could not reach target")

func NewEngine(p *Profile) *Engine {
	p.Normalize()
	return &Engine{P: p, router: NewRouter(p.Routing), state: "stopped"}
}

// Start поднимает локальный прокси (SOCKS5 + HTTP на одном порту).
func (e *Engine) Start(listen string) error {
	l, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	e.mu.Lock()
	e.ln = l
	e.listen = l.Addr().String()
	e.state = "connecting"
	e.lastErr = ""
	e.mu.Unlock()

	// Do not report a started proxy until the remote tunnel session is ready.
	// The listener is already bound, but accepting traffic before the handshake
	// made the desktop start tun2socks against a proxy that could not yet route.
	if _, err := e.session(); err != nil {
		_ = l.Close()
		e.mu.Lock()
		e.ln = nil
		e.state = "error"
		e.lastErr = err.Error()
		e.mu.Unlock()
		return fmt.Errorf("establish VPN session: %w", err)
	}

	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go e.handleInbound(c)
		}
	}()
	return nil
}

func (e *Engine) Stop() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.ln != nil {
		e.ln.Close()
		e.ln = nil
	}
	if e.sess != nil {
		e.sess.Close()
		e.sess = nil
	}
	if e.qtr != nil {
		e.qtr.Close()
		e.qtr = nil
	}
	e.state = "stopped"
}

func (e *Engine) Status() Status {
	e.mu.Lock()
	defer e.mu.Unlock()
	return Status{
		State: e.state, Profile: e.P.Name, Transport: e.active, Listen: e.listen,
		Up: e.Stats.Up.Load(), Down: e.Stats.Down.Load(), Error: e.lastErr,
		Protocol: e.P.Version, HelloRTT: e.helloRTT,
	}
}

func (e *Engine) session() (Session, error) {
	e.mu.Lock()
	if s := e.sess; s != nil {
		select {
		case <-s.Done():
			e.sess = nil
		default:
			e.mu.Unlock()
			return s, nil
		}
	}
	e.mu.Unlock()

	e.dialMu.Lock()
	defer e.dialMu.Unlock()
	e.mu.Lock()
	if e.sess != nil { // кто-то уже переподключился
		s := e.sess
		e.mu.Unlock()
		return s, nil
	}
	e.state = "connecting"
	e.mu.Unlock()

	s, name, helloRTT, err := e.dialAny()

	e.mu.Lock()
	defer e.mu.Unlock()
	if err != nil {
		e.state, e.lastErr = "error", err.Error()
		return nil, err
	}
	e.sess, e.active, e.state, e.lastErr = s, name, "connected", ""
	e.helloRTT = helloRTT
	return s, nil
}

func (e *Engine) dropSession(s Session) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.sess == s {
		s.Close()
		e.sess = nil
	}
}

// dialAny пробует транспорты по очереди, начиная с последнего удачного.
func (e *Engine) dialAny() (Session, string, int64, error) {
	n := len(e.P.Transports)
	var errs []string
	if e.qtr == nil {
		tr, err := newQTransport(e.P.PSK)
		if err != nil {
			return nil, "", 0, err
		}
		e.qtr = tr
	}
	for i := 0; i < n; i++ {
		idx := (e.lastIdx + i) % n
		t := e.P.Transports[idx]
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		s, err := e.dialWith(ctx, t, e.qtr)
		cancel()
		var helloRTT int64
		if err == nil && (e.P.Version == v3.Profile31 || e.P.Version == v3.Profile32) {
			helloRTT, err = negotiate(s, e.P.Version)
			if err != nil {
				_ = s.Close()
			}
		}
		if err == nil {
			e.lastIdx = idx
			log.Printf("tunnel up via %s", t.Type)
			return s, t.Type, helloRTT, nil
		}
		errs = append(errs, t.Type+": "+err.Error())
	}
	return nil, "", 0, errors.New(strings.Join(errs, "; "))
}

func (e *Engine) dialWith(ctx context.Context, t Transport, qtr *quic.Transport) (Session, error) {
	switch t.Type {
	case "quic":
		return dialQUIC(ctx, qtr, e.P, t)
	case "wss":
		return dialWSS(ctx, e.P, t)
	}
	return nil, errors.New("unknown transport " + t.Type)
}

func newQTransport(psk string) (*quic.Transport, error) {
	pc, err := net.ListenPacket("udp", ":0")
	if err != nil {
		return nil, err
	}
	bigBuf(pc)
	return &quic.Transport{Conn: newObfs(pc, psk)}, nil
}

func pickPort(spec string) (int, error) {
	if spec == "" {
		return 443, nil
	}
	if a, b, ok := strings.Cut(spec, "-"); ok {
		lo, e1 := strconv.Atoi(a)
		hi, e2 := strconv.Atoi(b)
		if e1 != nil || e2 != nil || lo > hi {
			return 0, errors.New("bad port range")
		}
		return lo + mrand.Intn(hi-lo+1), nil // port hopping
	}
	return strconv.Atoi(spec)
}

func dialQUIC(ctx context.Context, tr *quic.Transport, p *Profile, t Transport) (Session, error) {
	pin, err := hex.DecodeString(t.Pin)
	if err != nil || len(pin) != 32 {
		return nil, errors.New("bad pin")
	}
	port, err := pickPort(t.Ports)
	if err != nil {
		return nil, err
	}
	host := t.Host
	if host == "" {
		host = p.Server
	}
	raddr, err := net.ResolveUDPAddr("udp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return nil, err
	}
	tc := &tls.Config{
		ServerName:         "way",
		InsecureSkipVerify: true, // реальная проверка — по пину ниже
		NextProtos:         []string{"h3"},
		MinVersion:         tls.VersionTLS13,
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			if len(raw) == 0 {
				return errors.New("server certificate missing")
			}
			h := sha256.Sum256(raw[0])
			if subtle.ConstantTimeCompare(h[:], pin) != 1 {
				return errors.New("cert pin mismatch")
			}
			return nil
		},
	}
	conn, err := tr.Dial(ctx, raddr, tc, quicConfig())
	if err != nil {
		return nil, err
	}
	st, err := conn.OpenStreamSync(ctx)
	if err != nil {
		conn.CloseWithError(1, "")
		return nil, err
	}
	tag, err := authTag(conn, p.PSK)
	if err != nil {
		conn.CloseWithError(1, "")
		return nil, err
	}
	if _, err := st.Write(tag); err != nil {
		conn.CloseWithError(1, "")
		return nil, err
	}
	ok, err := readN(st, 1)
	if err != nil || ok[0] != 1 {
		conn.CloseWithError(2, "auth")
		return nil, errors.New("auth failed")
	}
	return &quicSession{conn}, nil
}

func dialWSS(ctx context.Context, p *Profile, t Transport) (Session, error) {
	tr := &http.Transport{TLSNextProto: map[string]func(string, *tls.Conn) http.RoundTripper{}}
	if t.Host != "" { // подключаемся на IP, SNI/Host остаются доменом
		tr.DialContext = func(c context.Context, n, a string) (net.Conn, error) {
			_, port, _ := net.SplitHostPort(a)
			return (&net.Dialer{}).DialContext(c, n, net.JoinHostPort(t.Host, port))
		}
	}
	ws, _, err := websocket.Dial(ctx, "wss://"+t.Domain+wssPath(p.PSK),
		&websocket.DialOptions{HTTPClient: &http.Client{Transport: tr}})
	if err != nil {
		return nil, err
	}
	ws.SetReadLimit(-1)
	ys, err := yamux.Client(websocket.NetConn(context.Background(), ws, websocket.MessageBinary), yamuxConfig())
	if err != nil {
		return nil, err
	}
	return &ySession{ys}, nil
}

// ---------- открытие потока к цели ----------

func openOn(s Session, addr string) (Stream, error) {
	if len(addr) > 255 {
		return nil, errors.New("address too long")
	}
	st, err := s.Open()
	if err != nil {
		return nil, err
	}
	if _, err := st.Write(append([]byte{byte(len(addr))}, addr...)); err != nil {
		st.Close()
		return nil, err
	}
	b, err := readN(st, 1)
	if err != nil {
		st.Close()
		return nil, err
	}
	if b[0] != 0 {
		st.Close()
		return nil, errRemoteDial
	}
	return st, nil
}

// negotiate31 checks the peer's framing features once per authenticated session.
func negotiate(session Session, version int) (int64, error) {
	started := time.Now()
	deadline := time.AfterFunc(5*time.Second, func() { _ = session.Close() })
	defer deadline.Stop()
	stream, err := session.Open()
	if err != nil {
		return 0, err
	}
	defer stream.Close()
	if n, err := stream.Write([]byte{0, v3Command}); err != nil || n != 2 {
		if err != nil {
			return 0, err
		}
		return 0, io.ErrShortWrite
	}
	hello := v3.HelloPayload(v3.Capabilities31)
	if version == v3.Profile32 {
		hello = v3.Hello32()
	}
	request := v3.Frame{Type: v3.FrameHello, StreamID: 1, Payload: hello}
	if err := v3.WriteFrame(stream, request); err != nil {
		return 0, err
	}
	response, err := v3.ReadFrame(stream)
	if err != nil {
		return 0, fmt.Errorf("Way: сервер не подтвердил возможности: %w", err)
	}

	if response.Type != v3.FrameHelloAck || response.StreamID != 1 || response.Flags != 0 ||
		string(response.Payload) != string(hello) {
		return 0, errors.New("Way: несовместимые возможности сервера")
	}
	return max(1, time.Since(started).Milliseconds()), nil
}

// VerifyV3 checks the application framing over a newly authenticated transport.
func (e *Engine) VerifyV3() error {
	defer e.Stop()
	session, err := e.session()
	if err != nil {
		return err
	}
	// Closing the session bounds both stream creation and an unresponsive peer.
	deadline := time.AfterFunc(5*time.Second, func() { _ = session.Close() })
	defer deadline.Stop()
	stream, err := session.Open()
	if err != nil {
		return err
	}
	defer stream.Close()
	if n, err := stream.Write([]byte{0, v3Command}); err != nil || n != 2 {
		if err != nil {
			return err
		}
		return io.ErrShortWrite
	}
	if err := v3.WriteFrame(stream, v3.Frame{Type: v3.FramePing, StreamID: 1}); err != nil {
		return err
	}
	response, err := v3.ReadFrame(stream)
	if err != nil {
		return err
	}
	if response.Type != v3.FramePong || response.StreamID != 1 || response.Flags != 0 || len(response.Payload) != 0 {
		return errors.New("invalid Way v3 probe response")
	}
	return nil
}

// openV3 sends the v3 TCP open and result frames on a dedicated stream.
func openV3(s Session, addr string) (Stream, error) {
	if len(addr) == 0 || len(addr) > 255 {
		return nil, errors.New("invalid address length")
	}
	st, err := s.Open()
	if err != nil {
		return nil, err
	}
	fail := func(err error) (Stream, error) { st.Close(); return nil, err }
	if n, err := st.Write([]byte{0, v3Command}); err != nil || n != 2 {
		if err == nil {
			err = io.ErrShortWrite
		}
		return fail(err)
	}
	if err := v3.WriteFrame(st, v3.Frame{Type: v3.FrameOpen, StreamID: 1, Payload: []byte(addr)}); err != nil {
		return fail(err)
	}
	frame, err := v3.ReadFrame(st)
	if err != nil {
		return fail(err)
	}
	if frame.Type != v3.FrameOpenResult || frame.StreamID != 1 || frame.Flags != 0 || len(frame.Payload) != 1 {
		return fail(errors.New("invalid Way v3 open response"))
	}
	if frame.Payload[0] != 0 {
		return fail(errRemoteDial)
	}
	return st, nil
}

func (e *Engine) OpenRemote(addr string) (Stream, error) {
	var last error
	for try := 0; try < 2; try++ {
		s, err := e.session()
		if err != nil {
			return nil, err
		}
		open := openOn
		if e.P.Version == v3.Version || e.P.Version == v3.Profile31 || e.P.Version == v3.Profile32 {
			open = openV3
		}
		st, err := open(s, addr)
		if err == nil {
			return st, nil
		}
		if errors.Is(err, errRemoteDial) {
			return nil, err
		}
		last = err
		e.dropSession(s) // сессия мертва — переподключимся
	}
	return nil, last
}

// DialTarget — единая точка: роутинг решает, идти напрямую или через туннель.
func (e *Engine) DialTarget(host string, port int) (io.ReadWriteCloser, error) {
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	if e.router.Direct(host) {
		return net.DialTimeout("tcp", addr, 10*time.Second)
	}
	return e.OpenRemote(addr)
}

// ---------- встроенный тест транспортов ----------

func ms(d time.Duration) int64 { return d.Milliseconds() }

func mbps(n int64, d time.Duration) float64 {
	if d <= 0 {
		return 0
	}
	return float64(n) * 8 / d.Seconds() / 1e6
}

// TestTransports проверяет КАЖДЫЙ транспорт отдельно: что проходит из твоей сети.
func (e *Engine) TestTransports(ctx context.Context) []TestResult {
	qtr, err := newQTransport(e.P.PSK)
	if err != nil {
		return []TestResult{{Error: err.Error()}}
	}
	defer qtr.Close()
	var out []TestResult
	for _, t := range e.P.Transports {
		r := TestResult{Transport: t.Type}
		cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		t0 := time.Now()
		s, err := e.dialWith(cctx, t, qtr)
		cancel()
		if err != nil {
			r.Error = err.Error()
			out = append(out, r)
			continue
		}
		r.HandshakeMs = ms(time.Since(t0))
		measure(s, &r)
		s.Close()
		out = append(out, r)
	}
	return out
}

func measure(s Session, r *TestResult) {
	t0 := time.Now()
	st, err := openOn(s, addrSpeedDown)
	if err != nil {
		r.Error = "download: " + err.Error()
		return
	}
	r.RTTMs = ms(time.Since(t0))
	t1 := time.Now()
	n, _ := io.Copy(io.Discard, st)
	st.Close()
	r.DownMbps = mbps(n, time.Since(t1))

	st, err = openOn(s, addrSpeedUp)
	if err != nil {
		r.Error = "upload: " + err.Error()
		return
	}
	buf := make([]byte, 64<<10)
	t2 := time.Now()
	var sent int64
	for i := 0; i < 128; i++ { // 8 МиБ
		k, err := st.Write(buf)
		sent += int64(k)
		if err != nil {
			r.Error = "upload: " + err.Error()
			st.Close()
			return
		}
	}
	st.CloseWrite()
	readN(st, 1)
	r.UpMbps = mbps(sent, time.Since(t2))
	st.Close()
	r.OK = true
}
