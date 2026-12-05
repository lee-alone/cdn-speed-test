// App State
let isTesting = false;
let results = [];
let currentConfig = {};
let showQualifiedOnly = false;
let datacenters = [];
let testTimeoutId = null;
let pollTimerId = null;
let selectedIPs = new Set();
let selectedSearchPending = false;
let censusRunning = false;
let censusMap = new Map();

// Helpers
function parseAndSortDatacenters(rawDatacenters) {
    const parsed = rawDatacenters.map(dc => {
        let code = '', location = '';
        if (typeof dc === 'object' && dc !== null) {
            code = dc.code || '';
            location = dc.location || '';
        } else if (typeof dc === 'string') {
            const codeMatch = dc.match(/\(([A-Z0-9]+)\)$/);
            if (codeMatch) {
                code = codeMatch[1];
                location = dc.replace(/\s*\([A-Z0-9]+\)\s*$/, '').trim();
            } else {
                code = dc; location = dc;
            }
        }
        return { code, location, displayName: `${code} - ${location}` };
    });
    return parsed.sort((a, b) => a.code.localeCompare(b.code));
}

function buildConfigFromUI() {
    const urls = {};
    document.querySelectorAll('[data-url-key]').forEach(input => {
        const key = input.getAttribute('data-url-key');
        const value = input.value.trim();
        if (value) urls[key] = value;
    });

    const workers = parseInt(document.getElementById('concurrentWorkers').value, 10) || 10;

    return {
        test: {
            expected_servers: parseInt(document.getElementById('expectedServers').value, 10) || 3,
            use_tls: document.getElementById('useTLS').checked,
            ip_type: document.getElementById('ipType').value || 'ipv4',
            bandwidth: parseFloat(document.getElementById('bandwidth').value) || 100,
            timeout: parseInt(document.getElementById('timeout').value, 10) || 5,
            download_time: parseInt(document.getElementById('downloadTime').value, 10) || 10,
            file_path: './',
            datacenter_filter: document.getElementById('datacenterMode').value || 'all',
            concurrent_workers: workers,
            sample_interval: 1,
            ping_method: document.getElementById('pingMethod').value || 'icmp',
            initial_ping_count: parseInt(document.getElementById('initialPingCount').value, 10) || 100,
            initial_ping_probes: parseInt(document.getElementById('initialPingProbes').value, 10) || 3,
            long_ping_candidates: parseInt(document.getElementById('longPingCandidates').value, 10) || 6,
            long_ping_count: parseInt(document.getElementById('longPingCount').value, 10) || 20
        },
        download: { urls },
        ui: {
            datacenter_filter: document.getElementById('datacenterMode').value || 'all',
            result_format: 'table',
            auto_refresh: true,
            theme: 'light'
        },
        advanced: {
            concurrent_workers: workers,
            log_level: 'info',
            enable_metrics: Boolean(currentConfig.advanced?.enable_metrics)
        }
    };
}

function updateDownloadButtonVisibility(pingCompleted) {
    const btn = document.getElementById('downloadTestBtn');
    if (!btn) return;
    const hasEligible = results.some(r => r.Phase === 'ping_done' || r.Status === 'Ping完成' || r.Status === '已完成' || r.Status === '低速');
    if (!isTesting && pingCompleted && hasEligible) {
        btn.style.display = 'inline-block';
    } else {
        btn.style.display = 'none';
    }
}

// Global Exports for HTML onclick / events
window.copyIPAddress = async function (event, ip, boxEl) {
    event.preventDefault();
    try {
        if (navigator.clipboard && window.isSecureContext) {
            await navigator.clipboard.writeText(ip);
        } else {
            const textarea = document.createElement('textarea');
            textarea.value = ip;
            textarea.style.position = 'fixed';
            textarea.style.opacity = '0';
            document.body.appendChild(textarea);
            textarea.select();
            document.execCommand('copy');
            document.body.removeChild(textarea);
        }
        const row = boxEl ? boxEl.closest('.ip-row') : null;
        if (row) {
            row.classList.add('row-copied');
            setTimeout(() => row.classList.remove('row-copied'), 800);
        }
        UI.showToast(`已复制 IP: ${ip}`);
    } catch (err) {
        UI.showAlert('复制失败: ' + err.message);
    }
};

