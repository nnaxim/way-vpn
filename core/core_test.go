package core

import "testing"

func TestLinkRoundTrip(t *testing.T) {
	p := &Profile{Name: "x", Server: "1.2.3.4", PSK: "abc",
		Transports: []Transport{{Type: "quic", Ports: "20000-30000", Pin: string(make([]byte, 0)) + "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"}}}
	q, err := ParseLink(p.Link())
	if err != nil || q.Server != "1.2.3.4" || q.Routing.Mode != "smart" || len(q.Routing.DirectSuffixes) == 0 {
		t.Fatalf("roundtrip failed: %v %+v", err, q)
	}
}

func TestRouter(t *testing.T) {
	r := NewRouter(Routing{Mode: "smart", DirectSuffixes: DefaultDirectSuffixes})
	for host, want := range map[string]bool{
		"ya.ru": true, "www.gosuslugi.ru": true, "sub.vk.com": true, "yandex.net": true,
		"google.com": false, "notru.com": false, "192.168.1.1": true, "8.8.8.8": false, "xn--p1ai": true,
	} {
		if got := r.Direct(host); got != want {
			t.Errorf("%s: got %v want %v", host, got, want)
		}
	}
	if NewRouter(Routing{Mode: "global"}).Direct("ya.ru") {
		t.Error("global must tunnel ya.ru")
	}
}
