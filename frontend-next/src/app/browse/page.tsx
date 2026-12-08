'use client';

import { useEffect, useMemo, useState } from 'react';
import { useRouter } from 'next/navigation';
import { apiFetch } from '@/lib/api';
import type { EpisodeItem, HomeResponse, MediaItem } from '@/lib/types';
import { Navbar, type BrowseCategory } from '@/components/Navbar';
import { MediaCarouselRow } from '@/components/MediaCarouselRow';
import { MediaDetailModal } from '@/components/MediaDetailModal';

export default function BrowsePage() {
  const router = useRouter();
  const [home, setHome] = useState<HomeResponse | null>(null);
  const [error, setError] = useState('');
  const [heroIdx, setHeroIdx] = useState(0);
  const [searchQuery, setSearchQuery] = useState('');
  const [activeCategory, setActiveCategory] = useState<BrowseCategory>('all');
  const [selectedMedia, setSelectedMedia] = useState<MediaItem | null>(null);

  useEffect(() => {
    apiFetch<HomeResponse>('/api/home')
      .then((res) => {
        setHome(res);
      })
      .catch((err) => {
        setError(err instanceof Error ? err.message : 'Error');
        router.replace('/login');
      });
  }, [router]);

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
    await apiFetch('/api/my-list/toggle', {
      method: 'POST',
      body: JSON.stringify({ profile_id: home.profile.id, jellyfin_item_id: item.jellyfin_item_id }),
    });
    const updated = await apiFetch<HomeResponse>('/api/home');
    setHome(updated);
  }

  function playMedia(item: MediaItem, episode?: EpisodeItem) {
    if (episode && episode.jellyfin_item_id) {
      router.push(`/watch/${item.jellyfin_item_id}?episode_id=${episode.jellyfin_item_id}`);
      return;
    }
    router.push(`/watch/${item.jellyfin_item_id}`);
  }

  if (error) return <main style={{ padding: '2rem' }}>{error}</main>;
  if (!home) {
    return (
      <main style={{ minHeight: '100vh', display: 'grid', placeItems: 'center' }}>
        <div style={{ color: '#aaa' }}>Sincronizando catálogo multimedia de VideoTV...</div>
      </main>
    );
  }

  const heroBackdrop =
    heroItem?.backdrop_image_url ||
    heroItem?.primary_image_url ||
    'https://images.unsplash.com/photo-1518709268805-4e9042af9f23?auto=format&fit=crop&w=1920&q=80';

  const heroInList = heroItem ? home.my_list_ids.includes(heroItem.jellyfin_item_id) : false;
  const adultItems = home.data.adult ?? [];

  return (
    <div style={{ minHeight: '100vh', background: 'var(--videotv-bg)' }}>
      <Navbar
        profile={home.profile}
        isAdmin={Boolean(home.is_admin)}
        catalogPermissions={home.catalog_permissions}
        searchQuery={searchQuery}
        onSearchChange={setSearchQuery}
        activeCategory={activeCategory}
        onCategoryChange={setActiveCategory}
      />

      {heroItem && activeCategory === 'all' && !searchQuery && (
        <section className="hero-banner" style={{ backgroundImage: `url("${heroBackdrop}")` }}>
          <div className="hero-vignette" />
          <div className="hero-content">
            <div style={{ display: 'flex', alignItems: 'center', gap: '0.5rem', marginBottom: '0.5rem' }}>
              <span className="badge badge-red" style={{ letterSpacing: 1 }}>
                {heroItem.is_adult
                  ? 'ADULTOS +18'
                  : heroItem.type === 'Series'
                    ? 'SERIE DESTACADA'
                    : 'PELÍCULA DESTACADA'}
              </span>
              {heroItem.year && <span className="badge badge-dark">{heroItem.year}</span>}
              {heroItem.rating && <span className="badge badge-dark">{heroItem.rating}</span>}
            </div>

            <h1 className="hero-title">{heroItem.title}</h1>
            <p className="hero-overview">{heroItem.overview}</p>

            <div style={{ display: 'flex', gap: '0.75rem', flexWrap: 'wrap' }}>
              <button className="btn-videotv-red" onClick={() => playMedia(heroItem)}>
                ▶ Reproducir
              </button>
              <button className="btn-videotv-glass" onClick={() => setSelectedMedia(heroItem)}>
                ℹ Más información
              </button>
              <button className="btn-videotv-glass" onClick={() => toggleMyList(heroItem)}>
                {heroInList ? '✓ Mi Lista' : '+ Mi Lista'}
              </button>
            </div>

            {featured.length > 1 && (
              <div style={{ display: 'flex', gap: '0.5rem', marginTop: '1.4rem' }}>
                {featured.map((f, idx) => (
                  <button
                    key={f.jellyfin_item_id}
                    type="button"
                    onClick={() => setHeroIdx(idx)}
                    style={{
                      border: 'none',
                      borderRadius: 999,
                      height: 5,
                      width: idx === heroIdx ? 32 : 12,
                      background: idx === heroIdx ? '#e50914' : 'rgba(255,255,255,0.35)',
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

      <main className="catalog-section" style={activeCategory !== 'all' || searchQuery ? { marginTop: 84 } : undefined}>
        {(activeCategory === 'all' || activeCategory === 'mylist') && (
          <MediaCarouselRow
            title="Seguir viendo"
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
          <div style={{ padding: '2rem 4%', color: '#aaa' }}>
            No hay videos en el catálogo Adultos (+18) todavía.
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
      </main>

      <MediaDetailModal
        media={selectedMedia}
        inMyList={selectedMedia ? home.my_list_ids.includes(selectedMedia.jellyfin_item_id) : false}
        onClose={() => setSelectedMedia(null)}
        onPlay={playMedia}
        onToggleList={toggleMyList}
      />
    </div>
  );
}
