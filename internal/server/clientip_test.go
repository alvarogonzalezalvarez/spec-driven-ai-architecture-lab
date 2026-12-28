package server

import (
	"net/netip"
	"testing"
)

func TestClientIP_02AC21_TheHeaderCountsOnlyFromATrustedPeer(t *testing.T) {
	proxy := netip.MustParsePrefix("172.20.0.0/16")
	for name, tc := range map[string]struct {
		remote, header string
		trusted        netip.Prefix
		want           string
	}{
		"trusted peer":         {"172.20.0.5:4000", "203.0.113.7", proxy, "203.0.113.7"},
		"trusted, IPv4-mapped": {"[::ffff:172.20.0.5]:4000", "203.0.113.7", proxy, "203.0.113.7"},
		"other peer":           {"198.51.100.1:4000", "203.0.113.7", proxy, "198.51.100.1"},
		"no trusted proxy":     {"172.20.0.5:4000", "203.0.113.7", netip.Prefix{}, "172.20.0.5"},
		"no header":            {"172.20.0.5:4000", "", proxy, "172.20.0.5"},
		"header is not an IP":  {"172.20.0.5:4000", "203.0.113.7, 10.0.0.1", proxy, "172.20.0.5"},
		"forwarded IPv6":       {"172.20.0.5:4000", "2001:db8:1:2:aaaa::1", proxy, "2001:db8:1:2::/64"},
		"same /64":             {"[2001:db8:1:2:bbbb::2]:4000", "", proxy, "2001:db8:1:2::/64"},
		"another /64":          {"[2001:db8:1:3::1]:4000", "", proxy, "2001:db8:1:3::/64"},
		"IPv6 with zone":       {"[fe80::1%eth0]:4000", "", proxy, "fe80::/64"},
		"unreadable peer":      {"pipe", "203.0.113.7", proxy, "unknown"},
	} {
		if got := clientOf(tc.remote, tc.header, tc.trusted); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}
