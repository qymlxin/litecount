package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const schemaSQL = `
CREATE TABLE IF NOT EXISTS site_stats (
  id         INTEGER PRIMARY KEY CHECK (id = 1),
  total_pv   INTEGER NOT NULL DEFAULT 0,
  total_uv   INTEGER NOT NULL DEFAULT 0,
  updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS page_stats (
  path       TEXT PRIMARY KEY,
  pv         INTEGER NOT NULL DEFAULT 0,
  uv         INTEGER NOT NULL DEFAULT 0,
  updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS site_visitors (
  visitor_hash TEXT PRIMARY KEY,
  first_seen   INTEGER NOT NULL,
  last_seen    INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS page_visitors (
  path         TEXT NOT NULL,
  visitor_hash TEXT NOT NULL,
  first_seen   INTEGER NOT NULL,
  PRIMARY KEY (path, visitor_hash)
);

CREATE TABLE IF NOT EXISTS daily_stats (
  day TEXT PRIMARY KEY,
  pv  INTEGER NOT NULL DEFAULT 0,
  uv  INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_page_stats_pv ON page_stats(pv DESC, path ASC);
`

// HitStats holds site-wide and single-page PV/UV counters.
type HitStats struct {
	SitePV int64 `json:"site_pv"`
	SiteUV int64 `json:"site_uv"`
	PagePV int64 `json:"page_pv"`
	PageUV int64 `json:"page_uv"`
}

// PageRow represents a single row in page_stats.
type PageRow struct {
	Path string
	PV   int64
	UV   int64
}

// OverviewRaw holds raw site counters and all persisted page rows.
type OverviewRaw struct {
	SitePV int64
	SiteUV int64
	Pages  []PageRow
}

// Store manages the SQLite WAL database with serialized write access.
type Store struct {
	db *sql.DB
}

// Open initializes the SQLite database, sets WAL pragmas, creates tables, and ensures the site_stats row exists.
func Open(dbPath string) (*Store, error) {
	if dbPath == "" {
		return nil, errors.New("dbPath must not be empty")
	}
	if dbPath != ":memory:" && !strings.HasPrefix(dbPath, "file::memory:") {
		dir := filepath.Dir(dbPath)
		if dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, fmt.Errorf("create db directory: %w", err)
			}
		}
	}

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}

	// Single connection serializes writes cleanly and eliminates SQLITE_BUSY under concurrent traffic.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)

	pragmas := []string{
		"PRAGMA journal_mode=WAL;",
		"PRAGMA busy_timeout=5000;",
		"PRAGMA synchronous=NORMAL;",
		"PRAGMA temp_store=MEMORY;",
	}
	for _, p := range pragmas {
		if _, err := db.Exec(p); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("exec %q: %w", p, err)
		}
	}

	if _, err := db.Exec(schemaSQL); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("init schema: %w", err)
	}

	nowUnix := time.Now().UTC().Unix()
	if _, err := db.Exec(
		`INSERT OR IGNORE INTO site_stats (id, total_pv, total_uv, updated_at) VALUES (1, 0, 0, ?);`,
		nowUnix,
	); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("init site_stats row: %w", err)
	}

	return &Store{db: db}, nil
}

// DB returns the underlying *sql.DB (primarily for diagnostics and tests).
func (s *Store) DB() *sql.DB {
	return s.db
}

// Ping verifies database connectivity.
func (s *Store) Ping(ctx context.Context) error {
	var one int
	return s.db.QueryRowContext(ctx, "SELECT 1;").Scan(&one)
}

