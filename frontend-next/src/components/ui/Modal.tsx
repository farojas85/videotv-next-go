'use client';

import { useEffect, useRef, type ReactNode } from 'react';

interface ModalProps {
  open: boolean;
  onClose: () => void;
  title?: string;
  maxWidth?: number;
  enableBackButton?: boolean;
  children: ReactNode;
}

export function Modal({
  open,
  onClose,
  title,
  maxWidth = 640,
  enableBackButton = true,
  children,
}: ModalProps) {
  const pushedHistoryRef = useRef(false);
  const onCloseRef = useRef(onClose);
  onCloseRef.current = onClose;

  useEffect(() => {
    if (!open) return;

    const handleKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        onCloseRef.current();
      }
    };
    window.addEventListener('keydown', handleKey);

    let handlePop: (() => void) | null = null;
    if (enableBackButton && typeof window !== 'undefined') {
      window.history.pushState({ vtvModal: true }, '');
      pushedHistoryRef.current = true;
      handlePop = () => {
        pushedHistoryRef.current = false;
        onCloseRef.current();
      };
      window.addEventListener('popstate', handlePop);
    }

    return () => {
      window.removeEventListener('keydown', handleKey);
      if (handlePop) {
        window.removeEventListener('popstate', handlePop);
      }
      if (pushedHistoryRef.current && typeof window !== 'undefined') {
        pushedHistoryRef.current = false;
        window.history.back();
      }
    };
  }, [open, enableBackButton]);

  if (!open) return null;

  return (
    <div
      className="vtv-modal-backdrop"
      role="dialog"
      aria-modal="true"
      aria-label={title || 'Ventana de diálogo'}
      onClick={onClose}
    >
      <div
        className="vtv-modal-panel"
        style={{ maxWidth }}
        onClick={(e) => e.stopPropagation()}
      >
        {title && (
          <div
            style={{
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'space-between',
              padding: '1.15rem 1.4rem',
              borderBottom: '1px solid var(--vtv-border)',
            }}
          >
            <h2 style={{ margin: 0, fontSize: '1.2rem' }}>{title}</h2>
            <button
              type="button"
              className="vtv-circle-btn vtv-btn-secondary"
              aria-label="Cerrar"
              onClick={onClose}
            >
              ✕
            </button>
          </div>
        )}
        {children}
      </div>
    </div>
  );
}
