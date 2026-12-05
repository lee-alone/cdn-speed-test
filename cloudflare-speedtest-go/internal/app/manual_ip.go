package app

import (
	"cloudflare-speedtest/internal/tester"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"
)

const maxManualVerifyBatch = 50

// GetManualIPs lists saved manual reference IPs and custom prefixes for the scope.
func (s *Service) GetManualIPs(ipTypeOpt string, useTLSOpt *bool) (*ManualIPListResponse, error) {
	cfg := s.GetConfig()
	domain, _, err := s.resolveTargetDomain()
	if err != nil {
		return nil, err
	}
	ipType := strings.ToLower(strings.TrimSpace(ipTypeOpt))
	if ipType == "all" {
		ipType = ""
	} else if ipType != "" && ipType != "ipv4" && ipType != "ipv6" {
		ipType = cfg.Test.IPType
	}
	useTLS := cfg.Test.UseTLS
	if useTLSOpt != nil {
		useTLS = *useTLSOpt
	}

	store, storeErr := s.getCachedManualStore()
	if storeErr != nil {
		fmt.Printf("Unable to read manual IP store: %v\n", storeErr)
	}
	records := store.list(domain, ipType, useTLS)
	views := make([]ManualIPView, 0, len(records))
	for _, rec := range records {
		views = append(views, ManualIPView{
			ManualIPRecord: rec,
			FriendlyColo:   s.coloManager.GetFriendlyName(rec.Colo),
		})
	}

	customPrefixes, customErr := s.getCachedCustomPrefixes(ipType)
	if customErr != nil {
		fmt.Printf("Unable to read custom prefixes: %v\n", customErr)
	}
	prefixViews := make([]CustomPrefixView, 0, len(customPrefixes))
	for _, cp := range customPrefixes {
		friendly := ""
		if cp.Colo != "" {
			friendly = s.coloManager.GetFriendlyName(cp.Colo)
		}
		prefixViews = append(prefixViews, CustomPrefixView{
			Prefix:       cp.Prefix,
			Colo:         cp.Colo,
			SampleIP:     cp.SampleIP,
			FriendlyColo: friendly,
		})
	}

	return &ManualIPListResponse{
		Domain:         domain,
		IPType:         ipType,
		UseTLS:         useTLS,
		Records:        views,
		CustomPrefixes: prefixViews,
	}, nil
}

// DeleteManualIP removes a single saved manual IP record.
func (s *Service) DeleteManualIP(ip string, useTLSOpt *bool) error {
	if s.IsTesting() {
		return fmt.Errorf("请先停止当前测试再删除参考记录")
	}
	domain, _, err := s.resolveTargetDomain()
	if err != nil {
		return err
	}
	useTLS := s.config.Test.UseTLS
	if useTLSOpt != nil {
		useTLS = *useTLSOpt
	}

	store, storeErr := s.getCachedManualStore()
	if storeErr != nil {
		return fmt.Errorf("无法读取参考记录: %w", storeErr)
	}
	if !store.deleteIP(ip, domain, useTLS) {
		return fmt.Errorf("未找到对应的参考记录")
	}
	if err := store.flush(); err != nil {
		return fmt.Errorf("保存参考记录失败: %w", err)
	}
	s.setCachedManualStore(store)
	s.notify()
	return nil
}

// DeleteCustomPrefix removes a user-discovered custom scan prefix.
func (s *Service) DeleteCustomPrefix(prefix string) error {
	if s.IsTesting() {
		return fmt.Errorf("请先停止当前测试再删除扩展网段")
	}
	removed, err := s.ipReader.RemoveCustomPrefix(prefix)
	if err != nil {
		return fmt.Errorf("网段格式无效: %w", err)
	}
	if !removed {
		return fmt.Errorf("未找到对应的扩展网段")
	}
	s.invalidateCustomPrefixCache()
	s.notify()
	return nil
}

