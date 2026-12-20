package app

import (
	"cloudflare-speedtest/internal/colomanager"
	"cloudflare-speedtest/internal/downloader"
	"cloudflare-speedtest/internal/errorhandler"
	"cloudflare-speedtest/internal/metrics"
	"cloudflare-speedtest/internal/resultmanager"
	"cloudflare-speedtest/internal/tester"
	"cloudflare-speedtest/internal/urlmanager"
	"cloudflare-speedtest/internal/yamlconfig"
	"cloudflare-speedtest/pkg/models"
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"time"
)

// Service encapsulates all application business logic, workflows, and state
// without any coupling to HTTP or a specific GUI toolkit.
type Service struct {
	config        *yamlconfig.Config
	resultManager *resultmanager.ResultManager
	errorHandler  *errorhandler.ErrorHandler
	metrics       *metrics.Metrics
	downloader    *downloader.Downloader
	urlManager    *urlmanager.URLManager
	coloManager   *colomanager.ColoManager
	ipReader      *tester.IPReader
	dataDir       string
	configPath    string

	testMu     sync.RWMutex
	testing    bool
	testCancel context.CancelFunc

	subMu       sync.Mutex
	nextSubID   int
	subscribers map[int]func()

	cache         *memoryCache
	cacheInitOnce sync.Once

	probeColoFunc func(ctx context.Context, ip string, useTLS bool, timeoutSec int) (string, float64, error)
}

// New creates a new application Service instance.
func New(cfg *yamlconfig.Config, dataDir, configPath string) *Service {
	dl := downloader.New()
	cacheDir := filepath.Join(dataDir, "cache")
	if err := dl.SetCacheDir(cacheDir); err != nil {
		fmt.Printf("Warning: Failed to set cache directory: %v\n", err)
	}

	s := &Service{
		config:        cfg,
		resultManager: resultmanager.New(1000),
		errorHandler:  errorhandler.New(),
		metrics:       metrics.New(),
		downloader:    dl,
		urlManager:    urlmanager.New(dataDir),
		coloManager:   colomanager.New(dataDir),
		ipReader:      tester.NewIPReader(dataDir),
		dataDir:       dataDir,
		configPath:    configPath,
		subscribers:   make(map[int]func()),
		cache:         newMemoryCache(),
	}

	_ = s.coloManager.LoadColos()
	_ = s.urlManager.LoadURLs()
	if cfg != nil && (cfg.Test.DataCenterFilter == "selected" || cfg.UI.DataCenterFilter == "selected") {
		// Default mode remains "all" until user selects specific colos.
		s.coloManager.SetFilterMode("all")
	}

	return s
}

// Subscribe registers a callback invoked when application state changes.
// The returned function removes the subscription.
func (s *Service) Subscribe(fn func()) func() {
	if fn == nil {
		return func() {}
	}
	s.subMu.Lock()
	id := s.nextSubID
	s.nextSubID++
	s.subscribers[id] = fn
	s.subMu.Unlock()

	return func() {
		s.subMu.Lock()
		delete(s.subscribers, id)
		s.subMu.Unlock()
	}
}

func (s *Service) notify() {
	s.subMu.Lock()
	subs := make([]func(), 0, len(s.subscribers))
	for _, fn := range s.subscribers {
		subs = append(subs, fn)
	}
	s.subMu.Unlock()

	for _, fn := range subs {
		fn()
	}
}

// IsTesting returns whether a ping, speed test, or census task is currently active.
func (s *Service) IsTesting() bool {
	s.testMu.RLock()
	defer s.testMu.RUnlock()
	return s.testing
}

func cloneConfigValue(cfg *yamlconfig.Config) yamlconfig.Config {
	if cfg == nil {
		return *yamlconfig.DefaultConfig()
	}
	cp := *cfg
	if cfg.Download.URLs != nil {
		cp.Download.URLs = make(map[string]string, len(cfg.Download.URLs))
		for k, v := range cfg.Download.URLs {
			cp.Download.URLs[k] = v
		}
	}
	return cp
}

// GetConfig returns a deep-copied snapshot of the current configuration.
func (s *Service) GetConfig() yamlconfig.Config {
	s.testMu.RLock()
	defer s.testMu.RUnlock()
	return cloneConfigValue(s.config)
}

