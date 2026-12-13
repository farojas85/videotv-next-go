'use client';

import { Suspense, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useParams, useRouter, useSearchParams } from 'next/navigation';
import Hls from 'hls.js';
import { ApiError, apiFetch, buildLoginRedirectUrl } from '@/lib/api';
import type { AudioTrack, EpisodeItem, StreamResponse } from '@/lib/types';
import { Badge, Button, Skeleton, useToast } from '@/components/ui';

type NativeAudioTrackList = {
  length: number;
  [index: number]: { enabled: boolean; language?: string; label?: string };
};

type VideoWithAudioTracks = HTMLVideoElement & {
  audioTracks?: NativeAudioTrackList;
};

function fmtChannels(ch?: number): string {
  if (!ch) return '';
  if (ch === 1) return 'Mono';
  if (ch === 2) return '2.0';
  if (ch === 6) return '5.1';
  if (ch === 8) return '7.1';
  return `${ch}ch`;
}

function getTrackBadge(track?: AudioTrack | null, fallbackLang?: string): string {
  if (track?.language_code) return track.language_code.toUpperCase();
  if (track?.language && track.language.toLowerCase() !== 'und') return track.language.slice(0, 3).toUpperCase();
  if (fallbackLang) return fallbackLang.toUpperCase();
  return 'ES';
}

function fmtTime(sec: number): string {
  if (!Number.isFinite(sec) || sec < 0) return '0:00';
  const h = Math.floor(sec / 3600);
  const m = Math.floor((sec % 3600) / 60);
  const s = Math.floor(sec % 60);
  if (h > 0) return `${h}:${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}`;
  return `${m}:${String(s).padStart(2, '0')}`;
}

const SPEEDS = [0.5, 0.75, 1, 1.25, 1.5, 2];

type ActiveMode = 'direct' | 'remux' | 'transcode' | 'hls';

