package colomanager

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// ColoInfo represents a data center information
type ColoInfo struct {
	Code     string `json:"code"`
	Location string `json:"location"`
	Region   string `json:"region"`
}

// DataCenterManager manages data center information with enhanced filtering
type DataCenterManager struct {
	dataDir     string
	colos       map[string]ColoInfo // code -> ColoInfo
	list        []ColoInfo          // for ordered access
	filterMode  string              // "all", "selected", or specific codes
	selectedDCs []string            // selected data center codes
	mu          sync.RWMutex        // for thread safety
	lastLoaded  time.Time           // cache timestamp
	cacheValid  bool                // cache validity flag
}

// ColoManager is an alias for backward compatibility
type ColoManager = DataCenterManager

// New creates a new data center manager
func New(dataDir string) *DataCenterManager {
	return &DataCenterManager{
		dataDir:     dataDir,
		colos:       make(map[string]ColoInfo),
		list:        make([]ColoInfo, 0),
		filterMode:  "all",
		selectedDCs: make([]string, 0),
		cacheValid:  false,
	}
}

// LoadColos loads data center information from colo.txt with caching
func (dcm *DataCenterManager) LoadColos() error {
	dcm.mu.Lock()
	defer dcm.mu.Unlock()

	// Check if cache is still valid (5 minutes)
	if dcm.cacheValid && time.Since(dcm.lastLoaded) < 5*time.Minute {
		return nil
	}

	filePath := filepath.Join(dcm.dataDir, "colo.txt")

	file, err := os.Open(filePath)
	if err != nil {
		return fmt.Errorf("failed to open colo.txt: %w", err)
	}
	defer file.Close()

	dcm.colos = make(map[string]ColoInfo)
	dcm.list = make([]ColoInfo, 0)
	scanner := bufio.NewScanner(file)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		// Skip empty lines and comments
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		// Parse format: Location,Region-(CODE)
		// Example: "Tirana,Europe-(TIA)"
		parts := strings.Split(line, ",")
		if len(parts) >= 2 {
			location := strings.TrimSpace(parts[0])
			regionAndCode := strings.TrimSpace(parts[1])

			// Extract code from "Region-(CODE)" format
			// Example: "Europe-(TIA)" -> code="TIA", region="Europe"
			codeAbbr := extractCodeFromRegion(regionAndCode)
			region := extractRegionFromString(regionAndCode)

			if codeAbbr == "" {
				// Fallback: if extraction fails, skip this line
				continue
			}

			coloInfo := ColoInfo{
				Code:     codeAbbr,
				Location: location,
				Region:   region,
			}

			dcm.colos[codeAbbr] = coloInfo
			dcm.list = append(dcm.list, coloInfo)
		}
	}

	if err := scanner.Err(); err != nil {
		return fmt.Errorf("error reading colo.txt: %w", err)
	}

	// Sort the list by code alphabetically
	sortColosByCode(dcm.list)

	dcm.lastLoaded = time.Now()
	dcm.cacheValid = true

	return nil
}

// extractCodeFromRegion extracts the code from "Region-(CODE)" format
// Example: "Europe-(TIA)" -> "TIA"
func extractCodeFromRegion(regionAndCode string) string {
	// Find the code in parentheses
	startIdx := strings.LastIndex(regionAndCode, "(")
	endIdx := strings.LastIndex(regionAndCode, ")")

	if startIdx != -1 && endIdx != -1 && endIdx > startIdx {
		code := regionAndCode[startIdx+1 : endIdx]
		return strings.TrimSpace(code)
	}
	return ""
}

// extractRegionFromString extracts the region from "Region-(CODE)" format
// Example: "Europe-(TIA)" -> "Europe"
func extractRegionFromString(regionAndCode string) string {
	// Find the opening parenthesis
	idx := strings.Index(regionAndCode, "-")
	if idx != -1 {
		return strings.TrimSpace(regionAndCode[:idx])
	}
	return regionAndCode
}

// sortColosByCode sorts the colo list by code alphabetically
func sortColosByCode(colos []ColoInfo) {
	// Simple bubble sort for small lists, or use sort.Slice for larger ones
	for i := 0; i < len(colos); i++ {
		for j := i + 1; j < len(colos); j++ {
			if colos[j].Code < colos[i].Code {
				// Swap
				colos[i], colos[j] = colos[j], colos[i]
			}
		}
	}
}

// GetColos returns all data centers
func (dcm *DataCenterManager) GetColos() []ColoInfo {
	dcm.mu.RLock()
	defer dcm.mu.RUnlock()

	colos := make([]ColoInfo, len(dcm.list))
	copy(colos, dcm.list)
	return colos
}

// HasColos checks if data centers are loaded
func (dcm *DataCenterManager) HasColos() bool {
	dcm.mu.RLock()
	defer dcm.mu.RUnlock()

	return len(dcm.colos) > 0
}

// SetFilterMode sets the data center filtering mode
func (dcm *DataCenterManager) SetFilterMode(mode string) {
	dcm.mu.Lock()
	defer dcm.mu.Unlock()

	dcm.filterMode = mode
}

// GetFilterMode returns the current filtering mode
func (dcm *DataCenterManager) GetFilterMode() string {
	dcm.mu.RLock()
	defer dcm.mu.RUnlock()

	return dcm.filterMode
}

// SetSelectedDataCenters sets the list of selected data centers for filtering
func (dcm *DataCenterManager) SetSelectedDataCenters(codes []string) {
	dcm.mu.Lock()
	defer dcm.mu.Unlock()

	dcm.selectedDCs = make([]string, len(codes))
	copy(dcm.selectedDCs, codes)

	if len(codes) > 0 {
		dcm.filterMode = "selected"
	} else {
		dcm.filterMode = "all"
	}
}

// GetSelectedDataCenters returns the list of selected data centers
func (dcm *DataCenterManager) GetSelectedDataCenters() []string {
	dcm.mu.RLock()
	defer dcm.mu.RUnlock()

	selected := make([]string, len(dcm.selectedDCs))
	copy(selected, dcm.selectedDCs)
	return selected
}

// FilterByDataCenter checks if an IP should be tested based on its data center
func (dcm *DataCenterManager) FilterByDataCenter(ipDataCenter string) bool {
	dcm.mu.RLock()
	defer dcm.mu.RUnlock()

	switch dcm.filterMode {
	case "all":
		return true
	case "selected":
		for _, selected := range dcm.selectedDCs {
			if selected == ipDataCenter {
				return true
			}
		}
		return false
	default:
		// Treat unknown modes as "all"
		return true
	}
}

// GetAvailableDataCenters returns a list of available data centers for selection
func (dcm *DataCenterManager) GetAvailableDataCenters() []ColoInfo {
	return dcm.GetColos()
}

// GetFriendlyName returns a friendly display name for a data center code
func (dcm *DataCenterManager) GetFriendlyName(code string) string {
	dcm.mu.RLock()
	defer dcm.mu.RUnlock()

	if colo, exists := dcm.colos[code]; exists {
		return fmt.Sprintf("%s (%s)", colo.Location, code)
	}
	return code // Return code if not found
}
