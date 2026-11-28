package server

import (
	"math"
	"sort"
	"time"
)

const (
	prefixHitMaxAge          = 30 * 24 * time.Hour
	maxColosPerPrefix        = 4
	maxPrefixRecordsPerScope = 8192
	maxPrefixRecordsTotal    = 16384
)

func roundLatencyMs(v float64) float64 {
	if v <= 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Round(v*100) / 100
}

// compactPrefixRecords drops expired hits, caps colos per prefix, enforces per-scope
// and global record limits (favoring activeScope if provided), and rebuilds the index.
func compactPrefixRecords(records []prefixColoRecord, activeDomain, activeIPType string, activeTLS bool, now time.Time) ([]prefixColoRecord, map[prefixScopeKey]int, bool) {
	cutoff := now.Add(-prefixHitMaxAge)
	changed := false

	cleaned := make([]prefixColoRecord, 0, len(records))
	for _, r := range records {
		if len(r.Colos) == 0 {
			changed = true
			continue
		}
		keptHits := make(map[string]prefixColoHit, len(r.Colos))
		var latest time.Time
		for code, hit := range r.Colos {
			if !hit.LastSeen.IsZero() && hit.LastSeen.Before(cutoff) {
				changed = true
				continue
			}
			hit.MinLatencyMs = roundLatencyMs(hit.MinLatencyMs)
			if hit.Hits < 1 {
				hit.Hits = 1
			} else if hit.Hits > 1000 {
				hit.Hits = 1000
			}
			if hit.LastSeen.After(latest) {
				latest = hit.LastSeen
			}
			keptHits[code] = hit
		}
		if len(keptHits) == 0 {
			changed = true
			continue
		}
		if len(keptHits) > maxColosPerPrefix {
			keptHits = trimPrefixHits(keptHits, maxColosPerPrefix)
			changed = true
		}
		r.Colos = keptHits
		if !latest.IsZero() {
			r.CheckedAt = latest
		}
		cleaned = append(cleaned, r)
	}

	// Enforce per-scope cap (most recent CheckedAt kept).
	type scopeID struct {
		domain, ipType string
		tls            bool
	}
	byScope := make(map[scopeID][]prefixColoRecord)
	for _, r := range cleaned {
		sid := scopeID{r.Domain, r.IPType, r.UseTLS}
		byScope[sid] = append(byScope[sid], r)
	}
	scoped := make([]prefixColoRecord, 0, len(cleaned))
	for _, group := range byScope {
		if len(group) > maxPrefixRecordsPerScope {
			sort.SliceStable(group, func(i, j int) bool {
				return group[i].CheckedAt.After(group[j].CheckedAt)
			})
			group = group[:maxPrefixRecordsPerScope]
			changed = true
		}
		scoped = append(scoped, group...)
	}

	// Enforce global cap across all scopes, keeping the active scope ahead of older inactive scopes.
	if len(scoped) > maxPrefixRecordsTotal {
		sort.SliceStable(scoped, func(i, j int) bool {
			ai := scoped[i].Domain == activeDomain && scoped[i].IPType == activeIPType && scoped[i].UseTLS == activeTLS
			aj := scoped[j].Domain == activeDomain && scoped[j].IPType == activeIPType && scoped[j].UseTLS == activeTLS
			if ai != aj {
				return ai
			}
			return scoped[i].CheckedAt.After(scoped[j].CheckedAt)
		})
		scoped = scoped[:maxPrefixRecordsTotal]
		changed = true
	}

	index := make(map[prefixScopeKey]int, len(scoped))
	for i, r := range scoped {
		index[prefixScopeKey{r.Prefix, r.Domain, r.IPType, r.UseTLS}] = i
	}
	return scoped, index, changed
}

func trimPrefixHits(hits map[string]prefixColoHit, limit int) map[string]prefixColoHit {
	type entry struct {
		code string
		hit  prefixColoHit
	}
	list := make([]entry, 0, len(hits))
	for code, hit := range hits {
		list = append(list, entry{code, hit})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].hit.Hits != list[j].hit.Hits {
			return list[i].hit.Hits > list[j].hit.Hits
		}
		if !list[i].hit.LastSeen.Equal(list[j].hit.LastSeen) {
			return list[i].hit.LastSeen.After(list[j].hit.LastSeen)
		}
		return list[i].code < list[j].code
	})
	if len(list) > limit {
		list = list[:limit]
	}
	trimmed := make(map[string]prefixColoHit, len(list))
	for _, item := range list {
		trimmed[item.code] = item.hit
	}
	return trimmed
}
