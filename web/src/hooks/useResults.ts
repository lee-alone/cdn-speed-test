import { useCallback, useRef, useState } from 'react';
import { api } from '../api';
import type { SortKey, SortOrder, SpeedTestResult } from '../types';

// 结果列表：排序、筛选与重新读取。
export function useResults() {
    const [results, setResults] = useState<SpeedTestResult[]>([]);
    const [sort, setSort] = useState<SortKey>('stability');
    const [order, setOrder] = useState<SortOrder>('desc');
    const [qualifiedOnly, setQualifiedOnlyState] = useState(false);
    const [loading, setLoading] = useState(false);
    // 查询条件同步写入 ref：轮询回调里拿到的 refresh 不会因闭包而读到旧条件。
    const query = useRef({ sort: 'stability' as SortKey, order: 'desc' as SortOrder, qualifiedOnly: false });
    // 防止慢响应覆盖新请求的结果。
    const requestSeq = useRef(0);

    const refresh = useCallback(async (): Promise<SpeedTestResult[] | null> => {
        const { sort: s, order: o, qualifiedOnly: q } = query.current;
        const seq = ++requestSeq.current;
        setLoading(true);
        try {
            const data = q ? await api.getQualifiedResults() : await api.getSortedResults(s, o);
            const list = data.results || [];
            if (seq === requestSeq.current) setResults(list);
            return list;
        } catch (error) {
            console.error('读取结果失败:', error);
            return null;
        } finally {
            if (seq === requestSeq.current) setLoading(false);
        }
    }, []);

    const setQualifiedOnly = useCallback((next: boolean) => {
        query.current.qualifiedOnly = next;
        setQualifiedOnlyState(next);
    }, []);

    const changeSort = useCallback(
        (next: SortKey) => {
            query.current.sort = next;
            setSort(next);
            void refresh();
        },
        [refresh],
    );

    const changeOrder = useCallback(
        (next: SortOrder) => {
            query.current.order = next;
            setOrder(next);
            void refresh();
        },
        [refresh],
    );

    const changeQualifiedOnly = useCallback(
        (next: boolean) => {
            setQualifiedOnly(next);
            void refresh();
        },
        [setQualifiedOnly, refresh],
    );

    return {
        results,
        setResults,
        sort,
        order,
        qualifiedOnly,
        // 只改查询条件、不重新读取；下一次轮询会用新条件拉取。
        setQualifiedOnly,
        loading,
        refresh,
        changeSort,
        changeOrder,
        changeQualifiedOnly,
    };
}
