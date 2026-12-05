import { useId, useState } from 'react';
import type { FormState } from '../formState';
import type { CensusMode, ColoSummary, Datacenter } from '../types';
import { Field, NumberField, SelectField } from './Fields';

interface ConfigPanelProps {
    form: FormState;
    running: boolean;
    advancedOpen: boolean;
    onToggleAdvanced: () => void;
    onField: <K extends keyof FormState>(key: K, value: FormState[K]) => void;
    selectedDatacenters: string[];
    onToggleDatacenter: (code: string, checked: boolean) => void;
    onClearDatacenters: () => void;
    datacenters: Datacenter[];
    loadingDatacenters: boolean;
    coloMap: Map<string, ColoSummary>;
    censusSummary: string;
    censusBadges: ColoSummary[];
    missingCount: number;
    censusRunning: boolean;
    onStartCensus: (mode: CensusMode) => void;
    onClearCensus: () => void;
    onFocusVerify: () => void;
}

// 测试配置：常用参数直接可见，低频参数与机房粗检、下载地址收在「更多设置」里。
export function ConfigPanel({
    form,
    running,
    advancedOpen,
    onToggleAdvanced,
    onField,
    selectedDatacenters,
    onToggleDatacenter,
    onClearDatacenters,
    datacenters,
    loadingDatacenters,
    coloMap,
    censusSummary,
    censusBadges,
    missingCount,
    censusRunning,
    onStartCensus,
    onClearCensus,
    onFocusVerify,
}: ConfigPanelProps) {
    const [showAllDatacenters, setShowAllDatacenters] = useState(false);
    const advancedId = useId();
    const selectedMode = form.datacenterMode === 'selected';

    const workflowHint = selectedMode
        ? '分批 Ping 与机房查询同时推进，找到目标数量或地址耗尽后结束；可随时停止。'
        : '先筛选低延迟 IP，再勾选节点进行下载测速。';

    const visibleDatacenters = showAllDatacenters ? datacenters : datacenters.slice(0, 24);

    return (
        <section className="card" aria-labelledby="config-title">
            <div className="card-head">
                <div className="card-head-text">
                    <h2 className="card-title" id="config-title">
                        测试配置
                    </h2>
                    <p className="card-desc">常用参数已预设，可直接开始。</p>
                </div>
            </div>
            <div className="card-body">
                <div className="field-grid">
                    <SelectField
                        id="pingMethod"
                        label="Ping 方式"
                        value={form.pingMethod}
                        disabled={running}
                        onChange={(value) => onField('pingMethod', value)}
                        options={[
                            { value: 'icmp', label: 'ICMP Ping' },
                            { value: 'tcp', label: 'TCP Ping' },
                        ]}
                    />
                    <SelectField
                        id="ipType"
                        label="IP 类型"
                        value={form.ipType}
                        disabled={running}
                        onChange={(value) => onField('ipType', value)}
                        options={[
                            { value: 'ipv4', label: 'IPv4' },
                            { value: 'ipv6', label: 'IPv6' },
                        ]}
                    />
                    <NumberField
                        id="initialPingCount"
                        label={selectedMode ? '每轮读取 IP 数量' : '初筛 IP 数量'}
                        value={form.initialPingCount}
                        min={1}
                        max={1000}
                        disabled={running}
                        onChange={(value) => onField('initialPingCount', value)}
                    />
                    <NumberField
                        id="concurrentWorkers"
                        label="并发数"
                        value={form.concurrentWorkers}
                        min={1}
                        max={100}
                        disabled={running}
                        onChange={(value) => onField('concurrentWorkers', value)}
                    />
                </div>

                <div className="form-foot">
                    <p className="hint">{workflowHint}</p>
                    <button
                        type="button"
                        className="btn-link"
                        onClick={onToggleAdvanced}
                        aria-expanded={advancedOpen}
                        aria-controls={advancedId}
                    >
                        {advancedOpen ? '收起设置' : '更多设置'}
                    </button>
                </div>

                {advancedOpen && (
                    <div className="advanced" id={advancedId}>
                        <div className="advanced-section">
                            <div className="field-grid">
                                <NumberField
                                    id="longPingCandidates"
                                    label={selectedMode ? '每批长 Ping 验证数' : '长 Ping 候选数'}
                                    value={form.longPingCandidates}
                                    min={1}
                                    max={100}
                                    disabled={running}
                                    onChange={(value) => onField('longPingCandidates', value)}
                                />
                                <NumberField
                                    id="longPingCount"
                                    label="每 IP 长 Ping 次数"
                                    value={form.longPingCount}
                                    min={1}
                                    max={200}
                                    disabled={running}
                                    onChange={(value) => onField('longPingCount', value)}
                                />
                                <NumberField
                                    id="timeout"
                                    label="单次超时（秒）"
                                    value={form.timeout}
                                    min={1}
                                    max={300}
                                    disabled={running}
                                    onChange={(value) => onField('timeout', value)}
                                />
                                <NumberField
                                    id="downloadTime"
                                    label="下载时长（秒）"
                                    value={form.downloadTime}
                                    min={1}
                                    max={300}
                                    disabled={running}
                                    onChange={(value) => onField('downloadTime', value)}
                                />
                            </div>
                            <div className="field-grid" style={{ marginTop: 16 }}>
                                <NumberField
                                    id="initialPingProbes"
                                    label="初筛每 IP Ping 次数"
                                    value={form.initialPingProbes}
                                    min={1}
                                    max={10}
                                    disabled={running}
                                    onChange={(value) => onField('initialPingProbes', value)}
                                />
                                <NumberField
                                    id="bandwidth"
                                    label="期望下载带宽（Mbps）"
                                    value={form.bandwidth}
                                    min={0.1}
                                    max={10000}
                                    step="0.1"
                                    disabled={running}
                                    onChange={(value) => onField('bandwidth', value)}
                                />
                                <NumberField
                                    id="expectedServers"
                                    label="指定机房目标 IP 数"
                                    value={form.expectedServers}
                                    min={1}
                                    max={100}
                                    disabled={running}
                                    onChange={(value) => onField('expectedServers', value)}
                                />
                                <SelectField
                                    id="datacenterMode"
                                    label="数据中心筛选"
                                    value={form.datacenterMode}
                                    disabled={running}
                                    onChange={(value) => onField('datacenterMode', value)}
                                    options={[
                                        { value: 'all', label: '全部数据中心' },
                                        { value: 'selected', label: '指定数据中心' },
                                    ]}
                                />
                            </div>
                            <div style={{ marginTop: 16 }}>
                                <label className="check">
                                    <input
                                        type="checkbox"
                                        checked={form.useTLS}
                                        disabled={running}
                                        onChange={(event) => onField('useTLS', event.target.checked)}
                                    />
                                    TCP Ping 使用 TLS（443 端口）
                                </label>
                            </div>
                        </div>

                        {selectedMode && (
                            <div className="advanced-section">
                                <div className="advanced-title-row">
                                    <h3 className="advanced-title">选择数据中心</h3>
                                    <span className="hint">
                                        已选 <strong>{selectedDatacenters.length}</strong> 个
                                        {selectedDatacenters.length > 0 && (
                                            <>
                                                {' · '}
                                                <button type="button" className="btn-link" onClick={onClearDatacenters} disabled={running}>
                                                    清空选择
                                                </button>
                                            </>
                                        )}
                                    </span>
                                </div>

                                <div className="census-bar">
                                    <div className="census-info">
                                        <p>{censusSummary}</p>
                                        {censusBadges.length > 0 && (
                                            <div className="chip-row">
                                                {censusBadges.map((item) => (
                                                    <span className="chip" key={item.code}>
                                                        <strong>{item.code}</strong>
                                                        {item.count > 0 ? `${item.count} 段` : `参考 ${item.manual_count} IP`}
                                                    {item.nested_count > 0 ? ` · 嵌套 ${item.nested_count}` : ''}
                                                    {item.partial_count > 0 ? ` · 部分参考 ${item.partial_count}` : ''}
                                                        {item.min_latency_ms > 0 ? ` ${Math.round(item.min_latency_ms)} ms` : ''}
                                                    </span>
                                                ))}
                                            </div>
                                        )}
                                    </div>
                                    <div className="census-actions">
                                        <button type="button" className="btn btn-ghost btn-sm" onClick={() => onStartCensus('all')} disabled={running}>
                                            机房粗检分类
                                        </button>
                                        <button type="button" className="btn btn-ghost btn-sm" onClick={() => onStartCensus('missing')} disabled={running}>
                                            {missingCount > 0 ? `补扫未分类（${missingCount}）` : '补扫未分类'}
                                        </button>
                                        <button type="button" className="btn btn-ghost btn-sm" onClick={() => onStartCensus('deep')} disabled={running}>
                                            深挖嵌套（×3）
                                        </button>
                                        <button type="button" className="btn btn-ghost btn-sm" onClick={onClearCensus} disabled={running}>
                                            清空缓存
                                        </button>
                                        <button type="button" className="btn btn-ghost btn-sm" onClick={onFocusVerify}>
                                            验证已知 IP
                                        </button>
                                    </div>
                                </div>

                                {censusRunning && <p className="hint" style={{ marginTop: 8 }}>机房粗检进行中，完成后可继续选择。</p>}

                                <div className="dc-grid" role="group" aria-label="可选数据中心">
                                    {loadingDatacenters && datacenters.length === 0 ? (
                                        <p className="hint">正在加载机房列表…</p>
                                    ) : visibleDatacenters.length === 0 ? (
                                        <p className="hint">暂无机房信息，请先点击「更新数据」下载 colo.txt。</p>
                                    ) : (
                                        visibleDatacenters.map((dc) => {
                                            const info = coloMap.get(dc.code);
                                            const checked = selectedDatacenters.includes(dc.code);
                                            const badge = info
                                                ? info.count > 0
                                                    ? `${info.count} 段${info.nested_count > 0 ? ` · 含 ${info.nested_count} 嵌套` : ''}${info.partial_count > 0 ? ` · 含 ${info.partial_count} 参考` : ''}${info.manual_count > 0 && info.partial_count === 0 ? ` · 参考 ${info.manual_count} IP` : ''}`
                                                    : info.manual_count > 0
                                                      ? `参考 ${info.manual_count} IP`
                                                      : ''
                                                : '';
                                            return (
                                                <label className={`dc-item${checked ? ' is-checked' : ''}`} key={dc.code}>
                                                    <input
                                                        type="checkbox"
                                                        checked={checked}
                                                        disabled={running}
                                                        onChange={(event) => onToggleDatacenter(dc.code, event.target.checked)}
                                                    />
                                                    <span>
                                                        <span className="dc-code">
                                                            {dc.code}
                                                            {badge && <span className="badge badge-accent">{badge}</span>}
                                                        </span>
                                                        <span className="dc-location">{dc.location}</span>
                                                    </span>
                                                </label>
                                            );
                                        })
                                    )}
                                </div>
                                {datacenters.length > 24 && (
                                    <button type="button" className="btn-link" style={{ marginTop: 8 }} onClick={() => setShowAllDatacenters((v) => !v)}>
                                        {showAllDatacenters ? '只显示前 24 个' : `显示全部 ${datacenters.length} 个机房`}
                                    </button>
                                )}
                            </div>
                        )}

                        <div className="advanced-section">
                            <div className="advanced-title-row">
                                <h3 className="advanced-title">下载地址</h3>
                                <span className="hint">用于「更新数据」与下载测速</span>
                            </div>
                            <div className="field-grid">
                                {Object.entries(form.urls).map(([key, value]) => (
                                    <Field key={key} label={key} htmlFor={`url-${key}`}>
                                        <input
                                            className="control"
                                            id={`url-${key}`}
                                            type="text"
                                            value={value}
                                            disabled={running}
                                            placeholder="输入下载地址"
                                            onChange={(event) => onField('urls', { ...form.urls, [key]: event.target.value })}
                                        />
                                    </Field>
                                ))}
                            </div>
                        </div>
                    </div>
                )}
            </div>
        </section>
    );
}
