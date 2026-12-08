'use client';

interface VideoTVLogoProps {
  compact?: boolean;
  size?: 'sm' | 'md' | 'lg';
}

export function VideoTVLogo({ compact = false, size = 'md' }: VideoTVLogoProps) {
  const iconSize = size === 'sm' ? 28 : size === 'lg' ? 42 : 34;
  const fontSize = size === 'sm' ? '1.15rem' : size === 'lg' ? '1.85rem' : '1.42rem';

  return (
    <span
      style={{
        display: 'inline-flex',
        alignItems: 'center',
        gap: '0.55rem',
        userSelect: 'none',
      }}
    >
      <svg
        width={iconSize}
        height={iconSize}
        viewBox="0 0 40 40"
        fill="none"
        xmlns="http://www.w3.org/2000/svg"
        aria-hidden="true"
      >
        <defs>
          <linearGradient id="vtv-prism" x1="4" y1="4" x2="36" y2="36" gradientUnits="userSpaceOnUse">
            <stop offset="0%" stopColor="#F59E0B" />
            <stop offset="55%" stopColor="#FBBF24" />
            <stop offset="100%" stopColor="#14B8A6" />
          </linearGradient>
          <linearGradient id="vtv-bg-mark" x1="0" y1="0" x2="40" y2="40" gradientUnits="userSpaceOnUse">
            <stop offset="0%" stopColor="#132240" />
            <stop offset="100%" stopColor="#091020" />
          </linearGradient>
        </defs>
        <rect x="1.5" y="1.5" width="37" height="37" rx="11" fill="url(#vtv-bg-mark)" stroke="url(#vtv-prism)" strokeWidth="2" />
        <path
          d="M14.5 12.2C14.5 11.1 15.7 10.4 16.65 10.95L28.9 18.05C29.85 18.6 29.85 19.95 28.9 20.5L16.65 27.6C15.7 28.15 14.5 27.45 14.5 26.35V12.2Z"
          fill="url(#vtv-prism)"
        />
        <path
          d="M9.5 15.5C8.5 18.2 8.5 21.8 9.5 24.5"
          stroke="#2DD4BF"
          strokeWidth="2.1"
          strokeLinecap="round"
        />
      </svg>

      {!compact && (
        <span
          className="font-display"
          style={{
            fontSize,
            fontWeight: 700,
            letterSpacing: '-0.03em',
            display: 'inline-flex',
            alignItems: 'center',
            gap: '0.28rem',
            lineHeight: 1,
          }}
        >
          <span style={{ color: '#F8FAFC' }}>Video</span>
          <span
            style={{
              background: 'linear-gradient(135deg, #F59E0B, #2DD4BF)',
              WebkitBackgroundClip: 'text',
              WebkitTextFillColor: 'transparent',
              fontWeight: 800,
            }}
          >
            TV
          </span>
        </span>
      )}
    </span>
  );
}
