package tester

import (
	"cloudflare-speedtest/pkg/models"
	"context"
	"fmt"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

// PingWorkflowConfig configures the three-step ping selection workflow
type PingWorkflowConfig struct {
	PingMethod         string
	UseTLS             bool
	Timeout            time.Duration
	ConcurrentWorkers  int
	InitialPingProbes  int
	LongPingCandidates int
	LongPingCount      int
	LongPingInterval   time.Duration
	DataCenterFilter   string
}

// PingWorkflowCallbacks provides decoupled hooks for progress and result updates
type PingWorkflowCallbacks struct {
	OnPhaseChange    func(phase, message string, current, total int)
	OnResultUpdate   func(result *models.SpeedTestResult)
	CheckDataCenter  func(ip string) (string, error)
	FilterDataCenter func(dc string) bool
	FriendlyDCName   func(dc string) string
}

// PingWorkflow orchestrates the three-step ping selection pipeline
type PingWorkflow struct {
	pingTester *PingTester
}

// NewPingWorkflow creates a new PingWorkflow
func NewPingWorkflow() *PingWorkflow {
	return &PingWorkflow{
		pingTester: NewPingTester(),
	}
}

// Run executes Step 1 (batch initial ping), optional datacenter filter,
// Step 2 (long ping on fastest candidates), and Step 3 (stability ranking)
func (pw *PingWorkflow) Run(ctx context.Context, ips []string, cfg PingWorkflowConfig, cb PingWorkflowCallbacks) []*models.SpeedTestResult {
	if len(ips) == 0 {
		return nil
	}

	workers := cfg.ConcurrentWorkers
	if workers < 1 {
		workers = 1
	}
	probes := cfg.InitialPingProbes
	if probes < 1 {
		probes = 3
	}
	longCount := cfg.LongPingCount
	if longCount < 1 {
		longCount = 20
	}
	candidateLimit := cfg.LongPingCandidates
	if candidateLimit < 1 {
		candidateLimit = 6
	}
	interval := cfg.LongPingInterval
	if interval <= 0 {
		interval = 300 * time.Millisecond
	}

	// Step 1: Batch initial ping
	if cb.OnPhaseChange != nil {
		cb.OnPhaseChange("initial_ping", fmt.Sprintf("阶段 1/3: 批量初筛 Ping (%d 个IP, 并发 %d)", len(ips), workers), 0, len(ips))
	}

	initialResults := pw.runInitialPing(ctx, ips, cfg, workers, probes, cb)
	if ctx.Err() != nil {
		return nil
	}

	// Filter reachable IPs
	reachable := make([]*models.SpeedTestResult, 0, len(initialResults))
	for _, res := range initialResults {
		if res.PingSuccess > 0 {
			reachable = append(reachable, res)
		}
	}

	if len(reachable) == 0 {
		return nil
	}

	// Sort reachable IPs by initial latency/loss so best ones are checked first
	SortPingResults(reachable)

	// Optional datacenter pre-filter on reachable IPs when user selected specific datacenters
	candidatesPool := reachable
	if cfg.DataCenterFilter == "selected" && cb.CheckDataCenter != nil && cb.FilterDataCenter != nil {
		if cb.OnPhaseChange != nil {
			cb.OnPhaseChange("datacenter_filter", fmt.Sprintf("筛选指定数据中心 (%d 个可达IP)", len(reachable)), 0, len(reachable))
		}
		candidatesPool = pw.filterByDataCenter(ctx, reachable, workers, cb)
		if ctx.Err() != nil || len(candidatesPool) == 0 {
			return nil
		}
	}

	// Select top N candidates for Step 2 long ping
	if len(candidatesPool) > candidateLimit {
		candidatesPool = candidatesPool[:candidateLimit]
	}

	// Step 2: Long-duration ping on top candidates
	if cb.OnPhaseChange != nil {
		cb.OnPhaseChange("long_ping", fmt.Sprintf("阶段 2/3: 对前 %d 个最快 IP 进行长 Ping (%d 次/IP)", len(candidatesPool), longCount), 0, len(candidatesPool))
	}

	longResults := pw.runLongPing(ctx, candidatesPool, cfg, longCount, interval, cb)
	if ctx.Err() != nil && len(longResults) == 0 {
		return nil
	}

	// Step 3: Final stability ranking & datacenter enrichment
	if cb.OnPhaseChange != nil {
		cb.OnPhaseChange("ranking", "阶段 3/3: 综合稳定性排序并获取节点信息", 0, len(longResults))
	}

	SortPingResults(longResults)
	for i, res := range longResults {
		if ctx.Err() != nil {
			break
		}
		res.Rank = i + 1
		res.Phase = "ping_done"
		if res.PingSuccess == 0 {
			res.Status = "无效"
		} else {
			res.Status = "Ping完成"
		}

		// Resolve datacenter gently in serial if not yet populated
		if res.DataCenter == "" && res.PingSuccess > 0 && cb.CheckDataCenter != nil {
			if dc, err := cb.CheckDataCenter(res.IP); err == nil && dc != "" {
				if cb.FriendlyDCName != nil {
					res.DataCenter = cb.FriendlyDCName(dc)
				} else {
					res.DataCenter = dc
				}
			}
		}

		if cb.OnResultUpdate != nil {
			cb.OnResultUpdate(res)
		}
		if cb.OnPhaseChange != nil {
			cb.OnPhaseChange("ranking", fmt.Sprintf("阶段 3/3: 已完成节点评估 (%d/%d)", i+1, len(longResults)), i+1, len(longResults))
		}
	}

	return longResults
}

func (pw *PingWorkflow) runInitialPing(
	ctx context.Context,
	ips []string,
	cfg PingWorkflowConfig,
	workers int,
	probes int,
	cb PingWorkflowCallbacks,
) []*models.SpeedTestResult {
	results := make([]*models.SpeedTestResult, len(ips))
	var completed int64

	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup

	for idx, ip := range ips {
		if ctx.Err() != nil {
			break
		}

		wg.Add(1)
		go func(i int, targetIP string) {
			defer wg.Done()

			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}

			stats := pw.pingTester.PingMultiple(ctx, targetIP, cfg.PingMethod, cfg.UseTLS, probes, cfg.Timeout, 100*time.Millisecond, nil)
			res := statsToModel(stats, "initial_ping")
			if stats.Reachable {
				res.Status = "初筛完成"
			} else {
				res.Status = "无效"
			}
			results[i] = res

			if cb.OnResultUpdate != nil {
				cb.OnResultUpdate(res)
			}
			done := int(atomic.AddInt64(&completed, 1))
			if cb.OnPhaseChange != nil {
				cb.OnPhaseChange("initial_ping", fmt.Sprintf("阶段 1/3: 批量初筛 Ping (%d/%d)", done, len(ips)), done, len(ips))
			}
		}(idx, ip)
	}

	wg.Wait()

	nonNil := make([]*models.SpeedTestResult, 0, len(ips))
	for _, r := range results {
		if r != nil {
			nonNil = append(nonNil, r)
		}
	}
	return nonNil
}

