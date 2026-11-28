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

const historyRepresentativesPerColo = 8
const historyCandidatesPerSearch = 64
const historyMaxFileSize = 16 << 20

// Historical colo observations are landmarks, not current qualified results.
// Keep the original JSON fields/file name to migrate existing caches in place.
type qualifiedIPRecord struct {
	IP          string    `json:"ip"`
	DataCenter  string    `json:"colo"`
	Domain      string    `json:"domain"`
	UseTLS      bool      `json:"tls"`
	FirstSeen   time.Time `json:"first_seen"`
	LastChecked time.Time `json:"last_checked"`
	// Verified is the last successful HTTP colo confirmation. Failed probes
	// update LastChecked without making the old colo look newly confirmed.
	Verified time.Time `json:"verified"`
	Failures int       `json:"failures,omitempty"`
}

type ipHistory struct {
	mu       sync.Mutex
	dataDir  string
	domain   string
	useTLS   bool
	records  []qualifiedIPRecord
	dirty    bool
	writable bool
}

func (s *Server) loadIPHistory(domain string) *ipHistory {
	history, err := openIPHistory(s.dataDir, domain, s.config.Test.UseTLS)
	if err != nil {
		// Preserve unreadable data rather than replacing it with an empty file.
		fmt.Printf("Unable to read colo IP history; existing file will be preserved: %v\n", err)
	}
	return history
}

func openIPHistory(dataDir, domain string, tls bool) (*ipHistory, error) {
	records, err := readIPHistory(dataDir)
	migrate := false
	if err == nil {
		for _, record := range records {
			if record.FirstSeen.IsZero() || record.LastChecked.IsZero() {
				migrate = true
			}
		}
		records = compactIPHistory(nil, records, time.Now().UTC())
	}
	return &ipHistory{dataDir: dataDir, domain: domain, useTLS: tls, records: records, dirty: migrate, writable: err == nil}, err
}

func (h *ipHistory) find(ip string) (string, bool) {
	addr, err := netip.ParseAddr(strings.TrimSpace(ip))
	if err != nil {
		return "", false
	}
	normIP := addr.String()
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, r := range h.records {
		if r.IP == normIP && r.Domain == h.domain && r.UseTLS == h.useTLS && r.DataCenter != "" {
			return r.DataCenter, true
		}
	}
	return "", false
}

func (h *ipHistory) candidates(ipType string, matches func(string) bool) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return historicalCandidates(h.records, h.domain, ipType, h.useTLS, matches, time.Now())
}

// Save each HTTP-confirmed observation immediately, including colos outside the
// current selection and observations made in all mode. This survives stopping
// the search before long ping has produced any qualified delivery.
func (h *ipHistory) observe(ip, dc string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now().UTC()
	h.records = compactIPHistory(h.records, []qualifiedIPRecord{{
		IP: ip, DataCenter: dc, Domain: h.domain, UseTLS: h.useTLS,
		FirstSeen: now, LastChecked: now, Verified: now,
	}}, now)
	h.dirty = true
	return h.flushLocked()
}

// A timeout reduces revalidation priority, but never erases a rare landmark.
func (h *ipHistory) failed(ip string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for i := range h.records {
		r := &h.records[i]
		if r.IP == ip && r.Domain == h.domain && r.UseTLS == h.useTLS {
			r.Failures = min(255, r.Failures+1)
			r.LastChecked = time.Now().UTC()
			h.dirty = true
		}
	}
}

func (h *ipHistory) flush() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.flushLocked()
}

func (h *ipHistory) flushLocked() error {
	if !h.dirty || !h.writable {
		return nil
	}
	if err := saveIPHistory(h.dataDir, nil, h.records, time.Now()); err != nil {
		return err
	}
	h.dirty = false
	return nil
}

func readIPHistory(dataDir string) ([]qualifiedIPRecord, error) {
	f, err := os.Open(filepath.Join(dataDir, "cache", "qualified-ips.json"))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var records []qualifiedIPRecord
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() > historyMaxFileSize {
		return nil, fmt.Errorf("IP history exceeds %d bytes", historyMaxFileSize)
	}
	decoder := json.NewDecoder(io.LimitReader(f, historyMaxFileSize+1))
	err = decoder.Decode(&records)
	if err == nil {
		var extra any
		if trailing := decoder.Decode(&extra); trailing != io.EOF {
			return nil, fmt.Errorf("invalid trailing IP history data")
		}
	}
	return records, err
}

func historicalCandidates(records []qualifiedIPRecord, domain, ipType string, tls bool, matches func(string) bool, now time.Time) []string {
	records = compactIPHistory(nil, records, now)
	groups := make(map[string][]string)
	var codes []string
	for _, record := range records {
		addr, err := netip.ParseAddr(record.IP)
		if err != nil || addr.Is4() != (ipType == "ipv4") || record.Domain != domain || record.UseTLS != tls ||
			!matches(record.DataCenter) {
			continue
		}
		if len(groups[record.DataCenter]) == 0 {
			codes = append(codes, record.DataCenter)
		}
		groups[record.DataCenter] = append(groups[record.DataCenter], addr.String())
	}
	var ips []string
	// Interleave colos so one selected colo cannot consume the entire seed queue.
	for index := 0; index < historyRepresentativesPerColo; index++ {
		for _, code := range codes {
			if index < len(groups[code]) {
				ips = append(ips, groups[code][index])
				if len(ips) == historyCandidatesPerSearch {
					return ips
				}
			}
		}
	}
	return ips
}

