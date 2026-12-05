package server

import (
	"cloudflare-speedtest/internal/tester"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
)

const maxManualVerifyBatch = 50

type verifyManualIPsRequest struct {
	Addresses string   `json:"addresses"`
	IPs       []string `json:"ips,omitempty"`
	UseTLS    *bool    `json:"use_tls,omitempty"`
}

type manualIPVerifyResult struct {
	Input         string   `json:"input"`
	IP            string   `json:"ip,omitempty"`
	IPType        string   `json:"ip_type,omitempty"`
	Colo          string   `json:"colo,omitempty"`
	FriendlyColo  string   `json:"friendly_colo,omitempty"`
	LatencyMs     float64  `json:"latency_ms,omitempty"`
	Action        string   `json:"action"`
	InSource      bool     `json:"in_source"`
	NewPrefix     bool     `json:"new_prefix,omitempty"`
	PartialScope  bool     `json:"partial_scope"`
	SourcePrefix  string   `json:"source_prefix,omitempty"`
	LocalPrefix   string   `json:"local_prefix,omitempty"`
	ExistingColos []string `json:"existing_colos,omitempty"`
	Message       string   `json:"message"`
}

type manualIPView struct {
	ManualIPRecord
	FriendlyColo string `json:"friendly_colo"`
}

type customPrefixView struct {
	tester.CustomPrefixRecord
	FriendlyColo string `json:"friendly_colo,omitempty"`
}

func (s *Server) getManualIPs(w http.ResponseWriter, r *http.Request) {
	domain, _, err := s.resolveTargetDomain()
	if err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ipType := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("ip_type")))
	if ipType == "all" {
		ipType = ""
	} else if ipType != "" && ipType != "ipv4" && ipType != "ipv6" {
		ipType = s.config.Test.IPType
	}
	useTLS := s.config.Test.UseTLS
	if q := r.URL.Query().Get("use_tls"); q == "true" || q == "false" {
		useTLS = q == "true"
	}

	store, storeErr := openManualIPStore(s.dataDir)
	if storeErr != nil {
		fmt.Printf("Unable to read manual IP store: %v\n", storeErr)
	}
	records := store.list(domain, ipType, useTLS)
	views := make([]manualIPView, 0, len(records))
	for _, rec := range records {
		views = append(views, manualIPView{
			ManualIPRecord: rec,
			FriendlyColo:   s.coloManager.GetFriendlyName(rec.Colo),
		})
	}
	customPrefixes, customErr := s.ipReader.ListCustomPrefixes(ipType)
	if customErr != nil {
		fmt.Printf("Unable to read custom prefixes: %v\n", customErr)
	}
	prefixViews := make([]customPrefixView, 0, len(customPrefixes))
	for _, cp := range customPrefixes {
		friendly := ""
		if cp.Colo != "" {
			friendly = s.coloManager.GetFriendlyName(cp.Colo)
		}
		prefixViews = append(prefixViews, customPrefixView{
			CustomPrefixRecord: cp,
			FriendlyColo:       friendly,
		})
	}
	s.writeJSON(w, http.StatusOK, map[string]any{
		"domain":          domain,
		"ip_type":         ipType,
		"use_tls":         useTLS,
		"records":         views,
		"count":           len(views),
		"custom_prefixes": prefixViews,
	})
}

