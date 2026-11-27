package server

import (
	"cloudflare-speedtest/internal/tester"
	"cloudflare-speedtest/pkg/models"
	"context"
	"fmt"
	"strconv"
	"strings"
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

	ips, err := s.ipReader.ReadIPs(s.config.Test.IPType, initialCount)
	if err != nil {
		fmt.Printf("Failed to read IPs: %v\n", err)
		s.resultManager.SetPhase("stopped", fmt.Sprintf("读取IP失败: %v", err), false, 0, 0)
		return
	}

	if len(ips) == 0 {
		s.resultManager.SetPhase("stopped", "没有可用的IP地址", false, 0, 0)
		return
	}

	s.resultManager.SetTotal(len(ips))

	enhancedTester := tester.NewEnhanced(s.config.Test.Timeout)
	enhancedTester.SetConfig(domain, filePath, float64(s.config.Test.DownloadTime))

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
	}

	winners := workflow.Run(ctx, ips, wfCfg, tester.PingWorkflowCallbacks{
		OnPhaseChange: func(phase, message string, current, total int) {
			s.resultManager.SetPhase(phase, message, false, current, total)
		},
		OnResultUpdate: func(result *models.SpeedTestResult) {
			s.resultManager.UpsertResult(result)
			if result.Phase == "long_ping" || result.Phase == "ping_done" {
				s.resultManager.UpdateCurrentTest(result.IP, "")
				if result.AvgLatencyMs > 0 {
					s.metrics.RecordLatencySample(result.AvgLatencyMs)
				}
			}
		},
		CheckDataCenter: func(ip string) (string, error) {
			dc, _, err := enhancedTester.TestDataCenterOnly(ip, s.config.Test.UseTLS, s.config.Test.Timeout)
			return dc, err
		},
		FilterDataCenter: func(dc string) bool {
			return s.coloManager.FilterByDataCenter(dc)
		},
		FriendlyDCName: func(dc string) string {
			return s.coloManager.GetFriendlyName(dc)
		},
	})

	s.resultManager.UpdateCurrentTest("", "")

	if ctx.Err() != nil {
		s.resultManager.SetPhase("stopped", "测试已停止", len(winners) > 0, 0, 0)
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
			if dc, latency, err := enhancedTester.TestDataCenterOnly(ip, s.config.Test.UseTLS, s.config.Test.Timeout); err == nil {
				existing.DataCenter = s.coloManager.GetFriendlyName(dc)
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
