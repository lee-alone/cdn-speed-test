import { createContext, useCallback, useContext, useEffect, useRef, useState, type ReactNode } from 'react';
import { createPortal } from 'react-dom';
import { useFocusTrap } from './useFocusTrap';

// 提示与对话框：取代浏览器原生 alert/confirm，样式跟随主题，且不阻塞页面渲染。
type Tone = 'info' | 'good' | 'warn' | 'danger';

interface ToastState {
    id: number;
    message: string;
    tone: Tone;
}

interface NoticeState {
    title: string;
    lines: string[];
    tone: Tone;
}

interface ConfirmState {
    title: string;
    message: string;
    confirmLabel: string;
    danger: boolean;
    resolve: (accepted: boolean) => void;
}

interface DialogsValue {
    toast: (message: string, tone?: Tone) => void;
    notice: (title: string, lines: string[], tone?: Tone) => void;
    confirm: (message: string, options?: { title?: string; confirmLabel?: string; danger?: boolean }) => Promise<boolean>;
}

const DialogsContext = createContext<DialogsValue | null>(null);

export function useDialogs(): DialogsValue {
    const value = useContext(DialogsContext);
    if (!value) throw new Error('useDialogs 必须在 DialogsProvider 内使用');
    return value;
}

interface DialogFrameProps {
    label: string;
    role: 'dialog' | 'alertdialog';
    onClose: () => void;
    children: ReactNode;
}

function DialogFrame({ label, role, onClose, children }: DialogFrameProps) {
    const ref = useRef<HTMLDivElement>(null);
    useFocusTrap(ref, onClose);
    return (
        <div className="overlay" onMouseDown={(event) => event.target === event.currentTarget && onClose()}>
            <div ref={ref} className="dialog" role={role} aria-modal="true" aria-label={label}>
                {children}
            </div>
        </div>
    );
}

export function DialogsProvider({ children }: { children: ReactNode }) {
    const [toasts, setToasts] = useState<ToastState[]>([]);
    const [noticeState, setNoticeState] = useState<NoticeState | null>(null);
    const [confirmState, setConfirmState] = useState<ConfirmState | null>(null);
    const timers = useRef(new Map<number, number>());

    useEffect(() => {
        const pending = timers.current;
        return () => {
            pending.forEach((timer) => window.clearTimeout(timer));
            pending.clear();
        };
    }, []);

    const toast = useCallback((message: string, tone: Tone = 'info') => {
        const id = Date.now() + Math.random();
        setToasts((current) => [...current.slice(-2), { id, message, tone }]);
        const timer = window.setTimeout(() => {
            setToasts((current) => current.filter((item) => item.id !== id));
            timers.current.delete(id);
        }, 2600);
        timers.current.set(id, timer);
    }, []);

    const notice = useCallback((title: string, lines: string[], tone: Tone = 'info') => {
        setNoticeState({ title, lines, tone });
    }, []);

    const confirm = useCallback(
        (message: string, options?: { title?: string; confirmLabel?: string; danger?: boolean }) =>
            new Promise<boolean>((resolve) => {
                setConfirmState({
                    title: options?.title || '请确认',
                    message,
                    confirmLabel: options?.confirmLabel || '确定',
                    danger: options?.danger ?? false,
                    resolve,
                });
            }),
        [],
    );

    const closeConfirm = useCallback((accepted: boolean) => {
        setConfirmState((current) => {
            current?.resolve(accepted);
            return null;
        });
    }, []);

    const closeNotice = useCallback(() => setNoticeState(null), []);

    return (
        <DialogsContext.Provider value={{ toast, notice, confirm }}>
            {children}
            {createPortal(
                <>
                    <div className="toast-stack" role="status" aria-live="polite">
                        {toasts.map((item) => (
                            <div key={item.id} className={`toast toast-${item.tone}`}>
                                {item.message}
                            </div>
                        ))}
                    </div>
                    {noticeState && (
                        <DialogFrame label={noticeState.title} role="dialog" onClose={closeNotice}>
                            <div className="dialog-head">
                                <span className={`badge badge-${noticeState.tone}`}>{noticeState.title}</span>
                                <button type="button" className="icon-button" onClick={closeNotice} aria-label="关闭">
                                    ×
                                </button>
                            </div>
                            <div className="dialog-body">
                                {noticeState.lines.map((line, index) => (
                                    <p key={index}>{line}</p>
                                ))}
                            </div>
                            <div className="dialog-foot">
                                <button type="button" className="btn btn-primary" onClick={closeNotice} autoFocus>
                                    知道了
                                </button>
                            </div>
                        </DialogFrame>
                    )}
                    {confirmState && (
                        <DialogFrame label={confirmState.title} role="alertdialog" onClose={() => closeConfirm(false)}>
                            <div className="dialog-head">
                                <h2 className="dialog-title">{confirmState.title}</h2>
                            </div>
                            <div className="dialog-body">
                                <p>{confirmState.message}</p>
                            </div>
                            <div className="dialog-foot">
                                <button type="button" className="btn btn-ghost" onClick={() => closeConfirm(false)}>
                                    取消
                                </button>
                                <button
                                    type="button"
                                    className={confirmState.danger ? 'btn btn-danger' : 'btn btn-primary'}
                                    onClick={() => closeConfirm(true)}
                                    autoFocus
                                >
                                    {confirmState.confirmLabel}
                                </button>
                            </div>
                        </DialogFrame>
                    )}
                </>,
                document.body,
            )}
        </DialogsContext.Provider>
    );
}
