package tunnel

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"
)

const windowsTunName = "Way"

type route struct {
	prefix netip.Prefix
	via    netip.Addr
	device winipcfg.LUID
	metric uint64
}

type Manager struct {
	mu        sync.Mutex
	cmd       *exec.Cmd
	job       windows.Handle
	done      chan error
	device    winipcfg.LUID
	routes    []route
	addresses []netip.Prefix
	dns       bool
}

func New() *Manager                   { return &Manager{} }
func (m *Manager) Done() <-chan error { return m.done }

// Take the snapshot before Wintun starts. A route via a local network or
// an existing host route must take precedence over a less specific gateway.
func activeRoutes() ([]route, error) {
	rows, err := winipcfg.GetIPForwardTable2(windows.AF_UNSPEC)
	if err != nil {
		return nil, err
	}
	var routes []route
	for _, row := range rows {
		iface, err := row.InterfaceLUID.IPInterface(row.NextHop.Family)
		if err != nil || !iface.Connected {
			continue
		}
		routes = append(routes, route{row.DestinationPrefix.Prefix(), row.NextHop.Addr(), row.InterfaceLUID, uint64(row.Metric) + uint64(iface.Metric)})
	}
	return routes, nil
}

func bestRoute(routes []route, ip netip.Addr) (route, bool) {
	var best route
	for _, r := range routes {
		if !r.prefix.Contains(ip) {
			continue
		}
		if r.prefix.Bits() > best.prefix.Bits() || (r.prefix.Bits() == best.prefix.Bits() && r.metric < best.metric) {
			best = r
		}
	}
	return best, best.prefix.IsValid()
}

func endpointRoutes(routes []route, endpoints []string) ([]route, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	seen := map[netip.Addr]bool{}
	var bypass []route
	for _, endpoint := range endpoints {
		host := strings.TrimSpace(endpoint)
		if host == "" {
			continue
		}
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", strings.Trim(host, "[]"))
		if err != nil {
			return nil, fmt.Errorf("resolve %q: %w", host, err)
		}
		for _, ip := range ips {
			ip = ip.Unmap()
			r, ok := bestRoute(routes, ip)
			if seen[ip] || !ok {
				continue
			}
			seen[ip] = true
			// Existing, more specific routes already take precedence over /1.
			if r.prefix.Bits() > 1 {
				continue
			}
			r.prefix = netip.PrefixFrom(ip, ip.BitLen())
			bypass = append(bypass, r)
		}
	}
	if len(seen) == 0 {
		return nil, errors.New("no route to Way server")
	}
	return bypass, nil
}

func (m *Manager) add(r route) error {
	if err := r.device.AddRoute(r.prefix, r.via, 1); err != nil {
		return fmt.Errorf("route %s via %s: %w", r.prefix, r.via, err)
	}
	m.routes = append(m.routes, r)
	return nil
}

