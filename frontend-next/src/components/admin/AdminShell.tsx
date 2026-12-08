'use client';

import { useState, type ReactNode } from 'react';
import Link from 'next/link';
import { usePathname, useRouter } from 'next/navigation';
import { Button, Footer, VideoTVLogo } from '@/components/ui';

interface AdminShellProps {
  breadcrumb: string;
  title: string;
  subtitle?: string;
  actions?: ReactNode;
  children: ReactNode;
}

const NAV_ITEMS = [
  { href: '/admin/upload', label: 'Subida & Catálogo R2', icon: '☁' },
  { href: '/admin/users', label: 'Gestión de Usuarios', icon: '👥' },
  { href: '/browse', label: 'Ver Plataforma', icon: '▶' },
];

export function AdminShell({ breadcrumb, title, subtitle, actions, children }: AdminShellProps) {
  const pathname = usePathname();
  const router = useRouter();
  const [collapsed, setCollapsed] = useState(false);
  const [mobileOpen, setMobileOpen] = useState(false);

  return (
    <div className="vtv-admin-layout">
      {mobileOpen && (
        <div
          onClick={() => setMobileOpen(false)}
          style={{
            position: 'fixed',
            inset: 0,
            background: 'rgba(2, 6, 23, 0.72)',
            zIndex: 35,
          }}
        />
      )}

      <aside className={`vtv-admin-sidebar ${collapsed ? 'collapsed' : ''} ${mobileOpen ? 'mobile-open' : ''}`}>
        <div style={{ display: 'grid', gap: '1.25rem' }}>
          <div style={{ display: 'flex', alignItems: 'center', justifyContent: collapsed ? 'center' : 'space-between', padding: '0.2rem 0.25rem' }}>
            <Link href="/browse" aria-label="VideoTV Inicio">
              <VideoTVLogo compact={collapsed} size="sm" />
            </Link>
            {!collapsed && (
              <button
                type="button"
                aria-label="Colapsar barra lateral"
                onClick={() => setCollapsed(true)}
                className="vtv-btn vtv-btn-ghost vtv-btn-sm"
                style={{ padding: '0.3rem 0.5rem' }}
              >
                «
              </button>
            )}
          </div>

          {collapsed && (
            <button
              type="button"
              aria-label="Expandir barra lateral"
              onClick={() => setCollapsed(false)}
              className="vtv-btn vtv-btn-secondary vtv-btn-sm"
            >
              »
            </button>
          )}

          <nav aria-label="Navegación de administración" style={{ display: 'grid', gap: '0.35rem' }}>
            {NAV_ITEMS.map((item) => {
              const active = pathname === item.href;
              return (
                <Link
                  key={item.href}
                  href={item.href}
                  onClick={() => setMobileOpen(false)}
                  style={{
                    display: 'flex',
                    alignItems: 'center',
                    justifyContent: collapsed ? 'center' : 'flex-start',
                    gap: '0.7rem',
                    padding: '0.68rem 0.78rem',
                    borderRadius: 10,
                    fontSize: '0.9rem',
                    fontWeight: active ? 700 : 500,
                    background: active ? 'var(--vtv-amber-dim)' : 'transparent',
                    color: active ? 'var(--vtv-amber-bright)' : 'var(--vtv-text-secondary)',
                    border: active ? '1px solid rgba(245, 158, 11, 0.36)' : '1px solid transparent',
                  }}
                >
                  <span aria-hidden="true">{item.icon}</span>
                  {!collapsed && <span>{item.label}</span>}
                </Link>
              );
            })}
          </nav>
        </div>

        <div style={{ display: 'grid', gap: '0.75rem' }}>
          {!collapsed && <Footer compact />}
          <Button
            variant="danger"
            size="sm"
            onClick={() => {
              localStorage.clear();
              router.push('/login');
            }}
          >
            {collapsed ? '⏻' : 'Cerrar sesión'}
          </Button>
        </div>
      </aside>

      <div className="vtv-admin-main">
        <header className="vtv-admin-topbar">
          <div style={{ display: 'flex', alignItems: 'center', gap: '0.75rem', flexWrap: 'wrap' }}>
            <button
              type="button"
              aria-label="Abrir menú lateral"
              onClick={() => setMobileOpen((v) => !v)}
              className="vtv-btn vtv-btn-secondary vtv-btn-sm"
            >
              ☰
            </button>
            <nav aria-label="Breadcrumb" style={{ display: 'flex', alignItems: 'center', gap: '0.45rem', fontSize: '0.84rem', color: 'var(--vtv-text-muted)' }}>
              <Link href="/browse" style={{ color: 'var(--vtv-text-muted)' }}>
                VideoTV
              </Link>
              <span>/</span>
              <span>Admin</span>
              <span>/</span>
              <span style={{ color: 'var(--vtv-amber-bright)', fontWeight: 600 }}>{breadcrumb}</span>
            </nav>
          </div>
          <div style={{ display: 'flex', alignItems: 'center', gap: '0.55rem' }}>{actions}</div>
        </header>

        <main className="vtv-admin-content">
          <div>
            <h1 style={{ margin: '0 0 0.25rem', fontSize: '1.65rem' }}>{title}</h1>
            {subtitle && <p style={{ margin: 0, color: 'var(--vtv-text-muted)', fontSize: '0.92rem' }}>{subtitle}</p>}
          </div>
          {children}
        </main>
      </div>
    </div>
  );
}
