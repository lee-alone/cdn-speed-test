import { useEffect, type RefObject } from 'react';

const FOCUSABLE = [
    'button:not(:disabled)',
    'a[href]',
    'input:not(:disabled)',
    'select:not(:disabled)',
    'textarea:not(:disabled)',
    '[tabindex]:not([tabindex="-1"])',
].join(', ');

// 对话框焦点限制：Tab 在对话框内循环，Esc 关闭，关闭后焦点回到打开前的元素。
export function useFocusTrap(ref: RefObject<HTMLElement | null>, onClose: () => void) {
    useEffect(() => {
        const root = ref.current;
        if (!root) return;

        const previouslyFocused = document.activeElement instanceof HTMLElement ? document.activeElement : null;

        // 对话框打开期间锁定背景滚动，关闭后恢复。
        const previousOverflow = document.body.style.overflow;
        document.body.style.overflow = 'hidden';

        const onKeyDown = (event: KeyboardEvent) => {
            if (event.key === 'Escape') {
                event.preventDefault();
                onClose();
                return;
            }
            if (event.key !== 'Tab') return;
            const controls = Array.from(root.querySelectorAll<HTMLElement>(FOCUSABLE));
            const first = controls[0];
            const last = controls[controls.length - 1];
            if (!first || !last) return;
            if (event.shiftKey && document.activeElement === first) {
                event.preventDefault();
                last.focus();
            } else if (!event.shiftKey && document.activeElement === last) {
                event.preventDefault();
                first.focus();
            }
        };

        document.addEventListener('keydown', onKeyDown);
        return () => {
            document.removeEventListener('keydown', onKeyDown);
            document.body.style.overflow = previousOverflow;
            previouslyFocused?.focus();
        };
    }, [ref, onClose]);
}
