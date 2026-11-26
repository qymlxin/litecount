package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"litecount/internal/config"
	"litecount/internal/guard"
	"litecount/internal/manifest"
	"litecount/internal/store"
)

type testHarness struct {
	srv      *Server
	store    *store.Store
	manifest *manifest.Manager
	cooldown *guard.Cooldown
	limiter  *guard.IPRateLimiter
	cache    *OverviewCache
	now      *time.Time
}

func newTestHarness(t *testing.T, mutateCfg func(*config.Config), manifestContent string) *testHarness {
	t.Helper()
	dir := t.TempDir()

	cfg := config.Config{
		ListenAddr:             "127.0.0.1:0",
		APIPrefix:              "/api/s",
		DBPath:                 filepath.Join(dir, "stats.db"),
		StatsSalt:              "test-salt-0123456789abcdef",
		IPHeader:               "X-Real-IP",
		CooldownDuration:       15 * time.Minute,
		CacheTTL:               30 * time.Second,
		ManifestReloadInterval: 0,
		AllowedPathPrefixes:    []string{"/posts/"},
		HotLimit:               5,
		ColdLimit:              5,
		MaxRankLimit:           50,
		RateLimitRPS:           100,
		RateLimitBurst:         100,
	}

	var manifestMgr *manifest.Manager
	if manifestContent != "" {
		mPath := filepath.Join(dir, "manifest.json")
		if err := os.WriteFile(mPath, []byte(manifestContent), 0o644); err != nil {
			t.Fatalf("write manifest: %v", err)
		}
		cfg.ManifestPath = mPath
	}
	if mutateCfg != nil {
		mutateCfg(&cfg)
	}

	st, err := store.Open(cfg.DBPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	var cache *OverviewCache
	if cfg.ManifestPath != "" {
		manifestMgr, err = manifest.New(cfg.ManifestPath, 0, func() {
			if cache != nil {
				cache.Invalidate()
			}
		}, nil)
		if err != nil {
			t.Fatalf("new manifest: %v", err)
		}
		t.Cleanup(manifestMgr.Close)
	}

	now := time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC)
	cache = NewOverviewCache(st, manifestMgr, cfg.AllowedPathPrefixes, cfg.HotLimit, cfg.ColdLimit, cfg.ColdIncludeZero, cfg.CacheTTL)
	cache.now = func() time.Time { return now }

	cd := guard.NewCooldown(cfg.CooldownDuration, 0)
	t.Cleanup(cd.Close)
	rl := guard.NewIPRateLimiter(cfg.RateLimitRPS, cfg.RateLimitBurst, 0, 0)
	t.Cleanup(rl.Close)

	srv := New(Dependencies{
		Config:      cfg,
		Store:       st,
		Manifest:    manifestMgr,
		Cooldown:    cd,
		RateLimiter: rl,
		Cache:       cache,
		Now:         func() time.Time { return now },
	})

	return &testHarness{
		srv:      srv,
		store:    st,
		manifest: manifestMgr,
		cooldown: cd,
		limiter:  rl,
		cache:    cache,
		now:      &now,
	}
}

