'use client';

import { Suspense, useEffect, useMemo, useRef, useState } from 'react';
import { useParams, useRouter, useSearchParams } from 'next/navigation';
import Hls from 'hls.js';
import { apiFetch } from '@/lib/api';
import type { EpisodeItem, StreamResponse } from '@/lib/types';

function WatchContent() {
  const params = useParams<{ itemId: string }>();
  const searchParams = useSearchParams();
  const router = useRouter();
  const videoRef = useRef<HTMLVideoElement | null>(null);

  const episodeParam = searchParams.get('episode_id') || '';
  const [streamData, setStreamData] = useState<StreamResponse['data'] | null>(null);
  const [error, setError] = useState('');
  const [selectedSeason, setSelectedSeason] = useState<number>(1);

  useEffect(() => {
    let cancelled = false;
    setError('');
    const qs = episodeParam ? `?episode_id=${encodeURIComponent(episodeParam)}` : '';
    apiFetch<StreamResponse>(`/api/stream/${params.itemId}${qs}`)
      .then((res) => {
        if (cancelled) return;
        setStreamData(res.data);
        if (res.data.active_episode?.season) {
          setSelectedSeason(res.data.active_episode.season);
        }
      })
      .catch((err) => {
        if (!cancelled) setError(err instanceof Error ? err.message : 'No autorizado');
      });
    return () => {
      cancelled = true;
    };
  }, [params.itemId, episodeParam]);

  const episodes = streamData?.episodes ?? [];
  const activeEpisode = streamData?.active_episode ?? null;
  const nextEpisode = streamData?.next_episode ?? null;
  const playableItemId = streamData?.playable_item_id || streamData?.media.jellyfin_item_id || params.itemId;

  const availableSeasons = useMemo(() => {
    const set = new Set(episodes.map((ep) => ep.season || 1));
    return Array.from(set).sort((a, b) => a - b);
  }, [episodes]);

  const seasonEpisodes = useMemo(() => {
    if (availableSeasons.length <= 1) return episodes;
    return episodes.filter((ep) => (ep.season || 1) === selectedSeason);
  }, [episodes, availableSeasons, selectedSeason]);

  useEffect(() => {
    const video = videoRef.current;
    if (!video || !streamData) return;

    const directUrl = streamData.stream.direct_stream_url;
    const hlsUrl = streamData.stream.fallback_hls_url;
    let hls: Hls | null = null;

    if (hlsUrl && !directUrl.includes('r2-placeholder') && Hls.isSupported() && directUrl.endsWith('.m3u8')) {
      hls = new Hls();
      hls.loadSource(directUrl);
      hls.attachMedia(video);
    } else {
      video.src = hlsUrl || directUrl;
    }

    if (streamData.progress?.position_seconds > 0) {
      video.currentTime = streamData.progress.position_seconds;
    }

    const timer = setInterval(() => {
      if (!video.duration || video.paused) return;
      const profileId = localStorage.getItem('videotv_profile_id');
      if (!profileId) return;
      apiFetch('/api/progress', {
        method: 'POST',
        body: JSON.stringify({
          profile_id: profileId,
          jellyfin_item_id: playableItemId,
          position_seconds: Math.floor(video.currentTime),
          percentage: Math.min(100, (video.currentTime / video.duration) * 100),
          is_paused: video.paused,
        }),
      }).catch(() => {});
    }, 15000);

    return () => {
      clearInterval(timer);
      hls?.destroy();
    };
  }, [streamData, playableItemId]);

  function selectEpisode(ep: EpisodeItem) {
    router.push(`/watch/${params.itemId}?episode_id=${ep.jellyfin_item_id}`);
  }

  if (error) {
    return (
      <main style={{ padding: '2rem', maxWidth: 800, margin: '0 auto' }}>
        <p style={{ color: '#ff6b6b' }}>{error}</p>
        <button className="btn-secondary" onClick={() => router.push('/browse')}>
          ← Volver al catálogo
        </button>
      </main>
    );
  }

  if (!streamData) return <main style={{ padding: '2rem' }}>Cargando stream desde R2...</main>;

  return (
    <main style={{ maxWidth: 1080, margin: '0 auto', padding: '1.5rem', display: 'grid', gap: '1.1rem' }}>
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: '0.75rem' }}>
        <button className="btn-secondary" onClick={() => router.push('/browse')}>
          ← Volver al catálogo
        </button>

        {nextEpisode && (
          <button className="btn-videotv-red" onClick={() => selectEpisode(nextEpisode)}>
            Siguiente: T{nextEpisode.season}·E{nextEpisode.episode} →
          </button>
        )}
      </div>

      <div>
        <h1 style={{ margin: '0 0 0.25rem', fontSize: '1.65rem' }}>{streamData.media.title}</h1>
        {activeEpisode && (
          <div style={{ display: 'flex', alignItems: 'center', gap: '0.5rem', color: '#ccc', fontSize: '0.95rem' }}>
            <span className="badge badge-red">
              T{activeEpisode.season}·E{activeEpisode.episode}
            </span>
            <span>{activeEpisode.title}</span>
          </div>
        )}
      </div>

      <video
        ref={videoRef}
        controls
        autoPlay
        onEnded={() => {
          if (nextEpisode) {
            selectEpisode(nextEpisode);
          }
        }}
        style={{ width: '100%', maxHeight: '72vh', borderRadius: 10, background: '#000' }}
      />

      <p style={{ color: '#888', fontSize: '0.82rem', margin: 0 }}>
        R2 Key: <code>{streamData.stream.r2_key}</code>
      </p>

      {episodes.length > 0 && (
        <section className="card" style={{ display: 'grid', gap: '0.85rem' }}>
          <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: '0.6rem' }}>
            <h2 style={{ margin: 0, fontSize: '1.15rem', display: 'flex', alignItems: 'center', gap: '0.5rem' }}>
              <span>Capítulos de {streamData.media.title}</span>
              <span className="badge badge-dark">{episodes.length}</span>
            </h2>

            {availableSeasons.length > 1 ? (
              <select
                className="input"
                style={{ width: 'auto', padding: '0.4rem 0.75rem', fontSize: '0.88rem' }}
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
              <span className="badge badge-dark">Temporada {availableSeasons[0] ?? 1}</span>
            )}
          </div>

          <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(260px, 1fr))', gap: '0.6rem' }}>
            {seasonEpisodes.map((ep) => {
              const isActive = activeEpisode?.jellyfin_item_id === ep.jellyfin_item_id;
              return (
                <button
                  key={ep.jellyfin_item_id}
                  type="button"
                  onClick={() => selectEpisode(ep)}
                  style={{
                    textAlign: 'left',
                    padding: '0.7rem 0.85rem',
                    borderRadius: 8,
                    background: isActive ? 'rgba(229, 9, 20, 0.22)' : 'rgba(255,255,255,0.04)',
                    border: isActive ? '1px solid #e50914' : '1px solid rgba(255,255,255,0.1)',
                    color: '#fff',
                    cursor: 'pointer',
                    display: 'flex',
                    alignItems: 'center',
                    justifyContent: 'space-between',
                    gap: '0.6rem',
                  }}
                >
                  <div style={{ minWidth: 0 }}>
                    <div style={{ fontWeight: 700, fontSize: '0.9rem', display: 'flex', gap: '0.45rem', alignItems: 'center' }}>
                      <span style={{ color: '#e50914' }}>T{ep.season}·E{ep.episode}</span>
                      <span style={{ whiteSpace: 'nowrap', overflow: 'hidden', textOverflow: 'ellipsis' }}>{ep.title}</span>
                    </div>
                  </div>
                  <span style={{ fontSize: '0.78rem', color: isActive ? '#ff8a92' : '#aaa', flexShrink: 0 }}>
                    {isActive ? '▶ Viendo' : '▶'}
                  </span>
                </button>
              );
            })}
          </div>
        </section>
      )}
    </main>
  );
}

export default function WatchPage() {
  return (
    <Suspense fallback={<main style={{ padding: '2rem' }}>Cargando reproductor...</main>}>
      <WatchContent />
    </Suspense>
  );
}