// UpdateConfig validates and updates the configuration in memory.
func (s *Service) UpdateConfig(cfg yamlconfig.Config) error {
	s.testMu.Lock()
	if s.testing {
		s.testMu.Unlock()
		return fmt.Errorf("请先停止当前测试再修改配置")
	}
	if err := cfg.Validate(); err != nil {
		s.testMu.Unlock()
		return fmt.Errorf("配置校验失败: %w", err)
	}
	cp := cloneConfigValue(&cfg)
	s.config = &cp
	s.testMu.Unlock()
	// Cache/disk refreshes can be slow. Never hold the configuration lock while
	// waiting for them: every UI frame needs GetConfig to remain responsive.
	mc := s.memCache()
	mc.mu.Lock()
	s.invalidateDerivedViewsLocked(mc)
	mc.mu.Unlock()
	s.bumpDataVersion()

	s.notify()
	return nil
}

// SaveConfig validates and persists the current configuration to disk.
func (s *Service) SaveConfig() error {
	s.testMu.RLock()
	hasConfig := s.config != nil
	var cfgCopy yamlconfig.Config
	if hasConfig {
		cfgCopy = cloneConfigValue(s.config)
	}
	path := s.configPath
	s.testMu.RUnlock()
	if !hasConfig {
		return fmt.Errorf("configuration is nil")
	}
	if path == "" {
		return nil
	}
	return yamlconfig.SaveWithValidation(path, &cfgCopy)
}

// UpdateAndSaveConfig validates, applies, and persists configuration atomically.
func (s *Service) UpdateAndSaveConfig(cfg yamlconfig.Config) error {
	if err := s.UpdateConfig(cfg); err != nil {
		return err
	}
	return s.SaveConfig()
}

// SetTestProfile updates the active IP stack, ping method, and TLS mode and persists to config.
func (s *Service) SetTestProfile(ipType, pingMethod string, useTLS bool) error {
	cfg := s.GetConfig()
	if ipType != "" {
		cfg.Test.IPType = ipType
	}
	if pingMethod != "" {
		cfg.Test.PingMethod = pingMethod
	}
	cfg.Test.UseTLS = useTLS
	return s.UpdateAndSaveConfig(cfg)
}

// SetTheme updates and persists the UI theme preference ("dark" or "light") without
// blocking active tests or resetting other configuration fields.
func (s *Service) SetTheme(mode string) error {
	if mode != "light" {
		mode = "dark"
	}
	s.testMu.Lock()
	if s.config == nil {
		s.config = yamlconfig.DefaultConfig()
	}
	s.config.UI.Theme = mode
	cfgCopy := cloneConfigValue(s.config)
	path := s.configPath
	s.testMu.Unlock()

	if path != "" {
		if err := yamlconfig.SaveWithValidation(path, &cfgCopy); err != nil {
			return err
		}
	}
	s.notify()
	return nil
}

// GetDataCenters returns available datacenters along with selection and census counts.
func (s *Service) GetDataCenters() ([]DataCenterOption, string, []string, error) {
	cfg := s.GetConfig()
	return s.GetDataCentersForScope(cfg.Test.IPType, &cfg.Test.UseTLS)
}

