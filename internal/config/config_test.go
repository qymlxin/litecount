package config

import (
	"reflect"
	"testing"
	"time"
)

func mapLookup(env map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) {
		v, ok := env[k]
		return v, ok
	}
}

func TestLoadFromDefaults(t *testing.T) {
	cfg, err := LoadFrom(mapLookup(map[string]string{
		"STATS_SALT": "super-secret-salt-value",
	}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if cfg.ListenAddr != "127.0.0.1:8088" {
		t.Fatalf("ListenAddr = %q, want 127.0.0.1:8088", cfg.ListenAddr)
	}
	if cfg.APIPrefix != "/api/s" {
		t.Fatalf("APIPrefix = %q, want /api/s", cfg.APIPrefix)
	}
	if cfg.DBPath != "./data/stats.db" {
		t.Fatalf("DBPath = %q, want ./data/stats.db", cfg.DBPath)
	}
	if cfg.IPHeader != "X-Real-IP" {
		t.Fatalf("IPHeader = %q, want X-Real-IP", cfg.IPHeader)
	}
	if cfg.CooldownDuration != 15*time.Minute {
		t.Fatalf("CooldownDuration = %v, want 15m", cfg.CooldownDuration)
	}
	if cfg.CacheTTL != 30*time.Second {
		t.Fatalf("CacheTTL = %v, want 30s", cfg.CacheTTL)
	}
	if cfg.ManifestReloadInterval != 2*time.Minute {
		t.Fatalf("ManifestReloadInterval = %v, want 2m", cfg.ManifestReloadInterval)
	}
	if !reflect.DeepEqual(cfg.AllowedPathPrefixes, []string{"/posts/"}) {
		t.Fatalf("AllowedPathPrefixes = %v, want [/posts/]", cfg.AllowedPathPrefixes)
	}
	if cfg.HotLimit != 5 || cfg.ColdLimit != 5 || cfg.MaxRankLimit != 50 {
		t.Fatalf("unexpected rank limits: hot=%d cold=%d max=%d", cfg.HotLimit, cfg.ColdLimit, cfg.MaxRankLimit)
	}
	if cfg.RateLimitRPS != 3 || cfg.RateLimitBurst != 10 {
		t.Fatalf("unexpected rate limit: rps=%v burst=%d", cfg.RateLimitRPS, cfg.RateLimitBurst)
	}
}

func TestLoadFromMissingSalt(t *testing.T) {
	if _, err := LoadFrom(mapLookup(map[string]string{})); err == nil {
		t.Fatal("expected error when STATS_SALT is missing")
	}
	if _, err := LoadFrom(mapLookup(map[string]string{"STATS_SALT": "   "})); err == nil {
		t.Fatal("expected error when STATS_SALT is whitespace")
	}
}

func TestLoadFromNormalizationAndOverrides(t *testing.T) {
	cfg, err := LoadFrom(mapLookup(map[string]string{
		"STATS_SALT":               "salt-1234567890",
		"API_PREFIX":               "stats/",
		"ALLOWED_ORIGINS":          " HTTPS://Example.COM/ , https://blog.example.com, https://example.com/ ",
		"ALLOWED_PATH_PREFIXES":    "posts/, /notes/",
		"COOLDOWN_DURATION":        "0s",
		"CACHE_TTL":                "45s",
		"MANIFEST_RELOAD_INTERVAL": "1m",
		"STRICT_MANIFEST":          "true",
		"COLD_INCLUDE_ZERO":        "true",
		"HOT_LIMIT":                "80",
		"COLD_LIMIT":               "10",
		"RATE_LIMIT_RPS":           "5.5",
		"RATE_LIMIT_BURST":         "20",
	}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if cfg.APIPrefix != "/stats" {
		t.Fatalf("APIPrefix = %q, want /stats", cfg.APIPrefix)
	}
	wantOrigins := []string{"https://example.com", "https://blog.example.com"}
	if !reflect.DeepEqual(cfg.AllowedOrigins, wantOrigins) {
		t.Fatalf("AllowedOrigins = %v, want %v", cfg.AllowedOrigins, wantOrigins)
	}
	wantPrefixes := []string{"/posts/", "/notes/"}
	if !reflect.DeepEqual(cfg.AllowedPathPrefixes, wantPrefixes) {
		t.Fatalf("AllowedPathPrefixes = %v, want %v", cfg.AllowedPathPrefixes, wantPrefixes)
	}
	if cfg.MaxRankLimit != 80 {
		t.Fatalf("MaxRankLimit = %d, want 80", cfg.MaxRankLimit)
	}
	if !cfg.StrictManifest || !cfg.ColdIncludeZero {
		t.Fatal("expected boolean overrides to be true")
	}
	if cfg.RateLimitRPS != 5.5 || cfg.RateLimitBurst != 20 {
		t.Fatalf("unexpected rate limit: %v / %d", cfg.RateLimitRPS, cfg.RateLimitBurst)
	}
}

func TestLoadFromValidationErrors(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
	}{
		{"bad cooldown", map[string]string{"STATS_SALT": "s", "COOLDOWN_DURATION": "abc"}},
		{"negative cooldown", map[string]string{"STATS_SALT": "s", "COOLDOWN_DURATION": "-1s"}},
		{"zero manifest interval", map[string]string{"STATS_SALT": "s", "MANIFEST_RELOAD_INTERVAL": "0s"}},
		{"bad bool", map[string]string{"STATS_SALT": "s", "STRICT_MANIFEST": "notabool"}},
		{"negative hot", map[string]string{"STATS_SALT": "s", "HOT_LIMIT": "-1"}},
		{"zero rps", map[string]string{"STATS_SALT": "s", "RATE_LIMIT_RPS": "0"}},
		{"zero burst", map[string]string{"STATS_SALT": "s", "RATE_LIMIT_BURST": "0"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := LoadFrom(mapLookup(tc.env)); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}
