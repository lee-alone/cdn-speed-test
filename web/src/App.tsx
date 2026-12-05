import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { api } from './api';
import { ActionBar } from './components/ActionBar';
import { ConfigPanel } from './components/ConfigPanel';
import { ExportDialog } from './components/ExportDialog';
import { ManualVerifyPanel } from './components/ManualVerifyPanel';
import { Overview } from './components/Overview';
import { ResultsTable } from './components/ResultsTable';
import { TopBar } from './components/TopBar';
import type { FormState } from './formState';
import { useCensus } from './hooks/useCensus';
import { useConfig } from './hooks/useConfig';
import { useDialogs } from './hooks/useDialogs';
import { useManualVerify } from './hooks/useManualVerify';
import { useResults } from './hooks/useResults';
import { canStartDownload, useSession } from './hooks/useSession';
import { useTheme } from './hooks/useTheme';
import type { CensusMode, DatacenterMode, ExportFormat, SortKey, SortOrder, SpeedTestResult } from './types';
import { computeSummary, isPingEligible } from './utils/format';

function errorText(error: unknown): string {
    return error instanceof Error ? error.message : '请求失败';
}

// 把文本复制到剪贴板；非安全上下文下回落到隐藏文本框。
async function writeClipboard(text: string): Promise<void> {
    if (navigator.clipboard && window.isSecureContext) {
        await navigator.clipboard.writeText(text);
        return;
    }
    const textarea = document.createElement('textarea');
    textarea.value = text;
    textarea.style.position = 'fixed';
    textarea.style.opacity = '0';
    document.body.appendChild(textarea);
    textarea.select();
    document.execCommand('copy');
    textarea.remove();
}

