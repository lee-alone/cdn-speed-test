package resultmanager

import (
	"cloudflare-speedtest/pkg/models"
	"fmt"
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
