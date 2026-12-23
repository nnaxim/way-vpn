//go:build windows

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
	"time"
)

const (
	windowsTunName = "NOX"
	windowsTunIPv4 = "198.18.0.1"
	windowsTunIPv6 = "fdfe:dcba:9876::1"
)

type windowsRoute struct {
	prefix  string
	ifIndex string
	nextHop string
}

type Manager struct {
	mu         sync.Mutex
	cmd        *exec.Cmd
	helperDone chan error
	routes     []windowsRoute
	started    bool
	tunIfIndex string
	logFile    *os.File
	logPath    string
}

func New() *Manager { return &Manager{} }

func (m *Manager) Start(server, proxyAddr string, extraBypass ...string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.started || m.cmd != nil {
		return errors.New("TUN is already running")
	}
	admin, err := isWindowsAdmin()
	if err != nil {
		return fmt.Errorf("check administrator privileges: %w", err)
	}
	if !admin {
		return errors.New("TUN requires Administrator privileges; restart NOX and approve the Windows UAC prompt")
	}

	helper, err := findWindowsHelper()
	if err != nil {
		return err
	}
	if _, err = os.Stat(filepath.Join(filepath.Dir(helper), "wintun.dll")); err != nil {
		return fmt.Errorf("wintun.dll is missing next to tun2socks.exe; run scripts\\windows\\install-runtime.ps1")
	}

	ips, err := resolveWindowsEndpoints(append([]string{server}, extraBypass...))
	if err != nil {
		return err
	}
	physicalIf, gateway, err := defaultIPv4Route()
	if err != nil {
		return fmt.Errorf("find physical IPv4 default route: %w", err)
	}
	physicalIf6, gateway6, _ := defaultIPv6Route()

	// Pin every resolved NOX transport endpoint to the pre-tunnel gateway.
	for _, ip := range ips {
		prefix := ip.String() + "/32"
		ifIndex, nextHop := physicalIf, gateway
		if ip.To4() == nil {
			if physicalIf6 == "" {
				continue
			}
			prefix = ip.String() + "/128"
			ifIndex, nextHop = physicalIf6, gateway6
		}
		r := windowsRoute{prefix: prefix, ifIndex: ifIndex, nextHop: nextHop}
		if err := addWindowsRoute(r); err != nil {
			m.rollbackRoutesLocked()
			return fmt.Errorf("add NOX endpoint bypass route %s: %w", prefix, err)
		}
		m.routes = append(m.routes, r)
	}

	// Verify that the local SOCKS5 listener is actually accepting connections
	// before starting tun2socks. This catches startup-order and stale-client bugs.
	proxyConn, proxyErr := net.DialTimeout("tcp", proxyAddr, 2*time.Second)
	if proxyErr != nil {
		m.rollbackRoutesLocked()
		return fmt.Errorf("local SOCKS5 proxy %s is not accepting connections: %w", proxyAddr, proxyErr)
	}
	_ = proxyConn.Close()

	logFile, logErr := os.CreateTemp("", "nox-tun2socks-*.log")
	if logErr != nil {
		m.rollbackRoutesLocked()
		return fmt.Errorf("create tun2socks log: %w", logErr)
	}
	m.logFile, m.logPath = logFile, logFile.Name()

	m.cmd = exec.Command(helper,
		"--device", "tun://"+windowsTunName,
		"--proxy", "socks5://"+proxyAddr,
		"--mtu", "1400",
		"--loglevel", "debug",
	)
	m.cmd.Dir = filepath.Dir(helper)
	m.cmd.Stdout, m.cmd.Stderr = logFile, logFile
	if err := m.cmd.Start(); err != nil {
		m.cmd = nil
		_ = logFile.Close()
		_ = os.Remove(m.logPath)
		m.logFile, m.logPath = nil, ""
		m.rollbackRoutesLocked()
		return fmt.Errorf("start tun2socks: %w", err)
	}
	m.helperDone = make(chan error, 1)
	go func(cmd *exec.Cmd, done chan error) { done <- cmd.Wait() }(m.cmd, m.helperDone)

	// tun2socks creates the Wintun adapter asynchronously.
	for i := 0; i < 50; i++ {
		idx, findErr := windowsInterfaceIndex(windowsTunName)
		if findErr == nil {
			m.tunIfIndex = idx
			break
		}
		select {
		case helperErr := <-m.helperDone:
			m.cmd = nil
			logText := m.readHelperLogLocked()
			m.rollbackRoutesLocked()
			return fmt.Errorf("tun2socks exited before Wintun adapter appeared (exit: %v): %s", helperErr, logText)
		default:
		}
		time.Sleep(200 * time.Millisecond)
	}
	if m.tunIfIndex == "" {
		_ = m.stopHelperLocked()
		m.rollbackRoutesLocked()
		return errors.New("Wintun adapter was not created; check tun2socks.exe and wintun.dll")
	}

	if err := configureWindowsAdapter(m.tunIfIndex); err != nil {
		_ = m.stopHelperLocked()
		m.rollbackRoutesLocked()
		return fmt.Errorf("configure Wintun adapter: %w", err)
	}

	for _, prefix := range []string{"0.0.0.0/1", "128.0.0.0/1"} {
		r := windowsRoute{prefix: prefix, ifIndex: m.tunIfIndex, nextHop: "0.0.0.0"}
		if err := addWindowsRoute(r); err != nil {
			m.rollbackRoutesLocked()
			_ = m.stopHelperLocked()
			return fmt.Errorf("add tunnel route %s: %w", prefix, err)
		}
		m.routes = append(m.routes, r)
	}
	// Route IPv6 only when Windows has an active physical IPv6 default route.
	if hasIPv6DefaultRoute() {
		_ = powershell("New-NetIPAddress -InterfaceIndex " + m.tunIfIndex + " -IPAddress " + windowsTunIPv6 + " -PrefixLength 126 -ErrorAction Stop | Out-Null")
		for _, prefix := range []string{"::/1", "8000::/1"} {
			r := windowsRoute{prefix: prefix, ifIndex: m.tunIfIndex, nextHop: "::"}
			if err := addWindowsRoute(r); err != nil {
				m.rollbackRoutesLocked()
				_ = m.stopHelperLocked()
				return fmt.Errorf("add IPv6 tunnel route %s: %w", prefix, err)
			}
			m.routes = append(m.routes, r)
		}
	}
	m.started = true
	return nil
}

