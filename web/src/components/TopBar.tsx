import type { ThemePreference } from '../hooks/useTheme';

interface TopBarProps {
    statusText: string;
    running: boolean;
    theme: ThemePreference;
    onToggleTheme: () => void;
}

function SunIcon() {
    return (
        <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" aria-hidden="true">
            <circle cx="12" cy="12" r="4" />
            <path d="M12 2v2M12 20v2M4.93 4.93l1.41 1.41M17.66 17.66l1.41 1.41M2 12h2M20 12h2M4.93 19.07l1.41-1.41M17.66 6.34l1.41-1.41" />
        </svg>
    );
}

function MoonIcon() {
    return (
        <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <path d="M20 14.5A8.5 8.5 0 0 1 9.5 4a7 7 0 1 0 10.5 10.5Z" />
        </svg>
    );
}

// 顶栏：标题、当前运行状态、主题切换。
export function TopBar({ statusText, running, theme, onToggleTheme }: TopBarProps) {
    const nextTheme = theme === 'dark' ? '亮色' : '暗色';
    return (
        <header className="topbar">
            <div>
                <h1 className="topbar-title">Cloudflare IP 优选测速</h1>
                <p className="topbar-sub">用 Ping 和下载速度，快速找到当前网络更稳定的节点。</p>
            </div>
            <div className="topbar-side">
                <div className={`run-status${running ? ' is-running' : ''}`} role="status" aria-live="polite">
                    <span className="run-dot" aria-hidden="true" />
                    <span className="run-status-text">{statusText}</span>
                </div>
                <button
                    type="button"
                    className="icon-button"
                    onClick={onToggleTheme}
                    aria-label={`切换到${nextTheme}主题`}
                    title={`切换到${nextTheme}主题`}
                >
                    {theme === 'dark' ? <SunIcon /> : <MoonIcon />}
                </button>
            </div>
        </header>
    );
}
