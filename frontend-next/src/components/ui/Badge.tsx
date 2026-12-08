import type { HTMLAttributes, ReactNode } from 'react';

interface BadgeProps extends HTMLAttributes<HTMLSpanElement> {
  tone?: 'amber' | 'teal' | 'rose' | 'slate' | 'kids';
  children: ReactNode;
}

export function Badge({ tone = 'slate', className = '', children, ...rest }: BadgeProps) {
  return (
    <span {...rest} className={`vtv-badge vtv-badge-${tone} ${className}`.trim()}>
      {children}
    </span>
  );
}
