import type { AppConfig, DatacenterMode, IPType, PingMethod, TestSettings } from './types';

// 界面表单的字段全部用字符串保存，用户清空输入框时不会立刻被纠正成 0。
export interface FormState {
    pingMethod: PingMethod;
    ipType: IPType;
    initialPingCount: string;
    concurrentWorkers: string;
    longPingCandidates: string;
    longPingCount: string;
    timeout: string;
    downloadTime: string;
    useTLS: boolean;
    initialPingProbes: string;
    bandwidth: string;
    expectedServers: string;
    datacenterMode: DatacenterMode;
    urls: Record<string, string>;
}

export const DEFAULT_FORM: FormState = {
    pingMethod: 'icmp',
    ipType: 'ipv4',
    initialPingCount: '100',
    concurrentWorkers: '10',
    longPingCandidates: '6',
    longPingCount: '20',
    timeout: '5',
    downloadTime: '10',
    useTLS: false,
    initialPingProbes: '3',
    bandwidth: '100',
    expectedServers: '3',
    datacenterMode: 'all',
    urls: {},
};

function toInt(value: string, fallback: number): number {
    const parsed = Number.parseInt(value, 10);
    return Number.isFinite(parsed) ? parsed : fallback;
}

function toFloat(value: string, fallback: number): number {
    const parsed = Number.parseFloat(value);
    return Number.isFinite(parsed) ? parsed : fallback;
}

// 把服务端配置填进表单；缺失字段回落到默认值。
export function formFromConfig(config: AppConfig): FormState {
    const t = config.test;
    const workers = t.concurrent_workers || config.advanced?.concurrent_workers || 10;
    return {
        pingMethod: t.ping_method === 'tcp' ? 'tcp' : 'icmp',
        ipType: t.ip_type === 'ipv6' ? 'ipv6' : 'ipv4',
        initialPingCount: String(t.initial_ping_count || 100),
        concurrentWorkers: String(workers),
        longPingCandidates: String(t.long_ping_candidates || 6),
        longPingCount: String(t.long_ping_count || 20),
        timeout: String(t.timeout || 5),
        downloadTime: String(t.download_time || 10),
        useTLS: Boolean(t.use_tls),
        initialPingProbes: String(t.initial_ping_probes || 3),
        bandwidth: String(t.bandwidth || 100),
        expectedServers: String(t.expected_servers || 3),
        datacenterMode: config.ui?.datacenter_filter === 'selected' ? 'selected' : 'all',
        urls: { ...(config.download?.urls || {}) },
    };
}

// 表单 → 服务端配置。数值解析失败时用与旧版一致的默认值，
// 最终是否合法由服务端 /api/config/validate 判定。
export function configFromForm(form: FormState, previous: AppConfig | null): AppConfig {
    const workers = toInt(form.concurrentWorkers, 10);
    const datacenterFilter = form.datacenterMode === 'selected' ? 'selected' : 'all';
    const urls: Record<string, string> = {};
    for (const [key, value] of Object.entries(form.urls)) {
        const trimmed = value.trim();
        if (trimmed) urls[key] = trimmed;
    }

    const test: TestSettings = {
        expected_servers: toInt(form.expectedServers, 3),
        use_tls: form.useTLS,
        ip_type: form.ipType,
        bandwidth: toFloat(form.bandwidth, 100),
        timeout: toInt(form.timeout, 5),
        download_time: toInt(form.downloadTime, 10),
        file_path: previous?.test.file_path || './',
        datacenter_filter: datacenterFilter,
        concurrent_workers: workers,
        sample_interval: previous?.test.sample_interval || 1,
        ping_method: form.pingMethod,
        initial_ping_count: toInt(form.initialPingCount, 100),
        initial_ping_probes: toInt(form.initialPingProbes, 3),
        long_ping_candidates: toInt(form.longPingCandidates, 6),
        long_ping_count: toInt(form.longPingCount, 20),
    };

    return {
        test,
        download: { urls },
        ui: {
            datacenter_filter: datacenterFilter,
            result_format: previous?.ui?.result_format || 'table',
            auto_refresh: previous?.ui?.auto_refresh ?? true,
            theme: previous?.ui?.theme || 'light',
        },
        advanced: {
            concurrent_workers: workers,
            log_level: previous?.advanced?.log_level || 'info',
            enable_metrics: previous?.advanced?.enable_metrics ?? true,
        },
    };
}
