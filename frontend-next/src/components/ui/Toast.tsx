'use client';

import { createContext, useCallback, useContext, useState, type ReactNode } from 'react';

type ToastKind = 'success' | 'error' | 'info' | 'warning';

interface ToastItem {
  id: number;
  kind: ToastKind;
  message: string;
}

interface ToastContextValue {
  toast: (message: string, kind?: ToastKind) => void;
  success: (message: string) => void;
  error: (message: string) => void;
  info: (message: string) => void;
}

const ToastContext = createContext<ToastContextValue | null>(null);

export function ToastProvider({ children }: { children: ReactNode }) {
  const [items, setItems] = useState<ToastItem[]>([]);

  const remove = useCallback((id: number) => {
    setItems((prev) => prev.filter((item) => item.id !== id));
  }, []);

  const push = useCallback(
    (message: string, kind: ToastKind = 'info') => {
      const id = Date.now() + Math.floor(Math.random() * 1000);
      setItems((prev) => [...prev.slice(-3), { id, kind, message }]);
      window.setTimeout(() => remove(id), 4200);
    },
    [remove]
  );

  const value: ToastContextValue = {
    toast: push,
    success: (m) => push(m, 'success'),
    error: (m) => push(m, 'error'),
    info: (m) => push(m, 'info'),
  };

  const accent = (kind: ToastKind) => {
    if (kind === 'success') return '#2dd4bf';
    if (kind === 'error') return '#fb7185';
    if (kind === 'warning') return '#fbbf24';
    return '#38bdf8';
  };

  return (
    <ToastContext.Provider value={value}>
      {children}
      <div className="vtv-toast-stack" role="status" aria-live="polite">
        {items.map((t) => (
          <div
            key={t.id}
            className="vtv-toast"
            style={{ borderLeft: `4px solid ${accent(t.kind)}` }}
          >
            <span style={{ color: 'var(--vtv-text)' }}>{t.message}</span>
            <button
              type="button"
              onClick={() => remove(t.id)}
              aria-label="Cerrar notificación"
              style={{
                background: 'transparent',
                border: 'none',
                color: 'var(--vtv-text-muted)',
                cursor: 'pointer',
                padding: '0.15rem 0.3rem',
              }}
            >
              ✕
            </button>
          </div>
        ))}
      </div>
    </ToastContext.Provider>
  );
}

export function useToast(): ToastContextValue {
  const ctx = useContext(ToastContext);
  if (!ctx) {
    return {
      toast: () => {},
      success: () => {},
      error: () => {},
      info: () => {},
    };
  }
  return ctx;
}
