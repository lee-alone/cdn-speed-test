// Manual known-colo IP verification & reference record management
let manualRecordsOpen = false;
let manualVerifying = false;

function getManualScopeParams() {
    const ipType = document.getElementById('ipType')?.value || 'ipv4';
    const useTLS = Boolean(document.getElementById('useTLS')?.checked);
    const filterByType = document.getElementById('manualFilterByIPType')?.checked ?? true;
    return {
        ipType: filterByType ? ipType : 'all',
        activeIPType: ipType,
        useTLS
    };
}

function getManualActionBadge(action) {
    switch (action) {
        case 'added':
            return { label: '新机房 · 已收录参考', cls: 'status-completed' };
        case 'updated':
            return { label: '机房变更 · 已更新参考', cls: 'status-testing' };
        case 'unchanged':
            return { label: '与本机一致 · 未改动', cls: 'status-pending' };
        case 'reverted':
            return { label: '已回归主网段 · 移除旧参考', cls: 'status-pending' };
        case 'invalid':
            return { label: '格式无效', cls: 'status-error' };
        default:
            return { label: '验证失败', cls: 'status-error' };
    }
}

function formatScopeNote(item) {
    const existing = Array.isArray(item.existing_colos) && item.existing_colos.length > 0
        ? item.existing_colos.join('/')
        : '';
    if (item.in_source && item.source_prefix) {
        if (existing) {
            return `单IP/部分参考 · 所属网段 ${item.source_prefix}（原记录: ${existing}）`;
        }
        return `单IP/部分参考 · 所属网段 ${item.source_prefix}`;
    }
    if (item.source_prefix) {
        return `新发现扩展网段 ${item.source_prefix}（已加入下次扫描）`;
    }
    return '网段外独立 IP（仅作单 IP 参考）';
}

function renderManualVerifyResults(data) {
    const container = document.getElementById('manualVerifyResults');
    if (!container) return;
    const list = data?.results || [];
    if (list.length === 0) {
        container.style.display = 'none';
        container.innerHTML = '';
        return;
    }

    const s = data.summary || {};
    const summaryParts = [];
    if (s.added > 0) summaryParts.push(`新增参考 ${s.added} 条`);
    if (s.updated > 0) summaryParts.push(`更新 ${s.updated} 条`);
    if (s.unchanged > 0) summaryParts.push(`一致未改动 ${s.unchanged} 条`);
    if (s.reverted > 0) summaryParts.push(`回归主网段 ${s.reverted} 条`);
    if (s.failed > 0) summaryParts.push(`失败 ${s.failed} 条`);
    if (s.invalid > 0) summaryParts.push(`无效 ${s.invalid} 条`);

    let html = `<div class="manual-verify-summary">
        <strong>本次验证结果</strong>
        <span class="quiet-note">${UI.escapeHTML(summaryParts.join(' · ') || `共 ${list.length} 项`)}</span>
    </div><div class="manual-verify-list">`;

    list.forEach(item => {
        const badge = getManualActionBadge(item.action);
        const safeIP = UI.escapeHTML(item.ip || item.input);
        const coloText = item.friendly_colo || item.colo || '-';
        const latencyText = item.latency_ms > 0 ? `${item.latency_ms.toFixed(1)} ms` : '-';
        const canSpeedTest = Boolean(item.ip && item.colo && item.action !== 'failed' && item.action !== 'invalid');
        const speedBtn = canSpeedTest
            ? `<button type="button" class="btn-ghost compact" onclick="testManualIPSpeed('${safeIP}')">测速</button>`
            : '';

        html += `
            <div class="manual-verify-item">
                <div class="manual-verify-item-main">
                    <span class="manual-ip-mono">${safeIP}</span>
                    <span class="manual-colo-pill">${UI.escapeHTML(coloText)}</span>
                    <span class="quiet-note">${UI.escapeHTML(latencyText)}</span>
                    <span class="status-badge ${badge.cls}">${badge.label}</span>
                </div>
                <div class="manual-verify-item-sub">
                    <span class="quiet-note">${UI.escapeHTML(item.message || '')}</span>
                    ${speedBtn}
                </div>
            </div>
        `;
    });

    html += '</div>';
    container.innerHTML = html;
    container.style.display = 'block';
}

