package manifest

import (
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestManagerLoadAndHotReload(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "manifest.json")

	initial := `[
		{"permalink": "/posts/a", "title": "Post A"},
		{"permalink": "/posts/a/", "title": "Duplicate A"},
		{"permalink": "/posts/b/?ref=1", "title": "Post B"},
		{"permalink": "../bad", "title": "Invalid"}
	]`
	if err := os.WriteFile(path, []byte(initial), 0o644); err != nil {
		t.Fatalf("write initial manifest: %v", err)
	}

	var reloadCount atomic.Int32
	mgr, err := New(path, 0, func() {
		reloadCount.Add(1)
	}, nil)
	if err != nil {
		t.Fatalf("New manifest manager: %v", err)
	}
	defer mgr.Close()

	snap := mgr.Snapshot()
	if len(snap.Entries) != 2 {
		t.Fatalf("len(Entries) = %d, want 2", len(snap.Entries))
	}
	if !mgr.Has("/posts/a/") || !mgr.Has("/posts/b/") {
		t.Fatal("expected normalized /posts/a/ and /posts/b/ in manifest")
	}
	if snap.ByPath["/posts/a/"].Title != "Post A" {
		t.Fatalf("title = %q, want Post A", snap.ByPath["/posts/a/"].Title)
	}

	// Unchanged file should not reload.
	reloaded, err := mgr.ReloadIfChanged()
	if err != nil || reloaded {
		t.Fatalf("expected no reload on unchanged file, got reloaded=%v err=%v", reloaded, err)
	}

	// Corrupt update should fail reload and keep previous valid snapshot.
	if err := os.WriteFile(path, []byte("{broken json"), 0o644); err != nil {
		t.Fatalf("write corrupt manifest: %v", err)
	}
	newTime := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(path, newTime, newTime)
	if _, err := mgr.ReloadIfChanged(); err == nil {
		t.Fatal("expected error when reloading corrupt JSON")
	}
	if len(mgr.Snapshot().Entries) != 2 {
		t.Fatal("expected previous valid snapshot to be preserved")
	}

	// Valid update should swap snapshot and invoke onReload.
	updated := `[
		{"permalink": "/posts/c/", "title": "Post C"}
	]`
	if err := os.WriteFile(path, []byte(updated), 0o644); err != nil {
		t.Fatalf("write updated manifest: %v", err)
	}
	newTime = newTime.Add(2 * time.Second)
	_ = os.Chtimes(path, newTime, newTime)
	reloaded, err = mgr.ReloadIfChanged()
	if err != nil || !reloaded {
		t.Fatalf("expected reload=true err=nil, got reloaded=%v err=%v", reloaded, err)
	}
	if reloadCount.Load() != 1 {
		t.Fatalf("reloadCount = %d, want 1", reloadCount.Load())
	}
	if mgr.Has("/posts/a/") || !mgr.Has("/posts/c/") {
		t.Fatal("expected updated manifest entries after reload")
	}
}