window.onIPSelectionChange = function (checkbox) {
    const ip = checkbox.value;
    if (checkbox.checked) {
        selectedIPs.add(ip);
    } else {
        selectedIPs.delete(ip);
    }
};

window.startTestWithAutoSave = async function () {
    if (isTesting) return;
    UI.setButtonDisabled('startBtn', true);

    try {
        const selectedDatacenters = Array.from(document.querySelectorAll('input[name="datacenter"]:checked')).map(cb => cb.value);
        const config = buildConfigFromUI();

        if (config.ui.datacenter_filter === 'selected' && selectedDatacenters.length === 0) {
            throw new Error('请至少选择一个数据中心');
        }

        const validateResult = await API.validateConfig(config);
        if (!validateResult.valid) throw new Error(validateResult.error || '配置验证失败');

        await API.updateConfig(config);
        await API.updateDatacenterFilter(config.ui.datacenter_filter, selectedDatacenters);
        await API.saveConfig();
        currentConfig = config;

        await startPingTest();
    } catch (error) {
        console.error('Error:', error);
        UI.showAlert('配置保存或启动失败: ' + error.message);
        UI.setButtonDisabled('startBtn', false);
    }
};

async function startPingTest() {
    if (isTesting) return;
    selectedIPs.clear();
    results = [];
    UI.renderResults('resultsContainer', []);
    resetStats();
    selectedSearchPending = currentConfig.ui?.datacenter_filter === 'selected';
    setQualifiedOnly(false);
    beginTestingUI('正在准备 Ping 优选...', selectedSearchPending);

    try {
        await API.startTest();
        schedulePolling();
    } catch (error) {
        console.error('Error:', error);
        UI.showAlert('启动 Ping 优选失败: ' + error.message);
        endTestingUI('启动失败', false);
    }
}

window.startDownloadTest = async function () {
    if (isTesting) return;

    const eligibleIPs = results
        .filter(r => r.Phase === 'ping_done' || r.Status === 'Ping完成' || r.Status === '已完成' || r.Status === '低速')
        .map(r => r.IP);

    const targetIPs = selectedIPs.size > 0
        ? eligibleIPs.filter(ip => selectedIPs.has(ip))
        : eligibleIPs;

    if (targetIPs.length === 0) {
        UI.showAlert('请至少勾选一个筛选出的 IP 进行下载测试');
        return;
    }

    beginTestingUI(`准备对 ${targetIPs.length} 个 IP 进行串行下载测速...`);

    try {
        await API.startDownloadTest(targetIPs);
        schedulePolling();
    } catch (error) {
        console.error('Error:', error);
        UI.showAlert('启动下载测速失败: ' + error.message);
        endTestingUI('下载测速启动失败', true);
    }
};

window.startSingleIPDownloadTest = async function (ip) {
    if (isTesting || !ip) return;
    selectedSearchPending = false;
    setQualifiedOnly(false);
    beginTestingUI(`准备对参考 IP ${ip} 进行下载测速...`);

    try {
        await API.startDownloadTest([ip]);
        schedulePolling();
    } catch (error) {
        console.error('Error:', error);
        UI.showAlert('启动下载测速失败: ' + error.message);
        endTestingUI('下载测速启动失败', false);
    }
};

function setCensusButtonsDisabled(disabled) {
    UI.setButtonDisabled('censusStartBtn', disabled);
    UI.setButtonDisabled('censusMissingBtn', disabled);
    UI.setButtonDisabled('censusDeepBtn', disabled);
    UI.setButtonDisabled('censusClearBtn', disabled);
}

