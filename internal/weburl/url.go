// Package weburl defines the shared identity and network policy for URLs.
package weburl

import (
	"errors"
	"net/netip"
	"net/url"
	"path"
	"strconv"
	"strings"

	"golang.org/x/net/idna"
)

var reserved = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("3fff::/20"),
}

func Public(a netip.Addr) bool {
	a = a.Unmap()
	if !a.IsGlobalUnicast() || a.IsPrivate() || a.Zone() != "" {
		return false
	}
	// Only allocated global IPv6 unicast space. Exclude transition mechanisms.
	if a.Is6() && a.As16()[0]&0xe0 != 0x20 {
		return false
	}
	for _, p := range reserved {
		if p.Contains(a) {
			return false
		}
	}
	return true
}

var errURL = errors.New("expected a public HTTP(S) URL on its default port")

// Parse resolves relative links without losing escaped reserved characters.
func Parse(raw string, base *url.URL) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 4096 || strings.Contains(raw, "\\") {
		return nil, errURL
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, errURL
	}
	if base != nil {
		u = base.ResolveReference(u)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.Opaque != "" {
		return nil, errURL
	}
	if p := u.Port(); p != "" && !(u.Scheme == "http" && p == "80" || u.Scheme == "https" && p == "443") {
		return nil, errURL
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if a, e := netip.ParseAddr(host); e == nil {
		if !Public(a) {
			return nil, errURL
		}
		host = a.Unmap().String()
		if a.Unmap().Is6() {
			host = "[" + host + "]"
		}
	} else {
		host, err = idna.Lookup.ToASCII(host)
		if err != nil || !strings.Contains(host, ".") || strings.Contains(host, "..") || strings.HasPrefix(host, ".") || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
			return nil, errURL
		}
		// Browsers can parse shortened, octal or hex hosts as IPv4 even
		// when netip.ParseAddr treats them as hostnames.
		tld := host[strings.LastIndexByte(host, '.')+1:]
		if _, err := strconv.ParseUint(tld, 0, 64); err == nil || strings.Trim(tld, "0123456789") == "" {
			return nil, errURL
		}
	}
	u.Host = host
	u.Fragment, u.RawFragment, u.ForceQuery = "", "", false
	if u.Path == "" {
		u.Path = "/"
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil || len(q) > 20 {
		return nil, errURL
	}
	for k := range q {
		key := strings.ToLower(k)
		if strings.HasPrefix(key, "utm_") || key == "gclid" || key == "fbclid" || key == "msclkid" {
			q.Del(k)
		}
	}
	u.RawQuery = q.Encode()
	if len(u.String()) > 4096 {
		return nil, errURL
	}
	return u, nil
}

func HTMLCandidate(u *url.URL) bool {
	switch strings.ToLower(path.Ext(u.Path)) {
	case ".css", ".js", ".mjs", ".json", ".xml", ".rss", ".atom", ".ico", ".svg", ".woff", ".woff2", ".ttf", ".png", ".jpg", ".jpeg", ".gif", ".webp", ".avif", ".mp4", ".mp3", ".webm", ".pdf", ".zip", ".gz", ".tar", ".exe", ".dmg", ".apk", ".docx", ".xlsx":
		return false
	}
	return true
}
