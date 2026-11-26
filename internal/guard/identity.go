package guard

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// ExtractIP extracts the client IP from the configured trusted proxy header (default X-Real-IP),
// falling back to r.RemoteAddr when the header is absent or invalid.
func ExtractIP(r *http.Request, headerName string) string {
	if r == nil {
		return ""
	}
	if headerName != "" {
		if raw := strings.TrimSpace(r.Header.Get(headerName)); raw != "" {
			if idx := strings.IndexByte(raw, ','); idx >= 0 {
				raw = strings.TrimSpace(raw[:idx])
			}
			if ip := parseIP(raw); ip != "" {
				return ip
			}
		}
	}
	if ip := parseIP(r.RemoteAddr); ip != "" {
		return ip
	}
	return strings.TrimSpace(r.RemoteAddr)
}

func parseIP(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if addr, err := netip.ParseAddr(s); err == nil {
		return addr.Unmap().String()
	}
	if host, _, err := net.SplitHostPort(s); err == nil {
		if addr, err := netip.ParseAddr(host); err == nil {
			return addr.Unmap().String()
		}
		return host
	}
	return ""
}

// VisitorHash computes a privacy-preserving 32-hex-char visitor identifier using HMAC-SHA256.
func VisitorHash(salt, ip, ua string) string {
	mac := hmac.New(sha256.New, []byte(salt))
	mac.Write([]byte(ip))
	mac.Write([]byte("|"))
	mac.Write([]byte(SimplifyUA(ua)))
	sum := mac.Sum(nil)
	return hex.EncodeToString(sum)[:32]
}
