package tester

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestIPSequenceUniqueAcrossRoundsAndOverlappingPrefixes(t *testing.T) {
	for _, tc := range []struct {
		name, kind, source string
		count              int
	}{
		{"IPv4", "ipv4", "192.0.2.0/29\n192.0.2.0/30\n192.0.2.1\n192.0.2.0/29\n198.51.100.10/31\n203.0.113.5\n", 9},
		{"IPv6", "ipv6", "2001:db8::/126\n2001:db8::1/128\n2001:db8::4/128\n", 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			name := "ips-v4.txt"
			if tc.kind == "ipv6" {
				name = "ips-v6.txt"
			}
			if err := os.WriteFile(filepath.Join(dir, name), []byte(tc.source), 0600); err != nil {
				t.Fatal(err)
			}
			seq, err := NewIPReader(dir).OpenSequence(tc.kind)
			if err != nil {
				t.Fatal(err)
			}
			seen := map[string]bool{}
			for {
				batch, err := seq.NextBatch(context.Background(), 2)
				if err != nil {
					t.Fatal(err)
				}
				if len(batch) == 0 {
					break
				}
				for _, ip := range batch {
					if seen[ip] {
						t.Fatalf("repeated %s", ip)
					}
					seen[ip] = true
				}
			}
			if len(seen) != tc.count {
				t.Fatalf("got %d addresses, expected %d: %v", len(seen), tc.count, seen)
			}
		})
	}
}

