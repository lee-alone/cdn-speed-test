package server

import (
	"cloudflare-speedtest/internal/tester"
	"cloudflare-speedtest/pkg/models"
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

func (s *Server) finishTestSession() {
	s.testMu.Lock()
	s.testing = false
	if s.testCancel != nil {
		s.testCancel()
		s.testCancel = nil
	}
	s.testMu.Unlock()
}

func (s *Server) resolveTargetDomain() (string, string, error) {
	if !s.urlManager.HasURLs() {
		if err := s.urlManager.LoadURLs(); err != nil {
			return "", "", fmt.Errorf("failed to load URLs: %w", err)
		}
	}

	if !s.coloManager.HasColos() {
		if err := s.coloManager.LoadColos(); err != nil {
			return "", "", fmt.Errorf("failed to load data centers: %w", err)
		}
	}

	urls := s.urlManager.GetURLs()
	if len(urls) == 0 {
		return "", "", fmt.Errorf("no URLs available for testing")
	}

	rawURL := urls[0]
	rawURL, _ = strings.CutPrefix(rawURL, "http://")
	rawURL, _ = strings.CutPrefix(rawURL, "https://")

	parts := strings.SplitN(rawURL, "/", 2)
	domain := parts[0]
	filePath := ""
	if len(parts) > 1 {
		filePath = parts[1]
	}

	return domain, filePath, nil
}

// runPingWorkflow executes the default 3-step ping selection workflow
func (s *Server) runPingWorkflow(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Printf("Ping workflow panic: %v\n", r)
		}
		s.finishTestSession()
	}()

	domain, filePath, err := s.resolveTargetDomain()
	if err != nil {
		fmt.Printf("Workflow setup error: %v\n", err)
		s.resultManager.SetPhase("stopped", err.Error(), false, 0, 0)
		return
	}

	initialCount := s.config.Test.InitialPingCount
	if initialCount < 1 {
		initialCount = 100
	}

	selected := s.coloManager.GetFilterMode() == "selected"
	var ips []string
	var sequence *tester.IPSequence
	if selected {
		sequence, err = s.ipReader.OpenSequence(s.config.Test.IPType)
	} else {
		ips, err = s.ipReader.ReadIPs(s.config.Test.IPType, initialCount)
	}
	if err != nil {
		fmt.Printf("Failed to read IPs: %v\n", err)
		s.resultManager.SetPhase("stopped", fmt.Sprintf("读取IP失败: %v", err), false, 0, 0)
		return
	}

	if !selected && len(ips) == 0 {
		s.resultManager.SetPhase("stopped", "没有可用的IP地址", false, 0, 0)
		return
	}

	s.resultManager.SetTotal(len(ips))

	enhancedTester := tester.NewEnhanced(s.config.Test.Timeout)
	enhancedTester.SetConfig(domain, filePath, float64(s.config.Test.DownloadTime))
	history := s.loadIPHistory(domain)
	prefixCache, prefixErr := openPrefixCache(s.dataDir, domain, s.config.Test.IPType, s.config.Test.UseTLS)
	if prefixErr != nil {
		fmt.Printf("Unable to read prefix colo cache; existing file will be preserved: %v\n", prefixErr)
	}
	defer func() {
		if historyErr := history.flush(); historyErr != nil {
			fmt.Printf("Unable to save colo IP history: %v\n", historyErr)
		}
		if flushErr := prefixCache.flush(); flushErr != nil {
			fmt.Printf("Unable to save prefix colo cache: %v\n", flushErr)
		}
	}()
	var prefixObservations atomic.Int64
	checkDataCenter := func(requestCtx context.Context, ip string) (string, error) {
		dc, latency, queryErr := enhancedTester.TestDataCenterOnlyContext(requestCtx, ip, s.config.Test.UseTLS, s.config.Test.Timeout)
		if queryErr == nil && dc != "" {
			if historyErr := history.observe(ip, dc); historyErr != nil {
				fmt.Printf("Unable to save colo IP history: %v\n", historyErr)
			}
			prefix := historyNeighborhood(ip, true)
			if sequence != nil {
				if srcPrefix, ok := sequence.PrefixForIP(ip); ok {
					prefix = srcPrefix
				}
			}
			prefixCache.observe(prefix, ip, dc, latency)
			if prefixObservations.Add(1)%20 == 0 {
				_ = prefixCache.flush()
			}
		} else if !selected && requestCtx.Err() == nil {
			history.failed(ip)
		}
		return dc, queryErr
	}

	workflow := tester.NewPingWorkflow()
	wfCfg := tester.PingWorkflowConfig{
		PingMethod:         s.config.Test.PingMethod,
		UseTLS:             s.config.Test.UseTLS,
		Timeout:            time.Duration(s.config.Test.Timeout) * time.Second,
		ConcurrentWorkers:  s.config.Test.ConcurrentWorkers,
		InitialPingProbes:  s.config.Test.InitialPingProbes,
		LongPingCandidates: s.config.Test.LongPingCandidates,
		LongPingCount:      s.config.Test.LongPingCount,
		LongPingInterval:   300 * time.Millisecond,
		DataCenterFilter:   s.coloManager.GetFilterMode(),
		ExpectedServers:    s.config.Test.ExpectedServers,
		InitialPingCount:   initialCount,
	}

	var scanned atomic.Int64
	callbacks := tester.PingWorkflowCallbacks{
		OnPhaseChange: func(phase, message string, current, total int) {
			s.resultManager.SetPhase(phase, message, false, current, total)
		},
		OnResultUpdate: func(result *models.SpeedTestResult) {
			if selected && result.Phase == "initial_ping" {
				s.resultManager.SetTotal(int(scanned.Add(1)))
			}
			s.resultManager.UpsertResult(result)
			if result.Phase == "long_ping" || result.Phase == "ping_done" {
				s.resultManager.UpdateCurrentTest(result.IP, "")
				if result.AvgLatencyMs > 0 {
					s.metrics.RecordLatencySample(result.AvgLatencyMs)
				}
			}
		},
		CheckDataCenter: func(ip string) (string, error) {
			return checkDataCenter(ctx, ip)
		},
		CheckDataCenterContext: checkDataCenter,
		FilterDataCenter: func(dc string) bool {
			return s.coloManager.FilterByDataCenter(dc)
		},
		FriendlyDCName: func(dc string) string {
			return s.coloManager.GetFriendlyName(dc)
		},
	}
	var winners []*models.SpeedTestResult
	if selected {
		preferred, deprioritized := prefixCache.partitionPrefixes(s.coloManager.FilterByDataCenter)
		sequence.OrderRanges(preferred, deprioritized)

		historical := history.candidates(s.config.Test.IPType, s.coloManager.FilterByDataCenter)
		censusSamples := prefixCache.matchingSampleIPs(s.coloManager.FilterByDataCenter, 64)
		combinedSeeds := mergeUniqueStrings(historical, censusSamples)
		seedCount := sequence.SeedCandidates(combinedSeeds)
		if manualStore, manualErr := openManualIPStore(s.dataDir); manualErr == nil {
			manualSamples := manualStore.matchingIPs(domain, s.config.Test.IPType, s.config.Test.UseTLS, s.coloManager.FilterByDataCenter)
			seedCount += sequence.SeedManualCandidates(manualSamples)
		}
		phaseChange := callbacks.OnPhaseChange
		callbacks.OnPhaseChange = func(phase, message string, current, total int) {
			if phase == "datacenter_search" && (seedCount > 0 || len(preferred) > 0) {
				var hints []string
				if len(preferred) > 0 {
					hints = append(hints, fmt.Sprintf("匹配 %d 个粗检网段", len(preferred)))
				}
				if seedCount > 0 {
					hints = append(hints, fmt.Sprintf("载入 %d 个确认地址", seedCount))
				}
				message = fmt.Sprintf("已%s；%s", strings.Join(hints, "、"), message)
			}
			phaseChange(phase, message, current, total)
		}
		callbacks.OnCandidateFeedback = func(ip string, outcome tester.CandidateFeedback) {
			sequence.ReportFeedback(ip, outcome)
			if outcome == tester.CandidateUnavailable || outcome == tester.CandidateValidationFailed {
				history.failed(ip)
			}
		}
		winners, err = workflow.RunSelected(ctx, wfCfg, sequence.NextBatch, callbacks)
	} else {
		winners = workflow.Run(ctx, ips, wfCfg, callbacks)
	}

	s.resultManager.UpdateCurrentTest("", "")

	if ctx.Err() != nil {
		s.resultManager.SetPhase("stopped", "测试已停止", len(winners) > 0, 0, 0)
		return
	}
	if selected {
		message := fmt.Sprintf("指定机房优选完成：已找到 %d/%d 个合格节点，可进行下载测速", len(winners), wfCfg.ExpectedServers)
		if err != nil {
			message = fmt.Sprintf("搜索结束：已找到 %d/%d 个合格节点；%v", len(winners), wfCfg.ExpectedServers, err)
		} else if len(winners) < wfCfg.ExpectedServers {
			message = fmt.Sprintf("地址来源已耗尽：找到 %d/%d 个合格节点", len(winners), wfCfg.ExpectedServers)
		}
		s.resultManager.SetPhase("ping_completed", message, len(winners) > 0, len(winners), wfCfg.ExpectedServers)
		return
	}

	if len(winners) == 0 {
		s.resultManager.SetPhase("completed", "未找到可用节点，请调整数量或超时重试", false, 0, 0)
		return
	}

	s.resultManager.SetPhase(
		"ping_completed",
		fmt.Sprintf("Ping 优选完成！共选出 %d 个稳定节点，可点击“下载测试”进一步测速", len(winners)),
		true,
		len(winners),
		len(winners),
	)
}

