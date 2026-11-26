package manifest

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"litecount/internal/guard"
)

// Item represents an entry in the external content manifest JSON array.
type Item struct {
	Permalink string `json:"permalink"`
	Title     string `json:"title"`
}

// Entry is a normalized, validated manifest article entry.
type Entry struct {
	Path  string
	Title string
}

// Snapshot holds an immutable view of the loaded content manifest.
type Snapshot struct {
	Entries []Entry
	ByPath  map[string]Entry
	ModTime time.Time
	Size    int64
}

// Manager loads and periodically hot-reloads a JSON content manifest by file mtime/size.
type Manager struct {
	path           string
	reloadInterval time.Duration
	snap           atomic.Pointer[Snapshot]
	onReload       func()
	logger         *slog.Logger
	stopCh         chan struct{}
	wg             sync.WaitGroup
}

// New creates a Manager, performs an initial synchronous load, and starts background hot-reload polling.
func New(path string, reloadInterval time.Duration, onReload func(), logger *slog.Logger) (*Manager, error) {
	if logger == nil {
		logger = slog.Default()
	}
	m := &Manager{
		path:           path,
		reloadInterval: reloadInterval,
		onReload:       onReload,
		logger:         logger,
		stopCh:         make(chan struct{}),
	}

	snap, err := m.loadFile()
	if err != nil {
		return nil, err
	}
	m.snap.Store(snap)

	if reloadInterval > 0 {
		m.wg.Add(1)
		go m.watchLoop()
	}
	return m, nil
}

func (m *Manager) watchLoop() {
	defer m.wg.Done()
	ticker := time.NewTicker(m.reloadInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			if reloaded, err := m.ReloadIfChanged(); err != nil {
				m.logger.Warn("manifest reload failed; keeping previous snapshot", "path", m.path, "error", err)
			} else if reloaded {
				m.logger.Info("manifest hot-reloaded", "path", m.path, "entries", len(m.Snapshot().Entries))
			}
		case <-m.stopCh:
			return
		}
	}
}

// ReloadIfChanged stats the manifest file and reloads it only when mtime or size changed.
func (m *Manager) ReloadIfChanged() (bool, error) {
	info, err := os.Stat(m.path)
	if err != nil {
		return false, err
	}
	cur := m.snap.Load()
	if cur != nil && info.ModTime().Equal(cur.ModTime) && info.Size() == cur.Size {
		return false, nil
	}

	snap, err := m.loadFile()
	if err != nil {
		return false, err
	}
	m.snap.Store(snap)
	if m.onReload != nil {
		m.onReload()
	}
	return true, nil
}

func (m *Manager) loadFile() (*Snapshot, error) {
	info, err := os.Stat(m.path)
	if err != nil {
		return nil, fmt.Errorf("stat manifest %q: %w", m.path, err)
	}
	data, err := os.ReadFile(m.path)
	if err != nil {
		return nil, fmt.Errorf("read manifest %q: %w", m.path, err)
	}
	var items []Item
	if err := json.Unmarshal(data, &items); err != nil {
		return nil, fmt.Errorf("parse manifest %q: %w", m.path, err)
	}

	entries := make([]Entry, 0, len(items))
	byPath := make(map[string]Entry, len(items))
	for _, it := range items {
		norm, err := guard.NormalizePath(it.Permalink)
		if err != nil {
			m.logger.Warn("skipping invalid manifest permalink", "permalink", it.Permalink, "error", err)
			continue
		}
		if _, exists := byPath[norm]; exists {
			continue
		}
		entry := Entry{
			Path:  norm,
			Title: strings.TrimSpace(it.Title),
		}
		entries = append(entries, entry)
		byPath[norm] = entry
	}

	return &Snapshot{
		Entries: entries,
		ByPath:  byPath,
		ModTime: info.ModTime(),
		Size:    info.Size(),
	}, nil
}

// Snapshot returns the current immutable manifest snapshot.
func (m *Manager) Snapshot() *Snapshot {
	if m == nil {
		return nil
	}
	return m.snap.Load()
}

// Has reports whether normalized path is present in the manifest.
func (m *Manager) Has(path string) bool {
	snap := m.Snapshot()
	if snap == nil {
		return false
	}
	_, ok := snap.ByPath[path]
	return ok
}

// Close stops the background hot-reload goroutine and waits for it to exit.
func (m *Manager) Close() {
	if m == nil {
		return
	}
	select {
	case <-m.stopCh:
		return
	default:
		close(m.stopCh)
	}
	m.wg.Wait()
}
