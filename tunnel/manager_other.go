//go:build !linux && !windows

package tunnel

import "errors"

type Manager struct{}

func New() *Manager { return &Manager{} }
func (m *Manager) Start(server, proxyAddr string, extraBypass ...string) error {
	return errors.New("TUN is not supported on this operating system")
}
func (m *Manager) Stop() error { return nil }

func (m *Manager) Done() <-chan error { return nil }