function renderManualRecords(records, customPrefixes = []) {
    const container = document.getElementById('manualRecordsContainer');
    const countEl = document.getElementById('manualRecordsCount');
    if (countEl) countEl.textContent = String((records || []).length);
    if (!container) return;

    let prefixBarHTML = '';
    if (customPrefixes && customPrefixes.length > 0) {
        const chips = customPrefixes.map(cp => {
            const safePrefix = UI.escapeHTML(cp.prefix);
            const coloLabel = cp.friendly_colo || cp.colo || '';
            const coloPart = coloLabel ? ` (${UI.escapeHTML(coloLabel)})` : '';
            return `<span class="custom-prefix-chip">
                <code>${safePrefix}</code><span class="quiet-note">${coloPart}</span>
                <button type="button" class="chip-remove-btn" onclick="removeCustomPrefix('${safePrefix}')" aria-label="移除扩展网段 ${safePrefix}" title="移除该扩展扫描网段">×</button>
            </span>`;
        }).join('');
        prefixBarHTML = `<div class="custom-prefixes-bar">
            <span class="quiet-note">已保存的扩展扫描网段（下次全量/指定机房/粗检将一起扫描）：</span>
            <div class="custom-prefixes-list">${chips}</div>
        </div>`;
    }

    if (!records || records.length === 0) {
        container.innerHTML = prefixBarHTML + '<div class="empty-state manual-empty">当前配置下暂无已保存的新机房参考 IP。</div>';
        return;
    }

    let html = prefixBarHTML + `<div class="results-scroll"><table class="manual-records-table">
        <thead><tr><th>IP 地址</th><th>类型</th><th>实测机房</th><th class="numeric">参考延迟</th><th>参考范围说明</th><th>操作</th></tr></thead><tbody>`;

    records.forEach(rec => {
        const safeIP = UI.escapeHTML(rec.ip);
        const coloText = rec.friendly_colo || rec.colo;
        const latText = rec.min_latency_ms > 0 ? `${rec.min_latency_ms.toFixed(1)} ms` : '-';
        const scopeNote = formatScopeNote(rec);
        html += `
            <tr>
                <td>
                    <button type="button" class="ip-address-box" onclick="copyIPAddress(event, '${safeIP}', this)" title="点击复制 ${safeIP}">
                        <span>${safeIP}</span>
                        <span class="copy-hint">复制</span>
                    </button>
                </td>
                <td><span class="census-badge">${UI.escapeHTML((rec.ip_type || '').toUpperCase())}</span></td>
                <td><strong>${UI.escapeHTML(coloText)}</strong></td>
                <td class="numeric">${UI.escapeHTML(latText)}</td>
                <td class="quiet-note">${UI.escapeHTML(scopeNote)}</td>
                <td class="manual-record-actions">
                    <button type="button" class="btn-ghost compact" onclick="testManualIPSpeed('${safeIP}')">测速</button>
                    <button type="button" class="btn-ghost compact" onclick="reverifyManualIP('${safeIP}')">重验</button>
                    <button type="button" class="btn-ghost compact" onclick="removeManualRecord('${safeIP}')">删除</button>
                </td>
            </tr>
        `;
    });

    html += '</tbody></table></div>';
    container.innerHTML = html;
}

window.loadManualRecords = async function () {
    try {
        const { ipType, useTLS } = getManualScopeParams();
        const data = await API.getManualIPs(ipType, useTLS);
        renderManualRecords(data.records || [], data.custom_prefixes || []);
    } catch (error) {
        console.error('Load manual reference IPs error:', error);
    }
};

window.toggleManualRecords = function () {
    const panel = document.getElementById('manualRecordsPanel');
    const toggle = document.getElementById('manualRecordsToggle');
    if (!panel || !toggle) return;
    manualRecordsOpen = !manualRecordsOpen;
    panel.style.display = manualRecordsOpen ? 'block' : 'none';
    toggle.setAttribute('aria-expanded', String(manualRecordsOpen));
    toggle.classList.toggle('is-active', manualRecordsOpen);
    if (manualRecordsOpen) {
        window.loadManualRecords();
    }
};

