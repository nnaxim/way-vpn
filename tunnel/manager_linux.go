//go:build linux

package tunnel

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	deviceName = "nox0"
	tunIPv4    = "198.18.0.1/15"
	tunIPv6    = "fdfe:dcba:9876::1/126"
)

type Manager struct {
	mu          sync.Mutex
	cmd         *exec.Cmd
	helperDone  chan error
	old4        []string
	old6        []string
	serverRoute []string
	started     bool
}

func New() *Manager { return &Manager{} }

// Start establishes a system-wide IPv4+IPv6 TUN route. The tun2socks helper
// uses the local NOX SOCKS5 endpoint; NOX itself carries TCP and UDP upstream.
func (m *Manager) Start(server, proxyAddr string, extraBypass ...string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.started {
		return errors.New("TUN is already running")
	}
	if os.Geteuid() != 0 {
		return errors.New("TUN requires root privileges; run NOX with sudo or configure CAP_NET_ADMIN")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	helper := filepath.Join(filepath.Dir(exe), "runtime", "tun2socks")
	if _, err = os.Stat(helper); os.IsNotExist(err) {
		helper, err = exec.LookPath("tun2socks")
	}
	if err != nil {
		return errors.New("tun2socks helper not found; install NOX TUN helper (see scripts/install-tun2socks-linux.sh)")
	}
	var ips []net.IP
	seen := make(map[string]bool)
	for _, endpoint := range append([]string{server}, extraBypass...) {
		if strings.TrimSpace(endpoint) == "" {
			continue
		}
		resolved, resolveErr := resolveServer(endpoint)
		if resolveErr != nil {
			return fmt.Errorf("resolve NOX endpoint %q: %w", endpoint, resolveErr)
		}
		for _, ip := range resolved {
			if !seen[ip.String()] {
				seen[ip.String()] = true
				ips = append(ips, ip)
			}
		}
	}
	if len(ips) == 0 {
		return errors.New("NOX profile has no resolvable endpoint")
	}

	m.old4, err = routeDefaults("-4")
	if err != nil || len(m.old4) == 0 {
		return errors.New("cannot determine IPv4 default route")
	}
	m.old6, _ = routeDefaults("-6")
	if routeInterface(m.old4[0]) == "" {
		return errors.New("cannot determine physical network interface")
	}

	if err = runIP("tuntap", "add", "dev", deviceName, "mode", "tun"); err != nil {
		return fmt.Errorf("create TUN device: %w", err)
	}
	cleanup := func() { _ = runIP("link", "delete", deviceName, "type", "tun") }
	if err = runIP("addr", "add", tunIPv4, "dev", deviceName); err != nil {
		cleanup()
		return err
	}
	if len(m.old6) > 0 {
		if err = runIP("-6", "addr", "add", tunIPv6, "dev", deviceName); err != nil {
			cleanup()
			return err
		}
	}
	if err = runIP("link", "set", "dev", deviceName, "mtu", "1400", "up"); err != nil {
		cleanup()
		return err
	}

	// Keep the NOX transport pinned to the original physical gateway. Without
	// these host routes the tunnel would recursively try to tunnel itself.
	for _, ip := range ips {
		if ip.To4() == nil && len(m.old6) == 0 {
			continue
		}
		family, route := "-4", m.old4[0]
		if ip.To4() == nil {
			family, route = "-6", m.old6[0]
		}
		args := []string{family, "route", "add", ip.String() + routeMask(ip)}
		if gw := routeGateway(route); gw != "" {
			args = append(args, "via", gw)
		}
		args = append(args, "dev", routeInterface(route))
		if err = runIP(args...); err != nil {
			cleanup()
			m.restoreRoutesLocked()
			return fmt.Errorf("add NOX server bypass route: %w", err)
		}
		m.serverRoute = append(m.serverRoute, ip.String()+routeMask(ip))
	}

	m.cmd = exec.Command(helper,
		"--device", "tun://"+deviceName,
		"--proxy", "socks5://"+proxyAddr,
		"--mtu", "1400",
		"--loglevel", "warn",
	)
	m.cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
	if err = m.cmd.Start(); err != nil {
		cleanup()
		m.restoreRoutesLocked()
		return fmt.Errorf("start tun2socks: %w", err)
	}
	m.helperDone = make(chan error, 1)
	go func(cmd *exec.Cmd, done chan error) { defer close(done); done <- cmd.Wait() }(m.cmd, m.helperDone)
	select {
	case helperErr := <-m.helperDone:
		cleanup()
		m.cmd = nil
		m.restoreRoutesLocked()
		return fmt.Errorf("tun2socks exited during startup: %v", helperErr)
	case <-time.After(500 * time.Millisecond):
	}

	prefixes := []string{"0.0.0.0/1", "128.0.0.0/1"}
	if len(m.old6) > 0 {
		prefixes = append(prefixes, "::/1", "8000::/1")
	}
	for _, prefix := range prefixes {
		if err = runIP("route", "add", prefix, "dev", deviceName); err != nil {
			_ = m.cmd.Process.Kill()
			cleanup()
			m.restoreRoutesLocked()
			return fmt.Errorf("add TUN route %s: %w", prefix, err)
		}
	}
	m.started = true
	return nil
}

func (m *Manager) Stop() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.started && m.cmd == nil {
		return nil
	}
	if m.cmd != nil && m.cmd.Process != nil {
		_ = m.cmd.Process.Kill()
		if m.helperDone != nil {
			select {
			case <-m.helperDone:
			case <-time.After(2 * time.Second):
			}
		}
		m.cmd = nil
		m.helperDone = nil
	}
	m.restoreRoutesLocked()
	_ = runIP("link", "delete", deviceName, "type", "tun")
	m.started = false
	return nil
}

func (m *Manager) restoreRoutesLocked() {
	// TUN prefixes disappear with the interface; physical defaults are never replaced.
	for _, route := range m.serverRoute {
		_ = runIP("route", "del", route)
	}
	m.serverRoute = nil
}

func routeDefaults(family string) ([]string, error) {
	out, err := exec.Command("ip", family, "route", "show", "default").Output()
	if err != nil {
		return nil, err
	}
	var routes []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if strings.HasPrefix(line, "default") {
			routes = append(routes, strings.TrimSpace(line))
		}
	}
	return routes, nil
}

func routeInterface(route string) string {
	f := strings.Fields(route)
	for i := 0; i+1 < len(f); i++ {
		if f[i] == "dev" {
			return f[i+1]
		}
	}
	return ""
}
func routeGateway(route string) string {
	f := strings.Fields(route)
	for i := 0; i+1 < len(f); i++ {
		if f[i] == "via" {
			return f[i+1]
		}
	}
	return ""
}
func routeMask(ip net.IP) string {
	if ip.To4() != nil {
		return "/32"
	}
	return "/128"
}
func resolveServer(server string) ([]net.IP, error) {
	host, _, err := net.SplitHostPort(server)
	if err != nil {
		host = server
	}
	if ip := net.ParseIP(strings.Trim(host, "[]")); ip != nil {
		return []net.IP{ip}, nil
	}
	return net.LookupIP(host)
}
func runIP(args ...string) error {
	cmd := exec.Command("ip", args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("ip %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (m *Manager) Done() <-chan error { return m.helperDone }