func doHit(t *testing.T, h http.Handler, body, ip, ua string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/s/hit", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if ip != "" {
		req.Header.Set("X-Real-IP", ip)
	}
	if ua != "" {
		req.Header.Set("User-Agent", ua)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

const browserUA = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/126.0.0.0 Safari/537.36"

func TestHitLifecycleFilteringAndValidation(t *testing.T) {
	th := newTestHarness(t, nil, "")
	h := th.srv.Handler()

	// 1. Valid hit increments PV/UV.
	rec := doHit(t, h, `{"path":"/posts/hello?utm=1#top"}`, "203.0.113.10", browserUA, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", rec.Code, rec.Body.String())
	}
	var stats store.HitStats
	if err := json.Unmarshal(rec.Body.Bytes(), &stats); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if stats != (store.HitStats{SitePV: 1, SiteUV: 1, PagePV: 1, PageUV: 1}) {
		t.Fatalf("stats = %+v", stats)
	}

	// 2. Repeat hit within cooldown returns 200 without incrementing.
	rec = doHit(t, h, `{"path":"/posts/hello/"}`, "203.0.113.10", browserUA, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("cooldown status = %d, want 200", rec.Code)
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &stats)
	if stats != (store.HitStats{SitePV: 1, SiteUV: 1, PagePV: 1, PageUV: 1}) {
		t.Fatalf("cooldown stats = %+v, want unchanged", stats)
	}

	// 3. Bot UA returns 200 without incrementing.
	rec = doHit(t, h, `{"path":"/posts/hello/"}`, "203.0.113.99", "Googlebot/2.1", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("bot status = %d, want 200", rec.Code)
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &stats)
	if stats != (store.HitStats{SitePV: 1, SiteUV: 1, PagePV: 1, PageUV: 1}) {
		t.Fatalf("bot stats = %+v, want unchanged", stats)
	}

	// 4. Prefetch header returns 200 without incrementing.
	rec = doHit(t, h, `{"path":"/posts/hello/"}`, "203.0.113.77", browserUA, map[string]string{
		"Sec-Purpose": "prefetch",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("prefetch status = %d, want 200", rec.Code)
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &stats)
	if stats != (store.HitStats{SitePV: 1, SiteUV: 1, PagePV: 1, PageUV: 1}) {
		t.Fatalf("prefetch stats = %+v, want unchanged", stats)
	}

	// 5. Second distinct visitor increments PV and UV.
	rec = doHit(t, h, `{"path":"/posts/hello/"}`, "203.0.113.20", browserUA, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("second visitor status = %d, want 200", rec.Code)
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &stats)
	if stats != (store.HitStats{SitePV: 2, SiteUV: 2, PagePV: 2, PageUV: 2}) {
		t.Fatalf("second visitor stats = %+v", stats)
	}

	// 6. Validation errors: >1KB body, bad JSON, path traversal.
	oversized := `{"path":"/` + strings.Repeat("a", 1100) + `"}`
	if rec := doHit(t, h, oversized, "203.0.113.30", browserUA, nil); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized status = %d, want 413", rec.Code)
	}
	if rec := doHit(t, h, `{bad`, "203.0.113.30", browserUA, nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad JSON status = %d, want 400", rec.Code)
	}
	if rec := doHit(t, h, `{"path":"/posts/../etc/passwd"}`, "203.0.113.30", browserUA, nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("traversal status = %d, want 400", rec.Code)
	}
}

func TestOriginStrictManifestAndRateLimit(t *testing.T) {
	manifestJSON := `[
		{"permalink": "/posts/a/", "title": "A"},
		{"permalink": "/posts/b/", "title": "B"}
	]`
	th := newTestHarness(t, func(cfg *config.Config) {
		cfg.AllowedOrigins = []string{"https://blog.example.com"}
		cfg.StrictManifest = true
		cfg.RateLimitRPS = 1
		cfg.RateLimitBurst = 3
	}, manifestJSON)
	h := th.srv.Handler()

	// Disallowed origin -> 403
	rec := doHit(t, h, `{"path":"/posts/a/"}`, "198.51.100.1", browserUA, map[string]string{
		"Origin": "https://evil.example",
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("disallowed origin status = %d, want 403", rec.Code)
	}

	// Strict manifest blocks unlisted path -> 403
	rec = doHit(t, h, `{"path":"/wp-login.php"}`, "198.51.100.1", browserUA, map[string]string{
		"Origin": "https://blog.example.com",
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("unlisted path status = %d, want 403", rec.Code)
	}

	// Allowed origin + listed path -> 200 with CORS header
	rec = doHit(t, h, `{"path":"/posts/a/"}`, "198.51.100.1", browserUA, map[string]string{
		"Origin":         "https://blog.example.com",
		"Sec-Fetch-Site": "same-origin",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("allowed hit status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "https://blog.example.com" {
		t.Fatalf("ACAO = %q", got)
	}

	// Burst limit exceeded (already consumed 3 tokens from 198.51.100.1) -> 429
	rec = doHit(t, h, `{"path":"/"}`, "198.51.100.1", browserUA, map[string]string{
		"Origin": "https://blog.example.com",
	})
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("4th rapid request status = %d, want 429", rec.Code)
	}

	// Preflight OPTIONS
	optReq := httptest.NewRequest(http.MethodOptions, "/api/s/hit", nil)
	optReq.Header.Set("Origin", "https://blog.example.com")
	optRec := httptest.NewRecorder()
	h.ServeHTTP(optRec, optReq)
	if optRec.Code != http.StatusNoContent {
		t.Fatalf("OPTIONS status = %d, want 204", optRec.Code)
	}
}

func TestOverviewRankingDedupAndCache(t *testing.T) {
	manifestJSON := `[
		{"permalink": "/posts/a/", "title": "Title A"},
		{"permalink": "/posts/b/", "title": "Title B"},
		{"permalink": "/posts/c/", "title": "Title C"},
		{"permalink": "/posts/zero/", "title": "Title Zero"}
	]`
	th := newTestHarness(t, func(cfg *config.Config) {
		cfg.HotLimit = 2
		cfg.ColdLimit = 2
		cfg.ColdIncludeZero = false
		cfg.CacheTTL = 30 * time.Second
	}, manifestJSON)
	h := th.srv.Handler()

	// Seed PV: A=3, B=2, C=1, Zero=0
	for i := 0; i < 3; i++ {
		doHit(t, h, `{"path":"/posts/a/"}`, "192.0.2."+string(rune('1'+i)), browserUA, nil)
	}
	for i := 0; i < 2; i++ {
		doHit(t, h, `{"path":"/posts/b/"}`, "192.0.2."+string(rune('1'+i)), browserUA, nil)
	}
	doHit(t, h, `{"path":"/posts/c/"}`, "192.0.2.1", browserUA, nil)

	req := httptest.NewRequest(http.MethodGet, "/api/s/overview", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("overview status = %d, want 200", rec.Code)
	}

	var ov OverviewResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &ov); err != nil {
		t.Fatalf("unmarshal overview: %v", err)
	}
	if ov.SitePV != 6 || ov.SiteUV != 3 {
		t.Fatalf("site totals = (%d, %d), want (6, 3)", ov.SitePV, ov.SiteUV)
	}
	if len(ov.Hot) != 2 || ov.Hot[0].Path != "/posts/a/" || ov.Hot[0].Title != "Title A" || ov.Hot[1].Path != "/posts/b/" {
		t.Fatalf("unexpected Hot = %+v", ov.Hot)
	}
	// Cold excludes hot items (A, B) and excludes zero when ColdIncludeZero=false -> only C.
	if len(ov.Cold) != 1 || ov.Cold[0].Path != "/posts/c/" {
		t.Fatalf("unexpected Cold = %+v", ov.Cold)
	}
	if ov.Pages["/posts/zero/"] != 0 || ov.Pages["/posts/a/"] != 3 {
		t.Fatalf("unexpected Pages = %+v", ov.Pages)
	}

	// Cache check: another hit does not mutate cached response within TTL.
	doHit(t, h, `{"path":"/posts/c/"}`, "192.0.2.9", browserUA, nil)
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/api/s/overview", nil))
	if !bytes.Equal(rec.Body.Bytes(), rec2.Body.Bytes()) {
		t.Fatal("expected cached overview response within TTL")
	}

	// Advance past TTL -> cache refreshes.
	*th.now = th.now.Add(31 * time.Second)
	rec3 := httptest.NewRecorder()
	h.ServeHTTP(rec3, httptest.NewRequest(http.MethodGet, "/api/s/overview", nil))
	var ov3 OverviewResponse
	_ = json.Unmarshal(rec3.Body.Bytes(), &ov3)
	if ov3.SitePV != 7 {
		t.Fatalf("refreshed SitePV = %d, want 7", ov3.SitePV)
	}

	// Invalid query param -> 400
	badReq := httptest.NewRequest(http.MethodGet, "/api/s/overview?hot=-1", nil)
	badRec := httptest.NewRecorder()
	h.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("invalid hot param status = %d, want 400", badRec.Code)
	}
}

func TestHealthAndSDKAndConcurrency(t *testing.T) {
	th := newTestHarness(t, func(cfg *config.Config) {
		cfg.RateLimitRPS = 1000
		cfg.RateLimitBurst = 1000
		cfg.CooldownDuration = 0
		cfg.CacheTTL = 50 * time.Millisecond
	}, "")
	h := th.srv.Handler()

	// Health
	hRec := httptest.NewRecorder()
	h.ServeHTTP(hRec, httptest.NewRequest(http.MethodGet, "/api/s/health", nil))
	if hRec.Code != http.StatusOK {
		t.Fatalf("health status = %d, want 200", hRec.Code)
	}

	// SDK + ETag 304
	sRec := httptest.NewRecorder()
	h.ServeHTTP(sRec, httptest.NewRequest(http.MethodGet, "/api/s/sdk.js", nil))
	if sRec.Code != http.StatusOK {
		t.Fatalf("sdk.js status = %d, want 200", sRec.Code)
	}
	if !strings.Contains(sRec.Header().Get("Content-Type"), "javascript") {
		t.Fatalf("unexpected sdk Content-Type: %q", sRec.Header().Get("Content-Type"))
	}
	etag := sRec.Header().Get("ETag")
	sReq304 := httptest.NewRequest(http.MethodGet, "/api/s/sdk.js", nil)
	sReq304.Header.Set("If-None-Match", etag)
	sRec304 := httptest.NewRecorder()
	h.ServeHTTP(sRec304, sReq304)
	if sRec304.Code != http.StatusNotModified {
		t.Fatalf("sdk.js 304 status = %d, want 304", sRec304.Code)
	}

	// Concurrent HTTP POST /hit & GET /overview
	const workers = 20
	const iters = 15
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			ip := "198.51.100." + string(rune('1'+(id%9)))
			for i := 0; i < iters; i++ {
				rec := doHit(t, h, `{"path":"/posts/load/"}`, ip, browserUA, nil)
				if rec.Code != http.StatusOK {
					t.Errorf("concurrent hit status = %d, body=%s", rec.Code, rec.Body.String())
					return
				}
				if i%3 == 0 {
					ovRec := httptest.NewRecorder()
					h.ServeHTTP(ovRec, httptest.NewRequest(http.MethodGet, "/api/s/overview", nil))
					if ovRec.Code != http.StatusOK {
						t.Errorf("concurrent overview status = %d", ovRec.Code)
						return
					}
				}
			}
		}(w)
	}
	wg.Wait()

	raw, err := th.store.GetOverviewRaw(context.Background())
	if err != nil {
		t.Fatalf("GetOverviewRaw: %v", err)
	}
	if raw.SitePV != int64(workers*iters) {
		t.Fatalf("SitePV = %d, want %d", raw.SitePV, workers*iters)
	}
}
