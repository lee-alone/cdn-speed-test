package main

import (
	"cloudflare-speedtest/internal/server"
	"cloudflare-speedtest/internal/yamlconfig"
	"embed"
	"fmt"
	"log"
	"os"
	"path/filepath"
)

// static 是前端构建产物目录（由 web/ 下的 `npm run build` 或 `make web` 生成）。
// 使用 all: 前缀以便目录里只有占位文件时也能编译；未构建前端时启动会提示先构建。
//go:embed all:static
var staticFS embed.FS

func main() {
	// Get the directory of the running binary
	exePath, err := os.Executable()
	if err != nil {
		log.Fatalf("Failed to get executable path: %v", err)
	}
	exeDir := filepath.Dir(exePath)

	// Load or create configuration
	configPath := filepath.Join(exeDir, "config.yaml")
	cfg, err := yamlconfig.LoadAndValidate(configPath)
	if err != nil {
		log.Fatalf("Failed to load config: %v", err)
	}

	fmt.Printf("Configuration loaded from: %s\n", configPath)

	// Create and start server
	srv := server.New(cfg, exeDir, configPath, staticFS)

	fmt.Printf("Starting Cloudflare Speed Test server...\n")
	fmt.Printf("Data directory: %s\n", exeDir)
	fmt.Println("Open http://localhost:8080 in your browser")

	if err := srv.Run(":8080"); err != nil {
		log.Fatalf("Server error: %v", err)
	}
}
