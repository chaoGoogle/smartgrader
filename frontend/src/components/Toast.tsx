/**
 * 全局轻量提示（Element UI / ElMessage 风格）：
 * 顶部居中浮层、左侧状态图标、悬停出现关闭按钮、淡入淡出；
 * 不参与文档流，出现/消失不会挤压页面布局。
 */
import React, { useCallback, useEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { GlassCard } from './liquid-glass';

export type ToastKind = 'success' | 'error' | 'info';

export interface ToastItem {
  id: number;
  kind: ToastKind;
  message: string;
  /** 正在播放退出动画，动画结束后才从队列移除。 */
  leaving?: boolean;
}

const ICON_COLORS: Record<ToastKind, string> = {
  success: 'text-emerald-700',
  error: 'text-rose-700',
  info: 'text-slate-600',
};

const MAX_VISIBLE = 4;
const LEAVE_MS = 200;

function ToastIcon({ kind }: { kind: ToastKind }): React.ReactElement {
  const common = 'h-4 w-4 shrink-0';
  if (kind === 'success') {
    return (
      <svg viewBox="0 0 24 24" fill="none" className={`${common} ${ICON_COLORS.success}`}>
        <circle cx="12" cy="12" r="9" stroke="currentColor" strokeWidth="2" />
        <path
          d="M8 12.5l2.8 2.8L16.5 9.5"
          stroke="currentColor"
          strokeWidth="2"
          strokeLinecap="round"
          strokeLinejoin="round"
        />
      </svg>
    );
  }
  if (kind === 'error') {
    return (
      <svg viewBox="0 0 24 24" fill="none" className={`${common} ${ICON_COLORS.error}`}>
        <circle cx="12" cy="12" r="9" stroke="currentColor" strokeWidth="2" />
        <path
          d="M9 9l6 6M15 9l-6 6"
          stroke="currentColor"
          strokeWidth="2"
          strokeLinecap="round"
        />
      </svg>
    );
  }
  return (
    <svg viewBox="0 0 24 24" fill="none" className={`${common} ${ICON_COLORS.info}`}>
      <circle cx="12" cy="12" r="9" stroke="currentColor" strokeWidth="2" />
      <path d="M12 11v6" stroke="currentColor" strokeWidth="2" strokeLinecap="round" />
      <circle cx="12" cy="7.6" r="1.2" fill="currentColor" />
    </svg>
  );
}

interface ToastViewportProps {
  toasts: ToastItem[];
  onDismiss?: (id: number) => void;
}

export function ToastViewport({ toasts, onDismiss }: ToastViewportProps): React.ReactPortal | null {
  if (toasts.length === 0 || typeof document === 'undefined') return null;
  return createPortal(
    <div
      role="region"
      aria-label="系统提示"
      aria-live="polite"
      className="pointer-events-none fixed inset-x-0 top-5 z-50 flex flex-col items-center gap-3 px-4"
    >
      {toasts.map((t) => (
        <GlassCard
          key={t.id}
          blur={4}
          tint={0.86}
          role={t.kind === 'error' ? 'alert' : 'status'}
          className={`pointer-events-auto select-text flex min-w-[128px] max-w-[520px] items-center justify-center gap-2 !rounded-full px-5 py-2.5 text-sm font-medium text-slate-900 ${
            t.leaving ? 'toast-leave' : 'toast-enter'
          }`}
        >
          <ToastIcon kind={t.kind} />
          <span className="min-w-0 break-words">{t.message}</span>
          {onDismiss && (
            <button
              type="button"
              aria-label="关闭提示"
              onClick={() => onDismiss(t.id)}
              className="ml-1 inline-flex h-5 w-5 shrink-0 items-center justify-center rounded-full text-slate-500 transition hover:bg-slate-200/70 hover:text-slate-800"
            >
              ×
            </button>
          )}
        </GlassCard>
      ))}
    </div>,
    document.body,
  );
}

/** Toast 队列状态：notify 入队并定时自动关闭，dismiss 播放退出动画后移除。 */
export function useToasts(autoDismissMs = 4000) {
  const [toasts, setToasts] = useState<ToastItem[]>([]);
  const seqRef = useRef(0);
  const maxCommittedIdRef = useRef(0);
  const autoTimersRef = useRef(new Map<number, ReturnType<typeof setTimeout>>());
  const leaveTimersRef = useRef(new Map<number, ReturnType<typeof setTimeout>>());
  const leavingRef = useRef(new Set<number>());

  const dismiss = useCallback((id: number) => {
    if (leavingRef.current.has(id)) return;
    leavingRef.current.add(id);

    const auto = autoTimersRef.current.get(id);
    if (auto) {
      clearTimeout(auto);
      autoTimersRef.current.delete(id);
    }

    setToasts((prev) => prev.map((t) => (t.id === id ? { ...t, leaving: true } : t)));
    leaveTimersRef.current.set(
      id,
      setTimeout(() => {
        leavingRef.current.delete(id);
        leaveTimersRef.current.delete(id);
        setToasts((prev) => prev.filter((t) => t.id !== id));
      }, LEAVE_MS),
    );
  }, []);

  const notify = useCallback(
    (message: string, kind: ToastKind = 'info') => {
      const id = ++seqRef.current;
      setToasts((prev) => [...prev, { id, kind, message }].slice(-MAX_VISIBLE));
      const delay = kind === 'error' ? Math.max(autoDismissMs, 5500) : autoDismissMs;
      autoTimersRef.current.set(
        id,
        setTimeout(() => dismiss(id), delay),
      );
    },
    [autoDismissMs, dismiss],
  );

  useEffect(() => {
    const visibleIds = new Set(toasts.map((t) => t.id));
    let committedMax = maxCommittedIdRef.current;
    for (const t of toasts) {
      if (t.id > committedMax) committedMax = t.id;
    }
    maxCommittedIdRef.current = committedMax;

    autoTimersRef.current.forEach((timer, id) => {
      if (!visibleIds.has(id) && id <= committedMax) {
        clearTimeout(timer);
        autoTimersRef.current.delete(id);
      }
    });
    leaveTimersRef.current.forEach((timer, id) => {
      if (!visibleIds.has(id) && id <= committedMax) {
        clearTimeout(timer);
        leaveTimersRef.current.delete(id);
      }
    });
    leavingRef.current.forEach((id) => {
      if (!visibleIds.has(id) && id <= committedMax) {
        leavingRef.current.delete(id);
      }
    });
  }, [toasts]);

  useEffect(() => {
    const autoTimers = autoTimersRef.current;
    const leaveTimers = leaveTimersRef.current;
    return () => {
      autoTimers.forEach((timer) => clearTimeout(timer));
      autoTimers.clear();
      leaveTimers.forEach((timer) => clearTimeout(timer));
      leaveTimers.clear();
      leavingRef.current.clear();
    };
  }, []);

  return { toasts, notify, dismiss };
}
