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
	"way/core"
	"way/protocol/v3"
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
	dir := options.OutDir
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
	target, err := serviceFor(profile.Instance)
	if err != nil {
		return nil, errors.New("в профиле нет идентификатора службы Way. Добавь отдельный профиль")
	}
	if _, err := run(c, "mkdir /run/lock/way-provision", nil); err != nil {
		return nil, errors.New("не удалось взять блокировку обновления на VPS")
	}
	defer run(c, "rmdir /run/lock/way-provision", nil)
	if _, err := run(c, "test -x "+target.bin+" && test -f "+target.config+" && systemctl is-active --quiet "+target.name+" && systemctl show -p ExecStart --value "+target.name+" | grep -Fq 'path="+target.bin+" ;'", nil); err != nil {
		return nil, errors.New("не найдена работающая служба этого профиля Way")
	}
	work, err := createUpgradeDir(func(cmd string) (string, error) { return run(c, cmd, nil) })
	if err != nil {
		return nil, err
	}

	switched := false
	complete := false
	defer func() {
		if switched && !complete {
			_, err := run(c, fmt.Sprintf("mv -f %s/previous %s && systemctl restart %s && systemctl is-active --quiet %s", work, target.bin, target.name, target.name), nil)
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
	if _, err = run(c, fmt.Sprintf("cat > %s/next && chmod 0755 %s/next && cp -p %s %s/previous", work, work, target.bin, work), file); err != nil {
		return nil, err
	}
	switched = true
	if _, err = run(c, fmt.Sprintf("mv -f %s/next %s && systemctl restart %s && systemctl is-active --quiet %s", work, target.bin, target.name, target.name), nil); err != nil {
		return nil, err
	}
	profile.Name = options.Name
	profile.Version = v3.Profile32
	if err = core.NewEngine(profile).VerifyV3(); err != nil {
		return nil, fmt.Errorf("Way 3.2 не ответил, выполняется откат: %w", err)
	}
	if err = profile.SaveNew(output); err != nil {
		return nil, err
	}
	complete = true
	return profile, nil
}
