package server

import (
	"cloudflare-speedtest/internal/colomanager"
	"cloudflare-speedtest/internal/resultmanager"
	"cloudflare-speedtest/internal/tester"
	"cloudflare-speedtest/internal/urlmanager"
	"cloudflare-speedtest/internal/yamlconfig"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newManualTestServer(t *testing.T, probe func(context.Context, string, bool, int) (string, float64, error)) (*Server, string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "url.txt"), []byte("https://speed.example.com/100mb\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "colo.txt"), []byte("Atlanta,North America-(ATL)\nTokyo,Asia Pacific-(NRT)\nSingapore,Asia Pacific-(SIN)\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ips-v4.txt"), []byte("104.18.32.0/24\n104.18.33.0/24\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ips-v6.txt"), []byte("2606:4700:1::/48\n"), 0600); err != nil {
		t.Fatal(err)
	}

	cfg := yamlconfig.DefaultConfig()
	cfg.Test.IPType = "ipv4"
	cfg.Test.UseTLS = false

	s := &Server{
		config:        cfg,
		dataDir:       dir,
		resultManager: resultmanager.New(100),
		coloManager:   colomanager.New(dir),
		urlManager:    urlmanager.New(dir),
		ipReader:      tester.NewIPReader(dir),
		probeColoFunc: probe,
	}
	return s, dir
}

