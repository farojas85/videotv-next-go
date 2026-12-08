'use client';

import { useRef, type KeyboardEvent } from 'react';
import Image from 'next/image';
import type { MediaItem } from '@/lib/types';
import { Badge } from '@/components/ui';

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

const FALLBACK_THUMB =
  'https://images.unsplash.com/photo-1518709268805-4e9042af9f23?auto=format&fit=crop&w=640&q=80';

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

  function onCardKeyDown(e: KeyboardEvent<HTMLDivElement>, media: MediaItem) {
    if (e.key === 'Enter' || e.key === ' ') {
      e.preventDefault();
      onSelect(media);
      return;
    }
    if (e.key === 'ArrowRight') {
      const next = e.currentTarget.nextElementSibling as HTMLElement | null;
      if (next) {
        e.preventDefault();
        next.focus();
        next.scrollIntoView({ behavior: 'smooth', inline: 'nearest', block: 'nearest' });
      }
    } else if (e.key === 'ArrowLeft') {
      const prev = e.currentTarget.previousElementSibling as HTMLElement | null;
      if (prev) {
        e.preventDefault();
        prev.focus();
        prev.scrollIntoView({ behavior: 'smooth', inline: 'nearest', block: 'nearest' });
      }
    }
  }

  return (
    <section className="vtv-carousel-row" aria-label={title}>
      <div className="vtv-carousel-header">
        <h3 className="vtv-carousel-title">
          <span>{title}</span>
          <Badge tone="slate">{entries.length}</Badge>
        </h3>
      </div>

      <div className="vtv-carousel-track-wrap">
        <button
          type="button"
          className="vtv-carousel-arrow prev"
          aria-label={`Desplazar ${title} hacia atrás`}
          onClick={() => scrollTrack(-680)}
        >
          ‹
        </button>

        <div ref={trackRef} className="vtv-carousel-track">
          {entries.map(({ media, percentage }) => {
            const inList = myListIds.includes(media.jellyfin_item_id);
            const imgSrc = media.primary_image_url || media.backdrop_image_url || FALLBACK_THUMB;

            return (
              <div
                key={media.jellyfin_item_id}
                role="button"
                tabIndex={0}
                aria-label={`${media.title}${media.year ? ` (${media.year})` : ''}`}
                className="vtv-media-card"
                onClick={() => onSelect(media)}
                onKeyDown={(e) => onCardKeyDown(e, media)}
              >
                <div className="vtv-media-thumb">
                  <Image
                    src={imgSrc}
                    alt={media.title}
                    fill
                    sizes="(max-width: 900px) 220px, 280px"
                    loading="lazy"
                    style={{ objectFit: 'cover' }}
                  />

                  <Badge
                    tone={media.is_adult ? 'rose' : media.type === 'Series' ? 'teal' : 'amber'}
                    style={{ position: 'absolute', top: 8, left: 8, fontSize: '0.66rem' }}
                  >
                    {media.is_adult ? 'ADULTOS +18' : media.type === 'Series' ? 'SERIE' : 'PELÍCULA'}
                  </Badge>

                  {media.rating && (
                    <Badge
                      tone="slate"
                      style={{ position: 'absolute', top: 8, right: 8, fontSize: '0.66rem' }}
                    >
                      {media.rating}
                    </Badge>
                  )}

                  <div className="vtv-media-overlay">
                    <div style={{ display: 'flex', alignItems: 'center', gap: '0.45rem' }}>
                      <button
                        type="button"
                        className="vtv-circle-btn vtv-btn-primary"
                        title="Reproducir"
                        aria-label={`Reproducir ${media.title}`}
                        onClick={(e) => {
                          e.stopPropagation();
                          onPlay(media);
                        }}
                      >
                        ▶
                      </button>
                      <button
                        type="button"
                        className="vtv-circle-btn vtv-btn-secondary"
                        title={inList ? 'Quitar de Mi Lista' : 'Añadir a Mi Lista'}
                        aria-label={inList ? `Quitar ${media.title} de Mi Lista` : `Añadir ${media.title} a Mi Lista`}
                        onClick={(e) => {
                          e.stopPropagation();
                          onToggleList(media);
                        }}
                      >
                        {inList ? '✓' : '+'}
                      </button>
                      <button
                        type="button"
                        className="vtv-circle-btn vtv-btn-secondary"
                        style={{ marginLeft: 'auto' }}
                        title="Ver detalles"
                        aria-label={`Ver detalles de ${media.title}`}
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
                    <div className="vtv-progress-bar-bg">
                      <div
                        className="vtv-progress-bar-fill"
                        style={{ width: `${Math.min(Math.max(percentage, 3), 100)}%` }}
                      />
                    </div>
                  )}
                </div>

                <div style={{ padding: '0.7rem 0.8rem' }}>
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
                  <div style={{ fontSize: '0.76rem', color: 'var(--vtv-text-muted)', marginTop: 3 }}>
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

        <button
          type="button"
          className="vtv-carousel-arrow next"
          aria-label={`Desplazar ${title} hacia adelante`}
          onClick={() => scrollTrack(680)}
        >
          ›
        </button>
      </div>
    </section>
  );
}
