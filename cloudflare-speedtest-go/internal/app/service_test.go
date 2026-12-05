package app

import (
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"cloudflare-speedtest/internal/yamlconfig"
)

func TestSetTestProfileWithSnapshotSubscriberDoesNotDeadlock(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "url.txt"), []byte("https://speed.example.com/100mb\n"), 0600)
	_ = os.WriteFile(filepath.Join(dir, "colo.txt"), []byte("Tokyo,Asia-(NRT)\n"), 0600)
	_ = os.WriteFile(filepath.Join(dir, "ips-v4.txt"), []byte("104.18.32.0/24\n"), 0600)
	_ = os.WriteFile(filepath.Join(dir, "ips-v6.txt"), []byte("2606:4700::/32\n"), 0600)

	cfg := yamlconfig.DefaultConfig()
	cfg.Test.IPType = "ipv6"
	cfgPath := filepath.Join(dir, "config.yaml")
	svc := New(cfg, dir, cfgPath)

	var latestSnap StateSnapshot
	unsub := svc.Subscribe(func() {
		latestSnap = svc.GetSnapshot()
	})
	defer unsub()

	done := make(chan error, 1)
	go func() {
		done <- svc.SetTestProfile("ipv4", "tcp", true)
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("SetTestProfile failed: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("SetTestProfile deadlocked while notifying subscriber")
	}

	if got := svc.GetConfig().Test.IPType; got != "ipv4" {
		t.Fatalf("expected IPType=ipv4, got %s", got)
	}
	if latestSnap.Timestamp.IsZero() {
		t.Fatal("expected subscriber snapshot to be updated")
	}
	reloaded, err := yamlconfig.LoadAndValidate(cfgPath)
	if err != nil {
		t.Fatalf("LoadAndValidate failed: %v", err)
	}
	if reloaded.Test.IPType != "ipv4" {
		t.Fatalf("expected persisted config ip_type=ipv4, got %s", reloaded.Test.IPType)
	}
}

func TestConfigReadsStayResponsiveWhileCacheIsBusy(t *testing.T) {
	svc := New(yamlconfig.DefaultConfig(), t.TempDir(), "")
	mc := svc.memCache()
	mc.mu.Lock()
	defer mc.mu.Unlock()
	cfg := svc.GetConfig()
	cfg.Test.IPType = "ipv6"
	updated := make(chan error, 1)
	go func() { updated <- svc.UpdateConfig(cfg) }()
	read := make(chan string, 1)
	go func() {
		for {
			if got := svc.GetConfig().Test.IPType; got == "ipv6" {
				read <- got
				return
			}
			runtime.Gosched()
		}
	}()
	select {
	case <-read:
	case <-time.After(2 * time.Second):
		t.Fatal("GetConfig blocked behind cache invalidation")
	}
	// Allow UpdateConfig to finish after this test releases the cache lock.
	t.Cleanup(func() {
		if err := <-updated; err != nil {
			t.Error(err)
		}
	})
}

func TestProfileChangesConcurrentWithViewQueries(t *testing.T) {
	dir := t.TempDir()
	for name, data := range map[string]string{
		"url.txt":    "https://speed.example.com/100mb\n",
		"colo.txt":   "Tokyo,Asia-(NRT)\n",
		"ips-v4.txt": "104.18.32.0/24\n",
		"ips-v6.txt": "2606:4700::/32\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	svc := New(yamlconfig.DefaultConfig(), dir, "")
	var wg sync.WaitGroup
	for _, query := range []func(){
		func() { _, _ = svc.GetPrefixCensus("", nil) },
		func() { _, _ = svc.GetManualIPs("", nil) },
		func() { _, _ = svc.GetColoExportData("NRT", "", nil) },
		func() { _, _ = svc.EstimateDeepCensus(DeepCensusOptions{AllowAll: true}) },
	} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 20 {
				query()
			}
		}()
	}
	for i := range 20 {
		ipType := "ipv4"
		if i%2 == 0 {
			ipType = "ipv6"
		}
		if err := svc.SetTestProfile(ipType, "icmp", i%3 == 0); err != nil {
			t.Error(err)
		}
	}
	wg.Wait()
}
