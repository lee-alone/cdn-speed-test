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
	"embed"
	"fmt"
	"html/template"
	"net/http"
	"path/filepath"
	"strings"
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
	staticFS      embed.FS
	templates     *template.Template
	probeColoFunc func(ctx context.Context, ip string, useTLS bool, timeoutSec int) (string, float64, error)
}

// New creates a new server instance
func New(cfg *yamlconfig.Config, dataDir string, configPath string, staticFS embed.FS) *Server {
	// Load HTML templates from embedded filesystem
	tmpl, err := loadTemplatesFromEmbed(staticFS)
	if err != nil {
		fmt.Printf("Error loading templates from embed: %v\n", err)
		panic(fmt.Sprintf("Failed to load templates: %v", err))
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
		staticFS:      staticFS,
		templates:     tmpl,
	}

	s.setupRoutes()
	return s
}

// loadTemplatesFromEmbed loads HTML templates from embedded filesystem
func loadTemplatesFromEmbed(staticFS embed.FS) (*template.Template, error) {
	tmpl := template.New("")

	entries, err := staticFS.ReadDir("static")
	if err != nil {
		fmt.Printf("Error reading static dir: %v\n", err)
		return nil, err
	}

	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".html") {
			filePath := "static/" + entry.Name()
			data, err := staticFS.ReadFile(filePath)
			if err != nil {
				fmt.Printf("Error reading file %s: %v\n", filePath, err)
				return nil, err
			}

			_, err = tmpl.New(entry.Name()).Parse(string(data))
			if err != nil {
				fmt.Printf("Error parsing template %s: %v\n", entry.Name(), err)
				return nil, err
			}
		}
	}

	return tmpl, nil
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
	s.mux.HandleFunc("GET /api/census/export", s.exportPrefixCensusByColo)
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

	// Static file routes for split frontend
	s.mux.HandleFunc("GET /styles.css", s.staticFileHandler)
	s.mux.HandleFunc("GET /api.js", s.staticFileHandler)
	s.mux.HandleFunc("GET /ui.js", s.staticFileHandler)
	s.mux.HandleFunc("GET /colo_export.js", s.staticFileHandler)
	s.mux.HandleFunc("GET /manual_verify.js", s.staticFileHandler)
	s.mux.HandleFunc("GET /app.js", s.staticFileHandler)
}

// staticFileHandler serves individual static files from embedded FS
func (s *Server) staticFileHandler(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	if path == "/" {
		s.indexHandler(w, r)
		return
	}

	// Remove leading slash and prepend static/
	filePath := "static" + path

	data, err := s.staticFS.ReadFile(filePath)
	if err != nil {
		http.NotFound(w, r)
		return
	}

	// Set content type based on extension
	if strings.HasSuffix(path, ".css") {
		w.Header().Set("Content-Type", "text/css")
	} else if strings.HasSuffix(path, ".js") {
		w.Header().Set("Content-Type", "application/javascript")
	}

	w.Write(data)
}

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
