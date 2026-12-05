import { useMemo, useState } from 'react';
import type { SortKey, SortOrder, SpeedTestResult } from '../types';
import {
    formatJitter,
    formatLatency,
    formatLoss,
    formatLossDetail,
    formatMinMax,
    formatPeak,
    formatSpeed,
    getStatusTone,
    isPingEligible,
    parseSpeed,
} from '../utils/format';
import { LatencyBar, SpeedBar } from './DataBars';

interface ResultsTableProps {
    results: SpeedTestResult[];
    loading: boolean;
    sort: SortKey;
    order: SortOrder;
    qualifiedOnly: boolean;
    selectedIPs: Set<string>;
    running: boolean;
    onSortChange: (value: SortKey) => void;
    onOrderChange: (value: SortOrder) => void;
    onQualifiedOnlyChange: (value: boolean) => void;
    onRefresh: () => void;
    onToggleIP: (ip: string, checked: boolean) => void;
    onToggleAll: (checked: boolean) => void;
    onCopyIP: (ip: string, row: HTMLElement | null) => void;
}

const SORT_OPTIONS: { value: SortKey; label: string }[] = [
    { value: 'stability', label: '综合稳定性' },
    { value: 'latency', label: '延迟' },
    { value: 'loss', label: '丢包率' },
    { value: 'jitter', label: '抖动' },
    { value: 'speed', label: '下载速度' },
    { value: 'datacenter', label: '数据中心' },
];

const ORDER_OPTIONS: { value: SortOrder; label: string }[] = [
    { value: 'desc', label: '优先显示最佳' },
    { value: 'asc', label: '反向排列' },
];

// 结果表格：排序与筛选控件在表格上方一行，窄屏下整表横向滚动。
export function ResultsTable({
    results,
    loading,
    sort,
    order,
    qualifiedOnly,
    selectedIPs,
    running,
    onSortChange,
    onOrderChange,
    onQualifiedOnlyChange,
    onRefresh,
    onToggleIP,
    onToggleAll,
    onCopyIP,
}: ResultsTableProps) {
    const [expanded, setExpanded] = useState<Set<string>>(new Set());

    const eligible = useMemo(() => results.filter(isPingEligible), [results]);
    const selectedEligible = useMemo(() => eligible.filter((r) => selectedIPs.has(r.IP)).length, [eligible, selectedIPs]);
    const allSelected = eligible.length > 0 && selectedEligible === eligible.length;

    // 数据条的刻度取当前列表里的最大值，筛选后条的长度随之重新标定。
    const maxLatency = useMemo(() => Math.max(0, ...results.map((r) => r.MaxLatencyMs || 0)), [results]);
    const maxSpeed = useMemo(() => Math.max(0, ...results.map((r) => parseSpeed(r) ?? 0)), [results]);

    const toggleExpanded = (ip: string) => {
        setExpanded((current) => {
            const next = new Set(current);
            if (next.has(ip)) next.delete(ip);
            else next.add(ip);
            return next;
        });
    };

    return (
        <section className="card" aria-labelledby="results-title">
            <div className="card-head">
                <div className="card-head-text">
                    <h2 className="card-title" id="results-title">
                        可用节点
                    </h2>
                    <p className="card-desc">
                        {results.length > 0
                            ? `共 ${results.length} 个节点${eligible.length > 0 ? `，已勾选 ${selectedEligible} 个用于下载测速` : ''}`
                            : '完成一次 Ping 测试后，结果会显示在这里。'}
                    </p>
                </div>
                <div className="toolbar-controls">
                    <select className="control" value={sort} onChange={(event) => onSortChange(event.target.value as SortKey)} aria-label="结果排序">
                        {SORT_OPTIONS.map((option) => (
                            <option key={option.value} value={option.value}>
                                {option.label}
                            </option>
                        ))}
                    </select>
                    <select className="control" value={order} onChange={(event) => onOrderChange(event.target.value as SortOrder)} aria-label="排序方向">
                        {ORDER_OPTIONS.map((option) => (
                            <option key={option.value} value={option.value}>
                                {option.label}
                            </option>
                        ))}
                    </select>
                    <div className="action-group">
                        <button type="button" className="btn btn-ghost btn-sm" onClick={onRefresh} disabled={loading}>
                            {loading ? '刷新中…' : '刷新'}
                        </button>
                        <button
                            type="button"
                            className="btn btn-ghost btn-sm"
                            onClick={() => onQualifiedOnlyChange(!qualifiedOnly)}
                            aria-pressed={qualifiedOnly}
                        >
                            仅显示优选节点
                        </button>
                    </div>
                </div>
            </div>

            <div className="card-body">
                {results.length === 0 ? (
                    <p className="empty">{qualifiedOnly ? '暂无优选节点。' : '完成一次 Ping 测试后，结果会显示在这里。'}</p>
                ) : (
                    <div className="table-scroll" role="region" aria-label="节点结果，可横向滚动" tabIndex={0}>
                        <table className="table results-table">
                            <caption className="sr-only">节点优选结果，点击 IP 可复制地址</caption>
                            <colgroup>
                                <col className="col-select" />
                                <col className="col-rank" />
                                <col className="col-ip" />
                                <col className="col-location" />
                                <col className="col-latency" />
                                <col className="col-loss" />
                                <col className="col-speed" />
                                <col className="col-status" />
                                <col className="col-details" />
                            </colgroup>
                            <thead>
                                <tr>
                                    <th scope="col" className="check-cell">
                                        <input
                                            type="checkbox"
                                            checked={allSelected}
                                            disabled={eligible.length === 0 || running}
                                            onChange={(event) => onToggleAll(event.target.checked)}
                                            aria-label="全选可测速节点"
                                        />
                                    </th>
                                    <th scope="col">排名</th>
                                    <th scope="col">IP 地址</th>
                                    <th scope="col">机房</th>
                                    <th scope="col" className="numeric">
                                        平均延迟
                                    </th>
                                    <th scope="col" className="numeric">
                                        丢包率
                                    </th>
                                    <th scope="col" className="numeric">
                                        下载速度
                                    </th>
                                    <th scope="col">状态</th>
                                    <th scope="col">
                                        <span className="sr-only">详细指标</span>
                                    </th>
                                </tr>
                            </thead>
                            <tbody>
                                {results.map((result) => {
                                    const eligibleRow = isPingEligible(result);
                                    const checked = eligibleRow && selectedIPs.has(result.IP);
                                    const isOpen = expanded.has(result.IP);
                                    const detailsId = `details-${result.IP.replace(/[^a-zA-Z0-9]/g, '-')}`;
                                    const speedKnown = parseSpeed(result) !== null;

                                    return (
                                        <ResultRows
                                            key={result.IP}
                                            result={result}
                                            eligible={eligibleRow}
                                            checked={checked}
                                            isOpen={isOpen}
                                            detailsId={detailsId}
                                            maxLatency={maxLatency}
                                            maxSpeed={maxSpeed}
                                            speedKnown={speedKnown}
                                            running={running}
                                            onToggleIP={onToggleIP}
                                            onToggleExpanded={toggleExpanded}
                                            onCopyIP={onCopyIP}
                                        />
                                    );
                                })}
                            </tbody>
                        </table>
                    </div>
                )}
            </div>
        </section>
    );
}

