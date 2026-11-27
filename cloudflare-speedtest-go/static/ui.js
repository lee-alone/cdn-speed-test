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

        const expandedIPs = new Set(Array.from(container.querySelectorAll('.result-details[open]'))
            .map(details => details.closest('.ip-card').dataset.ip));
        if (!results || results.length === 0) {
            container.innerHTML = '<div class="empty-state">暂无匹配的节点。开始 Ping 优选，或调整结果筛选。</div>';
            return;
        }

        let html = '<div class="results-grid">';

        results.forEach(result => {
            const statusClass = this.getStatusClass(result.Status);
            const isRanked = result.Rank > 0;
            const cardClass = isRanked ? 'ip-card card-ranked' : 'ip-card';
            const rankBadge = isRanked
                ? `<span class="rank-badge rank-top">#${result.Rank} 最优</span>`
                : `<span class="rank-badge">初筛</span>`;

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

            html += `
                <div class="${cardClass}" data-ip="${safeIP}">
                    <div class="ip-card-header">
                        <div class="ip-card-left">
                            ${checkboxHTML}
                            ${rankBadge}
                        </div>
                        <span class="status-badge ${statusClass}">${this.escapeHTML(result.Status)}</span>
                    </div>

                    <button type="button" class="ip-address-box" onclick="copyIPAddress(event, '${safeIP}', this)" oncontextmenu="copyIPAddress(event, '${safeIP}', this)" aria-label="复制 IP 地址 ${safeIP}" title="点击复制 IP 地址">
                        <span>${safeIP}</span>
                        <span class="copy-hint">复制</span>
                    </button>

                    <div class="ip-metrics-grid">
                        <div class="metric-cell">
                            <span class="metric-label">平均延迟</span>
                            <span class="metric-value">${latencyText}</span>
                        </div>
                        <div class="metric-cell">
                            <span class="metric-label">丢包率</span>
                            <span class="metric-value">${result.PingSent > 0 ? `${result.LossRate.toFixed(1)}%` : '-'}</span>
                        </div>
                        <div class="metric-cell">
                            <span class="metric-label">下载速度</span>
                            <span class="metric-value ${result.PeakSpeed > 0 ? 'highlight-speed' : ''}">${speedText}</span>
                        </div>
                    </div>
                    <div class="result-footer">
                        <span class="node-location">${this.escapeHTML(dcText)}</span>
                        <details class="result-details" ${expandedIPs.has(result.IP) ? 'open' : ''}>
                            <summary>详细指标</summary>
                            <dl>
                                <div><dt>Ping 方式</dt><dd>${this.escapeHTML(methodText)}</dd></div>
                                <div><dt>最小 / 最大延迟</dt><dd>${minMaxText}</dd></div>
                                <div><dt>网络抖动</dt><dd>${jitterText}</dd></div>
                                <div><dt>丢包率（成功 / 总计）</dt><dd>${lossText}</dd></div>
                                <div><dt>峰值下载速度</dt><dd>${peakText}</dd></div>
                            </dl>
                        </details>
                    </div>
                </div>
            `;
        });

        html += '</div>';
        container.innerHTML = html;
    },

    getStatusClass(status) {
        if (!status) return 'status-pending';
        if (status === '已完成' || status === 'Ping完成') return 'status-completed';
        if (status === '测试中' || status === '测速中' || status.startsWith('长Ping中')) return 'status-testing';
        if (status === '初筛完成' || status === '待测试') return 'status-pending';
        if (status === '低速') return 'status-low-speed';
        return 'status-error';
    },

    renderDatacenterList(containerId, datacenters, onSelectChange) {
        const container = document.getElementById(containerId);
        if (!container) return;

        if (!datacenters || datacenters.length === 0) {
            container.innerHTML = '<div class="loading-state">暂无数据中心信息</div>';
            return;
        }

        let html = '<div>';
        datacenters.forEach(dc => {
            html += `
                <label>
                    <input type="checkbox" name="datacenter" value="${this.escapeHTML(dc.code)}">
                    <div>
                        <div>${this.escapeHTML(dc.code)}</div>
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
