import type { SpeedTestResult } from '../types';

export type StatusTone = 'good' | 'info' | 'warn' | 'danger' | 'neutral';

// 可参与下载测速的节点：长 Ping 已完成，或已有测速结果。
export function isPingEligible(result: SpeedTestResult): boolean {
    return (
        result.Phase === 'ping_done' ||
        result.Status === 'Ping完成' ||
        result.Status === '已完成' ||
        result.Status === '低速'
    );
}

// 状态 → 语义色。状态文字始终随徽章一起出现，不靠颜色单独传达含义。
export function getStatusTone(status: string): StatusTone {
    if (!status) return 'neutral';
    if (status === '已完成' || status === 'Ping完成') return 'good';
    if (status === '测试中' || status === '测速中' || status.startsWith('长Ping中')) return 'info';
    if (status === '低速') return 'warn';
    if (['初筛完成', '待测试', '区域符合', '待确认', '区域不符', '机房未知'].includes(status)) return 'neutral';
    return 'danger';
}

export function formatLatency(result: SpeedTestResult): string {
    if (result.AvgLatencyMs > 0) return `${result.AvgLatencyMs.toFixed(2)} ms`;
    if (result.Latency && result.Latency !== 'timeout') return `${result.Latency} ms`;
    return '超时';
}

export function formatLoss(result: SpeedTestResult): string {
    return result.PingSent > 0 ? `${result.LossRate.toFixed(1)}%` : '-';
}

export function formatLossDetail(result: SpeedTestResult): string {
    return result.PingSent > 0
        ? `${result.LossRate.toFixed(1)}%（成功 ${result.PingSuccess} / 共 ${result.PingSent}）`
        : '-';
}

export function parseSpeed(result: SpeedTestResult): number | null {
    if (!result.Speed || result.Speed === '-' || result.Speed === 'timeout') return null;
    const value = Number.parseFloat(result.Speed);
    return Number.isFinite(value) ? value : null;
}

export function formatSpeed(result: SpeedTestResult): string {
    const speed = parseSpeed(result);
    if (speed !== null) return `${result.Speed} Mbps`;
    return result.Speed === 'timeout' ? '超时' : '未测速';
}

export function formatPeak(result: SpeedTestResult): string {
    return result.PeakSpeed > 0 ? `${result.PeakSpeed.toFixed(2)} Mbps` : '-';
}

export function formatMinMax(result: SpeedTestResult): string {
    return result.PingSuccess > 0
        ? `${result.MinLatencyMs.toFixed(1)} / ${result.MaxLatencyMs.toFixed(1)} ms`
        : '-';
}

export function formatJitter(result: SpeedTestResult): string {
    return result.PingSuccess > 0 ? `${result.JitterMs.toFixed(2)} ms` : '-';
}

// 延迟区间条：最小值到最大值一段，平均值一个圆点。
export interface LatencyRange {
    min: number;
    max: number;
    avg: number;
}

export function latencyRange(result: SpeedTestResult): LatencyRange | null {
    if (result.PingSuccess <= 0 || result.MaxLatencyMs <= 0) return null;
    const min = Math.max(0, result.MinLatencyMs);
    const max = Math.max(min, result.MaxLatencyMs);
    const avg = result.AvgLatencyMs > 0 ? Math.min(Math.max(result.AvgLatencyMs, min), max) : (min + max) / 2;
    return { min, max, avg };
}

export interface Summary {
    bestLatency: string;
    avgSpeed: string;
    peakSpeed: string;
}

export function computeSummary(results: SpeedTestResult[]): Summary {
    const latencies = results.filter((r) => r.AvgLatencyMs > 0).map((r) => r.AvgLatencyMs);
    const speeds = results.map(parseSpeed).filter((v): v is number => v !== null);
    const peaks = results.map((r) => r.PeakSpeed || 0).filter((v) => v > 0);

    return {
        bestLatency: latencies.length > 0 ? `${Math.min(...latencies).toFixed(2)} ms` : '- ms',
        avgSpeed:
            speeds.length > 0
                ? `${(speeds.reduce((a, b) => a + b, 0) / speeds.length).toFixed(2)} Mbps`
                : '- Mbps',
        peakSpeed: peaks.length > 0 ? `${Math.max(...peaks).toFixed(2)} Mbps` : '- Mbps',
    };
}

// 把数值映射到 0–100 的百分比，供数据条使用。
export function toPercent(value: number, max: number): number {
    if (max <= 0 || value <= 0) return 0;
    return Math.min(100, (value / max) * 100);
}

// 工作流阶段 → 阶段指示条的当前步骤。
// 服务端阶段名：idle / initial_ping / datacenter_search / datacenter_filter /
// long_ping / ranking / ping_completed / speed_test / completed / stopped / prefix_census
export type StageKey = 'screen' | 'longping' | 'rank' | 'speed';

export const STAGES: { key: StageKey; label: string }[] = [
    { key: 'screen', label: '初筛' },
    { key: 'longping', label: '长 Ping' },
    { key: 'rank', label: '排序' },
    { key: 'speed', label: '下载测速' },
];

export function stageFromPhase(phase: string, pingCompleted: boolean): StageKey | null {
    switch (phase) {
        case 'initial_ping':
        case 'datacenter_search':
        case 'datacenter_filter':
            return 'screen';
        case 'long_ping':
            return 'longping';
        case 'ranking':
            return 'rank';
        case 'speed_test':
            return 'speed';
        case 'ping_completed':
            return 'speed';
        default:
            return pingCompleted ? 'speed' : null;
    }
}

export function isCensusPhase(phase: string): boolean {
    return phase === 'prefix_census';
}
