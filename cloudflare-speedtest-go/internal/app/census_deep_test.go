package app

import (
	"net/netip"
	"os"
	"path/filepath"
	"testing"

	"cloudflare-speedtest/internal/yamlconfig"
)

func TestBuildDeepCensusPlanTargetedAdjacentAndSkip(t *testing.T) {
	dir := t.TempDir()
	cache, err := openPrefixCache(dir, "example.com", "ipv4", false)
	if err != nil {
		t.Fatal(err)
	}

	// Same /20 block: 104.18.32.0/20 covers 104.18.32.0/24 .. 104.18.47.0/24
	pHKGPure := netip.MustParsePrefix("104.18.32.0/24")   // well-verified HKG (3 hits)
	pHKGOne := netip.MustParsePrefix("104.18.33.0/24")    // 1-hit HKG
	pSiblingMiss := netip.MustParsePrefix("104.18.34.0/24") // unclassified sibling in same /20
	pSiblingSJC1 := netip.MustParsePrefix("104.18.35.0/24") // 1-hit SJC sibling in same /20 (low confidence)
	pSiblingSJCPure := netip.MustParsePrefix("104.18.36.0/24") // 3-hit pure SJC sibling (high confidence, should NOT expand into)
	pFarUnrelated := netip.MustParsePrefix("172.64.10.0/24")   // unclassified in different /20
	pFarLAX := netip.MustParsePrefix("172.64.11.0/24")         // LAX in different /20

	source := []netip.Prefix{pHKGPure, pHKGOne, pSiblingMiss, pSiblingSJC1, pSiblingSJCPure, pFarUnrelated, pFarLAX}

	for i := 0; i < 3; i++ {
		cache.observe(pHKGPure, "104.18.32.10", "HKG", 25)
		cache.observe(pSiblingSJCPure, "104.18.36.10", "SJC", 150)
	}
	cache.observe(pHKGOne, "104.18.33.10", "HKG", 28)
	cache.observe(pSiblingSJC1, "104.18.35.10", "SJC", 140)
	cache.observe(pFarLAX, "172.64.11.10", "LAX", 180)

	// Case 1: Targeted HKG only, no adjacent, no skip -> both HKG prefixes
	plan1, err := buildDeepCensusPlan(source, cache, nil, "example.com", "ipv4", false, DeepCensusOptions{
		TargetColos:      []string{"hkg"},
		Samples:          3,
		IncludeAdjacent:  false,
		SkipWellVerified: false,
	})
	if err != nil {
		t.Fatalf("unexpected error in plan1: %v", err)
	}
	if plan1.MatchedCount != 2 || plan1.AdjacentCount != 0 || plan1.EstimatedProbes != 6 {
		t.Fatalf("unexpected plan1 counts: %+v", plan1)
	}

	// Case 2: Targeted HKG with SkipWellVerified=true and IncludeAdjacent=true
	// Should skip pHKGPure, keep pHKGOne, and add pSiblingMiss + pSiblingSJC1 (not pSiblingSJCPure, not pFarUnrelated)
	plan2, err := buildDeepCensusPlan(source, cache, nil, "example.com", "ipv4", false, DeepCensusOptions{
		TargetColos:      []string{"HKG"},
		Samples:          5,
		IncludeAdjacent:  true,
		SkipWellVerified: true,
	})
	if err != nil {
		t.Fatalf("unexpected error in plan2: %v", err)
	}
	if plan2.SkippedCount != 1 || plan2.MatchedCount != 1 || plan2.AdjacentCount != 2 || plan2.EstimatedProbes != 15 {
		t.Fatalf("unexpected plan2 counts: %+v", plan2)
	}

	// Case 3: Target LAX only (which has 1 hit) and verify far unclassified neighbor is NOT added because pFarLAX IS in same /20 as pFarUnrelated -> wait, 172.64.10.0/24 and 172.64.11.0/24 ARE in 172.64.0.0/20!
	// Target SJC with SkipWellVerified=true and IncludeAdjacent=false: skips pSiblingSJCPure, keeps pSiblingSJC1.
	plan3, err := buildDeepCensusPlan(source, cache, nil, "example.com", "ipv4", false, DeepCensusOptions{
		TargetColos:      []string{"SJC"},
		Samples:          3,
		IncludeAdjacent:  false,
		SkipWellVerified: true,
	})
	if err != nil {
		t.Fatalf("unexpected error in plan3: %v", err)
	}
	if plan3.SkippedCount != 1 || plan3.MatchedCount != 1 {
		t.Fatalf("unexpected plan3 counts: %+v", plan3)
	}

	// Case 4: Unclassified colo returns helpful error
	if _, err := buildDeepCensusPlan(source, cache, nil, "example.com", "ipv4", false, DeepCensusOptions{
		TargetColos: []string{"NRT"},
	}); err == nil {
		t.Fatal("expected error for colo with zero classified prefixes")
	}
}

func TestPrefixCacheRetainsMultipleLowLatencySamplesInExportAndSeeds(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "url.txt"), []byte("https://speed.example.com/100mb\n"), 0600)
	_ = os.WriteFile(filepath.Join(dir, "colo.txt"), []byte("Hong Kong,Asia Pacific-(HKG)\n"), 0600)
	_ = os.WriteFile(filepath.Join(dir, "ips-v4.txt"), []byte("104.18.32.0/24\n"), 0600)

	cfg := yamlconfig.DefaultConfig()
	cfg.Test.IPType = "ipv4"
	cfg.Download.SpeedTestURLMode = yamlconfig.SpeedTestURLModeUpstream
	svc := New(cfg, dir, filepath.Join(dir, "config.yaml"))

	cache, err := openPrefixCache(dir, "speed.example.com", "ipv4", false)
	if err != nil {
		t.Fatal(err)
	}
	p := netip.MustParsePrefix("104.18.32.0/24")
	cache.observe(p, "104.18.32.11", "HKG", 42.0)
	cache.observe(p, "104.18.32.22", "HKG", 31.5)
	cache.observe(p, "104.18.32.33", "HKG", 36.2)
	if err := cache.flush(); err != nil {
		t.Fatal(err)
	}

	reloaded, err := openPrefixCache(dir, "speed.example.com", "ipv4", false)
	if err != nil {
		t.Fatal(err)
	}
	seeds := reloaded.matchingSampleIPs(func(dc string) bool { return dc == "HKG" }, 10)
	if len(seeds) != 3 {
		t.Fatalf("expected 3 distinct retained sample IPs from deep-probed prefix, got %v", seeds)
	}
	if seeds[0] != "104.18.32.22" {
		t.Fatalf("expected lowest-latency IP 104.18.32.22 first, got %v", seeds)
	}

	exportData, err := svc.GetColoExportData("HKG", "ipv4", nil)
	if err != nil {
		t.Fatal(err)
	}
	if exportData.IPCount != 3 {
		t.Fatalf("expected ColoExportData to include all 3 retained IPs, got %d (%v)", exportData.IPCount, exportData.IPs)
	}
}
