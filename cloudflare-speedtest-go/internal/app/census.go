package app

import (
	"cloudflare-speedtest/internal/tester"
	"context"
	"fmt"
	"net/netip"
	"sort"
	"strings"
	"sync/atomic"
)

// GetPrefixCensus returns cached prefix classification summary for the given or active scope.
func (s *Service) GetPrefixCensus(ipTypeOpt string, useTLSOpt *bool) (*CensusSummary, error) {
	cfg := s.GetConfig()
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

	prefixes, prefErr := s.getCachedPrefixes(ipType)
	sourceTotal := 0
	if prefErr == nil {
		sourceTotal = len(prefixes)
	}

	cache, cacheErr := s.getCachedPrefixCache(domain, ipType, useTLS)
	if cacheErr != nil {
		fmt.Printf("Unable to read prefix colo cache: %v\n", cacheErr)
	}
	manualStore, manualErr := s.getCachedManualStore()
	if manualErr != nil {
		fmt.Printf("Unable to read manual IP store: %v\n", manualErr)
	}

	key := censusCacheKey{domain: domain, ipType: ipType, useTLS: useTLS}
	mc := s.memCache()
	mc.mu.Lock()
	if mc.censusValid && mc.censusKey == key && mc.censusSummary != nil && mc.censusSummary.SourceTotal == sourceTotal {
		cachedCopy := *mc.censusSummary
		cachedCopy.Colos = append([]ColoSummaryItem(nil), mc.censusSummary.Colos...)
		mc.mu.Unlock()
		return &cachedCopy, nil
	}
	mc.mu.Unlock()

	total, nestedTotal, colos, lastChecked := cache.summary()
	manualSummary := manualStore.summary(domain, ipType, useTLS)
	colos = mergeManualSummaryIntoColos(colos, manualSummary)
	manualTotal := 0
	for _, m := range manualSummary {
		manualTotal += m.Count
	}

	summary := &CensusSummary{
		Domain:      domain,
		IPType:      ipType,
		UseTLS:      useTLS,
		SourceTotal: sourceTotal,
		CachedTotal: total,
		NestedTotal: nestedTotal,
		ManualTotal: manualTotal,
		LastChecked: lastChecked,
		Colos:       colos,
	}

	if cacheErr == nil && manualErr == nil {
		mc.mu.Lock()
		saved := *summary
		saved.Colos = append([]ColoSummaryItem(nil), summary.Colos...)
		mc.censusKey = key
		mc.censusSummary = &saved
		mc.censusValid = true
		mc.mu.Unlock()
	}

	return summary, nil
}

// ClearPrefixCensus removes cached prefix classifications for the current scope.
func (s *Service) ClearPrefixCensus() error {
	s.testMu.RLock()
	testing := s.testing
	s.testMu.RUnlock()
	if testing {
		return fmt.Errorf("请先停止当前测试再清理粗检缓存")
	}

	domain, _, err := s.resolveTargetDomain()
	if err != nil {
		return err
	}
	cache, cacheErr := s.getCachedPrefixCache(domain, s.config.Test.IPType, s.config.Test.UseTLS)
	if cacheErr != nil {
		return fmt.Errorf("无法读取粗检缓存: %w", cacheErr)
	}
	if err := cache.clearScope(); err != nil {
		return fmt.Errorf("清理粗检缓存失败: %w", err)
	}
	s.setCachedPrefixCache(domain, s.config.Test.IPType, s.config.Test.UseTLS, cache)
	s.notify()
	return nil
}

