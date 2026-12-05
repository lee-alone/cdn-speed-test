package views

import (
	"fmt"
	"testing"

	"cloudflare-speedtest/internal/resultmanager"
	"cloudflare-speedtest/pkg/models"
)

func TestResultsCacheInvalidationAndSearchReuse(t *testing.T) {
	rm := resultmanager.New(10)
	rm.UpsertResult(&models.SpeedTestResult{IP: "1.1.1.1", DataCenter: "HKG", Status: "Ping完成", AvgLatencyMs: 30})
	rm.UpsertResult(&models.SpeedTestResult{IP: "1.0.0.1", DataCenter: "NRT", Status: "区域不符", AvgLatencyMs: 10})
	fetches := 0
	fetch := func(field string, ascending, qualified bool) []*models.SpeedTestResult {
		fetches++
		if qualified {
			return rm.GetSortedQualifiedResults(field, ascending)
		}
		return rm.GetSortedResults(field, ascending)
	}
	var cache resultsCache
	key := resultSortKey{rm.Version(), "latency", true, false}
	if got := cache.get(key, "", fetch); len(got) != 2 || got[0].IP != "1.0.0.1" {
		t.Fatalf("initial sort: %v", got)
	}
	for range 50 {
		cache.get(key, "", fetch)
	}
	if got := cache.get(key, "hkg", fetch); len(got) != 1 || got[0].IP != "1.1.1.1" {
		t.Fatal("search failed")
	}
	cache.get(key, "nrt", fetch)
	if fetches != 1 {
		t.Fatalf("unchanged rows/search reran sort %d times", fetches)
	}
	key.ascending = false
	if got := cache.get(key, "", fetch); got[0].IP != "1.1.1.1" {
		t.Fatal("sort order was cached incorrectly")
	}
	key.qualified = true
	if got := cache.get(key, "", fetch); len(got) != 1 {
		t.Fatal("qualified filter was cached incorrectly")
	}
	rm.UpsertResult(&models.SpeedTestResult{IP: "1.1.1.1", DataCenter: "SIN", Status: "Ping完成"})
	key.version = rm.Version()
	if got := cache.get(key, "sin", fetch); len(got) != 1 || got[0].DataCenter != "SIN" {
		t.Fatal("same-length update did not invalidate cache")
	}
	rm.Clear()
	key.version = rm.Version()
	if got := cache.get(key, "", fetch); len(got) != 0 {
		t.Fatal("clear left stale cached results")
	}
}

var benchmarkRows []*models.SpeedTestResult

func BenchmarkResultsTable(b *testing.B) {
	rm := resultmanager.New(1001)
	for i := 0; i < 1000; i++ {
		rm.UpsertResult(&models.SpeedTestResult{IP: fmt.Sprintf("10.0.%d.%d", i/256, i%256), DataCenter: "HKG", Status: "Ping完成", AvgLatencyMs: float64((i*71)%1000 + 1)})
	}
	fetch := func(field string, asc, qualified bool) []*models.SpeedTestResult {
		return rm.GetSortedQualifiedResults(field, asc)
	}
	key := resultSortKey{rm.Version(), "latency", true, true}
	b.Run("RecomputeEachFrame", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			var cache resultsCache
			benchmarkRows = cache.get(key, "hkg", fetch)
		}
	})
	b.Run("CachedFrame", func(b *testing.B) {
		var cache resultsCache
		cache.get(key, "hkg", fetch)
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			benchmarkRows = cache.get(key, "hkg", fetch)
		}
	})
}
