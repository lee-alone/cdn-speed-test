package app

import (
	"cloudflare-speedtest/internal/tester"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
)

type fileStamp struct {
	exists      bool
	size        int64
	modUnixNano int64
}

func statFileStamp(path string) fileStamp {
	if path == "" {
		return fileStamp{}
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return fileStamp{}
	}
	return fileStamp{
		exists:      true,
		size:        info.Size(),
		modUnixNano: info.ModTime().UnixNano(),
	}
}

type cachedPrefixEntry struct {
	loaded bool
	domain string
	ipType string
	useTLS bool
	stamp  fileStamp
	cache  *prefixCache
}

type cachedManualEntry struct {
	loaded bool
	stamp  fileStamp
	store  *manualIPStore
}

type cachedHistoryEntry struct {
	loaded  bool
	domain  string
	useTLS  bool
	stamp   fileStamp
	history *ipHistory
}

type cachedPrefixesList struct {
	loaded      bool
	ipStamp     fileStamp
	customStamp fileStamp
	prefixes    []netip.Prefix
}

type cachedCustomPrefixes struct {
	loaded  bool
	stamp   fileStamp
	records []tester.CustomPrefixRecord
}

type cachedFileStatuses struct {
	loaded   bool
	stamps   map[string]fileStamp
	statuses []FileStatusItem
	missing  []string
}

type censusCacheKey struct {
	domain string
	ipType string
	useTLS bool
}

type coloExportCacheKey struct {
	domain string
	ipType string
	useTLS bool
	colo   string
}

// memoryCache keeps parsed disk files and derived views in memory, validating freshness
// against lightweight OS file stat stamps and in-process write generations.
type memoryCache struct {
	mu          sync.Mutex
	dataVersion atomic.Uint64

	prefixCache    cachedPrefixEntry
	manualStore    cachedManualEntry
	ipHistory      cachedHistoryEntry
	prefixesByType map[string]cachedPrefixesList
	customPrefixes map[string]cachedCustomPrefixes
	fileStatuses   cachedFileStatuses

	coloStampLoaded bool
	coloStamp       fileStamp
	urlStampLoaded  bool
	urlStamp        fileStamp

	censusKey     censusCacheKey
	censusValid   bool
	censusSummary *CensusSummary

	coloExports map[coloExportCacheKey]*ColoExportData
}

func newMemoryCache() *memoryCache {
	mc := &memoryCache{
		prefixesByType: make(map[string]cachedPrefixesList),
		customPrefixes: make(map[string]cachedCustomPrefixes),
		coloExports:    make(map[coloExportCacheKey]*ColoExportData),
	}
	mc.dataVersion.Store(1)
	return mc
}

func (s *Service) memCache() *memoryCache {
	if s.cache != nil {
		return s.cache
	}
	s.cacheInitOnce.Do(func() {
		if s.cache == nil {
			s.cache = newMemoryCache()
		}
	})
	return s.cache
}

// DataVersion returns a monotonically increasing version number that changes whenever
// cached data files or in-memory results/filters are updated.
func (s *Service) DataVersion() uint64 {
	return s.memCache().dataVersion.Load()
}

func (s *Service) bumpDataVersion() {
	s.memCache().dataVersion.Add(1)
}

func (s *Service) invalidateDerivedViewsLocked(mc *memoryCache) {
	mc.censusValid = false
	mc.censusSummary = nil
	clear(mc.coloExports)
}

