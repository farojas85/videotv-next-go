'use client';

interface FooterProps {
  compact?: boolean;
}

export function Footer({ compact = false }: FooterProps) {
  if (compact) {
    return (
      <div
        style={{
          fontSize: '0.74rem',
          color: 'var(--vtv-text-muted)',
          borderTop: '1px solid var(--vtv-border)',
          paddingTop: '0.85rem',
          display: 'grid',
          gap: '0.3rem',
          lineHeight: 1.4,
        }}
      >
        <div style={{ color: 'var(--vtv-text-secondary)', fontWeight: 600 }}>
          Desarrollado por Cristian Figueroa
        </div>
        <div style={{ display: 'flex', flexWrap: 'wrap', gap: '0.5rem', alignItems: 'center' }}>
          <a href="tel:+51933552905" style={{ color: 'var(--vtv-amber-bright)' }}>
            Contacto: 933552905
          </a>
          <span>·</span>
          <a
            href="https://wa.me/51933552905"
            target="_blank"
            rel="noopener noreferrer"
            style={{ color: 'var(--vtv-teal-bright)', fontWeight: 600 }}
          >
            WhatsApp
          </a>
        </div>
      </div>
    );
  }

  return (
    <footer
      style={{
        width: '100%',
        borderTop: '1px solid var(--vtv-border)',
        background: 'rgba(7, 11, 20, 0.72)',
        backdropFilter: 'blur(10px)',
        padding: '1.4rem 4%',
        marginTop: 'auto',
      }}
    >
      <div
        style={{
          maxWidth: 1320,
          margin: '0 auto',
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'space-between',
          flexWrap: 'wrap',
          gap: '0.75rem',
          fontSize: '0.86rem',
          color: 'var(--vtv-text-muted)',
        }}
      >
        <div>
          Desarrollado por <strong style={{ color: 'var(--vtv-text)' }}>Cristian Figueroa</strong> ·{' '}
          <a
            href="tel:+51933552905"
            style={{ color: 'var(--vtv-amber-bright)', fontWeight: 600 }}
          >
            Contacto: 933552905
          </a>
        </div>
        <div style={{ display: 'flex', alignItems: 'center', gap: '0.75rem' }}>
          <a
            href="https://wa.me/51933552905"
            target="_blank"
            rel="noopener noreferrer"
            className="vtv-btn vtv-btn-secondary vtv-btn-sm"
            style={{ borderColor: 'rgba(20, 184, 166, 0.45)', color: 'var(--vtv-teal-bright)' }}
          >
            WhatsApp · 933552905
          </a>
        </div>
      </div>
    </footer>
  );
}
