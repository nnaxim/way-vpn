package provision

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"golang.org/x/crypto/ssh"
	"nox/core"
	"nox/protocol/v3"
)

// Do not parse a shell banner or SSH warning as a remote path.
// rand.Text uses only base32 characters, and mkdir fails on collisions.
func createUpgradeDir(exec func(string) (string, error)) (string, error) {
	work := "/usr/local/bin/.way-upgrade." + rand.Text()
	if _, err := exec("mkdir -m 700 -- " + work); err != nil {
		return "", fmt.Errorf("не удалось создать временную папку для обновления на VPS: %w", err)
	}
	return work, nil
}

// upgrade replaces the service executable only. Existing profiles keep their wire version.
func upgrade(c *ssh.Client, options Options, binary string, logf Logf) (_ *core.Profile, resultErr error) {
	if !regexp.MustCompile(`^[A-Za-z0-9._-]{1,48}$`).MatchString(options.UpgradeFrom) {
		return nil, errors.New("выбери действующий профиль для этого VPS")
	}
	dir, err := core.ProfilesDir()
	if err != nil {
		return nil, err
	}
	profile, err := core.LoadProfile(filepath.Join(dir, options.UpgradeFrom+".json"))
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(strings.Trim(profile.Server, "[]"), strings.Trim(options.Host, "[]")) {
		return nil, errors.New("адрес профиля должен совпадать с адресом VPS")
	}
	if options.Name == options.UpgradeFrom {
		return nil, errors.New("укажи новое имя для профиля Way")
	}
	if err := profile.Validate(); err != nil {
		return nil, err
	}
	output := filepath.Join(dir, options.Name+".json")
	if _, err := os.Stat(output); !errors.Is(err, os.ErrNotExist) {
		if err == nil {
			return nil, errors.New("профиль с новым именем уже есть")
		}
		return nil, err
	}
	if _, err := run(c, "mkdir /run/lock/nox-provision", nil); err != nil {
		return nil, errors.New("не удалось взять блокировку обновления на VPS")
	}
	defer run(c, "rmdir /run/lock/nox-provision", nil)
	if _, err := run(c, "test -x /usr/local/bin/nox && test -f /etc/nox/server.json && systemctl is-active --quiet nox && systemctl show -p ExecStart --value nox | grep -Fq 'path=/usr/local/bin/nox ;'", nil); err != nil {
		return nil, errors.New("не найдена работающая система NOX с ожидаемым путём /usr/local/bin/nox")
	}
	work, err := createUpgradeDir(func(cmd string) (string, error) { return run(c, cmd, nil) })
	if err != nil {
		return nil, err
	}

	switched := false
	complete := false
	defer func() {
		if switched && !complete {
			_, err := run(c, fmt.Sprintf("mv -f %s/previous /usr/local/bin/nox && systemctl restart nox && systemctl is-active --quiet nox", work), nil)
			if err != nil {
				resultErr = errors.Join(resultErr, fmt.Errorf("откат требует проверки, резервная папка %s: %w", work, err))
				return
			}
		}
		_, _ = run(c, fmt.Sprintf("rm -f %s/previous %s/next; rmdir %s", work, work, work), nil)
	}()

	logf("копирую новый серверный бинарник ...")
	file, err := os.Open(binary)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if _, err = run(c, fmt.Sprintf("cat > %s/next && chmod 0755 %s/next && cp -p /usr/local/bin/nox %s/previous", work, work, work), file); err != nil {
		return nil, err
	}
	switched = true
	if _, err = run(c, fmt.Sprintf("mv -f %s/next /usr/local/bin/nox && systemctl restart nox && systemctl is-active --quiet nox", work), nil); err != nil {
		return nil, err
	}
	profile.Name = options.Name
	profile.Version = v3.Profile32
	if err = core.NewEngine(profile).VerifyV3(); err != nil {
		return nil, fmt.Errorf("Way 3.2 не ответил, выполняется откат: %w", err)
	}
	if err = profile.Save(output); err != nil {
		return nil, err
	}
	complete = true
	return profile, nil
}
