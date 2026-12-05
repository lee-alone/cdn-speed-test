package app

import (
	"encoding/json"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const prefixCacheFileName = "prefix-colos.json"
const prefixCacheMaxFileSize = 16 << 20

type prefixSample struct {
	IP        string  `json:"ip"`
	LatencyMs float64 `json:"latency_ms,omitempty"`
}

type prefixColoHit struct {
	SampleIP     string         `json:"sample_ip,omitempty"`
	MinLatencyMs float64        `json:"min_latency_ms,omitempty"`
	Hits         int            `json:"hits"`
	Partial      bool           `json:"partial,omitempty"`
	LastSeen     time.Time      `json:"last_seen"`
	Samples      []prefixSample `json:"samples,omitempty"`
}

type prefixColoRecord struct {
	Prefix          string                   `json:"prefix"`
	Domain          string                   `json:"domain"`
	UseTLS          bool                     `json:"tls"`
	IPType          string                   `json:"ip_type"`
	Colos           map[string]prefixColoHit `json:"colos,omitempty"`
	CheckedAt       time.Time                `json:"checked_at"`
	LegacySampleIP  string                   `json:"sample_ip,omitempty"`
	LegacyColo      string                   `json:"colo,omitempty"`
	LegacyLatencyMs float64                  `json:"latency_ms,omitempty"`
}

type prefixCache struct {
	mu       sync.Mutex
	dataDir  string
	domain   string
	ipType   string
	useTLS   bool
	records  []prefixColoRecord
	index    map[prefixScopeKey]int
	dirty    bool
	writable bool
}

type prefixScopeKey struct {
	prefix, domain, ipType string
	tls                    bool
}

func openPrefixCache(dataDir, domain, ipType string, tls bool) (*prefixCache, error) {
	records, err := readPrefixCache(dataDir)
	pc := &prefixCache{
		dataDir:  dataDir,
		domain:   domain,
		ipType:   ipType,
		useTLS:   tls,
		index:    make(map[prefixScopeKey]int),
		writable: err == nil,
	}
	if err == nil {
		for _, r := range records {
			norm, migrated, ok := normalizePrefixRecord(r)
			if !ok {
				continue
			}
			if migrated {
				pc.dirty = true
			}
			key := prefixScopeKey{norm.Prefix, norm.Domain, norm.IPType, norm.UseTLS}
			if idx, exists := pc.index[key]; exists {
				mergePrefixRecord(&pc.records[idx], norm)
				continue
			}
			pc.index[key] = len(pc.records)
			pc.records = append(pc.records, norm)
		}
		var compacted bool
		pc.records, pc.index, compacted = compactPrefixRecords(pc.records, domain, ipType, tls, time.Now().UTC())
		if compacted {
			pc.dirty = true
		}
	}
	return pc, err
}

func normalizePrefixRecord(r prefixColoRecord) (prefixColoRecord, bool, bool) {
	p, err := netip.ParsePrefix(strings.TrimSpace(r.Prefix))
	if err != nil {
		return prefixColoRecord{}, false, false
	}
	ipType := r.IPType
	if ipType == "" {
		if p.Addr().Is4() {
			ipType = "ipv4"
		} else {
			ipType = "ipv6"
		}
	}
	if r.CheckedAt.IsZero() {
		r.CheckedAt = time.Now().UTC()
	} else {
		r.CheckedAt = r.CheckedAt.UTC()
	}

	colos := make(map[string]prefixColoHit, len(r.Colos))
	for rawCode, hit := range r.Colos {
		code := strings.ToUpper(strings.TrimSpace(rawCode))
		if code == "" {
			continue
		}
		if hit.Hits < 1 {
			hit.Hits = 1
		}
		if hit.LastSeen.IsZero() {
			hit.LastSeen = r.CheckedAt
		} else {
			hit.LastSeen = hit.LastSeen.UTC()
		}
		colos[code] = hit
	}

	migrated := false
	if legacyCode := strings.ToUpper(strings.TrimSpace(r.LegacyColo)); legacyCode != "" {
		migrated = true
		if _, exists := colos[legacyCode]; !exists {
			colos[legacyCode] = prefixColoHit{
				SampleIP:     r.LegacySampleIP,
				MinLatencyMs: r.LegacyLatencyMs,
				Hits:         1,
				LastSeen:     r.CheckedAt,
			}
		}
	}
	if len(colos) == 0 {
		return prefixColoRecord{}, false, false
	}

	r.Prefix = p.Masked().String()
	r.IPType = ipType
	r.Colos = colos
	r.LegacySampleIP = ""
	r.LegacyColo = ""
	r.LegacyLatencyMs = 0
	return r, migrated, true
}

func mergePrefixRecord(dst *prefixColoRecord, src prefixColoRecord) {
	if src.CheckedAt.After(dst.CheckedAt) {
		dst.CheckedAt = src.CheckedAt
	}
	for code, hit := range src.Colos {
		cur, exists := dst.Colos[code]
		if !exists {
			dst.Colos[code] = hit
			continue
		}
		cur.Hits += hit.Hits
		if hit.LastSeen.After(cur.LastSeen) {
			cur.LastSeen = hit.LastSeen
		}
		if hit.SampleIP != "" && (cur.SampleIP == "" || (hit.MinLatencyMs > 0 && (cur.MinLatencyMs <= 0 || hit.MinLatencyMs < cur.MinLatencyMs))) {
			cur.SampleIP = hit.SampleIP
		}
		if hit.MinLatencyMs > 0 && (cur.MinLatencyMs <= 0 || hit.MinLatencyMs < cur.MinLatencyMs) {
			cur.MinLatencyMs = hit.MinLatencyMs
		}
		for _, s := range hit.Samples {
			cur.Samples = upsertPrefixSample(cur.Samples, s.IP, s.LatencyMs, maxSamplesPerPrefixColo)
		}
		if hit.SampleIP != "" && len(cur.Samples) > 0 {
			cur.Samples = upsertPrefixSample(cur.Samples, hit.SampleIP, hit.MinLatencyMs, maxSamplesPerPrefixColo)
		}
		if !hit.Partial {
			cur.Partial = false
		}
		dst.Colos[code] = cur
	}
}

func (pc *prefixCache) observe(prefix netip.Prefix, sampleIP, colo string, latencyMs float64) {
	pc.observeScope(prefix, sampleIP, colo, pc.ipType, latencyMs, false)
}

func (pc *prefixCache) observePartial(prefix netip.Prefix, sampleIP, colo string, latencyMs float64) {
	pc.observeScope(prefix, sampleIP, colo, pc.ipType, latencyMs, true)
}

func (pc *prefixCache) observeScope(prefix netip.Prefix, sampleIP, colo, ipType string, latencyMs float64, partial bool) {
	colo = strings.ToUpper(strings.TrimSpace(colo))
	if colo == "" {
		return
	}
	if ipType == "" {
		ipType = pc.ipType
	}
	now := time.Now().UTC()
	recPrefix := prefix.Masked().String()
	key := prefixScopeKey{recPrefix, pc.domain, ipType, pc.useTLS}

	pc.mu.Lock()
	defer pc.mu.Unlock()

	idx, exists := pc.index[key]
	if !exists {
		pc.index[key] = len(pc.records)
		pc.records = append(pc.records, prefixColoRecord{
			Prefix:    recPrefix,
			Domain:    pc.domain,
			UseTLS:    pc.useTLS,
			IPType:    ipType,
			Colos:     make(map[string]prefixColoHit),
			CheckedAt: now,
		})
		idx = len(pc.records) - 1
	}

	rec := &pc.records[idx]
	if rec.Colos == nil {
		rec.Colos = make(map[string]prefixColoHit)
	}
	rec.CheckedAt = now
	latencyMs = roundLatencyMs(latencyMs)
	hit := rec.Colos[colo]
	isNewHit := hit.Hits == 0
	if partial {
		if isNewHit {
			hit.Partial = true
			hit.Hits = 1
		} else if !hit.Partial && hit.Hits < 1000 {
			// Preserve existing non-partial census record without inflating hits.
		} else {
			hit.Hits = 1
		}
	} else {
		if hit.Hits < 1000 {
			hit.Hits++
		}
		if hit.Partial && sampleIP != "" && hit.SampleIP != "" && sampleIP != hit.SampleIP {
			hit.Partial = false
		} else if isNewHit {
			hit.Partial = false
		}
	}
	hit.LastSeen = now
	if sampleIP != "" {
		// Seed Samples with the prior primary sample before adding the new distinct IP,
		// so multi-round probes on a segment retain multiple low-latency candidates.
		if len(hit.Samples) == 0 && hit.SampleIP != "" && hit.SampleIP != sampleIP {
			hit.Samples = upsertPrefixSample(hit.Samples, hit.SampleIP, hit.MinLatencyMs, maxSamplesPerPrefixColo)
		}
		if len(hit.Samples) > 0 || (hit.SampleIP != "" && hit.SampleIP != sampleIP) {
			hit.Samples = upsertPrefixSample(hit.Samples, sampleIP, latencyMs, maxSamplesPerPrefixColo)
		}
	}
	if sampleIP != "" && (hit.SampleIP == "" || (latencyMs > 0 && (hit.MinLatencyMs <= 0 || latencyMs <= hit.MinLatencyMs))) {
		hit.SampleIP = sampleIP
	}
	if latencyMs > 0 && (hit.MinLatencyMs <= 0 || latencyMs < hit.MinLatencyMs) {
		hit.MinLatencyMs = latencyMs
	}
	rec.Colos[colo] = hit
	if len(rec.Colos) > maxColosPerPrefix {
		rec.Colos = trimPrefixHits(rec.Colos, maxColosPerPrefix)
	}
	pc.dirty = true
}

func (pc *prefixCache) prefixColoStatus(prefix netip.Prefix, colo string) (existingColos []string, hasColo bool, partialOnly bool) {
	return pc.prefixColoStatusScope(prefix, colo, pc.ipType)
}

func (pc *prefixCache) prefixColoStatusScope(prefix netip.Prefix, colo, ipType string) (existingColos []string, hasColo bool, partialOnly bool) {
	if ipType == "" {
		ipType = pc.ipType
	}
	code := strings.ToUpper(strings.TrimSpace(colo))
	key := prefixScopeKey{prefix.Masked().String(), pc.domain, ipType, pc.useTLS}

	pc.mu.Lock()
	defer pc.mu.Unlock()

	idx, exists := pc.index[key]
	if !exists {
		return nil, false, false
	}
	rec := pc.records[idx]
	for c := range rec.Colos {
		existingColos = append(existingColos, c)
	}
	sort.Strings(existingColos)
	if code != "" {
		if hit, ok := rec.Colos[code]; ok {
			return existingColos, true, hit.Partial
		}
	}
	return existingColos, false, false
}

func (pc *prefixCache) pruneUnlisted(valid []netip.Prefix) {
	if len(valid) == 0 {
		return
	}
	allowed := make(map[string]bool, len(valid))
	for _, p := range valid {
		allowed[p.Masked().String()] = true
	}

	pc.mu.Lock()
	defer pc.mu.Unlock()
	kept := make([]prefixColoRecord, 0, len(pc.records))
	pc.index = make(map[prefixScopeKey]int, len(pc.records))
	removed := false
	for _, r := range pc.records {
		if r.Domain == pc.domain && r.UseTLS == pc.useTLS && r.IPType == pc.ipType && !allowed[r.Prefix] {
			removed = true
			continue
		}
		key := prefixScopeKey{r.Prefix, r.Domain, r.IPType, r.UseTLS}
		pc.index[key] = len(kept)
		kept = append(kept, r)
	}
	if removed {
		pc.records = kept
		pc.dirty = true
	}
}

func (pc *prefixCache) clearScope() error {
	pc.mu.Lock()
	defer pc.mu.Unlock()
	kept := make([]prefixColoRecord, 0, len(pc.records))
	pc.index = make(map[prefixScopeKey]int)
	for _, r := range pc.records {
		if r.Domain == pc.domain && r.UseTLS == pc.useTLS && r.IPType == pc.ipType {
			continue
		}
		key := prefixScopeKey{r.Prefix, r.Domain, r.IPType, r.UseTLS}
		pc.index[key] = len(kept)
		kept = append(kept, r)
	}
	pc.records = kept
	pc.dirty = true
	return pc.flushLocked()
}

func (pc *prefixCache) missingPrefixes(all []netip.Prefix) []netip.Prefix {
	pc.mu.Lock()
	defer pc.mu.Unlock()

	var missing []netip.Prefix
	for _, p := range all {
		masked := p.Masked()
		key := prefixScopeKey{masked.String(), pc.domain, pc.ipType, pc.useTLS}
		if idx, exists := pc.index[key]; !exists || len(pc.records[idx].Colos) == 0 {
			missing = append(missing, masked)
		}
	}
	return missing
}

type matchedPrefixEntry struct {
	prefix       netip.Prefix
	sampleIP     string
	extraSamples []string
	ratio        float64
	partialOnly  bool
	minLatency   float64
	checkedAt    time.Time
}

func (pc *prefixCache) matchedEntriesLocked(matches func(string) bool) (matched []matchedPrefixEntry, deprioritized []netip.Prefix) {
	for _, r := range pc.records {
		if r.Domain != pc.domain || r.UseTLS != pc.useTLS || r.IPType != pc.ipType || len(r.Colos) == 0 {
			continue
		}
		p, err := netip.ParsePrefix(r.Prefix)
		if err != nil {
			continue
		}
		totalHits := 0
		matchedHits := 0
		hasNonPartialMatch := false
		bestLatency := 0.0
		bestSampleIP := ""
		var extraSamples []string
		for code, hit := range r.Colos {
			h := max(1, hit.Hits)
			totalHits += h
			if !matches(code) {
				continue
			}
			matchedHits += h
			if !hit.Partial {
				hasNonPartialMatch = true
			}
			if hit.SampleIP != "" && (bestSampleIP == "" || (hit.MinLatencyMs > 0 && (bestLatency <= 0 || hit.MinLatencyMs < bestLatency))) {
				bestSampleIP = hit.SampleIP
			}
			for _, s := range hit.Samples {
				if s.IP != "" {
					extraSamples = append(extraSamples, s.IP)
				}
			}
			if hit.MinLatencyMs > 0 && (bestLatency <= 0 || hit.MinLatencyMs < bestLatency) {
				bestLatency = hit.MinLatencyMs
			}
		}
		if matchedHits > 0 {
			matched = append(matched, matchedPrefixEntry{
				prefix:       p,
				sampleIP:     bestSampleIP,
				extraSamples: extraSamples,
				ratio:        float64(matchedHits) / float64(totalHits),
				partialOnly:  !hasNonPartialMatch,
				minLatency:   bestLatency,
				checkedAt:    r.CheckedAt,
			})
		} else {
			deprioritized = append(deprioritized, p)
		}
	}

	sort.SliceStable(matched, func(i, j int) bool {
		if matched[i].partialOnly != matched[j].partialOnly {
			return !matched[i].partialOnly
		}
		if matched[i].ratio != matched[j].ratio {
			return matched[i].ratio > matched[j].ratio
		}
		li, lj := matched[i].minLatency, matched[j].minLatency
		if li <= 0 && lj > 0 {
			return false
		}
		if lj <= 0 && li > 0 {
			return true
		}
		if li != lj {
			return li < lj
		}
		return matched[i].checkedAt.After(matched[j].checkedAt)
	})
	return matched, deprioritized
}

func (pc *prefixCache) partitionPrefixes(matches func(string) bool) (preferred, deprioritized []netip.Prefix) {
	pc.mu.Lock()
	defer pc.mu.Unlock()

	matched, deprioritized := pc.matchedEntriesLocked(matches)
	preferred = make([]netip.Prefix, 0, len(matched))
	for _, entry := range matched {
		preferred = append(preferred, entry.prefix)
	}
	return preferred, deprioritized
}

func (pc *prefixCache) matchingSampleIPs(matches func(string) bool, limit int) []string {
	pc.mu.Lock()
	defer pc.mu.Unlock()

	matched, _ := pc.matchedEntriesLocked(matches)
	var ips []string
	seen := make(map[string]bool)
	for _, entry := range matched {
		if entry.sampleIP == "" || seen[entry.sampleIP] {
			continue
		}
		seen[entry.sampleIP] = true
		ips = append(ips, entry.sampleIP)
		if limit > 0 && len(ips) >= limit {
			return ips
		}
	}
	for _, entry := range matched {
		for _, ip := range entry.extraSamples {
			if ip == "" || seen[ip] {
				continue
			}
			seen[ip] = true
			ips = append(ips, ip)
			if limit > 0 && len(ips) >= limit {
				return ips
			}
		}
	}
	return ips
}

func (pc *prefixCache) summary() (total int, nestedTotal int, colos []ColoSummaryItem, lastChecked time.Time) {
	pc.mu.Lock()
	defer pc.mu.Unlock()

	grouped := make(map[string]*ColoSummaryItem)
	for _, r := range pc.records {
		if r.Domain != pc.domain || r.UseTLS != pc.useTLS || r.IPType != pc.ipType || len(r.Colos) == 0 {
			continue
		}
		total++
		isNested := len(r.Colos) > 1
		if isNested {
			nestedTotal++
		}
		if r.CheckedAt.After(lastChecked) {
			lastChecked = r.CheckedAt
		}
		for code, hit := range r.Colos {
			item, exists := grouped[code]
			if !exists {
				item = &ColoSummaryItem{Code: code, MinLatencyMs: hit.MinLatencyMs}
				grouped[code] = item
			} else if hit.MinLatencyMs > 0 && (item.MinLatencyMs <= 0 || hit.MinLatencyMs < item.MinLatencyMs) {
				item.MinLatencyMs = hit.MinLatencyMs
			}
			item.Count++
			if hit.Partial {
				item.PartialCount++
			}
			if isNested {
				item.NestedCount++
			} else {
				item.PureCount++
			}
		}
	}

	colos = make([]ColoSummaryItem, 0, len(grouped))
	for _, item := range grouped {
		colos = append(colos, *item)
	}
	sort.Slice(colos, func(i, j int) bool {
		if colos[i].Count != colos[j].Count {
			return colos[i].Count > colos[j].Count
		}
		return colos[i].Code < colos[j].Code
	})
	return total, nestedTotal, colos, lastChecked
}

func (pc *prefixCache) flush() error {
	pc.mu.Lock()
	defer pc.mu.Unlock()
	return pc.flushLocked()
}

func (pc *prefixCache) flushLocked() error {
	if !pc.dirty || !pc.writable {
		return nil
	}
	pc.records, pc.index, _ = compactPrefixRecords(pc.records, pc.domain, pc.ipType, pc.useTLS, time.Now().UTC())
	if err := savePrefixCache(pc.dataDir, pc.records); err != nil {
		return err
	}
	pc.dirty = false
	return nil
}

func readPrefixCache(dataDir string) ([]prefixColoRecord, error) {
	f, err := os.Open(filepath.Join(dataDir, "cache", prefixCacheFileName))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() > prefixCacheMaxFileSize {
		return nil, fmt.Errorf("prefix cache exceeds %d bytes", prefixCacheMaxFileSize)
	}
	var records []prefixColoRecord
	decoder := json.NewDecoder(io.LimitReader(f, prefixCacheMaxFileSize+1))
	err = decoder.Decode(&records)
	if err == nil {
		var extra any
		if trailing := decoder.Decode(&extra); trailing != io.EOF {
			return nil, fmt.Errorf("invalid trailing prefix cache data")
		}
	}
	return records, err
}

func savePrefixCache(dataDir string, records []prefixColoRecord) error {
	dir := filepath.Join(dataDir, "cache")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "prefix-colos-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := json.NewEncoder(f).Encode(records); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dir, prefixCacheFileName))
}
