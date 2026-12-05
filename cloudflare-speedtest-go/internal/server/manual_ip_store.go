package server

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

const (
	manualIPFileName    = "manual-colo-ips.json"
	manualIPMaxFileSize = 8 << 20
)

// ManualIPRecord stores a user-supplied IP that was locally verified to map
// to a datacenter differing from (or missing in) prior local test records.
// Because a single IP or small subset may not represent its entire prefix,
// PartialScope records that nuance explicitly while preserving its reference value.
type ManualIPRecord struct {
	IP            string    `json:"ip"`
	Colo          string    `json:"colo"`
	Domain        string    `json:"domain"`
	UseTLS        bool      `json:"tls"`
	IPType        string    `json:"ip_type"`
	SourcePrefix  string    `json:"source_prefix,omitempty"`
	LocalPrefix   string    `json:"local_prefix,omitempty"`
	InSource      bool      `json:"in_source"`
	PartialScope  bool      `json:"partial_scope"`
	ExistingColos []string  `json:"existing_colos,omitempty"`
	MinLatencyMs  float64   `json:"min_latency_ms,omitempty"`
	VerifiedAt    time.Time `json:"verified_at"`
	CreatedAt     time.Time `json:"created_at"`
}

type manualColoSummary struct {
	Count        int
	MinLatencyMs float64
}

type manualIPKey struct {
	ip, domain string
	tls        bool
}

type manualBucketKey struct {
	domain, ipType, prefix, colo string
	tls                          bool
}

type manualIPStore struct {
	mu       sync.Mutex
	dataDir  string
	records  []ManualIPRecord
	index    map[manualIPKey]int
	dirty    bool
	writable bool
}

func openManualIPStore(dataDir string) (*manualIPStore, error) {
	records, err := readManualIPStore(dataDir)
	store := &manualIPStore{
		dataDir:  dataDir,
		index:    make(map[manualIPKey]int),
		writable: err == nil,
	}
	if err == nil {
		compacted, changed := compactManualIPRecords(records)
		store.records = compacted
		store.dirty = changed
		store.rebuildIndexLocked()
	}
	return store, err
}

func compactManualIPRecords(records []ManualIPRecord) ([]ManualIPRecord, bool) {
	changed := false
	byIP := make(map[manualIPKey]int, len(records))
	unique := make([]ManualIPRecord, 0, len(records))
	for _, r := range records {
		norm, ok := normalizeManualIPRecord(r)
		if !ok {
			changed = true
			continue
		}
		key := manualIPKey{norm.IP, norm.Domain, norm.UseTLS}
		if idx, exists := byIP[key]; exists {
			if norm.VerifiedAt.After(unique[idx].VerifiedAt) {
				if !unique[idx].CreatedAt.IsZero() && unique[idx].CreatedAt.Before(norm.CreatedAt) {
					norm.CreatedAt = unique[idx].CreatedAt
				}
				unique[idx] = norm
			}
			changed = true
			continue
		}
		byIP[key] = len(unique)
		unique = append(unique, norm)
	}

	// Keep at most one representative IP (lowest latency, then latest) per (domain, tls, ip_type, bucket_prefix, colo).
	// For IPv6, bucket_prefix is /64 (first 4 segments) so distinct sub-ranges within the same /48 are preserved.
	byBucket := make(map[manualBucketKey]int, len(unique))
	kept := make([]ManualIPRecord, 0, len(unique))
	for _, r := range unique {
		bucket := r.manualBucket()
		if bucket == "" {
			kept = append(kept, r)
			continue
		}
		bkey := manualBucketKey{r.Domain, r.IPType, bucket, r.Colo, r.UseTLS}
		if idx, exists := byBucket[bkey]; exists {
			cur := kept[idx]
			if isBetterManualCandidate(r, cur) || (r.MinLatencyMs == cur.MinLatencyMs && r.VerifiedAt.After(cur.VerifiedAt)) {
				if cur.CreatedAt.Before(r.CreatedAt) {
					r.CreatedAt = cur.CreatedAt
				}
				kept[idx] = r
			}
			changed = true
			continue
		}
		byBucket[bkey] = len(kept)
		kept = append(kept, r)
	}
	return kept, changed
}

func isBetterManualCandidate(candidate, existing ManualIPRecord) bool {
	if candidate.MinLatencyMs <= 0 {
		return false
	}
	if existing.MinLatencyMs <= 0 {
		return true
	}
	return candidate.MinLatencyMs < existing.MinLatencyMs
}

func deriveManualLocalPrefix(addr netip.Addr, sourcePrefix, rawLocal string) string {
	if rawLocal != "" {
		if p, err := netip.ParsePrefix(rawLocal); err == nil {
			return p.Masked().String()
		}
	}
	if addr.Is6() {
		return netip.PrefixFrom(addr, 64).Masked().String()
	}
	if sourcePrefix != "" {
		return sourcePrefix
	}
	return netip.PrefixFrom(addr, 24).Masked().String()
}

