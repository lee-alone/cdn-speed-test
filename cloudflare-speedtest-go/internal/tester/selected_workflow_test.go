package tester

import (
	"cloudflare-speedtest/pkg/models"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakePingProbe func(context.Context, string, int) PingStats

func (f fakePingProbe) PingMultiple(ctx context.Context, ip, method string, tls bool, count int, timeout, interval time.Duration, progress func(PingStats)) PingStats {
	return f(ctx, ip, count)
}

func successfulPing(ip string, count int) PingStats {
	rtts := make([]float64, count)
	for i := range rtts {
		rtts[i] = 10
	}
	return CalculatePingStats(ip, "tcp", rtts, count)
}

func selectedConfig() PingWorkflowConfig {
	return PingWorkflowConfig{
		DataCenterFilter: "selected", ExpectedServers: 2, InitialPingCount: 2,
		ConcurrentWorkers: 2, InitialPingProbes: 1, LongPingCandidates: 2,
		LongPingCount: 2, LongPingInterval: time.Millisecond,
	}
}

func sliceSource(ips []string) IPBatchSource {
	return func(ctx context.Context, size int) ([]string, error) {
		count := min(size, len(ips))
		batch := ips[:count]
		ips = ips[count:]
		return batch, nil
	}
}

func TestSelectedSearchRefillsAfterMismatchAndFailedLongPing(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	wf := &PingWorkflow{pingTester: fakePingProbe(func(ctx context.Context, ip string, count int) PingStats {
		if ip == "bad-long" && count == 2 {
			return CalculatePingStats(ip, "tcp", nil, count)
		}
		return successfulPing(ip, count)
	})}
	updates := make(map[string]models.SpeedTestResult)
	checks := make(map[string]int)
	var mu sync.Mutex
	winners, err := wf.RunSelected(ctx, selectedConfig(), sliceSource([]string{"other", "bad-long", "good-a", "good-b"}), PingWorkflowCallbacks{
		CheckDataCenter: func(ip string) (string, error) {
			mu.Lock()
			checks[ip]++
			mu.Unlock()
			if ip == "other" {
				return "LAX", nil
			}
			return "NRT", nil
		},
		FilterDataCenter: func(dc string) bool { return dc == "NRT" },
		OnResultUpdate:   func(res *models.SpeedTestResult) { updates[res.IP] = *res },
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(winners) != 2 {
		t.Fatalf("wanted 2 winners, got %+v", winners)
	}
	want := map[string]bool{"good-a": true, "good-b": true}
	for i, res := range winners {
		if !want[res.IP] || res.Rank != i+1 || res.DataCenter != "NRT" || res.Phase != "ping_done" {
			t.Fatalf("unexpected delivery: %+v", res)
		}
	}
	if updates["other"].Status != "区域不符" || updates["bad-long"].Status != "无效" {
		t.Fatalf("incorrect rejections: %+v", updates)
	}
	for ip, n := range checks {
		if n != 1 {
			t.Fatalf("repeated HTTP query %s: %d", ip, n)
		}
	}
}

func TestSelectedSearchOverlapsNextPingBatchAndBoundsBacklog(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	httpStarted := make(chan struct{})
	secondBatch := make(chan struct{})
	var httpOnce, pingOnce sync.Once
	var initialCalls atomic.Int64
	wf := &PingWorkflow{pingTester: fakePingProbe(func(ctx context.Context, ip string, count int) PingStats {
		if count == 1 {
			initialCalls.Add(1)
			if ip == "11" {
				pingOnce.Do(func() { close(secondBatch) })
				select {
				case <-httpStarted:
				case <-ctx.Done():
				}
			}
		}
		return successfulPing(ip, count)
	})}
	ips := make([]string, 1000)
	for i := range ips {
		ips[i] = fmt.Sprint(i + 1)
	}
	cfg := selectedConfig()
	cfg.ExpectedServers = 1
	cfg.InitialPingCount = 1000
	winners, err := wf.RunSelected(ctx, cfg, sliceSource(ips), PingWorkflowCallbacks{
		CheckDataCenterContext: func(ctx context.Context, ip string) (string, error) {
			select {
			case <-secondBatch:
			case <-ctx.Done():
				return "", ctx.Err()
			}
			httpOnce.Do(func() { close(httpStarted) })
			return "NRT", nil
		}, FilterDataCenter: func(dc string) bool { return true },
	})
	if err != nil || len(winners) != 1 {
		t.Fatalf("pipeline did not overlap: %v, %+v", err, winners)
	}
	// Reachable queue (20), matched queue (20), current batches and workers
	// may run ahead, but may never scan the entire source behind blocked HTTP.
	if initialCalls.Load() >= 100 {
		t.Fatalf("unbounded producer: %d pings", initialCalls.Load())
	}
}

func TestSelectedSourceExhaustionAndQueryFailures(t *testing.T) {
	wf := &PingWorkflow{pingTester: fakePingProbe(func(ctx context.Context, ip string, count int) PingStats { return successfulPing(ip, count) })}
	updates := make(map[string]string)
	cfg := selectedConfig()
	cfg.ExpectedServers = 3
	winners, err := wf.RunSelected(context.Background(), cfg, sliceSource([]string{"good", "unknown", "failed"}), PingWorkflowCallbacks{
		CheckDataCenter: func(ip string) (string, error) {
			switch ip {
			case "unknown":
				return "", nil
			case "failed":
				return "", errors.New("timeout")
			default:
				return "NRT", nil
			}
		}, FilterDataCenter: func(string) bool { return true },
		OnResultUpdate: func(res *models.SpeedTestResult) { updates[res.IP] = res.Status },
	})
	if err != nil || len(winners) != 1 || winners[0].IP != "good" {
		t.Fatalf("partial delivery: %v %+v", err, winners)
	}
	if updates["unknown"] != "机房未知" || updates["failed"] != "机房查询失败" {
		t.Fatalf("query failures misclassified: %v", updates)
	}
}

func TestSelectedCancellationPreservesDeliveredIPs(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	wf := &PingWorkflow{pingTester: fakePingProbe(func(ctx context.Context, ip string, count int) PingStats { return successfulPing(ip, count) })}
	cfg := selectedConfig()
	cfg.LongPingCandidates = 1
	winners, err := wf.RunSelected(ctx, cfg, sliceSource([]string{"first", "second"}), PingWorkflowCallbacks{
		CheckDataCenter:  func(ip string) (string, error) { return "NRT", nil },
		FilterDataCenter: func(string) bool { return true },
		OnResultUpdate: func(res *models.SpeedTestResult) {
			if res.Phase == "ping_done" {
				cancel()
			}
		},
	})
	if !errors.Is(err, context.Canceled) || len(winners) != 1 {
		t.Fatalf("lost completed result: %v, %+v", err, winners)
	}
}

func TestSelectedCancellationAbortsActiveHTTP(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan struct{})
	done := make(chan error, 1)
	wf := &PingWorkflow{pingTester: fakePingProbe(func(ctx context.Context, ip string, count int) PingStats { return successfulPing(ip, count) })}
	go func() {
		_, err := wf.RunSelected(ctx, selectedConfig(), sliceSource([]string{"blocked"}), PingWorkflowCallbacks{
			CheckDataCenterContext: func(ctx context.Context, ip string) (string, error) {
				close(started)
				<-ctx.Done()
				return "", ctx.Err()
			},
			FilterDataCenter: func(string) bool { return true },
		})
		done <- err
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("query did not start")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected cancellation: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("cancellation did not drain workers")
	}
}

func TestSelectedStopsOnRateLimit(t *testing.T) {
	wf := &PingWorkflow{pingTester: fakePingProbe(func(ctx context.Context, ip string, count int) PingStats { return successfulPing(ip, count) })}
	var requests atomic.Int64
	_, err := wf.RunSelected(context.Background(), selectedConfig(), sliceSource([]string{"a", "b", "c", "d"}), PingWorkflowCallbacks{
		CheckDataCenter: func(ip string) (string, error) {
			requests.Add(1)
			return "", &DataCenterHTTPError{StatusCode: 429}
		},
		FilterDataCenter: func(string) bool { return true },
	})
	if err == nil || requests.Load() > 2 {
		t.Fatalf("rate limit did not stop requests: %v, %d", err, requests.Load())
	}
}
func TestAllModeStillSelectsFixedSampleCandidates(t *testing.T) {
	var initial atomic.Int64
	wf := &PingWorkflow{pingTester: fakePingProbe(func(ctx context.Context, ip string, count int) PingStats {
		if count == 1 {
			initial.Add(1)
		}
		return successfulPing(ip, count)
	})}
	cfg := selectedConfig()
	cfg.DataCenterFilter = "all"
	cfg.ExpectedServers = 1
	var adaptiveCalls atomic.Int64
	winners := wf.Run(context.Background(), []string{"a", "b", "c", "d"}, cfg, PingWorkflowCallbacks{
		OnCandidateFeedback: func(string, CandidateFeedback) { adaptiveCalls.Add(1) },
	})
	if initial.Load() != 4 || len(winners) != 2 {
		t.Fatalf("all mode changed: initial %d, winners %d", initial.Load(), len(winners))
	}
	if adaptiveCalls.Load() != 0 {
		t.Fatal("adaptive feedback was invoked in all mode")
	}
}

func TestSelectedReportsSamplingFeedbackForEachOutcome(t *testing.T) {
	wf := &PingWorkflow{pingTester: fakePingProbe(func(ctx context.Context, ip string, count int) PingStats {
		if ip == "unreachable" || (ip == "bad-long" && count == 2) {
			return CalculatePingStats(ip, "tcp", nil, count)
		}
		return successfulPing(ip, count)
	})}
	cfg := selectedConfig()
	cfg.ExpectedServers, cfg.LongPingCandidates = 3, 1
	feedback := make(map[string][]CandidateFeedback)
	var mu sync.Mutex
	winners, err := wf.RunSelected(context.Background(), cfg, sliceSource([]string{"unreachable", "mismatch", "unknown", "failed", "bad-long", "good"}), PingWorkflowCallbacks{
		CheckDataCenter: func(ip string) (string, error) {
			switch ip {
			case "mismatch":
				return "LAX", nil
			case "unknown":
				return "", nil
			case "failed":
				return "", errors.New("timeout")
			default:
				return "NRT", nil
			}
		},
		FilterDataCenter: func(dc string) bool { return dc == "NRT" },
		OnCandidateFeedback: func(ip string, outcome CandidateFeedback) {
			mu.Lock()
			defer mu.Unlock()
			feedback[ip] = append(feedback[ip], outcome)
		},
	})
	if err != nil || len(winners) != 1 || winners[0].IP != "good" {
		t.Fatalf("feedback altered delivery validation: %v, %+v", err, winners)
	}
	for ip, want := range map[string]CandidateFeedback{"unreachable": CandidateUnavailable, "mismatch": CandidateMismatch, "unknown": CandidateUnavailable, "failed": CandidateUnavailable, "good": CandidateMatch} {
		if len(feedback[ip]) != 1 || feedback[ip][0] != want {
			t.Fatalf("incorrect feedback for %s: %v", ip, feedback[ip])
		}
	}
	if got := feedback["bad-long"]; len(got) != 2 || got[0] != CandidateMatch || got[1] != CandidateValidationFailed {
		t.Fatalf("long ping failure did not demote matched source: %v", got)
	}
}

func TestSelectedFeedbackChangesNextDrawWithoutRoundPrefetch(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	seq := testSequence(t, "ipv6", "2001:db8:1::/48\n2001:db8:2::/48\n2001:db8:3::/48\n")
	seed := "2001:db8:1:1234::1"
	seq.SeedCandidates([]string{seed})
	wf := &PingWorkflow{pingTester: fakePingProbe(func(ctx context.Context, ip string, count int) PingStats { return successfulPing(ip, count) })}
	cfg := selectedConfig()
	cfg.InitialPingCount, cfg.LongPingCandidates = 1000, 1
	feedbackReady := make(chan struct{})
	var once sync.Once
	calls := 0
	var afterHit []string
	winners, err := wf.RunSelected(ctx, cfg, func(ctx context.Context, size int) ([]string, error) {
		if size > 10 {
			return nil, fmt.Errorf("prefetched %d addresses instead of a ping batch", size)
		}
		calls++
		switch calls {
		case 1:
			return seq.NextBatch(ctx, 1)
		case 2:
			select {
			case <-feedbackReady:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			var err error
			afterHit, err = seq.NextBatch(ctx, size)
			return afterHit, err
		default:
			return nil, nil
		}
	}, PingWorkflowCallbacks{
		CheckDataCenter:  func(ip string) (string, error) { return "NRT", nil },
		FilterDataCenter: func(dc string) bool { return dc == "NRT" },
		OnCandidateFeedback: func(ip string, outcome CandidateFeedback) {
			seq.ReportFeedback(ip, outcome)
			if ip == seed && outcome == CandidateMatch {
				once.Do(func() { close(feedbackReady) })
			}
		},
	})
	if err != nil || len(winners) != 2 {
		t.Fatalf("adaptive pipeline failed: %v, %+v", err, winners)
	}
	hot := 0
	for _, ip := range afterHit {
		if netip.MustParsePrefix("2001:db8:1::/48").Contains(netip.MustParseAddr(ip)) {
			hot++
		}
	}
	if hot < 7 || hot == len(afterHit) {
		t.Fatalf("feedback did not change next draw while preserving exploration: %v", afterHit)
	}
}

func TestSelectedRejectsPartialPacketLossInLongPing(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	wf := &PingWorkflow{pingTester: fakePingProbe(func(ctx context.Context, ip string, count int) PingStats {
		if ip == "flaky" && count == 20 {
			rtts := make([]float64, 19)
			for i := range rtts {
				rtts[i] = 10
			}
			return CalculatePingStats(ip, "tcp", rtts, 20)
		}
		return successfulPing(ip, count)
	})}
	cfg := selectedConfig()
	cfg.ConcurrentWorkers = 1
	cfg.ExpectedServers = 1
	cfg.LongPingCandidates = 1
	cfg.LongPingCount = 20

	updates := make(map[string]string)
	winners, err := wf.RunSelected(ctx, cfg, sliceSource([]string{"flaky", "solid"}), PingWorkflowCallbacks{
		CheckDataCenter:  func(ip string) (string, error) { return "AMS", nil },
		FilterDataCenter: func(dc string) bool { return dc == "AMS" },
		OnResultUpdate:   func(res *models.SpeedTestResult) { updates[res.IP] = res.Status },
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(winners) != 1 || winners[0].IP != "solid" {
		t.Fatalf("expected only zero-loss node solid, got %+v", winners)
	}
	if updates["flaky"] != "无效" {
		t.Fatalf("expected flaky (19/20) to be marked 无效, got %q", updates["flaky"])
	}
}
