package guard

import (
	"errors"
	"net/url"
	"strings"
)

const maxNormalizedPathLen = 256

var (
	// ErrInvalidPath indicates a malformed or unsafe URL path.
	ErrInvalidPath = errors.New("invalid path")
	// ErrPathTooLong indicates the path exceeds the maximum allowed byte length.
	ErrPathTooLong = errors.New("path too long")
)

// NormalizePath validates and canonicalizes a request path:
// strip fragment/query -> URL decode -> reject unsafe chars/traversal ->
// collapse slashes -> enforce trailing slash policy -> enforce max 256 bytes.
func NormalizePath(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", ErrInvalidPath
	}
	if len(s) > 1024 {
		return "", ErrPathTooLong
	}

	if idx := strings.IndexByte(s, '#'); idx >= 0 {
		s = s[:idx]
	}
	if idx := strings.IndexByte(s, '?'); idx >= 0 {
		s = s[:idx]
	}
	if s == "" || !strings.HasPrefix(s, "/") {
		return "", ErrInvalidPath
	}

	decoded, err := url.PathUnescape(s)
	if err != nil {
		return "", ErrInvalidPath
	}
	if decoded == "" || !strings.HasPrefix(decoded, "/") {
		return "", ErrInvalidPath
	}

	for i := 0; i < len(decoded); i++ {
		b := decoded[i]
		if b < 0x20 || b == 0x7f || b == '\\' {
			return "", ErrInvalidPath
		}
	}
	if strings.Contains(decoded, "..") {
		return "", ErrInvalidPath
	}

	var b strings.Builder
	b.Grow(len(decoded) + 1)
	prevSlash := false
	for i := 0; i < len(decoded); i++ {
		c := decoded[i]
		if c == '/' {
			if prevSlash {
				continue
			}
			prevSlash = true
		} else {
			prevSlash = false
		}
		b.WriteByte(c)
	}

	normalized := b.String()
	if normalized == "" {
		normalized = "/"
	} else if normalized != "/" {
		lower := strings.ToLower(normalized)
		if strings.HasSuffix(lower, ".html") || strings.HasSuffix(lower, ".htm") {
			// Keep explicit HTML file paths without a trailing slash.
		} else if !strings.HasSuffix(normalized, "/") {
			normalized += "/"
		}
	}

	if len(normalized) > maxNormalizedPathLen {
		return "", ErrPathTooLong
	}
	return normalized, nil
}