// StartPrefixCensus begins a background prefix census job ("all", "missing", or "deep").
func (s *Service) StartPrefixCensus(mode string, samples int) error {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode == "" {
		mode = "all"
	}
	if mode != "all" && mode != "missing" && mode != "deep" {
		return fmt.Errorf("无效的粗检模式：%s", mode)
	}
	if samples < 1 {
		if mode == "deep" {
			samples = 3
		} else {
			samples = 1
		}
	}
	if samples > 10 {
		samples = 10
	}

	s.testMu.Lock()
	if s.testing {
		s.testMu.Unlock()
		return fmt.Errorf("测试正在进行中")
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.testing = true
	s.testCancel = cancel
	s.testMu.Unlock()

	s.notify()
	go s.runPrefixCensus(ctx, mode, samples)
	return nil
}

func (s *Service) runPrefixCensus(ctx context.Context, mode string, samples int) {
	domain, _, err := s.resolveTargetDomain()
	if err != nil {
		s.resultManager.SetPhase("stopped", err.Error(), false, 0, 0)
		s.finishTestSession()
		return
	}

	ipType := s.config.Test.IPType
	prefixes, err := s.getCachedPrefixes(ipType)
	if err != nil {
		s.resultManager.SetPhase("stopped", fmt.Sprintf("读取网段失败: %v", err), false, 0, 0)
		s.finishTestSession()
		return
	}

	cache, cacheErr := s.getCachedPrefixCache(domain, ipType, s.config.Test.UseTLS)
	if cacheErr != nil {
		fmt.Printf("Unable to read prefix colo cache; preserving existing file: %v\n", cacheErr)
	}

	targetPrefixes := prefixes
	modeLabel := "机房粗检"
	switch mode {
	case "missing":
		targetPrefixes = cache.missingPrefixes(prefixes)
		modeLabel = "补扫未分类网段"
		if len(targetPrefixes) == 0 {
			s.resultManager.SetPhase("completed", fmt.Sprintf("当前 %d 个 %s 网段均已分类，无需补扫", len(prefixes), strings.ToUpper(ipType)), false, len(prefixes), len(prefixes))
			s.finishTestSession()
			return
		}
	case "deep":
		modeLabel = fmt.Sprintf("深挖嵌套机房（每段 %d 轮）", samples)
	}

	s.runPrefixCensusTargets(ctx, modeLabel, targetPrefixes, samples)
}

func (s *Service) runPrefixCensusTargets(ctx context.Context, modeLabel string, targetPrefixes []netip.Prefix, samples int) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Printf("Prefix census panic: %v\n", r)
		}
		s.finishTestSession()
	}()

	domain, filePath, err := s.resolveTargetDomain()
	if err != nil {
		s.resultManager.SetPhase("stopped", err.Error(), false, 0, 0)
		return
	}

	ipType := s.config.Test.IPType
	prefixes, err := s.getCachedPrefixes(ipType)
	if err != nil {
		s.resultManager.SetPhase("stopped", fmt.Sprintf("读取网段失败: %v", err), false, 0, 0)
		return
	}

	cache, cacheErr := s.getCachedPrefixCache(domain, ipType, s.config.Test.UseTLS)
	if cacheErr != nil {
		fmt.Printf("Unable to read prefix colo cache; preserving existing file: %v\n", cacheErr)
	}
	cache.pruneUnlisted(prefixes)
	defer func() {
		if flushErr := cache.flush(); flushErr != nil {
			fmt.Printf("Unable to save prefix colo cache: %v\n", flushErr)
		}
		s.setCachedPrefixCache(domain, ipType, s.config.Test.UseTLS, cache)
	}()

	if len(targetPrefixes) == 0 {
		s.resultManager.SetPhase("completed", "没有需要探测的网段", false, 0, 0)
		return
	}

	probeTimeout := min(max(2, s.config.Test.Timeout), 5)
	workers := min(32, max(12, s.config.Test.ConcurrentWorkers*2))
	enhancedTester := tester.NewEnhanced(probeTimeout)
	enhancedTester.SetConfig(domain, filePath, float64(s.config.Test.DownloadTime))

	totalProbes := len(targetPrefixes) * samples
	s.resultManager.SetPhase("prefix_census", fmt.Sprintf("正在进行%s：共 %d 个 %s 网段（%d 次探测）...", modeLabel, len(targetPrefixes), strings.ToUpper(ipType), totalProbes), false, 0, totalProbes)
	s.notify()

	var savedCount atomic.Int64
	summary, censusErr := tester.RunPrefixCensus(ctx, targetPrefixes, tester.PrefixCensusConfig{
		Workers:          workers,
		SamplesPerPrefix: samples,
	}, func(reqCtx context.Context, ip string) (string, float64, error) {
		return enhancedTester.TestDataCenterOnlyContext(reqCtx, ip, s.config.Test.UseTLS, probeTimeout)
	}, tester.PrefixCensusCallbacks{
		OnDiscover: func(rec tester.PrefixCensusRecord) {
			cache.observe(rec.Prefix, rec.SampleIP, rec.Colo, rec.LatencyMs)
			if savedCount.Add(1)%250 == 0 {
				_ = cache.flush()
			}
		},
		OnProgress: func(scanned, total, classified int, coloCounts map[string]int) {
			msg := fmt.Sprintf("%s %d/%d（本次命中 %d 次，%s）", modeLabel, scanned, total, classified, formatTopColos(coloCounts, 5))
			s.resultManager.SetPhase("prefix_census", msg, false, scanned, total)
			s.notify()
		},
	})
	_ = cache.flush()

	cachedTotal, nestedTotal, _, _ := cache.summary()
	topText := formatTopColos(summary.ColoCounts, 5)
	if ctx.Err() != nil {
		s.resultManager.SetPhase("stopped", fmt.Sprintf("%s已停止：探测 %d/%d，累计已分类 %d 个网段（含 %d 个嵌套，%s）", modeLabel, summary.Scanned, summary.Total, cachedTotal, nestedTotal, topText), false, summary.Scanned, summary.Total)
		return
	}
	if censusErr != nil {
		s.resultManager.SetPhase("completed", fmt.Sprintf("%s提前结束（%v）：累计已分类 %d 个网段（含 %d 个嵌套，%s）", modeLabel, censusErr, cachedTotal, nestedTotal, topText), false, summary.Scanned, summary.Total)
		return
	}
	s.resultManager.SetPhase("completed", fmt.Sprintf("%s完成：累计已分类 %d/%d 个网段（含 %d 个嵌套，%s）", modeLabel, cachedTotal, len(prefixes), nestedTotal, topText), false, summary.Total, summary.Total)
}

