'use client';

import { useCallback, useEffect, useMemo, useState } from 'react';
import Link from 'next/link';
import { useRouter } from 'next/navigation';
import { ApiError, apiFetch, buildLoginRedirectUrl } from '@/lib/api';
import type { EpisodeItem, HomeResponse, MediaItem } from '@/lib/types';
import { Navbar, type BrowseCategory } from '@/components/Navbar';
import { MediaCarouselRow } from '@/components/MediaCarouselRow';
import { MediaDetailModal } from '@/components/MediaDetailModal';
import { Badge, Button, CatalogRowSkeleton, Footer, HeroSkeleton, useToast } from '@/components/ui';

export default function BrowsePage() {
  const router = useRouter();
  const toast = useToast();

  const [home, setHome] = useState<HomeResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [heroIdx, setHeroIdx] = useState(0);
  const [searchQuery, setSearchQuery] = useState('');
  const [activeCategory, setActiveCategory] = useState<BrowseCategory>('all');
  const [selectedMedia, setSelectedMedia] = useState<MediaItem | null>(null);

  const loadHome = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      const res = await apiFetch<HomeResponse>('/api/home');
      setHome(res);
      if (res.profile?.is_kids) {
        document.documentElement.setAttribute('data-theme', 'kids');
      } else {
        document.documentElement.removeAttribute('data-theme');
      }
    } catch (err) {
      if (err instanceof ApiError && err.code === 'profile_required') {
        router.replace('/profiles');
        return;
      }
      if (err instanceof ApiError && (err.status === 401 || err.status === 403)) {
        router.replace(buildLoginRedirectUrl('/browse'));
        return;
      }
      setError(err instanceof Error ? err.message : 'No se pudo cargar el catálogo.');
    } finally {
      setLoading(false);
    }
  }, [router]);

  useEffect(() => {
    loadHome();
    return () => {
      document.documentElement.removeAttribute('data-theme');
    };
  }, [loadHome]);

  const canViewMovies = home?.catalog_permissions ? home.catalog_permissions.movies : true;
  const canViewSeries = home?.catalog_permissions ? home.catalog_permissions.series : true;
  const canViewAdult = Boolean(home?.catalog_permissions?.adult) && !home?.profile?.is_kids;

  useEffect(() => {
    if (activeCategory === 'adult' && !canViewAdult) setActiveCategory('all');
    if (activeCategory === 'movies' && !canViewMovies) setActiveCategory('all');
    if (activeCategory === 'series' && !canViewSeries) setActiveCategory('all');
  }, [activeCategory, canViewAdult, canViewMovies, canViewSeries]);

  const featured = home?.data.featured ?? [];
  const heroItem = featured[heroIdx % Math.max(featured.length, 1)];

  const allSearchableItems = useMemo(() => {
    if (!home) return [];
    return [
      ...(home.data.featured ?? []),
      ...(home.data.movies ?? []),
      ...(home.data.series ?? []),
      ...(home.data.adult ?? []),
    ];
  }, [home]);

  const filterList = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    return (items: MediaItem[]) => {
      if (!q) return items;
      return items.filter(
        (m) =>
          m.title.toLowerCase().includes(q) ||
          (m.genres || []).some((g) => g.toLowerCase().includes(q))
      );
    };
  }, [searchQuery]);

  async function toggleMyList(item: MediaItem) {
    if (!home) return;
    try {
      const res = await apiFetch<{ in_my_list: boolean }>('/api/my-list/toggle', {
        method: 'POST',
        body: JSON.stringify({ profile_id: home.profile.id, jellyfin_item_id: item.jellyfin_item_id }),
      });
      toast.success(res.in_my_list ? `"${item.title}" añadido a Mi Lista` : `"${item.title}" quitado de Mi Lista`);
      const updated = await apiFetch<HomeResponse>('/api/home');
      setHome(updated);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'No se pudo actualizar Mi Lista');
    }
  }

  function playMedia(item: MediaItem, episode?: EpisodeItem) {
    if (episode && episode.jellyfin_item_id) {
      router.push(`/watch/${item.jellyfin_item_id}?episode_id=${episode.jellyfin_item_id}`);
      return;
    }
    router.push(`/watch/${item.jellyfin_item_id}`);
  }

  if (loading && !home) {
    return (
      <div style={{ minHeight: '100vh', display: 'flex', flexDirection: 'column' }}>
        <Navbar />
        <HeroSkeleton />
        <CatalogRowSkeleton />
        <CatalogRowSkeleton />
        <Footer />
      </div>
    );
  }

  if (error && !home) {
    return (
      <div style={{ minHeight: '100vh', display: 'flex', flexDirection: 'column' }}>
        <Navbar />
        <main style={{ flex: 1, display: 'grid', placeItems: 'center', padding: '6rem 1.5rem 2rem' }}>
          <div className="vtv-card" style={{ maxWidth: 460, textAlign: 'center', display: 'grid', gap: '0.9rem' }}>
            <h1 style={{ margin: 0, fontSize: '1.35rem' }}>No pudimos cargar tu catálogo</h1>
            <p style={{ margin: 0, color: 'var(--vtv-text-muted)' }}>{error}</p>
            <div style={{ display: 'flex', justifyContent: 'center', gap: '0.6rem' }}>
              <Button onClick={loadHome}>Reintentar</Button>
              <Button variant="secondary" onClick={() => router.push('/login')}>
                Ir a iniciar sesión
              </Button>
            </div>
          </div>
        </main>
        <Footer />
      </div>
    );
  }

  if (!home) return null;

  const heroBackdrop =
    heroItem?.backdrop_image_url ||
    heroItem?.primary_image_url ||
    'https://images.unsplash.com/photo-1518709268805-4e9042af9f23?auto=format&fit=crop&w=1920&q=80';

  const heroInList = heroItem ? home.my_list_ids.includes(heroItem.jellyfin_item_id) : false;
  const adultItems = home.data.adult ?? [];
  const trendingItems = home.data.trending ?? [];
  const newestItems = home.data.newest ?? [];
  const recommendedItems = home.data.recommended ?? [];
  const isKids = Boolean(home.profile.is_kids);

  const hasSearchResults =
    !searchQuery.trim() ||
    filterList(allSearchableItems).length > 0;

  return (
    <div style={{ minHeight: '100vh', display: 'flex', flexDirection: 'column' }}>
      <Navbar
        profile={home.profile}
        username={home.user?.username}
        isAdmin={Boolean(home.is_admin)}
        catalogPermissions={home.catalog_permissions}
        searchQuery={searchQuery}
        onSearchChange={setSearchQuery}
        searchableItems={allSearchableItems}
        onSelectSuggestion={(item) => setSelectedMedia(item)}
        activeCategory={activeCategory}
        onCategoryChange={setActiveCategory}
      />

      {heroItem && activeCategory === 'all' && !searchQuery && (
        <section className="vtv-hero" style={{ backgroundImage: `url("${heroBackdrop}")` }}>
          <div className="vtv-hero-vignette" />
          <div className="vtv-hero-content">
            <div style={{ display: 'flex', alignItems: 'center', gap: '0.5rem', flexWrap: 'wrap' }}>
              <Badge tone={heroItem.is_adult ? 'rose' : heroItem.type === 'Series' ? 'teal' : 'amber'}>
                {heroItem.is_adult
                  ? 'ADULTOS +18'
                  : heroItem.type === 'Series'
                    ? 'SERIE DESTACADA'
                    : 'PELÍCULA DESTACADA'}
              </Badge>
              {heroItem.year && <Badge tone="slate">{heroItem.year}</Badge>}
              {heroItem.rating && <Badge tone="slate">{heroItem.rating}</Badge>}
              {isKids && <Badge tone="kids">MODO KIDS</Badge>}
            </div>

            <h1 className="vtv-hero-title">{heroItem.title}</h1>
            <p className="vtv-hero-overview">{heroItem.overview || 'Disponible en streaming directo de alta velocidad desde Cloudflare R2.'}</p>

            <div style={{ display: 'flex', gap: '0.75rem', flexWrap: 'wrap' }}>
              <Button variant="primary" size="lg" onClick={() => playMedia(heroItem)}>
                ▶ Reproducir
              </Button>
              <Button variant="secondary" size="lg" onClick={() => setSelectedMedia(heroItem)}>
                ℹ Más información
              </Button>
              <Button variant="secondary" size="lg" onClick={() => toggleMyList(heroItem)}>
                {heroInList ? '✓ En Mi Lista' : '+ Mi Lista'}
              </Button>
            </div>

            {featured.length > 1 && (
              <div style={{ display: 'flex', gap: '0.5rem', marginTop: '1.5rem' }}>
                {featured.map((f, idx) => (
                  <button
                    key={f.jellyfin_item_id}
                    type="button"
                    aria-label={`Destacado ${idx + 1}: ${f.title}`}
                    onClick={() => setHeroIdx(idx)}
                    style={{
                      border: 'none',
                      borderRadius: 999,
                      height: 6,
                      width: idx === heroIdx ? 36 : 14,
                      background: idx === heroIdx ? 'var(--vtv-amber-bright)' : 'rgba(148, 163, 184, 0.35)',
                      cursor: 'pointer',
                      transition: 'all 0.25s ease',
                    }}
                  />
                ))}
              </div>
            )}
          </div>
        </section>
      )}

      <main
        className="vtv-catalog"
        style={{
          flex: 1,
          marginTop: activeCategory !== 'all' || searchQuery ? 92 : undefined,
        }}
      >
        {!hasSearchResults && (
          <div style={{ padding: '2rem 4%' }}>
            <div className="vtv-card" style={{ textAlign: 'center', padding: '2.5rem 1.5rem' }}>
              <h2 style={{ margin: '0 0 0.4rem' }}>Sin resultados para &ldquo;{searchQuery}&rdquo;</h2>
              <p style={{ margin: '0 0 1rem', color: 'var(--vtv-text-muted)' }}>
                Prueba con otro título, género o limpia la búsqueda.
              </p>
              <Button variant="secondary" onClick={() => setSearchQuery('')}>
                Limpiar búsqueda
              </Button>
            </div>
          </div>
        )}

        {(activeCategory === 'all' || activeCategory === 'mylist') && (
          <MediaCarouselRow
            title="Continuar viendo"
            entries={home.data.continue_watching
              .filter((c) => filterList([c.item]).length > 0)
              .map((c) => ({ media: c.item, percentage: c.percentage }))}
            myListIds={home.my_list_ids}
            isContinueWatching
            onPlay={playMedia}
            onSelect={setSelectedMedia}
            onToggleList={toggleMyList}
          />
        )}

        {(activeCategory === 'all' || activeCategory === 'mylist') && (
          <MediaCarouselRow
            title="Mi Lista"
            entries={filterList(home.data.my_list).map((media) => ({ media }))}
            myListIds={home.my_list_ids}
            onPlay={playMedia}
            onSelect={setSelectedMedia}
            onToggleList={toggleMyList}
          />
        )}

        {activeCategory === 'all' && !isKids && (
          <>
            <MediaCarouselRow
              title="Tendencias"
              entries={filterList(trendingItems).map((media) => ({ media }))}
              myListIds={home.my_list_ids}
              onPlay={playMedia}
              onSelect={setSelectedMedia}
              onToggleList={toggleMyList}
            />
            <MediaCarouselRow
              title="Nuevos en VideoTV"
              entries={filterList(newestItems).map((media) => ({ media }))}
              myListIds={home.my_list_ids}
              onPlay={playMedia}
              onSelect={setSelectedMedia}
              onToggleList={toggleMyList}
            />
            <MediaCarouselRow
              title="Recomendados para ti"
              entries={filterList(recommendedItems).map((media) => ({ media }))}
              myListIds={home.my_list_ids}
              onPlay={playMedia}
              onSelect={setSelectedMedia}
              onToggleList={toggleMyList}
            />
          </>
        )}

        {canViewMovies && (activeCategory === 'all' || activeCategory === 'movies') && (
          <MediaCarouselRow
            title="Películas"
            entries={filterList(home.data.movies).map((media) => ({ media }))}
            myListIds={home.my_list_ids}
            onPlay={playMedia}
            onSelect={setSelectedMedia}
            onToggleList={toggleMyList}
          />
        )}

        {canViewSeries && (activeCategory === 'all' || activeCategory === 'series') && (
          <MediaCarouselRow
            title="Series"
            entries={filterList(home.data.series).map((media) => ({ media }))}
            myListIds={home.my_list_ids}
            onPlay={playMedia}
            onSelect={setSelectedMedia}
            onToggleList={toggleMyList}
          />
        )}

        {canViewAdult && (activeCategory === 'all' || activeCategory === 'adult') && (
          <MediaCarouselRow
            title="Catálogo Adultos (+18)"
            entries={filterList(adultItems).map((media) => ({ media }))}
            myListIds={home.my_list_ids}
            onPlay={playMedia}
            onSelect={setSelectedMedia}
            onToggleList={toggleMyList}
          />
        )}

        {activeCategory === 'adult' && canViewAdult && filterList(adultItems).length === 0 && (
          <div style={{ padding: '2rem 4%', color: 'var(--vtv-text-muted)' }}>
            No hay videos en el catálogo Adultos (+18) todavía.
          </div>
        )}

        {activeCategory === 'mylist' && filterList(home.data.my_list).length === 0 && (
          <div style={{ padding: '2rem 4%' }}>
            <div className="vtv-card" style={{ textAlign: 'center', padding: '2rem' }}>
              <h3 style={{ margin: '0 0 0.4rem' }}>Tu lista está vacía</h3>
              <p style={{ margin: '0 0 1rem', color: 'var(--vtv-text-muted)' }}>
                Pulsa el botón <strong>+</strong> en cualquier película o serie para guardarla aquí.
              </p>
              <Button variant="secondary" onClick={() => setActiveCategory('all')}>
                Explorar catálogo
              </Button>
            </div>
          </div>
        )}

        {activeCategory === 'all' &&
          home.data.genres.map((g) => (
            <MediaCarouselRow
              key={g.genre}
              title={g.genre}
              entries={filterList(g.items).map((media) => ({ media }))}
              myListIds={home.my_list_ids}
              onPlay={playMedia}
              onSelect={setSelectedMedia}
              onToggleList={toggleMyList}
            />
          ))}

        {allSearchableItems.length === 0 && (
          <div style={{ padding: '3rem 4%' }}>
            <div className="vtv-card" style={{ textAlign: 'center', padding: '2.5rem' }}>
              <h2 style={{ margin: '0 0 0.5rem' }}>Aún no hay contenido en el catálogo</h2>
              <p style={{ margin: '0 0 1rem', color: 'var(--vtv-text-muted)' }}>
                Sube videos o escanea tu bucket de Cloudflare R2 desde el panel administrador.
              </p>
              {home.is_admin && (
                <Link href="/admin/upload" className="vtv-btn vtv-btn-primary vtv-btn-md">
                  Ir a Admin R2
                </Link>
              )}
            </div>
          </div>
        )}
      </main>

      <MediaDetailModal
        media={selectedMedia}
        inMyList={selectedMedia ? home.my_list_ids.includes(selectedMedia.jellyfin_item_id) : false}
        onClose={() => setSelectedMedia(null)}
        onPlay={playMedia}
        onToggleList={toggleMyList}
      />

      <Footer />
    </div>
  );
}
