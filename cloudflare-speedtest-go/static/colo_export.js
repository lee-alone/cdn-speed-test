// Colo export modal: inspect and export tested IPs & prefixes for a specific datacenter
let currentColoExport = null;
let lastColoExportTrigger = null;

window.openColoExportModal = async function (colo, triggerEl = null) {
    if (!colo) return;
    lastColoExportTrigger = triggerEl || document.activeElement;
    const modal = document.getElementById('coloExportModal');
    const titleEl = document.getElementById('coloExportTitle');
    const metaEl = document.getElementById('coloExportMeta');
    const previewEl = document.getElementById('coloExportPreview');
    if (!modal || !titleEl || !metaEl || !previewEl) return;

    currentColoExport = null;
    setColoExportButtonsDisabled(true);
    titleEl.textContent = `导出机房 ${colo} 测试结果`;
    metaEl.textContent = '正在汇总本地已测试 IP 与网段...';
    previewEl.innerHTML = '<div class="loading-state">加载中...</div>';
    modal.style.display = 'grid';

    try {
        const ipType = document.getElementById('ipType')?.value || 'ipv4';
        const useTLS = Boolean(document.getElementById('useTLS')?.checked);
        const data = await API.exportPrefixCensusByColo(colo, ipType, useTLS);
        currentColoExport = data;

        const friendly = data.friendly_colo || data.colo;
        titleEl.textContent = `导出 ${friendly}`;
        metaEl.textContent = `${(data.ip_type || '').toUpperCase()}（${data.use_tls ? 'TLS' : 'HTTP'}）· 已汇总 ${data.ip_count || 0} 个已测 IP，涉及 ${data.prefix_count || 0} 个网段`;

        renderColoExportPreview(previewEl, data);
        setColoExportButtonsDisabled((data.ip_count || 0) === 0);
        document.getElementById('coloExportCopyBtn')?.focus();
    } catch (error) {
        metaEl.textContent = '加载失败：' + error.message;
        previewEl.innerHTML = '<div class="empty-state">无法获取该机房的已测 IP 列表。</div>';
    }
};

window.hideColoExportModal = function () {
    const modal = document.getElementById('coloExportModal');
    if (modal) modal.style.display = 'none';
    if (lastColoExportTrigger && typeof lastColoExportTrigger.focus === 'function') {
        lastColoExportTrigger.focus();
    }
};

function setColoExportButtonsDisabled(disabled) {
    UI.setButtonDisabled('coloExportCopyBtn', disabled);
    UI.setButtonDisabled('coloExportTxtBtn', disabled);
    UI.setButtonDisabled('coloExportJsonBtn', disabled);
    UI.setButtonDisabled('coloExportFillBtn', disabled);
}

function renderColoExportPreview(container, data) {
    const records = data?.records || [];
    if (records.length === 0) {
        container.innerHTML = '<div class="empty-state">当前条件下暂无可导出的已测 IP。</div>';
        return;
    }

    const sourceLabel = src => {
        if (src === 'census') return '粗检';
        if (src === 'manual') return '参考';
        if (src === 'history') return '优选';
        return src;
    };

    const rows = records.map(rec => {
        const prefixText = rec.local_prefix && rec.local_prefix !== rec.prefix
            ? `${rec.local_prefix} (${rec.prefix || '-'})`
            : (rec.prefix || '-');
        const latText = rec.min_latency_ms > 0 ? `${rec.min_latency_ms.toFixed(1)} ms` : '-';
        const tags = (rec.sources || []).map(sourceLabel).join('/') || '-';
        const partialTag = rec.partial ? ' · 部分参考' : '';
        return `<tr>
            <td class="manual-ip-mono">${UI.escapeHTML(rec.ip)}</td>
            <td class="quiet-note">${UI.escapeHTML(prefixText)}</td>
            <td class="numeric">${UI.escapeHTML(latText)}</td>
            <td class="quiet-note">${UI.escapeHTML(tags + partialTag)}</td>
        </tr>`;
    }).join('');

    container.innerHTML = `<div class="colo-export-table-wrap">
        <table class="colo-export-table">
            <thead><tr><th>IP 地址</th><th>所属网段</th><th class="numeric">延迟</th><th>来源</th></tr></thead>
            <tbody>${rows}</tbody>
        </table>
    </div>`;
}

window.copyColoExportIPs = async function () {
    if (!currentColoExport || !Array.isArray(currentColoExport.ips) || currentColoExport.ips.length === 0) return;
    const text = currentColoExport.ips.join('\n');
    try {
        if (navigator.clipboard && window.isSecureContext) {
            await navigator.clipboard.writeText(text);
        } else {
            const textarea = document.createElement('textarea');
            textarea.value = text;
            textarea.style.position = 'fixed';
            textarea.style.opacity = '0';
            document.body.appendChild(textarea);
            textarea.select();
            document.execCommand('copy');
            document.body.removeChild(textarea);
        }
        UI.showToast(`已复制 ${currentColoExport.ips.length} 个 ${currentColoExport.colo} IP`);
    } catch (error) {
        UI.showAlert('复制失败: ' + error.message);
    }
};

window.downloadColoExport = async function (format) {
    if (!currentColoExport) return;
    const url = API.buildPrefixCensusExportURL(
        currentColoExport.colo,
        currentColoExport.ip_type,
        Boolean(currentColoExport.use_tls),
        format,
        true
    );
    try {
        const response = await fetch(url);
        if (!response.ok) throw new Error('导出请求失败');
        const blob = await response.blob();
        const downloadUrl = window.URL.createObjectURL(blob);
        const a = document.createElement('a');
        a.href = downloadUrl;
        a.download = `cf-colo-${currentColoExport.colo}-${currentColoExport.ip_type}.${format}`;
        document.body.appendChild(a);
        a.click();
        document.body.removeChild(a);
        window.URL.revokeObjectURL(downloadUrl);
        UI.showToast(`已导出 ${currentColoExport.colo} (${format.toUpperCase()})`);
    } catch (error) {
        UI.showAlert('导出失败: ' + error.message);
    }
};

window.fillManualVerifyFromColoExport = function () {
    if (!currentColoExport || !Array.isArray(currentColoExport.ips) || currentColoExport.ips.length === 0) return;
    const input = document.getElementById('manualIPInput');
    if (!input) return;
    input.value = currentColoExport.ips.join('\n');
    window.hideColoExportModal();
    input.scrollIntoView({ behavior: 'smooth', block: 'center' });
    input.focus();
    UI.showToast(`已填入 ${currentColoExport.ips.length} 个 ${currentColoExport.colo} IP，可点击验证`);
};

(function bindColoExportModalEvents() {
    const modal = document.getElementById('coloExportModal');
    if (!modal) return;
    modal.addEventListener('click', event => {
        if (event.target === modal) window.hideColoExportModal();
    });
    document.addEventListener('keydown', event => {
        if (modal.style.display === 'none') return;
        if (event.key === 'Escape') {
            window.hideColoExportModal();
            return;
        }
        if (event.key !== 'Tab') return;
        const controls = Array.from(modal.querySelectorAll('button:not(:disabled), input, select')).filter(el => el.offsetParent !== null);
        if (controls.length === 0) return;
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
})();
