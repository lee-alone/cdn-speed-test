package ui

import (
	"image"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cloudflare-speedtest/internal/app"
	"cloudflare-speedtest/internal/ui/views"
	"cloudflare-speedtest/internal/yamlconfig"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

func TestShellThemeToggleAndAllTabsDoubleClicks(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "url.txt"), []byte("https://speed.example.com/100mb\n"), 0600)
	_ = os.WriteFile(filepath.Join(dir, "colo.txt"), []byte("Tokyo,Asia-(NRT)\nHong Kong,Asia-(HKG)\n"), 0600)
	_ = os.WriteFile(filepath.Join(dir, "ips-v4.txt"), []byte("104.18.32.0/24\n"), 0600)

	cfg := yamlconfig.DefaultConfig()
	cfg.UI.Theme = "light"
	cfgPath := filepath.Join(dir, "config.yaml")
	svc := app.New(cfg, dir, cfgPath)

	sh, unsub := newShell(svc, nil)
	defer unsub()

	var router input.Router
	var ops op.Ops

	render := func(now time.Time) {
		ops.Reset()
		gtx := layout.Context{
			Ops:         &ops,
			Source:      router.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(1260, 820)),
			Now:         now,
		}
		sh.layout(gtx)
		router.Frame(&ops)
	}

	now := time.Now()
	var elapsed time.Duration
	render(now)

	clickAt := func(x, y float32) {
		now = now.Add(20 * time.Millisecond)
		elapsed += 20 * time.Millisecond
		router.Queue(pointer.Event{
			Kind:     pointer.Press,
			Source:   pointer.Mouse,
			Buttons:  pointer.ButtonPrimary,
			Position: f32.Pt(x, y),
			Time:     elapsed,
		})
		render(now)
		now = now.Add(20 * time.Millisecond)
		elapsed += 20 * time.Millisecond
		router.Queue(pointer.Event{
			Kind:     pointer.Release,
			Source:   pointer.Mouse,
			Buttons:  pointer.ButtonPrimary,
			Position: f32.Pt(x, y),
			Time:     elapsed,
		})
		render(now)
		now = now.Add(20 * time.Millisecond)
		elapsed += 20 * time.Millisecond
		render(now)
		waitForShellActions(t, sh)
	}

	// Verify sidebar bottom theme toggle is anchored near bottom (y~790) and switches light -> dark -> light -> dark.
	clickAt(80, 792)
	if sh.theme.Mode != "dark" || !sh.theme.Colors.IsDark {
		t.Fatalf("expected dark theme after clicking bottom-left toggle, got mode=%s isDark=%v", sh.theme.Mode, sh.theme.Colors.IsDark)
	}
	if got := svc.GetConfig().UI.Theme; got != "dark" {
		t.Fatalf("expected persisted config UI.Theme=dark, got %s", got)
	}

	clickAt(80, 792)
	if sh.theme.Mode != "light" || sh.theme.Colors.IsDark {
		t.Fatalf("expected light theme after 2nd click, got mode=%s isDark=%v", sh.theme.Mode, sh.theme.Colors.IsDark)
	}

	clickAt(80, 792)
	if sh.theme.Mode != "dark" {
		t.Fatalf("expected dark theme after 3rd click, got mode=%s", sh.theme.Mode)
	}

	// Switch through every tab twice to verify zero crashes or state corruption.
	for _, y := range []float32{80, 80, 115, 115, 150, 150, 185, 185} {
		clickAt(80, y)
		time.Sleep(15 * time.Millisecond)
		render(now)
	}

	// Verify SettingsView preserves dark mode after navigating away and back.
	if views.TabID(sh.tab.Load()) != views.TabSettings {
		t.Fatalf("expected TabSettings after clicking 4th nav item, got %d", sh.tab.Load())
	}
	if !sh.settings.Initialized() {
		t.Fatal("expected SettingsView initialized on render")
	}

	// Reload config from disk to verify persistence.
	reloaded, err := yamlconfig.LoadAndValidate(cfgPath)
	if err != nil {
		t.Fatalf("LoadAndValidate failed: %v", err)
	}
	if reloaded.UI.Theme != "dark" {
		t.Fatalf("expected config.yaml ui.theme=dark, got %s", reloaded.UI.Theme)
	}
}

