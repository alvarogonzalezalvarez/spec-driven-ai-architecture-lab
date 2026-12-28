package server

import (
	"net/http"
	"net/netip"

	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/auth"
)

// connectingIP is the header in which Cloudflare names the client.
const connectingIP = "CF-Connecting-IP"

// identifyClient records on the request who the send limits count it against.
func identifyClient(trusted netip.Prefix, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := auth.WithClient(r.Context(), clientOf(r.RemoteAddr, r.Header.Get(connectingIP), trusted))
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// clientOf is the address of the peer, or the one forwarded if the peer is a
// trusted proxy. An IPv6 client is its /64 prefix: one subscriber holds at
// least that much (spec 02, AC-21).
func clientOf(remoteAddr, forwarded string, trusted netip.Prefix) string {
	peer, err := netip.ParseAddrPort(remoteAddr)
	if err != nil {
		return "unknown"
	}
	ip := peer.Addr().Unmap().WithZone("")
	// The zero Prefix contains nothing, so the header is then ignored.
	if trusted.Contains(ip) {
		if client, err := netip.ParseAddr(forwarded); err == nil {
			ip = client.Unmap().WithZone("")
		}
	}
	if ip.Is6() {
		// 64 is a valid length for every IPv6 address.
		prefix, _ := ip.Prefix(64)
		return prefix.String()
	}
	return ip.String()
}
