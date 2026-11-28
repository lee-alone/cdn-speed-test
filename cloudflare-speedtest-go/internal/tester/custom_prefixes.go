package tester

import (
	"encoding/json"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	customPrefixesFileName    = "custom-prefixes.json"
	customPrefixesMaxFileSize = 4 << 20
)

// CustomPrefixRecord stores a user-discovered CIDR prefix outside the default
// IP source files so subsequent scans and coarse censuses include it.
type CustomPrefixRecord struct {
	Prefix    string    `json:"prefix"`
	IPType    string    `json:"ip_type"`
	Colo      string    `json:"colo,omitempty"`
	SampleIP  string    `json:"sample_ip,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// DefaultPrefixForAddr returns the standard scan segment covering addr
// (/24 for IPv4, /48 for IPv6).
func DefaultPrefixForAddr(addr netip.Addr) netip.Prefix {
	bits := 24
	if addr.Is6() {
		bits = 48
	}
	return netip.PrefixFrom(addr, bits).Masked()
}

// ListCustomPrefixes returns saved custom scan prefixes, optionally filtered by ipType ("ipv4" or "ipv6").
func (ir *IPReader) ListCustomPrefixes(ipType string) ([]CustomPrefixRecord, error) {
	ir.customMu.Lock()
	defer ir.customMu.Unlock()

	records, err := readCustomPrefixes(ir.dataDir)
	if err != nil {
		return nil, err
	}
	norm, _ := normalizeCustomPrefixRecords(records)
	var out []CustomPrefixRecord
	for _, r := range norm {
		if ipType != "" && r.IPType != ipType {
			continue
		}
		out = append(out, r)
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out, nil
}

// AddCustomPrefix persists a newly discovered prefix if not already present.
func (ir *IPReader) AddCustomPrefix(prefix netip.Prefix, colo, sampleIP string) (bool, error) {
	prefix = prefix.Masked()
	if !prefix.IsValid() {
		return false, fmt.Errorf("invalid prefix")
	}
	ipType := "ipv6"
	if prefix.Addr().Is4() {
		ipType = "ipv4"
	}
	colo = strings.ToUpper(strings.TrimSpace(colo))
	sampleIP = strings.TrimSpace(sampleIP)

	ir.customMu.Lock()
	defer ir.customMu.Unlock()

	records, err := readCustomPrefixes(ir.dataDir)
	if err != nil {
		return false, err
	}
	norm, dirty := normalizeCustomPrefixRecords(records)
	key := prefix.String()
	for i := range norm {
		if norm[i].Prefix == key {
			if norm[i].Colo == "" && colo != "" {
				norm[i].Colo = colo
				norm[i].SampleIP = sampleIP
				dirty = true
			}
			if dirty {
				if saveErr := saveCustomPrefixes(ir.dataDir, norm); saveErr != nil {
					return false, saveErr
				}
			}
			return false, nil
		}
	}

	norm = append(norm, CustomPrefixRecord{
		Prefix:    key,
		IPType:    ipType,
		Colo:      colo,
		SampleIP:  sampleIP,
		CreatedAt: time.Now().UTC(),
	})
	if err := saveCustomPrefixes(ir.dataDir, norm); err != nil {
		return false, err
	}
	return true, nil
}

// RemoveCustomPrefix removes a saved custom prefix by CIDR string.
func (ir *IPReader) RemoveCustomPrefix(rawPrefix string) (bool, error) {
	p, err := netip.ParsePrefix(strings.TrimSpace(rawPrefix))
	if err != nil {
		return false, fmt.Errorf("invalid prefix: %w", err)
	}
	target := p.Masked().String()

	ir.customMu.Lock()
	defer ir.customMu.Unlock()

	records, err := readCustomPrefixes(ir.dataDir)
	if err != nil {
		return false, err
	}
	norm, _ := normalizeCustomPrefixRecords(records)
	kept := make([]CustomPrefixRecord, 0, len(norm))
	removed := false
	for _, r := range norm {
		if r.Prefix == target {
			removed = true
			continue
		}
		kept = append(kept, r)
	}
	if !removed {
		return false, nil
	}
	if err := saveCustomPrefixes(ir.dataDir, kept); err != nil {
		return false, err
	}
	return true, nil
}

func (ir *IPReader) loadCustomPrefixStrings(ipType string) []string {
	records, err := ir.ListCustomPrefixes(ipType)
	if err != nil || len(records) == 0 {
		return nil
	}
	out := make([]string, 0, len(records))
	for _, r := range records {
		out = append(out, r.Prefix)
	}
	return out
}

func (ir *IPReader) loadCustomPrefixes(ipType string) []netip.Prefix {
	records, err := ir.ListCustomPrefixes(ipType)
	if err != nil || len(records) == 0 {
		return nil
	}
	out := make([]netip.Prefix, 0, len(records))
	for _, r := range records {
		if p, err := netip.ParsePrefix(r.Prefix); err == nil {
			out = append(out, p.Masked())
		}
	}
	return out
}

func normalizeCustomPrefixRecords(records []CustomPrefixRecord) ([]CustomPrefixRecord, bool) {
	seen := make(map[string]bool, len(records))
	out := make([]CustomPrefixRecord, 0, len(records))
	changed := false
	for _, r := range records {
		p, err := netip.ParsePrefix(strings.TrimSpace(r.Prefix))
		if err != nil {
			changed = true
			continue
		}
		p = p.Masked()
		key := p.String()
		if seen[key] {
			changed = true
			continue
		}
		seen[key] = true
		ipType := "ipv6"
		if p.Addr().Is4() {
			ipType = "ipv4"
		}
		if r.IPType != ipType || r.Prefix != key {
			changed = true
		}
		r.Prefix = key
		r.IPType = ipType
		r.Colo = strings.ToUpper(strings.TrimSpace(r.Colo))
		if r.CreatedAt.IsZero() {
			r.CreatedAt = time.Now().UTC()
			changed = true
		} else {
			r.CreatedAt = r.CreatedAt.UTC()
		}
		out = append(out, r)
	}
	return out, changed
}

func readCustomPrefixes(dataDir string) ([]CustomPrefixRecord, error) {
	f, err := os.Open(filepath.Join(dataDir, "cache", customPrefixesFileName))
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
	if info.Size() > customPrefixesMaxFileSize {
		return nil, fmt.Errorf("custom prefixes file exceeds %d bytes", customPrefixesMaxFileSize)
	}
	var records []CustomPrefixRecord
	decoder := json.NewDecoder(io.LimitReader(f, customPrefixesMaxFileSize+1))
	err = decoder.Decode(&records)
	if err == nil {
		var extra any
		if trailing := decoder.Decode(&extra); trailing != io.EOF {
			return nil, fmt.Errorf("invalid trailing custom prefixes data")
		}
	}
	return records, err
}

func saveCustomPrefixes(dataDir string, records []CustomPrefixRecord) error {
	dir := filepath.Join(dataDir, "cache")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "custom-prefixes-*.tmp")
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
	return os.Rename(f.Name(), filepath.Join(dir, customPrefixesFileName))
}
