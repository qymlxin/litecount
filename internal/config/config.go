package config

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// Config holds all runtime settings loaded from the TOML configuration file.
type Config struct {
	ListenAddr             string
	APIPrefix              string
	DBPath                 string
	StatsSalt              string
	AllowedOrigins         []string
	IPHeader               string
	CooldownDuration       time.Duration
	CacheTTL               time.Duration
	ManifestPath           string
	ManifestReloadInterval time.Duration
	AllowedPathPrefixes    []string
	StrictManifest         bool
	HotLimit               int
	ColdLimit              int
	MaxRankLimit           int
	ColdIncludeZero        bool
	RateLimitRPS           float64
	RateLimitBurst         int
}

type rawTOML struct {
	Server struct {
		ListenAddr *string `toml:"listen_addr"`
		APIPrefix  *string `toml:"api_prefix"`
	} `toml:"server"`
	Storage struct {
		DBPath *string `toml:"db_path"`
	} `toml:"storage"`
	Security struct {
		StatsSalt      *string   `toml:"stats_salt"`
		AllowedOrigins *[]string `toml:"allowed_origins"`
		IPHeader       *string   `toml:"ip_header"`
	} `toml:"security"`
	Guard struct {
		CooldownDuration *string  `toml:"cooldown_duration"`
		RateLimitRPS     *float64 `toml:"rate_limit_rps"`
		RateLimitBurst   *int     `toml:"rate_limit_burst"`
	} `toml:"guard"`
	Cache struct {
		TTL *string `toml:"ttl"`
	} `toml:"cache"`
	Manifest struct {
		Path                *string   `toml:"path"`
		ReloadInterval      *string   `toml:"reload_interval"`
		AllowedPathPrefixes *[]string `toml:"allowed_path_prefixes"`
		Strict              *bool     `toml:"strict"`
	} `toml:"manifest"`
	Ranking struct {
		HotLimit        *int  `toml:"hot_limit"`
		ColdLimit       *int  `toml:"cold_limit"`
		MaxRankLimit    *int  `toml:"max_rank_limit"`
		ColdIncludeZero *bool `toml:"cold_include_zero"`
	} `toml:"ranking"`
}

// LoadFile reads and validates configuration from a TOML file at path.
func LoadFile(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read config %q: %w", path, err)
	}
	return LoadBytes(data)
}

