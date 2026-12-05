import type { TestStats } from '../types';
import { STAGES, stageFromPhase, toPercent, type StageKey } from '../utils/format';

interface OverviewProps {
    phase: string;
    phaseCurrent: number;
    phaseTotal: number;
    pingCompleted: boolean;
    running: boolean;
    stats: TestStats | null;
    progressText: string;
    bestLatency: string;
    avgSpeed: string;
    peakSpeed: string;
    missingFiles: string[];
}

// 运行概览：阶段指示、进度条与四个关键指标。
export function Overview({
    phase,
    phaseCurrent,
    phaseTotal,
    pingCompleted,
    running,
    stats,
    progressText,
    bestLatency,
    avgSpeed,
    peakSpeed,
    missingFiles,
}: OverviewProps) {
    const current = stageFromPhase(phase, pingCompleted);
    const currentIndex = current ? STAGES.findIndex((stage) => stage.key === current) : -1;
    const percent = phaseTotal > 0 ? toPercent(phaseCurrent, phaseTotal) : 0;
    const showProgress = running && phaseTotal > 0;

    const stageState = (index: number, key: StageKey): 'is-done' | 'is-active' | '' => {
        if (currentIndex < 0) return '';
        if (index < currentIndex) return 'is-done';
        // Ping 优选完成、等待下载测速时，四个阶段都算走完。
        if (index === currentIndex) return key === 'speed' && !running && pingCompleted ? 'is-done' : 'is-active';
        return '';
    };

    return (
        <section className="card overview" aria-label="运行概览">
            <ol className="stage-track" aria-label="测试阶段">
                {STAGES.map((stage, index) => (
                    <li
                        key={stage.key}
                        className={`stage ${stageState(index, stage.key)}`}
                        aria-current={stageState(index, stage.key) === 'is-active' ? 'step' : undefined}
                    >
                        <span className="stage-index">{index + 1}</span>
                        <span>{stage.label}</span>
                    </li>
                ))}
            </ol>

            {showProgress && (
                <div
                    className="progress"
                    role="progressbar"
                    aria-valuemin={0}
                    aria-valuemax={phaseTotal}
                    aria-valuenow={phaseCurrent}
                    aria-label="当前阶段进度"
                >
                    <div className="progress-bar" style={{ width: `${percent}%` }} />
                </div>
            )}

            <div className="metrics">
                <div className="metric">
                    <div className="metric-label">阶段进度</div>
                    <div className="metric-value">
                        {progressText}
                        {stats && stats.Total > 0 && <small>共 {stats.Total} 个</small>}
                    </div>
                </div>
                <div className="metric">
                    <div className="metric-label">最优平均延迟</div>
                    <div className="metric-value">{bestLatency}</div>
                </div>
                <div className="metric">
                    <div className="metric-label">平均下载速度</div>
                    <div className="metric-value">{avgSpeed}</div>
                </div>
                <div className="metric">
                    <div className="metric-label">峰值下载速度</div>
                    <div className="metric-value">{peakSpeed}</div>
                </div>
            </div>

            {missingFiles.length > 0 ? (
                <p className="file-note file-note-warn">
                    缺少数据文件：{missingFiles.join('、')}。点击「更新数据」下载后再开始测试。
                </p>
            ) : (
                <p className="file-note file-note-ok">所有数据文件已就绪。</p>
            )}
        </section>
    );
}
