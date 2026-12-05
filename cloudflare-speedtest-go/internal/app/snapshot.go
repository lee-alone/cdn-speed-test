package app

import (
	"cloudflare-speedtest/internal/metrics"
	"cloudflare-speedtest/pkg/models"
	"time"
)

// StateSnapshot represents a consistent read-only view of the application state for the UI.
type StateSnapshot struct {
	Testing       bool
	Phase         string
	PhaseMessage  string
	PingCompleted bool
	PhaseCurrent  int
	PhaseTotal    int
	CurrentIP     string
	CurrentSpeed  string
	Stats         models.TestStats
	Metrics       map[string]*metrics.Metric
	MissingFiles  []string
	FileStatuses  []FileStatusItem
	FilterMode    string
	SelectedDCs   []string
	TotalDCs      int
	BestLatencyMs float64
	AvgSpeedMbps  float64
	PeakSpeedMbps float64
	Timestamp     time.Time
}

// FileStatusItem describes the existence and size of a local data file.
type FileStatusItem struct {
	Name   string
	URL    string
	Exists bool
	Size   int64
}

// FailedDownloadItem reports a single file download failure during data update.
type FailedDownloadItem struct {
	Name         string
	Error        string
	KeptExisting bool
}

// UpdateDataResult summarizes the outcome of refreshing remote data files.
type UpdateDataResult struct {
	Message string
	Total   int
	Updated []string
	Failed  []FailedDownloadItem
	Success bool
}

// ColoSummaryItem aggregates prefix census and manual reference counts per datacenter.
type ColoSummaryItem struct {
	Code         string  `json:"code"`
	Count        int     `json:"count"`
	PureCount    int     `json:"pure_count"`
	NestedCount  int     `json:"nested_count"`
	PartialCount int     `json:"partial_count"`
	ManualCount  int     `json:"manual_count"`
	MinLatencyMs float64 `json:"min_latency_ms"`
}

// DataCenterOption represents a selectable datacenter and its current census/manual counts.
type DataCenterOption struct {
	Code         string
	Location     string
	Region       string
	FriendlyName string
	Selected     bool
	CensusCount  int
	ManualCount  int
	MinLatencyMs float64
}

// CensusSummary represents the prefix classification state for the active scope.
type CensusSummary struct {
	Domain      string
	IPType      string
	UseTLS      bool
	SourceTotal int
	CachedTotal int
	NestedTotal int
	ManualTotal int
	LastChecked time.Time
	Colos       []ColoSummaryItem
}

// ColoExportRecord represents an aggregated IP record for a datacenter export.
type ColoExportRecord struct {
	IP           string    `json:"ip"`
	Colo         string    `json:"colo"`
	Prefix       string    `json:"prefix,omitempty"`
	LocalPrefix  string    `json:"local_prefix,omitempty"`
	Sources      []string  `json:"sources"`
	Partial      bool      `json:"partial,omitempty"`
	MinLatencyMs float64   `json:"min_latency_ms,omitempty"`
	LastSeen     time.Time `json:"last_seen,omitempty"`
}

// ColoExportData holds the complete export payload for a single datacenter.
type ColoExportData struct {
	Colo         string             `json:"colo"`
	FriendlyColo string             `json:"friendly_colo"`
	Domain       string             `json:"domain"`
	IPType       string             `json:"ip_type"`
	UseTLS       bool               `json:"use_tls"`
	ExportedAt   time.Time          `json:"exported_at"`
	IPCount      int                `json:"ip_count"`
	PrefixCount  int                `json:"prefix_count"`
	IPs          []string           `json:"ips"`
	Prefixes     []string           `json:"prefixes"`
	Records      []ColoExportRecord `json:"records"`
}

// ManualIPVerifyRequest specifies input addresses and optional TLS override for manual IP checks.
type ManualIPVerifyRequest struct {
	Addresses string
	IPs       []string
	UseTLS    *bool
}

// ManualIPVerifyResult reports verification status for a single manual IP input.
type ManualIPVerifyResult struct {
	Input         string   `json:"input"`
	IP            string   `json:"ip,omitempty"`
	IPType        string   `json:"ip_type,omitempty"`
	Colo          string   `json:"colo,omitempty"`
	FriendlyColo  string   `json:"friendly_colo,omitempty"`
	LatencyMs     float64  `json:"latency_ms,omitempty"`
	Action        string   `json:"action"`
	InSource      bool     `json:"in_source"`
	NewPrefix     bool     `json:"new_prefix,omitempty"`
	PartialScope  bool     `json:"partial_scope"`
	SourcePrefix  string   `json:"source_prefix,omitempty"`
	LocalPrefix   string   `json:"local_prefix,omitempty"`
	ExistingColos []string `json:"existing_colos,omitempty"`
	Message       string   `json:"message"`
}

// ManualIPVerifyResponse aggregates manual IP verification outcomes.
type ManualIPVerifyResponse struct {
	Domain  string
	UseTLS  bool
	Results []ManualIPVerifyResult
	Summary map[string]int
}

// ManualIPView pairs a stored manual IP record with a human-readable datacenter label.
type ManualIPView struct {
	ManualIPRecord
	FriendlyColo string `json:"friendly_colo"`
}

// CustomPrefixView pairs a custom prefix record with a human-readable datacenter label.
type CustomPrefixView struct {
	Prefix       string `json:"prefix"`
	Colo         string `json:"colo,omitempty"`
	SampleIP     string `json:"sample_ip,omitempty"`
	FriendlyColo string `json:"friendly_colo,omitempty"`
}

// ManualIPListResponse returns saved manual IP records and custom prefixes for a scope.
type ManualIPListResponse struct {
	Domain         string
	IPType         string
	UseTLS         bool
	Records        []ManualIPView
	CustomPrefixes []CustomPrefixView
}

// ExportResultsOptions configures file export of speedtest results.
type ExportResultsOptions struct {
	Format        string
	SortBy        string
	Ascending     bool
	QualifiedOnly bool
}

// PerformanceMetricsSnapshot exposes metrics details when requested.
type PerformanceMetricsSnapshot struct {
	Stats         metrics.PerformanceStats
	SmoothedSpeed float64
}
