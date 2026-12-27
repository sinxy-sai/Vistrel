package weburl

import (
	"net/netip"
	"testing"
)

func TestURLIdentity(t *testing.T) {
	base, err := Parse("HTTPS://Example.COM:443/a/b?utm_source=test#frag", nil)
	if err != nil || base.String() != "https://example.com/a/b" {
		t.Fatal(base, err)
	}
	for ref, want := range map[string]string{
		"../q?b=2&utm_campaign=demo&a=1#intro": "https://example.com/q?a=1&b=2",
		"/a%2Fb":                               "https://example.com/a%2Fb",
		"//WWW.Example.org":                    "https://www.example.org/",
		"https://例子.测试/":                       "https://xn--fsqu00a.xn--0zwm56d/",
	} {
		u, err := Parse(ref, base)
		if err != nil || u.String() != want {
			t.Errorf("%s: got %v, %v", ref, u, err)
		}
	}
}
func TestRejectNonPublic(t *testing.T) {
	for _, raw := range []string{"javascript:alert(1)", "data:text/html,x", "ftp://www.example.org", "file:///tmp/foo", "http://localhost", "http://127.0.0.1", "http://127.1/", "http://[::1]", "http://[::ffff:10.0.0.1]/", "https://example.com:8443", "https://name:pwd@example.com", "http://169.254.169.254/", "http://a.local"} {
		if _, err := Parse(raw, nil); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	for _, raw := range []string{"10.2.3.4", "192.168.1.1", "100.64.0.1", "0.0.0.0", "198.18.1.2", "224.0.0.2", "fc00::1", "fe80::1", "2001:db8::1", "64:ff9b::a00:1", "::ffff:127.0.0.1"} {
		if Public(netip.MustParseAddr(raw)) {
			t.Errorf("allowed %q", raw)
		}
	}
	for _, raw := range []string{"8.8.8.8", "2606:4700:4700::1111"} {
		if !Public(netip.MustParseAddr(raw)) {
			t.Errorf("denied %q", raw)
		}
	}
}
