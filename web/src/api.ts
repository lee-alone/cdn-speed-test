import type {
    AppConfig,
    CensusMode,
    CensusResponse,
    DatacenterMode,
    DatacentersResponse,
    ExportFormat,
    IPType,
    ManualIPsResponse,
    ManualVerifyResponse,
    QualifiedResultsResponse,
    SortKey,
    SortOrder,
    SortedResultsResponse,
    TestStats,
    TestStatus,
    UpdateDataResponse,
    ValidateConfigResponse,
} from './types';

// 统一的请求封装：非 2xx 一律抛出带服务端错误信息的 Error，调用方只需 try/catch。
async function request<T>(url: string, init?: RequestInit): Promise<T> {
    const response = await fetch(url, init);
    if (!response.ok) {
        const body = (await response.json().catch(() => null)) as { error?: string } | null;
        throw new Error(body?.error || `请求失败（HTTP ${response.status}）`);
    }
    return response.json() as Promise<T>;
}

function jsonRequest(method: string, body?: unknown): RequestInit {
    const init: RequestInit = { method };
    if (body !== undefined) {
        init.headers = { 'Content-Type': 'application/json' };
        init.body = JSON.stringify(body);
    }
    return init;
}

export const api = {
    getConfig(): Promise<AppConfig> {
        return request<AppConfig>('/api/config');
    },

    // 配置校验失败时服务端返回 400 与 { valid: false, error }，
    // 这里直接解析响应体，让调用方拿到 valid 字段而不是异常。
    async validateConfig(config: AppConfig): Promise<ValidateConfigResponse> {
        const response = await fetch('/api/config/validate', jsonRequest('POST', config));
        return response.json() as Promise<ValidateConfigResponse>;
    },

    updateConfig(config: AppConfig): Promise<{ message: string }> {
        return request<{ message: string }>('/api/config', jsonRequest('POST', config));
    },

    updateDatacenterFilter(mode: DatacenterMode, selected: string[]): Promise<{ selected_count: number }> {
        return request('/api/datacenters/filter', jsonRequest('POST', { mode, selected }));
    },

    saveConfig(): Promise<{ message: string }> {
        return request<{ message: string }>('/api/config/save', jsonRequest('POST'));
    },

    startTest(): Promise<{ message: string }> {
        return request<{ message: string }>('/api/start', jsonRequest('POST'));
    },

    startDownloadTest(ips: string[]): Promise<{ message: string; count: number }> {
        return request<{ message: string; count: number }>('/api/speedtest/download', jsonRequest('POST', { ips }));
    },

    stopTest(): Promise<{ message: string }> {
        return request<{ message: string }>('/api/stop', jsonRequest('POST'));
    },

    clearResults(): Promise<{ message: string }> {
        return request<{ message: string }>('/api/results', jsonRequest('DELETE'));
    },

    updateData(): Promise<UpdateDataResponse> {
        return request<UpdateDataResponse>('/api/update', jsonRequest('POST', { force: true }));
    },

    getStatus(): Promise<TestStatus> {
        return request<TestStatus>('/api/status');
    },

    getStats(): Promise<TestStats> {
        return request<TestStats>('/api/stats');
    },

    getDatacenters(): Promise<DatacentersResponse> {
        return request<DatacentersResponse>('/api/datacenters');
    },

    getPrefixCensus(ipType: IPType, useTLS: boolean): Promise<CensusResponse> {
        const params = new URLSearchParams({ ip_type: ipType, use_tls: String(useTLS) });
        return request<CensusResponse>(`/api/census?${params.toString()}`);
    },

    startPrefixCensus(mode: CensusMode): Promise<{ message: string; mode: string; samples: number }> {
        return request('/api/census/start', jsonRequest('POST', { mode }));
    },

    clearPrefixCensus(): Promise<{ message: string }> {
        return request<{ message: string }>('/api/census', jsonRequest('DELETE'));
    },

    getManualIPs(ipType: IPType | 'all', useTLS: boolean): Promise<ManualIPsResponse> {
        const params = new URLSearchParams({ ip_type: ipType, use_tls: String(useTLS) });
        return request<ManualIPsResponse>(`/api/manual-ips?${params.toString()}`);
    },

    verifyManualIPs(addresses: string, useTLS: boolean): Promise<ManualVerifyResponse> {
        return request<ManualVerifyResponse>('/api/manual-ips/verify', jsonRequest('POST', { addresses, use_tls: useTLS }));
    },

    deleteManualIP(params: { ip?: string; prefix?: string; ipType?: IPType | 'all'; useTLS: boolean }): Promise<{ message: string }> {
        const query = new URLSearchParams();
        if (params.ip) query.set('ip', params.ip);
        if (params.prefix) query.set('prefix', params.prefix);
        if (params.ipType) query.set('ip_type', params.ipType);
        query.set('use_tls', String(params.useTLS));
        return request<{ message: string }>(`/api/manual-ips?${query.toString()}`, jsonRequest('DELETE'));
    },

    getSortedResults(sort: SortKey, order: SortOrder): Promise<SortedResultsResponse> {
        const params = new URLSearchParams({ sort, order });
        return request<SortedResultsResponse>(`/api/results/sorted?${params.toString()}`);
    },

    getQualifiedResults(): Promise<QualifiedResultsResponse> {
        return request<QualifiedResultsResponse>('/api/results/qualified');
    },

    // 导出走文件下载，不经过 JSON 解析。
    getExportUrl(format: ExportFormat, sort: SortKey, order: SortOrder, qualified: boolean): string {
        const params = new URLSearchParams({ sort, order, qualified: String(qualified) });
        return `/api/results/export/${format}?${params.toString()}`;
    },
};
