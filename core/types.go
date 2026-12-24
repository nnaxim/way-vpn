package core

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

const LinkPrefix = "way://"

// Transport — один способ добраться до сервера. Клиент пробует их по порядку.
type Transport struct {
	Type   string `json:"type"`             // "quic" | "wss"
	Ports  string `json:"ports,omitempty"`  // quic: "443" или диапазон "20000-30000" (port hopping)
	Pin    string `json:"pin,omitempty"`    // quic: sha256 (hex) сертификата сервера
	Domain string `json:"domain,omitempty"` // wss: домен с настоящим сертификатом
	Host   string `json:"host,omitempty"`   // необязательно: подключаться на этот IP/host
}

// Routing — «умная» маршрутизация: российские ресурсы идут напрямую.
type Routing struct {
	Mode           string   `json:"mode"` // smart (по умолчанию) | global | direct
	DirectSuffixes []string `json:"direct_suffixes,omitempty"`
	DirectCIDRs    []string `json:"direct_cidrs,omitempty"`
}

// Profile — то, что получает приложение: один JSON / одна ссылка way://...
type Profile struct {
	Instance   string      `json:"instance,omitempty"` // Stable server instance, independent of the local profile filename.
	Version    int         `json:"v"`
	Name       string      `json:"name"`
	Server     string      `json:"server"`
	PSK        string      `json:"psk"`
	Transports []Transport `json:"transports"`
	Routing    Routing     `json:"routing"`
}

type WSSConfig struct {
	Domain   string `json:"domain"`
	Decoy    string `json:"decoy"`
	CacheDir string `json:"cache_dir"`
}

type ServerConfig struct {
	PSK        string     `json:"psk"`
	QuicListen string     `json:"quic_listen"`
	CertPath   string     `json:"cert_path"`
	WSS        *WSSConfig `json:"wss,omitempty"`
}

func (p *Profile) Normalize() {
	if p.Version == 0 {
		p.Version = 1
	}
	if p.Routing.Mode == "" {
		p.Routing.Mode = "smart"
	}
	if p.Routing.Mode == "smart" && len(p.Routing.DirectSuffixes) == 0 {
		p.Routing.DirectSuffixes = append([]string{}, DefaultDirectSuffixes...)
	}
}

func (p *Profile) Validate() error {
	if p.Server == "" || p.PSK == "" {
		return errors.New("profile: server and psk required")
	}
	if len(p.Transports) == 0 {
		return errors.New("profile: no transports")
	}
	for _, t := range p.Transports {
		switch t.Type {
		case "quic":
			if len(t.Pin) != 64 {
				return errors.New("profile: quic transport needs 64-hex pin")
			}
		case "wss":
			if t.Domain == "" {
				return errors.New("profile: wss transport needs domain")
			}
		default:
			return errors.New("profile: unknown transport " + t.Type)
		}
	}
	return nil
}

func (p *Profile) Link() string {
	p.Normalize()
	b, _ := json.Marshal(p)
	return LinkPrefix + base64.RawURLEncoding.EncodeToString(b)
}

func ParseLink(s string) (*Profile, error) {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, LinkPrefix) {
		return nil, errors.New("not a way:// link")
	}
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(s, LinkPrefix))
	if err != nil {
		return nil, err
	}
	var p Profile
	if err := json.Unmarshal(b, &p); err != nil {
		return nil, err
	}
	p.Normalize()
	return &p, p.Validate()
}

func LoadProfile(path string) (*Profile, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var p Profile
	if err := json.Unmarshal(b, &p); err != nil {
		return nil, err
	}
	p.Normalize()
	return &p, p.Validate()
}

func (p *Profile) Save(path string) error {
	p.Normalize()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(p, "", "  ")
	return os.WriteFile(path, b, 0600)
}

// SaveNew never truncates an existing profile, even if a concurrent install
// created it after the name check.
func (p *Profile) SaveNew(path string) error {
	p.Normalize()
	if err := p.Validate(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if errors.Is(err, os.ErrExist) {
		return errors.New("профиль с таким именем уже есть. Укажи другое имя")
	}
	if err != nil {
		return err
	}
	_, writeErr := file.Write(data)
	if err = errors.Join(writeErr, file.Close()); err != nil {
		_ = os.Remove(path)
	}
	return err
}

func ProfilesDir() (string, error) {
	d, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "way", "profiles"), nil
}

func LoadServerConfig(path string) (*ServerConfig, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c ServerConfig
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, err
	}
	if c.PSK == "" {
		return nil, errors.New("server config: psk required")
	}
	if c.QuicListen == "" {
		c.QuicListen = ":443"
	}
	if c.CertPath == "" {
		c.CertPath = "/var/lib/way/cert.pem"
	}
	return &c, nil
}
