package app

import (
	"cloudflare-speedtest/internal/tester"
	"cloudflare-speedtest/pkg/models"
	"context"
	"fmt"
	"strconv"
	"time"
)

// runSelectedSpeedTest runs serial download speed testing on user-approved/screened IPs.
func (s *Service) runSelectedSpeedTest(ctx context.Context, targetIPs []string) {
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
	history, histErr := s.getCachedIPHistory(domain, s.config.Test.UseTLS)
	if histErr != nil {
		fmt.Printf("Unable to read colo IP history; existing file will be preserved: %v\n", histErr)
	}
	defer func() {
		s.setCachedIPHistory(domain, s.config.Test.UseTLS, history)
	}()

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
		s.notify()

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

		speedResult, err := enhancedTester.TestSpeedOnlyContext(ctx, ip, s.config.Test.UseTLS, s.config.Test.Timeout, float64(s.config.Test.DownloadTime))
		if err != nil {
			if ctx.Err() != nil {
				existing.Status = "测试已停止"
				s.resultManager.UpsertResult(existing)
				s.resultManager.SetPhase("stopped", "下载测速已停止", true, i, len(targetIPs))
				return
			}
			fmt.Printf("Speed test failed for %s: %v\n", ip, err)
			existing.Status = "测速失败"
			existing.Speed = "timeout"
			existing.PeakSpeed = 0
			existing.Phase = "completed"
			history.failed(ip)
			s.resultManager.UpsertResult(existing)
			s.metrics.RecordTestComplete(false)
			s.notify()
			continue
		}

		speedVal, _ := strconv.ParseFloat(speedResult.Speed, 64)
		status := "已完成"
		if expectedBandwidth > 0 && speedVal < expectedBandwidth {
			status = "低速"
			history.failed(ip)
		}

		existing.Status = status
		existing.Phase = "completed"
		existing.Speed = speedResult.Speed
		existing.PeakSpeed = speedResult.PeakSpeed
		s.resultManager.UpsertResult(existing)
		s.resultManager.UpdateCurrentTest(ip, existing.Speed)

		s.metrics.RecordSpeedSample(speedVal, 0, 0)
		s.metrics.RecordTestComplete(status == "已完成")
		s.notify()

		time.Sleep(100 * time.Millisecond)
	}

	s.resultManager.UpdateCurrentTest("", "")
	s.resultManager.SetPhase("completed", fmt.Sprintf("下载测速已完成（共测试 %d 个节点）", len(targetIPs)), true, len(targetIPs), len(targetIPs))
}
