import { useSyncExternalStore } from "react";

/**
 * Shared toast system (WebApp rework, item 5): short confirmations ride at
 * the bottom of the screen, above the tab bar and clear of the safe area,
 * like Sonner. The stack ignores the right FAB column (narrowed on phones via
 * CSS) instead of floating above it. Toasts stack, auto-dismiss, swipe away
 * (touch) and announce through `aria-live`. Anything that needs an action
 * (retry, undo, copy) carries a button and stays longer; errors that need a
 * decision stay inline as `Notice` instead.
 */

export interface ToastAction {
  label: string;
  onPress: () => void;
}

export interface Toast {
  id: string;
  text: string;
  action?: ToastAction;
}

interface ToastRecord extends Toast {
  expiresAt: number;
}

let seq = 0;
let toasts: ToastRecord[] = [];
const listeners = new Set<() => void>();
const timers = new Map<string, ReturnType<typeof setTimeout>>();

const SHORT_TTL_MS = 4000;
const ACTION_TTL_MS = 8000;
const MAX_TOASTS = 3;

function emit(): void {
  for (const listener of listeners) {
    listener();
  }
}

function scheduleRemoval(id: string, ttlMs: number): void {
  const prev = timers.get(id);
  if (prev) {
    clearTimeout(prev);
  }
  timers.set(
    id,
    setTimeout(() => {
      timers.delete(id);
      dismissToast(id);
    }, ttlMs),
  );
}

/** Shows a toast; identical text within the current stack is not repeated. */
export function pushToast(text: string, opts?: { action?: ToastAction; ttlMs?: number }): Toast {
  const trimmed = text.trim();
  const existing = toasts.find((toast) => toast.text === trimmed);
  if (existing) {
    scheduleRemoval(existing.id, opts?.ttlMs ?? (opts?.action ? ACTION_TTL_MS : SHORT_TTL_MS));
    return existing;
  }
  const id = `toast-${Date.now().toString(36)}-${seq++}`;
  const record: ToastRecord = { id, text: trimmed, action: opts?.action, expiresAt: Date.now() };
  toasts = [...toasts, record].slice(-MAX_TOASTS);
  scheduleRemoval(id, opts?.ttlMs ?? (opts?.action ? ACTION_TTL_MS : SHORT_TTL_MS));
  emit();
  return record;
}

/** Removes a toast, for example after its action ran. */
export function dismissToast(id: string): void {
  if (!toasts.some((toast) => toast.id === id)) {
    return;
  }
  toasts = toasts.filter((toast) => toast.id !== id);
  emit();
}

/** Current toasts, oldest first. */
export function useToasts(): Toast[] {
  return useSyncExternalStore(
    (notify) => {
      listeners.add(notify);
      return () => {
        listeners.delete(notify);
      };
    },
    () => toasts,
    () => [],
  );
}

/** Test helper: clears the stack and pending timers. */
export function resetToastsForTests(): void {
  for (const timer of timers.values()) {
    clearTimeout(timer);
  }
  timers.clear();
  toasts = [];
  emit();
}

function ToastItem({ toast }: { toast: Toast }) {
  return (
    <li
      className="cv-toast"
      data-toast-id={toast.id}
      onTouchStart={(event) => {
        const touch = event.touches[0];
        if (touch) {
          event.currentTarget.dataset.swipeX = String(touch.clientX);
          event.currentTarget.dataset.swipeY = String(touch.clientY);
        }
      }}
      onTouchEnd={(event) => {
        const startX = Number(event.currentTarget.dataset.swipeX ?? "0");
        const startY = Number(event.currentTarget.dataset.swipeY ?? "0");
        const touch = event.changedTouches[0];
        if (!touch) {
          return;
        }
        if (Math.abs(touch.clientX - startX) > 48 || touch.clientY - startY > 56) {
          dismissToast(toast.id);
        }
      }}
    >
      <span className="cv-toast__text">{toast.text}</span>
      {toast.action && (
        <button
          type="button"
          className="cv-toast__action"
          onClick={() => {
            toast.action?.onPress();
            dismissToast(toast.id);
          }}
        >
          {toast.action.label}
        </button>
      )}
      <button type="button" className="cv-toast__close" aria-label={`Скрыть: ${toast.text}`} onClick={() => dismissToast(toast.id)}>
        <span aria-hidden="true">×</span>
      </button>
    </li>
  );
}

/** Bottom toast stack; mounted once in the app shell. */
export function ToastHost() {
  const items = useToasts();
  if (items.length === 0) {
    return null;
  }
  return (
    <ul className="cv-toasts" aria-live="polite" aria-label="Уведомления">
      {items.map((toast) => (
        <ToastItem key={toast.id} toast={toast} />
      ))}
    </ul>
  );
}
