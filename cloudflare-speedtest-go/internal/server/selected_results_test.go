package server

import (
	"cloudflare-speedtest/internal/colomanager"
	"cloudflare-speedtest/internal/resultmanager"
	"cloudflare-speedtest/pkg/models"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestQualifiedExportExcludesScanDetails(t *testing.T) {
	s := &Server{resultManager: resultmanager.New(10)}
	s.resultManager.UpsertResult(&models.SpeedTestResult{IP: "delivered", Status: "Ping完成", Rank: 1})
	s.resultManager.UpsertResult(&models.SpeedTestResult{IP: "wrong-region", Status: "区域不符"})
	r := httptest.NewRequest(http.MethodGet, "/api/results/export/json?qualified=true", nil)
	r.SetPathValue("format", "json")
	w := httptest.NewRecorder()
	s.exportResults(w, r)
	var got struct {
		Results []models.SpeedTestResult `json:"results"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if w.Code != http.StatusOK || len(got.Results) != 1 || got.Results[0].IP != "delivered" {
		t.Fatalf("wrong export: %s", w.Body.String())
	}
}

func TestStopKeepsSessionBusyUntilWorkersFinish(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &Server{testing: true, testCancel: cancel, resultManager: resultmanager.New(10)}
	s.stopTest(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/test/stop", nil))
	if ctx.Err() == nil || !s.testing {
		t.Fatal("stop must cancel while keeping workers' session busy")
	}
	w := httptest.NewRecorder()
	s.startTest(w, httptest.NewRequest(http.MethodPost, "/api/test/start", nil))
	if w.Code != http.StatusBadRequest {
		t.Fatal("new session started over exiting workers")
	}
	s.finishTestSession()
	if s.testing {
		t.Fatal("session not released after workers finished")
	}
}

func TestSelectedModeRejectsEmptySelection(t *testing.T) {
	s := &Server{coloManager: colomanager.New(t.TempDir())}
	w := httptest.NewRecorder()
	s.setDataCenterFilter(w, httptest.NewRequest(http.MethodPost, "/api/datacenters/filter", strings.NewReader(`{"mode":"selected","selected":[]}`)))
	if w.Code != http.StatusBadRequest || s.coloManager.GetFilterMode() != "all" {
		t.Fatalf("invalid selection accepted: %s", w.Body.String())
	}
}
