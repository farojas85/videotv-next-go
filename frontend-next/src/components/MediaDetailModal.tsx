'use client';

import { useEffect, useMemo, useState } from 'react';
import Link from 'next/link';
import { apiFetch } from '@/lib/api';
import type { EpisodeItem, MediaItem, SeriesEpisodesResponse } from '@/lib/types';
import { Badge, Button, Modal, Skeleton } from '@/components/ui';

interface MediaDetailModalProps {
  media: MediaItem | null;
  inMyList: boolean;
  onClose: () => void;
  onPlay: (item: MediaItem, episode?: EpisodeItem) => void;
  onToggleList: (item: MediaItem) => void;
}

function formatDuration(ep: EpisodeItem): string {
  const secs = ep.duration_seconds || (ep.runtime_ticks ? Math.round(ep.runtime_ticks / 10000000) : 0);
  if (!secs || secs <= 0) return '';
  const mins = Math.max(1, Math.round(secs / 60));
  return `${mins} min`;
}

export function MediaDetailModal({ media, inMyList, onClose, onPlay, onToggleList }: MediaDetailModalProps) {
  const [episodes, setEpisodes] = useState<EpisodeItem[]>([]);
  const [loadingEpisodes, setLoadingEpisodes] = useState(false);
  const [selectedSeason, setSelectedSeason] = useState<number>(1);

  useEffect(() => {
    let cancelled = false;
    if (!media || media.type !== 'Series') {
      setEpisodes([]);
      setLoadingEpisodes(false);
      return;
    }

    setLoadingEpisodes(true);
    setEpisodes([]);
    apiFetch<SeriesEpisodesResponse>(`/api/stream/${media.jellyfin_item_id}/episodes`)
      .then((res) => {
        if (cancelled) return;
        const list = Array.isArray(res.data?.episodes) ? res.data.episodes : [];
        setEpisodes(list);
        if (list.length > 0) {
          setSelectedSeason(list[0].season || 1);
        }
      })
      .catch(() => {
        if (!cancelled) setEpisodes([]);
      })
      .finally(() => {
        if (!cancelled) setLoadingEpisodes(false);
      });

    return () => {
      cancelled = true;
    };
  }, [media]);

  const availableSeasons = useMemo(() => {
    const set = new Set(episodes.map((ep) => ep.season || 1));
    return Array.from(set).sort((a, b) => a - b);
  }, [episodes]);

  const filteredEpisodes = useMemo(() => {
    if (availableSeasons.length <= 1) return episodes;
    return episodes.filter((ep) => (ep.season || 1) === selectedSeason);
  }, [episodes, availableSeasons, selectedSeason]);

  const backdrop =
    media?.backdrop_image_url ||
    media?.primary_image_url ||
    'https://images.unsplash.com/photo-1518709268805-4e9042af9f23?auto=format&fit=crop&w=1200&q=80';

  const firstEpisode = filteredEpisodes[0] ?? episodes[0];

  return (
    <Modal open={Boolean(media)} onClose={onClose} maxWidth={780}>
      {media && (
        <div>
          <div
            style={{
              height: 300,
              backgroundSize: 'cover',
              backgroundPosition: 'center',
              backgroundImage: `linear-gradient(180deg, rgba(11,17,32,0.22) 0%, #0b1222 100%), url("${backdrop}")`,
              padding: '1.5rem',
              display: 'flex',
              flexDirection: 'column',
              justifyContent: 'space-between',
            }}
          >
            <div style={{ display: 'flex', justifyContent: 'flex-end' }}>
              <button type="button" className="vtv-circle-btn vtv-btn-secondary" onClick={onClose} aria-label="Cerrar detalle">
                ✕
              </button>
            </div>
            <div>
              <h2 style={{ margin: '0 0 0.75rem', fontSize: '1.95rem', fontWeight: 800 }}>{media.title}</h2>
              <div style={{ display: 'flex', gap: '0.65rem', flexWrap: 'wrap' }}>
                <Button variant="primary" onClick={() => onPlay(media, firstEpisode)}>
                  ▶ {media.type === 'Series' && firstEpisode ? `Reproducir T${firstEpisode.season}·E${firstEpisode.episode}` : 'Reproducir'}
                </Button>
                <Button variant="secondary" onClick={() => onToggleList(media)}>
                  {inMyList ? '✓ En Mi Lista' : '+ Mi Lista'}
                </Button>
                <Link
                  href={`/media/${media.jellyfin_item_id}`}
                  className="vtv-btn vtv-btn-ghost vtv-btn-md"
                  onClick={onClose}
                >
                  Ver página completa →
                </Link>
              </div>
            </div>
          </div>

          <div style={{ padding: '1.25rem 1.5rem 1.75rem', display: 'grid', gap: '1rem' }}>
            <div style={{ display: 'flex', gap: '0.45rem', alignItems: 'center', flexWrap: 'wrap' }}>
              <Badge tone={media.is_adult ? 'rose' : media.type === 'Series' ? 'teal' : 'amber'}>
                {media.is_adult ? 'ADULTOS +18' : media.type === 'Series' ? 'SERIE' : 'PELÍCULA'}
              </Badge>
              {media.year && <Badge tone="slate">{media.year}</Badge>}
              {media.rating && <Badge tone="slate">{media.rating}</Badge>}
              {media.type === 'Series' && episodes.length > 0 && (
                <Badge tone="teal">
                  {availableSeasons.length} {availableSeasons.length === 1 ? 'temporada' : 'temporadas'} · {episodes.length}{' '}
                  {episodes.length === 1 ? 'capítulo' : 'capítulos'}
                </Badge>
              )}
              {media.genres?.map((g) => (
                <Badge key={g} tone="slate">
                  {g}
                </Badge>
              ))}
            </div>

            <p style={{ margin: 0, color: 'var(--vtv-text-secondary)', lineHeight: 1.6 }}>
              {media.overview || 'Sin descripción disponible.'}
            </p>

            {media.type === 'Series' && (
              <div style={{ borderTop: '1px solid var(--vtv-border)', paddingTop: '1rem', display: 'grid', gap: '0.8rem' }}>
                <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', flexWrap: 'wrap', gap: '0.5rem' }}>
                  <h3 style={{ margin: 0, fontSize: '1.08rem', display: 'flex', alignItems: 'center', gap: '0.5rem' }}>
                    <span>Episodios</span>
                    {!loadingEpisodes && <Badge tone="slate">{filteredEpisodes.length}</Badge>}
                  </h3>

                  {availableSeasons.length > 1 ? (
                    <select
                      className="vtv-input"
                      aria-label="Seleccionar temporada"
                      style={{ width: 'auto', padding: '0.4rem 0.75rem', fontSize: '0.86rem' }}
                      value={selectedSeason}
                      onChange={(e) => setSelectedSeason(Number(e.target.value))}
                    >
                      {availableSeasons.map((s) => (
                        <option key={s} value={s}>
                          Temporada {s}
                        </option>
                      ))}
                    </select>
                  ) : (
                    availableSeasons.length === 1 && <Badge tone="slate">Temporada {availableSeasons[0]}</Badge>
                  )}
                </div>

                {loadingEpisodes ? (
                  <div style={{ display: 'grid', gap: '0.5rem' }}>
                    <Skeleton height={52} />
                    <Skeleton height={52} />
                    <Skeleton height={52} />
                  </div>
                ) : filteredEpisodes.length === 0 ? (
                  <div style={{ color: 'var(--vtv-text-muted)', fontSize: '0.9rem' }}>
                    No se encontraron capítulos indexados para esta serie.
                  </div>
                ) : (
                  <div style={{ display: 'grid', gap: '0.5rem', maxHeight: 300, overflowY: 'auto', paddingRight: '0.2rem' }}>
                    {filteredEpisodes.map((ep) => {
                      const dur = formatDuration(ep);
                      return (
                        <button
                          key={ep.jellyfin_item_id}
                          type="button"
                          onClick={() => onPlay(media, ep)}
                          style={{
                            display: 'flex',
                            alignItems: 'center',
                            justifyContent: 'space-between',
                            gap: '0.75rem',
                            width: '100%',
                            textAlign: 'left',
                            padding: '0.7rem 0.9rem',
                            borderRadius: 10,
                            background: 'rgba(15, 23, 42, 0.72)',
                            border: '1px solid var(--vtv-border)',
                            color: 'var(--vtv-text)',
                            cursor: 'pointer',
                          }}
                        >
                          <div style={{ minWidth: 0, flex: 1 }}>
                            <div style={{ fontWeight: 600, fontSize: '0.94rem', display: 'flex', gap: '0.5rem', alignItems: 'center' }}>
                              <span style={{ color: 'var(--vtv-amber-bright)', fontWeight: 800, flexShrink: 0 }}>
                                T{ep.season}·E{ep.episode}
                              </span>
                              <span style={{ whiteSpace: 'nowrap', overflow: 'hidden', textOverflow: 'ellipsis' }}>
                                {ep.title}
                              </span>
                            </div>
                            {ep.overview && (
                              <div
                                style={{
                                  fontSize: '0.78rem',
                                  color: 'var(--vtv-text-muted)',
                                  marginTop: 3,
                                  whiteSpace: 'nowrap',
                                  overflow: 'hidden',
                                  textOverflow: 'ellipsis',
                                }}
                              >
                                {ep.overview}
                              </div>
                            )}
                          </div>
                          <div style={{ display: 'flex', alignItems: 'center', gap: '0.6rem', flexShrink: 0 }}>
                            {dur && <span style={{ fontSize: '0.78rem', color: 'var(--vtv-text-muted)' }}>{dur}</span>}
                            <span className="vtv-circle-btn vtv-btn-primary" style={{ width: 30, height: 30, fontSize: '0.74rem' }}>
                              ▶
                            </span>
                          </div>
                        </button>
                      );
                    })}
                  </div>
                )}
              </div>
            )}
          </div>
        </div>
      )}
    </Modal>
  );
}
