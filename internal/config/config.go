package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds all runtime settings loaded from environment variables.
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

// Load reads configuration from the process environment.
func Load() (Config, error) {
	return LoadFrom(os.LookupEnv)
}

// LoadFrom reads configuration using the provided environment lookup function.
func LoadFrom(lookup func(string) (string, bool)) (Config, error) {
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

	if v, ok := getTrimmed(lookup, "LISTEN_ADDR"); ok {
		cfg.ListenAddr = v
	}
	if v, ok := getTrimmed(lookup, "API_PREFIX"); ok {
		cfg.APIPrefix = normalizeAPIPrefix(v)
	} else {
		cfg.APIPrefix = normalizeAPIPrefix(cfg.APIPrefix)
	}
	if v, ok := getTrimmed(lookup, "DB_PATH"); ok {
		cfg.DBPath = v
	}

	salt, ok := getTrimmed(lookup, "STATS_SALT")
	if !ok {
		return Config{}, errors.New("STATS_SALT is required and must not be empty")
	}
	cfg.StatsSalt = salt

	if v, exists := lookup("ALLOWED_ORIGINS"); exists {
		cfg.AllowedOrigins = parseOrigins(v)
	}
	if v, exists := lookup("IP_HEADER"); exists {
		cfg.IPHeader = strings.TrimSpace(v)
	}
	if v, ok := getTrimmed(lookup, "MANIFEST_PATH"); ok {
		cfg.ManifestPath = v
	}
	if v, exists := lookup("ALLOWED_PATH_PREFIXES"); exists {
		cfg.AllowedPathPrefixes = parsePrefixes(v)
	}

	var err error
	if cfg.CooldownDuration, err = parseDuration(lookup, "COOLDOWN_DURATION", cfg.CooldownDuration, true); err != nil {
		return Config{}, err
	}
	if cfg.CacheTTL, err = parseDuration(lookup, "CACHE_TTL", cfg.CacheTTL, true); err != nil {
		return Config{}, err
	}
	if cfg.ManifestReloadInterval, err = parseDuration(lookup, "MANIFEST_RELOAD_INTERVAL", cfg.ManifestReloadInterval, false); err != nil {
		return Config{}, err
	}

	if cfg.StrictManifest, err = parseBool(lookup, "STRICT_MANIFEST", cfg.StrictManifest); err != nil {
		return Config{}, err
	}
	if cfg.ColdIncludeZero, err = parseBool(lookup, "COLD_INCLUDE_ZERO", cfg.ColdIncludeZero); err != nil {
		return Config{}, err
	}

	if cfg.HotLimit, err = parseInt(lookup, "HOT_LIMIT", cfg.HotLimit, 0); err != nil {
		return Config{}, err
	}
	if cfg.ColdLimit, err = parseInt(lookup, "COLD_LIMIT", cfg.ColdLimit, 0); err != nil {
		return Config{}, err
	}
	if cfg.MaxRankLimit, err = parseInt(lookup, "MAX_RANK_LIMIT", cfg.MaxRankLimit, 1); err != nil {
		return Config{}, err
	}
	if cfg.HotLimit > cfg.MaxRankLimit {
		cfg.MaxRankLimit = cfg.HotLimit
	}
	if cfg.ColdLimit > cfg.MaxRankLimit {
		cfg.MaxRankLimit = cfg.ColdLimit
	}

	if cfg.RateLimitRPS, err = parsePositiveFloat(lookup, "RATE_LIMIT_RPS", cfg.RateLimitRPS); err != nil {
		return Config{}, err
	}
	if cfg.RateLimitBurst, err = parseInt(lookup, "RATE_LIMIT_BURST", cfg.RateLimitBurst, 1); err != nil {
		return Config{}, err
	}

	return cfg, nil
}

func getTrimmed(lookup func(string) (string, bool), key string) (string, bool) {
	v, ok := lookup(key)
	if !ok {
		return "", false
	}
	v = strings.TrimSpace(v)
	if v == "" {
		return "", false
	}
	return v, true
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

func parseOrigins(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	seen := make(map[string]struct{}, len(parts))
	for _, p := range parts {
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

func parsePrefixes(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	seen := make(map[string]struct{}, len(parts))
	for _, p := range parts {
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

func parseDuration(lookup func(string) (string, bool), key string, def time.Duration, allowZero bool) (time.Duration, error) {
	v, ok := getTrimmed(lookup, key)
	if !ok {
		return def, nil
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

func parseBool(lookup func(string) (string, bool), key string, def bool) (bool, error) {
	v, ok := getTrimmed(lookup, key)
	if !ok {
		return def, nil
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return false, fmt.Errorf("invalid %s: %w", key, err)
	}
	return b, nil
}

func parseInt(lookup func(string) (string, bool), key string, def int, minVal int) (int, error) {
	v, ok := getTrimmed(lookup, key)
	if !ok {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("invalid %s: %w", key, err)
	}
	if n < minVal {
		return 0, fmt.Errorf("%s must be >= %d", key, minVal)
	}
	return n, nil
}

func parsePositiveFloat(lookup func(string) (string, bool), key string, def float64) (float64, error) {
	v, ok := getTrimmed(lookup, key)
	if !ok {
		return def, nil
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid %s: %w", key, err)
	}
	if f <= 0 {
		return 0, fmt.Errorf("%s must be > 0", key)
	}
	return f, nil
}
