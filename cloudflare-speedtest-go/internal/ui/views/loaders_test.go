package views

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"cloudflare-speedtest/internal/app"
	"cloudflare-speedtest/internal/yamlconfig"
)

// Unused Host methods deliberately remain nil: loaders must only access the
// service in workers and post all view changes to the UI queue.
type loaderHost struct {
	Host
	svc    *app.Service
	queue  chan func()
	errors []string
}

func (h *loaderHost) Service() *app.Service { return h.svc }
func (h *loaderHost) PostUI(fn func())      { h.queue <- fn }
func (h *loaderHost) ShowToast(msg string, isError bool) {
	if isError {
		h.errors = append(h.errors, msg)
	}
}

func newLoaderHost(t *testing.T) *loaderHost {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"url.txt":    "https://speed.example.com/100mb\n",
		"colo.txt":   "Tokyo,Asia-(NRT)\nHong Kong,Asia-(HKG)\n",
		"ips-v4.txt": "104.18.32.0/24\n",
		"ips-v6.txt": "2606:4700:1::/48\n",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "cache"), 0700); err != nil {
		t.Fatal(err)
	}
	rows := []app.ManualIPRecord{
		{IP: "104.18.32.10", IPType: "ipv4", Domain: "speed.example.com", Colo: "HKG", UseTLS: false},
		{IP: "2606:4700:1::10", IPType: "ipv6", Domain: "speed.example.com", Colo: "NRT", UseTLS: false},
		{IP: "104.18.32.20", IPType: "ipv4", Domain: "speed.example.com", Colo: "NRT", UseTLS: true},
	}
	data, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cache", "manual-colo-ips.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	cfg := yamlconfig.DefaultConfig()
	cfg.Test.IPType = "ipv4"
	cfg.Test.UseTLS = false
	cfg.Download.SpeedTestURLMode = yamlconfig.SpeedTestURLModeUpstream
	svc := app.New(cfg, dir, filepath.Join(dir, "config.yaml"))
	// Warm the service caches so the test controls all subsequent version changes.
	if _, _, _, err := svc.GetDataCenters(); err != nil {
		t.Fatal(err)
	}
	return &loaderHost{svc: svc, queue: make(chan func(), 16)}
}

func TestManualLoadCapturesFilterAndRejectsOldProtocol(t *testing.T) {
	h := newLoaderHost(t)
	v := NewManualVerifyView()
	v.Refresh(h)
	old := receiveUI(t, h.queue)
	if v.savedList != nil {
		t.Fatal("background load changed view")
	}
	if err := h.svc.SetTestProfile("ipv6", "tcp", false); err != nil {
		t.Fatal(err)
	}
	v.EnsureLoaded(h)
	old()
	if v.savedList != nil {
		t.Fatal("stale IPv4 response was applied")
	}
	receiveUI(t, h.queue)()
	if v.savedList == nil || v.savedList.IPType != "ipv6" || len(v.savedList.Records) != 1 || v.savedList.Records[0].IPType != "ipv6" {
		t.Fatalf("IPv6 filtering failed: %+v", v.savedList)
	}
	v.filterByIPType.Value = false
	v.EnsureLoaded(h)
	receiveUI(t, h.queue)()
	if len(v.savedList.Records) != 2 {
		t.Fatalf("all-IP filter returned %d records", len(v.savedList.Records))
	}
	if err := h.svc.SetTestProfile("ipv4", "tcp", true); err != nil {
		t.Fatal(err)
	}
	v.filterByIPType.Value = true
	v.EnsureLoaded(h)
	receiveUI(t, h.queue)()
	if len(v.savedList.Records) != 1 || !v.savedList.UseTLS || v.savedList.Records[0].IP != "104.18.32.20" {
		t.Fatalf("TLS scope lost: %+v", v.savedList)
	}
	if len(h.errors) != 0 {
		t.Fatalf("load errors: %v", h.errors)
	}
}

func TestPickerAndExportRejectStaleProfile(t *testing.T) {
	h := newLoaderHost(t)
	m := NewDCPickerModal()
	m.refresh(h)
	oldPicker := receiveUI(t, h.queue)
	v := NewCensusView()
	v.selectedCode = "HKG"
	v.loadColoExport(h, "HKG")
	oldExport := receiveUI(t, h.queue)
	if err := h.svc.SetTestProfile("ipv6", "tcp", false); err != nil {
		t.Fatal(err)
	}
	m.ensureLoaded(h)
	v.loadColoExport(h, "HKG")
	oldPicker()
	oldExport()
	if m.loaded || v.exportData != nil {
		t.Fatal("old profile data reached picker/export")
	}
	for range 2 {
		receiveUI(t, h.queue)()
	}
	if !m.loaded || m.lastIPType != "ipv6" {
		t.Fatal("picker did not load latest profile")
	}
	if v.exportData == nil || v.exportData.IPType != "ipv6" {
		t.Fatalf("export did not load latest profile: %+v", v.exportData)
	}
	for _, opt := range m.options {
		if opt.Code == "HKG" && opt.ManualCount != 0 {
			t.Fatal("picker retained IPv4 counts")
		}
	}
}
