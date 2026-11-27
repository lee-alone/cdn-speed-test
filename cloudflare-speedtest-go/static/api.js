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
