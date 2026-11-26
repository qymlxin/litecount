package store

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestOpenPragmasAndTransactionalConsistency(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "stats.db")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	var journalMode string
	if err := st.DB().QueryRow("PRAGMA journal_mode;").Scan(&journalMode); err != nil {
		t.Fatalf("query journal_mode: %v", err)
	}
	if journalMode != "wal" {
		t.Fatalf("journal_mode = %q, want wal", journalMode)
	}

	var busyTimeout int
	if err := st.DB().QueryRow("PRAGMA busy_timeout;").Scan(&busyTimeout); err != nil {
		t.Fatalf("query busy_timeout: %v", err)
	}
	if busyTimeout != 5000 {
		t.Fatalf("busy_timeout = %d, want 5000", busyTimeout)
	}

	ctx := context.Background()
	day1 := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)

	// 1. Visitor v1 hits /posts/a/ -> site 1/1, page_a 1/1
	s1, err := st.RecordHit(ctx, "/posts/a/", "v1", day1)
	if err != nil {
		t.Fatalf("RecordHit 1: %v", err)
	}
	if s1 != (HitStats{SitePV: 1, SiteUV: 1, PagePV: 1, PageUV: 1}) {
		t.Fatalf("hit 1 stats = %+v", s1)
	}

	// 2. Visitor v1 hits /posts/a/ again -> site 2/1, page_a 2/1
	s2, err := st.RecordHit(ctx, "/posts/a/", "v1", day1.Add(time.Minute))
	if err != nil {
		t.Fatalf("RecordHit 2: %v", err)
	}
	if s2 != (HitStats{SitePV: 2, SiteUV: 1, PagePV: 2, PageUV: 1}) {
		t.Fatalf("hit 2 stats = %+v", s2)
	}

	// 3. Visitor v1 hits /posts/b/ -> site 3/1, page_b 1/1
	s3, err := st.RecordHit(ctx, "/posts/b/", "v1", day1.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("RecordHit 3: %v", err)
	}
	if s3 != (HitStats{SitePV: 3, SiteUV: 1, PagePV: 1, PageUV: 1}) {
		t.Fatalf("hit 3 stats = %+v", s3)
	}

	// 4. Visitor v2 hits /posts/a/ -> site 4/2, page_a 3/2
	s4, err := st.RecordHit(ctx, "/posts/a/", "v2", day1.Add(3*time.Minute))
	if err != nil {
		t.Fatalf("RecordHit 4: %v", err)
	}
	if s4 != (HitStats{SitePV: 4, SiteUV: 2, PagePV: 3, PageUV: 2}) {
		t.Fatalf("hit 4 stats = %+v", s4)
	}

	// Verify daily_stats consistency.
	var dailyPV, dailyUV int64
	if err := st.DB().QueryRow(`SELECT pv, uv FROM daily_stats WHERE day = '2026-06-01';`).Scan(&dailyPV, &dailyUV); err != nil {
		t.Fatalf("query daily_stats: %v", err)
	}
	if dailyPV != 4 || dailyUV != 2 {
		t.Fatalf("daily_stats = (%d, %d), want (4, 2)", dailyPV, dailyUV)
	}

	// Verify GetOverviewRaw consistency.
	raw, err := st.GetOverviewRaw(ctx)
	if err != nil {
		t.Fatalf("GetOverviewRaw: %v", err)
	}
	if raw.SitePV != 4 || raw.SiteUV != 2 || len(raw.Pages) != 2 {
		t.Fatalf("unexpected GetOverviewRaw: %+v", raw)
	}
}

func TestConcurrentHitsNoSQLiteBusy(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "concurrent.db")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	const workers = 40
	const hitsPerWorker = 15

	var wg sync.WaitGroup
	errCh := make(chan error, workers*(hitsPerWorker+2))
	ctx := context.Background()
	now := time.Date(2026, 6, 2, 8, 0, 0, 0, time.UTC)

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			visitor := fmt.Sprintf("visitor-%02d", id%10)
			for i := 0; i < hitsPerWorker; i++ {
				path := fmt.Sprintf("/posts/p-%d/", i%3)
				if _, err := st.RecordHit(ctx, path, visitor, now); err != nil {
					errCh <- err
					return
				}
				if i%5 == 0 {
					if _, err := st.GetOverviewRaw(ctx); err != nil {
						errCh <- err
						return
					}
				}
			}
		}(w)
	}

	wg.Wait()
	close(errCh)

	for err := range errCh {
		t.Fatalf("concurrent store operation error: %v", err)
	}

	raw, err := st.GetOverviewRaw(ctx)
	if err != nil {
		t.Fatalf("GetOverviewRaw: %v", err)
	}
	wantPV := int64(workers * hitsPerWorker)
	if raw.SitePV != wantPV || raw.SiteUV != 10 {
		t.Fatalf("final counts = (pv=%d, uv=%d), want (pv=%d, uv=10)", raw.SitePV, raw.SiteUV, wantPV)
	}
}
