'use client';

import { useCallback, useEffect, useMemo, useState } from 'react';
import { useParams, useRouter } from 'next/navigation';
import { ApiError, apiFetch, buildLoginRedirectUrl } from '@/lib/api';
import type { EpisodeItem, MediaDetailResponse, MediaItem } from '@/lib/types';
import { Navbar } from '@/components/Navbar';
import { MediaCarouselRow } from '@/components/MediaCarouselRow';
import { Badge, Button, CatalogRowSkeleton, Footer, HeroSkeleton, useToast } from '@/components/ui';

function formatTime(secs: number): string {
  if (!secs || secs <= 0) return '0:00';
  const h = Math.floor(secs / 3600);
  const m = Math.floor((secs % 3600) / 60);
  const s = Math.floor(secs % 60);
  if (h > 0) return `${h}:${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}`;
  return `${m}:${String(s).padStart(2, '0')}`;
}

export default function MediaDetailPage() {
  const params = useParams<{ itemId: string }>();
  const router = useRouter();
  const toast = useToast();

  const [detail, setDetail] = useState<MediaDetailResponse['data'] | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [selectedSeason, setSelectedSeason] = useState(1);

  const loadDetail = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      const res = await apiFetch<MediaDetailResponse>(`/api/media/${params.itemId}`);
      setDetail(res.data);
      if (res.data.episodes?.length > 0) {
        setSelectedSeason(res.data.episodes[0].season || 1);
      }
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        router.replace(buildLoginRedirectUrl(`/media/${params.itemId}`));
        return;
      }
      setError(err instanceof Error ? err.message : 'No se pudo cargar el detalle.');
    } finally {
      setLoading(false);
    }
  }, [params.itemId, router]);

  useEffect(() => {
    loadDetail();
  }, [loadDetail]);

  const episodes = detail?.episodes ?? [];
  const availableSeasons = useMemo(() => {
    const set = new Set(episodes.map((ep) => ep.season || 1));
    return Array.from(set).sort((a, b) => a - b);
  }, [episodes]);

  const seasonEpisodes = useMemo(() => {
    if (availableSeasons.length <= 1) return episodes;
    return episodes.filter((ep) => (ep.season || 1) === selectedSeason);
  }, [episodes, availableSeasons, selectedSeason]);

  async function toggleMyList(item: MediaItem) {
    const profileId = localStorage.getItem('videotv_profile_id');
    if (!profileId) return;
    try {
      const res = await apiFetch<{ in_my_list: boolean }>('/api/my-list/toggle', {
        method: 'POST',
        body: JSON.stringify({ profile_id: profileId, jellyfin_item_id: item.jellyfin_item_id }),
      });
      toast.success(res.in_my_list ? `"${item.title}" añadido a Mi Lista` : `"${item.title}" quitado de Mi Lista`);
      if (detail && item.jellyfin_item_id === detail.media.jellyfin_item_id) {
        setDetail({ ...detail, in_my_list: res.in_my_list });
      }
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'No se pudo actualizar Mi Lista');
    }
  }

  function playEpisode(ep?: EpisodeItem) {
    if (!detail) return;
    if (ep) {
      router.push(`/watch/${detail.media.jellyfin_item_id}?episode_id=${ep.jellyfin_item_id}`);
      return;
    }
    router.push(`/watch/${detail.media.jellyfin_item_id}`);
  }

  if (loading) {
    return (
      <div style={{ minHeight: '100vh', display: 'flex', flexDirection: 'column' }}>
        <Navbar />
        <HeroSkeleton />
        <CatalogRowSkeleton />
        <Footer />
      </div>
    );
  }

  if (error || !detail) {
    return (
      <div style={{ minHeight: '100vh', display: 'flex', flexDirection: 'column' }}>
        <Navbar />
        <main style={{ flex: 1, display: 'grid', placeItems: 'center', padding: '6rem 1.5rem 2rem' }}>
          <div className="vtv-card" style={{ maxWidth: 460, textAlign: 'center', display: 'grid', gap: '0.9rem' }}>
            <h1 style={{ margin: 0 }}>{error || 'Contenido no disponible'}</h1>
            <div style={{ display: 'flex', justifyContent: 'center', gap: '0.6rem' }}>
              <Button variant="secondary" onClick={() => router.back()}>
                ← Volver
              </Button>
              <Button onClick={loadDetail}>Reintentar</Button>
            </div>
          </div>
        </main>
        <Footer />
      </div>
    );
  }

  const { media, duration_seconds, resolution, in_my_list, progress, similar } = detail;
  const backdrop =
    media.backdrop_image_url ||
    media.primary_image_url ||
    'https://images.unsplash.com/photo-1518709268805-4e9042af9f23?auto=format&fit=crop&w=1920&q=80';
  const resumeLabel = progress?.position_seconds > 15 ? `Continuar (${formatTime(progress.position_seconds)})` : 'Reproducir';

  return (
    <div style={{ minHeight: '100vh', display: 'flex', flexDirection: 'column' }}>
      <Navbar />

      <section className="vtv-hero" style={{ backgroundImage: `url("${backdrop}")`, minHeight: '62vh' }}>
        <div className="vtv-hero-vignette" />
        <div className="vtv-hero-content">
          <div style={{ display: 'flex', gap: '0.5rem', flexWrap: 'wrap', alignItems: 'center' }}>
            <Badge tone={media.is_adult ? 'rose' : media.type === 'Series' ? 'teal' : 'amber'}>
              {media.is_adult ? 'ADULTOS +18' : media.type === 'Series' ? 'SERIE' : 'PELÍCULA'}
            </Badge>
            {media.year && <Badge tone="slate">{media.year}</Badge>}
            {media.rating && <Badge tone="slate">{media.rating}</Badge>}
            {resolution && <Badge tone="teal">{resolution}</Badge>}
            {duration_seconds && duration_seconds > 0 && (
              <Badge tone="slate">{Math.max(1, Math.round(duration_seconds / 60))} min</Badge>
            )}
          </div>

          <h1 className="vtv-hero-title">{media.title}</h1>
          <p className="vtv-hero-overview" style={{ WebkitLineClamp: 6 }}>
            {media.overview || 'Sin descripción disponible.'}
          </p>

          {media.genres?.length > 0 && (
            <div style={{ display: 'flex', gap: '0.45rem', flexWrap: 'wrap', marginBottom: '1.25rem' }}>
              {media.genres.map((g) => (
                <Badge key={g} tone="slate">
                  {g}
                </Badge>
              ))}
            </div>
          )}

          <div style={{ display: 'flex', gap: '0.75rem', flexWrap: 'wrap' }}>
            <Button variant="primary" size="lg" onClick={() => playEpisode(seasonEpisodes[0])}>
              ▶ {media.type === 'Series' && seasonEpisodes[0] ? `Reproducir T${seasonEpisodes[0].season}·E${seasonEpisodes[0].episode}` : resumeLabel}
            </Button>
            <Button variant="secondary" size="lg" onClick={() => toggleMyList(media)}>
              {in_my_list ? '✓ En Mi Lista' : '+ Añadir a Mi Lista'}
            </Button>
            <Button variant="ghost" size="lg" onClick={() => router.back()}>
              ← Volver
            </Button>
          </div>
        </div>
      </section>

      <main style={{ flex: 1, padding: '2rem 0 3rem', display: 'grid', gap: '2rem' }}>
        {media.type === 'Series' && episodes.length > 0 && (
          <section style={{ padding: '0 4%' }}>
            <div className="vtv-card" style={{ display: 'grid', gap: '1rem' }}>
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: '0.75rem' }}>
                <h2 style={{ margin: 0, fontSize: '1.25rem', display: 'flex', alignItems: 'center', gap: '0.55rem' }}>
                  <span>Capítulos</span>
                  <Badge tone="teal">{seasonEpisodes.length}</Badge>
                </h2>
                {availableSeasons.length > 1 ? (
                  <select
                    className="vtv-input"
                    aria-label="Seleccionar temporada"
                    style={{ width: 'auto' }}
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

              <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(280px, 1fr))', gap: '0.75rem' }}>
                {seasonEpisodes.map((ep) => (
                  <button
                    key={ep.jellyfin_item_id}
                    type="button"
                    onClick={() => playEpisode(ep)}
                    style={{
                      textAlign: 'left',
                      padding: '0.9rem 1rem',
                      borderRadius: 12,
                      background: 'rgba(7, 11, 20, 0.72)',
                      border: '1px solid var(--vtv-border)',
                      color: 'var(--vtv-text)',
                      cursor: 'pointer',
                      display: 'flex',
                      alignItems: 'center',
                      justifyContent: 'space-between',
                      gap: '0.75rem',
                    }}
                  >
                    <div style={{ minWidth: 0 }}>
                      <div style={{ fontWeight: 700, display: 'flex', gap: '0.45rem', alignItems: 'center' }}>
                        <span style={{ color: 'var(--vtv-amber-bright)' }}>
                          T{ep.season}·E{ep.episode}
                        </span>
                        <span style={{ whiteSpace: 'nowrap', overflow: 'hidden', textOverflow: 'ellipsis' }}>
                          {ep.title}
                        </span>
                      </div>
                      {ep.duration_seconds ? (
                        <div style={{ fontSize: '0.78rem', color: 'var(--vtv-text-muted)', marginTop: 4 }}>
                          {Math.max(1, Math.round(ep.duration_seconds / 60))} min
                        </div>
                      ) : null}
                    </div>
                    <span className="vtv-circle-btn vtv-btn-primary">▶</span>
                  </button>
                ))}
              </div>
            </div>
          </section>
        )}

        {similar.length > 0 && (
          <MediaCarouselRow
            title="Contenido similar"
            entries={similar.map((item) => ({ media: item }))}
            myListIds={in_my_list ? [media.jellyfin_item_id] : []}
            onPlay={(item) => router.push(`/watch/${item.jellyfin_item_id}`)}
            onSelect={(item) => router.push(`/media/${item.jellyfin_item_id}`)}
            onToggleList={toggleMyList}
          />
        )}
      </main>

      <Footer />
    </div>
  );
}