// SyncDiskChanges checks lightweight file metadata (existence, size, modtime) for watched
// data and cache files. Only entries whose disk stamp changed are marked stale, and
// DataVersion is incremented if any change was detected.
func (s *Service) SyncDiskChanges() bool {
	mc := s.memCache()
	changed := false

	prefixPath := filepath.Join(s.dataDir, "cache", prefixCacheFileName)
	manualPath := filepath.Join(s.dataDir, "cache", manualIPFileName)
	historyPath := filepath.Join(s.dataDir, "cache", "qualified-ips.json")
	customPath := filepath.Join(s.dataDir, "cache", "custom-prefixes.json")
	coloPath := filepath.Join(s.dataDir, "colo.txt")
	urlPath := filepath.Join(s.dataDir, "url.txt")

	prefixStamp := statFileStamp(prefixPath)
	manualStamp := statFileStamp(manualPath)
	historyStamp := statFileStamp(historyPath)
	customStamp := statFileStamp(customPath)
	coloStamp := statFileStamp(coloPath)
	urlStamp := statFileStamp(urlPath)
	v4Stamp := statFileStamp(filepath.Join(s.dataDir, "ips-v4.txt"))
	v6Stamp := statFileStamp(filepath.Join(s.dataDir, "ips-v6.txt"))

	mc.mu.Lock()
	if mc.prefixCache.loaded && mc.prefixCache.stamp != prefixStamp {
		mc.prefixCache.loaded = false
		mc.prefixCache.cache = nil
		s.invalidateDerivedViewsLocked(mc)
		changed = true
	}
	if mc.manualStore.loaded && mc.manualStore.stamp != manualStamp {
		mc.manualStore.loaded = false
		mc.manualStore.store = nil
		s.invalidateDerivedViewsLocked(mc)
		changed = true
	}
	if mc.ipHistory.loaded && mc.ipHistory.stamp != historyStamp {
		mc.ipHistory.loaded = false
		mc.ipHistory.history = nil
		clear(mc.coloExports)
		changed = true
	}
	for k, entry := range mc.customPrefixes {
		if entry.loaded && entry.stamp != customStamp {
			delete(mc.customPrefixes, k)
			changed = true
		}
	}
	if entry, ok := mc.prefixesByType["ipv4"]; ok && entry.loaded && (entry.ipStamp != v4Stamp || entry.customStamp != customStamp) {
		delete(mc.prefixesByType, "ipv4")
		s.invalidateDerivedViewsLocked(mc)
		changed = true
	}
	if entry, ok := mc.prefixesByType["ipv6"]; ok && entry.loaded && (entry.ipStamp != v6Stamp || entry.customStamp != customStamp) {
		delete(mc.prefixesByType, "ipv6")
		s.invalidateDerivedViewsLocked(mc)
		changed = true
	}
	if !mc.coloStampLoaded {
		mc.coloStamp = coloStamp
		mc.coloStampLoaded = true
	} else if mc.coloStamp != coloStamp {
		mc.coloStamp = coloStamp
		s.coloManager.InvalidateCache()
		_ = s.coloManager.LoadColos()
		s.invalidateDerivedViewsLocked(mc)
		changed = true
	}
	if !mc.urlStampLoaded {
		mc.urlStamp = urlStamp
		mc.urlStampLoaded = true
	} else if mc.urlStamp != urlStamp {
		mc.urlStamp = urlStamp
		_ = s.urlManager.LoadURLs()
		s.invalidateDerivedViewsLocked(mc)
		changed = true
	}
	if mc.fileStatuses.loaded {
		for name, oldSt := range mc.fileStatuses.stamps {
			if statFileStamp(filepath.Join(s.dataDir, name)) != oldSt {
				mc.fileStatuses.loaded = false
				changed = true
				break
			}
		}
	}
	mc.mu.Unlock()

	if changed {
		mc.dataVersion.Add(1)
	}
	return changed
}

func (s *Service) getCachedPrefixCache(domain, ipType string, useTLS bool) (*prefixCache, error) {
	path := filepath.Join(s.dataDir, "cache", prefixCacheFileName)
	stamp := statFileStamp(path)
	mc := s.memCache()

	mc.mu.Lock()
	if mc.prefixCache.loaded &&
		mc.prefixCache.stamp == stamp &&
		mc.prefixCache.domain == domain &&
		mc.prefixCache.ipType == ipType &&
		mc.prefixCache.useTLS == useTLS &&
		mc.prefixCache.cache != nil {
		pc := mc.prefixCache.cache
		mc.mu.Unlock()
		return pc, nil
	}
	mc.mu.Unlock()

	pc, err := openPrefixCache(s.dataDir, domain, ipType, useTLS)
	if err == nil {
		mc.mu.Lock()
		mc.prefixCache = cachedPrefixEntry{
			loaded: true,
			domain: domain,
			ipType: ipType,
			useTLS: useTLS,
			stamp:  statFileStamp(path),
			cache:  pc,
		}
		mc.mu.Unlock()
	}
	return pc, err
}

func (s *Service) setCachedPrefixCache(domain, ipType string, useTLS bool, pc *prefixCache) {
	path := filepath.Join(s.dataDir, "cache", prefixCacheFileName)
	mc := s.memCache()
	mc.mu.Lock()
	if pc != nil && pc.writable {
		mc.prefixCache = cachedPrefixEntry{
			loaded: true,
			domain: domain,
			ipType: ipType,
			useTLS: useTLS,
			stamp:  statFileStamp(path),
			cache:  pc,
		}
	} else {
		mc.prefixCache.loaded = false
		mc.prefixCache.cache = nil
	}
	s.invalidateDerivedViewsLocked(mc)
	mc.mu.Unlock()
	mc.dataVersion.Add(1)
}

func (s *Service) getCachedManualStore() (*manualIPStore, error) {
	path := filepath.Join(s.dataDir, "cache", manualIPFileName)
	stamp := statFileStamp(path)
	mc := s.memCache()

	mc.mu.Lock()
	if mc.manualStore.loaded && mc.manualStore.stamp == stamp && mc.manualStore.store != nil {
		st := mc.manualStore.store
		mc.mu.Unlock()
		return st, nil
	}
	mc.mu.Unlock()

	st, err := openManualIPStore(s.dataDir)
	if err == nil {
		mc.mu.Lock()
		mc.manualStore = cachedManualEntry{
			loaded: true,
			stamp:  statFileStamp(path),
			store:  st,
		}
		mc.mu.Unlock()
	}
	return st, err
}