func testSequence(t *testing.T, kind, source string) *IPSequence {
	t.Helper()
	dir := t.TempDir()
	name := "ips-v4.txt"
	if kind == "ipv6" {
		name = "ips-v6.txt"
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	seq, err := NewIPReader(dir).OpenSequence(kind)
	if err != nil {
		t.Fatal(err)
	}
	return seq
}

func TestIPSequenceHitBoostsSourceButKeepsExploration(t *testing.T) {
	seq := testSequence(t, "ipv6", "2001:db8:1::/48\n2001:db8:2::/48\n2001:db8:3::/48\n")
	ctx := context.Background()
	initial, err := seq.NextBatch(ctx, 30)
	if err != nil {
		t.Fatal(err)
	}
	prefix := netip.MustParsePrefix("2001:db8:1::/48")
	local := netip.PrefixFrom(netip.MustParseAddr(initial[0]), 64).Masked()
	seq.ReportFeedback(initial[0], CandidateMatch)
	batch, err := seq.NextBatch(ctx, 30)
	if err != nil {
		t.Fatal(err)
	}
	counts := make(map[netip.Prefix]int)
	nearby, wide := 0, 0
	seen := make(map[string]bool)
	for _, ip := range initial {
		seen[ip] = true
	}
	for _, ip := range batch {
		if seen[ip] {
			t.Fatalf("repeated an already sampled address: %s", ip)
		}
		seen[ip] = true
		addr := netip.MustParseAddr(ip)
		counts[netip.PrefixFrom(addr, 48).Masked()]++
		if local.Contains(addr) {
			nearby++
		} else if prefix.Contains(addr) {
			wide++
		}
	}
	if counts[prefix] != 24 || counts[netip.MustParsePrefix("2001:db8:2::/48")] != 3 || counts[netip.MustParsePrefix("2001:db8:3::/48")] != 3 {
		t.Fatalf("hit did not preserve 70/30 preference/global opportunities: %v", counts)
	}
	if nearby < 1 || nearby > 8 || wide < 1 {
		t.Fatalf("local sampling must be bounded and include wide probes: nearby %d, wide %d", nearby, wide)
	}
}

func TestIPSequenceFailureDecaysPriorityAndResumesGlobal(t *testing.T) {
	for _, outcome := range []CandidateFeedback{CandidateMismatch, CandidateUnavailable, CandidateValidationFailed} {
		seq := testSequence(t, "ipv6", "2001:db8:1::/48\n2001:db8:2::/48\n2001:db8:3::/48\n")
		seq.ReportFeedback("2001:db8:1::1", CandidateMatch)
		for i := 0; i < 6; i++ {
			seq.ReportFeedback("2001:db8:1::2", outcome)
		}
		batch, err := seq.NextBatch(context.Background(), 30)
		if err != nil {
			t.Fatal(err)
		}
		counts := make(map[netip.Prefix]int)
		for _, ip := range batch {
			counts[netip.PrefixFrom(netip.MustParseAddr(ip), 48).Masked()]++
		}
		for _, n := range counts {
			if n != 10 {
				t.Fatalf("failed prefix monopolized sampling: %v", counts)
			}
		}
	}
}

func TestIPSequenceAdaptiveExhaustionRemainsUnique(t *testing.T) {
	for _, tc := range []struct {
		kind, source string
		count        int
	}{
		{"ipv4", "192.0.2.0/29\n198.51.100.0/30\n", 8},
		{"ipv6", "2001:db8::/124\n2001:db8:1::/125\n", 24},
	} {
		seq := testSequence(t, tc.kind, tc.source)
		seen := make(map[string]bool)
		for {
			batch, err := seq.NextBatch(context.Background(), 3)
			if err != nil {
				t.Fatal(err)
			}
			if len(batch) == 0 {
				break
			}
			for _, ip := range batch {
				if seen[ip] {
					t.Fatalf("adaptive traversal repeated %s", ip)
				}
				seen[ip] = true
				seq.ReportFeedback(ip, CandidateMatch)
			}
		}
		if len(seen) != tc.count {
			t.Fatalf("adaptive exhaustion lost addresses: %d, want %d", len(seen), tc.count)
		}
	}
}

func TestIPSequenceBalancesMultipleSuccessfulSources(t *testing.T) {
	seq := testSequence(t, "ipv6", "2001:db8:1::/48\n2001:db8:2::/48\n2001:db8:3::/48\n")
	seq.ReportFeedback("2001:db8:1::1", CandidateMatch)
	seq.ReportFeedback("2001:db8:2::1", CandidateMatch)
	batch, err := seq.NextBatch(context.Background(), 100)
	if err != nil {
		t.Fatal(err)
	}
	counts := make(map[netip.Prefix]int)
	for _, ip := range batch {
		counts[netip.PrefixFrom(netip.MustParseAddr(ip), 48).Masked()]++
	}
	if counts[netip.MustParsePrefix("2001:db8:1::/48")] != 45 || counts[netip.MustParsePrefix("2001:db8:2::/48")] != 45 || counts[netip.MustParsePrefix("2001:db8:3::/48")] != 10 {
		t.Fatalf("one successful source starved another: %v", counts)
	}
}

func TestIPSequenceSeedsAreReverifiedWithoutPrematureBoost(t *testing.T) {
	seq := testSequence(t, "ipv4", "192.0.2.0/29\n")
	if count := seq.SeedCandidates([]string{"192.0.2.3", "192.0.2.3", "192.0.2.0", "192.0.2.7", "198.51.100.1", "bad"}); count != 1 {
		t.Fatalf("counted invalid/duplicate historical seeds: %d", count)
	}
	if seq.ranges[0].priority != 0 {
		t.Fatal("history promoted a prefix before HTTP verification")
	}
	first, err := seq.NextBatch(context.Background(), 1)
	if err != nil || len(first) != 1 || first[0] != "192.0.2.3" {
		t.Fatalf("historical address was not first: %v %v", first, err)
	}
	if count := seq.SeedCandidates([]string{first[0]}); count != 0 {
		t.Fatal("counted an already tested address as a historical seed")
	}
	rest, err := seq.NextBatch(context.Background(), 20)
	if err != nil || len(rest) != 5 {
		t.Fatalf("history changed exhaustion: %v %v", rest, err)
	}
	for _, ip := range rest {
		if ip == first[0] || ip == "192.0.2.0" || ip == "192.0.2.7" {
			t.Fatalf("invalid/duplicate historical candidate: %s", ip)
		}
	}
}

func TestIPSequenceConcurrentFeedbackAndCancellation(t *testing.T) {
	seq := testSequence(t, "ipv6", "2001:db8:1::/48\n2001:db8:2::/48\n")
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 500; i++ {
			seq.ReportFeedback("2001:db8:1::1", CandidateMatch)
			seq.ReportFeedback("2001:db8:1::2", CandidateUnavailable)
		}
	}()
	seen := make(map[string]bool)
	for i := 0; i < 50; i++ {
		batch, err := seq.NextBatch(context.Background(), 10)
		if err != nil {
			t.Fatal(err)
		}
		for _, ip := range batch {
			if seen[ip] {
				t.Fatalf("duplicate during concurrent adaptation: %s", ip)
			}
			seen[ip] = true
		}
	}
	wg.Wait()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := seq.NextBatch(ctx, 10); !errors.Is(err, context.Canceled) {
		t.Fatalf("adaptive sampler ignored cancellation: %v", err)
	}
}