function beginTestingUI(statusText, continuousSearch = false) {
    isTesting = true;
    UI.setButtonDisabled('startBtn', true);
    UI.setButtonDisabled('manualVerifyBtn', true);
    setCensusButtonsDisabled(true);
    UI.setButtonDisabled('stopBtn', false);
    updateDownloadButtonVisibility(false);
    UI.updateElementText('testStatus', statusText);

    if (testTimeoutId) clearTimeout(testTimeoutId);
    testTimeoutId = null;
    // Selected searches intentionally continue until enough nodes are found,
    // the address source ends, or the user stops the search.
    if (!continuousSearch) testTimeoutId = setTimeout(() => {
        if (isTesting) {
            UI.showAlert('测试超时，自动停止。请检查网络连接或配置。');
            window.stopTest();
        }
    }, 30 * 60 * 1000);
}

function endTestingUI(statusText, pingCompleted) {
    isTesting = false;
    censusRunning = false;
    if (testTimeoutId) { clearTimeout(testTimeoutId); testTimeoutId = null; }
    if (pollTimerId) { clearTimeout(pollTimerId); pollTimerId = null; }

    UI.setButtonDisabled('startBtn', false);
    UI.setButtonDisabled('manualVerifyBtn', false);
    setCensusButtonsDisabled(false);
    UI.setButtonDisabled('stopBtn', true);
    if (statusText) UI.updateElementText('testStatus', statusText);
    updateDownloadButtonVisibility(pingCompleted);
}

window.stopTest = async function () {
    try {
        await API.stopTest();
        const status = await API.getStatus().catch(() => ({}));
        if (status.testing) {
            UI.updateElementText('testStatus', '正在停止并保留已完成的节点...');
            schedulePolling();
            return;
        }
        if (selectedSearchPending) {
            selectedSearchPending = false;
            setQualifiedOnly(true);
        }
        if (censusRunning) {
            await loadCensusSummary();
        } else {
            await fetchAndRenderResults();
        }
        endTestingUI(status.phase_message || '已停止', Boolean(status.ping_completed));
    } catch (error) {
        console.error('Error:', error);
    }
};

window.clearResults = async function () {
    try {
        await API.clearResults();
        results = [];
        selectedIPs.clear();
        UI.renderResults('resultsContainer', results);
        resetStats();
        updateDownloadButtonVisibility(false);
        UI.updateElementText('testStatus', '就绪');
    } catch (error) { console.error('Error:', error); }
};

function resetStats() {
    UI.updateElementText('progress', '0/0');
    UI.updateElementText('bestLatency', '- ms');
    UI.updateElementText('avgSpeed', '- Mbps');
    UI.updateElementText('peakSpeed', '- Mbps');
}

window.updateData = async function () {
    UI.setButtonDisabled('updateBtn', true);
    UI.updateElementText('updateBtn', '更新中...');

    try {
        const data = await API.updateData();
        const updated = data.updated || [];
        const failed = data.failed || [];

        await checkStatus();
        if (updated.includes('colo.txt')) {
            await loadDatacenters();
        }

        if (failed.length === 0) {
            UI.showToast(`数据更新成功 (${updated.length} 个文件)`);
            UI.showAlert(`${data.message}\n\n已更新文件:\n- ${updated.join('\n- ')}`);
        } else {
            const failedLines = failed.map(f => {
                const keepHint = f.kept_existing ? '已保留原文件' : '本地无原文件';
                return `- ${f.name} (${keepHint}): ${f.error || '下载失败'}`;
            });
            let msg = `${data.message}\n\n失败详情:\n${failedLines.join('\n')}`;
            if (updated.length > 0) {
                msg += `\n\n已成功更新:\n- ${updated.join('\n- ')}`;
            }
            UI.showAlert(msg);
        }
    } catch (error) {
        UI.showAlert('更新失败（已保留原有文件）: ' + error.message);
    } finally {
        UI.setButtonDisabled('updateBtn', false);
        UI.updateElementText('updateBtn', '更新数据');
    }
};