// LoadBytes parses and validates configuration from TOML bytes.
func LoadBytes(data []byte) (Config, error) {
	var raw rawTOML
	md, err := toml.Decode(string(data), &raw)
	if err != nil {
		return Config{}, fmt.Errorf("parse toml config: %w", err)
	}
	if undecoded := md.Undecoded(); len(undecoded) > 0 {
		keys := make([]string, len(undecoded))
		for i, k := range undecoded {
			keys[i] = k.String()
		}
		return Config{}, fmt.Errorf("unknown config key(s): %s", strings.Join(keys, ", "))
	}

	cfg := Config{
		ListenAddr:             "127.0.0.1:8088",
		APIPrefix:              "/api/s",
		DBPath:                 "./data/stats.db",
		IPHeader:               "X-Real-IP",
		CooldownDuration:       15 * time.Minute,
		CacheTTL:               30 * time.Second,
		ManifestReloadInterval: 2 * time.Minute,
		AllowedPathPrefixes:    []string{"/posts/"},
		HotLimit:               5,
		ColdLimit:              5,
		MaxRankLimit:           50,
		RateLimitRPS:           3,
		RateLimitBurst:         10,
	}

	if raw.Server.ListenAddr != nil {
		v := strings.TrimSpace(*raw.Server.ListenAddr)
		if v == "" {
			return Config{}, errors.New("server.listen_addr must not be empty")
		}
		cfg.ListenAddr = v
	}
	if raw.Server.APIPrefix != nil {
		cfg.APIPrefix = normalizeAPIPrefix(*raw.Server.APIPrefix)
	} else {
		cfg.APIPrefix = normalizeAPIPrefix(cfg.APIPrefix)
	}

	if raw.Storage.DBPath != nil {
		v := strings.TrimSpace(*raw.Storage.DBPath)
		if v == "" {
			return Config{}, errors.New("storage.db_path must not be empty")
		}
		cfg.DBPath = v
	}

	if raw.Security.StatsSalt == nil || strings.TrimSpace(*raw.Security.StatsSalt) == "" {
		return Config{}, errors.New("security.stats_salt is required and must not be empty")
	}
	cfg.StatsSalt = strings.TrimSpace(*raw.Security.StatsSalt)

	if raw.Security.AllowedOrigins != nil {
		cfg.AllowedOrigins = normalizeOrigins(*raw.Security.AllowedOrigins)
	}
	if raw.Security.IPHeader != nil {
		cfg.IPHeader = strings.TrimSpace(*raw.Security.IPHeader)
	}

	if raw.Guard.CooldownDuration != nil {
		d, err := parseDuration("guard.cooldown_duration", *raw.Guard.CooldownDuration, true)
		if err != nil {
			return Config{}, err
		}
		cfg.CooldownDuration = d
	}
	if raw.Guard.RateLimitRPS != nil {
		if *raw.Guard.RateLimitRPS <= 0 {
			return Config{}, errors.New("guard.rate_limit_rps must be > 0")
		}
		cfg.RateLimitRPS = *raw.Guard.RateLimitRPS
	}
	if raw.Guard.RateLimitBurst != nil {
		if *raw.Guard.RateLimitBurst < 1 {
			return Config{}, errors.New("guard.rate_limit_burst must be >= 1")
		}
		cfg.RateLimitBurst = *raw.Guard.RateLimitBurst
	}

	if raw.Cache.TTL != nil {
		d, err := parseDuration("cache.ttl", *raw.Cache.TTL, true)
		if err != nil {
			return Config{}, err
		}
		cfg.CacheTTL = d
	}

	if raw.Manifest.Path != nil {
		cfg.ManifestPath = strings.TrimSpace(*raw.Manifest.Path)
	}
	if raw.Manifest.ReloadInterval != nil {
		d, err := parseDuration("manifest.reload_interval", *raw.Manifest.ReloadInterval, false)
		if err != nil {
			return Config{}, err
		}
		cfg.ManifestReloadInterval = d
	}
	if raw.Manifest.AllowedPathPrefixes != nil {
		cfg.AllowedPathPrefixes = normalizePrefixes(*raw.Manifest.AllowedPathPrefixes)
	}
	if raw.Manifest.Strict != nil {
		cfg.StrictManifest = *raw.Manifest.Strict
	}

	if raw.Ranking.HotLimit != nil {
		if *raw.Ranking.HotLimit < 0 {
			return Config{}, errors.New("ranking.hot_limit must be >= 0")
		}
		cfg.HotLimit = *raw.Ranking.HotLimit
	}
	if raw.Ranking.ColdLimit != nil {
		if *raw.Ranking.ColdLimit < 0 {
			return Config{}, errors.New("ranking.cold_limit must be >= 0")
		}
		cfg.ColdLimit = *raw.Ranking.ColdLimit
	}
	if raw.Ranking.MaxRankLimit != nil {
		if *raw.Ranking.MaxRankLimit < 1 {
			return Config{}, errors.New("ranking.max_rank_limit must be >= 1")
		}
		cfg.MaxRankLimit = *raw.Ranking.MaxRankLimit
	}
	if cfg.HotLimit > cfg.MaxRankLimit {
		cfg.MaxRankLimit = cfg.HotLimit
	}
	if cfg.ColdLimit > cfg.MaxRankLimit {
		cfg.MaxRankLimit = cfg.ColdLimit
	}
	if raw.Ranking.ColdIncludeZero != nil {
		cfg.ColdIncludeZero = *raw.Ranking.ColdIncludeZero
	}

	return cfg, nil
}

func normalizeAPIPrefix(prefix string) string {
	prefix = strings.TrimSpace(prefix)
	if prefix == "" || prefix == "/" {
		return "/"
	}
	if !strings.HasPrefix(prefix, "/") {
		prefix = "/" + prefix
	}
	prefix = strings.TrimRight(prefix, "/")
	if prefix == "" {
		return "/"
	}
	return prefix
}

func normalizeOrigins(raw []string) []string {
	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, p := range raw {
		p = strings.ToLower(strings.TrimRight(strings.TrimSpace(p), "/"))
		if p == "" {
			continue
		}
		if _, exists := seen[p]; exists {
			continue
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	return out
}

func normalizePrefixes(raw []string) []string {
	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, p := range raw {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if !strings.HasPrefix(p, "/") {
			p = "/" + p
		}
		if _, exists := seen[p]; exists {
			continue
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	return out
}

func parseDuration(key, raw string, allowZero bool) (time.Duration, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return 0, fmt.Errorf("%s must not be empty", key)
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return 0, fmt.Errorf("invalid %s: %w", key, err)
	}
	if allowZero {
		if d < 0 {
			return 0, fmt.Errorf("%s must be >= 0", key)
		}
	} else if d <= 0 {
		return 0, fmt.Errorf("%s must be > 0", key)
	}
	return d, nil
}
