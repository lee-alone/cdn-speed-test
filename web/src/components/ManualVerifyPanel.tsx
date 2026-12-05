import { useRef, useState } from 'react';
import type { CustomPrefix, ManualRecord, ManualVerifyAction, ManualVerifyItem, ManualVerifySummary } from '../types';

interface ManualVerifyPanelProps {
    ipType: string;
    verifying: boolean;
    running: boolean;
    items: ManualVerifyItem[];
    summary: ManualVerifySummary | null;
    records: ManualRecord[];
    customPrefixes: CustomPrefix[];
    loading: boolean;
    filterByIPType: boolean;
    onVerify: (addresses: string) => void;
    onClear: () => void;
    onRefresh: () => void;
    onFilterByIPTypeChange: (value: boolean) => void;
    onRemoveRecord: (ip: string) => void;
    onClearRecords: () => void;
    onRemovePrefix: (prefix: string) => void;
    onSpeedTest: (ip: string) => void;
    onCopyIP: (ip: string, row: HTMLElement | null) => void;
    inputRef: React.RefObject<HTMLTextAreaElement | null>;
}

const ACTION_BADGE: Record<ManualVerifyAction, { label: string; tone: string }> = {
    added: { label: '新机房 · 已收录参考', tone: 'good' },
    updated: { label: '机房变更 · 已更新参考', tone: 'info' },
    unchanged: { label: '与本机一致 · 未改动', tone: 'neutral' },
    reverted: { label: '已回归主网段 · 移除旧参考', tone: 'neutral' },
    invalid: { label: '格式无效', tone: 'danger' },
    failed: { label: '验证失败', tone: 'danger' },
};

function scopeNote(record: ManualRecord): string {
    const existing = record.existing_colos?.length ? record.existing_colos.join('/') : '';
    if (record.in_source && record.source_prefix) {
        return existing
            ? `单 IP / 部分参考 · 所属网段 ${record.source_prefix}（原记录：${existing}）`
            : `单 IP / 部分参考 · 所属网段 ${record.source_prefix}`;
    }
    if (record.source_prefix) return `新发现扩展网段 ${record.source_prefix}（已加入下次扫描）`;
    return '网段外独立 IP（仅作单 IP 参考）';
}

function summaryText(summary: ManualVerifySummary | null, count: number): string {
    if (!summary) return `共 ${count} 项`;
    const parts: string[] = [];
    if (summary.added > 0) parts.push(`新增参考 ${summary.added} 条`);
    if (summary.updated > 0) parts.push(`更新 ${summary.updated} 条`);
    if (summary.unchanged > 0) parts.push(`一致未改动 ${summary.unchanged} 条`);
    if (summary.reverted > 0) parts.push(`回归主网段 ${summary.reverted} 条`);
    if (summary.failed > 0) parts.push(`失败 ${summary.failed} 条`);
    if (summary.invalid > 0) parts.push(`无效 ${summary.invalid} 条`);
    return parts.join(' · ') || `共 ${count} 项`;
}

