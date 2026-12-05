import { useCallback, useEffect, useRef, useState } from 'react';
import { api } from '../api';
import type { SpeedTestResult, TestStats, TestStatus } from '../types';
import { isCensusPhase, isPingEligible } from '../utils/format';

// 轮询节奏：正常 700ms，读取失败时退避到 1.6s。
const POLL_INTERVAL_MS = 700;
const POLL_RETRY_MS = 1600;
// 非持续搜索（普通 Ping 优选、下载测速）的看门狗：30 分钟无结果则自动停止。
const WATCHDOG_MS = 30 * 60 * 1000;

export type RunKind = 'idle' | 'ping' | 'download' | 'census';

export interface SessionState {
    running: boolean;
    kind: RunKind;
    statusText: string;
    phase: string;
    phaseCurrent: number;
    phaseTotal: number;
    pingCompleted: boolean;
    stats: TestStats | null;
    missingFiles: string[];
    /** 指定机房搜索尚未结束时为 true：结束后自动切到「仅显示优选节点」。 */
    searchPending: boolean;
    /** 机房粗检进行中：轮询只刷新粗检摘要，不刷新结果表。 */
    censusRunning: boolean;
}

const INITIAL: SessionState = {
    running: false,
    kind: 'idle',
    statusText: '就绪',
    phase: 'idle',
    phaseCurrent: 0,
    phaseTotal: 0,
    pingCompleted: false,
    stats: null,
    missingFiles: [],
    searchPending: false,
    censusRunning: false,
};

export interface StartOptions {
    kind: RunKind;
    statusText: string;
    /** 持续搜索（指定机房搜索、粗检）不设看门狗，直到找到足够节点或用户停止。 */
    continuous?: boolean;
    searchPending?: boolean;
    censusRunning?: boolean;
}

interface SessionActions {
    begin: (options: StartOptions) => void;
    /** 只更新状态文字（启动请求发出前给出反馈），不启动轮询。 */
    announce: (statusText: string) => void;
    /** 立即读取一次状态：仍在测试则继续轮询，已结束则收尾。 */
    settle: (statusText?: string) => Promise<void>;
    /** 读取一次状态与统计，不启动轮询（用于初始化与更新数据后）。 */
    sync: () => Promise<TestStatus | null>;
    /** 回到初始状态（清空结果后调用）。 */
    reset: () => void;
}

interface UseSessionOptions {
    /** 每次轮询读到新状态后调用：刷新结果表或粗检摘要。 */
    onPoll: (status: TestStatus, session: SessionState) => Promise<void> | void;
    /** 指定机房搜索结束（自然结束或被停止）时调用一次。 */
    onSearchSettled: () => void;
    /** 看门狗触发时调用（负责调用 /api/stop）。 */
    onWatchdog: () => void;
}

