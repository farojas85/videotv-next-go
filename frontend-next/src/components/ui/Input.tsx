'use client';

import type { InputHTMLAttributes, SelectHTMLAttributes, TextareaHTMLAttributes, ReactNode } from 'react';

interface FieldWrapperProps {
  label?: string;
  hint?: string;
  error?: string;
  htmlFor?: string;
  children: ReactNode;
}

export function Field({ label, hint, error, htmlFor, children }: FieldWrapperProps) {
  return (
    <div style={{ display: 'grid', gap: '0.35rem' }}>
      {label && (
        <label htmlFor={htmlFor} style={{ fontSize: '0.84rem', fontWeight: 600, color: 'var(--vtv-text-secondary)' }}>
          {label}
        </label>
      )}
      {children}
      {error && (
        <span role="alert" style={{ fontSize: '0.8rem', color: '#fda4af' }}>
          {error}
        </span>
      )}
      {!error && hint && <span style={{ fontSize: '0.78rem', color: 'var(--vtv-text-muted)' }}>{hint}</span>}
    </div>
  );
}

export function Input({ className = '', ...rest }: InputHTMLAttributes<HTMLInputElement>) {
  return <input {...rest} className={`vtv-input ${className}`.trim()} />;
}

export function Textarea({ className = '', ...rest }: TextareaHTMLAttributes<HTMLTextAreaElement>) {
  return <textarea {...rest} className={`vtv-input ${className}`.trim()} />;
}

export function Select({ className = '', ...rest }: SelectHTMLAttributes<HTMLSelectElement>) {
  return <select {...rest} className={`vtv-input ${className}`.trim()} />;
}
