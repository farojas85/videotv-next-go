'use client';

import { Suspense, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useParams, useRouter, useSearchParams } from 'next/navigation';
import Hls from 'hls.js';
import { ApiError, apiFetch, buildLoginRedirectUrl } from '@/lib/api';
import type { EpisodeItem, StreamResponse } from '@/lib/types';
import { Badge, Button, Skeleton, useToast } from '@/components/ui';

function fmtTime(sec: number): string {
  if (!Number.isFinite(sec) || sec < 0) return '0:00';
  const h = Math.floor(sec / 3600);
  const m = Math.floor((sec % 3600) / 60);
  const s = Math.floor(sec % 60);
  if (h > 0) return `${h}:${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}`;
  return `${m}:${String(s).padStart(2, '0')}`;
}

const SPEEDS = [0.5, 0.75, 1, 1.25, 1.5, 2];

function WatchContent() {
  const params = useParams<{ itemId: string }>();
  const searchParams = useSearchParams();
  const router = useRouter();
  const toast = useToast();

  const containerRef = useRef<HTMLDivElement | null>(null);
  const videoRef = useRef<HTMLVideoElement | null>(null);
  const hlsRef = useRef<Hls | null>(null);
  const hideTimerRef = useRef<number | null>(null);

  const episodeParam = searchParams.get('episode_id') || '';
  const [streamData, setStreamData] = useState<StreamResponse['data'] | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [playbackError, setPlaybackError] = useState('');
  const [retryTick, setRetryTick] = useState(0);
  const [selectedSeason, setSelectedSeason] = useState<number>(1);

  // Player controls state
  const [isPlaying, setIsPlaying] = useState(false);
  const [currentTime, setCurrentTime] = useState(0);
  const [duration, setDuration] = useState(0);
  const [volume, setVolume] = useState(1);
  const [muted, setMuted] = useState(false);
  const [speed, setSpeed] = useState(1);
  const [isFullscreen, setIsFullscreen] = useState(false);
  const [controlsVisible, setControlsVisible] = useState(true);
  const [hoverTime, setHoverTime] = useState<{ x: number; time: number } | null>(null);

  const loadStream = useCallback(async () => {
    setLoading(true);
    setError('');
    setPlaybackError('');
    try {
      const qs = episodeParam ? `?episode_id=${encodeURIComponent(episodeParam)}` : '';
      const res = await apiFetch<StreamResponse>(`/api/stream/${params.itemId}${qs}`);
      setStreamData(res.data);
      if (res.data.active_episode?.season) {
        setSelectedSeason(res.data.active_episode.season);
      }
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        router.replace(buildLoginRedirectUrl(`/watch/${params.itemId}${episodeParam ? `?episode_id=${episodeParam}` : ''}`));
        return;
      }
      setError(err instanceof Error ? err.message : 'No autorizado para reproducir este contenido.');
    } finally {
      setLoading(false);
    }
  }, [params.itemId, episodeParam, router]);

  useEffect(() => {
    loadStream();
  }, [loadStream]);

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

  const saveProgress = useCallback(
    (paused: boolean) => {
      const video = videoRef.current;
      if (!video || !video.duration) return;
      const profileId = localStorage.getItem('videotv_profile_id');
      if (!profileId) return;
      apiFetch('/api/progress', {
        method: 'POST',
        body: JSON.stringify({
          profile_id: profileId,
          jellyfin_item_id: playableItemId,
          position_seconds: Math.floor(video.currentTime),
          percentage: Math.min(100, (video.currentTime / video.duration) * 100),
          is_paused: paused,
        }),
      }).catch(() => {});
    },
    [playableItemId]
  );

  // Initialize HLS.js or native direct R2 playback
  useEffect(() => {
    const video = videoRef.current;
    if (!video || !streamData) return;

    setPlaybackError('');
    const directUrl = streamData.stream.direct_stream_url;
    const hlsUrl = streamData.stream.fallback_hls_url;
    const sourceUrl = hlsUrl || directUrl;
    const isHlsSource = sourceUrl.includes('.m3u8');

    hlsRef.current?.destroy();
    hlsRef.current = null;

    const resumeAt = streamData.progress?.position_seconds || 0;

    const applyResume = () => {
      if (resumeAt > 5 && video.duration && resumeAt < video.duration - 10) {
        video.currentTime = resumeAt;
      }
      video.play().catch(() => {});
    };

    if (isHlsSource && Hls.isSupported()) {
      const hls = new Hls({ enableWorker: true, maxBufferLength: 30 });
      hlsRef.current = hls;
      hls.loadSource(sourceUrl);
      hls.attachMedia(video);
      hls.on(Hls.Events.MANIFEST_PARSED, applyResume);
      hls.on(Hls.Events.ERROR, (_ev, data) => {
        if (!data.fatal) return;
        if (data.type === Hls.ErrorTypes.NETWORK_ERROR) {
          hls.startLoad();
          setPlaybackError('Error de red en el stream HLS. Intentando recuperar...');
        } else if (data.type === Hls.ErrorTypes.MEDIA_ERROR) {
          hls.recoverMediaError();
        } else {
          setPlaybackError('No se pudo reproducir el flujo de video. Usa Reintentar.');
        }
      });
    } else {
      video.src = sourceUrl;
      video.addEventListener('loadedmetadata', applyResume, { once: true });
    }

    const timer = window.setInterval(() => {
      if (!video.paused) saveProgress(false);
    }, 15000);

    return () => {
      window.clearInterval(timer);
      saveProgress(true);
      hlsRef.current?.destroy();
      hlsRef.current = null;
    };
  }, [streamData, retryTick, saveProgress]);

  const revealControls = useCallback(() => {
    setControlsVisible(true);
    if (hideTimerRef.current) window.clearTimeout(hideTimerRef.current);
    hideTimerRef.current = window.setTimeout(() => {
      if (videoRef.current && !videoRef.current.paused) {
        setControlsVisible(false);
      }
    }, 3000);
  }, []);

  const togglePlay = useCallback(() => {
    const v = videoRef.current;
    if (!v) return;
    if (v.paused) {
      v.play().catch(() => {});
    } else {
      v.pause();
      saveProgress(true);
    }
    revealControls();
  }, [revealControls, saveProgress]);

  const seekBy = useCallback(
    (delta: number) => {
      const v = videoRef.current;
      if (!v) return;
      v.currentTime = Math.min(Math.max(0, v.currentTime + delta), v.duration || Infinity);
      setCurrentTime(v.currentTime);
      revealControls();
    },
    [revealControls]
  );

  const toggleMute = useCallback(() => {
    const v = videoRef.current;
    if (!v) return;
    v.muted = !v.muted;
    setMuted(v.muted);
    revealControls();
  }, [revealControls]);

  const toggleFullscreen = useCallback(() => {
    const el = containerRef.current;
    if (!el) return;
    if (!document.fullscreenElement) {
      el.requestFullscreen?.().catch(() => {});
    } else {
      document.exitFullscreen?.().catch(() => {});
    }
    revealControls();
  }, [revealControls]);

  // Keyboard shortcuts: Space, ArrowLeft, ArrowRight, F, M, Esc
  useEffect(() => {
    const onFsChange = () => setIsFullscreen(Boolean(document.fullscreenElement));
    const onKey = (e: KeyboardEvent) => {
      const tag = (e.target as HTMLElement | null)?.tagName;
      if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') return;

      if (e.key === ' ' || e.key.toLowerCase() === 'k') {
        e.preventDefault();
        togglePlay();
      } else if (e.key === 'ArrowLeft') {
        e.preventDefault();
        seekBy(-10);
      } else if (e.key === 'ArrowRight') {
        e.preventDefault();
        seekBy(10);
      } else if (e.key.toLowerCase() === 'f') {
        e.preventDefault();
        toggleFullscreen();
      } else if (e.key.toLowerCase() === 'm') {
        e.preventDefault();
        toggleMute();
      } else if (e.key === 'Escape' && !document.fullscreenElement) {
        router.back();
      }
    };
    document.addEventListener('fullscreenchange', onFsChange);
    window.addEventListener('keydown', onKey);
    return () => {
      document.removeEventListener('fullscreenchange', onFsChange);
      window.removeEventListener('keydown', onKey);
    };
  }, [togglePlay, seekBy, toggleFullscreen, toggleMute, router]);

  function selectEpisode(ep: EpisodeItem) {
    saveProgress(true);
    toast.info(`Reproduciendo T${ep.season}·E${ep.episode}: ${ep.title}`);
    router.push(`/watch/${params.itemId}?episode_id=${ep.jellyfin_item_id}`);
  }

  if (loading) {
    return (
      <main style={{ maxWidth: 1120, margin: '0 auto', padding: '1.5rem', display: 'grid', gap: '1rem' }}>
        <Skeleton width={160} height={36} />
        <Skeleton width="100%" height={480} style={{ borderRadius: 14 }} />
      </main>
    );
  }

  if (error || !streamData) {
    return (
      <main style={{ minHeight: '100vh', display: 'grid', placeItems: 'center', padding: '2rem' }}>
        <div className="vtv-card" style={{ maxWidth: 460, textAlign: 'center', display: 'grid', gap: '0.9rem' }}>
          <h1 style={{ margin: 0, fontSize: '1.35rem' }}>Error de reproducción</h1>
          <p style={{ margin: 0, color: '#fda4af' }}>{error || 'No se encontró el stream.'}</p>
          <div style={{ display: 'flex', justifyContent: 'center', gap: '0.6rem' }}>
            <Button variant="secondary" onClick={() => router.back()}>
              ← Volver
            </Button>
            <Button onClick={loadStream}>Reintentar</Button>
          </div>
        </div>
      </main>
    );
  }

  const progressPct = duration > 0 ? Math.min(100, (currentTime / duration) * 100) : 0;

  return (
    <main style={{ maxWidth: 1160, margin: '0 auto', padding: '1.25rem 1.5rem 3rem', display: 'grid', gap: '1.1rem' }}>
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: '0.75rem' }}>
        <div style={{ display: 'flex', gap: '0.55rem', flexWrap: 'wrap' }}>
          <Button variant="secondary" size="sm" onClick={() => router.back()}>
            ← Volver
          </Button>
          <Button variant="ghost" size="sm" onClick={() => router.push(`/media/${streamData.media.jellyfin_item_id}`)}>
            Ver ficha completa
          </Button>
        </div>

        {nextEpisode && (
          <Button variant="primary" size="sm" onClick={() => selectEpisode(nextEpisode)}>
            Siguiente: T{nextEpisode.season}·E{nextEpisode.episode} →
          </Button>
        )}
      </div>

      <div>
        <h1 style={{ margin: '0 0 0.3rem', fontSize: '1.6rem' }}>{streamData.media.title}</h1>
        {activeEpisode && (
          <div style={{ display: 'flex', alignItems: 'center', gap: '0.55rem', color: 'var(--vtv-text-secondary)', fontSize: '0.94rem' }}>
            <Badge tone="amber">
              T{activeEpisode.season}·E{activeEpisode.episode}
            </Badge>
            <span>{activeEpisode.title}</span>
          </div>
        )}
      </div>

      {/* Pro Video Player Container */}
      <div
        ref={containerRef}
        onMouseMove={revealControls}
        onMouseLeave={() => {
          if (isPlaying) setControlsVisible(false);
        }}
        style={{
          position: 'relative',
          width: '100%',
          background: '#020617',
          borderRadius: isFullscreen ? 0 : 14,
          overflow: 'hidden',
          border: isFullscreen ? 'none' : '1px solid var(--vtv-border-strong)',
          boxShadow: 'var(--vtv-shadow-lg)',
        }}
      >
        <video
          ref={videoRef}
          onClick={togglePlay}
          onPlay={() => {
            setIsPlaying(true);
            setPlaybackError('');
            revealControls();
          }}
          onPause={() => {
            setIsPlaying(false);
            setControlsVisible(true);
          }}
          onTimeUpdate={(e) => setCurrentTime(e.currentTarget.currentTime)}
          onLoadedMetadata={(e) => setDuration(e.currentTarget.duration || 0)}
          onVolumeChange={(e) => {
            setVolume(e.currentTarget.volume);
            setMuted(e.currentTarget.muted);
          }}
          onError={() => setPlaybackError('Se perdió la conexión o el formato del video no es compatible con este navegador.')}
          onEnded={() => {
            saveProgress(true);
            if (nextEpisode) {
              selectEpisode(nextEpisode);
            }
          }}
          playsInline
          style={{
            width: '100%',
            maxHeight: isFullscreen ? '100vh' : '74vh',
            display: 'block',
            background: '#000',
            cursor: 'pointer',
          }}
        />

        {playbackError && (
          <div
            style={{
              position: 'absolute',
              inset: 0,
              background: 'rgba(2, 6, 23, 0.85)',
              display: 'grid',
              placeItems: 'center',
              padding: '1.5rem',
              zIndex: 15,
            }}
          >
            <div className="vtv-card" style={{ maxWidth: 420, textAlign: 'center', display: 'grid', gap: '0.85rem' }}>
              <strong>Problema de reproducción</strong>
              <span style={{ color: '#fda4af', fontSize: '0.88rem' }}>{playbackError}</span>
              <div style={{ display: 'flex', justifyContent: 'center', gap: '0.6rem' }}>
                <Button
                  onClick={() => {
                    setPlaybackError('');
                    setRetryTick((t) => t + 1);
                  }}
                >
                  Reintentar stream
                </Button>
                <Button variant="secondary" onClick={loadStream}>
                  Renovar URL R2
                </Button>
              </div>
            </div>
          </div>
        )}

        {/* Custom Controls Overlay */}
        <div
          style={{
            position: 'absolute',
            left: 0,
            right: 0,
            bottom: 0,
            padding: '2.2rem 1rem 0.9rem',
            background: 'linear-gradient(180deg, transparent 0%, rgba(2, 6, 23, 0.92) 70%)',
            opacity: controlsVisible ? 1 : 0,
            pointerEvents: controlsVisible ? 'auto' : 'none',
            transition: 'opacity 0.22s ease',
            display: 'grid',
            gap: '0.65rem',
          }}
        >
          {/* Interactive Seek Bar with Time Preview */}
          <div
            role="slider"
            tabIndex={0}
            aria-label="Progreso de reproducción"
            aria-valuemin={0}
            aria-valuemax={Math.round(duration)}
            aria-valuenow={Math.round(currentTime)}
            onMouseMove={(e) => {
              const rect = e.currentTarget.getBoundingClientRect();
              const ratio = Math.min(Math.max((e.clientX - rect.left) / rect.width, 0), 1);
              setHoverTime({ x: e.clientX - rect.left, time: ratio * duration });
            }}
            onMouseLeave={() => setHoverTime(null)}
            onClick={(e) => {
              const rect = e.currentTarget.getBoundingClientRect();
              const ratio = Math.min(Math.max((e.clientX - rect.left) / rect.width, 0), 1);
              if (videoRef.current && duration > 0) {
                videoRef.current.currentTime = ratio * duration;
                setCurrentTime(ratio * duration);
              }
            }}
            style={{ position: 'relative', height: 14, display: 'flex', alignItems: 'center', cursor: 'pointer' }}
          >
            {hoverTime && duration > 0 && (
              <div
                style={{
                  position: 'absolute',
                  bottom: 20,
                  left: Math.max(24, hoverTime.x - 24),
                  background: '#0f172a',
                  border: '1px solid var(--vtv-border-strong)',
                  borderRadius: 6,
                  padding: '0.18rem 0.45rem',
                  fontSize: '0.75rem',
                  fontWeight: 700,
                  color: 'var(--vtv-amber-bright)',
                  pointerEvents: 'none',
                }}
              >
                {fmtTime(hoverTime.time)}
              </div>
            )}
            <div style={{ width: '100%', height: 6, borderRadius: 999, background: 'rgba(148, 163, 184, 0.32)', overflow: 'hidden' }}>
              <div
                style={{
                  width: `${progressPct}%`,
                  height: '100%',
                  background: 'linear-gradient(90deg, var(--vtv-amber), var(--vtv-teal-bright))',
                }}
              />
            </div>
          </div>

          <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: '0.65rem', flexWrap: 'wrap' }}>
            <div style={{ display: 'flex', alignItems: 'center', gap: '0.5rem' }}>
              <Button variant="primary" size="sm" onClick={togglePlay} aria-label={isPlaying ? 'Pausar' : 'Reproducir'}>
                {isPlaying ? '❚❚' : '▶'}
              </Button>
              <Button variant="secondary" size="sm" onClick={() => seekBy(-10)} aria-label="Retroceder 10 segundos">
                ↺ 10s
              </Button>
              <Button variant="secondary" size="sm" onClick={() => seekBy(10)} aria-label="Adelantar 10 segundos">
                10s ↻
              </Button>

              <button
                type="button"
                onClick={toggleMute}
                aria-label={muted ? 'Activar sonido' : 'Silenciar'}
                className="vtv-btn vtv-btn-ghost vtv-btn-sm"
              >
                {muted || volume === 0 ? '🔇' : '🔊'}
              </button>
              <input
                type="range"
                min={0}
                max={1}
                step={0.05}
                aria-label="Volumen"
                value={muted ? 0 : volume}
                onChange={(e) => {
                  const val = Number(e.target.value);
                  if (videoRef.current) {
                    videoRef.current.volume = val;
                    videoRef.current.muted = val === 0;
                  }
                }}
                style={{ width: 78, accentColor: '#2dd4bf' }}
              />

              <span className="font-mono" style={{ fontSize: '0.8rem', color: 'var(--vtv-text-secondary)' }}>
                {fmtTime(currentTime)} / {fmtTime(duration)}
              </span>
            </div>

            <div style={{ display: 'flex', alignItems: 'center', gap: '0.5rem' }}>
              <select
                aria-label="Velocidad de reproducción"
                value={speed}
                onChange={(e) => {
                  const nextSpeed = Number(e.target.value);
                  setSpeed(nextSpeed);
                  if (videoRef.current) videoRef.current.playbackRate = nextSpeed;
                }}
                style={{
                  background: 'rgba(15, 23, 42, 0.85)',
                  color: 'var(--vtv-text)',
                  border: '1px solid var(--vtv-border-strong)',
                  borderRadius: 6,
                  padding: '0.32rem 0.5rem',
                  fontSize: '0.8rem',
                }}
              >
                {SPEEDS.map((s) => (
                  <option key={s} value={s}>
                    {s}x
                  </option>
                ))}
              </select>

              <Button variant="secondary" size="sm" onClick={toggleFullscreen} aria-label="Pantalla completa">
                {isFullscreen ? 'Salir ⛶' : '⛶'}
              </Button>
            </div>
          </div>
        </div>
      </div>

      <div style={{ display: 'flex', justifyContent: 'space-between', flexWrap: 'wrap', gap: '0.5rem', fontSize: '0.78rem', color: 'var(--vtv-text-muted)' }}>
        <span>
          Atajos: <code>Espacio</code> Pausar · <code>←/→</code> ±10s · <code>F</code> Pantalla completa · <code>M</code> Silenciar
        </span>
        <span className="font-mono">R2: {streamData.stream.r2_key}</span>
      </div>

      {episodes.length > 0 && (
        <section className="vtv-card" style={{ display: 'grid', gap: '0.9rem' }}>
          <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: '0.6rem' }}>
            <h2 style={{ margin: 0, fontSize: '1.15rem', display: 'flex', alignItems: 'center', gap: '0.5rem' }}>
              <span>Capítulos de {streamData.media.title}</span>
              <Badge tone="teal">{episodes.length}</Badge>
            </h2>

            {availableSeasons.length > 1 ? (
              <select
                className="vtv-input"
                aria-label="Seleccionar temporada"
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
              <Badge tone="slate">Temporada {availableSeasons[0] ?? 1}</Badge>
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
                    padding: '0.75rem 0.9rem',
                    borderRadius: 10,
                    background: isActive ? 'var(--vtv-amber-dim)' : 'rgba(7, 11, 20, 0.7)',
                    border: isActive ? '1px solid var(--vtv-amber)' : '1px solid var(--vtv-border)',
                    color: 'var(--vtv-text)',
                    cursor: 'pointer',
                    display: 'flex',
                    alignItems: 'center',
                    justifyContent: 'space-between',
                    gap: '0.6rem',
                  }}
                >
                  <div style={{ minWidth: 0 }}>
                    <div style={{ fontWeight: 700, fontSize: '0.9rem', display: 'flex', gap: '0.45rem', alignItems: 'center' }}>
                      <span style={{ color: 'var(--vtv-amber-bright)' }}>
                        T{ep.season}·E{ep.episode}
                      </span>
                      <span style={{ whiteSpace: 'nowrap', overflow: 'hidden', textOverflow: 'ellipsis' }}>
                        {ep.title}
                      </span>
                    </div>
                  </div>
                  <span style={{ fontSize: '0.78rem', color: isActive ? 'var(--vtv-amber-bright)' : 'var(--vtv-text-muted)', flexShrink: 0 }}>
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