func TestIPSequenceLargeIPv6AndCancellation(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ips-v6.txt"), []byte("2001:db8:abcd::/48\n"), 0600); err != nil {
		t.Fatal(err)
	}
	seq, err := NewIPReader(dir).OpenSequence("ipv6")
	if err != nil {
		t.Fatal(err)
	}
	batch, err := seq.NextBatch(context.Background(), 100)
	if err != nil {
		t.Fatal(err)
	}
	prefix := netip.MustParsePrefix("2001:db8:abcd::/48")
	seen := map[string]bool{}
	for _, ip := range batch {
		addr := netip.MustParseAddr(ip)
		if !prefix.Contains(addr) || seen[ip] {
			t.Fatalf("invalid generated IP %s", ip)
		}
		seen[ip] = true
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = seq.NextBatch(ctx, 100); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
}

func TestIPSequenceOrderRangesPrioritizesPreferredAndDeprioritizesOthers(t *testing.T) {
	seq := testSequence(t, "ipv4", "192.0.2.0/24\n198.51.100.0/24\n203.0.113.0/24\n10.0.0.0/24\n")
	preferred := []netip.Prefix{netip.MustParsePrefix("203.0.113.0/24")}
	deprioritized := []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}

	seq.OrderRanges(preferred, deprioritized)

	batch, err := seq.NextBatch(context.Background(), 4)
	if err != nil {
		t.Fatal(err)
	}
	if len(batch) != 4 {
		t.Fatalf("expected 4 IPs, got %d", len(batch))
	}
	if !preferred[0].Contains(netip.MustParseAddr(batch[0])) {
		t.Fatalf("expected preferred prefix first, got %v", batch)
	}
	if !deprioritized[0].Contains(netip.MustParseAddr(batch[3])) {
		t.Fatalf("expected deprioritized prefix last, got %v", batch)
	}
}

