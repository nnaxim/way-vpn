package provision

import (
	"errors"
	"regexp"
	"testing"
)

func TestUpgradeDirIgnoresSSHOutput(t *testing.T) {
	var cmd string
	create := func(command string) (string, error) {
		cmd = command
		return "Welcome\r\n/usr/local/bin/.way-upgrade.other\r\nwarning\n", nil
	}
	first, err := createUpgradeDir(create)
	if err != nil || !regexp.MustCompile(`^/usr/local/bin/\.way-upgrade\.[a-zA-Z2-7]{26,}$`).MatchString(first) || cmd != "mkdir -m 700 -- "+first {
		t.Fatal(first, cmd, err)
	}
	second, err := createUpgradeDir(create)
	if err != nil || first == second {
		t.Fatal("expected independent directories")
	}
}
func TestUpgradeDirFailure(t *testing.T) {
	denied := errors.New("permission denied")
	path, err := createUpgradeDir(func(string) (string, error) { return "/tmp/other", denied })
	if path != "" || !errors.Is(err, denied) {
		t.Fatal(path, err)
	}
}
