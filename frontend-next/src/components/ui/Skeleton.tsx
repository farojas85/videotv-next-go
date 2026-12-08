import type { CSSProperties } from 'react';

export function Skeleton({ width = '100%', height = 18, style }: { width?: string | number; height?: string | number; style?: CSSProperties }) {
  return <div className="vtv-skeleton" aria-hidden="true" style={{ width, height, ...style }} />;
}

export function HeroSkeleton() {
  return (
    <div style={{ padding: '7rem 4% 4rem', minHeight: '65vh', display: 'flex', alignItems: 'flex-end' }}>
      <div style={{ maxWidth: 600, width: '100%', display: 'grid', gap: '0.85rem' }}>
        <Skeleton width={140} height={24} />
        <Skeleton width="80%" height={48} />
        <Skeleton width="95%" height={18} />
        <Skeleton width="72%" height={18} />
        <div style={{ display: 'flex', gap: '0.75rem', marginTop: '0.5rem' }}>
          <Skeleton width={150} height={44} />
          <Skeleton width={160} height={44} />
        </div>
      </div>
    </div>
  );
}

export function CatalogRowSkeleton({ cards = 5 }: { cards?: number }) {
  return (
    <div className="vtv-carousel-row" aria-busy="true">
      <Skeleton width={180} height={24} style={{ marginBottom: '0.9rem' }} />
      <div style={{ display: 'flex', gap: '0.95rem', overflow: 'hidden' }}>
        {Array.from({ length: cards }).map((_, i) => (
          <div
            key={i}
            style={{
              flex: '0 0 auto',
              width: 260,
              borderRadius: 12,
              overflow: 'hidden',
              background: 'var(--vtv-card)',
              border: '1px solid var(--vtv-border)',
            }}
          >
            <Skeleton width="100%" height={146} style={{ borderRadius: 0 }} />
            <div style={{ padding: '0.75rem', display: 'grid', gap: '0.45rem' }}>
              <Skeleton width="78%" height={16} />
              <Skeleton width="52%" height={13} />
            </div>
          </div>
        ))}
      </div>
    </div>
  );
}

export function TableSkeleton({ rows = 5 }: { rows?: number }) {
  return (
    <div style={{ display: 'grid', gap: '0.65rem' }} aria-busy="true">
      {Array.from({ length: rows }).map((_, i) => (
        <Skeleton key={i} width="100%" height={54} />
      ))}
    </div>
  );
}
