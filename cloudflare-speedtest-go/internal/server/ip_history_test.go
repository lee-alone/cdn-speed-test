package server

import (
	"bytes"
	"cloudflare-speedtest/internal/tester"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestIPHistoryScopePersistenceAndColoChange(t *testing.T) {
	now := time.Now()
	dir := t.TempDir()
	base := qualifiedIPRecord{IP: "2001:db8::1", Domain: "example.com", DataCenter: "NRT", UseTLS: true, Verified: now}
	otherDomain, otherTLS, otherColo, v4, old := base, base, base, base, base
	otherDomain.Domain = "other.example"
	otherTLS.UseTLS = false
	otherColo.IP, otherColo.DataCenter = "2001:db8::2", "LAX"
	v4.IP = "192.0.2.1"
	old.IP, old.Verified = "2001:db8:1::3", now.Add(-365*24*time.Hour)
	if err := saveIPHistory(dir, nil, []qualifiedIPRecord{base, otherDomain, otherTLS, otherColo, v4, old}, now); err != nil {
		t.Fatal(err)
	}
	records, err := readIPHistory(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := historicalCandidates(records, "example.com", "ipv6", true, func(dc string) bool { return dc == "NRT" }, now)
	if len(got) != 2 || got[0] != base.IP || got[1] != old.IP {
		t.Fatalf("history lost old landmarks or leaked across scopes: %v", got)
	}
	updated := base
	updated.DataCenter, updated.Verified = "LAX", now.Add(time.Second)
	if err := saveIPHistory(dir, records, []qualifiedIPRecord{updated}, updated.Verified); err != nil {
		t.Fatal(err)
	}
	records, err = readIPHistory(dir)
	if err != nil {
		t.Fatal(err)
	}
	got = historicalCandidates(records, "example.com", "ipv6", true, func(dc string) bool { return dc == "NRT" }, updated.Verified)
	if len(got) != 1 || got[0] != old.IP {
		t.Fatalf("changed colo left a stale mapping: %v", got)
	}
}

func TestIPHistoryRetainsDiverseRepresentativesPerColo(t *testing.T) {
	now := time.Now()
	var records []qualifiedIPRecord
	// Recent neighbors must not evict a rare older source prefix.
	for i := 0; i < 40; i++ {
		records = append(records, qualifiedIPRecord{IP: fmt.Sprintf("2001:db8::%x", i+1), DataCenter: "NRT", Domain: "example.com", Verified: now.Add(-time.Duration(i) * time.Minute)})
	}
	rare := qualifiedIPRecord{IP: "2001:db8:1234::1", DataCenter: "NRT", Domain: "example.com", Verified: now.Add(-24 * time.Hour)}
	other := qualifiedIPRecord{IP: "2001:db8:5678::1", DataCenter: "LAX", Domain: "example.com", Verified: now.Add(-365 * 24 * time.Hour)}
	v4 := qualifiedIPRecord{IP: "192.0.2.1", DataCenter: "NRT", Domain: "example.com", Verified: now}
	records = append(records, rare, other, v4)
	dir := t.TempDir()
	if err := saveIPHistory(dir, records, records[:10], now); err != nil {
		t.Fatal(err)
	}
	got, err := readIPHistory(dir)
	if err != nil {
		t.Fatal(err)
	}
	seen := make(map[string]bool)
	nrt6 := 0
	for _, record := range got {
		seen[record.IP] = true
		if record.DataCenter == "NRT" && record.IP != v4.IP {
			nrt6++
		}
	}
	if nrt6 != historyRepresentativesPerColo || !seen[rare.IP] || !seen[other.IP] || !seen[v4.IP] || !seen[records[0].IP] {
		t.Fatalf("representatives lost diversity/family/rare colo: %+v", got)
	}
}

func TestIPHistoryKeepsDistinctIPv6Neighborhoods(t *testing.T) {
	now := time.Now()
	var records []qualifiedIPRecord
	for i := 0; i < 20; i++ {
		records = append(records, qualifiedIPRecord{IP: fmt.Sprintf("2001:db8:1:1::%x", i+1), DataCenter: "NRT", Verified: now})
	}
	for i := 2; i < 9; i++ {
		records = append(records, qualifiedIPRecord{IP: fmt.Sprintf("2001:db8:1:%x::1", i), DataCenter: "NRT", Verified: now.Add(-time.Duration(i) * time.Hour)})
	}
	got := compactIPHistory(nil, records, now)
	neighborhoods := make(map[string]bool)
	for _, r := range got {
		neighborhoods[historyNeighborhood(r.IP, false).String()] = true
	}
	if len(got) != 8 || len(neighborhoods) != 8 {
		t.Fatalf("one /64 crowded out distinct neighborhoods: %+v", got)
	}
}

func TestIPHistoryKeepsRareColosBeyondFormerGlobalLimit(t *testing.T) {
	now := time.Now()
	var records []qualifiedIPRecord
	for i := 0; i < 300; i++ {
		records = append(records, qualifiedIPRecord{IP: fmt.Sprintf("2001:db8:%x::1", i+1), DataCenter: fmt.Sprintf("COLO%d", i), Verified: now.Add(-time.Duration(i) * time.Hour)})
	}
	got := compactIPHistory(nil, records, now)
	if len(got) != len(records) {
		t.Fatalf("busy colos evicted unrelated rare colos: got %d", len(got))
	}
}

func TestIPHistoryInterleavesSelectedColos(t *testing.T) {
	now := time.Now()
	var records []qualifiedIPRecord
	for _, code := range []string{"NRT", "LAX"} {
		for i := 0; i < 8; i++ {
			prefix := 1
			if code == "LAX" {
				prefix = 2
			}
			records = append(records, qualifiedIPRecord{IP: fmt.Sprintf("2001:db8:%d:%x::1", prefix, i+1), DataCenter: code, Domain: "example.com", Verified: now.Add(-time.Duration(i) * time.Minute)})
		}
	}
	got := historicalCandidates(records, "example.com", "ipv6", false, func(string) bool { return true }, now)
	if len(got) != 16 || got[0] != "2001:db8:1:1::1" || got[1] != "2001:db8:2:1::1" {
		t.Fatalf("one colo monopolized the historical queue: %v", got)
	}
}

func TestIPHistoryDiscoveryPersistsBeforeQualificationAndRestart(t *testing.T) {
	dir := t.TempDir()
	history, err := openIPHistory(dir, "example.com", true)
	if err != nil {
		t.Fatal(err)
	}
	// Save observations without requiring any delivery or final flush.
	if err := history.observe("2001:db8:1::1", "NRT"); err != nil {
		t.Fatal(err)
	}
	if err := history.observe("2001:db8:2::1", "LAX"); err != nil {
		t.Fatal(err)
	}
	restarted, err := openIPHistory(dir, "example.com", true)
	if err != nil {
		t.Fatal(err)
	}
	got := restarted.candidates("ipv6", func(dc string) bool { return dc == "NRT" })
	if len(got) != 1 || got[0] != "2001:db8:1::1" {
		t.Fatalf("landmarks did not survive restart: %v", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "ips-v6.txt"), []byte("2001:db8:1::/48\n2001:db8:2::/48\n"), 0600); err != nil {
		t.Fatal(err)
	}
	seq, err := tester.NewIPReader(dir).OpenSequence("ipv6")
	if err != nil {
		t.Fatal(err)
	}
	seq.SeedCandidates(got)
	first, err := seq.NextBatch(context.Background(), 1)
	if err != nil || len(first) != 1 || first[0] != got[0] {
		t.Fatalf("restart did not first revalidate representative: %v %v", first, err)
	}
}

func TestIPHistoryFailureDemotesButDoesNotDeleteLandmark(t *testing.T) {
	dir := t.TempDir()
	history, err := openIPHistory(dir, "example.com", false)
	if err != nil {
		t.Fatal(err)
	}
	for _, ip := range []string{"2001:db8:1::1", "2001:db8:2::1"} {
		if err := history.observe(ip, "NRT"); err != nil {
			t.Fatal(err)
		}
	}
	history.failed("2001:db8:2::1")
	if err := history.flush(); err != nil {
		t.Fatal(err)
	}
	restarted, err := openIPHistory(dir, "example.com", false)
	if err != nil {
		t.Fatal(err)
	}
	got := restarted.candidates("ipv6", func(string) bool { return true })
	if len(got) != 2 || got[0] != "2001:db8:1::1" || got[1] != "2001:db8:2::1" {
		t.Fatalf("timeout deleted landmark or failed to lower priority: %v", got)
	}
	if err := restarted.observe("2001:db8:2::1", "LAX"); err != nil {
		t.Fatal(err)
	}
	got = restarted.candidates("ipv6", func(dc string) bool { return dc == "NRT" })
	if len(got) != 1 || got[0] != "2001:db8:1::1" {
		t.Fatalf("changed colo kept stale mapping: %v", got)
	}
	got = restarted.candidates("ipv6", func(dc string) bool { return dc == "LAX" })
	if len(got) != 1 || got[0] != "2001:db8:2::1" {
		t.Fatalf("new colo was not saved: %v", got)
	}
}

func TestIPHistoryMigratesOldCacheAndPreservesUnreadableData(t *testing.T) {
	dir := t.TempDir()
	cache := filepath.Join(dir, "cache")
	if err := os.MkdirAll(cache, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(cache, "qualified-ips.json")
	legacy := []byte(`[{"ip":"2001:db8::1","colo":"NRT","domain":"example.com","tls":true,"verified":"2020-01-01T00:00:00Z"}]`)
	if err := os.WriteFile(path, legacy, 0600); err != nil {
		t.Fatal(err)
	}
	history, err := openIPHistory(dir, "example.com", true)
	if err != nil {
		t.Fatal(err)
	}
	if got := history.candidates("ipv6", func(string) bool { return true }); len(got) != 1 {
		t.Fatalf("legacy cache was lost: %v", got)
	}
	broken := []byte(`[{"ip":"2001:db8::1"`)
	if err := os.WriteFile(path, broken, 0600); err != nil {
		t.Fatal(err)
	}
	history, err = openIPHistory(dir, "example.com", true)
	if err == nil {
		t.Fatal("malformed cache was accepted")
	}
	if err := history.observe("2001:db8:2::1", "LAX"); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, broken) {
		t.Fatalf("unreadable history was overwritten: %q %v", got, err)
	}
}

func TestIPHistoryConcurrentObservations(t *testing.T) {
	dir := t.TempDir()
	history, err := openIPHistory(dir, "example.com", false)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if err := history.observe(fmt.Sprintf("2001:db8:%x::1", i+1), fmt.Sprintf("COLO%d", i)); err != nil {
				t.Error(err)
			}
			history.failed(fmt.Sprintf("2001:db8:%x::1", i+1))
			_ = history.candidates("ipv6", func(string) bool { return true })
		}(i)
	}
	wg.Wait()
	if err := history.flush(); err != nil {
		t.Fatal(err)
	}
	records, err := readIPHistory(dir)
	if err != nil || len(records) != 12 {
		t.Fatalf("concurrent writes lost observations: %d %v", len(records), err)
	}
	for _, r := range records {
		if r.Failures != 1 {
			t.Fatalf("concurrent failure feedback lost: %+v", r)
		}
	}
	data, err := os.ReadFile(filepath.Join(dir, "cache", "qualified-ips.json"))
	if err != nil || !json.Valid(data) {
		t.Fatalf("concurrent writes corrupted file: %v", err)
	}
}

