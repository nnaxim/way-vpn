package core

import (
	"net"
	"strconv"
	"sync"
	"time"

	"way/protocol/v3"
)

const flowIdle = 45 * time.Second

func endFlow(st Stream) {
	if d, ok := st.(interface{ SetReadDeadline(time.Time) error }); ok {
		_ = d.SetReadDeadline(time.Now())
	}
	_ = st.Close()
}

// One connected UDP socket for both directions. Activity on either side
// refreshes the idle deadline, even for one-way streams.
func serveUDPFlow(st Stream, dst net.Conn) {
	defer dst.Close()
	touch := func() { _ = dst.SetReadDeadline(time.Now().Add(flowIdle)) }
	touch()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer dst.Close()
		buf := make([]byte, v3.MaxDatagram)
		for seq := uint32(0); ; seq++ {
			data, err := v3.ReadDatagram(st, seq, buf)
			if err != nil {
				return
			}
			touch()
			_ = dst.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if _, err = dst.Write(data); err != nil {
				return
			}
		}
	}()
	buf := make([]byte, v3.MaxDatagram)
	for seq := uint32(0); ; seq++ {
		n, err := dst.Read(buf)
		if err != nil {
			break
		}
		touch()
		if d, ok := st.(interface{ SetWriteDeadline(time.Time) error }); ok {
			_ = d.SetWriteDeadline(time.Now().Add(5 * time.Second))
		}
		if v3.WriteDatagram(st, seq, buf[:n]) != nil {
			break
		}
	}
	endFlow(st)
	<-done
}

type flowTable struct {
	sync.Mutex
	flows map[string]chan []byte
	done  chan struct{}
}

func newFlowTable() *flowTable {
	return &flowTable{flows: make(map[string]chan []byte), done: make(chan struct{})}
}
func (t *flowTable) close() { close(t.done) }

// One writer per (association, source, destination). Bounded queues drop
// excess UDP traffic instead of blocking unrelated destinations.
func (t *flowTable) send(e *Engine, udp net.PacketConn, source *net.UDPAddr, host string, port int, data []byte) {
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	if len(addr) > 255 || port < 1 || len(data) > v3.MaxDatagram {
		return
	}
	key := source.String() + "|" + addr
	t.Lock()
	defer t.Unlock()
	q := t.flows[key]
	if q == nil {
		if len(t.flows) >= 64 {
			return
		}
		q = make(chan []byte, 16)
		t.flows[key] = q
		go func() {
			defer func() { t.Lock(); delete(t.flows, key); t.Unlock() }()
			s, err := e.session()
			if err != nil {
				return
			}
			st, err := s.Open()
			if err != nil {
				return
			}
			defer st.Close()
			runFlow(st, addr, q, t.done, func(b []byte) error {
				packet, err := makeSOCKSUDP(host, port, b)
				if err != nil {
					return err
				}
				if _, err = udp.WriteTo(packet, source); err == nil {
					e.Stats.Down.Add(int64(len(b)))
				}
				return err
			}, func(n int) { e.Stats.Up.Add(int64(n)) })
		}()
	}
	select {
	case q <- append([]byte(nil), data...):
	default:
	}
}
func runFlow(st Stream, addr string, q <-chan []byte, stop <-chan struct{}, deliver func([]byte) error, sent func(int)) {
	deadline := func() {
		if d, ok := st.(interface{ SetWriteDeadline(time.Time) error }); ok {
			_ = d.SetWriteDeadline(time.Now().Add(5 * time.Second))
		}
	}
	deadline()
	if n, err := st.Write([]byte{0, v3Command}); err != nil || n != 2 {
		return
	}
	if v3.WriteFrame(st, v3.Frame{Type: v3.FrameUDPFlow, StreamID: 1, Payload: []byte(addr)}) != nil {
		return
	}
	done := make(chan struct{})
	idle := time.AfterFunc(flowIdle-5*time.Second, func() { endFlow(st) })
	defer idle.Stop()
	go func() {
		defer close(done)
		buf := make([]byte, v3.MaxDatagram)
		for seq := uint32(0); ; seq++ {
			b, err := v3.ReadDatagram(st, seq, buf)
			if err != nil || deliver(b) != nil {
				return
			}
			idle.Reset(flowIdle - 5*time.Second)
		}
	}()
	defer func() { endFlow(st); <-done }()
	for seq := uint32(0); ; seq++ {
		select {
		case <-done:
			return
		case <-stop:
			return
		case data := <-q:
			deadline()
			if v3.WriteDatagram(st, seq, data) != nil {
				return
			}
			idle.Reset(flowIdle - 5*time.Second)
			sent(len(data))
		}
	}
}
