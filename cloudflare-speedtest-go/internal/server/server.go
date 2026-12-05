package server

import (
	"cloudflare-speedtest/internal/colomanager"
	"cloudflare-speedtest/internal/downloader"
	"cloudflare-speedtest/internal/errorhandler"
	"cloudflare-speedtest/internal/metrics"
	"cloudflare-speedtest/internal/resultmanager"
	"cloudflare-speedtest/internal/tester"
	"cloudflare-speedtest/internal/urlmanager"
	"cloudflare-speedtest/internal/yamlconfig"
	"context"
	"fmt"
	"io/fs"
	"net/http"
	"path/filepath"
	"sync"
)

// Server represents the web server
type Server struct {
	mux           *http.ServeMux
	config        *yamlconfig.Config
	resultManager *resultmanager.ResultManager
	errorHandler  *errorhandler.ErrorHandler
	metrics       *metrics.Metrics
	mu            sync.RWMutex
	testing       bool
	testCancel    context.CancelFunc
	testMu        sync.RWMutex
	downloader    *downloader.Downloader
	urlManager    *urlmanager.URLManager
	coloManager   *colomanager.ColoManager
	ipReader      *tester.IPReader
	dataDir       string
	configPath    string
	staticFS      fs.FS
	probeColoFunc func(ctx context.Context, ip string, useTLS bool, timeoutSec int) (string, float64, error)
}

// New creates a new server instance
func New(cfg *yamlconfig.Config, dataDir string, configPath string, staticFS fs.FS) *Server {
	// Serve the built frontend from the embedded filesystem.
	assets, err := fs.Sub(staticFS, "static")
	if err != nil {
		panic(fmt.Sprintf("Failed to open embedded static dir: %v", err))
	}

	coloManager := colomanager.New(dataDir)

	// Create enhanced downloader with cache
	downloader := downloader.New()
	cacheDir := filepath.Join(dataDir, "cache")
	if err := downloader.SetCacheDir(cacheDir); err != nil {
		fmt.Printf("Warning: Failed to set cache directory: %v\n", err)
	}

	s := &Server{
		mux:           http.NewServeMux(),
		config:        cfg,
		resultManager: resultmanager.New(1000),
		errorHandler:  errorhandler.New(),
		metrics:       metrics.New(),
		downloader:    downloader,
		urlManager:    urlmanager.New(dataDir),
		coloManager:   coloManager,
		ipReader:      tester.NewIPReader(dataDir),
		dataDir:       dataDir,
		configPath:    configPath,
		staticFS:      assets,
	}

	s.setupRoutes()
	return s
}

// setupRoutes sets up all HTTP routes
func (s *Server) setupRoutes() {
	// API routes
	s.mux.HandleFunc("GET /api/config", s.getConfig)
	s.mux.HandleFunc("POST /api/config", s.updateConfig)
	s.mux.HandleFunc("POST /api/config/save", s.saveConfig)
	s.mux.HandleFunc("POST /api/config/validate", s.validateConfig)
	s.mux.HandleFunc("GET /api/datacenters", s.getDataCenters)
	s.mux.HandleFunc("POST /api/datacenters/filter", s.setDataCenterFilter)
	s.mux.HandleFunc("GET /api/census", s.getPrefixCensus)
	s.mux.HandleFunc("POST /api/census/start", s.startPrefixCensus)
	s.mux.HandleFunc("DELETE /api/census", s.clearPrefixCensus)
	s.mux.HandleFunc("GET /api/manual-ips", s.getManualIPs)
	s.mux.HandleFunc("POST /api/manual-ips/verify", s.verifyManualIPs)
	s.mux.HandleFunc("DELETE /api/manual-ips", s.deleteManualIP)
	s.mux.HandleFunc("GET /api/results", s.getResults)
	s.mux.HandleFunc("GET /api/results/sorted", s.getSortedResults)
	s.mux.HandleFunc("GET /api/results/qualified", s.getQualifiedResults)
	s.mux.HandleFunc("GET /api/results/export/{format}", s.exportResults)
	s.mux.HandleFunc("GET /api/stats", s.getStats)
	s.mux.HandleFunc("GET /api/metrics", s.getMetrics)
	s.mux.HandleFunc("GET /api/metrics/performance", s.getPerformanceStats)
	s.mux.HandleFunc("GET /api/metrics/speed/smoothed", s.getSmoothedSpeed)
	s.mux.HandleFunc("GET /api/metrics/speed/samples", s.getSpeedSamples)
	s.mux.HandleFunc("GET /api/errors/stats", s.getErrorStats)
	s.mux.HandleFunc("POST /api/start", s.startTest)
	s.mux.HandleFunc("POST /api/speedtest/download", s.startDownloadTest)
	s.mux.HandleFunc("POST /api/stop", s.stopTest)
	s.mux.HandleFunc("DELETE /api/results", s.clearResults)
	s.mux.HandleFunc("POST /api/update", s.updateData)
	s.mux.HandleFunc("GET /api/status", s.getStatus)

	// HTML routes
	s.mux.HandleFunc("GET /", s.indexHandler)

	// Built frontend assets (hashed file names under assets/).
	s.mux.Handle("GET /assets/", http.StripPrefix("/", http.FileServer(http.FS(s.staticFS))))
}

// indexHandler serves the main HTML page, or a build hint when the frontend is missing.
func (s *Server) indexHandler(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}

	data, err := fs.ReadFile(s.staticFS, "index.html")
	if err != nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
		fmt.Fprint(w, frontendMissingPage)
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(data)
}

const frontendMissingPage = `<!DOCTYPE html>
<html lang="zh-CN">
<head><meta charset="UTF-8"><meta name="viewport" content="width=device-width, initial-scale=1.0"><title>前端未构建</title>
<style>body{margin:0;min-height:100vh;display:grid;place-items:center;background:#eef3f5;color:#142231;font-family:system-ui,"Segoe UI","PingFang SC","Microsoft YaHei",sans-serif}
main{max-width:520px;padding:32px;background:#fff;border:1px solid #dfe7ec;border-radius:18px}
h1{margin:0 0 12px;font-size:20px}p{margin:0 0 12px;color:#5d6b79;line-height:1.6}
code{padding:2px 6px;border-radius:6px;background:#eef2f4;font-family:ui-monospace,Consolas,monospace;font-size:13px}</style>
</head>
<body><main>
<h1>前端尚未构建</h1>
<p>这个可执行文件里没有打包界面资源。请先构建前端，再重新编译：</p>
<p><code>cd web &amp;&amp; npm install &amp;&amp; npm run build</code></p>
<p>然后执行 <code>go build -o bin/cloudflare-speedtest .</code>（或 <code>make build</code>）。</p>
</main></body>
</html>
`

// IsTesting returns whether a test is running
func (s *Server) IsTesting() bool {
	s.testMu.RLock()
	defer s.testMu.RUnlock()
	return s.testing
}

// Run starts the HTTP server
func (s *Server) Run(addr string) error {
	return http.ListenAndServe(addr, s.mux)
}