// Close closes the database connection cleanly.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// RecordHit atomically records a valid page hit across site_stats, page_stats,
// site_visitors, page_visitors, and daily_stats inside one transaction.
func (s *Store) RecordHit(ctx context.Context, path, visitorHash string, now time.Time) (HitStats, error) {
	ts := now.UTC().Unix()
	day := now.UTC().Format("2006-01-02")

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return HitStats{}, fmt.Errorf("begin tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	res, err := tx.ExecContext(ctx,
		`INSERT OR IGNORE INTO site_visitors (visitor_hash, first_seen, last_seen) VALUES (?, ?, ?);`,
		visitorHash, ts, ts,
	)
	if err != nil {
		return HitStats{}, fmt.Errorf("insert site_visitors: %w", err)
	}
	siteInserted, err := res.RowsAffected()
	if err != nil {
		return HitStats{}, fmt.Errorf("site_visitors rows affected: %w", err)
	}
	var siteUVDelta int64
	if siteInserted == 1 {
		siteUVDelta = 1
	} else {
		if _, err := tx.ExecContext(ctx,
			`UPDATE site_visitors SET last_seen = ? WHERE visitor_hash = ?;`,
			ts, visitorHash,
		); err != nil {
			return HitStats{}, fmt.Errorf("update site_visitors: %w", err)
		}
	}

	res, err = tx.ExecContext(ctx,
		`INSERT OR IGNORE INTO page_visitors (path, visitor_hash, first_seen) VALUES (?, ?, ?);`,
		path, visitorHash, ts,
	)
	if err != nil {
		return HitStats{}, fmt.Errorf("insert page_visitors: %w", err)
	}
	pageInserted, err := res.RowsAffected()
	if err != nil {
		return HitStats{}, fmt.Errorf("page_visitors rows affected: %w", err)
	}
	var pageUVDelta int64
	if pageInserted == 1 {
		pageUVDelta = 1
	}

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO site_stats (id, total_pv, total_uv, updated_at) VALUES (1, 1, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET
		   total_pv = total_pv + 1,
		   total_uv = total_uv + excluded.total_uv,
		   updated_at = excluded.updated_at;`,
		siteUVDelta, ts,
	); err != nil {
		return HitStats{}, fmt.Errorf("upsert site_stats: %w", err)
	}

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO page_stats (path, pv, uv, updated_at) VALUES (?, 1, ?, ?)
		 ON CONFLICT(path) DO UPDATE SET
		   pv = pv + 1,
		   uv = uv + excluded.uv,
		   updated_at = excluded.updated_at;`,
		path, pageUVDelta, ts,
	); err != nil {
		return HitStats{}, fmt.Errorf("upsert page_stats: %w", err)
	}

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO daily_stats (day, pv, uv) VALUES (?, 1, ?)
		 ON CONFLICT(day) DO UPDATE SET
		   pv = pv + 1,
		   uv = uv + excluded.uv;`,
		day, siteUVDelta,
	); err != nil {
		return HitStats{}, fmt.Errorf("upsert daily_stats: %w", err)
	}

	stats, err := queryHitStats(ctx, tx, path)
	if err != nil {
		return HitStats{}, err
	}

	if err := tx.Commit(); err != nil {
		return HitStats{}, fmt.Errorf("commit tx: %w", err)
	}
	return stats, nil
}

// GetHitStats returns current site and page counters without mutating any state.
func (s *Store) GetHitStats(ctx context.Context, path string) (HitStats, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return HitStats{}, fmt.Errorf("begin read tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()
	return queryHitStats(ctx, tx, path)
}

func queryHitStats(ctx context.Context, tx *sql.Tx, path string) (HitStats, error) {
	var stats HitStats
	err := tx.QueryRowContext(ctx, `SELECT total_pv, total_uv FROM site_stats WHERE id = 1;`).
		Scan(&stats.SitePV, &stats.SiteUV)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return HitStats{}, fmt.Errorf("query site_stats: %w", err)
	}

	err = tx.QueryRowContext(ctx, `SELECT pv, uv FROM page_stats WHERE path = ?;`, path).
		Scan(&stats.PagePV, &stats.PageUV)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return HitStats{}, fmt.Errorf("query page_stats: %w", err)
	}
	return stats, nil
}

// GetOverviewRaw returns a consistent snapshot of site totals and all page_stats rows.
func (s *Store) GetOverviewRaw(ctx context.Context) (OverviewRaw, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return OverviewRaw{}, fmt.Errorf("begin overview tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	var out OverviewRaw
	err = tx.QueryRowContext(ctx, `SELECT total_pv, total_uv FROM site_stats WHERE id = 1;`).
		Scan(&out.SitePV, &out.SiteUV)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return OverviewRaw{}, fmt.Errorf("query site_stats: %w", err)
	}

	rows, err := tx.QueryContext(ctx, `SELECT path, pv, uv FROM page_stats;`)
	if err != nil {
		return OverviewRaw{}, fmt.Errorf("query page_stats: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var r PageRow
		if err := rows.Scan(&r.Path, &r.PV, &r.UV); err != nil {
			return OverviewRaw{}, fmt.Errorf("scan page_stats: %w", err)
		}
		out.Pages = append(out.Pages, r)
	}
	if err := rows.Err(); err != nil {
		return OverviewRaw{}, fmt.Errorf("iterate page_stats: %w", err)
	}
	return out, nil
}