// GetDataCentersForScope keeps an asynchronous UI request on its captured scope.
func (s *Service) GetDataCentersForScope(ipType string, useTLS *bool) ([]DataCenterOption, string, []string, error) {
	if !s.coloManager.HasColos() {
		if err := s.coloManager.LoadColos(); err != nil {
			return nil, "", nil, fmt.Errorf("failed to load data centers: %w", err)
		}
		mc := s.memCache()
		mc.mu.Lock()
		mc.coloStamp = statFileStamp(filepath.Join(s.dataDir, "colo.txt"))
		mc.coloStampLoaded = true
		mc.mu.Unlock()
	}
	dcs := s.coloManager.GetAvailableDataCenters()
	mode := s.coloManager.GetFilterMode()
	selected := s.coloManager.GetSelectedDataCenters()
	selectedSet := make(map[string]bool, len(selected))
	for _, code := range selected {
		selectedSet[code] = true
	}

	censusMap := make(map[string]ColoSummaryItem)
	if summary, err := s.GetPrefixCensus(ipType, useTLS); err == nil {
		for _, item := range summary.Colos {
			censusMap[item.Code] = item
		}
	}

	options := make([]DataCenterOption, 0, len(dcs))
	for _, dc := range dcs {
		opt := DataCenterOption{
			Code:         dc.Code,
			Location:     dc.Location,
			Region:       dc.Region,
			FriendlyName: s.coloManager.GetFriendlyName(dc.Code),
			Selected:     selectedSet[dc.Code],
		}
		if c, ok := censusMap[dc.Code]; ok {
			opt.CensusCount = c.Count
			opt.ManualCount = c.ManualCount
			opt.MinLatencyMs = c.MinLatencyMs
		}
		options = append(options, opt)
	}
	// Also surface colos found in census/manual store even if absent from colo.txt.
	seen := make(map[string]bool, len(options))
	for _, opt := range options {
		seen[opt.Code] = true
	}
	for code, c := range censusMap {
		if seen[code] {
			continue
		}
		options = append(options, DataCenterOption{
			Code:         code,
			FriendlyName: s.coloManager.GetFriendlyName(code),
			Selected:     selectedSet[code],
			CensusCount:  c.Count,
			ManualCount:  c.ManualCount,
			MinLatencyMs: c.MinLatencyMs,
		})
	}
	sort.SliceStable(options, func(i, j int) bool {
		ci := options[i].CensusCount + options[i].ManualCount
		cj := options[j].CensusCount + options[j].ManualCount
		if (ci > 0) != (cj > 0) {
			return ci > 0
		}
		if ci != cj {
			return ci > cj
		}
		return options[i].Code < options[j].Code
	})

	return options, mode, selected, nil
}

// SetDataCenterFilter updates datacenter filter mode ("all" or "selected") and selected codes.
// In "all" mode, passing selected == nil preserves the previously checked codes, whereas passing
// a non-nil slice (such as []string{}) replaces the stored selection.
func (s *Service) SetDataCenterFilter(mode string, selected []string) error {
	s.testMu.Lock()
	if s.testing {
		s.testMu.Unlock()
		return fmt.Errorf("请先停止当前测试再修改机房筛选")
	}
	s.testMu.Unlock()

	if mode != "all" && mode != "selected" {
		return fmt.Errorf("invalid mode: must be 'all' or 'selected'")
	}
	if mode == "selected" {
		if len(selected) == 0 {
			return fmt.Errorf("请至少选择一个数据中心")
		}
		s.coloManager.SetSelectedDataCenters(selected)
		if len(s.coloManager.GetSelectedDataCenters()) == 0 {
			return fmt.Errorf("请至少选择一个数据中心")
		}
	} else {
		s.coloManager.SetFilterMode("all")
		if selected != nil {
			s.coloManager.UpdateSelectedDataCenters(selected)
		}
	}
	s.notify()
	return nil
}

// GetResults returns sorted (and optionally qualified-only) test results.
func (s *Service) GetResults(sortBy string, ascending, qualifiedOnly bool) []*models.SpeedTestResult {
	if qualifiedOnly {
		return s.resultManager.GetSortedQualifiedResults(sortBy, ascending)
	}
	return s.resultManager.GetSortedResults(sortBy, ascending)
}

// ResultsVersion excludes progress changes so idle frames can reuse table data.
func (s *Service) ResultsVersion() uint64 { return s.resultManager.Version() }

// ClearResults clears all current speedtest results when idle.
func (s *Service) ClearResults() error {
	s.testMu.Lock()
	if s.testing {
		s.testMu.Unlock()
		return fmt.Errorf("请先停止当前测试再清空结果")
	}
	s.testMu.Unlock()

	s.resultManager.Clear()
	s.bumpDataVersion()
	s.notify()
	return nil
}