window.showExportOptions = () => {
    UI.updateElementDisplay('exportModal', 'grid');
    document.getElementById('exportFormat').focus();
};
window.hideExportOptions = () => {
    UI.updateElementDisplay('exportModal', 'none');
    document.getElementById('exportBtn').focus();
};

const exportModal = document.getElementById('exportModal');
exportModal.addEventListener('click', event => {
    if (event.target === exportModal) window.hideExportOptions();
});
document.addEventListener('keydown', event => {
    if (exportModal.style.display === 'none') return;
    if (event.key === 'Escape') window.hideExportOptions();
    if (event.key !== 'Tab') return;
    const controls = exportModal.querySelectorAll('button, input, select');
    const first = controls[0];
    const last = controls[controls.length - 1];
    if (event.shiftKey && document.activeElement === first) {
        event.preventDefault();
        last.focus();
    } else if (!event.shiftKey && document.activeElement === last) {
        event.preventDefault();
        first.focus();
    }
});

window.exportResults = async function () {
    const format = document.getElementById('exportFormat').value;
    const sort = document.getElementById('exportSort').value;
    const ascending = document.getElementById('exportAscending').checked;
    const order = ascending ? 'asc' : 'desc';
    const url = `/api/results/export/${format}?sort=${sort}&order=${order}&qualified=${showQualifiedOnly}`;

    try {
        const response = await fetch(url);
        if (!response.ok) throw new Error('Export failed');
        const blob = await response.blob();
        const downloadUrl = window.URL.createObjectURL(blob);
        const a = document.createElement('a');
        a.href = downloadUrl;
        a.download = `cloudflare-speedtest-${new Date().toISOString().slice(0, 19).replace(/:/g, '-')}.${format}`;
        document.body.appendChild(a);
        a.click();
        document.body.removeChild(a);
        window.URL.revokeObjectURL(downloadUrl);
        window.hideExportOptions();
    } catch (error) {
        UI.showAlert('导出失败: ' + error.message);
    }
};

window.startPrefixCensus = async function (mode = 'all') {
    if (isTesting) return;
    setCensusButtonsDisabled(true);
    try {
        const config = buildConfigFromUI();
        const validateResult = await API.validateConfig(config);
        if (!validateResult.valid) throw new Error(validateResult.error || '配置验证失败');
        await API.updateConfig(config);
        await API.saveConfig();
        currentConfig = config;

        censusRunning = true;
        selectedSearchPending = false;
        beginTestingUI('正在准备机房粗检...', true);
        await API.startPrefixCensus(mode);
        schedulePolling();
    } catch (error) {
        console.error('Census start error:', error);
        UI.showAlert('启动机房粗检失败: ' + error.message);
        endTestingUI('粗检启动失败', false);
    }
};

window.clearPrefixCensus = async function () {
    if (isTesting) return;
    try {
        const config = buildConfigFromUI();
        await API.updateConfig(config);
        currentConfig = config;
        await API.clearPrefixCensus();
        await loadCensusSummary();
        UI.showToast('已清理当前网段粗检缓存');
    } catch (error) {
        UI.showAlert('清理粗检缓存失败: ' + error.message);
    }
};

window.toggleDatacenterSelection = async function () {
    const mode = document.getElementById('datacenterMode').value;
    UI.updateElementText('initialPingCountLabel', mode === 'selected' ? '每轮读取 IP 数量' : '初筛 IP 数量');
    UI.updateElementText('longPingCandidatesLabel', mode === 'selected' ? '每批长 Ping 验证数' : '长 Ping 候选数');
    UI.updateElementText('workflowHint', mode === 'selected'
        ? '分批 Ping 与机房查询同时推进，找到目标数量或地址耗尽后结束；可随时停止'
        : '先筛选低延迟 IP，再勾选节点进行下载测速');
    UI.updateElementDisplay('datacenterSelection', mode === 'selected' ? 'block' : 'none');
    if (mode === 'selected' && datacenters.length === 0) loadDatacenters();
};

