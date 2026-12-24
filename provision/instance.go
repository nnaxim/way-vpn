package provision

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
)

var namePattern = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,48}$`)

func validName(name string) bool {
	return namePattern.MatchString(name) && name != "." && name != ".." && !strings.HasSuffix(name, ".")
}

func checkName(dir, name string) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if strings.EqualFold(entry.Name(), name+".json") {
			return errors.New("профиль с таким именем уже есть. Укажи другое имя")
		}
	}
	return nil
}

// The instance name is persisted in the profile so a local rename never
// changes which systemd service an upgrade is allowed to replace.
type service struct{ dir, bin, config, unit, name string }

func serviceFor(instance string) (service, error) {
	if !validName(instance) {
		return service{}, errors.New("некорректное имя службы Way")
	}
	dir := "/usr/local/lib/way/" + strings.ToLower(instance)
	name := "way-" + strings.ToLower(instance) + ".service"
	return service{dir, dir + "/way", dir + "/server.json", "/etc/systemd/system/" + name, name}, nil
}

func (s service) reserve() string {
	return "test ! -e /usr/lib/systemd/system/" + s.name + " && test ! -e /run/systemd/system/" + s.name + " && test ! -e " + s.unit + " && test ! -L " + s.unit + " && install -d -m 0755 /usr/local/lib/way && mkdir -m 0700 -- " + s.dir
}

func (s service) rollback() string {
	return "systemctl disable --now " + s.name + " >/dev/null 2>&1 || true; rm -f -- " + s.unit + " " + s.bin + " " + s.config + " " + s.dir + "/cert.pem " + s.dir + "/cert.pem.key; rmdir -- " + s.dir + " && systemctl daemon-reload"
}

// Check both live sockets and reservations of stopped instances. The caller
// holds the per-VPS provisioning lock until the instance is active.
const portsCommand = `set -e
test -r /proc/net/udp
set -- /proc/net/udp
if [ -r /proc/net/udp6 ]; then set -- "$@" /proc/net/udp6; fi
awk 'FNR > 1 { split($2, a, ":"); print "UDP=" a[2] }' "$@"
for f in /usr/local/lib/way/*/server.json; do
  [ -f "$f" ] || continue
  sed -n 's/.*"quic_listen":[[:space:]]*":\([0-9][0-9]*\)".*/WAY=\1/p' "$f"
done
echo WAY_PORTS_OK`

func selectPort(exec func(string) (string, error)) (string, error) {
	out, err := exec(portsCommand)
	if err != nil {
		return "", fmt.Errorf("проверка UDP на VPS: %w", err)
	}
	used := map[int]bool{}
	complete := false
	for _, line := range strings.Split(out, "\n") {
		key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		base := 10
		switch key {
		case "WAY_PORTS_OK":
			complete = true
			continue
		case "UDP":
			base = 16
		case "WAY":
		default:
			continue
		}
		n, err := strconv.ParseUint(value, base, 16)
		if err != nil {
			return "", errors.New("некорректный ответ при проверке UDP на VPS")
		}
		used[int(n)] = true
	}
	if !complete {
		return "", errors.New("не удалось проверить свободный UDP-порт на VPS")
	}
	if !used[443] {
		return "443", nil
	}
	for p := 31000; p <= 31999; p++ {
		if !used[p] {
			return strconv.Itoa(p), nil
		}
	}
	return "", errors.New("нет свободных UDP-портов для нового профиля Way")
}
