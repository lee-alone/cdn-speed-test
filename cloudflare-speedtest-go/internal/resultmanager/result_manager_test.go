package resultmanager

import (
	"cloudflare-speedtest/pkg/models"
	"fmt"
	"reflect"
	"testing"
)

func TestUpsertAndSorting(t *testing.T) {
	rm := New(100)

	rm.UpsertResult(&models.SpeedTestResult{
		IP:             "1.1.1.1",
		Status:         "初筛完成",
		Phase:          "initial_ping",
		AvgLatencyMs:   50,
		PingSent:       3,
		PingSuccess:    3,
		StabilityScore: 50,
	})
	rm.UpsertResult(&models.SpeedTestResult{
		IP:             "1.0.0.1",
		Status:         "Ping完成",
		Phase:          "ping_done",
		Rank:           1,
		AvgLatencyMs:   25,
		JitterMs:       2,
		LossRate:       0,
		PingSent:       20,
		PingSuccess:    20,
		StabilityScore: 26,
	})
	// Update 1.1.1.1 in place
	rm.UpsertResult(&models.SpeedTestResult{
		IP:             "1.1.1.1",
		Status:         "Ping完成",
		Phase:          "ping_done",
		Rank:           2,
		AvgLatencyMs:   40,
		JitterMs:       4,
		LossRate:       0,
		PingSent:       20,
		PingSuccess:    20,
		StabilityScore: 42,
	})

	if rm.GetResultCount() != 2 {
		t.Fatalf("expected 2 unique results after upsert, got %d", rm.GetResultCount())
	}

	sorted := rm.GetSortedResults("stability", false)
	if sorted[0].IP != "1.0.0.1" || sorted[1].IP != "1.1.1.1" {
		t.Fatalf("unexpected stability sort order: %s, %s", sorted[0].IP, sorted[1].IP)
	}

	eligible := rm.GetPingCompletedIPs()
	if len(eligible) != 2 || eligible[0] != "1.0.0.1" {
		t.Fatalf("unexpected ping completed IPs: %v", eligible)
	}

	// Slow or failed speed-test results should be excluded from default re-test candidates.
	rm.UpsertResult(&models.SpeedTestResult{
		IP:          "1.0.0.2",
		Status:      "低速",
		Phase:       "completed",
		PingSuccess: 20,
		PingSent:    20,
	})
	rm.UpsertResult(&models.SpeedTestResult{
		IP:          "1.0.0.3",
		Status:      "测速失败",
		Phase:       "ping_done",
		PingSuccess: 20,
		PingSent:    20,
	})
	eligible = rm.GetPingCompletedIPs()
	if len(eligible) != 2 {
		t.Fatalf("expected slow/failed IPs to be excluded, got %v", eligible)
	}
}

func TestResultVersionTracksRowsOnly(t *testing.T) {
	rm := New(2)
	check := func(want uint64) {
		t.Helper()
		if got := rm.Version(); got != want {
			t.Fatalf("version = %d, want %d", got, want)
		}
	}
	check(0)
	if err := rm.AddResult(&models.SpeedTestResult{IP: "a"}); err != nil {
		t.Fatal(err)
	}
	check(1)
	if err := rm.AddResult(&models.SpeedTestResult{IP: "a"}); err == nil {
		t.Fatal("expected duplicate rejection")
	}
	rm.UpsertResult(nil)
	check(1)
	rm.UpsertResult(&models.SpeedTestResult{IP: "a", Status: "Ping完成"})
	check(2)
	rm.UpdateCurrentTest("b", "12")
	rm.SetPhase("ping", "working", false, 1, 5)
	rm.SetTotal(5)
	check(2)
	rm.AddResultAllowDuplicate(&models.SpeedTestResult{IP: "b"})
	check(3)
	rm.UpsertResult(&models.SpeedTestResult{IP: "c"}) // eviction also changes rows
	check(4)
	rm.Clear()
	check(5)
}

func TestSortedQualifiedMatchesPreviousOrdering(t *testing.T) {
	rm := New(10)
	for i, status := range []string{"已完成", "Ping完成", "区域不符", "低速", "Ping完成"} {
		rm.UpsertResult(&models.SpeedTestResult{IP: fmt.Sprint(i), Status: status, Rank: i + 1, AvgLatencyMs: float64(i%2 + 1), DataCenter: "HKG", Speed: fmt.Sprint(i), StabilityScore: float64(i)})
	}
	for _, field := range []string{"stability", "latency", "loss", "jitter", "speed", "datacenter", "ip"} {
		for _, asc := range []bool{false, true} {
			previous := New(10)
			for _, row := range rm.GetQualifiedResults() {
				previous.UpsertResult(row)
			}
			want := previous.GetSortedResults(field, asc)
			got := rm.GetSortedQualifiedResults(field, asc)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("ordering changed: %s ascending=%v", field, asc)
			}
		}
	}
}

func TestContinuousScanPreservesDeliveryAndSnapshots(t *testing.T) {
	rm := New(3)
	result := &models.SpeedTestResult{IP: "winner", Status: "Ping完成", Phase: "ping_done", PingSuccess: 20}
	rm.UpsertResult(result)
	result.Status = "区域不符"
	for i := 0; i < 20; i++ {
		rm.UpsertResult(&models.SpeedTestResult{IP: fmt.Sprint(i), Status: "区域不符"})
	}
	qualified := rm.GetQualifiedResults()
	if len(qualified) != 1 || qualified[0].IP != "winner" {
		t.Fatalf("delivery evicted or mutated: %+v", qualified)
	}
	if rm.GetResultCount() != 3 {
		t.Fatalf("unbounded scan history: %d", rm.GetResultCount())
	}
}