window.updateSelectedCount = () => {
    const selected = document.querySelectorAll('input[name="datacenter"]:checked').length;
    UI.updateElementText('selectedCount', selected);
};

window.toggleAdvancedConfig = () => {
    const container = document.getElementById('advancedConfig');
    const button = document.getElementById('toggleAdvanced');
    const expanded = container.style.display === 'none';
    container.style.display = expanded ? 'block' : 'none';
    button.textContent = expanded ? '收起设置 ⌃' : '更多设置 ⌄';
    button.setAttribute('aria-expanded', String(expanded));
};

window.refreshResults = () => {
    fetchAndRenderResults();
};

window.toggleQualifiedOnly = () => {
    setQualifiedOnly(!showQualifiedOnly);
    fetchAndRenderResults();
};

function setQualifiedOnly(enabled) {
    showQualifiedOnly = enabled;
    const button = document.getElementById('qualifiedToggle');
    button.textContent = showQualifiedOnly ? '显示全部' : '仅显示优选节点';
    button.classList.toggle('is-active', showQualifiedOnly);
    button.setAttribute('aria-pressed', String(showQualifiedOnly));
}

async function fetchAndRenderResults() {
    try {
        const sort = document.getElementById('resultSort').value;
        const order = document.getElementById('resultOrder').value;
        if (showQualifiedOnly) {
            const data = await API.getQualifiedResults();
            results = data.results || [];
        } else {
            const data = await API.getSortedResults(sort, order);
            results = data.results || [];
        }
        syncDefaultSelectedIPs(results);
        UI.renderResults('resultsContainer', results, selectedIPs);
        updateSummaryCards();
    } catch (error) {
        console.error('Fetch results error:', error);
    }
}

function syncDefaultSelectedIPs(list) {
    if (selectedIPs.size > 0) return;
    list.forEach(r => {
        if (r.Rank > 0 && (r.Phase === 'ping_done' || r.Status === 'Ping完成')) {
            selectedIPs.add(r.IP);
        }
    });
}

function updateSummaryCards() {
    const latencies = results
        .filter(r => r.AvgLatencyMs > 0)
        .map(r => r.AvgLatencyMs);
    if (latencies.length > 0) {
        UI.updateElementText('bestLatency', Math.min(...latencies).toFixed(2) + ' ms');
    } else {
        UI.updateElementText('bestLatency', '- ms');
    }

    const speeds = results
        .filter(r => r.Speed && r.Speed !== '-' && r.Speed !== 'timeout')
        .map(r => parseFloat(r.Speed))
        .filter(v => !Number.isNaN(v));
    if (speeds.length > 0) {
        const avg = speeds.reduce((a, b) => a + b, 0) / speeds.length;
        UI.updateElementText('avgSpeed', avg.toFixed(2) + ' Mbps');
    } else {
        UI.updateElementText('avgSpeed', '- Mbps');
    }

    const peaks = results.map(r => r.PeakSpeed || 0).filter(v => v > 0);
    if (peaks.length > 0) {
        UI.updateElementText('peakSpeed', Math.max(...peaks).toFixed(2) + ' Mbps');
    }
}

function schedulePolling() {
    if (pollTimerId) clearTimeout(pollTimerId);
    pollTimerId = setTimeout(pollProgress, 600);
}

async function pollProgress() {
    try {
        const [status, stats] = await Promise.all([API.getStatus(), API.getStats()]);
        const wasCensus = censusRunning || status.phase === 'prefix_census';
        if (!status.testing && selectedSearchPending) {
            selectedSearchPending = false;
            setQualifiedOnly(true);
        }
        if (wasCensus) {
            await loadCensusSummary();
        } else {
            await fetchAndRenderResults();
        }

        if (status.phase_total > 0) {
            UI.updateElementText('progress', `${status.phase_current}/${status.phase_total}`);
        } else if (stats.Total > 0) {
            UI.updateElementText('progress', `${stats.Completed}/${stats.Total}`);
        }

        if (status.phase_message) {
            UI.updateElementText('testStatus', status.phase_message);
        } else if (stats.CurrentIP) {
            UI.updateElementText('testStatus', `测试中: ${stats.CurrentIP}`);
        }

        if (status.testing) {
            schedulePolling();
        } else {
            if (!wasCensus) {
                await loadCensusSummary();
            }
            endTestingUI(status.phase_message || '已完成', Boolean(status.ping_completed));
        }
    } catch (error) {
        console.error('Polling error:', error);
        if (isTesting) {
            pollTimerId = setTimeout(pollProgress, 1500);
        }
    }
}

