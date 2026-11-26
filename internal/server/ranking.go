package server

import (
	"sort"
	"strings"

	"litecount/internal/manifest"
	"litecount/internal/store"
)

// RankItem represents a single entry in the hot or cold ranking list.
type RankItem struct {
	Path  string `json:"path"`
	Title string `json:"title,omitempty"`
	PV    int64  `json:"pv"`
	UV    int64  `json:"uv"`
}

// OverviewResponse matches the GET /api/s/overview JSON contract.
type OverviewResponse struct {
	SitePV int64            `json:"site_pv"`
	SiteUV int64            `json:"site_uv"`
	Hot    []RankItem       `json:"hot"`
	Cold   []RankItem       `json:"cold"`
	Pages  map[string]int64 `json:"pages"`
}

// MatchesAnyPrefix reports whether normalized path starts with at least one prefix.
func MatchesAnyPrefix(path string, prefixes []string) bool {
	for _, p := range prefixes {
		if p != "" && strings.HasPrefix(path, p) {
			return true
		}
	}
	return false
}

// BuildOverview computes hot/cold rankings and page PV map from raw store rows
// and an optional manifest snapshot.
func BuildOverview(
	raw store.OverviewRaw,
	snap *manifest.Snapshot,
	allowedPrefixes []string,
	hotLimit int,
	coldLimit int,
	coldIncludeZero bool,
) OverviewResponse {
	pageByPath := make(map[string]store.PageRow, len(raw.Pages))
	for _, row := range raw.Pages {
		pageByPath[row.Path] = row
	}

	var candidates []RankItem
	pages := make(map[string]int64)

	if snap != nil {
		candidates = make([]RankItem, 0, len(snap.Entries))
		for _, entry := range snap.Entries {
			row := pageByPath[entry.Path]
			pages[entry.Path] = row.PV
			candidates = append(candidates, RankItem{
				Path:  entry.Path,
				Title: entry.Title,
				PV:    row.PV,
				UV:    row.UV,
			})
		}
	} else {
		candidates = make([]RankItem, 0, len(raw.Pages))
		for _, row := range raw.Pages {
			if !MatchesAnyPrefix(row.Path, allowedPrefixes) {
				continue
			}
			pages[row.Path] = row.PV
			candidates = append(candidates, RankItem{
				Path: row.Path,
				PV:   row.PV,
				UV:   row.UV,
			})
		}
	}

	hotPool := make([]RankItem, 0, len(candidates))
	for _, c := range candidates {
		if c.PV > 0 {
			hotPool = append(hotPool, c)
		}
	}
	sort.Slice(hotPool, func(i, j int) bool {
		if hotPool[i].PV != hotPool[j].PV {
			return hotPool[i].PV > hotPool[j].PV
		}
		if hotPool[i].UV != hotPool[j].UV {
			return hotPool[i].UV > hotPool[j].UV
		}
		return hotPool[i].Path < hotPool[j].Path
	})

	if hotLimit < len(hotPool) {
		hotPool = hotPool[:hotLimit]
	}
	hotSet := make(map[string]struct{}, len(hotPool))
	for _, item := range hotPool {
		hotSet[item.Path] = struct{}{}
	}

	coldPool := make([]RankItem, 0, len(candidates))
	for _, c := range candidates {
		if _, inHot := hotSet[c.Path]; inHot {
			continue
		}
		if !coldIncludeZero && c.PV == 0 {
			continue
		}
		coldPool = append(coldPool, c)
	}
	sort.Slice(coldPool, func(i, j int) bool {
		if coldPool[i].PV != coldPool[j].PV {
			return coldPool[i].PV < coldPool[j].PV
		}
		if coldPool[i].UV != coldPool[j].UV {
			return coldPool[i].UV < coldPool[j].UV
		}
		return coldPool[i].Path < coldPool[j].Path
	})

	if coldLimit < len(coldPool) {
		coldPool = coldPool[:coldLimit]
	}

	return OverviewResponse{
		SitePV: raw.SitePV,
		SiteUV: raw.SiteUV,
		Hot:    hotPool,
		Cold:   coldPool,
		Pages:  pages,
	}
}
