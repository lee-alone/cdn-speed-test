package server

import (
	"cloudflare-speedtest/internal/colomanager"
	"cloudflare-speedtest/internal/tester"
	"cloudflare-speedtest/internal/urlmanager"
	"cloudflare-speedtest/internal/yamlconfig"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPrefixCacheTracksNestedColosAndRanksPureFirst(t *testing.T) {
	dir := t.TempDir()
	cache, err := openPrefixCache(dir, "example.com", "ipv6", false)
	if err != nil {
		t.Fatal(err)
	}

	mixed := netip.MustParsePrefix("2606:4700:1::/48")
	pure := netip.MustParsePrefix("2606:4700:2::/48")
	other := netip.MustParsePrefix("2606:4700:3::/48")

	// Mixed prefix sees AMS twice and IAD once (IAD is nested inside AMS).
	cache.observe(mixed, "2606:4700:1::1", "AMS", 480)
	cache.observe(mixed, "2606:4700:1::2", "AMS", 470)
	cache.observe(mixed, "2606:4700:1::3", "IAD", 510)
	// Pure IAD prefix.
	cache.observe(pure, "2606:4700:2::1", "IAD", 524)
	// Pure LAX prefix.
	cache.observe(other, "2606:4700:3::1", "LAX", 349)

	if err := cache.flush(); err != nil {
		t.Fatal(err)
	}

	reloaded, err := openPrefixCache(dir, "example.com", "ipv6", false)
	if err != nil {
		t.Fatal(err)
	}
	preferred, deprioritized := reloaded.partitionPrefixes(func(dc string) bool { return dc == "IAD" })
	if len(preferred) != 2 || preferred[0] != pure || preferred[1] != mixed {
		t.Fatalf("expected pure IAD prefix before nested IAD prefix, got %v", preferred)
	}
	if len(deprioritized) != 1 || deprioritized[0] != other {
		t.Fatalf("unexpected deprioritized: %v", deprioritized)
	}

	samples := reloaded.matchingSampleIPs(func(dc string) bool { return dc == "IAD" }, 10)
	if len(samples) != 2 || samples[0] != "2606:4700:2::1" || samples[1] != "2606:4700:1::3" {
		t.Fatalf("expected exact IAD sample IPs, got %v", samples)
	}

	total, nestedTotal, colos, _ := reloaded.summary()
	if total != 3 || nestedTotal != 1 || len(colos) != 3 {
		t.Fatalf("unexpected summary: total=%d nested=%d colos=%+v", total, nestedTotal, colos)
	}

	missing := reloaded.missingPrefixes([]netip.Prefix{mixed, netip.MustParsePrefix("2606:4700:4::/48")})
	if len(missing) != 1 || missing[0] != netip.MustParsePrefix("2606:4700:4::/48") {
		t.Fatalf("unexpected missing prefixes: %v", missing)
	}
}

func TestPrefixCacheMigratesLegacySingleColoFormat(t *testing.T) {
	dir := t.TempDir()
	cacheDir := filepath.Join(dir, "cache")
	if err := os.MkdirAll(cacheDir, 0700); err != nil {
		t.Fatal(err)
	}
	legacy := []byte(`[{"prefix":"104.16.1.0/24","sample_ip":"104.16.1.2","colo":"NRT","latency_ms":55,"domain":"example.com","tls":true,"ip_type":"ipv4"}]`)
	if err := os.WriteFile(filepath.Join(cacheDir, prefixCacheFileName), legacy, 0600); err != nil {
		t.Fatal(err)
	}
	cache, err := openPrefixCache(dir, "example.com", "ipv4", true)
	if err != nil {
		t.Fatal(err)
	}
	samples := cache.matchingSampleIPs(func(dc string) bool { return dc == "NRT" }, 5)
	if len(samples) != 1 || samples[0] != "104.16.1.2" {
		t.Fatalf("legacy migration failed: %v", samples)
	}
}

func TestPrefixCachePreservesCorruptFile(t *testing.T) {
	dir := t.TempDir()
	cacheDir := filepath.Join(dir, "cache")
	if err := os.MkdirAll(cacheDir, 0700); err != nil {
		t.Fatal(err)
	}
	broken := []byte(`[{"prefix":`)
	path := filepath.Join(cacheDir, prefixCacheFileName)
	if err := os.WriteFile(path, broken, 0600); err != nil {
		t.Fatal(err)
	}
	cache, err := openPrefixCache(dir, "example.com", "ipv4", false)
	if err == nil {
		t.Fatal("expected error for broken cache")
	}
	cache.observe(netip.MustParsePrefix("192.0.2.0/24"), "192.0.2.2", "LAX", 100)
	_ = cache.flush()
	got, readErr := os.ReadFile(path)
	if readErr != nil || string(got) != string(broken) {
		t.Fatalf("broken cache file was overwritten: %q %v", got, readErr)
	}
}

func TestPrefixCensusHandlersGetAndClear(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "url.txt"), []byte("https://speed.example.com/100mb\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "colo.txt"), []byte("Tokyo,Asia-(NRT)\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ips-v4.txt"), []byte("104.16.1.0/24\n104.16.2.0/24\n"), 0600); err != nil {
		t.Fatal(err)
	}

	cache, err := openPrefixCache(dir, "speed.example.com", "ipv4", false)
	if err != nil {
		t.Fatal(err)
	}
	cache.observe(netip.MustParsePrefix("104.16.1.0/24"), "104.16.1.2", "NRT", 55)
	if err := cache.flush(); err != nil {
		t.Fatal(err)
	}

	cfg := yamlconfig.DefaultConfig()
	cfg.Test.IPType = "ipv4"
	cfg.Test.UseTLS = false
	s := &Server{
		config:      cfg,
		dataDir:     dir,
		coloManager: colomanager.New(dir),
		urlManager:  urlmanager.New(dir),
		ipReader:    tester.NewIPReader(dir),
	}

	w := httptest.NewRecorder()
	s.getPrefixCensus(w, httptest.NewRequest(http.MethodGet, "/api/census?ip_type=ipv4&use_tls=false", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/census failed: %d %s", w.Code, w.Body.String())
	}
	var got struct {
		SourceTotal int               `json:"source_total"`
		CachedTotal int               `json:"cached_total"`
		NestedTotal int               `json:"nested_total"`
		Colos       []coloSummaryItem `json:"colos"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.SourceTotal != 2 || got.CachedTotal != 1 || got.NestedTotal != 0 || len(got.Colos) != 1 || got.Colos[0].Code != "NRT" {
		t.Fatalf("unexpected census response: %+v", got)
	}

	wDel := httptest.NewRecorder()
	s.clearPrefixCensus(wDel, httptest.NewRequest(http.MethodDelete, "/api/census", nil))
	if wDel.Code != http.StatusOK {
		t.Fatalf("DELETE /api/census failed: %d %s", wDel.Code, wDel.Body.String())
	}

	wAfter := httptest.NewRecorder()
	s.getPrefixCensus(wAfter, httptest.NewRequest(http.MethodGet, "/api/census", nil))
	if err := json.Unmarshal(wAfter.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.CachedTotal != 0 || len(got.Colos) != 0 {
		t.Fatalf("expected cleared census cache, got %+v", got)
	}
}

func TestPrefixCacheCompactionExpiresStaleCapsColosAndPrunesUnlisted(t *testing.T) {
	now := time.Now().UTC()
	stale := prefixColoRecord{
		Prefix:    "104.16.1.0/24",
		Domain:    "example.com",
		IPType:    "ipv4",
		CheckedAt: now.Add(-40 * 24 * time.Hour),
		Colos: map[string]prefixColoHit{
			"LAX": {SampleIP: "104.16.1.2", MinLatencyMs: 150.12345, Hits: 1, LastSeen: now.Add(-40 * 24 * time.Hour)},
		},
	}
	crowded := prefixColoRecord{
		Prefix:    "104.16.2.0/24",
		Domain:    "example.com",
		IPType:    "ipv4",
		CheckedAt: now,
		Colos: map[string]prefixColoHit{
			"AMS": {SampleIP: "104.16.2.2", MinLatencyMs: 400.129, Hits: 5, LastSeen: now},
			"LAX": {SampleIP: "104.16.2.3", MinLatencyMs: 300, Hits: 4, LastSeen: now},
			"NRT": {SampleIP: "104.16.2.4", MinLatencyMs: 90, Hits: 3, LastSeen: now},
			"IAD": {SampleIP: "104.16.2.5", MinLatencyMs: 500, Hits: 2, LastSeen: now},
			"BOM": {SampleIP: "104.16.2.6", MinLatencyMs: 600, Hits: 1, LastSeen: now.Add(-time.Hour)},
		},
	}

	compacted, _, changed := compactPrefixRecords([]prefixColoRecord{stale, crowded}, "example.com", "ipv4", false, now)
	if !changed || len(compacted) != 1 {
		t.Fatalf("expected stale dropped and crowded trimmed, got len=%d changed=%v", len(compacted), changed)
	}
	if len(compacted[0].Colos) != maxColosPerPrefix {
		t.Fatalf("expected %d colos max, got %d", maxColosPerPrefix, len(compacted[0].Colos))
	}
	if _, hasBOM := compacted[0].Colos["BOM"]; hasBOM {
		t.Fatalf("expected lowest-hit BOM to be trimmed, got %+v", compacted[0].Colos)
	}
	if compacted[0].Colos["AMS"].MinLatencyMs != 400.13 {
		t.Fatalf("expected rounded latency 400.13, got %v", compacted[0].Colos["AMS"].MinLatencyMs)
	}

	dir := t.TempDir()
	cache, err := openPrefixCache(dir, "example.com", "ipv4", false)
	if err != nil {
		t.Fatal(err)
	}
	pKeep := netip.MustParsePrefix("104.16.10.0/24")
	pDrop := netip.MustParsePrefix("104.16.99.0/24")
	cache.observe(pKeep, "104.16.10.2", "NRT", 60)
	cache.observe(pDrop, "104.16.99.2", "LAX", 160)
	cache.pruneUnlisted([]netip.Prefix{pKeep})
	total, _, _, _ := cache.summary()
	if total != 1 {
		t.Fatalf("expected unlisted prefix to be pruned, got total=%d", total)
	}
}