func (s *Server) deleteManualIP(w http.ResponseWriter, r *http.Request) {
	if s.IsTesting() {
		s.writeError(w, http.StatusConflict, "请先停止当前测试再删除参考记录")
		return
	}
	domain, _, err := s.resolveTargetDomain()
	if err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	useTLS := s.config.Test.UseTLS
	if q := r.URL.Query().Get("use_tls"); q == "true" || q == "false" {
		useTLS = q == "true"
	}
	ip := strings.TrimSpace(r.URL.Query().Get("ip"))
	prefixParam := strings.TrimSpace(r.URL.Query().Get("prefix"))
	ipType := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("ip_type")))
	if ipType == "all" {
		ipType = ""
	}

	if prefixParam != "" {
		removed, rmErr := s.ipReader.RemoveCustomPrefix(prefixParam)
		if rmErr != nil {
			s.writeError(w, http.StatusBadRequest, "网段格式无效: "+rmErr.Error())
			return
		}
		if !removed {
			s.writeError(w, http.StatusNotFound, "未找到对应的扩展网段")
			return
		}
		s.writeJSON(w, http.StatusOK, map[string]string{"message": "已移除扩展扫描网段"})
		return
	}

	store, storeErr := openManualIPStore(s.dataDir)
	if storeErr != nil {
		s.writeError(w, http.StatusInternalServerError, "无法读取参考记录: "+storeErr.Error())
		return
	}
	if ip != "" {
		if !store.deleteIP(ip, domain, useTLS) {
			s.writeError(w, http.StatusNotFound, "未找到对应的参考记录")
			return
		}
		if err := store.flush(); err != nil {
			s.writeError(w, http.StatusInternalServerError, "保存参考记录失败: "+err.Error())
			return
		}
		s.writeJSON(w, http.StatusOK, map[string]string{"message": "已删除参考记录"})
		return
	}

	removed := store.clearScope(domain, ipType, useTLS)
	if err := store.flush(); err != nil {
		s.writeError(w, http.StatusInternalServerError, "保存参考记录失败: "+err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{
		"message": fmt.Sprintf("已清理 %d 条参考记录", removed),
		"removed": removed,
	})
}