async function checkStatus() {
    try {
        const status = await API.getStatus();
        UI.renderFileStatus('filesStatusContainer', status);
        return status;
    } catch (error) {
        console.error(error);
        return null;
    }
}

function getCheckedDatacenters() {
    return new Set(Array.from(document.querySelectorAll('input[name="datacenter"]:checked')).map(cb => cb.value));
}

function applyCheckedDatacenters(selectedSet) {
    if (!selectedSet || selectedSet.size === 0) return;
    selectedSet.forEach(code => {
        const cb = document.querySelector(`input[name="datacenter"][value="${code}"]`);
        if (cb) cb.checked = true;
    });
    window.updateSelectedCount();
}

async function loadCensusSummary() {
    try {
        const ipType = document.getElementById('ipType')?.value || 'ipv4';
        const useTLS = Boolean(document.getElementById('useTLS')?.checked);
        const data = await API.getPrefixCensus(ipType, useTLS);
        const colos = data.colos || [];
        censusMap = new Map(colos.map(item => [item.code, item]));

        const summaryEl = document.getElementById('censusSummary');
        const badgesEl = document.getElementById('censusBadges');
        const missingBtn = document.getElementById('censusMissingBtn');
        const missingCount = Math.max(0, (data.source_total || 0) - (data.cached_total || 0));
        if (missingBtn) {
            missingBtn.textContent = missingCount > 0 ? `补扫未分类 (${missingCount})` : '补扫未分类';
        }
        if (summaryEl) {
            const manualHint = data.manual_total > 0 ? `，含 ${data.manual_total} 条单IP/部分参考` : '';
            if (data.cached_total > 0) {
                const nestedHint = data.nested_total > 0 ? `（含 ${data.nested_total} 个嵌套多机房网段）` : '';
                summaryEl.textContent = `当前 ${ipType.toUpperCase()}（${useTLS ? 'TLS' : 'HTTP'}）已分类 ${data.cached_total}/${data.source_total || data.cached_total} 个网段${nestedHint}${manualHint}，共发现 ${colos.length} 个机房：`;
            } else if (data.manual_total > 0) {
                summaryEl.textContent = `当前 ${ipType.toUpperCase()}（${useTLS ? 'TLS' : 'HTTP'}）尚未进行网段粗检；已收录 ${data.manual_total} 条手动验证的新机房参考：`;
            } else {
                summaryEl.textContent = `尚未对当前 ${ipType.toUpperCase()}（${useTLS ? 'TLS' : 'HTTP'}）进行机房粗检；每次抽检会累加记录嵌套机房`;
            }
        }
        if (badgesEl) {
            badgesEl.innerHTML = colos.map(item => {
                const safeCode = UI.escapeHTML(item.code);
                const lat = item.min_latency_ms > 0 ? ` ${Math.round(item.min_latency_ms)}ms` : '';
                const nested = item.nested_count > 0 ? ` (嵌套${item.nested_count})` : '';
                const partial = item.partial_count > 0 ? ` (部分参考${item.partial_count})` : '';
                const countText = item.count > 0 ? `${item.count}段` : `参考${item.manual_count}IP`;
                return `<button type="button" class="census-badge census-badge-btn" onclick="openColoExportModal('${safeCode}', this)" title="点击导出 ${safeCode} 已测试 IP 与网段"><strong>${safeCode}</strong> ${countText}${UI.escapeHTML(nested)}${UI.escapeHTML(partial)}${UI.escapeHTML(lat)}</button>`;
            }).join('');
        }

        if (datacenters.length > 0) {
            const checked = getCheckedDatacenters();
            UI.renderDatacenterList('datacenterList', datacenters, window.updateSelectedCount, censusMap);
            applyCheckedDatacenters(checked);
        }
    } catch (error) {
        console.error('Load census summary error:', error);
    }
}