export default function App() {
    const dialogs = useDialogs();
    const { theme, toggleTheme } = useTheme();
    const config = useConfig();
    const { form, updateField } = config;
    const [configLoaded, setConfigLoaded] = useState(false);
    const census = useCensus(form.ipType, form.useTLS, configLoaded);
    const results = useResults();
    const manual = useManualVerify(form.ipType, form.useTLS, configLoaded);

    const [ready, setReady] = useState(false);
    const [starting, setStarting] = useState(false);
    const [updating, setUpdating] = useState(false);
    const [advancedOpen, setAdvancedOpen] = useState(false);
    const [exportOpen, setExportOpen] = useState(false);
    const [selectedIPs, setSelectedIPs] = useState<Set<string>>(new Set());
    const [selectedDatacenters, setSelectedDatacenters] = useState<string[]>([]);
    const selectionTouched = useRef(false);
    const initStarted = useRef(false);
    const verifyInputRef = useRef<HTMLTextAreaElement>(null);

    // 未手动改动过勾选时，默认勾选排名靠前的节点。
    const syncSelection = useCallback((list: SpeedTestResult[]) => {
        if (selectionTouched.current) return;
        setSelectedIPs(
            new Set(list.filter((r) => r.Rank > 0 && (r.Phase === 'ping_done' || r.Status === 'Ping完成')).map((r) => r.IP)),
        );
    }, []);

    const refreshResults = useCallback(async () => {
        const list = await results.refresh();
        if (list) syncSelection(list);
    }, [results, syncSelection]);

    const handleStop = useCallback(async () => {
        try {
            await api.stopTest();
            await session.settle('正在停止并保留已完成的节点…');
        } catch (error) {
            console.error('停止失败:', error);
        }
    }, []);

    const session = useSession({
        onPoll: async (status, current) => {
            if (current.censusRunning) {
                await census.refreshCensus();
            } else {
                await refreshResults();
            }
            if (!status.testing) await census.refreshCensus();
        },
        onSearchSettled: () => results.setQualifiedOnly(true),
        onWatchdog: () => {
            dialogs.notice('测试超时', ['已自动停止。请检查网络连接或调整配置后重试。'], 'warn');
            void handleStop();
        },
    });

    // 第一步：读取服务端配置。
    useEffect(() => {
        void config.load().then((loaded) => setConfigLoaded(Boolean(loaded)));
    }, []);

    // 第二步：配置就绪后读取机房、粗检、参考记录、结果与运行状态。
    useEffect(() => {
        if (!configLoaded || initStarted.current) return;
        initStarted.current = true;
        void (async () => {
            const data = await census.loadDatacenters();
            let mode: DatacenterMode = form.datacenterMode;
            if (data) {
                mode = data.filter_mode === 'selected' ? 'selected' : 'all';
                updateField('datacenterMode', mode);
                setSelectedDatacenters(data.selected || []);
            }
            // 粗检摘要与参考记录由各自的 hook 在配置就绪后自动读取。
            await refreshResults();

            const status = await session.sync();
            if (status?.testing) {
                const censusRunning = status.phase === 'prefix_census';
                const searchPending = ['datacenter_search', 'long_ping'].includes(status.phase) && mode === 'selected';
                session.begin({
                    kind: censusRunning ? 'census' : status.phase === 'speed_test' ? 'download' : 'ping',
                    statusText: status.phase_message || '测试进行中…',
                    continuous: censusRunning || searchPending,
                    searchPending,
                    censusRunning,
                });
            } else if (status && mode === 'selected' && ['ping_completed', 'stopped', 'completed'].includes(status.phase)) {
                results.setQualifiedOnly(true);
                await refreshResults();
            }
            setReady(true);
        })();
    }, [configLoaded]);

    const busy = session.running || starting;

    const handleField = useCallback(
        <K extends keyof FormState>(key: K, value: FormState[K]) => {
            updateField(key, value);
            if (key === 'datacenterMode' && value === 'selected') void census.loadDatacenters();
        },
        [updateField, census],
    );

    const handleStartPing = useCallback(async () => {
        if (busy) return;
        setStarting(true);
        session.announce('正在保存配置…');
        try {
            await config.persist(selectedDatacenters);
            selectionTouched.current = false;
            setSelectedIPs(new Set());
            results.setResults([]);
            results.setQualifiedOnly(false);
            const searchPending = form.datacenterMode === 'selected';
            await api.startTest();
            session.begin({
                kind: 'ping',
                statusText: '正在准备 Ping 优选…',
                continuous: searchPending,
                searchPending,
            });
        } catch (error) {
            session.announce('启动失败');
            dialogs.notice('启动 Ping 优选失败', [errorText(error)], 'danger');
        } finally {
            setStarting(false);
        }
    }, [busy, config, selectedDatacenters, results, form.datacenterMode, session, dialogs]);

    const handleDownload = useCallback(
        async (ips: string[]) => {
            if (busy) return;
            if (ips.length === 0) {
                dialogs.notice('没有可测速的节点', ['请先完成 Ping 优选，并至少勾选一个节点。'], 'warn');
                return;
            }
            const statusText = `准备对 ${ips.length} 个 IP 进行串行下载测速…`;
            setStarting(true);
            session.announce(statusText);
            try {
                await api.startDownloadTest(ips);
                session.begin({ kind: 'download', statusText });
            } catch (error) {
                session.announce('下载测速启动失败');
                dialogs.notice('启动下载测速失败', [errorText(error)], 'danger');
            } finally {
                setStarting(false);
            }
        },
        [busy, session, dialogs],
    );

    const handleStartCensus = useCallback(
        async (mode: CensusMode) => {
            if (busy) return;
            setStarting(true);
            session.announce('正在准备机房粗检…');
            try {
                await config.persist(selectedDatacenters, { applyFilter: false });
                await census.startCensus(mode);
                session.begin({
                    kind: 'census',
                    statusText: '正在准备机房粗检…',
                    continuous: true,
                    censusRunning: true,
                });
            } catch (error) {
                session.announce('粗检启动失败');
                dialogs.notice('启动机房粗检失败', [errorText(error)], 'danger');
            } finally {
                setStarting(false);
            }
        },
        [busy, config, selectedDatacenters, census, session, dialogs],
    );

    const handleClearCensus = useCallback(async () => {
        if (busy) return;
        try {
            await config.persist(selectedDatacenters, { validate: false, applyFilter: false, save: false });
            await census.clearCensus();
            await census.refreshCensus();
            dialogs.toast('已清理当前网段粗检缓存');
        } catch (error) {
            dialogs.notice('清理粗检缓存失败', [errorText(error)], 'danger');
        }
    }, [busy, config, selectedDatacenters, census, dialogs]);

    const handleUpdateData = useCallback(async () => {
        setUpdating(true);
        try {
            const data = await api.updateData();
            await session.sync();
            if (data.updated.includes('colo.txt')) {
                const dc = await census.loadDatacenters(true);
                if (dc) {
                    updateField('datacenterMode', dc.filter_mode === 'selected' ? 'selected' : 'all');
                    setSelectedDatacenters(dc.selected || []);
                }
            }
            if (data.failed.length === 0) {
                dialogs.toast(`数据更新成功（${data.updated.length} 个文件）`, 'good');
                dialogs.notice(data.message, ['已更新文件：', ...data.updated.map((name) => `· ${name}`)], 'good');
            } else {
                const lines = data.failed.map(
                    (item) => `· ${item.name}（${item.kept_existing ? '已保留原文件' : '本地无原文件'}）：${item.error || '下载失败'}`,
                );
                if (data.updated.length > 0) lines.push('已成功更新：', ...data.updated.map((name) => `· ${name}`));
                dialogs.notice(data.message, lines, 'warn');
            }
        } catch (error) {
            dialogs.notice('更新失败', ['已保留原有文件。', errorText(error)], 'danger');
        } finally {
            setUpdating(false);
        }
    }, [session, census, updateField, dialogs]);

    const handleClearResults = useCallback(async () => {
        try {
            await api.clearResults();
            selectionTouched.current = false;
            setSelectedIPs(new Set());
            results.setResults([]);
            session.reset();
            await census.refreshCensus();
        } catch (error) {
            dialogs.notice('清空结果失败', [errorText(error)], 'danger');
        }
    }, [results, session, census, dialogs]);

    const handleExport = useCallback(
        async (format: ExportFormat, sort: SortKey, order: SortOrder) => {
            try {
                const response = await fetch(api.getExportUrl(format, sort, order, results.qualifiedOnly));
                if (!response.ok) throw new Error(`导出失败（HTTP ${response.status}）`);
                const blob = await response.blob();
                const url = URL.createObjectURL(blob);
                const link = document.createElement('a');
                link.href = url;
                link.download = `cloudflare-speedtest-${new Date().toISOString().slice(0, 19).replace(/:/g, '-')}.${format}`;
                document.body.appendChild(link);
                link.click();
                link.remove();
                URL.revokeObjectURL(url);
                setExportOpen(false);
                dialogs.toast('已开始下载导出文件', 'good');
            } catch (error) {
                dialogs.notice('导出失败', [errorText(error)], 'danger');
            }
        },
        [results.qualifiedOnly, dialogs],
    );

    const handleCopyIP = useCallback(
        async (ip: string, row: HTMLElement | null) => {
            try {
                await writeClipboard(ip);
                if (row) {
                    row.classList.add('row-copied');
                    window.setTimeout(() => row.classList.remove('row-copied'), 800);
                }
                dialogs.toast(`已复制 IP：${ip}`);
            } catch (error) {
                dialogs.notice('复制失败', [errorText(error)], 'danger');
            }
        },
        [dialogs],
    );

    const handleToggleIP = useCallback((ip: string, checked: boolean) => {
        selectionTouched.current = true;
        setSelectedIPs((current) => {
            const next = new Set(current);
            if (checked) next.add(ip);
            else next.delete(ip);
            return next;
        });
    }, []);

    const handleToggleAll = useCallback(
        (checked: boolean) => {
            selectionTouched.current = true;
            setSelectedIPs(checked ? new Set(results.results.filter(isPingEligible).map((r) => r.IP)) : new Set());
        },
        [results.results],
    );

    const handleVerify = useCallback(
        async (addresses: string) => {
            const verified = await manual.verify(addresses);
            if (verified) await Promise.all([manual.refresh(), census.refreshCensus()]);
        },
        [manual, census],
    );

    const handleSpeedTestIP = useCallback(
        (ip: string) => {
            results.setQualifiedOnly(false);
            void handleDownload([ip]);
        },
        [results, handleDownload],
    );

    const eligibleIPs = useMemo(() => results.results.filter(isPingEligible).map((r) => r.IP), [results.results]);
    const downloadTargets = selectedIPs.size > 0 ? eligibleIPs.filter((ip) => selectedIPs.has(ip)) : eligibleIPs;
    const showDownload = canStartDownload(session, results.results);
    const summary = useMemo(() => computeSummary(results.results), [results.results]);

    const progressText =
        session.phaseTotal > 0
            ? `${session.phaseCurrent}/${session.phaseTotal}`
            : session.stats && session.stats.Total > 0
              ? `${session.stats.Completed}/${session.stats.Total}`
              : '0/0';

    const censusSummary = useMemo(() => {
        const c = census.census;
        if (!c) return '正在读取机房粗检信息…';
        const scope = `${c.ip_type.toUpperCase()}（${c.use_tls ? 'TLS' : 'HTTP'}）`;
        const manualHint = c.manual_total > 0 ? `，含 ${c.manual_total} 条单 IP / 部分参考` : '';
        if (c.cached_total > 0) {
            const nested = c.nested_total > 0 ? `（含 ${c.nested_total} 个嵌套多机房网段）` : '';
            return `当前 ${scope} 已分类 ${c.cached_total}/${c.source_total || c.cached_total} 个网段${nested}${manualHint}，共发现 ${c.colos.length} 个机房。`;
        }
        if (c.manual_total > 0) return `当前 ${scope} 尚未进行网段粗检；已收录 ${c.manual_total} 条手动验证的新机房参考。`;
        return `尚未对当前 ${scope} 进行机房粗检；每个网段仅抽检 1 个随机 IP 以定位非 LAX 机房。`;
    }, [census.census]);

    if (config.loadError) {
        return (
            <main className="app">
                <div className="card">
                    <div className="card-body">
                        <h2 className="card-title">无法连接到测速服务</h2>
                        <p className="card-desc" style={{ marginTop: 8 }}>
                            {config.loadError}
                        </p>
                        <button type="button" className="btn btn-primary" style={{ marginTop: 16 }} onClick={() => void config.load()}>
                            重试
                        </button>
                    </div>
                </div>
            </main>
        );
    }

    return (
        <main className="app">
            <TopBar statusText={session.statusText} running={session.running} theme={theme} onToggleTheme={toggleTheme} />

            <div className="stack">
                <ConfigPanel
                    form={form}
                    running={busy}
                    advancedOpen={advancedOpen}
                    onToggleAdvanced={() => setAdvancedOpen((open) => !open)}
                    onField={handleField}
                    selectedDatacenters={selectedDatacenters}
                    onToggleDatacenter={(code, checked) =>
                        setSelectedDatacenters((current) => (checked ? [...current, code] : current.filter((item) => item !== code)))
                    }
                    onClearDatacenters={() => setSelectedDatacenters([])}
                    datacenters={census.datacenters}
                    loadingDatacenters={census.loadingDatacenters}
                    coloMap={census.coloMap}
                    censusSummary={censusSummary}
                    censusBadges={(census.census?.colos || []).slice(0, 12)}
                    missingCount={census.missingCount}
                    censusRunning={session.censusRunning}
                    onStartCensus={(mode) => void handleStartCensus(mode)}
                    onClearCensus={() => void handleClearCensus()}
                    onFocusVerify={() => {
                        verifyInputRef.current?.scrollIntoView({ behavior: 'smooth', block: 'center' });
                        verifyInputRef.current?.focus();
                    }}
                />

                <ActionBar
                    running={busy}
                    canDownload={showDownload}
                    downloadCount={downloadTargets.length}
                    updating={updating}
                    onStart={() => void handleStartPing()}
                    onDownload={() => void handleDownload(downloadTargets)}
                    onStop={() => void handleStop()}
                    onUpdate={() => void handleUpdateData()}
                    onExport={() => setExportOpen(true)}
                    onClear={() => void handleClearResults()}
                />

                <Overview
                    phase={session.phase}
                    phaseCurrent={session.phaseCurrent}
                    phaseTotal={session.phaseTotal}
                    pingCompleted={session.pingCompleted}
                    running={session.running}
                    stats={session.stats}
                    progressText={progressText}
                    bestLatency={summary.bestLatency}
                    avgSpeed={summary.avgSpeed}
                    peakSpeed={summary.peakSpeed}
                    missingFiles={session.missingFiles}
                />

                <ResultsTable
                    results={results.results}
                    loading={results.loading}
                    sort={results.sort}
                    order={results.order}
                    qualifiedOnly={results.qualifiedOnly}
                    selectedIPs={selectedIPs}
                    running={busy}
                    onSortChange={results.changeSort}
                    onOrderChange={results.changeOrder}
                    onQualifiedOnlyChange={results.changeQualifiedOnly}
                    onRefresh={() => void refreshResults()}
                    onToggleIP={handleToggleIP}
                    onToggleAll={handleToggleAll}
                    onCopyIP={(ip, row) => void handleCopyIP(ip, row)}
                />

                <ManualVerifyPanel
                    ipType={form.ipType}
                    verifying={manual.verifying}
                    running={busy}
                    items={manual.verifyItems}
                    summary={manual.verifySummary}
                    records={manual.records}
                    customPrefixes={manual.customPrefixes}
                    loading={manual.loading}
                    filterByIPType={manual.filterByIPType}
                    onVerify={(addresses) => void handleVerify(addresses)}
                    onClear={manual.clearVerify}
                    onRefresh={() => void manual.refresh()}
                    onFilterByIPTypeChange={manual.changeFilterByIPType}
                    onRemoveRecord={(ip) => void manual.removeRecord(ip)}
                    onClearRecords={() => void manual.clearRecords()}
                    onRemovePrefix={(prefix) => void manual.removePrefix(prefix)}
                    onSpeedTest={handleSpeedTestIP}
                    onCopyIP={(ip, row) => void handleCopyIP(ip, row)}
                    inputRef={verifyInputRef}
                />

                {!ready && <p className="hint" role="status">正在读取测速数据…</p>}
            </div>

            {exportOpen && (
                <ExportDialog
                    sort={results.sort}
                    order={results.order}
                    qualifiedOnly={results.qualifiedOnly}
                    onClose={() => setExportOpen(false)}
                    onExport={(format, sort, order) => void handleExport(format, sort, order)}
                />
            )}
        </main>
    );
}