window.focusManualVerify = function () {
    const input = document.getElementById('manualIPInput');
    if (!input) return;
    input.scrollIntoView({ behavior: 'smooth', block: 'center' });
    input.focus();
};

window.clearManualVerifyInput = function () {
    const input = document.getElementById('manualIPInput');
    if (input) input.value = '';
    const resEl = document.getElementById('manualVerifyResults');
    if (resEl) {
        resEl.style.display = 'none';
        resEl.innerHTML = '';
    }
};

async function runManualVerify(addresses) {
    if (manualVerifying || isTesting) return;
    const btn = document.getElementById('manualVerifyBtn');
    manualVerifying = true;
    if (btn) {
        btn.disabled = true;
        btn.textContent = '验证中...';
    }
    try {
        const useTLS = Boolean(document.getElementById('useTLS')?.checked);
        const data = await API.verifyManualIPs(addresses, useTLS);
        renderManualVerifyResults(data);
        await Promise.all([
            window.loadManualRecords(),
            typeof loadCensusSummary === 'function' ? loadCensusSummary() : Promise.resolve()
        ]);
        const s = data.summary || {};
        if ((s.added || 0) > 0 || (s.updated || 0) > 0) {
            UI.showToast(`已收录 ${(s.added || 0) + (s.updated || 0)} 条新机房参考记录`);
        } else if ((s.unchanged || 0) > 0 && (s.failed || 0) === 0 && (s.invalid || 0) === 0) {
            UI.showToast('验证结果与本机记录一致，未改动');
        }
    } catch (error) {
        UI.showAlert('IP 验证失败: ' + error.message);
    } finally {
        manualVerifying = false;
        if (btn) {
            btn.disabled = Boolean(isTesting);
            btn.textContent = '验证';
        }
    }
}

window.verifyManualIPs = async function () {
    const input = document.getElementById('manualIPInput');
    const addresses = input ? input.value.trim() : '';
    if (!addresses) {
        UI.showAlert('请先输入要验证的 IP 地址');
        input?.focus();
        return;
    }
    await runManualVerify(addresses);
};

window.reverifyManualIP = async function (ip) {
    await runManualVerify(ip);
};

window.removeManualRecord = async function (ip) {
    if (isTesting) return;
    try {
        const useTLS = Boolean(document.getElementById('useTLS')?.checked);
        await API.deleteManualIP({ ip, useTLS });
        await Promise.all([
            window.loadManualRecords(),
            typeof loadCensusSummary === 'function' ? loadCensusSummary() : Promise.resolve()
        ]);
        UI.showToast(`已删除参考记录: ${ip}`);
    } catch (error) {
        UI.showAlert('删除失败: ' + error.message);
    }
};

window.clearManualRecords = async function () {
    if (isTesting) return;
    if (!UI.confirm('确定清空当前筛选项下的手动参考 IP 记录吗？')) return;
    try {
        const { ipType, useTLS } = getManualScopeParams();
        await API.deleteManualIP({ ipType, useTLS });
        await Promise.all([
            window.loadManualRecords(),
            typeof loadCensusSummary === 'function' ? loadCensusSummary() : Promise.resolve()
        ]);
        UI.showToast('已清理参考 IP 记录');
    } catch (error) {
        UI.showAlert('清理失败: ' + error.message);
    }
};

window.removeCustomPrefix = async function (prefix) {
    if (isTesting || !prefix) return;
    try {
        await API.deleteManualIP({ prefix });
        await Promise.all([
            window.loadManualRecords(),
            typeof loadCensusSummary === 'function' ? loadCensusSummary() : Promise.resolve()
        ]);
        UI.showToast(`已移除扩展网段: ${prefix}`);
    } catch (error) {
        UI.showAlert('移除扩展网段失败: ' + error.message);
    }
};

window.testManualIPSpeed = async function (ip) {
    if (isTesting || !ip) return;
    if (typeof window.startSingleIPDownloadTest === 'function') {
        await window.startSingleIPDownloadTest(ip);
    }
};