func formatTopColos(counts map[string]int, limit int) string {
	if len(counts) == 0 {
		return "暂未命中机房"
	}
	type pair struct {
		code  string
		count int
	}
	items := make([]pair, 0, len(counts))
	for code, count := range counts {
		items = append(items, pair{code, count})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].count != items[j].count {
			return items[i].count > items[j].count
		}
		return items[i].code < items[j].code
	})
	if len(items) > limit {
		items = items[:limit]
	}
	parts := make([]string, 0, len(items))
	for _, it := range items {
		parts = append(parts, fmt.Sprintf("%s:%d", it.code, it.count))
	}
	return strings.Join(parts, ", ")
}

func mergeManualSummaryIntoColos(colos []ColoSummaryItem, manualSummary map[string]manualColoSummary) []ColoSummaryItem {
	if len(manualSummary) == 0 {
		return colos
	}
	byCode := make(map[string]int, len(colos))
	for i := range colos {
		byCode[colos[i].Code] = i
	}
	for code, m := range manualSummary {
		if idx, exists := byCode[code]; exists {
			colos[idx].ManualCount = m.Count
			if m.MinLatencyMs > 0 && (colos[idx].MinLatencyMs <= 0 || m.MinLatencyMs < colos[idx].MinLatencyMs) {
				colos[idx].MinLatencyMs = m.MinLatencyMs
			}
			continue
		}
		colos = append(colos, ColoSummaryItem{
			Code:         code,
			ManualCount:  m.Count,
			MinLatencyMs: m.MinLatencyMs,
		})
	}
	sort.Slice(colos, func(i, j int) bool {
		ci := colos[i].Count + colos[i].ManualCount
		cj := colos[j].Count + colos[j].ManualCount
		if ci != cj {
			return ci > cj
		}
		return colos[i].Code < colos[j].Code
	})
	return colos
}