func (pw *PingWorkflow) filterByDataCenter(
	ctx context.Context,
	reachable []*models.SpeedTestResult,
	workers int,
	cb PingWorkflowCallbacks,
) []*models.SpeedTestResult {
	// Cap datacenter HTTP checks to avoid triggering CF concurrent connection limits
	httpWorkers := workers
	if httpWorkers > 5 {
		httpWorkers = 5
	}

	filtered := make([]*models.SpeedTestResult, len(reachable))
	var completed int64
	sem := make(chan struct{}, httpWorkers)
	var wg sync.WaitGroup

	for idx, item := range reachable {
		if ctx.Err() != nil {
			break
		}

		wg.Add(1)
		go func(i int, res *models.SpeedTestResult) {
			defer wg.Done()

			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}

			dc, err := cb.CheckDataCenter(res.IP)
			if err == nil && dc != "" {
				if cb.FriendlyDCName != nil {
					res.DataCenter = cb.FriendlyDCName(dc)
				} else {
					res.DataCenter = dc
				}
				if cb.FilterDataCenter(dc) {
					filtered[i] = res
				} else {
					res.Status = "已过滤"
				}
			} else {
				res.Status = "无效"
			}

			if cb.OnResultUpdate != nil {
				cb.OnResultUpdate(res)
			}
			done := int(atomic.AddInt64(&completed, 1))
			if cb.OnPhaseChange != nil {
				cb.OnPhaseChange("datacenter_filter", fmt.Sprintf("筛选数据中心 (%d/%d)", done, len(reachable)), done, len(reachable))
			}
		}(idx, item)
	}

	wg.Wait()

	out := make([]*models.SpeedTestResult, 0, len(reachable))
	for _, r := range filtered {
		if r != nil {
			out = append(out, r)
		}
	}
	return out
}