func TestLinearFlowProtocolAndDCPicker(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "url.txt"), []byte("https://speed.example.com/100mb\n"), 0600)
	_ = os.WriteFile(filepath.Join(dir, "colo.txt"), []byte("Tokyo,Asia Pacific-(NRT)\nHong Kong,Asia Pacific-(HKG)\nLos Angeles,North America-(LAX)\n"), 0600)
	_ = os.WriteFile(filepath.Join(dir, "ips-v4.txt"), []byte("104.18.32.0/24\n"), 0600)
	_ = os.WriteFile(filepath.Join(dir, "ips-v6.txt"), []byte("2606:4700::/32\n"), 0600)

	cfg := yamlconfig.DefaultConfig()
	cfg.Test.IPType = "ipv6"
	cfgPath := filepath.Join(dir, "config.yaml")
	svc := app.New(cfg, dir, cfgPath)

	sh, unsub := newShell(svc, nil)
	defer unsub()

	var router input.Router
	var ops op.Ops
	render := func(now time.Time) {
		ops.Reset()
		gtx := layout.Context{
			Ops:         &ops,
			Source:      router.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(1260, 820)),
			Now:         now,
		}
		sh.layout(gtx)
		router.Frame(&ops)
	}

	now := time.Now()
	var elapsed time.Duration
	render(now)

	clickAt := func(x, y float32) {
		now = now.Add(20 * time.Millisecond)
		elapsed += 20 * time.Millisecond
		router.Queue(pointer.Event{
			Kind:     pointer.Press,
			Source:   pointer.Mouse,
			Buttons:  pointer.ButtonPrimary,
			Position: f32.Pt(x, y),
			Time:     elapsed,
		})
		render(now)
		now = now.Add(20 * time.Millisecond)
		elapsed += 20 * time.Millisecond
		router.Queue(pointer.Event{
			Kind:     pointer.Release,
			Source:   pointer.Mouse,
			Buttons:  pointer.ButtonPrimary,
			Position: f32.Pt(x, y),
			Time:     elapsed,
		})
		render(now)
		now = now.Add(20 * time.Millisecond)
		elapsed += 20 * time.Millisecond
		render(now)
		waitForShellActions(t, sh)
	}

	// Step 1: Click IPv4 segment inside TestFlowBar (around x=228, y=108).
	clickAt(228, 108)
	if got := svc.GetConfig().Test.IPType; got != "ipv4" {
		t.Fatalf("expected IPType=ipv4 after clicking Step 1 IPv4 toggle, got %s", got)
	}
	for range 3 {
		clickAt(282, 108)
		if got := svc.GetConfig().Test.IPType; got != "ipv6" {
			t.Fatalf("expected IPv4 -> IPv6 switch to finish, got %s", got)
		}
		clickAt(228, 108)
		if got := svc.GetConfig().Test.IPType; got != "ipv4" {
			t.Fatalf("expected IPv6 -> IPv4 switch to finish, got %s", got)
		}
	}

	// Switch through all tabs after switching to IPv4 to ensure Census/ManualVerify/Settings render cleanly.
	for _, y := range []float32{115, 150, 185, 80} {
		clickAt(80, y)
		time.Sleep(25 * time.Millisecond)
		render(now)
	}

	// Step 2: Open DCPickerModal via host service and render at both default and min window size.
	sh.OpenDCPicker()
	time.Sleep(40 * time.Millisecond)
	render(now.Add(50 * time.Millisecond))
	if !sh.dcPickerModal.Visible {
		t.Fatal("expected dcPickerModal to be visible after OpenDCPicker")
	}

	// Render at minimum window size (960x620) to verify zero layout panics or negative constraints.
	ops.Reset()
	gtxMin := layout.Context{
		Ops:         &ops,
		Source:      router.Source(),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(960, 620)),
		Now:         now.Add(60 * time.Millisecond),
	}
	sh.layout(gtxMin)
	router.Frame(&ops)
}

func waitForShellActions(t *testing.T, sh *Shell) {
	t.Helper()
	done := false
	sh.RunAsync(func() error { return nil }, func(error) { done = true })
	deadline := time.Now().Add(2 * time.Second)
	for !done && time.Now().Before(deadline) {
		sh.actions.apply()
		time.Sleep(time.Millisecond)
	}
	if !done {
		t.Fatal("timed out waiting for UI action completions")
	}
}

func TestProtocolClickCanRenderAndNavigateWhileServiceIsBlocked(t *testing.T) {
	dir := t.TempDir()
	for name, contents := range map[string]string{
		"url.txt":    "https://speed.example.com/100mb\n",
		"colo.txt":   "Tokyo,Asia Pacific-(NRT)\n",
		"ips-v4.txt": "104.18.32.0/24\n",
		"ips-v6.txt": "2606:4700::/32\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cfg := yamlconfig.DefaultConfig()
	cfg.Test.IPType = "ipv6"
	svc := app.New(cfg, dir, filepath.Join(dir, "config.yaml"))
	sh, cleanup := newShell(svc, nil)
	defer cleanup()
	started, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	unsub := svc.Subscribe(func() {
		close(started)
		<-release // Simulate slow work in the profile change notification path.
	})
	defer unsub()

	var router input.Router
	var ops op.Ops
	render := func() {
		ops.Reset()
		sh.layout(layout.Context{
			Ops: &ops, Source: router.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(1260, 820)), Now: time.Now(),
		})
		router.Frame(&ops)
	}
	frameDone := make(chan struct{})
	go func() {
		render()
		for i, kind := range []pointer.Kind{pointer.Press, pointer.Release} {
			router.Queue(pointer.Event{
				Kind: kind, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary,
				Position: f32.Pt(228, 108), Time: time.Duration(i+1) * 20 * time.Millisecond,
			})
			render()
		}
		render()
		sh.NavigateTo(views.TabSettings)
		render()
		sh.NavigateTo(views.TabWorkbench)
		render()
		close(frameDone)
	}()
	select {
	case <-frameDone:
	case <-time.After(2 * time.Second):
		t.Fatal("profile click or tab navigation blocked the UI frame")
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("profile click did not start the background change")
	}
	if got := views.TabID(sh.tab.Load()); got != views.TabWorkbench {
		t.Fatalf("navigation did not finish while service was blocked: %v", got)
	}
}