interface ResultRowsProps {
    result: SpeedTestResult;
    eligible: boolean;
    checked: boolean;
    isOpen: boolean;
    detailsId: string;
    maxLatency: number;
    maxSpeed: number;
    speedKnown: boolean;
    running: boolean;
    onToggleIP: (ip: string, checked: boolean) => void;
    onToggleExpanded: (ip: string) => void;
    onCopyIP: (ip: string, row: HTMLElement | null) => void;
}

// 单个节点的数据行与可展开的详情行。
function ResultRows({
    result,
    eligible,
    checked,
    isOpen,
    detailsId,
    maxLatency,
    maxSpeed,
    speedKnown,
    running,
    onToggleIP,
    onToggleExpanded,
    onCopyIP,
}: ResultRowsProps) {
    const ranked = result.Rank > 0;
    const rowClass = ranked ? 'row-ranked' : undefined;
    const method = (result.PingMethod || 'icmp').toUpperCase();

    return (
        <>
            <tr className={rowClass}>
                <td className="check-cell">
                    {eligible && (
                        <input
                            type="checkbox"
                            checked={checked}
                            disabled={running}
                            onChange={(event) => onToggleIP(result.IP, event.target.checked)}
                            aria-label={`选择 ${result.IP} 用于下载测速`}
                        />
                    )}
                </td>
                <td>{ranked ? <span className={`rank${result.Rank <= 3 ? ' rank-top' : ''}`}>#{result.Rank}</span> : <span className="hint">—</span>}</td>
                <td>
                    <button
                        type="button"
                        className="ip-button"
                        title={`${result.IP}，点击复制`}
                        aria-label={`复制 IP 地址 ${result.IP}`}
                        onClick={(event) => onCopyIP(result.IP, event.currentTarget.closest('tr'))}
                        onContextMenu={(event) => {
                            event.preventDefault();
                            onCopyIP(result.IP, event.currentTarget.closest('tr'));
                        }}
                    >
                        <span>{result.IP}</span>
                        <span className="ip-copy">复制</span>
                    </button>
                </td>
                <td className="col-location" title={result.DataCenter || undefined}>
                    {result.DataCenter || '-'}
                </td>
                <td className="numeric">
                    <div className="cell-measure">
                        <span>{formatLatency(result)}</span>
                        <LatencyBar result={result} max={maxLatency} />
                    </div>
                </td>
                <td className="numeric">{formatLoss(result)}</td>
                <td className="numeric">
                    <div className="cell-measure">
                        <span className={speedKnown ? 'metric-strong' : undefined}>{formatSpeed(result)}</span>
                        <SpeedBar result={result} max={maxSpeed} />
                    </div>
                </td>
                <td>
                    <span className={`badge badge-${getStatusTone(result.Status)}`}>{result.Status || '待测试'}</span>
                </td>
                <td>
                    <button
                        type="button"
                        className="btn-link"
                        aria-expanded={isOpen}
                        aria-controls={detailsId}
                        aria-label={`${result.IP} 的详细指标`}
                        onClick={() => onToggleExpanded(result.IP)}
                    >
                        {isOpen ? '收起' : '详情'}
                    </button>
                </td>
            </tr>
            <tr className="details-row" id={detailsId} hidden={!isOpen}>
                <td colSpan={9}>
                    <dl className="details-list">
                        <div>
                            <dt>Ping 方式</dt>
                            <dd>{method}</dd>
                        </div>
                        <div>
                            <dt>最小 / 最大延迟</dt>
                            <dd>{formatMinMax(result)}</dd>
                        </div>
                        <div>
                            <dt>网络抖动</dt>
                            <dd>{formatJitter(result)}</dd>
                        </div>
                        <div>
                            <dt>丢包率（成功 / 总计）</dt>
                            <dd>{formatLossDetail(result)}</dd>
                        </div>
                        <div>
                            <dt>峰值下载速度</dt>
                            <dd>{formatPeak(result)}</dd>
                        </div>
                        <div>
                            <dt>综合稳定性</dt>
                            <dd>{result.StabilityScore > 0 ? result.StabilityScore.toFixed(1) : '-'}</dd>
                        </div>
                    </dl>
                </td>
            </tr>
        </>
    );
}