func (m *Manager) Stop() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	var stopErr error
	if m.cmd != nil {
		stopErr = m.stopHelperLocked()
	}
	m.rollbackRoutesLocked()
	if m.tunIfIndex != "" {
		_ = powershell("Set-DnsClientServerAddress -InterfaceIndex " + m.tunIfIndex + " -ResetServerAddresses -ErrorAction SilentlyContinue")
		_ = powershell("Get-NetIPAddress -InterfaceIndex " + m.tunIfIndex + " -ErrorAction SilentlyContinue | Remove-NetIPAddress -Confirm:$false -ErrorAction SilentlyContinue")
	}
	m.tunIfIndex = ""
	m.started = false
	return stopErr
}

func (m *Manager) stopHelperLocked() error {
	if m.cmd == nil {
		return nil
	}
	_ = m.cmd.Process.Kill()
	if m.helperDone != nil {
		select {
		case <-m.helperDone:
		case <-time.After(3 * time.Second):
		}
	}
	m.cmd, m.helperDone = nil, nil
	_ = m.readHelperLogLocked()
	return nil
}

func (m *Manager) readHelperLogLocked() string {
	if m.logFile == nil {
		return ""
	}
	_ = m.logFile.Sync()
	data, _ := os.ReadFile(m.logPath)
	_ = m.logFile.Close()
	_ = os.Remove(m.logPath)
	m.logFile, m.logPath = nil, ""
	return strings.TrimSpace(string(data))
}

func (m *Manager) rollbackRoutesLocked() {
	for i := len(m.routes) - 1; i >= 0; i-- {
		_ = deleteWindowsRoute(m.routes[i])
	}
	m.routes = nil
}

func isWindowsAdmin() (bool, error) {
	script := "$principal = [Security.Principal.WindowsPrincipal]::new([Security.Principal.WindowsIdentity]::GetCurrent()); if ($principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) { 'True' } else { 'False' }"
	out, err := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script).Output()
	if err != nil {
		return false, err
	}
	return strings.EqualFold(strings.TrimSpace(string(out)), "True"), nil
}

func findWindowsHelper() (string, error) {
	var candidates []string
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), "runtime", "tun2socks.exe"), filepath.Join(filepath.Dir(exe), "tun2socks.exe"))
	}
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		candidates = append(candidates, filepath.Join(local, "NOX", "runtime", "tun2socks.exe"))
	}
	for _, p := range candidates {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil
		}
	}
	return "", errors.New("tun2socks.exe is missing; install the NOX Windows runtime with scripts\\windows\\install-runtime.ps1")
}

