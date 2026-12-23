package provision

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"nox/core"
	"nox/protocol/v3"
)

type Options struct {
	FreshV3       bool
	UpgradeFrom   string
	Host          string
	Port          int
	User          string
	KeyFile       string
	Password      string
	HostKeySHA256 string // ожидаемый SSH fingerprint, полученный через ProbeHostKey

	Name   string // имя профиля
	Domain string // необязательно: включает wss-транспорт (нужна A-запись на VPS)
	Decoy  string // сайт-маскировка для wss
	Binary string // linux-бинарник nox для заливки на VPS
	Hop    string // диапазон port hopping, "20000-30000"; "" — выключить
	OutDir string // куда сохранить профиль
}

type Logf func(format string, a ...any)

func randHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// ProbeHostKey получает SSH fingerprint до установки. Пользователь должен
// явно подтвердить его в UI; пароль и приватный ключ для этого не нужны.
func ProbeHostKey(host string, port int) (string, error) {
	if port <= 0 || port > 65535 {
		return "", errors.New("некорректный SSH-порт")
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	conn, err := net.DialTimeout("tcp", addr, 10*time.Second)
	if err != nil {
		return "", err
	}
	defer conn.Close()

	var fingerprint string
	cfg := &ssh.ClientConfig{
		User: "nox-hostkey-probe",
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			fingerprint = ssh.FingerprintSHA256(key)
			return nil
		},
		Timeout: 10 * time.Second,
	}
	_, _, _, handshakeErr := ssh.NewClientConn(conn, addr, cfg)
	if fingerprint == "" {
		if handshakeErr != nil {
			return "", handshakeErr
		}
		return "", errors.New("SSH-сервер не предоставил host key")
	}
	return fingerprint, nil
}

func connect(o Options, logf Logf) (*ssh.Client, error) {
	var auth []ssh.AuthMethod
	if o.Password != "" {
		auth = append(auth, ssh.Password(o.Password))
	}
	keyFile := o.KeyFile
	if keyFile == "" && o.Password == "" {
		home, _ := os.UserHomeDir()
		for _, n := range []string{"id_ed25519", "id_rsa"} {
			if _, err := os.Stat(filepath.Join(home, ".ssh", n)); err == nil {
				keyFile = filepath.Join(home, ".ssh", n)
				break
			}
		}
	}
	if keyFile != "" {
		kb, err := os.ReadFile(keyFile)
		if err != nil {
			return nil, err
		}
		signer, err := ssh.ParsePrivateKey(kb)
		if err != nil {
			return nil, fmt.Errorf("ssh key %s: %w", keyFile, err)
		}
		auth = append(auth, ssh.PublicKeys(signer))
	}
	if len(auth) == 0 {
		return nil, errors.New("нет способа входа: укажи -key или -pass")
	}
	if strings.TrimSpace(o.HostKeySHA256) == "" {
		return nil, errors.New("SSH host key не подтверждён: сначала получи fingerprint через ProbeHostKey")
	}
	cfg := &ssh.ClientConfig{
		User: o.User,
		Auth: auth,
		HostKeyCallback: func(_ string, _ net.Addr, k ssh.PublicKey) error {
			got := ssh.FingerprintSHA256(k)
			logf("ssh host key %s", got)
			if got != o.HostKeySHA256 {
				return fmt.Errorf("SSH host key mismatch: ожидался %s, получен %s", o.HostKeySHA256, got)
			}
			return nil
		},
		Timeout: 15 * time.Second,
	}
	return ssh.Dial("tcp", net.JoinHostPort(o.Host, strconv.Itoa(o.Port)), cfg)
}

func run(c *ssh.Client, cmd string, stdin io.Reader) (string, error) {
	s, err := c.NewSession()
	if err != nil {
		return "", err
	}
	defer s.Close()
	if stdin != nil {
		s.Stdin = stdin
	}
	var out, stderr bytes.Buffer
	s.Stdout, s.Stderr = &out, &stderr
	err = s.Run(cmd)
	if err != nil {
		return out.String(), fmt.Errorf("%w\n%s", err, strings.TrimSpace(stderr.String()))
	}
	return out.String(), nil
}