// runSelectedSpeedTest runs serial download speed testing on user-approved/screened IPs
func (s *Server) runSelectedSpeedTest(ctx context.Context, targetIPs []string) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Printf("Download speed test panic: %v\n", r)
		}
		s.finishTestSession()
	}()

	domain, filePath, err := s.resolveTargetDomain()
	if err != nil {
		fmt.Printf("Download speed test setup error: %v\n", err)
		s.resultManager.SetPhase("stopped", err.Error(), true, 0, 0)
		return
	}

	enhancedTester := tester.NewEnhanced(s.config.Test.Timeout)
	enhancedTester.SetConfig(domain, filePath, float64(s.config.Test.DownloadTime))
	expectedBandwidth := s.config.Test.Bandwidth
	history := s.loadIPHistory(domain)

	for i, ip := range targetIPs {
		if ctx.Err() != nil {
			s.resultManager.SetPhase("stopped", "下载测速已停止", true, i, len(targetIPs))
			return
		}

		s.resultManager.SetPhase("speed_test", fmt.Sprintf("正在进行下载测速 (%d/%d): %s", i+1, len(targetIPs), ip), true, i, len(targetIPs))
		s.resultManager.UpdateCurrentTest(ip, "")

		existing, found := s.resultManager.GetResultByIP(ip)
		if !found {
			existing = &models.SpeedTestResult{
				IP:     ip,
				Speed:  "-",
				Status: "测速中",
			}
		} else {
			existing.Status = "测速中"
			existing.Phase = "speed_test"
		}
		s.resultManager.UpsertResult(existing)

		if existing.DataCenter == "" {
			if dc, latency, err := enhancedTester.TestDataCenterOnlyContext(ctx, ip, s.config.Test.UseTLS, s.config.Test.Timeout); err == nil {
				existing.DataCenter = s.coloManager.GetFriendlyName(dc)
				if dc != "" {
					if historyErr := history.observe(ip, dc); historyErr != nil {
						fmt.Printf("Unable to save colo IP history: %v\n", historyErr)
					}
				}
				if existing.AvgLatencyMs == 0 && latency > 0 {
					existing.AvgLatencyMs = latency
					existing.Latency = fmt.Sprintf("%.2f", latency)
				}
			}
		}

		speedResult, err := enhancedTester.TestSpeedOnly(ip, s.config.Test.UseTLS, s.config.Test.Timeout, float64(s.config.Test.DownloadTime))
		if err != nil {
			fmt.Printf("Speed test failed for %s: %v\n", ip, err)
			existing.Status = "测速失败"
			existing.Speed = "timeout"
			existing.PeakSpeed = 0
			existing.Phase = "completed"
			s.resultManager.UpsertResult(existing)
			s.metrics.RecordTestComplete(false)
			continue
		}

		speedVal, _ := strconv.ParseFloat(speedResult.Speed, 64)
		status := "已完成"
		if expectedBandwidth > 0 && speedVal < expectedBandwidth {
			status = "低速"
		}

		existing.Status = status
		existing.Phase = "completed"
		existing.Speed = speedResult.Speed
		existing.PeakSpeed = speedResult.PeakSpeed
		s.resultManager.UpsertResult(existing)
		s.resultManager.UpdateCurrentTest(ip, existing.Speed)

		s.metrics.RecordSpeedSample(speedVal, 0, 0)
		s.metrics.RecordTestComplete(status == "已完成")

		time.Sleep(100 * time.Millisecond)
	}

	s.resultManager.UpdateCurrentTest("", "")
	s.resultManager.SetPhase("completed", fmt.Sprintf("下载测速已完成（共测试 %d 个节点）", len(targetIPs)), true, len(targetIPs), len(targetIPs))
}

func mergeUniqueStrings(groups ...[]string) []string {
	seen := make(map[string]bool)
	var out []string
	for _, group := range groups {
		for _, item := range group {
			if item == "" || seen[item] {
				continue
			}
			seen[item] = true
			out = append(out, item)
		}
	}
	return out
}
