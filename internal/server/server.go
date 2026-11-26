package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"litecount/internal/config"
	"litecount/internal/guard"
	"litecount/internal/manifest"
	"litecount/internal/store"
	"litecount/web"
)

const maxHitBodyBytes = 1024

// Dependencies bundles runtime collaborators needed by the HTTP Server.
type Dependencies struct {
	Config      config.Config
	Store       *store.Store
	Manifest    *manifest.Manager
	Cooldown    *guard.Cooldown
	RateLimiter *guard.IPRateLimiter
	Cache       *OverviewCache
	Logger      *slog.Logger
	Now         func() time.Time
}

// Server exposes the litecount HTTP endpoints.
type Server struct {
	cfg         config.Config
	store       *store.Store
	manifest    *manifest.Manager
	cooldown    *guard.Cooldown
	rateLimiter *guard.IPRateLimiter
	origins     *guard.OriginChecker
	cache       *OverviewCache
	logger      *slog.Logger
	now         func() time.Time
	sdkETag     string
	handler     http.Handler
}

// New constructs a configured HTTP Server with Go 1.22+ method routing and recovery middleware.
func New(deps Dependencies) *Server {
	logger := deps.Logger
	if logger == nil {
		logger = slog.Default()
	}
	nowFn := deps.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	sum := sha256.Sum256(web.SDK)
	etag := `"` + hex.EncodeToString(sum[:8]) + `"`

	s := &Server{
		cfg:         deps.Config,
		store:       deps.Store,
		manifest:    deps.Manifest,
		cooldown:    deps.Cooldown,
		rateLimiter: deps.RateLimiter,
		origins:     guard.NewOriginChecker(deps.Config.AllowedOrigins),
		cache:       deps.Cache,
		logger:      logger,
		now:         nowFn,
		sdkETag:     etag,
	}

	mux := http.NewServeMux()
	prefix := strings.TrimRight(deps.Config.APIPrefix, "/")
	mux.HandleFunc("POST "+prefix+"/hit", s.handleHit)
	mux.HandleFunc("OPTIONS "+prefix+"/hit", s.handleOptions)
	mux.HandleFunc("GET "+prefix+"/overview", s.handleOverview)
	mux.HandleFunc("OPTIONS "+prefix+"/overview", s.handleOptions)
	mux.HandleFunc("GET "+prefix+"/health", s.handleHealth)
	mux.HandleFunc("GET "+prefix+"/sdk.js", s.handleSDK)

	s.handler = s.recoverMiddleware(mux)
	return s
}

// Handler returns the root http.Handler.
func (s *Server) Handler() http.Handler {
	return s.handler
}

func (s *Server) recoverMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				s.logger.Error("http handler panic", "panic", rec, "path", r.URL.Path, "stack", string(debug.Stack()))
				writeError(w, http.StatusInternalServerError, "internal server error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleOptions(w http.ResponseWriter, r *http.Request) {
	if s.origins.Enabled() && !s.origins.ApplyCORS(w, r) {
		writeError(w, http.StatusForbidden, "origin not allowed")
		return
	}
	if !s.origins.Enabled() && r.Header.Get("Origin") != "" {
		s.origins.ApplyCORS(w, r)
	}
	w.WriteHeader(http.StatusNoContent)
}

type hitRequest struct {
	Path string `json:"path"`
}

func (s *Server) handleHit(w http.ResponseWriter, r *http.Request) {
	ip := guard.ExtractIP(r, s.cfg.IPHeader)
	if !s.rateLimiter.Allow(ip) {
		w.Header().Set("Retry-After", "1")
		writeError(w, http.StatusTooManyRequests, "rate limit exceeded")
		return
	}

	if !s.origins.CheckHitRequest(r) {
		writeError(w, http.StatusForbidden, "origin not allowed")
		return
	}
	s.origins.ApplyCORS(w, r)

	r.Body = http.MaxBytesReader(w, r.Body, maxHitBodyBytes)
	defer r.Body.Close()

	var req hitRequest
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(&req); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, http.StatusRequestEntityTooLarge, "request body too large")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	normPath, err := guard.NormalizePath(req.Path)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	if s.cfg.StrictManifest && !s.isStrictPathAllowed(normPath) {
		writeError(w, http.StatusForbidden, "path not allowed")
		return
	}

	ua := r.UserAgent()
	if guard.IsBot(ua) || guard.IsPrefetch(r.Header) {
		stats, err := s.store.GetHitStats(r.Context(), normPath)
		if err != nil {
			s.logger.Error("read stats for filtered hit failed", "path", normPath, "error", err)
			writeError(w, http.StatusInternalServerError, "database error")
			return
		}
		writeJSON(w, http.StatusOK, stats)
		return
	}

	visitorHash := guard.VisitorHash(s.cfg.StatsSalt, ip, ua)
	cooldownKey := visitorHash + "|" + normPath
	if !s.cooldown.Allow(cooldownKey) {
		stats, err := s.store.GetHitStats(r.Context(), normPath)
		if err != nil {
			s.logger.Error("read stats for cooldown hit failed", "path", normPath, "error", err)
			writeError(w, http.StatusInternalServerError, "database error")
			return
		}
		writeJSON(w, http.StatusOK, stats)
		return
	}

	stats, err := s.store.RecordHit(r.Context(), normPath, visitorHash, s.now())
	if err != nil {
		s.cooldown.Revert(cooldownKey)
		s.logger.Error("record hit failed", "path", normPath, "error", err)
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}
	writeJSON(w, http.StatusOK, stats)
}

func (s *Server) isStrictPathAllowed(normPath string) bool {
	if normPath == "/" {
		return true
	}
	if s.manifest != nil {
		return s.manifest.Has(normPath)
	}
	return MatchesAnyPrefix(normPath, s.cfg.AllowedPathPrefixes)
}

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	ip := guard.ExtractIP(r, s.cfg.IPHeader)
	if !s.rateLimiter.Allow(ip) {
		w.Header().Set("Retry-After", "1")
		writeError(w, http.StatusTooManyRequests, "rate limit exceeded")
		return
	}
	if s.origins.Enabled() && r.Header.Get("Origin") != "" && !s.origins.ApplyCORS(w, r) {
		writeError(w, http.StatusForbidden, "origin not allowed")
		return
	}
	if !s.origins.Enabled() && r.Header.Get("Origin") != "" {
		s.origins.ApplyCORS(w, r)
	}

	hot, err := s.parseLimitParam(r, "hot", s.cfg.HotLimit)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	cold, err := s.parseLimitParam(r, "cold", s.cfg.ColdLimit)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	payload, err := s.cache.Get(r.Context(), hot, cold)
	if err != nil {
		s.logger.Error("build overview failed", "error", err)
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(payload)
}

func (s *Server) parseLimitParam(r *http.Request, name string, def int) (int, error) {
	raw := strings.TrimSpace(r.URL.Query().Get(name))
	if raw == "" {
		return def, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return 0, errors.New("invalid " + name + " parameter")
	}
	if n > s.cfg.MaxRankLimit {
		n = s.cfg.MaxRankLimit
	}
	return n, nil
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if err := s.store.Ping(r.Context()); err != nil {
		s.logger.Error("health check failed", "error", err)
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"status": "error",
			"error":  "database unavailable",
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleSDK(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.Header().Set("ETag", s.sdkETag)
	if match := strings.TrimSpace(r.Header.Get("If-None-Match")); match == s.sdkETag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(web.SDK)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		http.Error(w, `{"error":"encode error"}`, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