func (r ManualIPRecord) manualBucket() string {
	if r.LocalPrefix != "" {
		return r.LocalPrefix
	}
	return r.SourcePrefix
}

func normalizeManualIPRecord(r ManualIPRecord) (ManualIPRecord, bool) {
	addr, err := netip.ParseAddr(strings.TrimSpace(r.IP))
	if err != nil || addr.Zone() != "" {
		return ManualIPRecord{}, false
	}
	colo := strings.ToUpper(strings.TrimSpace(r.Colo))
	if colo == "" {
		return ManualIPRecord{}, false
	}
	ipType := r.IPType
	if addr.Is4() {
		ipType = "ipv4"
	} else {
		ipType = "ipv6"
	}
	now := time.Now().UTC()
	if r.VerifiedAt.IsZero() {
		r.VerifiedAt = now
	} else {
		r.VerifiedAt = r.VerifiedAt.UTC()
	}
	if r.CreatedAt.IsZero() || r.CreatedAt.After(r.VerifiedAt) {
		r.CreatedAt = r.VerifiedAt
	} else {
		r.CreatedAt = r.CreatedAt.UTC()
	}
	r.IP = addr.String()
	r.Colo = colo
	r.IPType = ipType
	r.MinLatencyMs = roundLatencyMs(r.MinLatencyMs)
	if r.SourcePrefix != "" {
		if p, pErr := netip.ParsePrefix(r.SourcePrefix); pErr == nil {
			r.SourcePrefix = p.Masked().String()
		}
	}
	r.LocalPrefix = deriveManualLocalPrefix(addr, r.SourcePrefix, r.LocalPrefix)
	if len(r.ExistingColos) > 0 {
		seen := make(map[string]bool, len(r.ExistingColos))
		cleaned := make([]string, 0, len(r.ExistingColos))
		for _, c := range r.ExistingColos {
			code := strings.ToUpper(strings.TrimSpace(c))
			if code != "" && !seen[code] {
				seen[code] = true
				cleaned = append(cleaned, code)
			}
		}
		sort.Strings(cleaned)
		r.ExistingColos = cleaned
	}
	return r, true
}

func (s *manualIPStore) find(ip, domain string, useTLS bool) (ManualIPRecord, bool) {
	addr, err := netip.ParseAddr(strings.TrimSpace(ip))
	if err != nil {
		return ManualIPRecord{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	idx, exists := s.index[manualIPKey{addr.String(), domain, useTLS}]
	if !exists {
		return ManualIPRecord{}, false
	}
	rec := s.records[idx]
	rec.ExistingColos = append([]string(nil), rec.ExistingColos...)
	return rec, true
}

// upsert stores a verified manual IP while keeping at most one representative IP
// per (domain, tls, ip_type, source_prefix, colo), preferring the lowest latency.
func (s *manualIPStore) upsert(rec ManualIPRecord) (action string, refIP string) {
	norm, ok := normalizeManualIPRecord(rec)
	if !ok {
		return "unchanged", ""
	}
	key := manualIPKey{norm.IP, norm.Domain, norm.UseTLS}

	s.mu.Lock()
	defer s.mu.Unlock()

	wasChangedColo := false
	if idx, exists := s.index[key]; exists {
		cur := s.records[idx]
		if cur.Colo == norm.Colo {
			return "unchanged", cur.IP
		}
		wasChangedColo = true
		if !cur.CreatedAt.IsZero() && cur.CreatedAt.Before(norm.CreatedAt) {
			norm.CreatedAt = cur.CreatedAt
		}
		s.records = append(s.records[:idx], s.records[idx+1:]...)
		s.rebuildIndexLocked()
		s.dirty = true
	}

	if bucket := norm.manualBucket(); bucket != "" {
		for i := range s.records {
			cur := s.records[i]
			if cur.Domain != norm.Domain || cur.UseTLS != norm.UseTLS || cur.IPType != norm.IPType ||
				cur.manualBucket() != bucket || cur.Colo != norm.Colo {
				continue
			}
			if isBetterManualCandidate(norm, cur) {
				replacedIP := cur.IP
				if cur.CreatedAt.Before(norm.CreatedAt) {
					norm.CreatedAt = cur.CreatedAt
				}
				s.records[i] = norm
				s.rebuildIndexLocked()
				s.dirty = true
				return "updated", replacedIP
			}
			return "unchanged", cur.IP
		}
	}

	s.records = append(s.records, norm)
	s.rebuildIndexLocked()
	s.dirty = true
	if wasChangedColo {
		return "updated", ""
	}
	return "added", ""
}

func (s *manualIPStore) deleteIP(ip, domain string, useTLS bool) bool {
	addr, err := netip.ParseAddr(strings.TrimSpace(ip))
	if err != nil {
		return false
	}
	key := manualIPKey{addr.String(), domain, useTLS}

	s.mu.Lock()
	defer s.mu.Unlock()

	idx, exists := s.index[key]
	if !exists {
		return false
	}
	s.records = append(s.records[:idx], s.records[idx+1:]...)
	s.rebuildIndexLocked()
	s.dirty = true
	return true
}

func (s *manualIPStore) clearScope(domain, ipType string, useTLS bool) int {
	s.mu.Lock()
	defer s.mu.Unlock()

	kept := make([]ManualIPRecord, 0, len(s.records))
	removed := 0
	for _, r := range s.records {
		if r.Domain == domain && r.UseTLS == useTLS && (ipType == "" || r.IPType == ipType) {
			removed++
			continue
		}
		kept = append(kept, r)
	}
	if removed > 0 {
		s.records = kept
		s.rebuildIndexLocked()
		s.dirty = true
	}
	return removed
}

func (s *manualIPStore) rebuildIndexLocked() {
	s.index = make(map[manualIPKey]int, len(s.records))
	for i, r := range s.records {
		s.index[manualIPKey{r.IP, r.Domain, r.UseTLS}] = i
	}
}

func (s *manualIPStore) list(domain, ipType string, useTLS bool) []ManualIPRecord {
	s.mu.Lock()
	defer s.mu.Unlock()

	var out []ManualIPRecord
	for _, r := range s.records {
		if r.Domain != domain || r.UseTLS != useTLS {
			continue
		}
		if ipType != "" && r.IPType != ipType {
			continue
		}
		copyRec := r
		copyRec.ExistingColos = append([]string(nil), r.ExistingColos...)
		out = append(out, copyRec)
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].VerifiedAt.After(out[j].VerifiedAt)
	})
	return out
}