func (s *Service) setCachedManualStore(st *manualIPStore) {
	path := filepath.Join(s.dataDir, "cache", manualIPFileName)
	mc := s.memCache()
	mc.mu.Lock()
	if st != nil && st.writable {
		mc.manualStore = cachedManualEntry{
			loaded: true,
			stamp:  statFileStamp(path),
			store:  st,
		}
	} else {
		mc.manualStore.loaded = false
		mc.manualStore.store = nil
	}
	s.invalidateDerivedViewsLocked(mc)
	mc.mu.Unlock()
	mc.dataVersion.Add(1)
}

func (s *Service) getCachedIPHistory(domain string, useTLS bool) (*ipHistory, error) {
	path := filepath.Join(s.dataDir, "cache", "qualified-ips.json")
	stamp := statFileStamp(path)
	mc := s.memCache()

	mc.mu.Lock()
	if mc.ipHistory.loaded &&
		mc.ipHistory.stamp == stamp &&
		mc.ipHistory.domain == domain &&
		mc.ipHistory.useTLS == useTLS &&
		mc.ipHistory.history != nil {
		h := mc.ipHistory.history
		mc.mu.Unlock()
		return h, nil
	}
	mc.mu.Unlock()

	h, err := openIPHistory(s.dataDir, domain, useTLS)
	if err == nil {
		mc.mu.Lock()
		mc.ipHistory = cachedHistoryEntry{
			loaded:  true,
			domain:  domain,
			useTLS:  useTLS,
			stamp:   statFileStamp(path),
			history: h,
		}
		mc.mu.Unlock()
	}
	return h, err
}

func (s *Service) setCachedIPHistory(domain string, useTLS bool, h *ipHistory) {
	path := filepath.Join(s.dataDir, "cache", "qualified-ips.json")
	mc := s.memCache()
	mc.mu.Lock()
	if h != nil && h.writable {
		mc.ipHistory = cachedHistoryEntry{
			loaded:  true,
			domain:  domain,
			useTLS:  useTLS,
			stamp:   statFileStamp(path),
			history: h,
		}
	} else {
		mc.ipHistory.loaded = false
		mc.ipHistory.history = nil
	}
	clear(mc.coloExports)
	mc.mu.Unlock()
	mc.dataVersion.Add(1)
}

func (s *Service) getCachedPrefixes(ipType string) ([]netip.Prefix, error) {
	filename := "ips-v4.txt"
	if ipType == "ipv6" {
		filename = "ips-v6.txt"
	}
	ipStamp := statFileStamp(filepath.Join(s.dataDir, filename))
	customStamp := statFileStamp(filepath.Join(s.dataDir, "cache", "custom-prefixes.json"))
	mc := s.memCache()

	mc.mu.Lock()
	if entry, ok := mc.prefixesByType[ipType]; ok && entry.loaded && entry.ipStamp == ipStamp && entry.customStamp == customStamp {
		out := append([]netip.Prefix(nil), entry.prefixes...)
		mc.mu.Unlock()
		return out, nil
	}
	mc.mu.Unlock()

	prefixes, err := s.ipReader.ReadPrefixes(ipType)
	if err == nil {
		mc.mu.Lock()
		mc.prefixesByType[ipType] = cachedPrefixesList{
			loaded:      true,
			ipStamp:     ipStamp,
			customStamp: customStamp,
			prefixes:    append([]netip.Prefix(nil), prefixes...),
		}
		mc.mu.Unlock()
	}
	return prefixes, err
}

func (s *Service) getCachedCustomPrefixes(ipType string) ([]tester.CustomPrefixRecord, error) {
	stamp := statFileStamp(filepath.Join(s.dataDir, "cache", "custom-prefixes.json"))
	mc := s.memCache()

	mc.mu.Lock()
	if entry, ok := mc.customPrefixes[ipType]; ok && entry.loaded && entry.stamp == stamp {
		out := append([]tester.CustomPrefixRecord(nil), entry.records...)
		mc.mu.Unlock()
		return out, nil
	}
	mc.mu.Unlock()

	recs, err := s.ipReader.ListCustomPrefixes(ipType)
	if err == nil {
		mc.mu.Lock()
		mc.customPrefixes[ipType] = cachedCustomPrefixes{
			loaded:  true,
			stamp:   stamp,
			records: append([]tester.CustomPrefixRecord(nil), recs...),
		}
		mc.mu.Unlock()
	}
	return recs, err
}

func (s *Service) invalidateCustomPrefixCache() {
	mc := s.memCache()
	mc.mu.Lock()
	clear(mc.customPrefixes)
	clear(mc.prefixesByType)
	s.invalidateDerivedViewsLocked(mc)
	mc.mu.Unlock()
	mc.dataVersion.Add(1)
}
