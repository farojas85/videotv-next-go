'use client';

import { useEffect, useMemo, useState } from 'react';
import { apiFetch } from '@/lib/api';
import type { EpisodeItem, MediaItem, SeriesEpisodesResponse } from '@/lib/types';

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

  if (!media) return null;

  const backdrop =
    media.backdrop_image_url ||
    media.primary_image_url ||
    'https://images.unsplash.com/photo-1518709268805-4e9042af9f23?auto=format&fit=crop&w=1200&q=80';

  const firstEpisode = filteredEpisodes[0] ?? episodes[0];

  return (
    <div className="modal-backdrop" onClick={onClose}>
      <div
        className="modal-panel"
        style={{ maxHeight: '90vh', overflowY: 'auto' }}
        onClick={(e) => e.stopPropagation()}
      >
        <div
          style={{
            height: 290,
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
              <button className="btn-videotv-red" onClick={() => onPlay(media, firstEpisode)}>
                ▶ {media.type === 'Series' && firstEpisode ? `Reproducir T${firstEpisode.season}·E${firstEpisode.episode}` : 'Reproducir'}
              </button>
              <button className="btn-videotv-glass" onClick={() => onToggleList(media)}>
                {inMyList ? '✓ En Mi Lista' : '+ Mi Lista'}
              </button>
            </div>
          </div>
        </div>

        <div style={{ padding: '1.25rem 1.5rem 1.75rem', display: 'grid', gap: '1rem' }}>
          <div style={{ display: 'flex', gap: '0.5rem', alignItems: 'center', flexWrap: 'wrap' }}>
            <span className={`badge ${media.is_adult ? 'badge-red' : media.type === 'Series' ? 'badge-blue' : 'badge-red'}`}>
              {media.is_adult ? 'ADULTOS +18' : media.type === 'Series' ? 'SERIE' : 'PELÍCULA'}
            </span>
            {media.year && <span className="badge badge-dark">{media.year}</span>}
            {media.rating && <span className="badge badge-dark">{media.rating}</span>}
            {media.type === 'Series' && episodes.length > 0 && (
              <span className="badge badge-dark">
                {availableSeasons.length} {availableSeasons.length === 1 ? 'temporada' : 'temporadas'} · {episodes.length}{' '}
                {episodes.length === 1 ? 'capítulo' : 'capítulos'}
              </span>
            )}
            {media.genres?.map((g) => (
              <span key={g} className="badge badge-dark">
                {g}
              </span>
            ))}
          </div>

          <p style={{ margin: 0, color: '#d5d5d5', lineHeight: 1.55 }}>{media.overview || 'Sin descripción disponible.'}</p>

          {media.type === 'Series' && (
            <div style={{ borderTop: '1px solid rgba(255,255,255,0.12)', paddingTop: '1rem', display: 'grid', gap: '0.8rem' }}>
              <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', flexWrap: 'wrap', gap: '0.5rem' }}>
                <h3 style={{ margin: 0, fontSize: '1.1rem', display: 'flex', alignItems: 'center', gap: '0.5rem' }}>
                  <span>Episodios</span>
                  {!loadingEpisodes && <span className="badge badge-dark">{filteredEpisodes.length}</span>}
                </h3>

                {availableSeasons.length > 1 ? (
                  <select
                    className="input"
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
                  availableSeasons.length === 1 && (
                    <span className="badge badge-dark">Temporada {availableSeasons[0]}</span>
                  )
                )}
              </div>

              {loadingEpisodes ? (
                <div style={{ color: '#aaa', fontSize: '0.9rem', padding: '0.75rem 0' }}>
                  Cargando capítulos de la serie...
                </div>
              ) : filteredEpisodes.length === 0 ? (
                <div style={{ color: '#999', fontSize: '0.9rem' }}>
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
                          borderRadius: 8,
                          background: 'rgba(255,255,255,0.05)',
                          border: '1px solid rgba(255,255,255,0.1)',
                          color: '#fff',
                          cursor: 'pointer',
                        }}
                      >
                        <div style={{ minWidth: 0, flex: 1 }}>
                          <div style={{ fontWeight: 600, fontSize: '0.94rem', display: 'flex', gap: '0.5rem', alignItems: 'center' }}>
                            <span style={{ color: '#e50914', fontWeight: 800, flexShrink: 0 }}>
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
                                color: '#aaa',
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
                          {dur && <span style={{ fontSize: '0.78rem', color: '#aaa' }}>{dur}</span>}
                          <span className="circle-btn btn-videotv-red" style={{ width: 30, height: 30, fontSize: '0.75rem' }}>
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
    </div>
  );
}
