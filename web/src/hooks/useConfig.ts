import { useCallback, useState } from 'react';
import { api } from '../api';
import { DEFAULT_FORM, configFromForm, formFromConfig, type FormState } from '../formState';
import type { AppConfig } from '../types';

export interface PersistOptions {
    /** 先调用 /api/config/validate 校验，失败时抛出带服务端信息的错误。默认 true。 */
    validate?: boolean;
    /** 同步机房筛选到服务端。默认 true。 */
    applyFilter?: boolean;
    /** 写入 config.yaml。默认 true。 */
    save?: boolean;
}

// 服务端配置与表单：表单改动先留在本地，开始测试或粗检时再一次性提交。
export function useConfig() {
    const [serverConfig, setServerConfig] = useState<AppConfig | null>(null);
    const [form, setForm] = useState<FormState>(DEFAULT_FORM);
    const [loading, setLoading] = useState(true);
    const [loadError, setLoadError] = useState<string | null>(null);

    const load = useCallback(async () => {
        setLoading(true);
        setLoadError(null);
        try {
            const config = await api.getConfig();
            setServerConfig(config);
            setForm(formFromConfig(config));
            return config;
        } catch (error) {
            setLoadError(error instanceof Error ? error.message : '读取配置失败');
            return null;
        } finally {
            setLoading(false);
        }
    }, []);

    const updateField = useCallback(<K extends keyof FormState>(key: K, value: FormState[K]) => {
        setForm((current) => ({ ...current, [key]: value }));
    }, []);

    // 表单 → 服务端：校验、更新内存配置、同步机房筛选、落盘。
    const persist = useCallback(
        async (selectedDatacenters: string[], options: PersistOptions = {}): Promise<AppConfig> => {
            const { validate = true, applyFilter = true, save = true } = options;
            const config = configFromForm(form, serverConfig);

            if (applyFilter && config.ui.datacenter_filter === 'selected' && selectedDatacenters.length === 0) {
                throw new Error('请至少选择一个数据中心');
            }
            if (validate) {
                const result = await api.validateConfig(config);
                if (!result.valid) throw new Error(result.error || '配置验证失败');
            }

            await api.updateConfig(config);
            if (applyFilter) await api.updateDatacenterFilter(config.ui.datacenter_filter, selectedDatacenters);
            if (save) await api.saveConfig();

            setServerConfig(config);
            return config;
        },
        [form, serverConfig],
    );

    return { serverConfig, form, setForm, updateField, loading, loadError, load, persist };
}
