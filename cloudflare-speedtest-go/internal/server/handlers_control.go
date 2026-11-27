package server

import (
	"cloudflare-speedtest/internal/downloader"
	"context"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"time"
)

// startTest starts the 3-step ping selection workflow
func (s *Server) startTest(w http.ResponseWriter, r *http.Request) {
	s.testMu.Lock()
	if s.testing {
		s.testMu.Unlock()
		s.writeError(w, http.StatusBadRequest, "test already running")
		return
	}
	if s.coloManager.GetFilterMode() == "selected" && len(s.coloManager.GetSelectedDataCenters()) == 0 {
		s.testMu.Unlock()
		s.writeError(w, http.StatusBadRequest, "请至少选择一个数据中心")
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.testing = true
	s.testCancel = cancel
	s.testMu.Unlock()

	s.resultManager.Clear()
	s.metrics.Reset()
	s.metrics.RecordTestStart()

	go s.runPingWorkflow(ctx)

	s.writeJSON(w, http.StatusOK, map[string]string{"message": "ping workflow started"})
}

// startDownloadTest runs download speed tests on screened/selected IPs after ping completes
func (s *Server) startDownloadTest(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IPs []string `json:"ips"`
	}
	if r.Body != nil {
		_ = s.readJSON(r, &req)
	}

	targetIPs := req.IPs
	if len(targetIPs) == 0 {
		targetIPs = s.resultManager.GetPingCompletedIPs()
	}
	if len(targetIPs) == 0 {
		s.writeError(w, http.StatusBadRequest, "no screened IPs available for download test")
		return
	}

	s.testMu.Lock()
	if s.testing {
		s.testMu.Unlock()
		s.writeError(w, http.StatusBadRequest, "test already running")
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.testing = true
	s.testCancel = cancel
	s.testMu.Unlock()

	go s.runSelectedSpeedTest(ctx, targetIPs)

	s.writeJSON(w, http.StatusOK, map[string]any{
		"message": "download speed test started",
		"count":   len(targetIPs),
	})
}

// stopTest stops the running test immediately via context cancellation
func (s *Server) stopTest(w http.ResponseWriter, r *http.Request) {
	s.testMu.Lock()
	// Keep the session busy until its workers have observed cancellation.
	if s.testCancel != nil {
		s.testCancel()
		s.testCancel = nil
	}
	s.testMu.Unlock()

	stats := s.resultManager.GetStats()
	s.resultManager.SetPhase("stopped", "测试已停止", stats.PingCompleted, stats.PhaseCurrent, stats.PhaseTotal)

	s.writeJSON(w, http.StatusOK, map[string]string{"message": "test stopped"})
}

// getStatus returns the current server status
func (s *Server) getStatus(w http.ResponseWriter, r *http.Request) {
	s.testMu.RLock()
	testing := s.testing
	s.testMu.RUnlock()

	// Check for missing data files
	files := downloader.GetFilesFromConfig(s.config.GetAllDownloadURLs())
	var missingFiles []string

	for _, file := range files {
		filePath := filepath.Join(s.dataDir, file.Name)
		if !downloader.FileExists(filePath) {
			missingFiles = append(missingFiles, file.Name)
		}
	}

	stats := s.resultManager.GetStats()

	s.writeJSON(w, http.StatusOK, map[string]any{
		"testing":        testing,
		"timestamp":      time.Now(),
		"missing_files":  missingFiles,
		"phase":          stats.Phase,
		"phase_message":  stats.PhaseMessage,
		"ping_completed": stats.PingCompleted,
		"phase_current":  stats.PhaseCurrent,
		"phase_total":    stats.PhaseTotal,
	})
}

// updateData attempts to download and update all configured data files;
// if a file fails to download, its existing local file is preserved and reported
func (s *Server) updateData(w http.ResponseWriter, r *http.Request) {
	type failedItem struct {
		Name         string `json:"name"`
		Error        string `json:"error"`
		KeptExisting bool   `json:"kept_existing"`
	}

	if r.Body != nil {
		_, _ = io.ReadAll(r.Body)
	}

	files := downloader.GetFilesFromConfig(s.config.GetAllDownloadURLs())
	if len(files) == 0 {
		s.writeError(w, http.StatusBadRequest, "no download URLs configured")
		return
	}

	results := s.downloader.DownloadFilesDetailed(files, s.dataDir)

	updated := make([]string, 0, len(results))
	failed := make([]failedItem, 0)

	for _, res := range results {
		if res == nil {
			continue
		}
		if res.Success {
			updated = append(updated, res.FileInfo.Name)
		} else {
			failed = append(failed, failedItem{
				Name:         res.FileInfo.Name,
				Error:        res.ErrorMessage,
				KeptExisting: res.KeptExisting,
			})
		}
	}

	// Reload in-memory URL and datacenter managers if updated
	for _, name := range updated {
		switch name {
		case "colo.txt":
			_ = s.coloManager.LoadColos()
		case "url.txt":
			_ = s.urlManager.LoadURLs()
		}
	}

	message := fmt.Sprintf("全部 %d 个数据文件更新成功", len(updated))
	if len(failed) > 0 && len(updated) > 0 {
		message = fmt.Sprintf("部分更新完成：%d 个成功，%d 个下载失败（已保留原有文件）", len(updated), len(failed))
	} else if len(failed) > 0 && len(updated) == 0 {
		message = fmt.Sprintf("数据更新失败：%d 个文件下载失败（已保留原有文件）", len(failed))
	}

	s.writeJSON(w, http.StatusOK, map[string]any{
		"message": message,
		"total":   len(files),
		"updated": updated,
		"failed":  failed,
		"success": len(failed) == 0,
	})
}
