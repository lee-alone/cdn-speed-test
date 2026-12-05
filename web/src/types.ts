// 与 Go 服务端返回的 JSON 严格对应的类型定义。
// 字段名与 internal/server、pkg/models 中的 json tag 一致。

export type IPType = 'ipv4' | 'ipv6';
export type PingMethod = 'icmp' | 'tcp';
export type DatacenterMode = 'all' | 'selected';
export type SortKey = 'stability' | 'latency' | 'loss' | 'jitter' | 'speed' | 'datacenter';
export type SortOrder = 'asc' | 'desc';
export type ExportFormat = 'csv' | 'json' | 'txt';
export type CensusMode = 'all' | 'missing' | 'deep';

export interface TestSettings {
    expected_servers: number;
    use_tls: boolean;
    ip_type: IPType;
    bandwidth: number;
    timeout: number;
    download_time: number;
    file_path: string;
    datacenter_filter: DatacenterMode;
    concurrent_workers: number;
    sample_interval: number;
    ping_method: PingMethod;
    initial_ping_count: number;
    initial_ping_probes: number;
    long_ping_candidates: number;
    long_ping_count: number;
}

export interface UIConfig {
    datacenter_filter: DatacenterMode;
    result_format: 'table' | 'json' | 'csv';
    auto_refresh: boolean;
    theme: 'light' | 'dark' | 'auto';
}

export interface AdvancedConfig {
    concurrent_workers: number;
    log_level: 'debug' | 'info' | 'warn' | 'error';
    enable_metrics: boolean;
}

export interface AppConfig {
    test: TestSettings;
    download: { urls: Record<string, string> };
    ui: UIConfig;
    advanced: AdvancedConfig;
}

export interface SpeedTestResult {
    IP: string;
    Status: string;
    Phase: string;
    PingMethod: string;
    Latency: string;
    AvgLatencyMs: number;
    MinLatencyMs: number;
    MaxLatencyMs: number;
    JitterMs: number;
    LossRate: number;
    PingSent: number;
    PingSuccess: number;
    StabilityScore: number;
    Rank: number;
    Speed: string;
    DataCenter: string;
    PeakSpeed: number;
}

export interface TestStats {
    Total: number;
    Completed: number;
    Qualified: number;
    CurrentIP: string;
    CurrentSpeed: string;
    Phase: string;
    PhaseMessage: string;
    PingCompleted: boolean;
    PhaseCurrent: number;
    PhaseTotal: number;
}

export interface TestStatus {
    testing: boolean;
    timestamp: string;
    missing_files: string[] | null;
    phase: string;
    phase_message: string;
    ping_completed: boolean;
    phase_current: number;
    phase_total: number;
}

export interface Datacenter {
    code: string;
    location: string;
    region: string;
}

export interface DatacentersResponse {
    datacenters: Datacenter[];
    count: number;
    filter_mode: DatacenterMode;
    selected: string[];
}

export interface ColoSummary {
    code: string;
    count: number;
    pure_count: number;
    nested_count: number;
    partial_count: number;
    manual_count: number;
    min_latency_ms: number;
}

export interface CensusResponse {
    domain: string;
    ip_type: IPType;
    use_tls: boolean;
    source_total: number;
    cached_total: number;
    nested_total: number;
    manual_total: number;
    colos: ColoSummary[];
    last_checked?: string;
}

export interface UpdateDataFailure {
    name: string;
    error: string;
    kept_existing: boolean;
}

export interface UpdateDataResponse {
    message: string;
    total: number;
    updated: string[];
    failed: UpdateDataFailure[];
    success: boolean;
}

export type ManualVerifyAction = 'added' | 'updated' | 'unchanged' | 'reverted' | 'invalid' | 'failed';

export interface ManualVerifyItem {
    input: string;
    ip?: string;
    ip_type?: IPType;
    colo?: string;
    friendly_colo?: string;
    latency_ms?: number;
    action: ManualVerifyAction;
    in_source: boolean;
    new_prefix?: boolean;
    partial_scope: boolean;
    source_prefix?: string;
    existing_colos?: string[];
    message: string;
}

export interface ManualVerifySummary {
    total: number;
    added: number;
    updated: number;
    unchanged: number;
    reverted: number;
    failed: number;
    invalid: number;
}

export interface ManualVerifyResponse {
    domain: string;
    use_tls: boolean;
    results: ManualVerifyItem[];
    summary: ManualVerifySummary;
}

export interface ManualRecord {
    ip: string;
    colo: string;
    domain: string;
    tls: boolean;
    ip_type: IPType;
    source_prefix?: string;
    in_source: boolean;
    partial_scope: boolean;
    existing_colos?: string[];
    min_latency_ms?: number;
    verified_at: string;
    created_at: string;
    friendly_colo: string;
}

export interface CustomPrefix {
    prefix: string;
    ip_type: IPType;
    colo?: string;
    sample_ip?: string;
    created_at: string;
    friendly_colo?: string;
}

export interface ManualIPsResponse {
    domain: string;
    ip_type: string;
    use_tls: boolean;
    records: ManualRecord[];
    count: number;
    custom_prefixes: CustomPrefix[];
}

export interface ValidateConfigResponse {
    valid: boolean;
    error?: string;
    message?: string;
}

export interface SortedResultsResponse {
    results: SpeedTestResult[];
    sort_by: string;
    ascending: boolean;
    count: number;
}

export interface QualifiedResultsResponse {
    results: SpeedTestResult[];
    count: number;
}
