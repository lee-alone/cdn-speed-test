package main

import (
	"cloudflare-speedtest/internal/app"
	"cloudflare-speedtest/internal/ui"
	"cloudflare-speedtest/internal/yamlconfig"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"time"

	gioapp "gioui.org/app"
)

// Version is set at build time via ldflags.
var Version = "dev"

func main() {
	exePath, err := os.Executable()
	if err != nil {
		log.Fatalf("Failed to get executable path: %v", err)
	}
	exeDir := filepath.Dir(exePath)

	configPath := filepath.Join(exeDir, "config.yaml")
	cfg, err := yamlconfig.LoadAndValidate(configPath)
	if err != nil {
		log.Fatalf("Failed to load config: %v", err)
	}

	svc := app.New(cfg, exeDir, configPath)

	go func() {
		defer func() {
			if r := recover(); r != nil {
				writeCrashLog(exeDir, r)
				os.Exit(1)
			}
		}()
		if err := ui.Run(svc); err != nil {
			writeCrashLog(exeDir, err)
			log.Fatalf("UI error: %v", err)
		}
		os.Exit(0)
	}()

	gioapp.Main()
}

func writeCrashLog(exeDir string, cause any) {
	cacheDir := filepath.Join(exeDir, "cache")
	_ = os.MkdirAll(cacheDir, 0755)
	msg := fmt.Sprintf("[%s] panic/error: %v\n%s\n", time.Now().Format(time.RFC3339), cause, debug.Stack())
	_ = os.WriteFile(filepath.Join(cacheDir, "last-crash.log"), []byte(msg), 0644)
}
