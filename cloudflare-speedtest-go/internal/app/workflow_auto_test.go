package app

import (
	"cloudflare-speedtest/internal/resultmanager"
	"cloudflare-speedtest/internal/tester"
	"cloudflare-speedtest/internal/yamlconfig"
	"cloudflare-speedtest/pkg/models"
	"context"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
)

func TestConfigureStrictSequenceUsesKnownPrefixesFirstWithRandomHosts(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ips-v4.txt"), []byte("192.0.2.0/29\n198.51.100.0/29\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "url.txt"), []byte("https://speed.example.com/100mb\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "colo.txt"), []byte("Amsterdam,Europe-(AMS)\n"), 0600); err != nil {
		t.Fatal(err)
	}

	cfg := yamlconfig.DefaultConfig()
	cfg.Test.IPType = "ipv4"
	cfg.Test.UseTLS = true
	svc := New(cfg, dir, "")
	if err := svc.SetDataCenterFilter("selected", []string{"AMS"}); err != nil {
		t.Fatal(err)
	}

	known := netip.MustParsePrefix("192.0.2.0/29")
	unknown := netip.MustParsePrefix("198.51.100.0/29")

	pc, err := openPrefixCache(dir, "speed.example.com", "ipv4", true)
	if err != nil {
		t.Fatal(err)
	}
	pc.observe(known, "192.0.2.3", "AMS", 50)

	seq, err := svc.ipReader.OpenSequence("ipv4")
	if err != nil {
		t.Fatal(err)
	}
	prefCount := svc.configureStrictSequence("speed.example.com", seq, pc)
	if prefCount != 1 {
		t.Fatalf("expected 1 preferred prefix, got %d", prefCount)
	}

	// All 6 usable hosts from the known prefix must be drawn before expanding.
	batch1, err := seq.NextBatch(context.Background(), 6)
	if err != nil {
		t.Fatal(err)
	}
	for _, ip := range batch1 {
		if !known.Contains(netip.MustParseAddr(ip)) {
			t.Fatalf("expected known prefix first, got %s", ip)
		}
	}
	// Once known prefix is exhausted, sampling expands to the unclassified prefix.
	batch2, err := seq.NextBatch(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(batch2) != 1 || !unknown.Contains(netip.MustParseAddr(batch2[0])) {
		t.Fatalf("expected expansion to unclassified prefix, got %v", batch2)
	}
}

func TestRankAutoWinnersOrdersBySpeedDescending(t *testing.T) {
	rm := resultmanager.New(10)
	winners := []*models.SpeedTestResult{
		{IP: "slow", Speed: "120.50", AvgLatencyMs: 20},
		{IP: "fast", Speed: "350.00", AvgLatencyMs: 40},
		{IP: "mid", Speed: "200.00", AvgLatencyMs: 10},
	}
	rankAutoWinners(winners, rm)
	if winners[0].IP != "fast" || winners[0].Rank != 1 ||
		winners[1].IP != "mid" || winners[1].Rank != 2 ||
		winners[2].IP != "slow" || winners[2].Rank != 3 {
		t.Fatalf("unexpected winner ranking: %+v", winners)
	}
}

func TestStartAutoSpeedTestRejectsEmptySelectedDCs(t *testing.T) {
	dir := t.TempDir()
	svc := New(yamlconfig.DefaultConfig(), dir, "")
	svc.coloManager.SetFilterMode("selected")
	if err := svc.StartAutoSpeedTest(); err == nil {
		t.Fatal("expected error when selected mode has no chosen datacenters")
	}
}

func TestColoTrackerDefersHistoryObserveInSelectedMode(t *testing.T) {
	dir := t.TempDir()
	cfg := yamlconfig.DefaultConfig()
	cfg.Test.IPType = "ipv4"
	svc := New(cfg, dir, "")
	et := tester.NewEnhanced(3)
	tracker := svc.newColoTracker("example.com", et, nil, true)
	tracker.mu.Lock()
	tracker.observedDC["192.0.2.2"] = "AMS"
	tracker.mu.Unlock()
	if got := tracker.history.candidates("ipv4", func(dc string) bool { return dc == "AMS" }); len(got) != 0 {
		t.Fatalf("expected empty history before qualification, got %v", got)
	}
	tracker.recordQualified("192.0.2.2")
	if got := tracker.history.candidates("ipv4", func(dc string) bool { return dc == "AMS" }); len(got) != 1 || got[0] != "192.0.2.2" {
		t.Fatalf("expected qualified IP in history after recordQualified, got %v", got)
	}
}
