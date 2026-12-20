package app

import (
	"cloudflare-speedtest/internal/tester"
	"cloudflare-speedtest/pkg/models"
	"context"
	"fmt"
	"sort"
	"strconv"
	"sync/atomic"
	"time"
)

// StartAutoSpeedTest launches the closed-loop workflow: sample unseen IPs from
// a single IPSequence (shuffled known prefixes first in selected mode, then
// unclassified prefixes), validate via zero-loss long ping, run serial download
// speed tests, discard slow/failed nodes, and keep looping until ExpectedServers
// nodes meet Bandwidth, the IP source ends, HTTP 429 occurs, or the user stops.
func (s *Service) StartAutoSpeedTest() error {
	s.testMu.Lock()
	if s.testing {
		s.testMu.Unlock()
		return fmt.Errorf("测试正在进行中")
	}
	if s.coloManager.GetFilterMode() == "selected" && len(s.coloManager.GetSelectedDataCenters()) == 0 {
		s.testMu.Unlock()
		return fmt.Errorf("请至少选择一个数据中心")
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.testing = true
	s.testCancel = cancel
	s.testMu.Unlock()

	s.resultManager.Clear()
	s.metrics.Reset()
	s.metrics.RecordTestStart()
	s.notify()

	go s.runAutoSpeedTestWorkflow(ctx)
	return nil
}

func (s *Service) runAutoSpeedTestWorkflow(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Printf("Auto speed test workflow panic: %v\n", r)
		}
		s.finishTestSession()
	}()

	domain, filePath, err := s.resolveTargetDomain()
	if err != nil {
		fmt.Printf("Auto workflow setup error: %v\n", err)
		s.resultManager.SetPhase("stopped", err.Error(), false, 0, 0)
		return
	}

	selected := s.coloManager.GetFilterMode() == "selected"
	sequence, err := s.ipReader.OpenSequence(s.config.Test.IPType)
	if err != nil {
		fmt.Printf("Failed to open IP sequence: %v\n", err)
		s.resultManager.SetPhase("stopped", fmt.Sprintf("读取IP失败: %v", err), false, 0, 0)
		return
	}

	enhancedTester := tester.NewEnhanced(s.config.Test.Timeout)
	enhancedTester.SetConfig(domain, filePath, float64(s.config.Test.DownloadTime))
	tracker := s.newColoTracker(domain, enhancedTester, sequence, selected)
	defer tracker.flush()

	preferredCount := 0
	if selected {
		preferredCount = s.configureStrictSequence(domain, sequence, tracker.prefixCache)
	} else {
		sequence.OrderRangesStrict(nil, nil)
	}

	target := s.config.Test.ExpectedServers
	if target < 1 {
		target = 3
	}
	initialCount := s.config.Test.InitialPingCount
	if initialCount < 1 {
		initialCount = 100
	}
	expectedBandwidth := s.config.Test.Bandwidth
	downloadTime := float64(s.config.Test.DownloadTime)
	useTLS := s.config.Test.UseTLS
	timeout := s.config.Test.Timeout

	var scanned atomic.Int64
	var lastNotify atomic.Int64
	notifyThrottled := func(force bool) {
		now := time.Now().UnixMilli()
		prev := lastNotify.Load()
		if force || now-prev >= 80 {
			if lastNotify.CompareAndSwap(prev, now) || force {
				s.notify()
			}
		}
	}

	filterDC := func(dc string) bool {
		if !selected {
			return true
		}
		return s.coloManager.FilterByDataCenter(dc)
	}

	workflow := tester.NewPingWorkflow()
	qualified := make([]*models.SpeedTestResult, 0, target)
	var stopReason string

	for round := 1; len(qualified) < target && ctx.Err() == nil; round++ {
		remaining := target - len(qualified)
		wfCfg := tester.PingWorkflowConfig{
			PingMethod:         s.config.Test.PingMethod,
			UseTLS:             useTLS,
			Timeout:            time.Duration(timeout) * time.Second,
			ConcurrentWorkers:  s.config.Test.ConcurrentWorkers,
			InitialPingProbes:  s.config.Test.InitialPingProbes,
			LongPingCandidates: max(1, min(s.config.Test.LongPingCandidates, remaining)),
			LongPingCount:      s.config.Test.LongPingCount,
			LongPingInterval:   300 * time.Millisecond,
			DataCenterFilter:   "selected",
			ExpectedServers:    remaining,
			InitialPingCount:   initialCount,
		}

		callbacks := tester.PingWorkflowCallbacks{
			OnPhaseChange: func(phase, message string, _, _ int) {
				tierPrefix := ""
				if tier := sequence.ActiveTierLabel(); tier != "" {
					if selected && preferredCount > 0 {
						tierPrefix = fmt.Sprintf("[%s · 已知 %d 段] ", tier, preferredCount)
					} else {
						tierPrefix = fmt.Sprintf("[%s] ", tier)
					}
				}
				fullMsg := fmt.Sprintf("循环第 %d 轮 %s%s（已达标 %d/%d）", round, tierPrefix, message, len(qualified), target)
				s.resultManager.SetPhase(phase, fullMsg, len(qualified) > 0, len(qualified), target)
				notifyThrottled(true)
			},
			OnResultUpdate: func(result *models.SpeedTestResult) {
				if result.Phase == "initial_ping" {
					s.resultManager.SetTotal(int(scanned.Add(1)))
				}
				// Clear intermediate rank from Ping round; final ranks follow speed results.
				copyRes := *result
				copyRes.Rank = 0
				s.resultManager.UpsertResult(&copyRes)
				if result.Phase == "long_ping" || result.Phase == "ping_done" {
					s.resultManager.UpdateCurrentTest(result.IP, "")
					if result.AvgLatencyMs > 0 {
						s.metrics.RecordLatencySample(result.AvgLatencyMs)
					}
				}
				notifyThrottled(result.Phase == "ping_done" || result.Phase == "long_ping")
			},
			CheckDataCenter: func(ip string) (string, error) {
				return tracker.checkDataCenter(ctx, ip)
			},
			CheckDataCenterContext: tracker.checkDataCenter,
			FilterDataCenter:       filterDC,
			FriendlyDCName: func(dc string) string {
				return s.coloManager.GetFriendlyName(dc)
			},
			OnCandidateFeedback: func(ip string, outcome tester.CandidateFeedback) {
				sequence.ReportFeedback(ip, outcome)
				if outcome == tester.CandidateUnavailable || outcome == tester.CandidateValidationFailed {
					tracker.history.failed(ip)
				}
			},
		}

		candidates, runErr := workflow.RunSelected(ctx, wfCfg, sequence.NextBatch, callbacks)
		if ctx.Err() != nil {
			break
		}
		if runErr != nil {
			stopReason = runErr.Error()
		}
		if len(candidates) == 0 {
			if stopReason == "" {
				stopReason = "地址来源已耗尽"
			}
			break
		}

		for _, cand := range candidates {
			if ctx.Err() != nil {
				break
			}
			if len(qualified) >= target {
				break
			}
			cand.Rank = 0
			cand.Status = "测速中"
			cand.Phase = "speed_test"
			s.resultManager.UpsertResult(cand)
			s.resultManager.UpdateCurrentTest(cand.IP, "")
			s.resultManager.SetPhase(
				"speed_test",
				fmt.Sprintf("循环第 %d 轮：下载测速 %s（已达标 %d/%d）", round, cand.IP, len(qualified), target),
				len(qualified) > 0,
				len(qualified),
				target,
			)
			s.notify()

			speedRes, speedErr := enhancedTester.TestSpeedOnlyContext(ctx, cand.IP, useTLS, timeout, downloadTime)
			if speedErr != nil {
				if ctx.Err() != nil {
					cand.Status = "测试已停止"
					s.resultManager.UpsertResult(cand)
					break
				}
				fmt.Printf("Auto speed test failed for %s: %v\n", cand.IP, speedErr)
				cand.Status = "测速失败"
				cand.Speed = "timeout"
				cand.PeakSpeed = 0
				cand.Phase = "completed"
				tracker.history.failed(cand.IP)
				s.resultManager.UpsertResult(cand)
				s.metrics.RecordTestComplete(false)
				s.notify()
				continue
			}

			speedVal, _ := strconv.ParseFloat(speedRes.Speed, 64)
			cand.Phase = "completed"
			cand.Speed = speedRes.Speed
			cand.PeakSpeed = speedRes.PeakSpeed
			if expectedBandwidth > 0 && speedVal < expectedBandwidth {
				cand.Status = "低速"
				tracker.history.failed(cand.IP)
				s.resultManager.UpsertResult(cand)
				s.resultManager.UpdateCurrentTest(cand.IP, cand.Speed)
				s.metrics.RecordSpeedSample(speedVal, 0, 0)
				s.metrics.RecordTestComplete(false)
				s.notify()
				continue
			}

			cand.Status = "已完成"
			tracker.recordQualified(cand.IP)
			qualified = append(qualified, cand)
			rankAutoWinners(qualified, s.resultManager)
			s.resultManager.UpdateCurrentTest(cand.IP, cand.Speed)
			s.metrics.RecordSpeedSample(speedVal, 0, 0)
			s.metrics.RecordTestComplete(true)
			s.notify()
		}

		if stopReason != "" {
			break
		}
	}

	rankAutoWinners(qualified, s.resultManager)
	s.resultManager.UpdateCurrentTest("", "")

	if ctx.Err() != nil {
		s.resultManager.SetPhase("stopped", fmt.Sprintf("循环优选已停止：已达标 %d/%d 个节点", len(qualified), target), len(qualified) > 0, len(qualified), target)
		return
	}
	if len(qualified) >= target {
		msg := fmt.Sprintf("循环优选完成！共找到 %d/%d 个达标节点", len(qualified), target)
		if expectedBandwidth > 0 {
			msg = fmt.Sprintf("循环优选完成！共找到 %d/%d 个达标节点（≥ %.0f Mbps）", len(qualified), target, expectedBandwidth)
		}
		s.resultManager.SetPhase("completed", msg, true, len(qualified), target)
		return
	}
	if stopReason == "" {
		stopReason = "未找到足够达标节点"
	}
	s.resultManager.SetPhase("completed", fmt.Sprintf("循环优选结束：找到 %d/%d 个达标节点；%s", len(qualified), target, stopReason), len(qualified) > 0, len(qualified), target)
}

func rankAutoWinners(winners []*models.SpeedTestResult, rm interface{ UpsertResult(*models.SpeedTestResult) }) {
	sort.SliceStable(winners, func(i, j int) bool {
		si, _ := strconv.ParseFloat(winners[i].Speed, 64)
		sj, _ := strconv.ParseFloat(winners[j].Speed, 64)
		if si != sj {
			return si > sj
		}
		return winners[i].AvgLatencyMs < winners[j].AvgLatencyMs
	})
	for i, w := range winners {
		w.Rank = i + 1
		rm.UpsertResult(w)
	}
}
