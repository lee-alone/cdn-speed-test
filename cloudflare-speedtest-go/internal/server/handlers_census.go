package server

import (
	"cloudflare-speedtest/internal/tester"
	"context"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync/atomic"
)

type prefixCensusRequest struct {
	Mode    string `json:"mode"`
	Samples int    `json:"samples"`
}

func (s *Server) getPrefixCensus(w http.ResponseWriter, r *http.Request) {
	domain, _, err := s.resolveTargetDomain()
	if err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ipType := s.config.Test.IPType
	if q := r.URL.Query().Get("ip_type"); q == "ipv4" || q == "ipv6" {
		ipType = q
	}
	useTLS := s.config.Test.UseTLS
	if q := r.URL.Query().Get("use_tls"); q == "true" || q == "false" {
		useTLS = q == "true"
	}

	prefixes, prefErr := s.ipReader.ReadPrefixes(ipType)
	sourceTotal := 0
	if prefErr == nil {
		sourceTotal = len(prefixes)
	}

	cache, cacheErr := openPrefixCache(s.dataDir, domain, ipType, useTLS)
	if cacheErr != nil {
		fmt.Printf("Unable to read prefix colo cache: %v\n", cacheErr)
	}
	total, nestedTotal, colos, lastChecked := cache.summary()

	manualStore, manualErr := openManualIPStore(s.dataDir)
	if manualErr != nil {
		fmt.Printf("Unable to read manual IP store: %v\n", manualErr)
	}
	manualSummary := manualStore.summary(domain, ipType, useTLS)
	colos = mergeManualSummaryIntoColos(colos, manualSummary)
	manualTotal := 0
	for _, m := range manualSummary {
		manualTotal += m.Count
	}

	resp := map[string]any{
		"domain":       domain,
		"ip_type":      ipType,
		"use_tls":      useTLS,
		"source_total": sourceTotal,
		"cached_total": total,
		"nested_total": nestedTotal,
		"manual_total": manualTotal,
		"colos":        colos,
	}
	if !lastChecked.IsZero() {
		resp["last_checked"] = lastChecked
	}
	s.writeJSON(w, http.StatusOK, resp)
}

func (s *Server) clearPrefixCensus(w http.ResponseWriter, r *http.Request) {
	s.testMu.RLock()
	testing := s.testing
	s.testMu.RUnlock()
	if testing {
		s.writeError(w, http.StatusConflict, "请先停止当前测试再清理粗检缓存")
		return
	}
	domain, _, err := s.resolveTargetDomain()
	if err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	cache, cacheErr := openPrefixCache(s.dataDir, domain, s.config.Test.IPType, s.config.Test.UseTLS)
	if cacheErr != nil {
		s.writeError(w, http.StatusInternalServerError, "无法读取粗检缓存: "+cacheErr.Error())
		return
	}
	if err := cache.clearScope(); err != nil {
		s.writeError(w, http.StatusInternalServerError, "清理粗检缓存失败: "+err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]string{"message": "已清理当前网段粗检缓存"})
}

func (s *Server) startPrefixCensus(w http.ResponseWriter, r *http.Request) {
	var req prefixCensusRequest
	if r.Body != nil {
		if err := s.readJSON(r, &req); err != nil && err != io.EOF {
			s.writeError(w, http.StatusBadRequest, "Invalid JSON format: "+err.Error())
			return
		}
	}
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode == "" {
		mode = "all"
	}
	if mode != "all" && mode != "missing" && mode != "deep" {
		s.writeError(w, http.StatusBadRequest, "Invalid census mode. Must be 'all', 'missing', or 'deep'")
		return
	}
	samples := req.Samples
	if samples < 1 {
		if mode == "deep" {
			samples = 3
		} else {
			samples = 1
		}
	}
	if samples > 5 {
		samples = 5
	}

	s.testMu.Lock()
	if s.testing {
		s.testMu.Unlock()
		s.writeError(w, http.StatusBadRequest, "test already running")
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.testing = true
	s.testCancel = cancel
	s.testMu.Unlock()

	go s.runPrefixCensus(ctx, mode, samples)

	s.writeJSON(w, http.StatusOK, map[string]any{
		"message": "prefix census started",
		"mode":    mode,
		"samples": samples,
	})
}

func (s *Server) runPrefixCensus(ctx context.Context, mode string, samples int) {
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
	prefixes, err := s.ipReader.ReadPrefixes(ipType)
	if err != nil {
		s.resultManager.SetPhase("stopped", fmt.Sprintf("读取网段失败: %v", err), false, 0, 0)
		return
	}

	cache, cacheErr := openPrefixCache(s.dataDir, domain, ipType, s.config.Test.UseTLS)
	if cacheErr != nil {
		fmt.Printf("Unable to read prefix colo cache; preserving existing file: %v\n", cacheErr)
	}
	cache.pruneUnlisted(prefixes)
	defer func() {
		if flushErr := cache.flush(); flushErr != nil {
			fmt.Printf("Unable to save prefix colo cache: %v\n", flushErr)
		}
	}()

	targetPrefixes := prefixes
	modeLabel := "机房粗检"
	switch mode {
	case "missing":
		targetPrefixes = cache.missingPrefixes(prefixes)
		modeLabel = "补扫未分类网段"
		if len(targetPrefixes) == 0 {
			s.resultManager.SetPhase("completed", fmt.Sprintf("当前 %d 个 %s 网段均已分类，无需补扫", len(prefixes), strings.ToUpper(ipType)), false, len(prefixes), len(prefixes))
			return
		}
	case "deep":
		modeLabel = fmt.Sprintf("深挖嵌套机房（每段 %d 轮）", samples)
	}

	probeTimeout := min(max(2, s.config.Test.Timeout), 5)
	workers := min(32, max(12, s.config.Test.ConcurrentWorkers*2))
	enhancedTester := tester.NewEnhanced(probeTimeout)
	enhancedTester.SetConfig(domain, filePath, float64(s.config.Test.DownloadTime))

	totalProbes := len(targetPrefixes) * samples
	s.resultManager.SetPhase("prefix_census", fmt.Sprintf("正在进行%s：共 %d 个 %s 网段（%d 次探测）...", modeLabel, len(targetPrefixes), strings.ToUpper(ipType), totalProbes), false, 0, totalProbes)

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

func mergeManualSummaryIntoColos(colos []coloSummaryItem, manualSummary map[string]manualColoSummary) []coloSummaryItem {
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
		colos = append(colos, coloSummaryItem{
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