func (m *Manager) Start(server, proxyAddr string, extra ...string) (err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cmd != nil {
		return errors.New("TUN is already running")
	}
	if !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("Way TUN requires administrator privileges")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	dir := filepath.Join(filepath.Dir(exe), "runtime")
	if _, err = os.Stat(filepath.Join(dir, "wintun.dll")); err != nil {
		return err
	}
	if _, err = net.InterfaceByName(windowsTunName); err == nil {
		return errors.New("adapter Way already exists")
	}
	proxy, err := net.DialTimeout("tcp", proxyAddr, 2*time.Second)
	if err != nil {
		return err
	}
	proxy.Close()
	routes, err := activeRoutes()
	if err != nil {
		return err
	}
	ipv4, ipv6 := false, false
	for _, r := range routes {
		if r.prefix.Bits() == 1 {
			return fmt.Errorf("conflicting VPN route %s", r.prefix)
		}
		if r.prefix.Bits() != 0 {
			continue
		}
		if r.prefix.Addr().Is4() {
			ipv4 = true
		} else {
			ipv6 = true
		}
	}
	if !ipv4 {
		return errors.New("no IPv4 default route")
	}
	bypass, err := endpointRoutes(routes, append([]string{server}, extra...))
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			m.stopLocked()
		}
	}()
	for _, r := range bypass {
		if err = m.add(r); err != nil {
			return err
		}
	}
	if err = m.launch(dir, proxyAddr); err != nil {
		return err
	}

	timeout := time.NewTimer(15 * time.Second)
	defer timeout.Stop()
	for {
		adapter, findErr := net.InterfaceByName(windowsTunName)
		if findErr == nil && adapter.Flags&net.FlagUp != 0 {
			m.device, err = winipcfg.LUIDFromIndex(uint32(adapter.Index))
			if err != nil {
				return err
			}
			break
		}
		select {
		case exit := <-m.done:
			return fmt.Errorf("tun2socks exited during startup: %v", exit)
		case <-timeout.C:
			return errors.New("Wintun adapter did not appear")
		case <-time.After(100 * time.Millisecond):
		}
	}
	if err = m.configure(windows.AF_INET, "198.18.0.1/30"); err != nil {
		return fmt.Errorf("Wintun IPv4: %w", err)
	}
	if ipv6 {
		if err = m.configure(windows.AF_INET6, "fdfe:dcba:9876::1/126"); err != nil {
			return fmt.Errorf("Wintun IPv6: %w", err)
		}
	}
	if err = m.device.SetDNS(windows.AF_INET, []netip.Addr{netip.MustParseAddr("1.1.1.1"), netip.MustParseAddr("1.0.0.1")}, nil); err != nil {
		return fmt.Errorf("Wintun DNS: %w", err)
	}
	m.dns = true
	prefixes := []string{"0.0.0.0/1", "128.0.0.0/1"}
	if ipv6 {
		prefixes = append(prefixes, "::/1", "8000::/1")
	}
	for _, p := range prefixes {
		prefix := netip.MustParsePrefix(p)
		via := netip.IPv4Unspecified()
		if prefix.Addr().Is6() {
			via = netip.IPv6Unspecified()
		}
		if err = m.add(route{prefix: prefix, via: via, device: m.device}); err != nil {
			return err
		}
	}
	select {
	case exit := <-m.done:
		return fmt.Errorf("tun2socks stopped: %v", exit)
	default:
		return nil
	}
}

func (m *Manager) configure(family winipcfg.AddressFamily, address string) error {
	iface, err := m.device.IPInterface(family)
	if err != nil {
		return err
	}
	iface.UseAutomaticMetric = false
	iface.Metric = 1
	iface.DadTransmits = 0
	if err = iface.Set(); err != nil {
		return err
	}
	prefix := netip.MustParsePrefix(address)
	if err = m.device.AddIPAddress(prefix); err != nil {
		return err
	}
	m.addresses = append(m.addresses, prefix)
	return nil
}

func (m *Manager) launch(dir, proxy string) error {
	// Windows closes the job on helper failure, including a forced termination.
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return err
	}
	m.job = job
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		return err
	}
	cmd := exec.Command(filepath.Join(dir, "tun2socks.exe"), "--device", "tun://"+windowsTunName, "--proxy", "socks5://"+proxy, "--mtu", "1400", "--loglevel", "warn")
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err = cmd.Start(); err != nil {
		return err
	}
	m.cmd = cmd
	done := make(chan error, 1)
	m.done = done
	go func() { defer close(done); done <- cmd.Wait() }()
	process, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(process)
	return windows.AssignProcessToJobObject(job, process)
}

func (m *Manager) Stop() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stopLocked()
}

func (m *Manager) stopLocked() error {
	var failures []error
	check := func(err error) {
		if err != nil && !errors.Is(err, windows.ERROR_NOT_FOUND) {
			failures = append(failures, err)
		}
	}
	for i := len(m.routes) - 1; i >= 0; i-- {
		r := m.routes[i]
		check(r.device.DeleteRoute(r.prefix, r.via))
	}
	m.routes = nil
	if m.dns {
		check(m.device.FlushDNS(windows.AF_INET))
		m.dns = false
	}
	for _, prefix := range m.addresses {
		check(m.device.DeleteIPAddress(prefix))
	}
	m.addresses = nil
	if m.job != 0 {
		check(windows.CloseHandle(m.job))
		m.job = 0
	}
	if m.cmd != nil {
		_ = m.cmd.Process.Kill()
		<-m.done
		m.cmd = nil
	}
	m.device = 0
	return errors.Join(failures...)
}
