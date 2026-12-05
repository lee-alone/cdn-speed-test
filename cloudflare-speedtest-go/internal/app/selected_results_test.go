package app

import (
	"bytes"
	"cloudflare-speedtest/internal/colomanager"
	"cloudflare-speedtest/internal/resultmanager"
	"cloudflare-speedtest/pkg/models"
	"context"
	"encoding/json"
	"testing"
)

func TestQualifiedExportExcludesScanDetails(t *testing.T) {
	s := &Service{
		resultManager: resultmanager.New(10),
		subscribers:   make(map[int]func()),
	}
	s.resultManager.UpsertResult(&models.SpeedTestResult{IP: "delivered", Status: "Ping完成", Rank: 1})
	s.resultManager.UpsertResult(&models.SpeedTestResult{IP: "wrong-region", Status: "区域不符"})

	var buf bytes.Buffer
	err := s.ExportResultsToWriter(&buf, ExportResultsOptions{
		Format:        "json",
		SortBy:        "speed",
		QualifiedOnly: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Results []models.SpeedTestResult `json:"results"`
	}
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Results) != 1 || got.Results[0].IP != "delivered" {
		t.Fatalf("wrong export: %s", buf.String())
	}
}

func TestStopKeepsSessionBusyUntilWorkersFinish(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &Service{
		testing:       true,
		testCancel:    cancel,
		resultManager: resultmanager.New(10),
		coloManager:   colomanager.New(t.TempDir()),
		subscribers:   make(map[int]func()),
	}
	s.StopTest()
	if ctx.Err() == nil || !s.IsTesting() {
		t.Fatal("stop must cancel while keeping workers' session busy")
	}
	if err := s.StartPingTest(); err == nil {
		t.Fatal("new session started over exiting workers")
	}
	s.finishTestSession()
	if s.IsTesting() {
		t.Fatal("session not released after workers finished")
	}
}

func TestSelectedModeRejectsEmptySelection(t *testing.T) {
	s := &Service{
		coloManager: colomanager.New(t.TempDir()),
		subscribers: make(map[int]func()),
	}
	if err := s.SetDataCenterFilter("selected", nil); err == nil || s.coloManager.GetFilterMode() != "all" {
		t.Fatalf("invalid selection accepted: err=%v mode=%s", err, s.coloManager.GetFilterMode())
	}
}

func TestDataCenterFilterClearAndPreserveSelection(t *testing.T) {
	s := &Service{
		coloManager: colomanager.New(t.TempDir()),
		subscribers: make(map[int]func()),
	}

	if err := s.SetDataCenterFilter("selected", []string{"hkg", "NRT", "HKG"}); err != nil {
		t.Fatalf("SetDataCenterFilter selected failed: %v", err)
	}
	if s.coloManager.GetFilterMode() != "selected" {
		t.Fatalf("expected selected mode, got %s", s.coloManager.GetFilterMode())
	}
	if got := s.coloManager.GetSelectedDataCenters(); len(got) != 2 || got[0] != "HKG" || got[1] != "NRT" {
		t.Fatalf("expected normalized deduplicated [HKG NRT], got %v", got)
	}

	// Switching to "all" with nil preserves remembered checkboxes.
	if err := s.SetDataCenterFilter("all", nil); err != nil {
		t.Fatalf("SetDataCenterFilter all(nil) failed: %v", err)
	}
	if s.coloManager.GetFilterMode() != "all" || len(s.coloManager.GetSelectedDataCenters()) != 2 {
		t.Fatalf("expected mode=all with preserved selection, got mode=%s selected=%v",
			s.coloManager.GetFilterMode(), s.coloManager.GetSelectedDataCenters())
	}

	// Updating checkboxes while remaining in "all" mode keeps mode="all".
	if err := s.SetDataCenterFilter("all", []string{"NRT"}); err != nil {
		t.Fatalf("SetDataCenterFilter all([NRT]) failed: %v", err)
	}
	if got := s.coloManager.GetSelectedDataCenters(); s.coloManager.GetFilterMode() != "all" || len(got) != 1 || got[0] != "NRT" {
		t.Fatalf("expected mode=all and [NRT], got mode=%s selected=%v", s.coloManager.GetFilterMode(), got)
	}

	// Clearing selection with non-nil empty slice must empty selectedDCs and stay in "all".
	if err := s.SetDataCenterFilter("all", []string{}); err != nil {
		t.Fatalf("SetDataCenterFilter all([]) failed: %v", err)
	}
	if got := s.coloManager.GetSelectedDataCenters(); s.coloManager.GetFilterMode() != "all" || len(got) != 0 {
		t.Fatalf("expected cleared selection, got mode=%s selected=%v", s.coloManager.GetFilterMode(), got)
	}
}
