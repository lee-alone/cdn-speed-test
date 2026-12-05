import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { api } from '../api';
import type { CensusMode, CensusResponse, ColoSummary, Datacenter, DatacentersResponse, IPType } from '../types';

// 机房粗检：网段 → 机房 的分类缓存，以及可选机房列表。
// enabled 在服务端配置加载完成前为 false，避免用默认 IP 类型多发一次请求。
export function useCensus(ipType: IPType, useTLS: boolean, enabled: boolean) {
    const [datacenters, setDatacenters] = useState<Datacenter[]>([]);
    const [census, setCensus] = useState<CensusResponse | null>(null);
    const [loadingCensus, setLoadingCensus] = useState(false);
    const [loadingDatacenters, setLoadingDatacenters] = useState(false);
    const datacentersLoaded = useRef(false);
    const datacentersLoading = useRef(false);

    const refreshCensus = useCallback(async () => {
        setLoadingCensus(true);
        try {
            setCensus(await api.getPrefixCensus(ipType, useTLS));
        } catch (error) {
            console.error('读取机房粗检摘要失败:', error);
        } finally {
            setLoadingCensus(false);
        }
    }, [ipType, useTLS]);

    // 机房列表只在首次读取；更新数据后用 force 重新读取。
    // 已加载时返回 null，调用方据此判断是否需要采用返回的筛选状态。
    const loadDatacenters = useCallback(async (force = false): Promise<DatacentersResponse | null> => {
        if (datacentersLoading.current) return null;
        if (datacentersLoaded.current && !force) return null;
        datacentersLoading.current = true;
        setLoadingDatacenters(true);
        try {
            const data = await api.getDatacenters();
            setDatacenters([...data.datacenters].sort((a, b) => a.code.localeCompare(b.code)));
            datacentersLoaded.current = true;
            return data;
        } catch (error) {
            console.error('读取机房列表失败:', error);
            return null;
        } finally {
            datacentersLoading.current = false;
            setLoadingDatacenters(false);
        }
    }, []);

    // IP 类型或 TLS 变化会切换粗检缓存的作用域，需要重新读取。
    useEffect(() => {
        if (enabled) void refreshCensus();
    }, [enabled, refreshCensus]);

    const coloMap = useMemo(() => {
        const map = new Map<string, ColoSummary>();
        for (const item of census?.colos || []) map.set(item.code, item);
        return map;
    }, [census]);

    const missingCount = census ? Math.max(0, census.source_total - census.cached_total) : 0;

    return {
        datacenters,
        loadingDatacenters,
        loadDatacenters,
        census,
        coloMap,
        missingCount,
        loadingCensus,
        refreshCensus,
        startCensus: (mode: CensusMode) => api.startPrefixCensus(mode),
        clearCensus: () => api.clearPrefixCensus(),
    };
}
