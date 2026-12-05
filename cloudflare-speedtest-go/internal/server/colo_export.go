package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/netip"
	"sort"
	"strings"
	"time"
)

type coloExportRecord struct {
	IP           string    `json:"ip"`
	Colo         string    `json:"colo"`
	Prefix       string    `json:"prefix,omitempty"`
	LocalPrefix  string    `json:"local_prefix,omitempty"`
	Sources      []string  `json:"sources"`
	Partial      bool      `json:"partial,omitempty"`
	MinLatencyMs float64   `json:"min_latency_ms,omitempty"`
	LastSeen     time.Time `json:"last_seen,omitempty"`
}

type coloExportResponse struct {
	Colo         string             `json:"colo"`
	FriendlyColo string             `json:"friendly_colo"`
	Domain       string             `json:"domain"`
	IPType       string             `json:"ip_type"`
	UseTLS       bool               `json:"use_tls"`
	ExportedAt   time.Time          `json:"exported_at"`
	IPCount      int                `json:"ip_count"`
	PrefixCount  int                `json:"prefix_count"`
	IPs          []string           `json:"ips"`
	Prefixes     []string           `json:"prefixes"`
	Records      []coloExportRecord `json:"records"`
}

func (s *Server) exportPrefixCensusByColo(w http.ResponseWriter, r *http.Request) {
	colo := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("colo")))
	if colo == "" {
		s.writeError(w, http.StatusBadRequest, "请指定要导出的机房代码 (colo)")
		return
	}
	domain, _, err := s.resolveTargetDomain()
	if err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	ipType := s.config.Test.IPType
	if q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("ip_type"))); q == "ipv4" || q == "ipv6" {
		ipType = q
	}
	useTLS := s.config.Test.UseTLS
	if q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("use_tls"))); q == "true" || q == "false" {
		useTLS = q == "true"
	}
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "" {
		format = "json"
	}
	if format != "json" && format != "txt" {
		s.writeError(w, http.StatusBadRequest, "不支持的导出格式，仅支持 json 或 txt")
		return
	}

	data := s.collectColoExportData(domain, ipType, useTLS, colo)
	safeFileTag := sanitizeExportFilenamePart(colo)

	if format == "txt" {
		var b strings.Builder
		b.WriteString(fmt.Sprintf("# Cloudflare Colo Export: %s\n", data.FriendlyColo))
		b.WriteString(fmt.Sprintf("# Domain: %s | IPType: %s | TLS: %v | IPs: %d | Prefixes: %d\n",
			data.Domain, strings.ToUpper(data.IPType), data.UseTLS, data.IPCount, data.PrefixCount))
		for _, ip := range data.IPs {
			b.WriteString(ip)
			b.WriteByte('\n')
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="cf-colo-%s-%s.txt"`, safeFileTag, data.IPType))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(b.String()))
		return
	}

	download := r.URL.Query().Get("download")
	if download == "1" || strings.EqualFold(download, "true") {
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="cf-colo-%s-%s.json"`, safeFileTag, data.IPType))
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		_ = enc.Encode(data)
		return
	}

	s.writeJSON(w, http.StatusOK, data)
}

func (s *Server) collectColoExportData(domain, ipType string, useTLS bool, colo string) coloExportResponse {
	type mergedEntry struct {
		rec     coloExportRecord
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
				rec: coloExportRecord{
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

	if pc, err := openPrefixCache(s.dataDir, domain, ipType, useTLS); err == nil {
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
		}
		pc.mu.Unlock()
	}

	if manualStore, err := openManualIPStore(s.dataDir); err == nil {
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

	if history, err := openIPHistory(s.dataDir, domain, useTLS); err == nil {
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

	records := make([]coloExportRecord, 0, len(byIP))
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

	return coloExportResponse{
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

func sanitizeExportFilenamePart(raw string) string {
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
