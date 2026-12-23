package core

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"nox/protocol/v3"
	"strconv"
	"time"
)

// Один локальный порт принимает и SOCKS5, и HTTP-прокси (CONNECT / обычный HTTP).

type peekConn struct {
	net.Conn
	r *bufio.Reader
}

func (p *peekConn) Read(b []byte) (int, error) { return p.r.Read(b) }
func (p *peekConn) CloseWrite() error {
	if c, ok := p.Conn.(interface{ CloseWrite() error }); ok {
		return c.CloseWrite()
	}
	return p.Conn.Close()
}

func (e *Engine) handleInbound(c net.Conn) {
	defer c.Close()
	br := bufio.NewReader(c)
	b, err := br.Peek(1)
	if err != nil {
		return
	}
	pc := &peekConn{c, br}
	if b[0] == 5 {
		e.socks5(pc)
	} else {
		e.httpProxy(pc)
	}
}

func (e *Engine) socks5(c *peekConn) {
	h, err := readN(c, 2)
	if err != nil || h[0] != 5 || h[1] == 0 {
		return
	}
	methods, err := readN(c, int(h[1]))
	if err != nil {
		return
	}
	noAuth := false
	for _, method := range methods {
		if method == 0 {
			noAuth = true
			break
		}
	}
	if !noAuth {
		_, _ = c.Write([]byte{5, 0xff})
		return
	}
	if _, err = c.Write([]byte{5, 0}); err != nil {
		return
	}

	r, err := readN(c, 4)
	if err != nil || r[0] != 5 || r[2] != 0 {
		return
	}
	host, port, err := readSOCKSAddress(c, r[3])
	if err != nil {
		return
	}
	switch r[1] {
	case 1: // CONNECT
		rc, err := e.DialTarget(host, port)
		if err != nil {
			_, _ = c.Write([]byte{5, 5, 0, 1, 0, 0, 0, 0, 0, 0})
			return
		}
		_, _ = c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
		Pipe(c, rc, &e.Stats)
	case 3: // UDP ASSOCIATE
		if err := e.socksUDPAssociate(c, host); err != nil {
			return
		}
	default:
		_, _ = c.Write([]byte{5, 7, 0, 1, 0, 0, 0, 0, 0, 0})
	}
}

func readSOCKSAddress(c net.Conn, atyp byte) (string, int, error) {
	var host string
	switch atyp {
	case 1:
		b, err := readN(c, 4)
		if err != nil {
			return "", 0, err
		}
		host = net.IP(b).String()
	case 3:
		l, err := readN(c, 1)
		if err != nil {
			return "", 0, err
		}
		b, err := readN(c, int(l[0]))
		if err != nil {
			return "", 0, err
		}
		host = string(b)
	case 4:
		b, err := readN(c, 16)
		if err != nil {
			return "", 0, err
		}
		host = net.IP(b).String()
	default:
		return "", 0, errors.New("unsupported SOCKS address type")
	}
	p, err := readN(c, 2)
	if err != nil {
		return "", 0, err
	}
	return host, int(binary.BigEndian.Uint16(p)), nil
}

func (e *Engine) socksUDPAssociate(control net.Conn, requestedHost string) error {
	local := "127.0.0.1:0"
	udp, err := net.ListenPacket("udp", local)
	if err != nil {
		_, _ = control.Write([]byte{5, 1, 0, 1, 0, 0, 0, 0, 0, 0})
		return err
	}
	defer udp.Close()
	addr := udp.LocalAddr().(*net.UDPAddr)
	reply := []byte{5, 0, 0, 1, 127, 0, 0, 1, 0, 0}
	binary.BigEndian.PutUint16(reply[8:], uint16(addr.Port))
	if _, err := control.Write(reply); err != nil {
		return err
	}

	clientIP := net.ParseIP(requestedHost)
	if clientIP == nil || clientIP.IsUnspecified() {
		if tcp, ok := control.RemoteAddr().(*net.TCPAddr); ok {
			clientIP = tcp.IP
		}
	}
	if clientIP == nil {
		clientIP = net.IPv4(127, 0, 0, 1)
	}
	controlDone := make(chan struct{})
	go func() { var b [1]byte; _, _ = control.Read(b[:]); close(controlDone); _ = udp.Close() }()
	buf := make([]byte, 65535)
	flows := newFlowTable()
	defer flows.close()
	sem := make(chan struct{}, 48)
	for {
		_ = udp.SetReadDeadline(time.Now().Add(1 * time.Second))
		n, source, readErr := udp.ReadFrom(buf)
		if readErr != nil {
			if ne, ok := readErr.(net.Error); ok && ne.Timeout() {
				select {
				case <-controlDone:
					return nil
				default:
					continue
				}
			}
			return readErr
		}
		sourceUDP, ok := source.(*net.UDPAddr)
		if !ok || (!sourceUDP.IP.Equal(clientIP) && !sourceUDP.IP.IsLoopback()) {
			continue
		}
		host, port, payload, parseErr := parseSOCKSUDP(buf[:n])
		if parseErr != nil {
			continue
		}
		if e.P.Version == v3.Profile32 && !e.router.Direct(host) {
			flows.send(e, udp, sourceUDP, host, port, payload)
			continue
		}
		sem <- struct{}{}
		go func(dst *net.UDPAddr, host string, port int, data []byte) {
			defer func() { <-sem }()
			response, exchangeErr := e.UDPExchange(host, port, data)
			if exchangeErr != nil {
				return
			}
			packet, encErr := makeSOCKSUDP(host, port, response)
			if encErr == nil {
				_, _ = udp.WriteTo(packet, dst)
			}
		}(sourceUDP, host, port, append([]byte(nil), payload...))
	}
}