async function loadDatacenters() {
    try {
        const data = await API.getDatacenters();
        datacenters = parseAndSortDatacenters(data.datacenters || []);
        UI.renderDatacenterList('datacenterList', datacenters, window.updateSelectedCount, censusMap);
        document.getElementById('datacenterMode').value = data.filter_mode || 'all';
        window.toggleDatacenterSelection();
        if (data.selected) {
            applyCheckedDatacenters(new Set(data.selected));
        }
    } catch (error) { console.error(error); }
}

// Initial Load
window.addEventListener('load', async () => {
    try {
        currentConfig = await API.getConfig();
        const t = currentConfig.test || {};

        document.getElementById('pingMethod').value = t.ping_method || 'icmp';
        document.getElementById('ipType').value = t.ip_type || 'ipv4';
        document.getElementById('initialPingCount').value = t.initial_ping_count || 100;
        document.getElementById('concurrentWorkers').value = t.concurrent_workers || currentConfig.advanced?.concurrent_workers || 10;
        document.getElementById('longPingCandidates').value = t.long_ping_candidates || 6;
        document.getElementById('longPingCount').value = t.long_ping_count || 20;
        document.getElementById('initialPingProbes').value = t.initial_ping_probes || 3;
        document.getElementById('expectedServers').value = t.expected_servers || 3;
        document.getElementById('useTLS').checked = Boolean(t.use_tls);
        document.getElementById('bandwidth').value = t.bandwidth || 100;
        document.getElementById('timeout').value = t.timeout || 5;
        document.getElementById('downloadTime').value = t.download_time || 10;
        document.getElementById('datacenterMode').value = currentConfig.ui?.datacenter_filter || 'all';

        UI.renderURLs('urlsContainer', currentConfig.download?.urls || {});
        await loadDatacenters();
        await loadCensusSummary();
        if (typeof window.loadManualRecords === 'function') {
            await window.loadManualRecords();
        }
        await fetchAndRenderResults();

        const status = await checkStatus();
        if (status) {
            if (status.phase_message) {
                UI.updateElementText('testStatus', status.phase_message);
            }
            if (status.testing) {
                censusRunning = status.phase === 'prefix_census';
                selectedSearchPending = ['datacenter_search', 'long_ping'].includes(status.phase)
                    && document.getElementById('datacenterMode').value === 'selected';
                beginTestingUI(status.phase_message || '测试进行中...', selectedSearchPending || censusRunning);
                schedulePolling();
            } else {
                if (document.getElementById('datacenterMode').value === 'selected'
                    && ['ping_completed', 'stopped', 'completed'].includes(status.phase)) {
                    setQualifiedOnly(true);
                    await fetchAndRenderResults();
                }
                updateDownloadButtonVisibility(Boolean(status.ping_completed));
            }
        }

        document.getElementById('datacenterMode').addEventListener('change', window.toggleDatacenterSelection);
        document.getElementById('ipType').addEventListener('change', () => {
            loadCensusSummary();
            window.loadManualRecords?.();
        });
        document.getElementById('useTLS').addEventListener('change', () => {
            loadCensusSummary();
            window.loadManualRecords?.();
        });
        document.getElementById('toggleAdvanced').addEventListener('click', window.toggleAdvancedConfig);
        document.getElementById('resultSort').addEventListener('change', window.refreshResults);
        document.getElementById('resultOrder').addEventListener('change', window.refreshResults);
    } catch (error) { console.error('Init Error:', error); }
});
