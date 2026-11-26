package guard

import (
	"net/http"
	"strings"
)

// OriginChecker validates request Origins and Sec-Fetch-Site headers against an allowlist.
type OriginChecker struct {
	allowed map[string]struct{}
}

// NewOriginChecker builds an OriginChecker from pre-normalized origin strings.
func NewOriginChecker(origins []string) *OriginChecker {
	m := make(map[string]struct{}, len(origins))
	for _, o := range origins {
		norm := normalizeOrigin(o)
		if norm != "" {
			m[norm] = struct{}{}
		}
	}
	return &OriginChecker{allowed: m}
}

// Enabled reports whether an origin allowlist is configured.
func (c *OriginChecker) Enabled() bool {
	return len(c.allowed) > 0
}

// IsAllowedOrigin reports whether origin matches the configured allowlist.
func (c *OriginChecker) IsAllowedOrigin(origin string) bool {
	if !c.Enabled() {
		return true
	}
	_, ok := c.allowed[normalizeOrigin(origin)]
	return ok
}

// CheckHitRequest validates Origin (and Sec-Fetch-Site when present) for state-changing POST /hit requests.
func (c *OriginChecker) CheckHitRequest(r *http.Request) bool {
	if !c.Enabled() {
		return true
	}
	origin := r.Header.Get("Origin")
	if !c.IsAllowedOrigin(origin) {
		return false
	}
	if sfs := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))); sfs != "" {
		switch sfs {
		case "same-origin", "same-site", "cross-site":
			// Origin already matched the explicit allowlist.
		default:
			return false
		}
	}
	return true
}

// ApplyCORS sets CORS response headers when the request carries an allowed Origin.
// Returns true if the Origin is allowed (or no Origin allowlist is configured without Origin header).
func (c *OriginChecker) ApplyCORS(w http.ResponseWriter, r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return !c.Enabled()
	}
	if !c.IsAllowedOrigin(origin) {
		return false
	}
	w.Header().Set("Access-Control-Allow-Origin", origin)
	w.Header().Add("Vary", "Origin")
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
	w.Header().Set("Access-Control-Max-Age", "3600")
	return true
}

func normalizeOrigin(origin string) string {
	return strings.ToLower(strings.TrimRight(strings.TrimSpace(origin), "/"))
}