// 已知机房 IP 验证：输入、验证结果、已收录的参考记录。
export function ManualVerifyPanel({
    ipType,
    verifying,
    running,
    items,
    summary,
    records,
    customPrefixes,
    loading,
    filterByIPType,
    onVerify,
    onClear,
    onRefresh,
    onFilterByIPTypeChange,
    onRemoveRecord,
    onClearRecords,
    onRemovePrefix,
    onSpeedTest,
    onCopyIP,
    inputRef,
}: ManualVerifyPanelProps) {
    const [input, setInput] = useState('');
    const [recordsOpen, setRecordsOpen] = useState(false);
    const toggleRef = useRef<HTMLButtonElement>(null);

    const toggleRecords = () => {
        const next = !recordsOpen;
        setRecordsOpen(next);
        if (next) onRefresh();
    };

    return (
        <section className="card" aria-labelledby="verify-title">
            <div className="card-head">
                <div className="card-head-text">
                    <h2 className="card-title" id="verify-title">
                        已知机房 IP 验证
                    </h2>
                    <p className="card-desc">
                        输入找到的已知机房 IP（支持多个，换行、空格或逗号分隔）并验证。与本机结果一致不改动，新机房会收录为单 IP / 部分参考。
                    </p>
                </div>
                <button
                    type="button"
                    ref={toggleRef}
                    className="btn btn-ghost btn-sm"
                    aria-expanded={recordsOpen}
                    aria-controls="records-panel"
                    onClick={toggleRecords}
                >
                    参考记录（{records.length}）
                </button>
            </div>

            <div className="card-body">
                <div className="verify-form">
                    <textarea
                        ref={inputRef}
                        className="control"
                        rows={2}
                        value={input}
                        placeholder="例如：104.18.32.99 或 2606:4700:1::1234"
                        aria-label="已知机房 IP 地址输入"
                        onChange={(event) => setInput(event.target.value)}
                    />
                    <div className="verify-actions">
                        <button
                            type="button"
                            className="btn btn-ghost"
                            onClick={() => {
                                setInput('');
                                onClear();
                            }}
                            disabled={verifying}
                        >
                            清空
                        </button>
                        <button
                            type="button"
                            className="btn btn-primary"
                            onClick={() => onVerify(input)}
                            disabled={verifying || running}
                        >
                            {verifying ? '验证中…' : '验证'}
                        </button>
                    </div>
                </div>

                {items.length > 0 && (
                    <div className="verify-results">
                        <div className="verify-summary">
                            <strong>本次验证结果</strong>
                            <span className="muted">{summaryText(summary, items.length)}</span>
                        </div>
                        <div className="verify-list">
                            {items.map((item, index) => {
                                const badge = ACTION_BADGE[item.action] ?? ACTION_BADGE.failed;
                                const ip = item.ip || item.input;
                                const canSpeedTest = Boolean(item.ip && item.colo && item.action !== 'failed' && item.action !== 'invalid');
                                return (
                                    <div className="verify-item" key={`${ip}-${index}`}>
                                        <div className="verify-item-main">
                                            <span className="mono">{ip}</span>
                                            {item.friendly_colo || item.colo ? (
                                                <span className="badge badge-accent">{item.friendly_colo || item.colo}</span>
                                            ) : null}
                                            {item.latency_ms ? <span className="muted">{item.latency_ms.toFixed(1)} ms</span> : null}
                                            <span className={`badge badge-${badge.tone}`}>{badge.label}</span>
                                        </div>
                                        <div className="verify-item-sub">
                                            <span>{item.message}</span>
                                            {canSpeedTest && (
                                                <button type="button" className="btn btn-ghost btn-sm" onClick={() => onSpeedTest(item.ip as string)} disabled={running}>
                                                    测速
                                                </button>
                                            )}
                                        </div>
                                    </div>
                                );
                            })}
                        </div>
                    </div>
                )}

                {recordsOpen && (
                    <div className="records-panel" id="records-panel">
                        <div className="toolbar" style={{ marginBottom: 12 }}>
                            <span className="hint">已收录的新机房参考（仅代表单 IP 或部分网段，指定机房优选时会自动优先验证）。</span>
                            <div className="toolbar-controls">
                                <label className="check">
                                    <input
                                        type="checkbox"
                                        checked={filterByIPType}
                                        onChange={(event) => onFilterByIPTypeChange(event.target.checked)}
                                    />
                                    仅看当前 IP 类型（{ipType.toUpperCase()}）
                                </label>
                                <div className="action-group">
                                    <button type="button" className="btn btn-ghost btn-sm" onClick={onRefresh} disabled={loading}>
                                        {loading ? '读取中…' : '刷新'}
                                    </button>
                                    <button type="button" className="btn btn-danger btn-sm" onClick={onClearRecords} disabled={running || records.length === 0}>
                                        清空当前参考
                                    </button>
                                </div>
                            </div>
                        </div>

                        {customPrefixes.length > 0 && (
                            <div className="prefix-bar">
                                <p className="hint">已保存的扩展扫描网段（下次全量 / 指定机房 / 粗检会一起扫描）：</p>
                                <div className="chip-row">
                                    {customPrefixes.map((cp) => (
                                        <span className="prefix-chip" key={cp.prefix}>
                                            <code>{cp.prefix}</code>
                                            {cp.friendly_colo || cp.colo ? <span className="hint">{cp.friendly_colo || cp.colo}</span> : null}
                                            <button
                                                type="button"
                                                className="chip-remove"
                                                onClick={() => onRemovePrefix(cp.prefix)}
                                                aria-label={`移除扩展网段 ${cp.prefix}`}
                                                title="移除该扩展扫描网段"
                                                disabled={running}
                                            >
                                                ×
                                            </button>
                                        </span>
                                    ))}
                                </div>
                            </div>
                        )}

                        {records.length === 0 ? (
                            <p className="empty">当前配置下暂无已保存的新机房参考 IP。</p>
                        ) : (
                            <div className="table-scroll" role="region" aria-label="参考记录，可横向滚动" tabIndex={0}>
                                <table className="table records-table">
                                    <thead>
                                        <tr>
                                            <th scope="col">IP 地址</th>
                                            <th scope="col">类型</th>
                                            <th scope="col">实测机房</th>
                                            <th scope="col" className="numeric">
                                                参考延迟
                                            </th>
                                            <th scope="col">参考范围说明</th>
                                            <th scope="col">操作</th>
                                        </tr>
                                    </thead>
                                    <tbody>
                                        {records.map((record) => (
                                            <tr key={record.ip}>
                                                <td>
                                                    <button
                                                        type="button"
                                                        className="ip-button"
                                                        title={`点击复制 ${record.ip}`}
                                                        onClick={(event) => onCopyIP(record.ip, event.currentTarget.closest('tr'))}
                                                    >
                                                        <span>{record.ip}</span>
                                                        <span className="ip-copy">复制</span>
                                                    </button>
                                                </td>
                                                <td>
                                                    <span className="badge badge-neutral">{(record.ip_type || '').toUpperCase()}</span>
                                                </td>
                                                <td>{record.friendly_colo || record.colo}</td>
                                                <td className="numeric">
                                                    {record.min_latency_ms ? `${record.min_latency_ms.toFixed(1)} ms` : '-'}
                                                </td>
                                                <td className="muted" style={{ whiteSpace: 'normal', maxWidth: 280 }}>
                                                    {scopeNote(record)}
                                                </td>
                                                <td>
                                                    <div className="row-actions">
                                                        <button type="button" className="btn btn-ghost btn-sm" onClick={() => onSpeedTest(record.ip)} disabled={running}>
                                                            测速
                                                        </button>
                                                        <button type="button" className="btn btn-ghost btn-sm" onClick={() => onVerify(record.ip)} disabled={verifying || running}>
                                                            重验
                                                        </button>
                                                        <button type="button" className="btn btn-danger btn-sm" onClick={() => onRemoveRecord(record.ip)} disabled={running}>
                                                            删除
                                                        </button>
                                                    </div>
                                                </td>
                                            </tr>
                                        ))}
                                    </tbody>
                                </table>
                            </div>
                        )}
                    </div>
                )}
            </div>
        </section>
    );
}
