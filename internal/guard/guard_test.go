package guard

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestNormalizePath(t *testing.T) {
	validCases := []struct {
		in   string
		want string
	}{
		{"/", "/"},
		{"///", "/"},
		{"/posts/hello", "/posts/hello/"},
		{"/posts/hello/", "/posts/hello/"},
		{"/posts//hello///world?utm_source=x#sec", "/posts/hello/world/"},
		{"/posts/hello%20world/", "/posts/hello world/"},
		{"/posts/go-1.22", "/posts/go-1.22/"},
		{"/posts/index.html", "/posts/index.html"},
		{"/posts/page.HTM?v=1", "/posts/page.HTM"},
	}

	for _, tc := range validCases {
		got, err := NormalizePath(tc.in)
		if err != nil {
			t.Fatalf("NormalizePath(%q) unexpected error: %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("NormalizePath(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	invalidCases := []struct {
		name    string
		in      string
		wantErr error
	}{
		{"empty", "", ErrInvalidPath},
		{"spaces", "   ", ErrInvalidPath},
		{"no leading slash", "posts/a/", ErrInvalidPath},
		{"traversal", "/posts/../secret", ErrInvalidPath},
		{"encoded traversal", "/posts/%2e%2e/secret", ErrInvalidPath},
		{"backslash", `/posts\foo`, ErrInvalidPath},
		{"control char", "/posts/\x00foo", ErrInvalidPath},
		{"bad escape", "/posts/%ZZ", ErrInvalidPath},
		{"too long normalized", "/" + strings.Repeat("a", 256), ErrPathTooLong},
		{"too long raw", "/" + strings.Repeat("a", 1030), ErrPathTooLong},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NormalizePath(tc.in)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("NormalizePath(%q) error = %v, want %v", tc.in, err, tc.wantErr)
			}
		})
	}
}

func TestIsBotAndPrefetchAndSimplifyUA(t *testing.T) {
	bots := []string{
		"",
		"   ",
		"Googlebot/2.1 (+http://www.google.com/bot.html)",
		"Mozilla/5.0 (compatible; Bingbot/2.0)",
		"curl/8.4.0",
		"Wget/1.21.4",
		"python-requests/2.31.0",
		"Go-http-client/2.0",
		"Mozilla/5.0 HeadlessChrome/120.0",
		"Scrapy/2.11.0",
		"ClaudeBot/1.0",
	}
	for _, ua := range bots {
		if !IsBot(ua) {
			t.Fatalf("IsBot(%q) = false, want true", ua)
		}
	}

	humans := []string{
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36",
		"Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Mobile/15E148 Safari/604.1",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:128.0) Gecko/20100101 Firefox/128.0",
	}
	for _, ua := range humans {
		if IsBot(ua) {
			t.Fatalf("IsBot(%q) = true, want false", ua)
		}
	}

	if got := SimplifyUA(humans[0]); got != "chrome/macos" {
		t.Fatalf("SimplifyUA = %q, want chrome/macos", got)
	}
	if got := SimplifyUA(humans[1]); got != "safari/ios" {
		t.Fatalf("SimplifyUA = %q, want safari/ios", got)
	}
	if got := SimplifyUA(humans[2]); got != "firefox/windows" {
		t.Fatalf("SimplifyUA = %q, want firefox/windows", got)
	}

	h := http.Header{}
	if IsPrefetch(h) {
		t.Fatal("empty header should not be prefetch")
	}
	h.Set("Sec-Purpose", "prefetch;anonymous-client-ip")
	if !IsPrefetch(h) {
		t.Fatal("Sec-Purpose prefetch should be detected")
	}
	h = http.Header{"Purpose": []string{"prerender"}}
	if !IsPrefetch(h) {
		t.Fatal("Purpose prerender should be detected")
	}
}

