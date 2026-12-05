package app

import (
	"context"
	"fmt"
	"net/netip"
	"sort"
	"strings"
)

// DeepCensusOptions configures a targeted or priority-filtered deep prefix census run.
type DeepCensusOptions struct {
	TargetColos      []string
	AllowAll         bool
	Samples          int
	IncludeAdjacent  bool
	SkipWellVerified bool
}

// DeepCensusPlan describes the exact prefixes and probe budget selected for a deep census run.
type DeepCensusPlan struct {
	TargetPrefixes  []netip.Prefix
	TargetColos     []string
	MatchedCount    int
	AdjacentCount   int
	SkippedCount    int
	Samples         int
	EstimatedProbes int
}

// EstimateDeepCensus computes the deep-scan prefix plan and probe count without starting a scan.
func (s *Service) EstimateDeepCensus(opts DeepCensusOptions) (*DeepCensusPlan, error) {
	cfg := s.GetConfig()
	domain, _, err := s.resolveTargetDomain()
	if err != nil {
		return nil, err
	}
	ipType := cfg.Test.IPType
	prefixes, err := s.getCachedPrefixes(ipType)
	if err != nil {
		return nil, fmt.Errorf("读取网段失败: %w", err)
	}
	cache, cacheErr := s.getCachedPrefixCache(domain, ipType, cfg.Test.UseTLS)
	if cacheErr != nil {
		fmt.Printf("Unable to read prefix colo cache: %v\n", cacheErr)
	}
	manualStore, _ := s.getCachedManualStore()
	return buildDeepCensusPlan(prefixes, cache, manualStore, domain, ipType, cfg.Test.UseTLS, opts)
}

// StartDeepCensus plans and launches a targeted background deep prefix census run.
func (s *Service) StartDeepCensus(opts DeepCensusOptions) (*DeepCensusPlan, error) {
	plan, err := s.EstimateDeepCensus(opts)
	if err != nil {
		return nil, err
	}

	s.testMu.Lock()
	if s.testing {
		s.testMu.Unlock()
		return nil, fmt.Errorf("测试正在进行中")
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.testing = true
	s.testCancel = cancel
	s.testMu.Unlock()

	s.notify()
	modeLabel := formatDeepModeLabel(plan)
	go s.runPrefixCensusTargets(ctx, modeLabel, plan.TargetPrefixes, plan.Samples)
	return plan, nil
}

func formatDeepModeLabel(plan *DeepCensusPlan) string {
	if plan == nil {
		return "定向深挖"
	}
	scope := "全网网段"
	if len(plan.TargetColos) > 0 {
		if len(plan.TargetColos) <= 3 {
			scope = strings.Join(plan.TargetColos, "/")
		} else {
			scope = fmt.Sprintf("%s等%d机房", strings.Join(plan.TargetColos[:2], "/"), len(plan.TargetColos))
		}
	}
	if plan.AdjacentCount > 0 {
		return fmt.Sprintf("定向深挖[%s +%d邻段]（每段 %d 轮）", scope, plan.AdjacentCount, plan.Samples)
	}
	return fmt.Sprintf("定向深挖[%s]（每段 %d 轮）", scope, plan.Samples)
}

func normalizeTargetColoList(codes []string) []string {
	if len(codes) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(codes))
	out := make([]string, 0, len(codes))
	for _, raw := range codes {
		code := strings.ToUpper(strings.TrimSpace(raw))
		if code == "" || seen[code] {
			continue
		}
		seen[code] = true
		out = append(out, code)
	}
	sort.Strings(out)
	return out
}

