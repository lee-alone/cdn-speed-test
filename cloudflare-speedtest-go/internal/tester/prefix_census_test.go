package tester

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
)

func TestRunPrefixCensusSamplesOnePerPrefixAndAggregatesColos(t *testing.T) {
	prefixes := make([]netip.Prefix, 0, 30)
	for i := 0; i < 30; i++ {
		prefixes = append(prefixes, netip.MustParsePrefix(fmt.Sprintf("192.0.%d.0/24", i)))
	}

	var mu sync.Mutex
	sampledPrefixes := make(map[netip.Prefix]int)
	summary, err := RunPrefixCensus(context.Background(), prefixes, PrefixCensusConfig{Workers: 6}, func(ctx context.Context, ip string) (string, float64, error) {
		addr := netip.MustParseAddr(ip)
		p := netip.PrefixFrom(addr, 24).Masked()
		mu.Lock()
		sampledPrefixes[p]++
		mu.Unlock()
		switch int(addr.As4()[2]) % 3 {
		case 0:
			return "LAX", 150, nil
		case 1:
			return "NRT", 60, nil
		default:
			return "", 0, errors.New("timeout")
		}
	}, PrefixCensusCallbacks{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if summary.Total != 30 || summary.Scanned != 30 || summary.Classified != 20 {
		t.Fatalf("unexpected summary counts: %+v", summary)
	}
	if summary.ColoCounts["LAX"] != 10 || summary.ColoCounts["NRT"] != 10 {
		t.Fatalf("unexpected colo distribution: %+v", summary.ColoCounts)
	}
	if len(sampledPrefixes) != 30 {
		t.Fatalf("expected 30 distinct prefixes, got %d", len(sampledPrefixes))
	}
	for p, count := range sampledPrefixes {
		if count != 1 {
			t.Fatalf("prefix %s sampled %d times", p, count)
		}
	}
}

func TestRunPrefixCensusStopsOn429AndPreservesDiscovered(t *testing.T) {
	prefixes := make([]netip.Prefix, 0, 20)
	for i := 0; i < 20; i++ {
		prefixes = append(prefixes, netip.MustParsePrefix(fmt.Sprintf("2001:db8:%x::/48", i+1)))
	}
	var calls atomic.Int64
	summary, err := RunPrefixCensus(context.Background(), prefixes, PrefixCensusConfig{Workers: 1}, func(ctx context.Context, ip string) (string, float64, error) {
		n := calls.Add(1)
		if n <= 3 {
			return "HKG", 40, nil
		}
		return "", 0, &DataCenterHTTPError{StatusCode: 429}
	}, PrefixCensusCallbacks{})
	if err == nil || !summary.RateLimited {
		t.Fatalf("expected rate-limit error, got err=%v summary=%+v", err, summary)
	}
	if summary.Classified != 3 || len(summary.Records) != 3 {
		t.Fatalf("expected 3 preserved records, got %+v", summary)
	}
}

func TestRunPrefixCensusMultiRoundSamplesDistinctIPs(t *testing.T) {
	prefixes := []netip.Prefix{
		netip.MustParsePrefix("2001:db8:1::/48"),
		netip.MustParsePrefix("2001:db8:2::/48"),
	}
	var mu sync.Mutex
	seen := make(map[string]int)
	summary, err := RunPrefixCensus(context.Background(), prefixes, PrefixCensusConfig{Workers: 2, SamplesPerPrefix: 3}, func(ctx context.Context, ip string) (string, float64, error) {
		mu.Lock()
		seen[ip]++
		n := len(seen)
		mu.Unlock()
		if n%2 == 0 {
			return "IAD", 120, nil
		}
		return "AMS", 90, nil
	}, PrefixCensusCallbacks{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if summary.Total != 6 || summary.Scanned != 6 || summary.Classified != 6 {
		t.Fatalf("unexpected multi-round summary: %+v", summary)
	}
	if len(seen) != 6 {
		t.Fatalf("expected 6 distinct sampled IPs across 3 rounds, got %d", len(seen))
	}
}
