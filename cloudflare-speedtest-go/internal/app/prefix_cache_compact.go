package app

import (
	"math"
	"sort"
	"time"
)

const (
	prefixHitMaxAge          = 30 * 24 * time.Hour
	maxColosPerPrefix        = 4
	maxSamplesPerPrefixColo  = 5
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
			hit.Samples = compactPrefixSamples(hit.Samples, hit.SampleIP, hit.MinLatencyMs, maxSamplesPerPrefixColo)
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

func sortAndCapSamples(samples []prefixSample, limit int) []prefixSample {
	sort.SliceStable(samples, func(i, j int) bool {
		li, lj := samples[i].LatencyMs, samples[j].LatencyMs
		if (li > 0) != (lj > 0) {
			return li > 0
		}
		if li != lj {
			return li < lj
		}
		return samples[i].IP < samples[j].IP
	})
	if limit > 0 && len(samples) > limit {
		samples = samples[:limit]
	}
	return samples
}

func upsertPrefixSample(samples []prefixSample, ip string, latencyMs float64, limit int) []prefixSample {
	if ip == "" {
		return samples
	}
	lat := roundLatencyMs(latencyMs)
	updated := false
	out := make([]prefixSample, 0, len(samples)+1)
	for _, s := range samples {
		if s.IP == "" {
			continue
		}
		if s.IP == ip {
			if lat > 0 && (s.LatencyMs <= 0 || lat < s.LatencyMs) {
				s.LatencyMs = lat
			}
			updated = true
		}
		out = append(out, s)
	}
	if !updated {
		out = append(out, prefixSample{IP: ip, LatencyMs: lat})
	}
	return sortAndCapSamples(out, limit)
}

func compactPrefixSamples(samples []prefixSample, primaryIP string, primaryLat float64, limit int) []prefixSample {
	if len(samples) == 0 {
		return nil
	}
	byIP := make(map[string]float64, len(samples)+1)
	for _, s := range samples {
		if s.IP == "" {
			continue
		}
		lat := roundLatencyMs(s.LatencyMs)
		if cur, exists := byIP[s.IP]; !exists || (lat > 0 && (cur <= 0 || lat < cur)) {
			byIP[s.IP] = lat
		}
	}
	if primaryIP != "" {
		lat := roundLatencyMs(primaryLat)
		if cur, exists := byIP[primaryIP]; !exists || (lat > 0 && (cur <= 0 || lat < cur)) {
			byIP[primaryIP] = lat
		}
	}
	out := make([]prefixSample, 0, len(byIP))
	for ip, lat := range byIP {
		out = append(out, prefixSample{IP: ip, LatencyMs: lat})
	}
	return sortAndCapSamples(out, limit)
}