function WatchContent() {
  const params = useParams<{ itemId: string }>();
  const searchParams = useSearchParams();
  const router = useRouter();
  const toast = useToast();

  const containerRef = useRef<HTMLDivElement | null>(null);
  const videoRef = useRef<HTMLVideoElement | null>(null);
  const hlsRef = useRef<Hls | null>(null);
  const hideTimerRef = useRef<number | null>(null);
  const autoFallbackDoneRef = useRef(false);
  const sessionAudioLangRef = useRef<string | null>(null);
  const resumeOverrideRef = useRef<number | null>(null);

  const episodeParam = searchParams.get('episode_id') || '';
  const [streamData, setStreamData] = useState<StreamResponse['data'] | null>(null);
  const [loading, setLoading] = useState(true);
  const [switchingAudio, setSwitchingAudio] = useState(false);
  const [savingAudioPref, setSavingAudioPref] = useState(false);
  const [audioMenuOpen, setAudioMenuOpen] = useState(false);
  const [selectedAudioIndex, setSelectedAudioIndex] = useState<number | null>(null);
  const [error, setError] = useState('');
  const [playbackError, setPlaybackError] = useState('');
  const [retryTick, setRetryTick] = useState(0);
  const [selectedSeason, setSelectedSeason] = useState<number>(1);

  // Playback mode & transcode seek offset
  const [activeMode, setActiveMode] = useState<ActiveMode>('direct');
  const [forceTranscode, setForceTranscode] = useState(false);
  const [streamOffset, setStreamOffset] = useState(0);

  // Player controls state
  const [isPlaying, setIsPlaying] = useState(false);
  const [rawVideoTime, setRawVideoTime] = useState(0);
  const [rawDuration, setRawDuration] = useState(0);
  const [volume, setVolume] = useState(1);
  const [muted, setMuted] = useState(false);
  const [speed, setSpeed] = useState(1);
  const [isFullscreen, setIsFullscreen] = useState(false);
  const [controlsVisible, setControlsVisible] = useState(true);
  const [hoverTime, setHoverTime] = useState<{ x: number; time: number } | null>(null);

  const loadStream = useCallback(
    async (opts?: { audioStreamIndex?: number; preferredLanguage?: string; resumeSeconds?: number; silent?: boolean }) => {
      if (opts?.silent) {
        setSwitchingAudio(true);
      } else {
        setLoading(true);
      }
      setError('');
      setPlaybackError('');
      autoFallbackDoneRef.current = false;
      setForceTranscode(false);
      try {
        const caps = detectBrowserCapabilities();
        const qs = new URLSearchParams({
          client: 'web',
          vcodecs: caps.vcodecs.join(','),
          acodecs: caps.acodecs.join(','),
        });
        if (caps.maxRes > 0) qs.set('max_res', String(caps.maxRes));
        if (episodeParam) qs.set('episode_id', episodeParam);
        if (typeof opts?.audioStreamIndex === 'number') {
          qs.set('audio_stream_index', String(opts.audioStreamIndex));
        }
        const prefLang = opts?.preferredLanguage || sessionAudioLangRef.current;
        if (prefLang) {
          qs.set('preferred_audio_language', prefLang);
        }
        const res = await apiFetch<StreamResponse>(`/api/stream/${params.itemId}?${qs.toString()}`);
        setStreamData(res.data);
        const rec = (res.data.stream.recommended_mode || 'direct') as ActiveMode;
        setActiveMode(rec);
        setSelectedAudioIndex(res.data.stream.selected_audio_stream_index ?? null);

        const resumeAt =
          typeof opts?.resumeSeconds === 'number' && Number.isFinite(opts.resumeSeconds)
            ? Math.max(0, Math.floor(opts.resumeSeconds))
            : res.data.progress?.position_seconds || 0;

        if (typeof opts?.resumeSeconds === 'number') {
          resumeOverrideRef.current = resumeAt;
        } else {
          resumeOverrideRef.current = null;
        }

        const compatIsHls = Boolean(res.data.stream.compatible_stream_url?.includes('.m3u8'));
        if ((rec === 'remux' || rec === 'transcode') && !compatIsHls) {
          setStreamOffset(resumeAt > 5 || typeof opts?.resumeSeconds === 'number' ? resumeAt : 0);
        } else {
          setStreamOffset(0);
        }
        if (res.data.active_episode?.season) {
          setSelectedSeason(res.data.active_episode.season);
        }
      } catch (err) {
        if (err instanceof ApiError && err.code === 'profile_required') {
          router.replace('/profiles');
          return;
        }
        if (err instanceof ApiError && err.status === 401) {
          router.replace(buildLoginRedirectUrl(`/watch/${params.itemId}${episodeParam ? `?episode_id=${episodeParam}` : ''}`));
          return;
        }
        setError(err instanceof Error ? err.message : 'No autorizado para reproducir este contenido.');
      } finally {
        setLoading(false);
        setSwitchingAudio(false);
      }
    },
    [params.itemId, episodeParam, router]
  );

  useEffect(() => {
    loadStream();
  }, [loadStream]);

  const episodes = streamData?.episodes ?? [];
  const activeEpisode = streamData?.active_episode ?? null;
  const nextEpisode = streamData?.next_episode ?? null;
  const playableItemId = streamData?.playable_item_id || streamData?.media.jellyfin_item_id || params.itemId;
  const mediaInfo = streamData?.stream.media_info;
  const audioTracks = useMemo(() => streamData?.stream.audio_tracks ?? [], [streamData?.stream.audio_tracks]);
  const externalSubtitles = useMemo(
    () => (streamData?.stream.external_subtitles ?? []).filter((s) => s.format?.toLowerCase() === 'vtt'),
    [streamData?.stream.external_subtitles]
  );
  const hasMultipleAudioTracks = Boolean(streamData?.stream.has_multiple_audio_tracks || audioTracks.length > 1);
  const activeAudioTrack = useMemo(() => {
    if (audioTracks.length === 0) return null;
    if (selectedAudioIndex !== null) {
      const byIdx = audioTracks.find((t) => t.index === selectedAudioIndex);
      if (byIdx) return byIdx;
    }
    return audioTracks.find((t) => t.is_selected) ?? audioTracks[0];
  }, [audioTracks, selectedAudioIndex]);
  const isTranscoded = activeMode === 'remux' || activeMode === 'transcode';
  const isHlsCompat = isTranscoded && Boolean(streamData?.stream.compatible_stream_url?.includes('.m3u8'));
  const usesServerSeekOffset = isTranscoded && !isHlsCompat;

  const effectiveDuration = useMemo(() => {
    if (!usesServerSeekOffset && Number.isFinite(rawDuration) && rawDuration > 0) {
      return rawDuration;
    }
    if (mediaInfo?.duration_seconds && mediaInfo.duration_seconds > 0) {
      return mediaInfo.duration_seconds;
    }
    return Number.isFinite(rawDuration) && rawDuration > 0 ? rawDuration : 0;
  }, [usesServerSeekOffset, rawDuration, mediaInfo?.duration_seconds]);

  const displayTime = usesServerSeekOffset ? streamOffset + rawVideoTime : rawVideoTime;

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
      if (!video) return;
      const total = effectiveDuration;
      const pos = usesServerSeekOffset ? streamOffset + video.currentTime : video.currentTime;
      if (!total || total <= 0 || !Number.isFinite(pos)) return;
      const profileId = localStorage.getItem('videotv_profile_id');
      if (!profileId) return;
      apiFetch('/api/progress', {
        method: 'POST',
        body: JSON.stringify({
          profile_id: profileId,
          jellyfin_item_id: playableItemId,
          position_seconds: Math.floor(pos),
          percentage: Math.min(100, (pos / total) * 100),
          is_paused: paused,
        }),
      }).catch(() => {});
    },
    [playableItemId, effectiveDuration, usesServerSeekOffset, streamOffset]
  );

  // Initialize playback source according to activeMode & streamOffset
  useEffect(() => {
    const video = videoRef.current;
    if (!video || !streamData) return;

    setPlaybackError('');
    setRawVideoTime(0);

    hlsRef.current?.destroy();
    hlsRef.current = null;

    let sourceUrl = streamData.stream.direct_stream_url;
    if (isTranscoded && streamData.stream.compatible_stream_url) {
      const compatUrl = streamData.stream.compatible_stream_url;
      if (compatUrl.includes('.m3u8')) {
        sourceUrl = forceTranscode
          ? compatUrl.replace('/auto/index.m3u8', '/force/index.m3u8')
          : compatUrl;
      } else {
        const sep = compatUrl.includes('?') ? '&' : '?';
        const extra = new URLSearchParams();
        if (streamOffset > 0) extra.set('start', String(Math.floor(streamOffset)));
        if (forceTranscode || activeMode === 'transcode') extra.set('force', 'transcode');
        const qs = extra.toString();
        sourceUrl = qs ? `${compatUrl}${sep}${qs}` : compatUrl;
      }
    } else if (streamData.stream.fallback_hls_url) {
      sourceUrl = streamData.stream.fallback_hls_url;
    }

    const isHlsSource = sourceUrl.includes('.m3u8');
    const overridePos = resumeOverrideRef.current;
    const resumeAt = overridePos !== null ? overridePos : streamData.progress?.position_seconds || 0;

    const applyResume = () => {
      // If playing Direct Play in a browser exposing HTML5 audioTracks (e.g. Safari), select the desired track
      const nativeTracks = (video as VideoWithAudioTracks).audioTracks;
      const desiredOrder = streamData.stream.selected_audio_track_order;
      if (!isTranscoded && nativeTracks && nativeTracks.length > 1 && typeof desiredOrder === 'number' && desiredOrder >= 0 && desiredOrder < nativeTracks.length) {
        for (let i = 0; i < nativeTracks.length; i++) {
          nativeTracks[i].enabled = i === desiredOrder;
        }
      }

      if (!usesServerSeekOffset && (overridePos !== null || resumeAt > 5) && video.duration && resumeAt < video.duration - 5) {
        video.currentTime = resumeAt;
      }
      resumeOverrideRef.current = null;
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
          setPlaybackError('No se pudo reproducir el flujo HLS. Usa Reintentar.');
        }
      });
    } else {
      video.src = sourceUrl;
      video.load();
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
      if (isHlsSource) {
        const m = sourceUrl.match(/^(.*\/api\/stream\/[^/]+\/hls\/[^/]+)\//);
        if (m) {
          fetch(m[1], { method: 'DELETE', keepalive: true }).catch(() => {});
        }
      }
    };
  }, [streamData, activeMode, forceTranscode, streamOffset, retryTick, isTranscoded, usesServerSeekOffset, saveProgress]);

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

  const seekTo = useCallback(
    (targetSeconds: number) => {
      const clamped = Math.min(Math.max(0, targetSeconds), effectiveDuration || Infinity);
      if (usesServerSeekOffset) {
        setStreamOffset(Math.floor(clamped));
        setRawVideoTime(0);
      } else if (videoRef.current) {
        videoRef.current.currentTime = clamped;
        setRawVideoTime(clamped);
      }
      revealControls();
    },
    [effectiveDuration, isTranscoded, revealControls]
  );

  const seekBy = useCallback(
    (delta: number) => {
      seekTo(displayTime + delta);
    },
    [displayTime, seekTo]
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

  const handleSelectAudioTrack = useCallback(
    (track: AudioTrack) => {
      setAudioMenuOpen(false);
      if (track.language_code) {
        sessionAudioLangRef.current = track.language_code;
      }
      if (activeAudioTrack && track.index === activeAudioTrack.index) {
        return;
      }

      // Hot-switch on Direct Play if browser supports native video.audioTracks (Safari/WebKit)
      const video = videoRef.current as VideoWithAudioTracks | null;
      if (!isTranscoded && video?.audioTracks && video.audioTracks.length > 1 && track.track_order < video.audioTracks.length) {
        for (let i = 0; i < video.audioTracks.length; i++) {
          video.audioTracks[i].enabled = i === track.track_order;
        }
        setSelectedAudioIndex(track.index);
        toast.info(`Audio cambiado a ${track.display_title}`);
        return;
      }

      // Otherwise reload stream via backend with exact audio_stream_index preserving current second
      const currentPos = Math.floor(displayTime);
      saveProgress(false);
      toast.info(`Cambiando audio a ${track.display_title}...`);
      void loadStream({
        audioStreamIndex: track.index,
        preferredLanguage: track.language_code ?? undefined,
        resumeSeconds: currentPos,
        silent: true,
      });
    },
    [activeAudioTrack, isTranscoded, displayTime, saveProgress, loadStream, toast]
  );

  const handleSavePreferredLanguage = useCallback(
    async (langCode: string) => {
      const profileId = localStorage.getItem('videotv_profile_id');
      const isKids = localStorage.getItem('videotv_profile_is_kids') === '1';
      if (!profileId || isKids) {
        toast.info('Sal del perfil infantil para cambiar el idioma predeterminado del perfil.');
        return;
      }
      setSavingAudioPref(true);
      try {
        await apiFetch(`/api/profiles/${profileId}`, {
          method: 'PUT',
          body: JSON.stringify({
            preferences: { audio_language: langCode },
          }),
        });
        sessionAudioLangRef.current = langCode;
        toast.success(`Idioma preferido "${langCode.toUpperCase()}" guardado en tu perfil.`);
      } catch (err) {
        toast.error(err instanceof Error ? err.message : 'No se pudo guardar la preferencia de idioma.');
      } finally {
        setSavingAudioPref(false);
      }
    },
    [toast]
  );

  // Keyboard shortcuts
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
      } else if (e.key.toLowerCase() === 'a' && audioTracks.length > 0) {
        e.preventDefault();
        setAudioMenuOpen((open) => !open);
        revealControls();
      } else if (e.key === 'Escape') {
        if (audioMenuOpen) {
          e.preventDefault();
          setAudioMenuOpen(false);
        } else if (!document.fullscreenElement) {
          router.back();
        }
      }
    };
    document.addEventListener('fullscreenchange', onFsChange);
    window.addEventListener('keydown', onKey);
    return () => {
      document.removeEventListener('fullscreenchange', onFsChange);
      window.removeEventListener('keydown', onKey);
    };
  }, [togglePlay, seekBy, toggleFullscreen, toggleMute, revealControls, audioTracks.length, audioMenuOpen, router]);

  function handleVideoError() {
    // Automatic fallback to universal FFmpeg transcode if Direct Play or Remux fails in browser
    if (streamData?.stream.compatible_stream_url && !autoFallbackDoneRef.current) {
      autoFallbackDoneRef.current = true;
      const resumePos = Math.floor(displayTime);
      resumeOverrideRef.current = resumePos;
      setStreamOffset(streamData.stream.compatible_stream_url.includes('.m3u8') ? 0 : resumePos);
      setForceTranscode(true);
      setActiveMode('transcode');
      toast.info('Formato no nativo detectado. Activando modo compatible (H.264 + AAC)...');
      return;
    }
    setPlaybackError('No se pudo reproducir el video en este navegador. Intenta recargar o renovar el stream.');
  }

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
            <Button onClick={() => loadStream()}>Reintentar</Button>
          </div>
        </div>
      </main>
    );
  }

  const progressPct = effectiveDuration > 0 ? Math.min(100, (displayTime / effectiveDuration) * 100) : 0;

  return (
    <main style={{ maxWidth: 1160, margin: '0 auto', padding: '1.25rem 1.5rem 3rem', display: 'grid', gap: '1.1rem' }}>
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: '0.75rem' }}>
        <div style={{ display: 'flex', gap: '0.55rem', flexWrap: 'wrap', alignItems: 'center' }}>
          <Button variant="secondary" size="sm" onClick={() => router.back()}>
            ← Volver
          </Button>
          <Button variant="ghost" size="sm" onClick={() => router.push(`/media/${streamData.media.jellyfin_item_id}`)}>
            Ver ficha completa
          </Button>
        </div>

        <div style={{ display: 'flex', gap: '0.5rem', flexWrap: 'wrap', alignItems: 'center' }}>
          {mediaInfo?.container && (
            <Badge tone="slate">
              {mediaInfo.container.toUpperCase()}
              {mediaInfo.video_codec ? ` · ${mediaInfo.video_codec.toUpperCase()}` : ''}
              {mediaInfo.audio_codec ? ` / ${mediaInfo.audio_codec.toUpperCase()}` : ''}
            </Badge>
          )}
          <Badge tone={activeMode === 'direct' ? 'teal' : 'amber'}>
            {activeMode === 'direct'
              ? 'Direct Play R2'
              : activeMode === 'remux'
                ? 'Remux Rápido MP4'
                : 'Modo Compatible (H.264)'}
          </Badge>

          {streamData.stream.compatible_stream_url && (activeMode !== 'direct' || streamData.stream.allow_force_transcode) && (
            <Button
              variant="secondary"
              size="sm"
              onClick={() => {
                if (activeMode === 'direct') {
                  const pos = Math.floor(displayTime);
                  resumeOverrideRef.current = pos;
                  setStreamOffset(streamData.stream.compatible_stream_url?.includes('.m3u8') ? 0 : pos);
                  setForceTranscode(true);
                  setActiveMode('transcode');
                  toast.info('Cambiando a Modo Compatible (H.264 + AAC)');
                } else {
                  setStreamOffset(0);
                  setForceTranscode(false);
                  setActiveMode('direct');
                  toast.info('Intentando Direct Play desde R2');
                }
              }}
            >
              {activeMode === 'direct' ? 'Forzar Compatible' : 'Probar Directo'}
            </Button>
          )}

          {nextEpisode && (
            <Button variant="primary" size="sm" onClick={() => selectEpisode(nextEpisode)}>
              Siguiente: T{nextEpisode.season}·E{nextEpisode.episode} →
            </Button>
          )}
        </div>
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

      {/* Pro Video Player Container with stable 16:9 aspect ratio so overlays never clip */}
      <div
        ref={containerRef}
        onMouseMove={revealControls}
        onMouseLeave={() => {
          if (isPlaying && !audioMenuOpen) setControlsVisible(false);
        }}
        style={{
          position: 'relative',
          width: '100%',
          aspectRatio: isFullscreen ? undefined : '16 / 9',
          minHeight: isFullscreen ? '100vh' : 340,
          maxHeight: isFullscreen ? '100vh' : '74vh',
          background: '#020617',
          borderRadius: isFullscreen ? 0 : 14,
          overflow: 'hidden',
          border: isFullscreen ? 'none' : '1px solid var(--vtv-border-strong)',
          boxShadow: 'var(--vtv-shadow-lg)',
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'center',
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
          onTimeUpdate={(e) => setRawVideoTime(e.currentTarget.currentTime)}
          onLoadedMetadata={(e) => setRawDuration(e.currentTarget.duration || 0)}
          onVolumeChange={(e) => {
            setVolume(e.currentTarget.volume);
            setMuted(e.currentTarget.muted);
          }}
          onError={handleVideoError}
          onEnded={() => {
            saveProgress(true);
            if (nextEpisode) {
              selectEpisode(nextEpisode);
            }
          }}
          playsInline
          crossOrigin={externalSubtitles.length > 0 ? 'anonymous' : undefined}
          style={{
            width: '100%',
            height: '100%',
            objectFit: 'contain',
            display: 'block',
            background: '#000',
            cursor: 'pointer',
          }}
        >
          {externalSubtitles.map((sub, idx) => (
            <track
              key={`${sub.language}-${idx}`}
              kind="subtitles"
              src={sub.url}
              srcLang={sub.language}
              label={sub.language.toUpperCase()}
            />
          ))}
        </video>

        {playbackError && (
          <div
            style={{
              position: 'absolute',
              inset: 0,
              background: 'rgba(2, 6, 23, 0.88)',
              display: 'grid',
              placeItems: 'center',
              padding: '1.5rem',
              zIndex: 15,
            }}
          >
            <div className="vtv-card" style={{ maxWidth: 440, textAlign: 'center', display: 'grid', gap: '0.85rem' }}>
              <strong>Problema de reproducción</strong>
              <span style={{ color: '#fda4af', fontSize: '0.88rem' }}>{playbackError}</span>
              <div style={{ display: 'flex', justifyContent: 'center', gap: '0.6rem', flexWrap: 'wrap' }}>
                <Button
                  onClick={() => {
                    setPlaybackError('');
                    setForceTranscode(true);
                    setActiveMode('transcode');
                    setRetryTick((t) => t + 1);
                  }}
                >
                  Reintentar en Modo Compatible
                </Button>
                <Button variant="secondary" onClick={() => loadStream()}>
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
            aria-valuemax={Math.round(effectiveDuration)}
            aria-valuenow={Math.round(displayTime)}
            onMouseMove={(e) => {
              const rect = e.currentTarget.getBoundingClientRect();
              const ratio = Math.min(Math.max((e.clientX - rect.left) / rect.width, 0), 1);
              setHoverTime({ x: e.clientX - rect.left, time: ratio * effectiveDuration });
            }}
            onMouseLeave={() => setHoverTime(null)}
            onClick={(e) => {
              const rect = e.currentTarget.getBoundingClientRect();
              const ratio = Math.min(Math.max((e.clientX - rect.left) / rect.width, 0), 1);
              if (effectiveDuration > 0) {
                seekTo(ratio * effectiveDuration);
              }
            }}
            style={{ position: 'relative', height: 14, display: 'flex', alignItems: 'center', cursor: 'pointer' }}
          >
            {hoverTime && effectiveDuration > 0 && (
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
                {fmtTime(displayTime)} / {effectiveDuration > 0 ? fmtTime(effectiveDuration) : '--:--'}
              </span>
            </div>

            <div style={{ display: 'flex', alignItems: 'center', gap: '0.5rem', position: 'relative' }}>
              {audioTracks.length > 0 && (
                <div style={{ position: 'relative' }}>
                  <Button
                    variant={hasMultipleAudioTracks ? 'secondary' : 'ghost'}
                    size="sm"
                    loading={switchingAudio}
                    onClick={() => setAudioMenuOpen((open) => !open)}
                    aria-haspopup="menu"
                    aria-expanded={audioMenuOpen}
                    aria-label="Seleccionar pista de audio"
                  >
                    Audio · {getTrackBadge(activeAudioTrack, streamData.stream.preferred_audio_language)}
                  </Button>

                  {audioMenuOpen && (
                    <div
                      role="menu"
                      aria-label="Pistas de audio"
                      style={{
                        position: 'absolute',
                        right: 0,
                        bottom: 'calc(100% + 10px)',
                        minWidth: 270,
                        maxWidth: 340,
                        background: 'rgba(11, 17, 32, 0.97)',
                        border: '1px solid var(--vtv-border-strong)',
                        borderRadius: 12,
                        padding: '0.6rem',
                        boxShadow: 'var(--vtv-shadow-lg)',
                        display: 'grid',
                        gap: '0.35rem',
                        zIndex: 25,
                      }}
                    >
                      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', padding: '0.2rem 0.35rem' }}>
                        <span style={{ fontSize: '0.78rem', fontWeight: 700, color: 'var(--vtv-text-muted)', textTransform: 'uppercase', letterSpacing: '0.05em' }}>
                          Pistas de audio
                        </span>
                        <Badge tone="teal">{audioTracks.length}</Badge>
                      </div>

                      {audioTracks.map((track) => {
                        const isActive = activeAudioTrack ? track.index === activeAudioTrack.index : track.is_selected;
                        const chLabel = fmtChannels(track.channels);
                        return (
                          <button
                            key={`${track.index}-${track.track_order}`}
                            type="button"
                            role="menuitemradio"
                            aria-checked={isActive}
                            onClick={() => handleSelectAudioTrack(track)}
                            style={{
                              textAlign: 'left',
                              width: '100%',
                              padding: '0.55rem 0.65rem',
                              borderRadius: 8,
                              border: isActive ? '1px solid var(--vtv-teal-bright)' : '1px solid transparent',
                              background: isActive ? 'rgba(20, 184, 166, 0.16)' : 'rgba(15, 23, 42, 0.65)',
                              color: 'var(--vtv-text)',
                              cursor: 'pointer',
                              display: 'flex',
                              alignItems: 'center',
                              justifyContent: 'space-between',
                              gap: '0.6rem',
                            }}
                          >
                            <div style={{ minWidth: 0, display: 'grid', gap: '0.12rem' }}>
                              <span style={{ fontSize: '0.86rem', fontWeight: 600, whiteSpace: 'nowrap', overflow: 'hidden', textOverflow: 'ellipsis' }}>
                                {track.display_title}
                              </span>
                              <span style={{ fontSize: '0.72rem', color: 'var(--vtv-text-muted)' }}>
                                {(track.language_code || track.language || 'und').toUpperCase()}
                                {track.codec ? ` · ${track.codec.toUpperCase()}` : ''}
                                {chLabel ? ` ${chLabel}` : ''}
                              </span>
                            </div>
                            <span style={{ color: isActive ? 'var(--vtv-teal-bright)' : 'transparent', fontWeight: 700 }}>✓</span>
                          </button>
                        );
                      })}

                      {activeAudioTrack?.language_code && (
                        <div style={{ borderTop: '1px solid var(--vtv-border)', paddingTop: '0.45rem', marginTop: '0.15rem' }}>
                          <Button
                            variant="ghost"
                            size="sm"
                            loading={savingAudioPref}
                            onClick={() => handleSavePreferredLanguage(activeAudioTrack.language_code!)}
                            style={{ width: '100%', justifyContent: 'center', fontSize: '0.78rem' }}
                          >
                            Guardar {activeAudioTrack.language_code.toUpperCase()} como idioma del perfil
                          </Button>
                        </div>
                      )}
                    </div>
                  )}
                </div>
              )}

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
          Atajos: <code>Espacio</code> Pausar · <code>←/→</code> ±10s · <code>A</code> Audio · <code>F</code> Pantalla completa · <code>M</code> Silenciar
          {streamData.stream.reason ? ` · ${streamData.stream.reason}` : ''}
        </span>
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

function detectBrowserCapabilities(): { vcodecs: string[]; acodecs: string[]; maxRes: number } {
  if (typeof document === 'undefined') {
    return { vcodecs: ['h264'], acodecs: ['aac', 'mp3'], maxRes: 0 };
  }
  const v = document.createElement('video');
  const vcodecs: string[] = [];
  if (v.canPlayType('video/mp4; codecs="avc1.640028"') !== '') vcodecs.push('h264');
  if (v.canPlayType('video/mp4; codecs="hvc1.1.6.L120.90"') !== '' || v.canPlayType('video/mp4; codecs="hev1.1.6.L120.90"') !== '') vcodecs.push('hevc');
  if (v.canPlayType('video/webm; codecs="vp9"') !== '') vcodecs.push('vp9');
  if (v.canPlayType('video/mp4; codecs="av01.0.08M.08"') !== '') vcodecs.push('av1');
  if (vcodecs.length === 0) vcodecs.push('h264');

  const acodecs: string[] = [];
  if (v.canPlayType('audio/mp4; codecs="mp4a.40.2"') !== '') acodecs.push('aac');
  if (v.canPlayType('audio/mpeg') !== '') acodecs.push('mp3');
  if (v.canPlayType('audio/webm; codecs="opus"') !== '') acodecs.push('opus');
  if (v.canPlayType('audio/mp4; codecs="ac-3"') !== '') acodecs.push('ac3');
  if (v.canPlayType('audio/mp4; codecs="ec-3"') !== '') acodecs.push('eac3');
  if (acodecs.length === 0) acodecs.push('aac', 'mp3');

  const dpr = typeof window !== 'undefined' ? window.devicePixelRatio || 1 : 1;
  const maxDim = typeof window !== 'undefined' && window.screen ? Math.round(Math.min(window.screen.width, window.screen.height) * dpr) : 0;
  return { vcodecs, acodecs, maxRes: maxDim >= 2160 ? 2160 : maxDim >= 1080 ? 1080 : 0 };
}

export default function WatchPage() {
  return (
    <Suspense fallback={<main style={{ padding: '2rem' }}>Cargando reproductor...</main>}>
      <WatchContent />
    </Suspense>
  );
}
