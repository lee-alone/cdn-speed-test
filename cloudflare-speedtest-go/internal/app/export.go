package app

import (
	"cloudflare-speedtest/internal/resultmanager"
	"encoding/json"
	"fmt"
	"io"
	"net/netip"
	"os"
	"sort"
	"strings"
	"time"
)

// ExportResultsToWriter writes test results in CSV, JSON, or TXT format.
func (s *Service) ExportResultsToWriter(w io.Writer, opts ExportResultsOptions) error {
	manager := s.resultManager
	if opts.QualifiedOnly {
		qualified := manager.GetQualifiedResults()
		manager = resultmanager.New(len(qualified) + 1)
		for _, result := range qualified {
			manager.UpsertResult(result)
		}
		manager.SetTotal(len(qualified))
	}

	var exportFormat resultmanager.ExportFormat
	switch strings.ToLower(strings.TrimSpace(opts.Format)) {
	case "csv":
		exportFormat = resultmanager.FormatCSV
	case "json":
		exportFormat = resultmanager.FormatJSON
	case "txt":
		exportFormat = resultmanager.FormatTXT
	default:
		return fmt.Errorf("不支持的导出格式 %q（支持 csv、json、txt）", opts.Format)
	}

	sortBy := opts.SortBy
	if sortBy == "" {
		sortBy = "stability"
	}
	return manager.Export(w, exportFormat, sortBy, opts.Ascending)
}

// ExportResultsToFile writes test results to the specified file path.
func (s *Service) ExportResultsToFile(filePath string, opts ExportResultsOptions) error {
	f, err := os.Create(filePath)
	if err != nil {
		return fmt.Errorf("创建导出文件失败: %w", err)
	}
	defer f.Close()

	if err := s.ExportResultsToWriter(f, opts); err != nil {
		return err
	}
	return f.Sync()
}

// GetColoExportData aggregates cached census, manual, and historical observations for a datacenter.
func (s *Service) GetColoExportData(colo, ipTypeOpt string, useTLSOpt *bool) (*ColoExportData, error) {
	cfg := s.GetConfig()
	code := strings.ToUpper(strings.TrimSpace(colo))
	if code == "" {
		return nil, fmt.Errorf("请指定要导出的机房代码")
	}
	domain, _, err := s.resolveTargetDomain()
	if err != nil {
		return nil, err
	}

	ipType := cfg.Test.IPType
	if ipTypeOpt == "ipv4" || ipTypeOpt == "ipv6" {
		ipType = ipTypeOpt
	}
	useTLS := cfg.Test.UseTLS
	if useTLSOpt != nil {
		useTLS = *useTLSOpt
	}

	pc, pcErr := s.getCachedPrefixCache(domain, ipType, useTLS)
	manualStore, manualErr := s.getCachedManualStore()
	history, histErr := s.getCachedIPHistory(domain, useTLS)

	key := coloExportCacheKey{domain: domain, ipType: ipType, useTLS: useTLS, colo: code}
	mc := s.memCache()
	mc.mu.Lock()
	if cached, ok := mc.coloExports[key]; ok && cached != nil {
		cp := *cached
		cp.IPs = append([]string(nil), cached.IPs...)
		cp.Prefixes = append([]string(nil), cached.Prefixes...)
		cp.Records = append([]ColoExportRecord(nil), cached.Records...)
		mc.mu.Unlock()
		return &cp, nil
	}
	mc.mu.Unlock()

	data := s.collectColoExportData(domain, ipType, useTLS, code, pc, pcErr, manualStore, manualErr, history, histErr)
	if pcErr == nil && manualErr == nil && histErr == nil {
		mc.mu.Lock()
		saved := data
		saved.IPs = append([]string(nil), data.IPs...)
		saved.Prefixes = append([]string(nil), data.Prefixes...)
		saved.Records = append([]ColoExportRecord(nil), data.Records...)
		mc.coloExports[key] = &saved
		mc.mu.Unlock()
	}
	return &data, nil
}

// FormatColoExportTXT formats a ColoExportData payload as plain-text IP lines with header comments.
func FormatColoExportTXT(data *ColoExportData) string {
	if data == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf("# Cloudflare Colo Export: %s\n", data.FriendlyColo))
	b.WriteString(fmt.Sprintf("# Domain: %s | IPType: %s | TLS: %v | IPs: %d | Prefixes: %d\n",
		data.Domain, strings.ToUpper(data.IPType), data.UseTLS, data.IPCount, data.PrefixCount))
	for _, ip := range data.IPs {
		b.WriteString(ip)
		b.WriteByte('\n')
	}
	return b.String()
}

// FormatColoExportJSON formats a ColoExportData payload as indented JSON.
func FormatColoExportJSON(data *ColoExportData) ([]byte, error) {
	return json.MarshalIndent(data, "", "  ")
}

