import { useCallback, useEffect, useRef, useState } from 'react';
import { api } from '../api';
import type { CustomPrefix, IPType, ManualRecord, ManualVerifyItem, ManualVerifySummary } from '../types';
import { useDialogs } from './useDialogs';

// 已知机房 IP 验证与参考记录管理。
// enabled 在服务端配置加载完成前为 false，避免用默认 IP 类型多发一次请求。
export function useManualVerify(ipType: IPType, useTLS: boolean, enabled: boolean) {
    const dialogs = useDialogs();
    const [records, setRecords] = useState<ManualRecord[]>([]);
    const [customPrefixes, setCustomPrefixes] = useState<CustomPrefix[]>([]);
    const [filterByIPType, setFilterByIPType] = useState(true);
    const [loading, setLoading] = useState(false);
    const [verifying, setVerifying] = useState(false);
    const [verifyItems, setVerifyItems] = useState<ManualVerifyItem[]>([]);
    const [verifySummary, setVerifySummary] = useState<ManualVerifySummary | null>(null);

    const refresh = useCallback(
        async (filterByType = filterByIPType) => {
            setLoading(true);
            try {
                const data = await api.getManualIPs(filterByType ? ipType : 'all', useTLS);
                setRecords(data.records || []);
                setCustomPrefixes(data.custom_prefixes || []);
            } catch (error) {
                console.error('读取参考记录失败:', error);
            } finally {
                setLoading(false);
            }
        },
        [ipType, useTLS, filterByIPType],
    );

    const changeFilterByIPType = useCallback(
        (next: boolean) => {
            setFilterByIPType(next);
            void refresh(next);
        },
        [refresh],
    );

    // IP 类型或 TLS 变化会切换参考记录的作用域，需要重新读取。
    // 通过 ref 调用最新的 refresh，避免把「仅看当前 IP 类型」的变化带进这个副作用。
    const refreshRef = useRef(refresh);
    refreshRef.current = refresh;
    useEffect(() => {
        if (enabled) void refreshRef.current();
    }, [enabled, ipType, useTLS]);

    const verify = useCallback(
        async (addresses: string) => {
            const trimmed = addresses.trim();
            if (!trimmed) {
                dialogs.notice('请输入 IP 地址', ['在输入框里填写一个或多个 IPv4 / IPv6 地址，用换行、空格或逗号分隔。'], 'warn');
                return false;
            }
            setVerifying(true);
            try {
                const data = await api.verifyManualIPs(trimmed, useTLS);
                setVerifyItems(data.results || []);
                setVerifySummary(data.summary || null);

                const s = data.summary;
                if (s && (s.added > 0 || s.updated > 0)) {
                    dialogs.toast(`已收录 ${s.added + s.updated} 条新机房参考记录`, 'good');
                } else if (s && s.unchanged > 0 && s.failed === 0 && s.invalid === 0) {
                    dialogs.toast('验证结果与本机记录一致，未改动');
                }
                return true;
            } catch (error) {
                dialogs.notice('IP 验证失败', [error instanceof Error ? error.message : '请求失败'], 'danger');
                return false;
            } finally {
                setVerifying(false);
            }
        },
        [useTLS, dialogs],
    );

    const clearVerify = useCallback(() => {
        setVerifyItems([]);
        setVerifySummary(null);
    }, []);

    const removeRecord = useCallback(
        async (ip: string) => {
            try {
                await api.deleteManualIP({ ip, useTLS });
                await refresh();
                dialogs.toast(`已删除参考记录 ${ip}`);
            } catch (error) {
                dialogs.notice('删除失败', [error instanceof Error ? error.message : '请求失败'], 'danger');
            }
        },
        [useTLS, refresh, dialogs],
    );

    const clearRecords = useCallback(async () => {
        const accepted = await dialogs.confirm('清空后，这些新机房参考将不再参与指定机房优选。', {
            title: '清空参考记录',
            confirmLabel: '清空',
            danger: true,
        });
        if (!accepted) return;
        try {
            await api.deleteManualIP({ ipType: filterByIPType ? ipType : 'all', useTLS });
            await refresh();
            dialogs.toast('已清理参考 IP 记录');
        } catch (error) {
            dialogs.notice('清理失败', [error instanceof Error ? error.message : '请求失败'], 'danger');
        }
    }, [filterByIPType, ipType, useTLS, refresh, dialogs]);

    const removePrefix = useCallback(
        async (prefix: string) => {
            try {
                await api.deleteManualIP({ prefix, useTLS });
                await refresh();
                dialogs.toast(`已移除扩展网段 ${prefix}`);
            } catch (error) {
                dialogs.notice('移除扩展网段失败', [error instanceof Error ? error.message : '请求失败'], 'danger');
            }
        },
        [useTLS, refresh, dialogs],
    );

    return {
        records,
        customPrefixes,
        filterByIPType,
        changeFilterByIPType,
        loading,
        verifying,
        verifyItems,
        verifySummary,
        verify,
        clearVerify,
        refresh,
        removeRecord,
        clearRecords,
        removePrefix,
    };
}
