package config

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestLoadBytesDefaults(t *testing.T) {
	cfg, err := LoadBytes([]byte(`
[security]
stats_salt = "super-secret-salt-value"
`))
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

func TestLoadBytesMissingSalt(t *testing.T) {
	if _, err := LoadBytes([]byte(``)); err == nil {
		t.Fatal("expected error when security.stats_salt is missing")
	}
	if _, err := LoadBytes([]byte("[security]\nstats_salt = \"   \"\n")); err == nil {
		t.Fatal("expected error when security.stats_salt is whitespace")
	}
}

func TestLoadBytesNormalizationAndOverrides(t *testing.T) {
	cfg, err := LoadBytes([]byte(`
[server]
listen_addr = "0.0.0.0:9090"
api_prefix = "stats/"

[storage]
db_path = "/tmp/litecount.db"

[security]
stats_salt = "salt-1234567890abcdef"
allowed_origins = [" HTTPS://Example.COM/ ", "https://blog.example.com", "https://example.com/"]
ip_header = ""

[guard]
cooldown_duration = "0s"
rate_limit_rps = 5.5
rate_limit_burst = 20

[cache]
ttl = "45s"

[manifest]
path = "/tmp/manifest.json"
reload_interval = "1m"
allowed_path_prefixes = ["posts/", "/notes/"]
strict = true

[ranking]
hot_limit = 80
cold_limit = 0
cold_include_zero = true
`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if cfg.ListenAddr != "0.0.0.0:9090" || cfg.APIPrefix != "/stats" || cfg.DBPath != "/tmp/litecount.db" {
		t.Fatalf("unexpected server/storage overrides: %+v", cfg)
	}
	wantOrigins := []string{"https://example.com", "https://blog.example.com"}
	if !reflect.DeepEqual(cfg.AllowedOrigins, wantOrigins) {
		t.Fatalf("AllowedOrigins = %v, want %v", cfg.AllowedOrigins, wantOrigins)
	}
	if cfg.IPHeader != "" {
		t.Fatalf("IPHeader = %q, want empty override", cfg.IPHeader)
	}
	if cfg.CooldownDuration != 0 || cfg.CacheTTL != 45*time.Second || cfg.ManifestReloadInterval != time.Minute {
		t.Fatalf("unexpected durations: cooldown=%v cache=%v manifest=%v", cfg.CooldownDuration, cfg.CacheTTL, cfg.ManifestReloadInterval)
	}
	wantPrefixes := []string{"/posts/", "/notes/"}
	if !reflect.DeepEqual(cfg.AllowedPathPrefixes, wantPrefixes) {
		t.Fatalf("AllowedPathPrefixes = %v, want %v", cfg.AllowedPathPrefixes, wantPrefixes)
	}
	if cfg.HotLimit != 80 || cfg.ColdLimit != 0 || cfg.MaxRankLimit != 80 {
		t.Fatalf("unexpected ranking limits: hot=%d cold=%d max=%d", cfg.HotLimit, cfg.ColdLimit, cfg.MaxRankLimit)
	}
	if !cfg.StrictManifest || !cfg.ColdIncludeZero {
		t.Fatal("expected boolean overrides to be true")
	}
	if cfg.RateLimitRPS != 5.5 || cfg.RateLimitBurst != 20 {
		t.Fatalf("unexpected rate limit: %v / %d", cfg.RateLimitRPS, cfg.RateLimitBurst)
	}
}

func TestLoadBytesValidationAndUnknownKeys(t *testing.T) {
	cases := []struct {
		name string
		toml string
	}{
		{"invalid toml", `[security`},
		{"unknown top section", "[security]\nstats_salt=\"s\"\n[extra]\na=1\n"},
		{"unknown nested key", "[security]\nstats_salt=\"s\"\nunknown=true\n"},
		{"empty listen_addr", "[server]\nlisten_addr=\" \"\n[security]\nstats_salt=\"s\"\n"},
		{"empty db_path", "[storage]\ndb_path=\"\"\n[security]\nstats_salt=\"s\"\n"},
		{"bad cooldown", "[security]\nstats_salt=\"s\"\n[guard]\ncooldown_duration=\"abc\"\n"},
		{"negative cooldown", "[security]\nstats_salt=\"s\"\n[guard]\ncooldown_duration=\"-1s\"\n"},
		{"zero manifest interval", "[security]\nstats_salt=\"s\"\n[manifest]\nreload_interval=\"0s\"\n"},
		{"negative hot", "[security]\nstats_salt=\"s\"\n[ranking]\nhot_limit=-1\n"},
		{"zero max rank", "[security]\nstats_salt=\"s\"\n[ranking]\nmax_rank_limit=0\n"},
		{"zero rps", "[security]\nstats_salt=\"s\"\n[guard]\nrate_limit_rps=0\n"},
		{"zero burst", "[security]\nstats_salt=\"s\"\n[guard]\nrate_limit_burst=0\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := LoadBytes([]byte(tc.toml)); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestLoadFileAndExampleConfig(t *testing.T) {
	if _, err := LoadFile(filepath.Join(t.TempDir(), "missing.toml")); err == nil {
		t.Fatal("expected error for missing file")
	}

	tmp := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(tmp, []byte("[security]\nstats_salt = \"file-salt-1234567890\"\n"), 0o600); err != nil {
		t.Fatalf("write temp config: %v", err)
	}
	cfg, err := LoadFile(tmp)
	if err != nil {
		t.Fatalf("LoadFile temp: %v", err)
	}
	if cfg.StatsSalt != "file-salt-1234567890" {
		t.Fatalf("StatsSalt = %q", cfg.StatsSalt)
	}

	// Ensure repository config.example.toml stays valid and matches schema.
	exampleCfg, err := LoadFile(filepath.Join("..", "..", "config.example.toml"))
	if err != nil {
		t.Fatalf("LoadFile config.example.toml: %v", err)
	}
	if exampleCfg.APIPrefix != "/api/s" {
		t.Fatalf("example APIPrefix = %q, want /api/s", exampleCfg.APIPrefix)
	}
}
