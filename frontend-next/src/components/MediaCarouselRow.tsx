'use client';

import { useRef } from 'react';
import type { MediaItem } from '@/lib/types';

export interface CarouselEntry {
  media: MediaItem;
  percentage?: number;
}

interface MediaCarouselRowProps {
  title: string;
  entries: CarouselEntry[];
  myListIds: string[];
  isContinueWatching?: boolean;
  onPlay: (item: MediaItem) => void;
  onSelect: (item: MediaItem) => void;
  onToggleList: (item: MediaItem) => void;
}

export function MediaCarouselRow({
  title,
  entries,
  myListIds,
  isContinueWatching = false,
  onPlay,
  onSelect,
  onToggleList,
}: MediaCarouselRowProps) {
  const trackRef = useRef<HTMLDivElement | null>(null);

  if (!entries.length) return null;

  const scrollTrack = (offset: number) => {
    trackRef.current?.scrollBy({ left: offset, behavior: 'smooth' });
  };

  return (
    <div className="carousel-row">
      <h3 className="carousel-title">
        <span>{title}</span>
        <span className="badge badge-dark">{entries.length}</span>
      </h3>

      <div className="carousel-track-container">
        <button type="button" className="carousel-nav-btn prev" aria-label="Anterior" onClick={() => scrollTrack(-650)}>
          ‹
        </button>

        <div ref={trackRef} className="carousel-track">
          {entries.map(({ media, percentage }) => {
            const inList = myListIds.includes(media.jellyfin_item_id);
            const imgSrc =
              media.primary_image_url ||
              media.backdrop_image_url ||
              'https://images.unsplash.com/photo-1574375927938-d5a98e8ffe85?auto=format&fit=crop&w=600&q=80';

            return (
              <div key={media.jellyfin_item_id} className="media-card" onClick={() => onSelect(media)}>
                <div className="media-card-thumb">
                  <img src={imgSrc} alt={media.title} loading="lazy" />

                  <span
                    className={`badge ${media.is_adult ? 'badge-red' : media.type === 'Series' ? 'badge-blue' : 'badge-red'}`}
                    style={{ position: 'absolute', top: 8, left: 8, fontSize: '0.65rem' }}
                  >
                    {media.is_adult ? 'ADULTOS +18' : media.type === 'Series' ? 'SERIE' : 'PELÍCULA'}
                  </span>

                  {media.rating && (
                    <span
                      className="badge badge-dark"
                      style={{ position: 'absolute', top: 8, right: 8, fontSize: '0.65rem' }}
                    >
                      {media.rating}
                    </span>
                  )}

                  <div className="media-card-overlay">
                    <div style={{ display: 'flex', alignItems: 'center', gap: '0.45rem' }}>
                      <button
                        type="button"
                        className="circle-btn btn-videotv-red"
                        title="Reproducir"
                        onClick={(e) => {
                          e.stopPropagation();
                          onPlay(media);
                        }}
                      >
                        ▶
                      </button>
                      <button
                        type="button"
                        className="circle-btn btn-videotv-glass"
                        title={inList ? 'Quitar de Mi Lista' : 'Añadir a Mi Lista'}
                        onClick={(e) => {
                          e.stopPropagation();
                          onToggleList(media);
                        }}
                      >
                        {inList ? '✓' : '+'}
                      </button>
                      <button
                        type="button"
                        className="circle-btn btn-videotv-glass"
                        style={{ marginLeft: 'auto' }}
                        title="Más información"
                        onClick={(e) => {
                          e.stopPropagation();
                          onSelect(media);
                        }}
                      >
                        ℹ
                      </button>
                    </div>
                  </div>

                  {isContinueWatching && typeof percentage === 'number' && (
                    <div className="media-card-progress-container">
                      <div
                        className="media-card-progress-bar"
                        style={{ width: `${Math.min(Math.max(percentage, 3), 100)}%` }}
                      />
                    </div>
                  )}
                </div>

                <div style={{ padding: '0.65rem 0.75rem' }}>
                  <div
                    style={{
                      fontWeight: 700,
                      fontSize: '0.92rem',
                      whiteSpace: 'nowrap',
                      overflow: 'hidden',
                      textOverflow: 'ellipsis',
                    }}
                  >
                    {media.title}
                  </div>
                  <div style={{ fontSize: '0.76rem', color: '#999', marginTop: 2 }}>
                    {media.year ?? '—'}
                    {media.type === 'Series' && media.episodes_count && media.episodes_count > 0
                      ? ` · ${media.episodes_count} ${media.episodes_count === 1 ? 'capítulo' : 'capítulos'}`
                      : media.genres?.length
                        ? ` · ${media.genres.slice(0, 2).join(', ')}`
                        : ''}
                  </div>
                </div>
              </div>
            );
          })}
        </div>

        <button type="button" className="carousel-nav-btn next" aria-label="Siguiente" onClick={() => scrollTrack(650)}>
          ›
        </button>
      </div>
    </div>
  );
}