func TestIPHistoryTimestampsTrackConfirmationAndFailedRecheck(t *testing.T) {
	dir := t.TempDir()
	initial := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	ip := "2001:db8::1"
	if err := saveIPHistory(dir, nil, []qualifiedIPRecord{{
		IP: ip, DataCenter: "NRT", Domain: "example.com", Verified: initial,
	}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	history, err := openIPHistory(dir, "example.com", false)
	if err != nil {
		t.Fatal(err)
	}
	history.failed(ip)
	if err := history.flush(); err != nil {
		t.Fatal(err)
	}
	records, err := readIPHistory(dir)
	if err != nil || len(records) != 1 {
		t.Fatalf("failed recheck lost record: %v %+v", err, records)
	}
	failed := records[0]
	if !failed.FirstSeen.Equal(initial) || !failed.Verified.Equal(initial) || !failed.LastChecked.After(initial) || failed.DataCenter != "NRT" || failed.Failures != 1 {
		t.Fatalf("failure made old colo appear newly confirmed: %+v", failed)
	}
	if err := history.observe(ip, "LAX"); err != nil {
		t.Fatal(err)
	}
	records, err = readIPHistory(dir)
	if err != nil || len(records) != 1 {
		t.Fatalf("updated confirmation lost record: %v %+v", err, records)
	}
	confirmed := records[0]
	if !confirmed.FirstSeen.Equal(initial) || !confirmed.Verified.After(initial) || !confirmed.LastChecked.Equal(confirmed.Verified) ||
		confirmed.DataCenter != "LAX" || confirmed.Failures != 0 || confirmed.Verified.Before(failed.LastChecked) {
		t.Fatalf("cloud colo change did not refresh timestamps consistently: %+v", confirmed)
	}
	restarted, err := openIPHistory(dir, "example.com", false)
	if err != nil {
		t.Fatal(err)
	}
	if !restarted.records[0].Verified.Equal(confirmed.Verified) || !restarted.records[0].LastChecked.Equal(confirmed.LastChecked) {
		t.Fatal("restart refreshed timestamps without any new network verification")
	}
}

func TestIPHistoryMigratesTimestampMetadataWithoutInventingFreshness(t *testing.T) {
	dir := t.TempDir()
	cache := filepath.Join(dir, "cache")
	if err := os.MkdirAll(cache, 0700); err != nil {
		t.Fatal(err)
	}
	legacy := []byte(`[{"ip":"2001:db8::1","colo":"NRT","domain":"example.com","tls":true,"verified":"2020-01-02T11:04:05+08:00"}]`)
	if err := os.WriteFile(filepath.Join(cache, "qualified-ips.json"), legacy, 0600); err != nil {
		t.Fatal(err)
	}
	history, err := openIPHistory(dir, "example.com", true)
	if err != nil {
		t.Fatal(err)
	}
	if err := history.flush(); err != nil {
		t.Fatal(err)
	}
	records, err := readIPHistory(dir)
	if err != nil || len(records) != 1 {
		t.Fatalf("timestamp migration failed: %v %+v", err, records)
	}
	want := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	r := records[0]
	if !r.FirstSeen.Equal(want) || !r.Verified.Equal(want) || !r.LastChecked.Equal(want) {
		t.Fatalf("migration made the legacy record appear recently verified: %+v", r)
	}
	data, err := os.ReadFile(filepath.Join(cache, "qualified-ips.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"first_seen", "last_checked", "verified"} {
		if !bytes.Contains(data, []byte(`"`+field+`":"2020-01-02T03:04:05Z"`)) {
			t.Fatalf("timestamp %s was not persisted in UTC: %s", field, data)
		}
	}
}

func TestIPHistoryMergeRetainsEarliestDiscoveryAndLatestConfirmation(t *testing.T) {
	first := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	later := first.Add(24 * time.Hour)
	last := later.Add(24 * time.Hour)
	old := qualifiedIPRecord{IP: "2001:db8::1", DataCenter: "NRT", Domain: "example.com", Verified: first}
	fresh := old
	fresh.DataCenter, fresh.Verified = "LAX", later
	fresh.FirstSeen, fresh.LastChecked = later, later
	got := compactIPHistory([]qualifiedIPRecord{old}, []qualifiedIPRecord{fresh}, last)
	if len(got) != 1 || got[0].DataCenter != "LAX" || !got[0].FirstSeen.Equal(first) || !got[0].Verified.Equal(later) {
		t.Fatalf("colo replacement lost earliest discovery or newest confirmation: %+v", got)
	}
	failed := got[0]
	failed.LastChecked, failed.Failures = last, 1
	got = compactIPHistory([]qualifiedIPRecord{failed}, got, last)
	if len(got) != 1 || !got[0].LastChecked.Equal(last) || got[0].Failures != 1 || !got[0].Verified.Equal(later) {
		t.Fatalf("merging equal confirmations discarded a later failure: %+v", got)
	}
}