func parseSOCKSUDP(packet []byte) (string, int, []byte, error) {
	if len(packet) < 4 || packet[0] != 0 || packet[1] != 0 || packet[2] != 0 {
		return "", 0, nil, errors.New("fragmented or invalid SOCKS UDP packet")
	}
	br := bytes.NewReader(packet[4:])
	var host string
	switch packet[3] {
	case 1:
		if br.Len() < 4 {
			return "", 0, nil, io.ErrUnexpectedEOF
		}
		b := make([]byte, 4)
		_, _ = io.ReadFull(br, b)
		host = net.IP(b).String()
	case 3:
		l, err := br.ReadByte()
		if err != nil || br.Len() < int(l) {
			return "", 0, nil, io.ErrUnexpectedEOF
		}
		b := make([]byte, int(l))
		_, _ = io.ReadFull(br, b)
		host = string(b)
	case 4:
		if br.Len() < 16 {
			return "", 0, nil, io.ErrUnexpectedEOF
		}
		b := make([]byte, 16)
		_, _ = io.ReadFull(br, b)
		host = net.IP(b).String()
	default:
		return "", 0, nil, errors.New("unsupported SOCKS UDP address type")
	}
	var p [2]byte
	if _, err := io.ReadFull(br, p[:]); err != nil {
		return "", 0, nil, err
	}
	payload := make([]byte, br.Len())
	_, _ = io.ReadFull(br, payload)
	return host, int(binary.BigEndian.Uint16(p[:])), payload, nil
}

func makeSOCKSUDP(host string, port int, payload []byte) ([]byte, error) {
	ip := net.ParseIP(host)
	out := []byte{0, 0, 0}
	if ip4 := ip.To4(); ip4 != nil {
		out = append(out, 1)
		out = append(out, ip4...)
	} else if ip6 := ip.To16(); ip6 != nil {
		out = append(out, 4)
		out = append(out, ip6...)
	} else {
		if len(host) > 255 {
			return nil, errors.New("UDP host too long")
		}
		out = append(out, 3, byte(len(host)))
		out = append(out, host...)
	}
	var p [2]byte
	binary.BigEndian.PutUint16(p[:], uint16(port))
	out = append(out, p[:]...)
	out = append(out, payload...)
	return out, nil
}

func (e *Engine) httpProxy(c *peekConn) {
	req, err := http.ReadRequest(c.r)
	if err != nil {
		return
	}
	if req.Method == http.MethodConnect {
		host, port := splitHostPort(req.Host, 443)
		rc, err := e.DialTarget(host, port)
		if err != nil {
			c.Write([]byte("HTTP/1.1 502 Bad Gateway\r\n\r\n"))
			return
		}
		c.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))
		Pipe(c, rc, &e.Stats)
		return
	}
	host, port := splitHostPort(req.URL.Host, 80)
	if host == "" {
		c.Write([]byte("HTTP/1.1 400 Bad Request\r\n\r\n"))
		return
	}
	rc, err := e.DialTarget(host, port)
	if err != nil {
		c.Write([]byte("HTTP/1.1 502 Bad Gateway\r\n\r\n"))
		return
	}
	req.Header.Del("Proxy-Connection")
	req.Header.Set("Connection", "close")
	if err := req.Write(rc); err != nil {
		rc.Close()
		return
	}
	Pipe(c, rc, &e.Stats)
}

func splitHostPort(hp string, def int) (string, int) {
	h, p, err := net.SplitHostPort(hp)
	if err != nil {
		return hp, def
	}
	n, err := strconv.Atoi(p)
	if err != nil {
		return h, def
	}
	return h, n
}