func (s *Server) verifyManualIPs(w http.ResponseWriter, r *http.Request) {
	if s.IsTesting() {
		s.writeError(w, http.StatusConflict, "请先停止当前测速或粗检后再验证指定 IP")
		return
	}

	var req verifyManualIPsRequest
	if err := s.readJSON(r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "请求格式错误: "+err.Error())
		return
	}

	tokens := collectManualTokens(req.Addresses, req.IPs)
	if len(tokens) == 0 {
		s.writeError(w, http.StatusBadRequest, "请输入至少一个 IP 地址")
		return
	}

	type parsedTarget struct {
		input  string
		addr   netip.Addr
		ipType string
	}
	results := make([]manualIPVerifyResult, len(tokens))
	validTargets := make([]int, 0, len(tokens))
	parsedMap := make(map[int]parsedTarget)
	seenAddr := make(map[netip.Addr]bool)

	for i, raw := range tokens {
		addr, errMsg := parseManualIPToken(raw)
		if errMsg != "" {
			results[i] = manualIPVerifyResult{
				Input:   raw,
				Action:  "invalid",
				Message: errMsg,
			}
			continue
		}
		if seenAddr[addr] {
			results[i] = manualIPVerifyResult{
				Input:   raw,
				IP:      addr.String(),
				Action:  "invalid",
				Message: "输入列表中存在重复 IP，已跳过",
			}
			continue
		}
		seenAddr[addr] = true
		ipType := "ipv6"
		if addr.Is4() {
			ipType = "ipv4"
		}
		parsedMap[i] = parsedTarget{input: raw, addr: addr, ipType: ipType}
		validTargets = append(validTargets, i)
	}

	if len(validTargets) == 0 {
		s.writeJSON(w, http.StatusOK, map[string]any{
			"results": results,
			"summary": map[string]int{"total": len(results), "added": 0, "updated": 0, "unchanged": 0, "failed": 0, "invalid": len(results)},
		})
		return
	}
	if len(validTargets) > maxManualVerifyBatch {
		s.writeError(w, http.StatusBadRequest, fmt.Sprintf("单次最多验证 %d 个有效 IP，请分批验证", maxManualVerifyBatch))
		return
	}

	domain, filePath, err := s.resolveTargetDomain()
	if err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	useTLS := s.config.Test.UseTLS
	if req.UseTLS != nil {
		useTLS = *req.UseTLS
	}

	probeTimeout := min(max(2, s.config.Test.Timeout), 8)
	probe := s.probeColoFunc
	if probe == nil {
		enhancedTester := tester.NewEnhanced(probeTimeout)
		enhancedTester.SetConfig(domain, filePath, float64(s.config.Test.DownloadTime))
		probe = enhancedTester.TestDataCenterOnlyContext
	}

	type probeOutcome struct {
		colo      string
		latencyMs float64
		err       error
	}
	outcomes := make(map[int]probeOutcome, len(validTargets))
	var outcomesMu sync.Mutex
	jobs := make(chan int, len(validTargets))
	for _, idx := range validTargets {
		jobs <- idx
	}
	close(jobs)

	workers := min(4, len(validTargets))
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobs {
				if r.Context().Err() != nil {
					return
				}
				target := parsedMap[idx]
				colo, latency, probeErr := probe(r.Context(), target.addr.String(), useTLS, probeTimeout)
				outcomesMu.Lock()
				outcomes[idx] = probeOutcome{
					colo:      strings.ToUpper(strings.TrimSpace(colo)),
					latencyMs: roundLatencyMs(latency),
					err:       probeErr,
				}
				outcomesMu.Unlock()
			}
		}()
	}
	wg.Wait()

	// Load caches/stores and reconcile results sequentially in input order.
	prefixesByType := make(map[string][]netip.Prefix)
	pc, pcErr := openPrefixCache(s.dataDir, domain, s.config.Test.IPType, useTLS)
	if pcErr != nil {
		fmt.Printf("Unable to read prefix cache; existing file preserved: %v\n", pcErr)
	}
	history := openIPHistoryForVerify(s.dataDir, domain, useTLS)
	manualStore, manualErr := openManualIPStore(s.dataDir)
	if manualErr != nil {
		fmt.Printf("Unable to read manual IP store; existing file preserved: %v\n", manualErr)
	}

	summary := map[string]int{
		"total":     len(results),
		"added":     0,
		"updated":   0,
		"unchanged": 0,
		"reverted":  0,
		"failed":    0,
		"invalid":   len(results) - len(validTargets),
	}

	for _, idx := range validTargets {
		target := parsedMap[idx]
		out, ok := outcomes[idx]
		ipStr := target.addr.String()
		if !ok || out.err != nil || out.colo == "" {
			errText := "未返回有效机房信息"
			if ok && out.err != nil {
				var statusErr *tester.DataCenterHTTPError
				if errors.As(out.err, &statusErr) && statusErr.StatusCode == 429 {
					errText = "收到 HTTP 429 限流，请稍后再试"
				} else {
					errText = out.err.Error()
				}
			}
			results[idx] = manualIPVerifyResult{
				Input:   target.input,
				IP:      ipStr,
				IPType:  target.ipType,
				Action:  "failed",
				Message: "验证失败：" + errText,
			}
			summary["failed"]++
			continue
		}

		if _, loaded := prefixesByType[target.ipType]; !loaded {
			prefixes, prefErr := s.ipReader.ReadPrefixes(target.ipType)
			if prefErr == nil {
				prefixesByType[target.ipType] = prefixes
			} else {
				prefixesByType[target.ipType] = nil
			}
		}

		sourcePrefix, inSource := findContainingPrefix(prefixesByType[target.ipType], target.addr)
		friendly := s.coloManager.GetFriendlyName(out.colo)
		manualRec, hasManual := manualStore.find(ipStr, domain, useTLS)
		historyColo, hasHistory := history.find(ipStr)

		var existingColos []string
		var prefixHasColo, partialOnly bool
		if inSource {
			existingColos, prefixHasColo, partialOnly = pc.prefixColoStatusScope(sourcePrefix, out.colo, target.ipType)
		}

		res := manualIPVerifyResult{
			Input:         target.input,
			IP:            ipStr,
			IPType:        target.ipType,
			Colo:          out.colo,
			FriendlyColo:  friendly,
			LatencyMs:     out.latencyMs,
			InSource:      inSource,
			ExistingColos: existingColos,
		}
		if inSource {
			res.SourcePrefix = sourcePrefix.Masked().String()
		}
		res.LocalPrefix = deriveManualLocalPrefix(target.addr, res.SourcePrefix, "")

		// Case 1: Matches existing non-partial prefix record in local cache.
		if inSource && prefixHasColo && !partialOnly {
			if hasManual && manualRec.Colo != out.colo {
				manualStore.deleteIP(ipStr, domain, useTLS)
				_ = history.observe(ipStr, out.colo)
				res.Action = "reverted"
				res.Message = fmt.Sprintf("本机实测为 %s（与网段 %s 本机已有主记录一致），已移除旧参考机房 %s", friendly, res.SourcePrefix, manualRec.Colo)
				summary["reverted"]++
			} else {
				res.Action = "unchanged"
				res.Message = fmt.Sprintf("本机实测为 %s，与网段 %s 已有测试结果一致，未改动记录", friendly, res.SourcePrefix)
				summary["unchanged"]++
			}
			results[idx] = res
			continue
		}

		// Case 2: Exact IP already recorded with the same colo (either in manual store or history).
		if (hasManual && manualRec.Colo == out.colo) || (!hasManual && hasHistory && historyColo == out.colo && (!inSource || prefixHasColo)) {
			res.PartialScope = true
			res.Action = "unchanged"
			res.Message = fmt.Sprintf("本机实测为 %s，与本地已有参考记录一致，未改动", friendly)
			summary["unchanged"]++
			results[idx] = res
			continue
		}

		// Case 3: New datacenter (or new prefix / new IP in a partial-only colo) -> add to records.
		discoveredPrefix := sourcePrefix
		newPrefixAdded := false
		if !inSource {
			discoveredPrefix = tester.DefaultPrefixForAddr(target.addr)
			res.SourcePrefix = discoveredPrefix.String()
			addedPrefix, addErr := s.ipReader.AddCustomPrefix(discoveredPrefix, out.colo, ipStr)
			if addErr != nil {
				fmt.Printf("Unable to save custom prefix %s: %v\n", discoveredPrefix, addErr)
			} else if addedPrefix {
				newPrefixAdded = true
				res.NewPrefix = true
				prefixesByType[target.ipType] = append(prefixesByType[target.ipType], discoveredPrefix)
			}
		}

		now := time.Now().UTC()
		upsertAction, refIP := manualStore.upsert(ManualIPRecord{
			IP:            ipStr,
			Colo:          out.colo,
			Domain:        domain,
			UseTLS:        useTLS,
			IPType:        target.ipType,
			SourcePrefix:  res.SourcePrefix,
			LocalPrefix:   res.LocalPrefix,
			InSource:      inSource,
			PartialScope:  true,
			ExistingColos: existingColos,
			MinLatencyMs:  out.latencyMs,
			VerifiedAt:    now,
			CreatedAt:     now,
		})

		bucketLabel := res.SourcePrefix
		if res.LocalPrefix != "" && res.LocalPrefix != res.SourcePrefix {
			bucketLabel = res.LocalPrefix
		}

		res.PartialScope = true
		if upsertAction == "unchanged" {
			res.Action = "unchanged"
			summary["unchanged"]++
			if refIP != "" && refIP != ipStr {
				res.Message = fmt.Sprintf("本机实测为 %s，同网段 %s 已有更优参考 IP %s，已精简未重复保存", friendly, bucketLabel, refIP)
			} else {
				res.Message = fmt.Sprintf("本机实测为 %s，与本地已有参考记录一致，未改动", friendly)
			}
			results[idx] = res
			continue
		}

		_ = history.observe(ipStr, out.colo)
		if discoveredPrefix.IsValid() {
			pc.observeScope(discoveredPrefix, ipStr, out.colo, target.ipType, out.latencyMs, true)
		}

		if upsertAction == "updated" {
			res.Action = "updated"
			summary["updated"]++
		} else {
			res.Action = "added"
			summary["added"]++
		}

		if upsertAction == "updated" && refIP != "" && refIP != ipStr {
			res.Message = fmt.Sprintf("发现同网段 %s 更低延迟的 %s 参考 IP（已精简替换原记录 %s）", bucketLabel, friendly, refIP)
		} else if inSource {
			if len(existingColos) > 0 && !prefixHasColo {
				res.Message = fmt.Sprintf("发现新机房 %s（网段 %s 原有本机记录为 %s）；已收录为单 IP/部分参考", friendly, res.SourcePrefix, strings.Join(existingColos, "/"))
			} else if prefixHasColo && partialOnly {
				res.Message = fmt.Sprintf("已收录 %s 的参考 IP（网段 %s）", friendly, res.SourcePrefix)
			} else {
				res.Message = fmt.Sprintf("发现新机房 %s 并已收录（仅验证单 IP，作为网段 %s 的部分/单点参考）", friendly, res.SourcePrefix)
			}
		} else if newPrefixAdded {
			res.Message = fmt.Sprintf("发现新机房 %s 与新网段 %s，已保存该网段与参考 IP，下次扫描将一起扫", friendly, res.SourcePrefix)
		} else {
			res.Message = fmt.Sprintf("发现新机房 %s（所属扩展网段 %s 已在扫描列表），已保存为单 IP/部分参考", friendly, res.SourcePrefix)
		}
		results[idx] = res
	}

	_ = manualStore.flush()
	_ = history.flush()
	_ = pc.flush()

	s.writeJSON(w, http.StatusOK, map[string]any{
		"domain":  domain,
		"use_tls": useTLS,
		"results": results,
		"summary": summary,
	})
}

