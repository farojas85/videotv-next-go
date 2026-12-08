'use client';

import type { MediaItem } from '@/lib/types';

interface MediaDetailModalProps {
  media: MediaItem | null;
  inMyList: boolean;
  onClose: () => void;
  onPlay: (item: MediaItem) => void;
  onToggleList: (item: MediaItem) => void;
}

export function MediaDetailModal({ media, inMyList, onClose, onPlay, onToggleList }: MediaDetailModalProps) {
  if (!media) return null;

  const backdrop =
    media.backdrop_image_url ||
    media.primary_image_url ||
    'https://images.unsplash.com/photo-1518709268805-4e9042af9f23?auto=format&fit=crop&w=1200&q=80';

  return (
    <div className="modal-backdrop" onClick={onClose}>
      <div className="modal-panel" onClick={(e) => e.stopPropagation()}>
        <div
          style={{
            height: 300,
            backgroundSize: 'cover',
            backgroundPosition: 'center',
            backgroundImage: `linear-gradient(180deg, rgba(24,24,24,0.15) 0%, #181818 100%), url("${backdrop}")`,
            padding: '1.5rem',
            display: 'flex',
            flexDirection: 'column',
            justifyContent: 'space-between',
          }}
        >
          <div style={{ display: 'flex', justifyContent: 'flex-end' }}>
            <button className="circle-btn btn-videotv-glass" onClick={onClose} aria-label="Cerrar">
              ✕
            </button>
          </div>
          <div>
            <h2 style={{ margin: '0 0 0.75rem', fontSize: '1.9rem', fontWeight: 900 }}>{media.title}</h2>
            <div style={{ display: 'flex', gap: '0.65rem', flexWrap: 'wrap' }}>
              <button className="btn-videotv-red" onClick={() => onPlay(media)}>
                ▶ Reproducir
              </button>
              <button className="btn-videotv-glass" onClick={() => onToggleList(media)}>
                {inMyList ? '✓ En Mi Lista' : '+ Mi Lista'}
              </button>
            </div>
          </div>
        </div>

        <div style={{ padding: '1.25rem 1.5rem 1.75rem', display: 'grid', gap: '0.75rem' }}>
          <div style={{ display: 'flex', gap: '0.5rem', alignItems: 'center', flexWrap: 'wrap' }}>
            <span className={`badge ${media.is_adult ? 'badge-red' : media.type === 'Series' ? 'badge-blue' : 'badge-red'}`}>
              {media.is_adult ? 'ADULTOS +18' : media.type === 'Series' ? 'SERIE' : 'PELÍCULA'}
            </span>
            {media.year && <span className="badge badge-dark">{media.year}</span>}
            {media.rating && <span className="badge badge-dark">{media.rating}</span>}
            {media.genres?.map((g) => (
              <span key={g} className="badge badge-dark">
                {g}
              </span>
            ))}
          </div>
          <p style={{ margin: 0, color: '#d5d5d5', lineHeight: 1.55 }}>{media.overview || 'Sin descripción disponible.'}</p>
        </div>
      </div>
    </div>
  );
}