// Diversity is a sampling aid only. Neither /48 nor /64 proves a physical colo.
func historyNeighborhood(ip string, broad bool) netip.Prefix {
	addr := netip.MustParseAddr(ip)
	bits := 24
	if addr.Is6() {
		bits = 64
		if broad {
			bits = 48
		}
	}
	return netip.PrefixFrom(addr, bits).Masked()
}

func compactIPHistory(previous, fresh []qualifiedIPRecord, now time.Time) []qualifiedIPRecord {
	records := append(append([]qualifiedIPRecord(nil), fresh...), previous...)
	sort.SliceStable(records, func(i, j int) bool { return records[i].Verified.After(records[j].Verified) })
	type identity struct {
		ip, domain string
		tls        bool
	}
	type coloScope struct {
		code, domain string
		tls, ipv4    bool
	}
	indices := make(map[identity]int)
	var unique []qualifiedIPRecord
	for _, record := range records {
		addr, err := netip.ParseAddr(record.IP)
		if err != nil || addr.Zone() != "" || record.DataCenter == "" || record.Verified.IsZero() || record.Verified.After(now) {
			continue
		}
		record.IP = addr.String()
		record.DataCenter = strings.ToUpper(strings.TrimSpace(record.DataCenter))
		if record.DataCenter == "" {
			continue
		}
		record.Failures = max(0, min(255, record.Failures))
		record.Verified = record.Verified.UTC()
		// Older cache versions only stored Verified. Use that known timestamp
		// for missing metadata rather than claiming they were checked on load.
		if record.FirstSeen.IsZero() || record.FirstSeen.After(record.Verified) {
			record.FirstSeen = record.Verified
		}
		if record.LastChecked.Before(record.Verified) || record.LastChecked.After(now) {
			record.LastChecked = record.Verified
		}
		record.FirstSeen = record.FirstSeen.UTC()
		record.LastChecked = record.LastChecked.UTC()
		key := identity{record.IP, record.Domain, record.UseTLS}
		if index, exists := indices[key]; exists {
			latest := &unique[index]
			if record.FirstSeen.Before(latest.FirstSeen) {
				latest.FirstSeen = record.FirstSeen
			}
			if record.LastChecked.After(latest.LastChecked) {
				latest.LastChecked = record.LastChecked
				if record.Verified.Equal(latest.Verified) {
					latest.Failures = record.Failures
				}
			}
			continue
		}
		indices[key] = len(unique)
		unique = append(unique, record)
	}
	groups := make(map[coloScope][]qualifiedIPRecord)
	var scopes []coloScope
	for _, record := range unique {
		addr := netip.MustParseAddr(record.IP)
		scope := coloScope{record.DataCenter, record.Domain, record.UseTLS, addr.Is4()}
		if len(groups[scope]) == 0 {
			scopes = append(scopes, scope)
		}
		groups[scope] = append(groups[scope], record)
	}
	var kept []qualifiedIPRecord
	for _, scope := range scopes {
		group := groups[scope]
		sort.SliceStable(group, func(i, j int) bool { return group[i].Failures < group[j].Failures })
		used := make(map[string]bool)
		broad, local := make(map[netip.Prefix]bool), make(map[netip.Prefix]bool)
		count := 0
		// First preserve distinct source neighborhoods; then distinct /64s;
		// finally fill remaining slots with recent alternatives.
		for pass := 0; pass < 3 && count < historyRepresentativesPerColo; pass++ {
			for _, record := range group {
				bp, lp := historyNeighborhood(record.IP, true), historyNeighborhood(record.IP, false)
				if used[record.IP] || (pass == 0 && broad[bp]) || (pass == 1 && local[lp]) {
					continue
				}
				used[record.IP], broad[bp], local[lp] = true, true, true
				kept = append(kept, record)
				count++
				if count == historyRepresentativesPerColo {
					break
				}
			}
		}
	}
	// Candidate order favors recently confirmed and available representatives;
	// diversity affects retention rather than allowing an old failed IP to lead.
	sort.SliceStable(kept, func(i, j int) bool {
		if kept[i].Failures != kept[j].Failures {
			return kept[i].Failures < kept[j].Failures
		}
		return kept[i].Verified.After(kept[j].Verified)
	})
	return kept
}

func saveIPHistory(dataDir string, previous, fresh []qualifiedIPRecord, now time.Time) error {
	kept := compactIPHistory(previous, fresh, now)
	dir := filepath.Join(dataDir, "cache")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "qualified-ips-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := json.NewEncoder(f).Encode(kept); err != nil {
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
	return os.Rename(f.Name(), filepath.Join(dir, "qualified-ips.json"))
}
