package resultmanager

import (
	"cloudflare-speedtest/pkg/models"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// ResultManager manages test results with storage, export, and memory management
type ResultManager struct {
	results    []*models.SpeedTestResult
	mu         sync.RWMutex
	maxResults int             // Maximum number of results to keep in memory
	ipIndex    map[string]int  // Map IP -> index in results slice
	ipSet      map[string]bool // Track unique IPs to prevent duplicates
	stats      *models.TestStats
	statsMu    sync.RWMutex
	revision   atomic.Uint64
}

// ExportFormat represents different export formats
type ExportFormat string

const (
	FormatCSV  ExportFormat = "csv"
	FormatJSON ExportFormat = "json"
	FormatTXT  ExportFormat = "txt"
)

// New creates a new result manager
func New(maxResults int) *ResultManager {
	return &ResultManager{
		results:    make([]*models.SpeedTestResult, 0),
		maxResults: maxResults,
		ipIndex:    make(map[string]int),
		ipSet:      make(map[string]bool),
		stats: &models.TestStats{
			Phase: "idle",
		},
	}
}

// AddResult adds a new test result with duplicate IP detection
func (rm *ResultManager) AddResult(result *models.SpeedTestResult) error {
	if result == nil {
		return fmt.Errorf("result cannot be nil")
	}

	rm.mu.Lock()
	defer rm.mu.Unlock()

	if rm.ipSet[result.IP] {
		return fmt.Errorf("duplicate IP: %s already exists", result.IP)
	}

	rm.appendResultLocked(result)
	rm.recomputeStatsLocked()
	rm.revision.Add(1)
	return nil
}

// AddResultAllowDuplicate adds or updates a result by IP (kept for backward compatibility)
func (rm *ResultManager) AddResultAllowDuplicate(result *models.SpeedTestResult) {
	rm.UpsertResult(result)
}

// UpsertResult inserts a new IP result or updates an existing IP entry in-place
func (rm *ResultManager) UpsertResult(result *models.SpeedTestResult) {
	if result == nil {
		return
	}

	rm.mu.Lock()
	defer rm.mu.Unlock()

	copyResult := *result
	result = &copyResult
	if idx, exists := rm.ipIndex[result.IP]; exists && idx >= 0 && idx < len(rm.results) {
		rm.results[idx] = result
	} else {
		rm.appendResultLocked(result)
	}

	rm.recomputeStatsLocked()
	rm.revision.Add(1)
}

// Version changes only when result rows change, not on progress/stat updates.
func (rm *ResultManager) Version() uint64 { return rm.revision.Load() }

func (rm *ResultManager) appendResultLocked(result *models.SpeedTestResult) {
	copyResult := *result
	result = &copyResult
	rm.results = append(rm.results, result)
	rm.ipIndex[result.IP] = len(rm.results) - 1
	rm.ipSet[result.IP] = true

	if len(rm.results) > rm.maxResults {
		rm.removeOldestResultLocked()
	}
}

// GetResultByIP returns the result for a given IP if it exists
func (rm *ResultManager) GetResultByIP(ip string) (*models.SpeedTestResult, bool) {
	rm.mu.RLock()
	defer rm.mu.RUnlock()

	if idx, exists := rm.ipIndex[ip]; exists && idx >= 0 && idx < len(rm.results) {
		copyRes := *rm.results[idx]
		return &copyRes, true
	}
	return nil, false
}

// GetResults returns a copy of all results
func (rm *ResultManager) GetResults() []*models.SpeedTestResult {
	rm.mu.RLock()
	defer rm.mu.RUnlock()

	results := make([]*models.SpeedTestResult, len(rm.results))
	copy(results, rm.results)
	return results
}

// GetSortedResults returns results sorted by specified criteria
func (rm *ResultManager) GetSortedResults(sortBy string, ascending bool) []*models.SpeedTestResult {
	results := rm.GetResults()
	return sortResults(results, sortBy, ascending)
}

// GetSortedQualifiedResults avoids rebuilding a manager and recomputing its
// statistics for every qualified row.
func (rm *ResultManager) GetSortedQualifiedResults(sortBy string, ascending bool) []*models.SpeedTestResult {
	return sortResults(rm.GetQualifiedResults(), sortBy, ascending)
}

func sortResults(results []*models.SpeedTestResult, sortBy string, ascending bool) []*models.SpeedTestResult {

	sort.SliceStable(results, func(i, j int) bool {
		a, b := results[i], results[j]

		switch sortBy {
		case "stability", "score":
			return compareStability(a, b, ascending)
		case "latency":
			latA, okA := parseLatency(a)
			latB, okB := parseLatency(b)
			if okA != okB {
				return okA
			}
			if ascending {
				return latA < latB
			}
			return latA > latB
		case "loss":
			if ascending {
				return a.LossRate < b.LossRate
			}
			return a.LossRate > b.LossRate
		case "jitter":
			if ascending {
				return a.JitterMs < b.JitterMs
			}
			return a.JitterMs > b.JitterMs
		case "datacenter":
			if ascending {
				return a.DataCenter < b.DataCenter
			}
			return a.DataCenter > b.DataCenter
		case "ip":
			if ascending {
				return a.IP < b.IP
			}
			return a.IP > b.IP
		case "speed":
			speedA, okA := parseSpeed(a.Speed)
			speedB, okB := parseSpeed(b.Speed)
			if okA != okB {
				return okA
			}
			if ascending {
				return speedA < speedB
			}
			return speedA > speedB
		default:
			return compareStability(a, b, ascending)
		}
	})

	return results
}

func compareStability(a, b *models.SpeedTestResult, ascending bool) bool {
	// Always put ranked / long-ping-completed IPs ahead of unranked ones
	aRanked := a.Rank > 0
	bRanked := b.Rank > 0
	if aRanked != bRanked {
		return aRanked
	}
	if aRanked && bRanked && a.Rank != b.Rank {
		if ascending {
			return a.Rank > b.Rank
		}
		return a.Rank < b.Rank
	}

	aReachable := a.PingSuccess > 0
	bReachable := b.PingSuccess > 0
	if aReachable != bReachable {
		return aReachable
	}

	if ascending {
		return a.StabilityScore > b.StabilityScore
	}
	return a.StabilityScore < b.StabilityScore
}

func parseLatency(r *models.SpeedTestResult) (float64, bool) {
	if r.AvgLatencyMs > 0 {
		return r.AvgLatencyMs, true
	}
	v, err := strconv.ParseFloat(r.Latency, 64)
	if err != nil || v <= 0 {
		return 999999, false
	}
	return v, true
}

func parseSpeed(s string) (float64, bool) {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

// GetQualifiedResults returns results that passed ping selection or download speed test
func (rm *ResultManager) GetQualifiedResults() []*models.SpeedTestResult {
	rm.mu.RLock()
	defer rm.mu.RUnlock()

	qualified := make([]*models.SpeedTestResult, 0)
	for _, result := range rm.results {
		if isQualifiedStatus(result.Status) {
			qualified = append(qualified, result)
		}
	}

	sort.SliceStable(qualified, func(i, j int) bool {
		return compareStability(qualified[i], qualified[j], false)
	})
	return qualified
}

// GetPingCompletedIPs returns IPs that finished long ping selection, sorted by rank
func (rm *ResultManager) GetPingCompletedIPs() []string {
	rm.mu.RLock()
	defer rm.mu.RUnlock()

	candidates := make([]*models.SpeedTestResult, 0)
	for _, r := range rm.results {
		if r.Phase == "ping_done" || r.Status == "Ping完成" || r.Status == "已完成" {
			if r.PingSuccess > 0 && r.Status != "低速" && r.Status != "测速失败" && r.Status != "无效" {
				candidates = append(candidates, r)
			}
		}
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		return compareStability(candidates[i], candidates[j], false)
	})

	ips := make([]string, 0, len(candidates))
	for _, c := range candidates {
		ips = append(ips, c.IP)
	}
	return ips
}

func isQualifiedStatus(status string) bool {
	return status == "已完成" || status == "Ping完成"
}

// GetStats returns current statistics
func (rm *ResultManager) GetStats() *models.TestStats {
	rm.statsMu.RLock()
	defer rm.statsMu.RUnlock()

	copyStats := *rm.stats
	return &copyStats
}

// UpdateCurrentTest updates the current testing information
func (rm *ResultManager) UpdateCurrentTest(ip, speed string) {
	rm.statsMu.Lock()
	defer rm.statsMu.Unlock()

	rm.stats.CurrentIP = ip
	rm.stats.CurrentSpeed = speed
}

// SetPhase updates the workflow phase and progress
func (rm *ResultManager) SetPhase(phase, message string, pingCompleted bool, current, total int) {
	rm.statsMu.Lock()
	defer rm.statsMu.Unlock()

	rm.stats.Phase = phase
	rm.stats.PhaseMessage = message
	rm.stats.PingCompleted = pingCompleted
	rm.stats.PhaseCurrent = current
	rm.stats.PhaseTotal = total
}

// SetTotal sets the total number of tests
func (rm *ResultManager) SetTotal(total int) {
	rm.statsMu.Lock()
	defer rm.statsMu.Unlock()

	rm.stats.Total = total
}

// Clear removes all results and resets statistics
func (rm *ResultManager) Clear() {
	rm.mu.Lock()
	defer rm.mu.Unlock()

	rm.results = make([]*models.SpeedTestResult, 0)
	rm.ipIndex = make(map[string]int)
	rm.ipSet = make(map[string]bool)

	rm.statsMu.Lock()
	rm.stats = &models.TestStats{
		Phase: "idle",
	}
	rm.statsMu.Unlock()
	rm.revision.Add(1)
}

// ExportToCSV exports results to CSV format
func (rm *ResultManager) ExportToCSV(writer io.Writer, sortBy string, ascending bool) error {
	results := rm.GetSortedResults(sortBy, ascending)

	csvWriter := csv.NewWriter(writer)
	defer csvWriter.Flush()

	header := []string{"Rank", "IP", "Status", "PingMethod", "AvgLatency(ms)", "MinLatency(ms)", "MaxLatency(ms)", "Jitter(ms)", "LossRate(%)", "Speed(Mbps)", "PeakSpeed(Mbps)", "DataCenter"}
	if err := csvWriter.Write(header); err != nil {
		return fmt.Errorf("failed to write CSV header: %w", err)
	}

	for _, result := range results {
		record := []string{
			strconv.Itoa(result.Rank),
			result.IP,
			result.Status,
			result.PingMethod,
			result.Latency,
			fmt.Sprintf("%.2f", result.MinLatencyMs),
			fmt.Sprintf("%.2f", result.MaxLatencyMs),
			fmt.Sprintf("%.2f", result.JitterMs),
			fmt.Sprintf("%.1f", result.LossRate),
			result.Speed,
			fmt.Sprintf("%.2f", result.PeakSpeed),
			result.DataCenter,
		}
		if err := csvWriter.Write(record); err != nil {
			return fmt.Errorf("failed to write CSV record: %w", err)
		}
	}

	return nil
}

// ExportToJSON exports results to JSON format
func (rm *ResultManager) ExportToJSON(writer io.Writer, sortBy string, ascending bool) error {
	results := rm.GetSortedResults(sortBy, ascending)

	encoder := json.NewEncoder(writer)
	encoder.SetIndent("", "  ")

	exportData := map[string]interface{}{
		"timestamp":       time.Now().Format(time.RFC3339),
		"total_count":     len(results),
		"qualified_count": len(rm.GetQualifiedResults()),
		"results":         results,
		"statistics":      rm.GetStats(),
	}

	if err := encoder.Encode(exportData); err != nil {
		return fmt.Errorf("failed to encode JSON: %w", err)
	}

	return nil
}

// ExportToTXT exports results to human-readable text format
func (rm *ResultManager) ExportToTXT(writer io.Writer, sortBy string, ascending bool) error {
	results := rm.GetSortedResults(sortBy, ascending)
	stats := rm.GetStats()

	completionRate := 0.0
	if stats.Total > 0 {
		completionRate = float64(stats.Qualified) / float64(stats.Total) * 100
	}

	fmt.Fprintf(writer, "Cloudflare IP Speed Test Results\n")
	fmt.Fprintf(writer, "Generated: %s\n", time.Now().Format("2006-01-02 15:04:05"))
	fmt.Fprintf(writer, "Total Results: %d\n", len(results))
	fmt.Fprintf(writer, "Qualified Results: %d\n", len(rm.GetQualifiedResults()))
	fmt.Fprintf(writer, "Completion Rate: %.1f%%\n\n", completionRate)

	fmt.Fprintf(writer, "%-5s %-39s %-10s %-10s %-10s %-8s %-10s %-10s %-16s\n",
		"Rank", "IP", "Status", "Avg(ms)", "Jitter", "Loss%", "Speed", "Peak", "DataCenter")
	fmt.Fprintf(writer, "%s\n", strings.Repeat("-", 125))

	for _, result := range results {
		fmt.Fprintf(writer, "%-5d %-39s %-10s %-10s %-10.2f %-8.1f %-10s %-10.2f %-16s\n",
			result.Rank,
			result.IP,
			result.Status,
			result.Latency,
			result.JitterMs,
			result.LossRate,
			result.Speed,
			result.PeakSpeed,
			result.DataCenter)
	}

	return nil
}

// Export exports results in the specified format
func (rm *ResultManager) Export(writer io.Writer, format ExportFormat, sortBy string, ascending bool) error {
	switch format {
	case FormatCSV:
		return rm.ExportToCSV(writer, sortBy, ascending)
	case FormatJSON:
		return rm.ExportToJSON(writer, sortBy, ascending)
	case FormatTXT:
		return rm.ExportToTXT(writer, sortBy, ascending)
	default:
		return fmt.Errorf("unsupported export format: %s", format)
	}
}

// GetMemoryUsage returns current memory usage information
func (rm *ResultManager) GetMemoryUsage() map[string]interface{} {
	rm.mu.RLock()
	defer rm.mu.RUnlock()

	return map[string]interface{}{
		"current_results": len(rm.results),
		"max_results":     rm.maxResults,
		"memory_usage":    fmt.Sprintf("%.1f%%", float64(len(rm.results))/float64(rm.maxResults)*100),
		"unique_ips":      len(rm.ipSet),
	}
}

func (rm *ResultManager) recomputeStatsLocked() {
	completed := 0
	qualified := 0
	for _, r := range rm.results {
		if r.Status != "" && r.Status != "待测试" {
			completed++
		}
		if isQualifiedStatus(r.Status) {
			qualified++
		}
	}

	rm.statsMu.Lock()
	rm.stats.Completed = completed
	rm.stats.Qualified = qualified
	rm.statsMu.Unlock()
}

func (rm *ResultManager) removeOldestResultLocked() {
	if len(rm.results) == 0 {
		return
	}

	// Continuous searches may scan far more than maxResults. Keep delivered
	// nodes while evicting the oldest scan detail, including the new row if needed.
	index := -1
	for i, result := range rm.results {
		if !isQualifiedStatus(result.Status) && result.Rank == 0 {
			index = i
			break
		}
	}
	if index < 0 {
		index = 0
	}
	oldestResult := rm.results[index]
	rm.results = append(rm.results[:index], rm.results[index+1:]...)
	delete(rm.ipSet, oldestResult.IP)

	// Rebuild ipIndex after shift
	rm.ipIndex = make(map[string]int, len(rm.results))
	for i, r := range rm.results {
		rm.ipIndex[r.IP] = i
	}
}

// HasIP checks if an IP already exists in results
func (rm *ResultManager) HasIP(ip string) bool {
	rm.mu.RLock()
	defer rm.mu.RUnlock()

	return rm.ipSet[ip]
}

// GetResultCount returns the current number of results
func (rm *ResultManager) GetResultCount() int {
	rm.mu.RLock()
	defer rm.mu.RUnlock()

	return len(rm.results)
}

// GetQualifiedCount returns the number of qualified results
func (rm *ResultManager) GetQualifiedCount() int {
	return len(rm.GetQualifiedResults())
}