export function useSession({ onPoll, onSearchSettled, onWatchdog }: UseSessionOptions): SessionState & SessionActions {
    const [session, setSession] = useState<SessionState>(INITIAL);
    const pollTimer = useRef<number | null>(null);
    const watchdogTimer = useRef<number | null>(null);
    // 回调与状态始终取最新值，避免因依赖变化而重启轮询链。
    const callbacks = useRef({ onPoll, onSearchSettled, onWatchdog });
    callbacks.current = { onPoll, onSearchSettled, onWatchdog };
    const sessionRef = useRef(session);
    sessionRef.current = session;

    const clearTimers = useCallback(() => {
        if (pollTimer.current !== null) {
            window.clearTimeout(pollTimer.current);
            pollTimer.current = null;
        }
        if (watchdogTimer.current !== null) {
            window.clearTimeout(watchdogTimer.current);
            watchdogTimer.current = null;
        }
    }, []);

    useEffect(() => clearTimers, [clearTimers]);

    const apply = useCallback((next: SessionState) => {
        sessionRef.current = next;
        setSession(next);
    }, []);

    const finish = useCallback(
        (statusText: string, patch?: Partial<SessionState>) => {
            clearTimers();
            apply({ ...sessionRef.current, ...patch, running: false, statusText });
        },
        [clearTimers, apply],
    );

    // 读到「已结束」的状态：更新会话、通知搜索结束、刷新数据、停止轮询。
    const finalize = useCallback(
        async (status: TestStatus, stats: TestStats) => {
            const current = sessionRef.current;
            const settled = current.searchPending;
            const next: SessionState = {
                ...current,
                phase: status.phase,
                phaseCurrent: status.phase_current,
                phaseTotal: status.phase_total,
                pingCompleted: status.ping_completed,
                missingFiles: status.missing_files || [],
                stats,
                searchPending: false,
                censusRunning: false,
                statusText: status.phase_message || '已完成',
            };
            apply(next);
            if (settled) callbacks.current.onSearchSettled();
            await callbacks.current.onPoll(status, next);
            finish(status.phase_message || '已完成', { searchPending: false, censusRunning: false });
        },
        [apply, finish],
    );

    const poll = useCallback(async () => {
        pollTimer.current = null;
        try {
            const [status, stats] = await Promise.all([api.getStatus(), api.getStats()]);
            if (!status.testing) {
                await finalize(status, stats);
                return;
            }
            const current = sessionRef.current;
            const next: SessionState = {
                ...current,
                phase: status.phase,
                phaseCurrent: status.phase_current,
                phaseTotal: status.phase_total,
                pingCompleted: status.ping_completed,
                missingFiles: status.missing_files || [],
                stats,
                censusRunning: current.censusRunning || isCensusPhase(status.phase),
                statusText: status.phase_message || (stats.CurrentIP ? `测试中：${stats.CurrentIP}` : current.statusText),
            };
            apply(next);
            await callbacks.current.onPoll(status, next);
            pollTimer.current = window.setTimeout(() => void poll(), POLL_INTERVAL_MS);
        } catch (error) {
            console.error('轮询状态失败:', error);
            if (sessionRef.current.running) {
                pollTimer.current = window.setTimeout(() => void poll(), POLL_RETRY_MS);
            }
        }
    }, [apply, finalize]);

    const begin = useCallback(
        (options: StartOptions) => {
            clearTimers();
            apply({
                ...sessionRef.current,
                running: true,
                kind: options.kind,
                statusText: options.statusText,
                searchPending: options.searchPending ?? false,
                censusRunning: options.censusRunning ?? false,
            });
            if (!options.continuous) {
                watchdogTimer.current = window.setTimeout(() => callbacks.current.onWatchdog(), WATCHDOG_MS);
            }
            pollTimer.current = window.setTimeout(() => void poll(), 500);
        },
        [clearTimers, apply, poll],
    );

    const settle = useCallback(
        async (statusText?: string) => {
            try {
                const [status, stats] = await Promise.all([api.getStatus(), api.getStats()]);
                if (!status.testing) {
                    await finalize(status, stats);
                    return;
                }
                begin({
                    kind: sessionRef.current.kind,
                    statusText: statusText || status.phase_message || sessionRef.current.statusText,
                    continuous: true,
                    searchPending: sessionRef.current.searchPending,
                    censusRunning: sessionRef.current.censusRunning,
                });
            } catch (error) {
                console.error('读取状态失败:', error);
            }
        },
        [begin, finalize],
    );

    const sync = useCallback(async () => {
        try {
            const [status, stats] = await Promise.all([api.getStatus(), api.getStats()]);
            apply({
                ...sessionRef.current,
                phase: status.phase,
                phaseCurrent: status.phase_current,
                phaseTotal: status.phase_total,
                pingCompleted: status.ping_completed,
                missingFiles: status.missing_files || [],
                stats,
                statusText: status.phase_message || sessionRef.current.statusText,
            });
            return status;
        } catch (error) {
            console.error('读取状态失败:', error);
            return null;
        }
    }, [apply]);

    const reset = useCallback(() => {
        clearTimers();
        apply({ ...INITIAL, missingFiles: sessionRef.current.missingFiles });
    }, [clearTimers, apply]);

    const announce = useCallback(
        (statusText: string) => {
            apply({ ...sessionRef.current, statusText });
        },
        [apply],
    );

    return { ...session, begin, announce, settle, sync, reset };
}

// 供页面判断是否需要展示「开始下载测速」按钮。
export function canStartDownload(session: SessionState, results: SpeedTestResult[]): boolean {
    return !session.running && session.pingCompleted && results.some(isPingEligible);
}
