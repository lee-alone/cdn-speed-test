package app

import (
	"context"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
)

func TestMemoryCacheHitsAndDetectsExternalDiskChanges(t *testing.T) {
	s, dir := newManualTestService(t, func(_ context.Context, ip string, _ bool, _ int) (string, float64, error) {
		return "HKG", 40.0, nil
	})

	// Initial load populates memory caches.
	sum1, err := s.GetPrefixCensus("ipv4", nil)
	if err != nil {
		t.Fatalf("GetPrefixCensus failed: %v", err)
	}
	if sum1.SourceTotal != 2 || sum1.CachedTotal != 0 {
		t.Fatalf("unexpected initial summary: %+v", sum1)
	}
	if _, _, _, err := s.GetDataCenters(); err != nil {
		t.Fatalf("GetDataCenters failed: %v", err)
	}

	ver1 := s.DataVersion()
	if s.SyncDiskChanges() {
		t.Fatal("expected SyncDiskChanges=false when no files changed")
	}
	if s.DataVersion() != ver1 {
		t.Fatalf("expected DataVersion unchanged (%d), got %d", ver1, s.DataVersion())
	}

	// Simulate external update to prefix-colos.json.
	pc, err := openPrefixCache(dir, "speed.example.com", "ipv4", false)
	if err != nil {
		t.Fatal(err)
	}
	pc.observe(netip.MustParsePrefix("104.18.32.0/24"), "104.18.32.11", "NRT", 52.0)
	if err := pc.flush(); err != nil {
		t.Fatal(err)
	}

	if !s.SyncDiskChanges() {
		t.Fatal("expected SyncDiskChanges=true after external prefix-colos.json write")
	}
	if s.DataVersion() <= ver1 {
		t.Fatalf("expected DataVersion increment after disk change")
	}

	sum2, err := s.GetPrefixCensus("ipv4", nil)
	if err != nil {
		t.Fatal(err)
	}
	if sum2.CachedTotal != 1 || len(sum2.Colos) != 1 || sum2.Colos[0].Code != "NRT" {
		t.Fatalf("expected refreshed census summary from disk, got %+v", sum2)
	}

	// Subsequent SyncDiskChanges must stay clean (memory-only reads).
	ver2 := s.DataVersion()
	if s.SyncDiskChanges() || s.DataVersion() != ver2 {
		t.Fatal("expected clean SyncDiskChanges after reload")
	}

	// Simulate external edit to ips-v4.txt (adding a 3rd prefix).
	if err := os.WriteFile(filepath.Join(dir, "ips-v4.txt"), []byte("104.18.32.0/24\n104.18.33.0/24\n104.18.34.0/24\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if !s.SyncDiskChanges() {
		t.Fatal("expected SyncDiskChanges=true after ips-v4.txt change")
	}
	sum3, err := s.GetPrefixCensus("ipv4", nil)
	if err != nil {
		t.Fatal(err)
	}
	if sum3.SourceTotal != 3 {
		t.Fatalf("expected SourceTotal=3 after ips-v4.txt update, got %d", sum3.SourceTotal)
	}
}

func TestMemoryCacheUpdatesVersionOnInProcessMutations(t *testing.T) {
	s, _ := newManualTestService(t, func(_ context.Context, ip string, _ bool, _ int) (string, float64, error) {
		return "SIN", 60.0, nil
	})

	if _, err := s.GetManualIPs("ipv4", nil); err != nil {
		t.Fatal(err)
	}
	verBefore := s.DataVersion()

	resp, err := s.VerifyManualIPs(context.Background(), ManualIPVerifyRequest{Addresses: "1.0.0.88"})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Summary["added"] != 1 {
		t.Fatalf("expected added=1, got %+v", resp.Summary)
	}
	verAfterVerify := s.DataVersion()
	if verAfterVerify <= verBefore {
		t.Fatalf("expected DataVersion bump after VerifyManualIPs: before=%d after=%d", verBefore, verAfterVerify)
	}

	list, err := s.GetManualIPs("ipv4", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Records) != 1 || list.Records[0].IP != "1.0.0.88" {
		t.Fatalf("expected memory cache to reflect newly verified IP, got %+v", list.Records)
	}

	if err := s.DeleteManualIP("1.0.0.88", nil); err != nil {
		t.Fatal(err)
	}
	if s.DataVersion() <= verAfterVerify {
		t.Fatal("expected DataVersion bump after DeleteManualIP")
	}
	listAfter, err := s.GetManualIPs("ipv4", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(listAfter.Records) != 0 {
		t.Fatalf("expected empty manual records after delete, got %+v", listAfter.Records)
	}
}