func openIPHistoryForVerify(dataDir, domain string, useTLS bool) *ipHistory {
	history, err := openIPHistory(dataDir, domain, useTLS)
	if err != nil {
		fmt.Printf("Unable to read colo IP history; existing file preserved: %v\n", err)
	}
	return history
}

func collectManualTokens(addresses string, ips []string) []string {
	replacer := strings.NewReplacer(",", " ", "，", " ", ";", " ", "；", " ", "\r", " ", "\t", " ")
	var all []string
	for _, line := range strings.Split(addresses, "\n") {
		if idx := strings.IndexByte(line, '#'); idx >= 0 {
			line = line[:idx]
		}
		for _, p := range strings.Fields(replacer.Replace(line)) {
			if trimmed := strings.TrimSpace(p); trimmed != "" {
				all = append(all, trimmed)
			}
		}
	}
	for _, p := range ips {
		if idx := strings.IndexByte(p, '#'); idx >= 0 {
			p = p[:idx]
		}
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			all = append(all, trimmed)
		}
	}
	return all
}

func parseManualIPToken(raw string) (netip.Addr, string) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return netip.Addr{}, "空地址"
	}

	// Handle direct IPv4/IPv6 first so unbracketed IPv6 is never split as host:port.
	if addr, err := netip.ParseAddr(s); err == nil {
		return validatePublicAddr(addr)
	}

	// Strip brackets like [2606:4700::1] or host:port like 104.16.1.2:443 / [2606:4700::1]:443.
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		if addr, err := netip.ParseAddr(strings.TrimSuffix(strings.TrimPrefix(s, "["), "]")); err == nil {
			return validatePublicAddr(addr)
		}
	}
	if host, _, err := net.SplitHostPort(s); err == nil {
		if addr, addrErr := netip.ParseAddr(host); addrErr == nil {
			return validatePublicAddr(addr)
		}
	}

	// Accept host CIDRs (/32 or /128), reject wider CIDRs cleanly.
	if prefix, err := netip.ParsePrefix(s); err == nil {
		if prefix.Bits() == prefix.Addr().BitLen() {
			return validatePublicAddr(prefix.Addr())
		}
		return netip.Addr{}, "请输入具体 IP 地址（暂不直接验证网段 CIDR，请填写其中的单个或多个 IP）"
	}

	return netip.Addr{}, "IP 地址格式无效"
}

func validatePublicAddr(addr netip.Addr) (netip.Addr, string) {
	if addr.Zone() != "" || addr.IsUnspecified() || addr.IsLoopback() || addr.IsMulticast() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() {
		return netip.Addr{}, "请输入有效的公网 IP 地址"
	}
	return addr, ""
}

func findContainingPrefix(prefixes []netip.Prefix, addr netip.Addr) (netip.Prefix, bool) {
	for _, p := range prefixes {
		if p.Contains(addr) {
			return p, true
		}
	}
	return netip.Prefix{}, false
}