func buildDeepCensusPlan(
	sourcePrefixes []netip.Prefix,
	cache *prefixCache,
	manualStore *manualIPStore,
	domain, ipType string,
	useTLS bool,
	opts DeepCensusOptions,
) (*DeepCensusPlan, error) {
	samples := opts.Samples
	if samples < 1 {
		samples = 3
	}
	if samples > 10 {
		samples = 10
	}

	colos := normalizeTargetColoList(opts.TargetColos)
	if len(colos) == 0 && !opts.AllowAll {
		return nil, fmt.Errorf("请先选择或勾选至少一个要深挖的机房")
	}

	sourceSet := make(map[string]netip.Prefix, len(sourcePrefixes))
	orderedSource := make([]netip.Prefix, 0, len(sourcePrefixes))
	for _, p := range sourcePrefixes {
		masked := p.Masked()
		key := masked.String()
		if _, exists := sourceSet[key]; exists {
			continue
		}
		sourceSet[key] = masked
		orderedSource = append(orderedSource, masked)
	}

	classified := make(map[string]bool)
	lowConfidence := make(map[string]bool)
	wellVerified := make(map[string]bool)
	recordByPrefix := make(map[string]prefixColoRecord)

	if cache != nil {
		cache.mu.Lock()
		for _, r := range cache.records {
			if r.Domain != domain || r.UseTLS != useTLS || r.IPType != ipType || len(r.Colos) == 0 {
				continue
			}
			if _, ok := sourceSet[r.Prefix]; !ok {
				continue
			}
			classified[r.Prefix] = true
			recordByPrefix[r.Prefix] = r
			if isWellVerifiedRecord(r) {
				wellVerified[r.Prefix] = true
			}
			if isLowConfidenceRecord(r) {
				lowConfidence[r.Prefix] = true
			}
		}
		cache.mu.Unlock()
	}

	plan := &DeepCensusPlan{
		TargetColos: colos,
		Samples:     samples,
	}

	if len(colos) == 0 {
		for _, p := range orderedSource {
			key := p.String()
			if opts.SkipWellVerified && wellVerified[key] {
				plan.SkippedCount++
				continue
			}
			plan.TargetPrefixes = append(plan.TargetPrefixes, p)
		}
		plan.MatchedCount = len(plan.TargetPrefixes)
		plan.EstimatedProbes = len(plan.TargetPrefixes) * samples
		return plan, nil
	}

	targetSet := make(map[string]bool, len(colos))
	for _, c := range colos {
		targetSet[c] = true
	}

	type scoredPrefix struct {
		prefix       netip.Prefix
		key          string
		wellVerified bool
		lowConf      bool
		minLatency   float64
	}

	matchedMap := make(map[string]scoredPrefix)
	for key, r := range recordByPrefix {
		matchedColo := false
		bestLat := 0.0
		for code, hit := range r.Colos {
			if !targetSet[code] {
				continue
			}
			matchedColo = true
			if hit.MinLatencyMs > 0 && (bestLat <= 0 || hit.MinLatencyMs < bestLat) {
				bestLat = hit.MinLatencyMs
			}
		}
		if !matchedColo {
			continue
		}
		matchedMap[key] = scoredPrefix{
			prefix:       sourceSet[key],
			key:          key,
			wellVerified: wellVerified[key],
			lowConf:      lowConfidence[key],
			minLatency:   bestLat,
		}
	}

	if manualStore != nil {
		for _, r := range manualStore.list(domain, ipType, useTLS) {
			if !targetSet[r.Colo] || r.SourcePrefix == "" {
				continue
			}
			sp, ok := sourceSet[r.SourcePrefix]
			if !ok {
				continue
			}
			key := sp.String()
			if _, exists := matchedMap[key]; !exists {
				matchedMap[key] = scoredPrefix{
					prefix:     sp,
					key:        key,
					lowConf:    true,
					minLatency: r.MinLatencyMs,
				}
			}
		}
	}

	matchedList := make([]scoredPrefix, 0, len(matchedMap))
	allMatchedKeys := make(map[string]bool, len(matchedMap))
	parentBlocks := make(map[netip.Prefix]bool)
	for key, item := range matchedMap {
		allMatchedKeys[key] = true
		if opts.IncludeAdjacent {
			parentBlocks[parentNeighborhood(item.prefix)] = true
		}
		if opts.SkipWellVerified && item.wellVerified {
			plan.SkippedCount++
			continue
		}
		matchedList = append(matchedList, item)
	}

	sort.SliceStable(matchedList, func(i, j int) bool {
		if matchedList[i].lowConf != matchedList[j].lowConf {
			return matchedList[i].lowConf
		}
		li, lj := matchedList[i].minLatency, matchedList[j].minLatency
		if (li > 0) != (lj > 0) {
			return li > 0
		}
		if li != lj {
			return li < lj
		}
		return matchedList[i].key < matchedList[j].key
	})

	for _, item := range matchedList {
		plan.TargetPrefixes = append(plan.TargetPrefixes, item.prefix)
	}
	plan.MatchedCount = len(matchedList)

	if opts.IncludeAdjacent && len(parentBlocks) > 0 {
		for _, sp := range orderedSource {
			key := sp.String()
			if allMatchedKeys[key] {
				continue
			}
			if !parentBlocks[parentNeighborhood(sp)] {
				continue
			}
			// Only expand into unclassified or single-hit/partial sibling segments.
			if !classified[key] || lowConfidence[key] {
				plan.TargetPrefixes = append(plan.TargetPrefixes, sp)
				plan.AdjacentCount++
			}
		}
	}

	if len(plan.TargetPrefixes) == 0 {
		if plan.SkippedCount > 0 {
			return nil, fmt.Errorf("所选机房的 %d 个网段均已完成多轮纯正验证；可取消“跳过已确认段”后再深挖", plan.SkippedCount)
		}
		return nil, fmt.Errorf("所选机房暂无已分类网段，请先执行“机房粗检分类”或“补扫未分类”")
	}

	plan.EstimatedProbes = len(plan.TargetPrefixes) * samples
	return plan, nil
}

func isWellVerifiedRecord(r prefixColoRecord) bool {
	if len(r.Colos) != 1 {
		return false
	}
	for _, hit := range r.Colos {
		return !hit.Partial && hit.Hits >= 3
	}
	return false
}

func isLowConfidenceRecord(r prefixColoRecord) bool {
	if len(r.Colos) > 1 {
		return true
	}
	for _, hit := range r.Colos {
		if hit.Partial || hit.Hits <= 1 {
			return true
		}
	}
	return false
}

func parentNeighborhood(p netip.Prefix) netip.Prefix {
	if p.Addr().Is4() {
		bits := min(p.Bits(), 20)
		return netip.PrefixFrom(p.Addr(), bits).Masked()
	}
	bits := min(p.Bits(), 40)
	return netip.PrefixFrom(p.Addr(), bits).Masked()
}