func TestExtractIPAndVisitorHash(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/api/s/hit", nil)
	req.RemoteAddr = "192.0.2.10:54321"
	req.Header.Set("X-Real-IP", "203.0.113.42")
	req.Header.Set("X-Forwarded-For", "198.51.100.1, 203.0.113.42")

	if got := ExtractIP(req, "X-Real-IP"); got != "203.0.113.42" {
		t.Fatalf("ExtractIP = %q, want 203.0.113.42", got)
	}

	reqNoHeader := httptest.NewRequest(http.MethodPost, "/api/s/hit", nil)
	reqNoHeader.RemoteAddr = "[::1]:12345"
	if got := ExtractIP(reqNoHeader, "X-Real-IP"); got != "::1" {
		t.Fatalf("ExtractIP fallback = %q, want ::1", got)
	}

	ua := "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) Chrome/126.0.0.0 Safari/537.36"
	h1 := VisitorHash("my-secret-salt", "203.0.113.42", ua)
	h2 := VisitorHash("my-secret-salt", "203.0.113.42", strings.Replace(ua, "126.0.0.0", "127.0.0.0", 1))
	h3 := VisitorHash("different-salt", "203.0.113.42", ua)

	if len(h1) != 32 {
		t.Fatalf("len(VisitorHash) = %d, want 32", len(h1))
	}
	if h1 != h2 {
		t.Fatalf("expected minor browser version bump to keep same hash: %q vs %q", h1, h2)
	}
	if h1 == h3 {
		t.Fatal("different salts must yield different visitor hashes")
	}
	if strings.Contains(h1, "203.0.113.42") {
		t.Fatal("visitor hash must not contain plaintext IP")
	}
}

func TestCooldownLifecycle(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	cd := NewCooldown(15*time.Minute, 0)
	cd.now = func() time.Time { return now }
	defer cd.Close()

	key := "hash1|/posts/a/"
	if !cd.Allow(key) {
		t.Fatal("first Allow should return true")
	}
	if cd.Allow(key) {
		t.Fatal("second Allow inside cooldown should return false")
	}
	if cd.Len() != 1 {
		t.Fatalf("Len = %d, want 1", cd.Len())
	}

	// Revert allows immediate retry.
	cd.Revert(key)
	if !cd.Allow(key) {
		t.Fatal("Allow after Revert should return true")
	}

	// Advance past TTL and verify expiry + cleanup.
	now = now.Add(16 * time.Minute)
	cd.Cleanup()
	if cd.Len() != 0 {
		t.Fatalf("Len after Cleanup = %d, want 0", cd.Len())
	}
	if !cd.Allow(key) {
		t.Fatal("Allow after TTL expiry should return true")
	}
}

func TestIPRateLimiter(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	rl := NewIPRateLimiter(1, 3, 5*time.Minute, 0)
	rl.now = func() time.Time { return now }
	defer rl.Close()

	for i := 0; i < 3; i++ {
		if !rl.Allow("198.51.100.1") {
			t.Fatalf("burst request %d should be allowed", i)
		}
	}
	if rl.Allow("198.51.100.1") {
		t.Fatal("4th immediate request should be rate limited")
	}
	if !rl.Allow("198.51.100.2") {
		t.Fatal("separate IP should have its own bucket")
	}

	now = now.Add(2 * time.Second)
	if !rl.Allow("198.51.100.1") {
		t.Fatal("token should refill after 2s")
	}

	now = now.Add(6 * time.Minute)
	rl.Cleanup()
	if rl.Len() != 0 {
		t.Fatalf("Len after idle cleanup = %d, want 0", rl.Len())
	}
}

func TestOriginChecker(t *testing.T) {
	checker := NewOriginChecker([]string{"https://example.com", "https://blog.example.com"})
	if !checker.Enabled() {
		t.Fatal("expected Enabled() to be true")
	}

	okReq := httptest.NewRequest(http.MethodPost, "/api/s/hit", nil)
	okReq.Header.Set("Origin", "https://example.com")
	okReq.Header.Set("Sec-Fetch-Site", "same-origin")
	if !checker.CheckHitRequest(okReq) {
		t.Fatal("allowed origin with same-origin should pass")
	}

	badOriginReq := httptest.NewRequest(http.MethodPost, "/api/s/hit", nil)
	badOriginReq.Header.Set("Origin", "https://evil.com")
	if checker.CheckHitRequest(badOriginReq) {
		t.Fatal("disallowed origin should fail")
	}

	missingOriginReq := httptest.NewRequest(http.MethodPost, "/api/s/hit", nil)
	if checker.CheckHitRequest(missingOriginReq) {
		t.Fatal("missing origin should fail when allowlist is enabled")
	}

	badFetchSiteReq := httptest.NewRequest(http.MethodPost, "/api/s/hit", nil)
	badFetchSiteReq.Header.Set("Origin", "https://example.com")
	badFetchSiteReq.Header.Set("Sec-Fetch-Site", "none")
	if checker.CheckHitRequest(badFetchSiteReq) {
		t.Fatal("Sec-Fetch-Site=none should be rejected")
	}
}