func TestVerifyManualIPsConsistentDoesNotMutateLocalRecords(t *testing.T) {
	s, dir := newManualTestServer(t, func(_ context.Context, ip string, _ bool, _ int) (string, float64, error) {
		return "ATL", 120.5, nil
	})

	// Seed existing local census result: 104.18.32.0/24 -> ATL.
	pc, err := openPrefixCache(dir, "speed.example.com", "ipv4", false)
	if err != nil {
		t.Fatal(err)
	}
	p := netip.MustParsePrefix("104.18.32.0/24")
	pc.observe(p, "104.18.32.10", "ATL", 180.0)
	if err := pc.flush(); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/manual-ips/verify", strings.NewReader(`{"addresses":"104.18.32.99"}`))
	w := httptest.NewRecorder()
	s.verifyManualIPs(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("unexpected status %d: %s", w.Code, w.Body.String())
	}

	var resp struct {
		Results []manualIPVerifyResult `json:"results"`
		Summary map[string]int         `json:"summary"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Results) != 1 || resp.Results[0].Action != "unchanged" || resp.Summary["unchanged"] != 1 {
		t.Fatalf("expected unchanged result, got %+v", resp)
	}

	// Prefix cache must remain completely unchanged (hits still 1, sample_ip still .10, latency still 180).
	pcAfter, err := openPrefixCache(dir, "speed.example.com", "ipv4", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(pcAfter.records) != 1 || pcAfter.records[0].Colos["ATL"].Hits != 1 || pcAfter.records[0].Colos["ATL"].SampleIP != "104.18.32.10" {
		t.Fatalf("prefix cache was unexpectedly mutated: %+v", pcAfter.records)
	}

	// Manual IP store must remain empty.
	store, err := openManualIPStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := store.list("speed.example.com", "", false); len(got) != 0 {
		t.Fatalf("expected no manual records for consistent IP, got %+v", got)
	}
}

func TestVerifyManualIPsNewColoRecordsPartialAndOutsideSource(t *testing.T) {
	s, dir := newManualTestServer(t, func(_ context.Context, ip string, _ bool, _ int) (string, float64, error) {
		switch ip {
		case "104.18.32.99":
			return "NRT", 65.4, nil
		case "1.0.0.5":
			return "SIN", 78.2, nil
		case "2606:4700:1::1234":
			return "NRT", 71.0, nil
		default:
			return "", 0, errors.New("timeout")
		}
	})

	// Existing census mapped 104.18.32.0/24 to ATL and 2606:4700:1::/48 to ATL.
	pc4, _ := openPrefixCache(dir, "speed.example.com", "ipv4", false)
	pc4.observe(netip.MustParsePrefix("104.18.32.0/24"), "104.18.32.10", "ATL", 180)
	_ = pc4.flush()

	pc6, _ := openPrefixCache(dir, "speed.example.com", "ipv6", false)
	pc6.observe(netip.MustParsePrefix("2606:4700:1::/48"), "2606:4700:1::1", "ATL", 190)
	_ = pc6.flush()

	body := `{"addresses":"104.18.32.99, 1.0.0.5\n[2606:4700:1::1234]\n104.18.33.0/24\n104.18.33.88"}`
	req := httptest.NewRequest(http.MethodPost, "/api/manual-ips/verify", strings.NewReader(body))
	w := httptest.NewRecorder()
	s.verifyManualIPs(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("unexpected status %d: %s", w.Code, w.Body.String())
	}

	var resp struct {
		Results []manualIPVerifyResult `json:"results"`
		Summary map[string]int         `json:"summary"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Summary["added"] != 3 || resp.Summary["invalid"] != 1 || resp.Summary["failed"] != 1 {
		t.Fatalf("unexpected verify summary: %+v results=%+v", resp.Summary, resp.Results)
	}
	if !resp.Results[0].PartialScope || !resp.Results[0].InSource || resp.Results[0].SourcePrefix != "104.18.32.0/24" {
		t.Fatalf("expected in-source partial scope on 104.18.32.99, got %+v", resp.Results[0])
	}
	if !resp.Results[1].PartialScope || resp.Results[1].InSource || !resp.Results[1].NewPrefix || resp.Results[1].SourcePrefix != "1.0.0.0/24" || resp.Results[1].Colo != "SIN" {
		t.Fatalf("expected outside-source IP to discover new prefix 1.0.0.0/24, got %+v", resp.Results[1])
	}

	// Verify next scan source (OpenSequence & ReadPrefixes) now includes 1.0.0.0/24.
	prefixesAfter, err := s.ipReader.ReadPrefixes("ipv4")
	if err != nil {
		t.Fatal(err)
	}
	if _, foundNew := findContainingPrefix(prefixesAfter, netip.MustParseAddr("1.0.0.99")); !foundNew {
		t.Fatalf("expected ReadPrefixes to include newly discovered 1.0.0.0/24, got %v", prefixesAfter)
	}

	// Verify prefix cache retained ATL and added NRT as partial.
	pc4After, _ := openPrefixCache(dir, "speed.example.com", "ipv4", false)
	existing, hasNRT, partialOnly := pc4After.prefixColoStatus(netip.MustParsePrefix("104.18.32.0/24"), "NRT")
	if !hasNRT || !partialOnly || len(existing) != 2 {
		t.Fatalf("expected ATL+NRT(partial) on 104.18.32.0/24, got existing=%v hasNRT=%v partial=%v", existing, hasNRT, partialOnly)
	}

	// Verify GET /api/census reflects the newly discovered prefix and manual counts.
	wCensus := httptest.NewRecorder()
	s.getPrefixCensus(wCensus, httptest.NewRequest(http.MethodGet, "/api/census?ip_type=ipv4&use_tls=false", nil))
	var censusResp struct {
		SourceTotal int               `json:"source_total"`
		CachedTotal int               `json:"cached_total"`
		ManualTotal int               `json:"manual_total"`
		Colos       []coloSummaryItem `json:"colos"`
	}
	if err := json.Unmarshal(wCensus.Body.Bytes(), &censusResp); err != nil {
		t.Fatal(err)
	}
	if censusResp.SourceTotal != 3 || censusResp.CachedTotal != 2 || censusResp.ManualTotal != 2 {
		t.Fatalf("unexpected census totals: %+v", censusResp)
	}
	foundSIN, foundNRT := false, false
	for _, c := range censusResp.Colos {
		if c.Code == "SIN" && c.Count == 1 && c.PartialCount == 1 && c.ManualCount == 1 {
			foundSIN = true
		}
		if c.Code == "NRT" && c.Count == 1 && c.PartialCount == 1 && c.ManualCount == 1 {
			foundNRT = true
		}
	}
	if !foundSIN || !foundNRT {
		t.Fatalf("expected SIN and NRT in merged census colos: %+v", censusResp.Colos)
	}

	// Re-verifying 104.18.32.99 with same result must report unchanged.
	reqAgain := httptest.NewRequest(http.MethodPost, "/api/manual-ips/verify", strings.NewReader(`{"addresses":"104.18.32.99"}`))
	wAgain := httptest.NewRecorder()
	s.verifyManualIPs(wAgain, reqAgain)
	if err := json.Unmarshal(wAgain.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Results[0].Action != "unchanged" {
		t.Fatalf("expected re-verification of same manual IP to be unchanged, got %+v", resp.Results[0])
	}

	// Verify GET /api/manual-ips and DELETE /api/manual-ips.
	wList := httptest.NewRecorder()
	s.getManualIPs(wList, httptest.NewRequest(http.MethodGet, "/api/manual-ips?ip_type=ipv4&use_tls=false", nil))
	var listResp struct {
		Count   int            `json:"count"`
		Records []manualIPView `json:"records"`
	}
	if err := json.Unmarshal(wList.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if listResp.Count != 2 {
		t.Fatalf("expected 2 IPv4 manual records, got %+v", listResp)
	}

	wDel := httptest.NewRecorder()
	s.deleteManualIP(wDel, httptest.NewRequest(http.MethodDelete, "/api/manual-ips?ip=1.0.0.5&use_tls=false", nil))
	if wDel.Code != http.StatusOK {
		t.Fatalf("delete failed: %d %s", wDel.Code, wDel.Body.String())
	}

	wListAfter := httptest.NewRecorder()
	s.getManualIPs(wListAfter, httptest.NewRequest(http.MethodGet, "/api/manual-ips?ip_type=ipv4&use_tls=false", nil))
	if err := json.Unmarshal(wListAfter.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if listResp.Count != 1 || listResp.Records[0].IP != "104.18.32.99" {
		t.Fatalf("expected 1 record remaining after delete, got %+v", listResp)
	}

	// Verify DELETE /api/manual-ips?prefix=1.0.0.0/24 removes the custom prefix.
	wDelPrefix := httptest.NewRecorder()
	s.deleteManualIP(wDelPrefix, httptest.NewRequest(http.MethodDelete, "/api/manual-ips?prefix=1.0.0.0/24", nil))
	if wDelPrefix.Code != http.StatusOK {
		t.Fatalf("delete prefix failed: %d %s", wDelPrefix.Code, wDelPrefix.Body.String())
	}
	prefixesRemoved, err := s.ipReader.ReadPrefixes("ipv4")
	if err != nil {
		t.Fatal(err)
	}
	if _, stillPresent := findContainingPrefix(prefixesRemoved, netip.MustParseAddr("1.0.0.99")); stillPresent {
		t.Fatalf("expected 1.0.0.0/24 to be removed from ReadPrefixes, got %v", prefixesRemoved)
	}
}

func TestPrefixCacheRanksNonPartialAheadOfPartialOnly(t *testing.T) {
	dir := t.TempDir()
	pc, err := openPrefixCache(dir, "example.com", "ipv4", false)
	if err != nil {
		t.Fatal(err)
	}
	pPartial := netip.MustParsePrefix("104.18.32.0/24")
	pFull := netip.MustParsePrefix("104.18.33.0/24")

	pc.observePartial(pPartial, "104.18.32.99", "NRT", 40)
	pc.observe(pFull, "104.18.33.10", "NRT", 80)

	preferred, _ := pc.partitionPrefixes(func(dc string) bool { return dc == "NRT" })
	if len(preferred) != 2 || preferred[0] != pFull || preferred[1] != pPartial {
		t.Fatalf("expected full prefix ranked before partial prefix, got %v", preferred)
	}
}

func TestVerifyManualIPsCompactsSamePrefixAndColoToBestLatency(t *testing.T) {
	s, dir := newManualTestServer(t, func(_ context.Context, ip string, _ bool, _ int) (string, float64, error) {
		switch ip {
		case "1.0.0.10":
			return "SIN", 120.0, nil
		case "1.0.0.20":
			return "SIN", 180.0, nil
		case "1.0.0.30":
			return "SIN", 55.0, nil
		case "1.0.0.40":
			return "NRT", 70.0, nil
		default:
			return "", 0, errors.New("unexpected ip")
		}
	})

	req := httptest.NewRequest(http.MethodPost, "/api/manual-ips/verify", strings.NewReader(`{"addresses":"1.0.0.10\n1.0.0.20\n1.0.0.30\n1.0.0.40"}`))
	w := httptest.NewRecorder()
	s.verifyManualIPs(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("unexpected status %d: %s", w.Code, w.Body.String())
	}

	var resp struct {
		Results []manualIPVerifyResult `json:"results"`
		Summary map[string]int         `json:"summary"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	// .10 added (SIN), .20 unchanged (slower than .10), .30 updated (faster SIN), .40 added (distinct colo NRT).
	if resp.Summary["added"] != 2 || resp.Summary["unchanged"] != 1 || resp.Summary["updated"] != 1 {
		t.Fatalf("unexpected summary: %+v results=%+v", resp.Summary, resp.Results)
	}

	store, err := openManualIPStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	saved := store.list("speed.example.com", "ipv4", false)
	if len(saved) != 2 {
		t.Fatalf("expected 2 compacted records (1 SIN + 1 NRT), got %+v", saved)
	}
	byColo := map[string]ManualIPRecord{}
	for _, r := range saved {
		byColo[r.Colo] = r
	}
	if byColo["SIN"].IP != "1.0.0.30" || byColo["SIN"].MinLatencyMs != 55.0 || byColo["NRT"].IP != "1.0.0.40" {
		t.Fatalf("expected lowest-latency SIN (.30) and NRT (.40), got %+v", byColo)
	}

	prefixes, err := s.ipReader.ListCustomPrefixes("ipv4")
	if err != nil || len(prefixes) != 1 || prefixes[0].Prefix != "1.0.0.0/24" {
		t.Fatalf("expected single custom prefix 1.0.0.0/24, got %+v %v", prefixes, err)
	}
}