func (s *Service) collectColoExportData(
	domain, ipType string,
	useTLS bool,
	colo string,
	pc *prefixCache, pcErr error,
	manualStore *manualIPStore, manualErr error,
	history *ipHistory, histErr error,
) ColoExportData {
	type mergedEntry struct {
		rec     ColoExportRecord
		sources map[string]bool
	}
	byIP := make(map[string]*mergedEntry)
	prefixSet := make(map[string]bool)

	addSample := func(ip, prefix, localPrefix, source string, partial bool, latencyMs float64, lastSeen time.Time) {
		addr, err := netip.ParseAddr(strings.TrimSpace(ip))
		if err != nil {
			return
		}
		if addr.Is4() != (ipType == "ipv4") {
			return
		}
		normIP := addr.String()
		if localPrefix == "" {
			localPrefix = deriveManualLocalPrefix(addr, prefix, "")
		}
		entry, exists := byIP[normIP]
		if !exists {
			entry = &mergedEntry{
				rec: ColoExportRecord{
					IP:           normIP,
					Colo:         colo,
					Prefix:       prefix,
					LocalPrefix:  localPrefix,
					Partial:      partial,
					MinLatencyMs: roundLatencyMs(latencyMs),
					LastSeen:     lastSeen,
				},
				sources: make(map[string]bool),
			}
			byIP[normIP] = entry
		} else {
			if entry.rec.Prefix == "" && prefix != "" {
				entry.rec.Prefix = prefix
			}
			if entry.rec.LocalPrefix == "" && localPrefix != "" {
				entry.rec.LocalPrefix = localPrefix
			}
			if !partial {
				entry.rec.Partial = false
			}
			lat := roundLatencyMs(latencyMs)
			if lat > 0 && (entry.rec.MinLatencyMs <= 0 || lat < entry.rec.MinLatencyMs) {
				entry.rec.MinLatencyMs = lat
			}
			if lastSeen.After(entry.rec.LastSeen) {
				entry.rec.LastSeen = lastSeen
			}
		}
		entry.sources[source] = true
	}

	if pcErr == nil && pc != nil {
		pc.mu.Lock()
		for _, r := range pc.records {
			if r.Domain != domain || r.UseTLS != useTLS || r.IPType != ipType {
				continue
			}
			hit, ok := r.Colos[colo]
			if !ok {
				continue
			}
			if r.Prefix != "" {
				prefixSet[r.Prefix] = true
			}
			if hit.SampleIP != "" {
				addSample(hit.SampleIP, r.Prefix, "", "census", hit.Partial, hit.MinLatencyMs, hit.LastSeen)
			}
			for _, s := range hit.Samples {
				if s.IP != "" {
					addSample(s.IP, r.Prefix, "", "census", hit.Partial, s.LatencyMs, hit.LastSeen)
				}
			}
		}
		pc.mu.Unlock()
	}

	if manualErr == nil && manualStore != nil {
		for _, r := range manualStore.list(domain, ipType, useTLS) {
			if r.Colo != colo {
				continue
			}
			if r.SourcePrefix != "" {
				prefixSet[r.SourcePrefix] = true
			}
			addSample(r.IP, r.SourcePrefix, r.LocalPrefix, "manual", r.PartialScope, r.MinLatencyMs, r.VerifiedAt)
		}
	}

	if histErr == nil && history != nil {
		history.mu.Lock()
		for _, r := range history.records {
			if r.Domain != domain || r.UseTLS != useTLS || r.DataCenter != colo {
				continue
			}
			addr, parseErr := netip.ParseAddr(strings.TrimSpace(r.IP))
			if parseErr != nil || addr.Is4() != (ipType == "ipv4") {
				continue
			}
			broad := historyNeighborhood(addr.String(), true).String()
			local := historyNeighborhood(addr.String(), false).String()
			addSample(addr.String(), broad, local, "history", false, 0, r.Verified)
		}
		history.mu.Unlock()
	}

	records := make([]ColoExportRecord, 0, len(byIP))
	for _, entry := range byIP {
		sources := make([]string, 0, len(entry.sources))
		for src := range entry.sources {
			sources = append(sources, src)
		}
		sort.Strings(sources)
		entry.rec.Sources = sources
		records = append(records, entry.rec)
	}

	sort.SliceStable(records, func(i, j int) bool {
		if records[i].Partial != records[j].Partial {
			return !records[i].Partial
		}
		li, lj := records[i].MinLatencyMs, records[j].MinLatencyMs
		if (li > 0) != (lj > 0) {
			return li > 0
		}
		if li != lj {
			return li < lj
		}
		if !records[i].LastSeen.Equal(records[j].LastSeen) {
			return records[i].LastSeen.After(records[j].LastSeen)
		}
		return records[i].IP < records[j].IP
	})

	ips := make([]string, 0, len(records))
	for _, rec := range records {
		ips = append(ips, rec.IP)
	}
	prefixes := make([]string, 0, len(prefixSet))
	for p := range prefixSet {
		prefixes = append(prefixes, p)
	}
	sort.Strings(prefixes)

	return ColoExportData{
		Colo:         colo,
		FriendlyColo: s.coloManager.GetFriendlyName(colo),
		Domain:       domain,
		IPType:       ipType,
		UseTLS:       useTLS,
		ExportedAt:   time.Now().UTC(),
		IPCount:      len(ips),
		PrefixCount:  len(prefixes),
		IPs:          ips,
		Prefixes:     prefixes,
		Records:      records,
	}
}

// SanitizeExportFilenamePart returns a safe filename token for datacenter codes.
func SanitizeExportFilenamePart(raw string) string {
	var b strings.Builder
	for _, r := range raw {
		if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "unknown"
	}
	return b.String()
}
