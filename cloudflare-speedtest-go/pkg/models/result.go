package models

// SpeedTestResult represents a single IP ping/speed test result
type SpeedTestResult struct {
	IP             string
	Status         string // 待测试, 初筛完成, 区域符合, 区域不符, 机房未知, 机房查询失败, 长Ping中, Ping完成, 测速中, 已完成, 低速, 无效
	Phase          string // initial_ping, datacenter_filter, long_ping, ping_done, speed_test, completed
	PingMethod     string // icmp or tcp
	Latency        string // ms (formatted average latency for compatibility)
	AvgLatencyMs   float64
	MinLatencyMs   float64
	MaxLatencyMs   float64
	JitterMs       float64
	LossRate       float64 // percentage (0-100)
	PingSent       int
	PingSuccess    int
	StabilityScore float64
	Rank           int
	Speed          string // Mbps
	DataCenter     string
	PeakSpeed      float64 // Mbps
}

// TestConfig holds the test configuration
type TestConfig struct {
	ExpectedServers int
	UseTLS          bool
	IPType          string // ipv4 or ipv6
	Bandwidth       float64
	Timeout         int
	DownloadTime    int
	FilePath        string
	SelectedDC      string
}

// TestStats holds testing statistics
type TestStats struct {
	Total         int
	Completed     int
	Qualified     int
	CurrentIP     string
	CurrentSpeed  string
	Phase         string // idle, initial_ping, datacenter_search, datacenter_filter, long_ping, ping_completed, speed_test, completed, stopped
	PhaseMessage  string
	PingCompleted bool
	PhaseCurrent  int
	PhaseTotal    int
}
