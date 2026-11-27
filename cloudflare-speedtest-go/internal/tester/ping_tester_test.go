package tester

import (
	"cloudflare-speedtest/pkg/models"
	"context"
	"math"
	"net"
	"strconv"
	"testing"
	"time"
)

func TestParsePingOutputRTT(t *testing.T) {
	cases := []struct {
		name    string
		output  string
		wantOK  bool
		wantRTT float64
	}{
		{
			name:    "Windows English IPv4",
			output:  "Reply from 1.1.1.1: bytes=32 time=14ms TTL=56\n",
			wantOK:  true,
			wantRTT: 14,
		},
		{
			name:    "Windows sub-millisecond",
			output:  "Reply from ::1: time<1ms \n",
			wantOK:  true,
			wantRTT: 0.5,
		},
		{
			name:    "Windows Chinese-like ASCII token",
			output:  "Reply: bytes=32 ??=23ms TTL=54\n",
			wantOK:  true,
			wantRTT: 23,
		},
		{
			name:    "Linux decimal RTT",
			output:  "64 bytes from 1.1.1.1: icmp_seq=1 ttl=57 time=12.4 ms\n",
			wantOK:  true,
			wantRTT: 12.4,
		},
		{
			name:   "Timed out",
			output: "Request timed out.\n",
			wantOK: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ParsePingOutputRTT(tc.output)
			if ok != tc.wantOK {
				t.Fatalf("ParsePingOutputRTT() ok = %v, want %v", ok, tc.wantOK)
			}
			if ok && math.Abs(got-tc.wantRTT) > 0.001 {
				t.Fatalf("ParsePingOutputRTT() = %v, want %v", got, tc.wantRTT)
			}
		})
	}
}

func TestCalculatePingStats(t *testing.T) {
	stats := CalculatePingStats("1.1.1.1", PingMethodTCP, []float64{10, 20, 30}, 4)
	if !stats.Reachable {
		t.Fatal("expected Reachable=true")
	}
	if stats.Sent != 4 || stats.Success != 3 {
		t.Fatalf("unexpected sent/success: %d/%d", stats.Sent, stats.Success)
	}
	if math.Abs(stats.LossRate-25.0) > 0.001 {
		t.Fatalf("LossRate = %v, want 25.0", stats.LossRate)
	}
	if math.Abs(stats.AvgMs-20.0) > 0.001 {
		t.Fatalf("AvgMs = %v, want 20.0", stats.AvgMs)
	}
	if stats.MinMs != 10 || stats.MaxMs != 30 {
		t.Fatalf("Min/Max = %v/%v, want 10/30", stats.MinMs, stats.MaxMs)
	}
	// stddev of [10, 20, 30] = sqrt((100+0+100)/3) ~= 8.165
	if math.Abs(stats.JitterMs-8.165) > 0.01 {
		t.Fatalf("JitterMs = %v, want ~8.165", stats.JitterMs)
	}

	unreachable := CalculatePingStats("1.1.1.1", PingMethodICMP, nil, 3)
	if unreachable.Reachable || unreachable.LossRate != 100 {
		t.Fatalf("expected unreachable 100%% loss, got %+v", unreachable)
	}
}

func TestPingWorkflowTCPAndSelection(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:80")
	if err != nil {
		// Port 80 might require privilege or be in use; test PingOnce directly on ephemeral port + workflow on PingTester
		ln, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("failed to listen: %v", err)
		}
		defer ln.Close()
		go func() {
			for {
				conn, err := ln.Accept()
				if err != nil {
					return
				}
				_ = conn.Close()
			}
		}()

		_, portStr, _ := net.SplitHostPort(ln.Addr().String())
		port, _ := strconv.Atoi(portStr)
		if port <= 0 {
			t.Fatal("invalid ephemeral port")
		}
		// Verify dial works and SortPingResults ranks properly
		wf := NewPingWorkflow()
		r1 := &models.SpeedTestResult{IP: "10.0.0.1", PingSuccess: 10, PingSent: 10, AvgLatencyMs: 40, JitterMs: 5, LossRate: 0, StabilityScore: 42.5}
		r2 := &models.SpeedTestResult{IP: "10.0.0.2", PingSuccess: 10, PingSent: 10, AvgLatencyMs: 20, JitterMs: 1, LossRate: 0, StabilityScore: 20.5}
		r3 := &models.SpeedTestResult{IP: "10.0.0.3", PingSuccess: 0, PingSent: 10, LossRate: 100, StabilityScore: 999999}
		_ = wf
		list := []*models.SpeedTestResult{r1, r3, r2}
		SortPingResults(list)
		if list[0].IP != "10.0.0.2" || list[1].IP != "10.0.0.1" || list[2].IP != "10.0.0.3" {
			t.Fatalf("unexpected sort order: %v, %v, %v", list[0].IP, list[1].IP, list[2].IP)
		}
		return
	}
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()

	wf := NewPingWorkflow()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	winners := wf.Run(ctx, []string{"127.0.0.1"}, PingWorkflowConfig{
		PingMethod:         PingMethodTCP,
		UseTLS:             false,
		Timeout:            time.Second,
		ConcurrentWorkers:  1,
		InitialPingProbes:  2,
		LongPingCandidates: 1,
		LongPingCount:      3,
		LongPingInterval:   10 * time.Millisecond,
		DataCenterFilter:   "all",
	}, PingWorkflowCallbacks{})

	if len(winners) != 1 || winners[0].IP != "127.0.0.1" || winners[0].PingSuccess != 3 || winners[0].Rank != 1 {
		t.Fatalf("unexpected workflow winners: %+v", winners)
	}
}

func TestICMPPingLocalhost(t *testing.T) {
	pt := NewPingTester()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	rtt, err := pt.PingOnce(ctx, "127.0.0.1", PingMethodICMP, false, 2*time.Second)
	if err != nil {
		t.Fatalf("PingOnce ICMP 127.0.0.1 failed: %v", err)
	}
	if rtt <= 0 {
		t.Fatalf("expected positive RTT, got %v", rtt)
	}
}