func powershell(script string) error {
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", "$ErrorActionPreference='Stop'; "+script)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("PowerShell: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func powershellOutput(script string) (string, error) {
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "$ErrorActionPreference='Stop'; "+script)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("PowerShell: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

func defaultIPv4Route() (string, string, error) {
	out, err := powershellOutput(`Get-NetRoute -AddressFamily IPv4 -DestinationPrefix '0.0.0.0/0' | Where-Object {$_.NextHop -ne '0.0.0.0'} | Sort-Object RouteMetric | Select-Object -First 1 | ForEach-Object { "$($_.InterfaceIndex)|$($_.NextHop)" }`)
	if err != nil {
		return "", "", err
	}
	parts := strings.Split(out, "|")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", errors.New("no IPv4 default gateway found")
	}
	return parts[0], parts[1], nil
}

func defaultIPv6Route() (string, string, error) {
	out, err := powershellOutput(`Get-NetRoute -AddressFamily IPv6 -DestinationPrefix '::/0' | Sort-Object RouteMetric | Select-Object -First 1 | ForEach-Object { "$($_.InterfaceIndex)|$($_.NextHop)" }`)
	if err != nil {
		return "", "", err
	}
	parts := strings.Split(out, "|")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", errors.New("no IPv6 default route found")
	}
	return parts[0], parts[1], nil
}

func windowsInterfaceIndex(alias string) (string, error) {
	out, err := powershellOutput(`Get-NetAdapter -Name '` + strings.ReplaceAll(alias, "'", "''") + `' -ErrorAction Stop | Select-Object -ExpandProperty ifIndex`)
	if err != nil || out == "" {
		return "", errors.New("Wintun interface not found")
	}
	return out, nil
}

func configureWindowsAdapter(index string) error {
	if err := powershell("Set-NetIPInterface -InterfaceIndex " + index + " -AddressFamily IPv4 -Dhcp Disabled -ErrorAction Stop"); err != nil {
		return err
	}
	if err := powershell("New-NetIPAddress -InterfaceIndex " + index + " -IPAddress " + windowsTunIPv4 + " -PrefixLength 15 -ErrorAction Stop | Out-Null"); err != nil {
		return err
	}
	return powershell("Set-DnsClientServerAddress -InterfaceIndex " + index + " -ServerAddresses @('1.1.1.1','1.0.0.1') -ErrorAction Stop")
}

func addWindowsRoute(r windowsRoute) error {
	return powershell("New-NetRoute -DestinationPrefix '" + r.prefix + "' -InterfaceIndex " + r.ifIndex + " -NextHop '" + r.nextHop + "' -PolicyStore ActiveStore -RouteMetric 5 -ErrorAction Stop | Out-Null")
}
func deleteWindowsRoute(r windowsRoute) error {
	return powershell("Get-NetRoute -DestinationPrefix '" + r.prefix + "' -InterfaceIndex " + r.ifIndex + " -ErrorAction SilentlyContinue | Remove-NetRoute -Confirm:$false -ErrorAction SilentlyContinue")
}
func hasIPv6DefaultRoute() bool {
	out, err := powershellOutput(`(Get-NetRoute -AddressFamily IPv6 -DestinationPrefix '::/0' -ErrorAction SilentlyContinue | Measure-Object).Count`)
	return err == nil && out != "0" && out != ""
}

func resolveWindowsEndpoints(endpoints []string) ([]net.IP, error) {
	seen := map[string]bool{}
	var result []net.IP
	for _, endpoint := range endpoints {
		endpoint = strings.TrimSpace(endpoint)
		if endpoint == "" {
			continue
		}
		host, _, err := net.SplitHostPort(endpoint)
		if err != nil {
			host = strings.Trim(endpoint, "[]")
		}
		ips, err := net.LookupIP(host)
		if err != nil {
			if ip := net.ParseIP(host); ip != nil {
				ips = []net.IP{ip}
			} else {
				return nil, fmt.Errorf("resolve NOX endpoint %q: %w", host, err)
			}
		}
		for _, ip := range ips {
			key := ip.String()
			if !seen[key] {
				seen[key] = true
				result = append(result, ip)
			}
		}
	}
	if len(result) == 0 {
		return nil, errors.New("NOX profile has no resolvable endpoint")
	}
	return result, nil
}
