import { useCallback, useEffect, useState } from 'react';

export type ThemePreference = 'light' | 'dark';

const STORAGE_KEY = 'cfspeed-theme';

// 主题：默认跟随系统，手动切换后写入 <html data-theme> 并记住选择。
export function useTheme() {
    const [theme, setThemeState] = useState<ThemePreference>(() => {
        try {
            const saved = localStorage.getItem(STORAGE_KEY);
            if (saved === 'light' || saved === 'dark') return saved;
        } catch {
            // 隐私模式下本地存储不可用，回落到系统设置
        }
        return window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light';
    });

    useEffect(() => {
        document.documentElement.dataset.theme = theme;
    }, [theme]);

    const setTheme = useCallback((next: ThemePreference) => {
        setThemeState(next);
        try {
            localStorage.setItem(STORAGE_KEY, next);
        } catch {
            // 存不进去也不影响本次会话内的切换
        }
    }, []);

    const toggleTheme = useCallback(() => {
        setThemeState((current) => {
            const next = current === 'dark' ? 'light' : 'dark';
            try {
                localStorage.setItem(STORAGE_KEY, next);
            } catch {
                // 同上
            }
            return next;
        });
    }, []);

    return { theme, setTheme, toggleTheme };
}