func (s *manualIPStore) summary(domain, ipType string, useTLS bool) map[string]manualColoSummary {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := make(map[string]manualColoSummary)
	for _, r := range s.records {
		if r.Domain != domain || r.UseTLS != useTLS || (ipType != "" && r.IPType != ipType) {
			continue
		}
		cur := out[r.Colo]
		cur.Count++
		if r.MinLatencyMs > 0 && (cur.MinLatencyMs <= 0 || r.MinLatencyMs < cur.MinLatencyMs) {
			cur.MinLatencyMs = r.MinLatencyMs
		}
		out[r.Colo] = cur
	}
	return out
}

func (s *manualIPStore) matchingIPs(domain, ipType string, useTLS bool, matches func(string) bool) []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	var matching []ManualIPRecord
	for _, r := range s.records {
		if r.Domain != domain || r.UseTLS != useTLS || r.IPType != ipType {
			continue
		}
		if matches != nil && !matches(r.Colo) {
			continue
		}
		matching = append(matching, r)
	}
	sort.SliceStable(matching, func(i, j int) bool {
		li, lj := matching[i].MinLatencyMs, matching[j].MinLatencyMs
		if (li > 0) != (lj > 0) {
			return li > 0
		}
		if li != lj {
			return li < lj
		}
		return matching[i].VerifiedAt.After(matching[j].VerifiedAt)
	})
	ips := make([]string, 0, len(matching))
	for _, r := range matching {
		ips = append(ips, r.IP)
	}
	return ips
}

func (s *manualIPStore) flush() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.dirty || !s.writable {
		return nil
	}
	if err := saveManualIPStore(s.dataDir, s.records); err != nil {
		return err
	}
	s.dirty = false
	return nil
}

func readManualIPStore(dataDir string) ([]ManualIPRecord, error) {
	f, err := os.Open(filepath.Join(dataDir, "cache", manualIPFileName))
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
	if info.Size() > manualIPMaxFileSize {
		return nil, fmt.Errorf("manual IP store exceeds %d bytes", manualIPMaxFileSize)
	}
	var records []ManualIPRecord
	decoder := json.NewDecoder(io.LimitReader(f, manualIPMaxFileSize+1))
	err = decoder.Decode(&records)
	if err == nil {
		var extra any
		if trailing := decoder.Decode(&extra); trailing != io.EOF {
			return nil, fmt.Errorf("invalid trailing manual IP store data")
		}
	}
	return records, err
}

func saveManualIPStore(dataDir string, records []ManualIPRecord) error {
	dir := filepath.Join(dataDir, "cache")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "manual-colo-ips-*.tmp")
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
	return os.Rename(f.Name(), filepath.Join(dir, manualIPFileName))
}