func (pw *PingWorkflow) runLongPing(
	ctx context.Context,
	candidates []*models.SpeedTestResult,
	cfg PingWorkflowConfig,
	longCount int,
	interval time.Duration,
	cb PingWorkflowCallbacks,
) []*models.SpeedTestResult {
	// Keep long ping concurrency gentle (max 3) to prevent self-induced jitter or rate limiting
	longWorkers := cfg.ConcurrentWorkers
	if longWorkers > 3 {
		longWorkers = 3
	}
	if longWorkers < 1 {
		longWorkers = 1
	}

	results := make([]*models.SpeedTestResult, len(candidates))
	var completed int64
	sem := make(chan struct{}, longWorkers)
	var wg sync.WaitGroup

	for idx, cand := range candidates {
		if ctx.Err() != nil {
			break
		}

		wg.Add(1)
		go func(i int, existing *models.SpeedTestResult) {
			defer wg.Done()

			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}

			stats := pw.pingTester.PingMultiple(
				ctx,
				existing.IP,
				cfg.PingMethod,
				cfg.UseTLS,
				longCount,
				cfg.Timeout,
				interval,
				func(partial PingStats) {
					updated := statsToModel(partial, "long_ping")
					updated.Status = fmt.Sprintf("长Ping中 (%d/%d)", partial.Sent, longCount)
					updated.DataCenter = existing.DataCenter
					if cb.OnResultUpdate != nil {
						cb.OnResultUpdate(updated)
					}
				},
			)

			finalRes := statsToModel(stats, "long_ping")
			finalRes.DataCenter = existing.DataCenter
			if stats.Reachable {
				finalRes.Status = "Ping完成"
			} else {
				finalRes.Status = "无效"
			}
			results[i] = finalRes

			if cb.OnResultUpdate != nil {
				cb.OnResultUpdate(finalRes)
			}

			done := int(atomic.AddInt64(&completed, 1))
			if cb.OnPhaseChange != nil {
				cb.OnPhaseChange("long_ping", fmt.Sprintf("阶段 2/3: 长 Ping 完成 (%d/%d)", done, len(candidates)), done, len(candidates))
			}
		}(idx, cand)
	}

	wg.Wait()

	out := make([]*models.SpeedTestResult, 0, len(candidates))
	for _, r := range results {
		if r != nil {
			out = append(out, r)
		}
	}
	return out
}

func statsToModel(stats PingStats, phase string) *models.SpeedTestResult {
	latencyStr := "timeout"
	if stats.Reachable {
		latencyStr = fmt.Sprintf("%.2f", stats.AvgMs)
	}

	// Lower score is better: prioritize zero loss, then low average latency, then low jitter
	score := stats.AvgMs + stats.JitterMs*0.5 + stats.LossRate*20.0
	if !stats.Reachable {
		score = 999999
	}

	return &models.SpeedTestResult{
		IP:             stats.IP,
		Phase:          phase,
		PingMethod:     stats.Method,
		Latency:        latencyStr,
		AvgLatencyMs:   stats.AvgMs,
		MinLatencyMs:   stats.MinMs,
		MaxLatencyMs:   stats.MaxMs,
		JitterMs:       stats.JitterMs,
		LossRate:       stats.LossRate,
		PingSent:       stats.Sent,
		PingSuccess:    stats.Success,
		StabilityScore: score,
		Speed:          "-",
		PeakSpeed:      0,
	}
}

// SortPingResults sorts results by stability and speed (best first)
func SortPingResults(results []*models.SpeedTestResult) {
	sort.SliceStable(results, func(i, j int) bool {
		a, b := results[i], results[j]
		aReachable := a.PingSuccess > 0
		bReachable := b.PingSuccess > 0
		if aReachable != bReachable {
			return aReachable
		}
		if a.StabilityScore != b.StabilityScore {
			return a.StabilityScore < b.StabilityScore
		}
		if a.LossRate != b.LossRate {
			return a.LossRate < b.LossRate
		}
		return a.AvgLatencyMs < b.AvgLatencyMs
	})
}
