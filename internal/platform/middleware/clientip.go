package middleware

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// ClientIP returns the caller's IP. Proxies append to X-Forwarded-For, so only the entries
// added by our own trustedHops proxies can be believed: it takes the entry trustedHops from
// the right. With no header, too few entries, trustedHops 0 or an unparseable entry, it
// uses the connection's address.
func ClientIP(r *http.Request, trustedHops int) string {
	if trustedHops > 0 {
		if xff := r.Header.Values("X-Forwarded-For"); len(xff) > 0 {
			entries := strings.Split(strings.Join(xff, ","), ",")
			if i := len(entries) - trustedHops; i >= 0 {
				if addr, err := netip.ParseAddr(strings.TrimSpace(entries[i])); err == nil {
					return addr.Unmap().WithZone("").String()
				}
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