// StartPingTest launches the 3-step ping preferred IP workflow asynchronously.
func (s *Service) StartPingTest() error {
	s.testMu.Lock()
	if s.testing {
		s.testMu.Unlock()
		return fmt.Errorf("测试正在进行中")
	}
	if s.coloManager.GetFilterMode() == "selected" && len(s.coloManager.GetSelectedDataCenters()) == 0 {
		s.testMu.Unlock()
		return fmt.Errorf("请至少选择一个数据中心")
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.testing = true
	s.testCancel = cancel
	s.testMu.Unlock()

	s.resultManager.Clear()
	s.metrics.Reset()
	s.metrics.RecordTestStart()
	s.notify()

	go s.runPingWorkflow(ctx)
	return nil
}

// StartDownloadTest runs download speed tests on the provided IPs or screened candidates.
func (s *Service) StartDownloadTest(ips []string) (int, error) {
	targetIPs := ips
	if len(targetIPs) == 0 {
		targetIPs = s.resultManager.GetPingCompletedIPs()
	}
	if len(targetIPs) == 0 {
		return 0, fmt.Errorf("没有可用于下载测速的节点")
	}

	s.testMu.Lock()
	if s.testing {
		s.testMu.Unlock()
		return 0, fmt.Errorf("测试正在进行中")
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.testing = true
	s.testCancel = cancel
	s.testMu.Unlock()

	s.notify()
	go s.runSelectedSpeedTest(ctx, targetIPs)
	return len(targetIPs), nil
}

// StopTest cancels the active ping, speedtest, or census session.
func (s *Service) StopTest() {
	s.testMu.Lock()
	if s.testCancel != nil {
		s.testCancel()
		s.testCancel = nil
	}
	s.testMu.Unlock()

	stats := s.resultManager.GetStats()
	s.resultManager.SetPhase("stopped", "正在停止测试...", stats.PingCompleted, stats.PhaseCurrent, stats.PhaseTotal)
	s.notify()
}

// GetFileStatuses reports status and size of configured data files in dataDir,
// caching results until any watched file's stat stamp changes.
func (s *Service) GetFileStatuses() ([]FileStatusItem, []string) {
	s.testMu.RLock()
	hasConfig := s.config != nil
	var urls map[string]string
	if hasConfig {
		urls = s.config.GetAllDownloadURLs()
	}
	s.testMu.RUnlock()
	if !hasConfig {
		return nil, nil
	}
	files := downloader.GetFilesFromConfig(urls)
	mc := s.memCache()

	mc.mu.Lock()
	if mc.fileStatuses.loaded && len(mc.fileStatuses.stamps) == len(files) {
		allMatch := true
		for _, f := range files {
			oldSt, ok := mc.fileStatuses.stamps[f.Name]
			if !ok || statFileStamp(filepath.Join(s.dataDir, f.Name)) != oldSt {
				allMatch = false
				break
			}
		}
		if allMatch {
			statuses := append([]FileStatusItem(nil), mc.fileStatuses.statuses...)
			missing := append([]string(nil), mc.fileStatuses.missing...)
			mc.mu.Unlock()
			return statuses, missing
		}
	}
	mc.mu.Unlock()

	statuses := make([]FileStatusItem, 0, len(files))
	stamps := make(map[string]fileStamp, len(files))
	var missing []string
	for _, f := range files {
		p := filepath.Join(s.dataDir, f.Name)
		st := statFileStamp(p)
		stamps[f.Name] = st
		item := FileStatusItem{Name: f.Name, URL: f.URL}
		if st.exists {
			item.Exists = true
			item.Size = st.size
		} else {
			missing = append(missing, f.Name)
		}
		statuses = append(statuses, item)
	}
	sort.Slice(statuses, func(i, j int) bool {
		return statuses[i].Name < statuses[j].Name
	})

	mc.mu.Lock()
	mc.fileStatuses = cachedFileStatuses{
		loaded:   true,
		stamps:   stamps,
		statuses: append([]FileStatusItem(nil), statuses...),
		missing:  append([]string(nil), missing...),
	}
	mc.mu.Unlock()

	return statuses, missing
}

// UpdateData downloads and refreshes configured IP, colo, and (when upstream
// URL mode is selected) URL data files.
func (s *Service) UpdateData() (*UpdateDataResult, error) {
	cfg := s.GetConfig()
	urls := cfg.GetAllDownloadURLs()
	skippedPresetURL := false
	if cfg.Download.SpeedTestURLMode != yamlconfig.SpeedTestURLModeUpstream {
		if _, hasURLFile := urls["url.txt"]; hasURLFile {
			delete(urls, "url.txt")
			skippedPresetURL = true
		}
	}
	files := downloader.GetFilesFromConfig(urls)
	if len(files) == 0 {
		return nil, fmt.Errorf("未配置任何数据文件下载地址")
	}

	results := s.downloader.DownloadFilesDetailed(files, s.dataDir)
	updated := make([]string, 0, len(results))
	failed := make([]FailedDownloadItem, 0)

	for _, res := range results {
		if res == nil {
			continue
		}
		if res.Success {
			updated = append(updated, res.FileInfo.Name)
		} else {
			failed = append(failed, FailedDownloadItem{
				Name:         res.FileInfo.Name,
				Error:        res.ErrorMessage,
				KeptExisting: res.KeptExisting,
			})
		}
	}

	for _, name := range updated {
		switch name {
		case "colo.txt":
			s.coloManager.InvalidateCache()
			_ = s.coloManager.LoadColos()
		case "url.txt":
			_ = s.urlManager.LoadURLs()
		}
	}

	s.SyncDiskChanges()
	s.bumpDataVersion()

	message := fmt.Sprintf("全部 %d 个数据文件更新成功", len(updated))
	if len(failed) > 0 && len(updated) > 0 {
		message = fmt.Sprintf("部分更新完成：%d 个成功，%d 个下载失败（已保留原有文件）", len(updated), len(failed))
	} else if len(failed) > 0 && len(updated) == 0 {
		message = fmt.Sprintf("数据更新失败：%d 个文件下载失败（已保留原有文件）", len(failed))
	}
	if skippedPresetURL {
		message += "（测速地址使用预制，已跳过 url.txt）"
	}

	s.notify()
	return &UpdateDataResult{
		Message: message,
		Total:   len(files),
		Updated: updated,
		Failed:  failed,
		Success: len(failed) == 0,
	}, nil
}

// GetSnapshot constructs an atomic read-only view of the current application state.
func (s *Service) GetSnapshot() StateSnapshot {
	s.testMu.RLock()
	testing := s.testing
	s.testMu.RUnlock()

	stats := s.resultManager.GetStats()
	results := s.resultManager.GetResults()
	statuses, missing := s.GetFileStatuses()

	var bestLatency, avgSpeed, peakSpeed float64
	var speedSum float64
	var speedCount int
	for _, r := range results {
		if r.AvgLatencyMs > 0 && (bestLatency == 0 || r.AvgLatencyMs < bestLatency) {
			bestLatency = r.AvgLatencyMs
		}
		if r.Speed != "" && r.Speed != "-" && r.Speed != "timeout" {
			if val, err := strconv.ParseFloat(r.Speed, 64); err == nil {
				speedSum += val
				speedCount++
			}
		}
		if r.PeakSpeed > peakSpeed {
			peakSpeed = r.PeakSpeed
		}
	}
	if speedCount > 0 {
		avgSpeed = speedSum / float64(speedCount)
	}

	return StateSnapshot{
		Testing:       testing,
		Phase:         stats.Phase,
		PhaseMessage:  stats.PhaseMessage,
		PingCompleted: stats.PingCompleted,
		PhaseCurrent:  stats.PhaseCurrent,
		PhaseTotal:    stats.PhaseTotal,
		CurrentIP:     stats.CurrentIP,
		CurrentSpeed:  stats.CurrentSpeed,
		Stats:         *stats,
		Metrics:       s.metrics.GetAllMetrics(),
		MissingFiles:  missing,
		FileStatuses:  statuses,
		FilterMode:    s.coloManager.GetFilterMode(),
		SelectedDCs:   s.coloManager.GetSelectedDataCenters(),
		TotalDCs:      len(s.coloManager.GetAvailableDataCenters()),
		BestLatencyMs: bestLatency,
		AvgSpeedMbps:  avgSpeed,
		PeakSpeedMbps: peakSpeed,
		Timestamp:     time.Now(),
	}
}
