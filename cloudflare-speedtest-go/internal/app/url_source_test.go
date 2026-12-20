package app

import (
	"cloudflare-speedtest/internal/yamlconfig"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestResolveTargetDomainPresetVsUpstream(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "colo.txt"), []byte("Amsterdam,Europe-(AMS)\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "url.txt"), []byte("cloudflaremirrors.com/oracle/test.iso\n"), 0600); err != nil {
		t.Fatal(err)
	}

	cfg := yamlconfig.DefaultConfig()
	svc := New(cfg, dir, "")

	domain, path, err := svc.resolveTargetDomain()
	if err != nil {
		t.Fatalf("preset resolveTargetDomain failed: %v", err)
	}
	if domain != "speed.cloudflare.com" || path != "__down?bytes=100000000" {
		t.Fatalf("unexpected preset target: domain=%q path=%q", domain, path)
	}

	cfg.Download.SpeedTestURLMode = yamlconfig.SpeedTestURLModeUpstream
	if err := svc.UpdateConfig(*cfg); err != nil {
		t.Fatal(err)
	}
	domain, path, err = svc.resolveTargetDomain()
	if err != nil {
		t.Fatalf("upstream resolveTargetDomain failed: %v", err)
	}
	if domain != "cloudflaremirrors.com" || path != "oracle/test.iso" {
		t.Fatalf("unexpected upstream target: domain=%q path=%q", domain, path)
	}
}

func TestUpdateDataRespectsSpeedTestURLMode(t *testing.T) {
	var urlHits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/url":
			urlHits.Add(1)
			_, _ = w.Write([]byte("upstream.example.com/file.bin\n"))
		case "/colo":
			_, _ = w.Write([]byte("Tokyo,Asia-(NRT)\n"))
		default:
			_, _ = w.Write([]byte("104.16.0.0/24\n"))
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	original := "keep-local.example.com/local.bin\n"
	if err := os.WriteFile(filepath.Join(dir, "url.txt"), []byte(original), 0600); err != nil {
		t.Fatal(err)
	}

	cfg := yamlconfig.DefaultConfig()
	cfg.Download.SpeedTestURLMode = yamlconfig.SpeedTestURLModePreset
	cfg.Download.URLs = map[string]string{
		"colo.txt":   srv.URL + "/colo",
		"ips-v4.txt": srv.URL + "/v4",
		"url.txt":    srv.URL + "/url",
	}
	svc := New(cfg, dir, "")

	res, err := svc.UpdateData()
	if err != nil {
		t.Fatalf("UpdateData preset failed: %v", err)
	}
	if urlHits.Load() != 0 {
		t.Fatalf("expected url.txt not to be downloaded in preset mode, got %d hits", urlHits.Load())
	}
	if !strings.Contains(res.Message, "已跳过 url.txt") {
		t.Fatalf("expected skip notice in message, got %q", res.Message)
	}
	got, _ := os.ReadFile(filepath.Join(dir, "url.txt"))
	if string(got) != original {
		t.Fatalf("preset mode overwrote url.txt: %q", string(got))
	}

	// Switch to upstream mode: url.txt must be downloaded and updated.
	cfg.Download.SpeedTestURLMode = yamlconfig.SpeedTestURLModeUpstream
	if err := svc.UpdateConfig(*cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpdateData(); err != nil {
		t.Fatalf("UpdateData upstream failed: %v", err)
	}
	if urlHits.Load() != 1 {
		t.Fatalf("expected 1 url.txt download in upstream mode, got %d", urlHits.Load())
	}
	got, _ = os.ReadFile(filepath.Join(dir, "url.txt"))
	if string(got) != "upstream.example.com/file.bin\n" {
		t.Fatalf("upstream mode did not update url.txt: %q", string(got))
	}
}
