'use client';

import { useEffect, useRef, useState } from 'react';
import { useParams, useRouter } from 'next/navigation';
import Hls from 'hls.js';
import { apiFetch } from '@/lib/api';
import type { StreamResponse } from '@/lib/types';

export default function WatchPage() {
  const params = useParams<{ itemId: string }>();
  const router = useRouter();
  const videoRef = useRef<HTMLVideoElement | null>(null);
  const [streamData, setStreamData] = useState<StreamResponse['data'] | null>(null);
  const [error, setError] = useState('');

  useEffect(() => {
    apiFetch<StreamResponse>(`/api/stream/${params.itemId}`)
      .then((res) => setStreamData(res.data))
      .catch((err) => setError(err instanceof Error ? err.message : 'No autorizado'));
  }, [params.itemId]);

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
          jellyfin_item_id: streamData.media.jellyfin_item_id,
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
  }, [streamData]);

  if (error) {
    return (
      <main style={{ padding: '2rem' }}>
        <p style={{ color: '#ff6b6b' }}>{error}</p>
        <button className="btn-secondary" onClick={() => router.push('/browse')}>Volver</button>
      </main>
    );
  }

  if (!streamData) return <main style={{ padding: '2rem' }}>Cargando stream desde R2...</main>;

  return (
    <main style={{ maxWidth: 1000, margin: '0 auto', padding: '1.5rem' }}>
      <button className="btn-secondary" onClick={() => router.push('/browse')} style={{ marginBottom: '1rem' }}>
        ← Volver al catálogo
      </button>
      <h1 style={{ marginTop: 0 }}>{streamData.media.title}</h1>
      <video ref={videoRef} controls autoPlay style={{ width: '100%', borderRadius: 10, background: '#000' }} />
      <p style={{ color: '#999', fontSize: '0.85rem' }}>
        R2 Key: <code>{streamData.stream.r2_key}</code>
      </p>
    </main>
  );
}
