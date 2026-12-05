import type { SpeedTestResult } from '../types';
import { latencyRange, parseSpeed, toPercent } from '../utils/format';

interface LatencyBarProps {
    result: SpeedTestResult;
    max: number;
}

// 延迟区间条：从 0 到当前列表最大延迟的刻度上，画出最小–最大区间与平均值圆点。
// 条本身不承载文字，数值在旁边的文字列与「详情」里。
export function LatencyBar({ result, max }: LatencyBarProps) {
    const range = latencyRange(result);
    if (!range || max <= 0) return null;

    const left = toPercent(range.min, max);
    const width = Math.max(0, toPercent(range.max, max) - left);
    const avg = toPercent(range.avg, max);
    const title = `最小 ${range.min.toFixed(1)} ms · 平均 ${range.avg.toFixed(1)} ms · 最大 ${range.max.toFixed(1)} ms`;

    return (
        <div className="bar" title={title} aria-hidden="true">
            <div className="bar-range" style={{ left: `${left}%`, width: `${width}%` }} />
            <div className="bar-dot" style={{ left: `${avg}%` }} />
        </div>
    );
}

interface SpeedBarProps {
    result: SpeedTestResult;
    max: number;
}

// 速度条：相对当前列表最高速度的比例。
export function SpeedBar({ result, max }: SpeedBarProps) {
    const speed = parseSpeed(result);
    if (speed === null || max <= 0) return null;

    return (
        <div className="bar" title={`${speed} Mbps`} aria-hidden="true">
            <div className="bar-fill" style={{ width: `${toPercent(speed, max)}%` }} />
        </div>
    );
}
