import { describe, expect, it } from 'vitest';
import type { SpeedTestResult } from '../types';
import {
    computeSummary,
    formatLatency,
    formatLoss,
    formatSpeed,
    getStatusTone,
    isPingEligible,
    latencyRange,
    parseSpeed,
    stageFromPhase,
    toPercent,
} from './format';

function result(overrides: Partial<SpeedTestResult> = {}): SpeedTestResult {
    return {
        IP: '104.18.32.99',
        Status: 'Ping完成',
        Phase: 'ping_done',
        PingMethod: 'icmp',
        Latency: '42.00',
        AvgLatencyMs: 42,
        MinLatencyMs: 38,
        MaxLatencyMs: 50,
        JitterMs: 3.2,
        LossRate: 0,
        PingSent: 20,
        PingSuccess: 20,
        StabilityScore: 91,
        Rank: 1,
        Speed: '-',
        DataCenter: 'Los Angeles (LAX)',
        PeakSpeed: 0,
        ...overrides,
    };
}

describe('isPingEligible', () => {
    it('接受长 Ping 完成与已有测速结果的节点', () => {
        expect(isPingEligible(result())).toBe(true);
        expect(isPingEligible(result({ Phase: 'completed', Status: '已完成' }))).toBe(true);
        expect(isPingEligible(result({ Phase: 'completed', Status: '低速' }))).toBe(true);
    });

    it('拒绝仍在初筛或已失效的节点', () => {
        expect(isPingEligible(result({ Phase: 'initial_ping', Status: '初筛完成' }))).toBe(false);
        expect(isPingEligible(result({ Phase: 'long_ping', Status: '长Ping中' }))).toBe(false);
        expect(isPingEligible(result({ Phase: 'initial_ping', Status: '无效' }))).toBe(false);
    });
});

describe('getStatusTone', () => {
    it('把状态映射到固定语义色', () => {
        expect(getStatusTone('已完成')).toBe('good');
        expect(getStatusTone('Ping完成')).toBe('good');
        expect(getStatusTone('测速中')).toBe('info');
        expect(getStatusTone('长Ping中 3/20')).toBe('info');
        expect(getStatusTone('低速')).toBe('warn');
        expect(getStatusTone('初筛完成')).toBe('neutral');
        expect(getStatusTone('')).toBe('neutral');
        expect(getStatusTone('无效')).toBe('danger');
        expect(getStatusTone('测速失败')).toBe('danger');
    });
});

describe('数值格式化', () => {
    it('延迟优先用平均值，其次用兼容字段', () => {
        expect(formatLatency(result())).toBe('42.00 ms');
        expect(formatLatency(result({ AvgLatencyMs: 0, Latency: '35.5' }))).toBe('35.5 ms');
        expect(formatLatency(result({ AvgLatencyMs: 0, Latency: 'timeout' }))).toBe('超时');
    });

    it('丢包率在没有探测记录时显示占位符', () => {
        expect(formatLoss(result({ LossRate: 12.34 }))).toBe('12.3%');
        expect(formatLoss(result({ PingSent: 0 }))).toBe('-');
    });

    it('速度区分未测速与超时', () => {
        expect(formatSpeed(result({ Speed: '88.5' }))).toBe('88.5 Mbps');
        expect(formatSpeed(result({ Speed: '-' }))).toBe('未测速');
        expect(formatSpeed(result({ Speed: 'timeout' }))).toBe('超时');
        expect(parseSpeed(result({ Speed: '88.5' }))).toBe(88.5);
        expect(parseSpeed(result({ Speed: 'timeout' }))).toBeNull();
    });
});

describe('latencyRange', () => {
    it('返回最小、最大与平均值', () => {
        expect(latencyRange(result())).toEqual({ min: 38, max: 50, avg: 42 });
    });

    it('平均值越界时夹在区间内', () => {
        expect(latencyRange(result({ AvgLatencyMs: 99 }))).toEqual({ min: 38, max: 50, avg: 50 });
        expect(latencyRange(result({ AvgLatencyMs: 1 }))).toEqual({ min: 38, max: 50, avg: 38 });
    });

    it('没有成功探测时返回空', () => {
        expect(latencyRange(result({ PingSuccess: 0 }))).toBeNull();
        expect(latencyRange(result({ MaxLatencyMs: 0 }))).toBeNull();
    });
});

describe('computeSummary', () => {
    it('汇总最优延迟、平均速度与峰值速度', () => {
        const summary = computeSummary([
            result({ AvgLatencyMs: 42, Speed: '80', PeakSpeed: 95 }),
            result({ IP: '104.18.32.100', AvgLatencyMs: 30, Speed: '120', PeakSpeed: 140 }),
            result({ IP: '104.18.32.101', AvgLatencyMs: 0, Speed: 'timeout', PeakSpeed: 0 }),
        ]);
        expect(summary).toEqual({ bestLatency: '30.00 ms', avgSpeed: '100.00 Mbps', peakSpeed: '140.00 Mbps' });
    });

    it('没有数据时返回占位符', () => {
        expect(computeSummary([])).toEqual({ bestLatency: '- ms', avgSpeed: '- Mbps', peakSpeed: '- Mbps' });
    });
});

describe('toPercent', () => {
    it('按最大值映射到 0–100 并封顶', () => {
        expect(toPercent(50, 200)).toBe(25);
        expect(toPercent(300, 200)).toBe(100);
        expect(toPercent(0, 200)).toBe(0);
        expect(toPercent(10, 0)).toBe(0);
    });
});

describe('stageFromPhase', () => {
    it('把服务端阶段映射到阶段指示条', () => {
        expect(stageFromPhase('initial_ping', false)).toBe('screen');
        expect(stageFromPhase('datacenter_search', false)).toBe('screen');
        expect(stageFromPhase('long_ping', false)).toBe('longping');
        expect(stageFromPhase('ranking', false)).toBe('rank');
        expect(stageFromPhase('speed_test', true)).toBe('speed');
        expect(stageFromPhase('ping_completed', true)).toBe('speed');
    });

    it('空闲、停止与粗检阶段不指示步骤', () => {
        expect(stageFromPhase('idle', false)).toBeNull();
        expect(stageFromPhase('stopped', false)).toBeNull();
        expect(stageFromPhase('prefix_census', false)).toBeNull();
        expect(stageFromPhase('completed', false)).toBeNull();
    });
});
