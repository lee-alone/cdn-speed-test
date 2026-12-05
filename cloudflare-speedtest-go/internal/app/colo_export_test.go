package app

import (
	"context"
	"net/netip"
	"strings"
	"testing"
)

func TestVerifyManualIPsPreservesIPv6Slash64AndDoesNotPollutePrimaryPrefix(t *testing.T) {
	s, dir := newManualTestService(t, func(_ context.Context, ip string, _ bool, _ int) (string, float64, error) {
		switch ip {
		case "2606:4700:1:2::10":
			return "HKG", 42.0, nil
		case "2606:4700:1:2::20":
			return "HKG", 38.0, nil
		case "2606:4700:1:3::10":
			return "HKG", 45.0, nil
		default:
			return "LAX", 140.0, nil
		}
	})
	s.config.Test.IPType = "ipv6"

	pc, err := openPrefixCache(dir, "speed.example.com", "ipv6", false)
	if err != nil {
		t.Fatal(err)
	}
	p1 := netip.MustParsePrefix("2606:4700:1::/48")
	p2 := netip.MustParsePrefix("2606:4700:2::/48")
	pc.observe(p1, "2606:4700:1::1", "LAX", 150.0)
	pc.observe(p2, "2606:4700:2::1", "HKG", 50.0)
	if err := pc.flush(); err != nil {
		t.Fatal(err)
	}

	payload := "# Cloudflare Colo Export: HKG\n# comment line\n2606:4700:1:2::10 # HKG\n2606:4700:1:2::20\n2606:4700:1:3::10"
	resp, err := s.VerifyManualIPs(context.Background(), ManualIPVerifyRequest{Addresses: payload})
	if err != nil {
		t.Fatalf("VerifyManualIPs failed: %v", err)
	}
	if resp.Summary["invalid"] != 0 || resp.Summary["added"] != 2 || resp.Summary["updated"] != 1 {
		t.Fatalf("unexpected verify summary: %+v", resp.Summary)
	}

	store, err := openManualIPStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	saved := store.list("speed.example.com", "ipv6", false)
	if len(saved) != 2 {
		t.Fatalf("expected 2 distinct IPv6 /64 manual records, got %+v", saved)
	}

	pcAfter, err := openPrefixCache(dir, "speed.example.com", "ipv6", false)
	if err != nil {
		t.Fatal(err)
	}
	_, hasHKG, partialOnly := pcAfter.prefixColoStatusScope(p1, "HKG", "ipv6")
	if !hasHKG || !partialOnly {
		t.Fatalf("expected HKG on %s to remain partial-only, got hasHKG=%v partialOnly=%v", p1, hasHKG, partialOnly)
	}
	pcAfter.mu.Lock()
	for _, r := range pcAfter.records {
		if r.Prefix == p1.String() {
			if r.Colos["HKG"].Hits != 1 {
				t.Fatalf("expected HKG hits capped at 1, got %d", r.Colos["HKG"].Hits)
			}
			if r.Colos["LAX"].Partial || r.Colos["LAX"].Hits != 1 {
				t.Fatalf("expected LAX primary record untouched, got %+v", r.Colos["LAX"])
			}
		}
	}
	pcAfter.mu.Unlock()

	preferred, _ := pcAfter.partitionPrefixes(func(dc string) bool { return dc == "HKG" })
	if len(preferred) != 2 || preferred[0] != p2 || preferred[1] != p1 {
		t.Fatalf("expected pure HKG prefix %s ahead of partial %s, got %v", p2, p1, preferred)
	}
}

func TestExportPrefixCensusByColoJSONAndTXT(t *testing.T) {
	s, dir := newManualTestService(t, nil)
	s.config.Test.IPType = "ipv6"

	pc, _ := openPrefixCache(dir, "speed.example.com", "ipv6", false)
	pc.observe(netip.MustParsePrefix("2606:4700:1::/48"), "2606:4700:1::5", "HKG", 44.2)
	_ = pc.flush()

	store, _ := openManualIPStore(dir)
	store.upsert(ManualIPRecord{
		IP:           "2606:4700:1:9::8",
		Colo:         "HKG",
		Domain:       "speed.example.com",
		UseTLS:       false,
		IPType:       "ipv6",
		SourcePrefix: "2606:4700:1::/48",
		LocalPrefix:  "2606:4700:1:9::/64",
		PartialScope: true,
		MinLatencyMs: 39.5,
	})
	_ = store.flush()

	hist, _ := openIPHistory(dir, "speed.example.com", false)
	_ = hist.observe("2606:4700:2::99", "HKG")

	useTLS := false
	exported, err := s.GetColoExportData("hkg", "ipv6", &useTLS)
	if err != nil {
		t.Fatalf("GetColoExportData failed: %v", err)
	}
	if exported.Colo != "HKG" || exported.IPCount != 3 || exported.PrefixCount != 1 {
		t.Fatalf("unexpected export summary: %+v", exported)
	}
	if len(exported.IPs) != 3 || exported.IPs[0] != "2606:4700:1::5" {
		t.Fatalf("expected non-partial census IP first, got %v", exported.IPs)
	}

	txtBody := FormatColoExportTXT(exported)
	if !strings.Contains(txtBody, "2606:4700:1::5") || !strings.Contains(txtBody, "2606:4700:1:9::8") || !strings.Contains(txtBody, "2606:4700:2::99") {
		t.Fatalf("TXT export missing expected IPs:\n%s", txtBody)
	}
	tokens := collectManualTokens(txtBody, nil)
	if len(tokens) != 3 {
		t.Fatalf("expected exported TXT to yield 3 clean IP tokens when pasted back, got %v", tokens)
	}
}
