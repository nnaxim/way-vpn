package core

import (
	"net"
	"strings"
)

// Российские ресурсы идут напрямую: банки, Госуслуги, Яндекс, VK и т.д.
// часто режут/ломают иностранные IP, а через туннель они только медленнее.
var DefaultDirectSuffixes = []string{
	"ru", "su", "xn--p1ai", // .ru .su .рф
	"yandex.net", "yandex.com", "yastatic.net",
	"vk.com", "vk-cdn.net", "userapi.com", "vkuser.net",
	"sberbank.com", "2gis.com",
}

type Router struct {
	mode     string
	suffixes []string
	cidrs    []*net.IPNet
}

func NewRouter(r Routing) *Router {
	rt := &Router{mode: r.Mode}
	for _, s := range r.DirectSuffixes {
		s = strings.ToLower(strings.Trim(strings.TrimSpace(s), "."))
		if s != "" {
			rt.suffixes = append(rt.suffixes, s)
		}
	}
	for _, c := range r.DirectCIDRs {
		if _, n, err := net.ParseCIDR(strings.TrimSpace(c)); err == nil {
			rt.cidrs = append(rt.cidrs, n)
		}
	}
	return rt
}

// Direct: true — идти мимо туннеля.
func (r *Router) Direct(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() {
			return true
		}
		if r.mode == "direct" {
			return true
		}
		for _, n := range r.cidrs {
			if n.Contains(ip) {
				return true
			}
		}
		return false
	}
	switch r.mode {
	case "direct":
		return true
	case "global":
		return host == "localhost"
	}
	if host == "localhost" {
		return true
	}
	for _, s := range r.suffixes {
		if host == s || strings.HasSuffix(host, "."+s) {
			return true
		}
	}
	return false
}