func TestIPSequenceSeedManualCandidatesAllowsOutsideSourceMatchingFamily(t *testing.T) {
	seq := testSequence(t, "ipv4", "192.0.2.0/29\n")
	added := seq.SeedManualCandidates([]string{"198.51.100.5", "192.0.2.3", "2001:db8::1", "192.0.2.0", "198.51.100.5"})
	if added != 2 {
		t.Fatalf("expected 2 manual candidates (1 outside source + 1 inside), got %d", added)
	}
	batch, err := seq.NextBatch(context.Background(), 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(batch) != 2 || batch[0] != "198.51.100.5" || batch[1] != "192.0.2.3" {
		t.Fatalf("unexpected seeded order: %v", batch)
	}
}

func TestIPSequenceOrderRangesStrictExhaustsPreferredBeforeUnclassified(t *testing.T) {
	// Use small /29 IPv4 blocks (6 usable hosts each) so exhaustion is exact and fast.
	pref1 := netip.MustParsePrefix("192.0.2.0/29")
	pref2 := netip.MustParsePrefix("192.0.2.8/29")
	uncl1 := netip.MustParsePrefix("198.51.100.0/29")
	dep1 := netip.MustParsePrefix("203.0.113.0/29")

	seq := testSequence(t, "ipv4", "192.0.2.0/29\n192.0.2.8/29\n198.51.100.0/29\n203.0.113.0/29\n")
	seq.OrderRangesStrict([]netip.Prefix{pref1, pref2}, []netip.Prefix{dep1})

	if got := seq.ActiveTierLabel(); got != "已知匹配段" {
		t.Fatalf("expected preferred tier label, got %q", got)
	}

	// Draw 12 IPs: both preferred /29 blocks have 6 usable hosts each.
	first, err := seq.NextBatch(context.Background(), 12)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 12 {
		t.Fatalf("expected 12 IPs, got %d", len(first))
	}
	// Even with CandidateMatch feedback, strict mode must stay balanced across
	// both preferred prefixes and never advance early to unclassified.
	seq.ReportFeedback(first[0], CandidateMatch)
	c1, c2 := 0, 0
	for _, ip := range first {
		addr := netip.MustParseAddr(ip)
		switch {
		case pref1.Contains(addr):
			c1++
		case pref2.Contains(addr):
			c2++
		default:
			t.Fatalf("expected only preferred prefixes first, got %s", ip)
		}
	}
	if c1 != 6 || c2 != 6 {
		t.Fatalf("expected balanced round-robin across preferred prefixes (6/6), got %d/%d", c1, c2)
	}

	// Next 6 IPs must come from the unclassified prefix.
	second, err := seq.NextBatch(context.Background(), 6)
	if err != nil {
		t.Fatal(err)
	}
	if got := seq.ActiveTierLabel(); got != "未分类新段" {
		t.Fatalf("expected unclassified tier label after preferred exhausted, got %q", got)
	}
	for _, ip := range second {
		if !uncl1.Contains(netip.MustParseAddr(ip)) {
			t.Fatalf("expected unclassified prefix after preferred exhausted, got %s", ip)
		}
	}

	// Final 6 IPs must come from the deprioritized prefix.
	third, err := seq.NextBatch(context.Background(), 6)
	if err != nil {
		t.Fatal(err)
	}
	if got := seq.ActiveTierLabel(); got != "其他网段" {
		t.Fatalf("expected deprioritized tier label, got %q", got)
	}
	for _, ip := range third {
		if !dep1.Contains(netip.MustParseAddr(ip)) {
			t.Fatalf("expected deprioritized prefix last, got %s", ip)
		}
	}
}

func TestIPSequenceOrderRangesStrictExpandsHugeIPv6AfterPassBudget(t *testing.T) {
	pref := netip.MustParsePrefix("2001:db8:1::/48")
	uncl := netip.MustParsePrefix("2001:db8:2::/48")
	dep := netip.MustParsePrefix("2001:db8:3::/48")

	seq := testSequence(t, "ipv6", "2001:db8:1::/48\n2001:db8:2::/48\n2001:db8:3::/48\n")
	seq.OrderRangesStrict([]netip.Prefix{pref}, []netip.Prefix{dep})

	// Budget for 1 preferred prefix is minStrictTierBudget (24).
	first, err := seq.NextBatch(context.Background(), minStrictTierBudget)
	if err != nil {
		t.Fatal(err)
	}
	for _, ip := range first {
		if !pref.Contains(netip.MustParseAddr(ip)) {
			t.Fatalf("expected preferred IPv6 prefix during initial budget, got %s", ip)
		}
	}

	// Next draw must expand automatically to the unclassified prefix instead of
	// staying trapped forever inside a /48.
	next, err := seq.NextBatch(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(next) != 1 || !uncl.Contains(netip.MustParseAddr(next[0])) {
		t.Fatalf("expected expansion to unclassified IPv6 prefix, got %v", next)
	}
}
