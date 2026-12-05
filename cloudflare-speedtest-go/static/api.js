const API = {
    async getConfig() {
        const response = await fetch('/api/config');
        if (!response.ok) throw new Error('Failed to load config');
        return response.json();
    },

    async validateConfig(config) {
        const response = await fetch('/api/config/validate', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(config)
        });
        return response.json();
    },

    async updateConfig(config) {
        const response = await fetch('/api/config', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(config)
        });
        if (!response.ok) {
            const errorData = await response.json();
            throw new Error(errorData.error || 'Failed to update config');
        }
        return response.json();
    },

    async updateDatacenterFilter(mode, selected) {
        const response = await fetch('/api/datacenters/filter', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ mode, selected })
        });
        return response.ok;
    },

    async saveConfig() {
        const response = await fetch('/api/config/save', { method: 'POST' });
        if (!response.ok) {
            const errorData = await response.json();
            throw new Error(errorData.error || 'Failed to save config to file');
        }
    },

    async startTest() {
        const response = await fetch('/api/start', { method: 'POST' });
        if (!response.ok) {
            const errorData = await response.json().catch(() => ({}));
            throw new Error(errorData.error || 'Failed to start test');
        }
        return response.json();
    },

    async startDownloadTest(ips) {
        const response = await fetch('/api/speedtest/download', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ ips: ips || [] })
        });
        if (!response.ok) {
            const errorData = await response.json().catch(() => ({}));
            throw new Error(errorData.error || 'Failed to start download test');
        }
        return response.json();
    },

    async stopTest() {
        const response = await fetch('/api/stop', { method: 'POST' });
        if (!response.ok) throw new Error('Failed to stop test');
    },

    async clearResults() {
        const response = await fetch('/api/results', { method: 'DELETE' });
        if (!response.ok) throw new Error('Failed to clear results');
    },

    async updateData() {
        const response = await fetch('/api/update', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ force: true })
        });
        if (!response.ok) {
            const errorData = await response.json().catch(() => ({}));
            throw new Error(errorData.error || 'Failed to update data');
        }
        return response.json();
    },

    async getStatus() {
        const response = await fetch('/api/status');
        if (!response.ok) throw new Error('Failed to get status');
        return response.json();
    },

    async getDatacenters() {
        const response = await fetch('/api/datacenters');
        if (!response.ok) throw new Error('Failed to load datacenters');
        return response.json();
    },

    async getPrefixCensus(ipType, useTLS) {
        const params = new URLSearchParams();
        if (ipType) params.set('ip_type', ipType);
        if (typeof useTLS === 'boolean') params.set('use_tls', String(useTLS));
        const response = await fetch(`/api/census?${params.toString()}`);
        if (!response.ok) throw new Error('Failed to load prefix census');
        return response.json();
    },

    buildPrefixCensusExportURL(colo, ipType, useTLS, format = 'json', download = false) {
        const params = new URLSearchParams();
        params.set('colo', colo);
        if (ipType) params.set('ip_type', ipType);
        if (typeof useTLS === 'boolean') params.set('use_tls', String(useTLS));
        if (format) params.set('format', format);
        if (download) params.set('download', '1');
        return `/api/census/export?${params.toString()}`;
    },

    async exportPrefixCensusByColo(colo, ipType, useTLS) {
        const url = this.buildPrefixCensusExportURL(colo, ipType, useTLS, 'json', false);
        const response = await fetch(url);
        if (!response.ok) {
            const errorData = await response.json().catch(() => ({}));
            throw new Error(errorData.error || 'Failed to export colo records');
        }
        return response.json();
    },

    async startPrefixCensus(mode = 'all') {
        const response = await fetch('/api/census/start', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ mode })
        });
        if (!response.ok) {
            const errorData = await response.json().catch(() => ({}));
            throw new Error(errorData.error || 'Failed to start prefix census');
        }
        return response.json();
    },

    async clearPrefixCensus() {
        const response = await fetch('/api/census', { method: 'DELETE' });
        if (!response.ok) {
            const errorData = await response.json().catch(() => ({}));
            throw new Error(errorData.error || 'Failed to clear prefix census');
        }
        return response.json();
    },

    async getManualIPs(ipType = 'all', useTLS) {
        const params = new URLSearchParams();
        if (ipType) params.set('ip_type', ipType);
        if (typeof useTLS === 'boolean') params.set('use_tls', String(useTLS));
        const response = await fetch(`/api/manual-ips?${params.toString()}`);
        if (!response.ok) {
            const errorData = await response.json().catch(() => ({}));
            throw new Error(errorData.error || 'Failed to load manual reference IPs');
        }
        return response.json();
    },

    async verifyManualIPs(addresses, useTLS) {
        const body = { addresses };
        if (typeof useTLS === 'boolean') body.use_tls = useTLS;
        const response = await fetch('/api/manual-ips/verify', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(body)
        });
        if (!response.ok) {
            const errorData = await response.json().catch(() => ({}));
            throw new Error(errorData.error || 'Failed to verify IP addresses');
        }
        return response.json();
    },

    async deleteManualIP({ ip = '', prefix = '', ipType = '', useTLS } = {}) {
        const params = new URLSearchParams();
        if (ip) params.set('ip', ip);
        if (prefix) params.set('prefix', prefix);
        if (ipType) params.set('ip_type', ipType);
        if (typeof useTLS === 'boolean') params.set('use_tls', String(useTLS));
        const response = await fetch(`/api/manual-ips?${params.toString()}`, { method: 'DELETE' });
        if (!response.ok) {
            const errorData = await response.json().catch(() => ({}));
            throw new Error(errorData.error || 'Failed to delete manual reference IP');
        }
        return response.json();
    },

    async getResults() {
        const response = await fetch('/api/results');
        if (!response.ok) throw new Error('Failed to fetch results');
        return response.json();
    },

    async getSortedResults(sort, order) {
        const response = await fetch(`/api/results/sorted?sort=${sort}&order=${order}`);
        if (!response.ok) throw new Error('Failed to load sorted results');
        return response.json();
    },

    async getQualifiedResults() {
        const response = await fetch('/api/results/qualified');
        if (!response.ok) throw new Error('Failed to load qualified results');
        return response.json();
    },

    async getStats() {
        const response = await fetch('/api/stats');
        if (!response.ok) throw new Error('Failed to fetch stats');
        return response.json();
    }
};