func put(c *ssh.Client, path, content string, mode string) error {
	_, err := run(c, fmt.Sprintf("cat > %s && chmod %s %s", path, mode, path), strings.NewReader(content))
	return err
}

const unitTpl = `[Unit]
Description=nox
After=network-online.target

[Service]
%sExecStart=/usr/local/bin/nox server -config /etc/nox/server.json
Restart=always
LimitNOFILE=1048576

[Install]
WantedBy=multi-user.target
`

const sysctlConf = `net.core.rmem_max=26214400
net.core.wmem_max=26214400
net.core.default_qdisc=fq
net.ipv4.tcp_congestion_control=bbr
`

func validHopRange(spec string) bool {
	parts := strings.Split(spec, "-")
	if len(parts) > 2 {
		return false
	}
	lo, err := strconv.Atoi(parts[0])
	if err != nil || lo < 1 || lo > 65535 {
		return false
	}
	if len(parts) == 1 {
		return true
	}
	hi, err := strconv.Atoi(parts[1])
	return err == nil && hi >= lo && hi <= 65535
}

// Run настраивает VPS «под ключ» и возвращает готовый профиль для клиента/приложения.
func Run(o Options, logf Logf) (*core.Profile, error) {
	if o.Port == 0 {
		o.Port = 22
	}
	if o.User == "" {
		o.User = "root"
	}
	if o.Name == "" {
		o.Name = strings.NewReplacer(":", "-", "/", "-", " ", "-").Replace(o.Host)
	}
	if !regexp.MustCompile(`^[A-Za-z0-9._-]{1,48}$`).MatchString(o.Name) {
		return nil, errors.New("некорректное имя профиля")
	}
	if o.Hop != "" && !validHopRange(o.Hop) {
		return nil, errors.New("некорректный диапазон UDP-портов")
	}
	if o.Decoy == "" {
		o.Decoy = "https://www.debian.org"
	}
	bin := o.Binary
	if bin == "" {
		if runtime.GOOS == "linux" && runtime.GOARCH == "amd64" {
			bin, _ = os.Executable()
		} else {
			return nil, errors.New("укажи -bin с linux-бинарником (make build-linux)")
		}
	}

	logf("подключаюсь к %s@%s ...", o.User, o.Host)
	c, err := connect(o, logf)
	if err != nil {
		return nil, err
	}
	defer c.Close()

	arch, err := run(c, "uname -m", nil)
	if err != nil {
		return nil, err
	}
	if a := strings.TrimSpace(arch); a != "x86_64" {
		return nil, fmt.Errorf("сервер %s, сборка NOX рассчитана на Linux x86_64", a)
	}

	if o.UpgradeFrom != "" {
		return upgrade(c, o, bin, logf)
	}

	completed := false
	if o.FreshV3 {
		if _, err := run(c, "mkdir /run/lock/nox-provision", nil); err != nil {
			return nil, errors.New("не удалось взять блокировку установки NOX на VPS")
		}
		defer run(c, "rmdir /run/lock/nox-provision", nil)
		if _, err := run(c, "test ! -e /etc/nox && test ! -e /var/lib/nox && test ! -e /usr/local/bin/nox && test ! -e /usr/local/bin/nox.new && test ! -e /etc/systemd/system/nox.service", nil); err != nil {
			return nil, errors.New("на VPS уже есть файлы NOX. Используй другой сервер или отдельно обнови существующую установку")
		}
		defer func() {
			if !completed {
				_, rollbackErr := run(c, "systemctl disable --now nox >/dev/null 2>&1 || true; rm -f /etc/systemd/system/nox.service /usr/local/bin/nox /usr/local/bin/nox.new /etc/nox/server.json /var/lib/nox/cert.pem /var/lib/nox/cert.pem.key; rmdir /etc/nox /var/lib/nox 2>/dev/null || true; systemctl daemon-reload", nil)
				if rollbackErr != nil {
					logf("откат на VPS требует проверки: %v", rollbackErr)
				}
			}
		}()
	}
	logf("заливаю бинарник ...")
	f, err := os.Open(bin)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if _, err := run(c, "mkdir -p /etc/nox /var/lib/nox && cat > /usr/local/bin/nox.new && chmod 755 /usr/local/bin/nox.new && mv /usr/local/bin/nox.new /usr/local/bin/nox", f); err != nil {
		return nil, err
	}

	psk := randHex(16)
	sc := core.ServerConfig{PSK: psk, QuicListen: ":443", CertPath: "/var/lib/nox/cert.pem"}
	if o.Domain != "" {
		sc.WSS = &core.WSSConfig{Domain: o.Domain, Decoy: o.Decoy, CacheDir: "/var/lib/nox/acme"}
	}
	scb, _ := json.MarshalIndent(sc, "", "  ")
	if err := put(c, "/etc/nox/server.json", string(scb), "600"); err != nil {
		return nil, err
	}

	logf("sysctl (BBR, UDP-буферы), фаервол, systemd ...")
	if !o.FreshV3 {
		put(c, "/etc/sysctl.d/99-nox.conf", sysctlConf, "644")
		run(c, "sysctl --system >/dev/null 2>&1 || true", nil)
	}

	fw := "command -v ufw >/dev/null && ufw status | grep -q active && { ufw allow 443/udp"
	if o.Domain != "" {
		fw += "; ufw allow 443/tcp; ufw allow 80/tcp"
	}
	pre := ""
	if o.Hop != "" {
		ipt := strings.ReplaceAll(o.Hop, "-", ":")
		fw += "; ufw allow " + ipt + "/udp"
		rule := "-t nat -p udp --dport " + ipt + " -j REDIRECT --to-ports 443"
		pre = fmt.Sprintf("ExecStartPre=-/bin/sh -c 'iptables -t nat -C PREROUTING %s || iptables -t nat -A PREROUTING %s'\n",
			strings.TrimPrefix(rule, "-t nat "), strings.TrimPrefix(rule, "-t nat "))
	}
	fw += "; }; true"
	if !o.FreshV3 {
		run(c, fw, nil)
	}
	if err := put(c, "/etc/systemd/system/nox.service", fmt.Sprintf(unitTpl, pre), "644"); err != nil {
		return nil, err
	}

	pinOut, err := run(c, "/usr/local/bin/nox pin -cert /var/lib/nox/cert.pem", nil)
	if err != nil {
		return nil, err
	}
	lines := strings.Fields(strings.TrimSpace(pinOut))
	if len(lines) == 0 {
		return nil, fmt.Errorf("сервер не вернул certificate pin: %q", pinOut)
	}
	pin := lines[len(lines)-1]
	if len(pin) != 64 {
		return nil, fmt.Errorf("не удалось получить pin: %q", pinOut)
	}

	if _, err := run(c, "systemctl daemon-reload && systemctl enable nox >/dev/null 2>&1 && systemctl restart nox", nil); err != nil {
		return nil, err
	}
	time.Sleep(2 * time.Second)
	if st, _ := run(c, "systemctl is-active nox", nil); strings.TrimSpace(st) != "active" {
		logs, _ := run(c, "journalctl -u nox -n 30 --no-pager", nil)
		return nil, fmt.Errorf("сервис не запустился:\n%s", logs)
	}

	ports := "443"
	if o.Hop != "" {
		ports = o.Hop
	}
	p := &core.Profile{
		Name:   o.Name,
		Server: o.Host,
		PSK:    psk,
		Transports: []core.Transport{
			{Type: "quic", Ports: ports, Pin: pin},
		},
	}
	if o.Domain != "" {
		p.Transports = append(p.Transports, core.Transport{Type: "wss", Domain: o.Domain, Host: o.Host})
	}
	if o.FreshV3 {
		p.Version = v3.Profile32
		p.Routing.Mode = "global"
	}
	p.Normalize()

	dir := o.OutDir
	if dir == "" {
		if dir, err = core.ProfilesDir(); err != nil {
			return nil, err
		}
	}
	path := filepath.Join(dir, o.Name+".json")
	if err := p.Save(path); err != nil {
		return nil, err
	}
	if o.FreshV3 {
		run(c, fw, nil)
	}
	completed = true
	logf("профиль сохранён: %s", path)
	return p, nil
}
