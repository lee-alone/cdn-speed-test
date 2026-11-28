const UI = {
    toastTimer: null,

    updateElementText(id, text) {
        const el = document.getElementById(id);
        if (el) el.textContent = text;
    },

    updateElementDisplay(id, display) {
        const el = document.getElementById(id);
        if (el) el.style.display = display;
    },

    setButtonDisabled(id, disabled) {
        const btn = document.getElementById(id);
        if (btn) btn.disabled = disabled;
    },

    showToast(message) {
        const toast = document.getElementById('copyToast');
        if (!toast) return;
        toast.textContent = message;
        toast.classList.add('show');
        if (this.toastTimer) clearTimeout(this.toastTimer);
        this.toastTimer = setTimeout(() => {
            toast.classList.remove('show');
        }, 2000);
    },

    escapeHTML(str) {
        return String(str ?? '')
            .replace(/&/g, '&amp;')
            .replace(/</g, '&lt;')
            .replace(/>/g, '&gt;')
            .replace(/"/g, '&quot;')
            .replace(/'/g, '&#39;');
    },

    renderResults(containerId, results, selectedIPs = new Set()) {
        const container = document.getElementById(containerId);
        if (!container) return;

        const scrollLeft = container.querySelector('.results-scroll')?.scrollLeft || 0;
        const expandedIPs = new Set(Array.from(container.querySelectorAll('.result-details-toggle[aria-expanded="true"]'))
            .map(button => button.closest('.ip-row').dataset.ip));
        if (!results || results.length === 0) {
            container.innerHTML = '<div class="empty-state">暂无匹配的节点。开始 Ping 优选，或调整结果筛选。</div>';
            return;
        }

        let html = `<div class="results-scroll" role="region" aria-label="节点结果，可横向滚动" tabindex="0">
            <table class="results-table">
                <caption class="sr-only">节点优选结果，点击 IP 可复制地址</caption>
                <colgroup><col class="col-select"><col class="col-rank"><col class="col-ip"><col class="col-location"><col class="col-latency"><col class="col-loss"><col class="col-speed"><col class="col-status"><col class="col-details"></colgroup>
                <thead><tr><th scope="col"><span class="sr-only">选择测速</span></th><th scope="col">排名</th><th scope="col">IP 地址</th><th scope="col">机房</th><th scope="col" class="numeric">平均延迟</th><th scope="col" class="numeric">丢包率</th><th scope="col" class="numeric">下载速度</th><th scope="col">状态</th><th scope="col"><span class="sr-only">详细指标</span></th></tr></thead>
                <tbody>`;

        results.forEach((result, index) => {
            const statusClass = this.getStatusClass(result.Status);
            const isRanked = result.Rank > 0;
            const rowClass = isRanked ? 'ip-row row-ranked' : 'ip-row';
            const rankBadge = isRanked
                ? `<span class="rank-badge rank-top">#${result.Rank}</span>`
                : '<span class="rank-unset">—</span>';

            const pingEligible = result.Phase === 'ping_done' || result.Status === 'Ping完成' || result.Status === '已完成' || result.Status === '低速';
            const isChecked = selectedIPs.has(result.IP) || (selectedIPs.size === 0 && isRanked);
            const checkboxHTML = pingEligible
                ? `<input type="checkbox" class="ip-select-cb" value="${this.escapeHTML(result.IP)}" ${isChecked ? 'checked' : ''} onchange="onIPSelectionChange(this)" aria-label="选择 ${this.escapeHTML(result.IP)} 用于下载测速" title="勾选用于下载测试">`
                : '';

            const latencyText = result.AvgLatencyMs > 0
                ? `${result.AvgLatencyMs.toFixed(2)} ms`
                : (result.Latency && result.Latency !== 'timeout' ? `${result.Latency} ms` : '超时');
            const minMaxText = result.PingSuccess > 0
                ? `${result.MinLatencyMs.toFixed(1)} / ${result.MaxLatencyMs.toFixed(1)} ms`
                : '-';
            const jitterText = result.PingSuccess > 0 ? `${result.JitterMs.toFixed(2)} ms` : '-';
            const lossText = result.PingSent > 0
                ? `${result.LossRate.toFixed(1)}% (${result.PingSuccess}/${result.PingSent})`
                : '-';
            const speedText = result.Speed && result.Speed !== '-' && result.Speed !== 'timeout'
                ? `${result.Speed} Mbps`
                : (result.Speed === 'timeout' ? '超时' : '未测速');
            const peakText = result.PeakSpeed > 0 ? `${result.PeakSpeed.toFixed(2)} Mbps` : '-';
            const methodText = (result.PingMethod || 'icmp').toUpperCase();
            const dcText = result.DataCenter || '-';

            const safeIP = this.escapeHTML(result.IP);
            const detailsOpen = expandedIPs.has(result.IP);
            const detailsId = `${containerId}-details-${index}`;

            html += `
                <tr class="${rowClass}" data-ip="${safeIP}">
                    <td class="select-cell">${checkboxHTML}</td>
                    <td>${rankBadge}</td>
                    <td><button type="button" class="ip-address-box" onclick="copyIPAddress(event, '${safeIP}', this)" oncontextmenu="copyIPAddress(event, '${safeIP}', this)" aria-label="复制 IP 地址 ${safeIP}" title="${safeIP}，点击复制">
                        <span>${safeIP}</span>
                        <span class="copy-hint">复制</span>
                    </button></td>
                    <td class="node-location" title="${this.escapeHTML(dcText)}">${this.escapeHTML(dcText)}</td>
                    <td class="numeric">${this.escapeHTML(latencyText)}</td>
                    <td class="numeric">${result.PingSent > 0 ? `${result.LossRate.toFixed(1)}%` : '-'}</td>
                    <td class="numeric ${result.PeakSpeed > 0 ? 'highlight-speed' : ''}">${this.escapeHTML(speedText)}</td>
                    <td><span class="status-badge ${statusClass}">${this.escapeHTML(result.Status)}</span></td>
                    <td><button type="button" class="result-details-toggle" aria-expanded="${detailsOpen}" aria-controls="${detailsId}" aria-label="${safeIP} 的详细指标" onclick="UI.toggleResultDetails(this)">${detailsOpen ? '收起' : '详情'}</button></td>
                </tr>
                <tr class="result-details-row" id="${detailsId}" ${detailsOpen ? '' : 'hidden'}>
                    <td colspan="9"><dl>
                                <div><dt>Ping 方式</dt><dd>${this.escapeHTML(methodText)}</dd></div>
                                <div><dt>最小 / 最大延迟</dt><dd>${minMaxText}</dd></div>
                                <div><dt>网络抖动</dt><dd>${jitterText}</dd></div>
                                <div><dt>丢包率（成功 / 总计）</dt><dd>${lossText}</dd></div>
                                <div><dt>峰值下载速度</dt><dd>${peakText}</dd></div>
                    </dl></td>
                </tr>
            `;
        });

        html += '</tbody></table></div>';
        container.innerHTML = html;
        container.querySelector('.results-scroll').scrollLeft = scrollLeft;
    },

    toggleResultDetails(button) {
        const expanded = button.getAttribute('aria-expanded') !== 'true';
        button.setAttribute('aria-expanded', String(expanded));
        button.textContent = expanded ? '收起' : '详情';
        document.getElementById(button.getAttribute('aria-controls')).hidden = !expanded;
    },

    getStatusClass(status) {
        if (!status) return 'status-pending';
        if (status === '已完成' || status === 'Ping完成') return 'status-completed';
        if (status === '测试中' || status === '测速中' || status.startsWith('长Ping中')) return 'status-testing';
        if (['初筛完成', '待测试', '区域符合', '待确认', '区域不符', '机房未知'].includes(status)) return 'status-pending';
        if (status === '低速') return 'status-low-speed';
        return 'status-error';
    },

    renderDatacenterList(containerId, datacenters, onSelectChange, censusMap = new Map()) {
        const container = document.getElementById(containerId);
        if (!container) return;

        if (!datacenters || datacenters.length === 0) {
            container.innerHTML = '<div class="loading-state">暂无数据中心信息</div>';
            return;
        }

        const sorted = [...datacenters].sort((a, b) => {
            const infoA = censusMap.get(a.code);
            const infoB = censusMap.get(b.code);
            const ca = (infoA?.count || 0) + (infoA?.manual_count || 0);
            const cb = (infoB?.count || 0) + (infoB?.manual_count || 0);
            if (ca !== cb) return cb - ca;
            return a.code.localeCompare(b.code);
        });

        let html = '<div>';
        sorted.forEach(dc => {
            const info = censusMap.get(dc.code);
            let badge = '';
            if (info) {
                const latPart = info.min_latency_ms > 0 ? ` · ${Math.round(info.min_latency_ms)}ms` : '';
                if (info.count > 0) {
                    const nestedPart = info.nested_count > 0 ? ` · 含${info.nested_count}嵌套` : '';
                    const partialPart = info.partial_count > 0 ? ` · 含${info.partial_count}参考` : '';
                    const manualPart = info.manual_count > 0 && info.partial_count === 0 ? ` · 参考${info.manual_count}IP` : '';
                    badge = `<span class="datacenter-badge">${info.count}段${nestedPart}${partialPart}${manualPart}${latPart}</span>`;
                } else if (info.manual_count > 0) {
                    badge = `<span class="datacenter-badge">参考${info.manual_count}IP${latPart}</span>`;
                }
            }
            html += `
                <label>
                    <input type="checkbox" name="datacenter" value="${this.escapeHTML(dc.code)}">
                    <div>
                        <div>${this.escapeHTML(dc.code)}${badge}</div>
                        <div>${this.escapeHTML(dc.location)}</div>
                    </div>
                </label>
            `;
        });
        html += '</div>';
        container.innerHTML = html;

        const checkboxes = container.querySelectorAll('input[name="datacenter"]');
        checkboxes.forEach(cb => {
            cb.addEventListener('change', onSelectChange);
        });
    },

    renderURLs(containerId, urls) {
        const container = document.getElementById(containerId);
        if (!container) return;

        if (!urls || Object.keys(urls).length === 0) {
            container.innerHTML = '<div class="empty-state">暂无下载地址配置</div>';
            return;
        }

        let html = '<div class="advanced-grid">';
        for (const [key, value] of Object.entries(urls)) {
            html += `
                <div class="config-item">
                    <label for="url_${this.escapeHTML(key)}">${this.escapeHTML(key)}</label>
                    <input type="text" id="url_${this.escapeHTML(key)}" data-url-key="${this.escapeHTML(key)}" value="${this.escapeHTML(value)}" placeholder="输入下载地址">
                </div>
            `;
        }
        html += '</div>';
        container.innerHTML = html;
    },

    renderFileStatus(containerId, status) {
        const container = document.getElementById(containerId);
        if (!container) return;

        if (!status.missing_files || status.missing_files.length === 0) {
            container.innerHTML = '<div class="file-status-ok">✓ 所有数据文件已就绪</div>';
            return;
        }

        let html = '<div class="file-status-warning">';
        html += '⚠ 缺少以下数据文件: ' + status.missing_files.join(', ');
        html += '<br><small>点击"更新数据"按钮下载缺失的文件</small></div>';
        container.innerHTML = html;
    },

    showAlert(message) {
        alert(message);
    },

    confirm(message) {
        return confirm(message);
    }
};