// ClearManualIPs clears all saved manual IP records in the specified scope.
func (s *Service) ClearManualIPs(ipTypeOpt string, useTLSOpt *bool) (int, error) {
	if s.IsTesting() {
		return 0, fmt.Errorf("请先停止当前测试再清理参考记录")
	}
	domain, _, err := s.resolveTargetDomain()
	if err != nil {
		return 0, err
	}
	ipType := strings.ToLower(strings.TrimSpace(ipTypeOpt))
	if ipType == "all" {
		ipType = ""
	}
	useTLS := s.config.Test.UseTLS
	if useTLSOpt != nil {
		useTLS = *useTLSOpt
	}

	store, storeErr := s.getCachedManualStore()
	if storeErr != nil {
		return 0, fmt.Errorf("无法读取参考记录: %w", storeErr)
	}
	removed := store.clearScope(domain, ipType, useTLS)
	if err := store.flush(); err != nil {
		return 0, fmt.Errorf("保存参考记录失败: %w", err)
	}
	s.setCachedManualStore(store)
	s.notify()
	return removed, nil
}

// VerifyManualIPs probes user-provided IPs (up to maxManualVerifyBatch per call) and reconciles
// them with local prefix caches and manual reference records.
func (s *Service) VerifyManualIPs(ctx context.Context, req ManualIPVerifyRequest) (*ManualIPVerifyResponse, error) {
	if s.IsTesting() {
		return nil, fmt.Errorf("请先停止当前测速或粗检后再验证指定 IP")
	}

	tokens := collectManualTokens(req.Addresses, req.IPs)
	if len(tokens) == 0 {
		return nil, fmt.Errorf("请输入至少一个 IP 地址")
	}

	type parsedTarget struct {
		input  string
		addr   netip.Addr
		ipType string
	}
	results := make([]ManualIPVerifyResult, len(tokens))
	validTargets := make([]int, 0, len(tokens))
	parsedMap := make(map[int]parsedTarget)
	seenAddr := make(map[netip.Addr]bool)

	for i, raw := range tokens {
		addr, errMsg := parseManualIPToken(raw)
		if errMsg != "" {
			results[i] = ManualIPVerifyResult{
				Input:   raw,
				Action:  "invalid",
				Message: errMsg,
			}
			continue
		}
		if seenAddr[addr] {
			results[i] = ManualIPVerifyResult{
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
		return &ManualIPVerifyResponse{
			Results: results,
			Summary: map[string]int{"total": len(results), "added": 0, "updated": 0, "unchanged": 0, "reverted": 0, "failed": 0, "invalid": len(results)},
		}, nil
	}
	if len(validTargets) > maxManualVerifyBatch {
		return nil, fmt.Errorf("单次最多验证 %d 个有效 IP，请分批验证", maxManualVerifyBatch)
	}

	domain, filePath, err := s.resolveTargetDomain()
	if err != nil {
		return nil, err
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
				if ctx.Err() != nil {
					return
				}
				target := parsedMap[idx]
				colo, latency, probeErr := probe(ctx, target.addr.String(), useTLS, probeTimeout)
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

	prefixesByType := make(map[string][]netip.Prefix)
	pc, pcErr := s.getCachedPrefixCache(domain, s.config.Test.IPType, useTLS)
	if pcErr != nil {
		fmt.Printf("Unable to read prefix cache; existing file preserved: %v\n", pcErr)
	}
	history, histErr := s.getCachedIPHistory(domain, useTLS)
	if histErr != nil {
		fmt.Printf("Unable to read colo IP history; existing file preserved: %v\n", histErr)
	}
	manualStore, manualErr := s.getCachedManualStore()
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

	anyNewPrefix := false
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
			results[idx] = ManualIPVerifyResult{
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
			prefixes, prefErr := s.getCachedPrefixes(target.ipType)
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

		res := ManualIPVerifyResult{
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

		if (hasManual && manualRec.Colo == out.colo) || (!hasManual && hasHistory && historyColo == out.colo && (!inSource || prefixHasColo)) {
			res.PartialScope = true
			res.Action = "unchanged"
			res.Message = fmt.Sprintf("本机实测为 %s，与本地已有参考记录一致，未改动", friendly)
			summary["unchanged"]++
			results[idx] = res
			continue
		}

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
				anyNewPrefix = true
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
	s.setCachedManualStore(manualStore)
	s.setCachedIPHistory(domain, useTLS, history)
	s.setCachedPrefixCache(domain, s.config.Test.IPType, useTLS, pc)
	if anyNewPrefix {
		s.invalidateCustomPrefixCache()
	}
	s.notify()

	return &ManualIPVerifyResponse{
		Domain:  domain,
		UseTLS:  useTLS,
		Results: results,
		Summary: summary,
	}, nil
}

// VerifyManualIPsAutoBatch splits large inputs into chunks of maxManualVerifyBatch automatically.
func (s *Service) VerifyManualIPsAutoBatch(ctx context.Context, addresses string, useTLS *bool, onBatch func(done, total int, partial *ManualIPVerifyResponse)) (*ManualIPVerifyResponse, error) {
	tokens := collectManualTokens(addresses, nil)
	if len(tokens) == 0 {
		return nil, fmt.Errorf("请输入至少一个 IP 地址")
	}

	merged := &ManualIPVerifyResponse{
		Summary: map[string]int{"total": 0, "added": 0, "updated": 0, "unchanged": 0, "reverted": 0, "failed": 0, "invalid": 0},
	}

	for start := 0; start < len(tokens); start += maxManualVerifyBatch {
		end := min(len(tokens), start+maxManualVerifyBatch)
		resp, err := s.VerifyManualIPs(ctx, ManualIPVerifyRequest{
			IPs:    tokens[start:end],
			UseTLS: useTLS,
		})
		if err != nil {
			return merged, err
		}
		if merged.Domain == "" {
			merged.Domain = resp.Domain
			merged.UseTLS = resp.UseTLS
		}
		merged.Results = append(merged.Results, resp.Results...)
		for k, v := range resp.Summary {
			merged.Summary[k] += v
		}
		if onBatch != nil {
			onBatch(end, len(tokens), merged)
		}
	}
	return merged, nil
}

// ExtractIPsFromFileContent extracts candidate IP tokens from TXT, JSON, or CSV file content.
func ExtractIPsFromFileContent(filename, text string) []string {
	lower := strings.ToLower(filename)
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return nil
	}

	if strings.HasSuffix(lower, ".json") || strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		var obj map[string]any
		if err := json.Unmarshal([]byte(trimmed), &obj); err == nil {
			var out []string
			if ipsRaw, ok := obj["ips"].([]any); ok {
				for _, v := range ipsRaw {
					if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
						out = append(out, strings.TrimSpace(s))
					}
				}
			}
			if len(out) == 0 {
				if recs, ok := obj["records"].([]any); ok {
					for _, item := range recs {
						if m, ok := item.(map[string]any); ok {
							if s, ok := m["ip"].(string); ok && strings.TrimSpace(s) != "" {
								out = append(out, strings.TrimSpace(s))
							}
						}
					}
				}
			}
			if len(out) == 0 {
				if res, ok := obj["results"].([]any); ok {
					for _, item := range res {
						if m, ok := item.(map[string]any); ok {
							if s, ok := m["ip"].(string); ok && strings.TrimSpace(s) != "" {
								out = append(out, strings.TrimSpace(s))
							} else if s, ok := m["IP"].(string); ok && strings.TrimSpace(s) != "" {
								out = append(out, strings.TrimSpace(s))
							}
						}
					}
				}
			}
			if len(out) > 0 {
				return out
			}
		}

		var arr []any
		if err := json.Unmarshal([]byte(trimmed), &arr); err == nil {
			var out []string
			for _, item := range arr {
				switch v := item.(type) {
				case string:
					if strings.TrimSpace(v) != "" {
						out = append(out, strings.TrimSpace(v))
					}
				case map[string]any:
					if s, ok := v["ip"].(string); ok && strings.TrimSpace(s) != "" {
						out = append(out, strings.TrimSpace(s))
					} else if s, ok := v["IP"].(string); ok && strings.TrimSpace(s) != "" {
						out = append(out, strings.TrimSpace(s))
					}
				}
			}
			if len(out) > 0 {
				return out
			}
		}
	}

	return collectManualTokens(text, nil)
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

	if addr, err := netip.ParseAddr(s); err == nil {
		return validatePublicAddr(addr)
	}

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
