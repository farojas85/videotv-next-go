'use client';

import { useEffect, useState } from 'react';
import Link from 'next/link';
import { useRouter } from 'next/navigation';
import type { CatalogPermissions, Profile } from '@/lib/types';

export type BrowseCategory = 'all' | 'movies' | 'series' | 'adult' | 'mylist';

interface NavbarProps {
  profile?: Profile | null;
  isAdmin?: boolean;
  catalogPermissions?: CatalogPermissions;
  searchQuery?: string;
  onSearchChange?: (q: string) => void;
  activeCategory?: BrowseCategory;
  onCategoryChange?: (cat: BrowseCategory) => void;
}

export function Navbar({
  profile,
  isAdmin = false,
  catalogPermissions,
  searchQuery = '',
  onSearchChange,
  activeCategory = 'all',
  onCategoryChange,
}: NavbarProps) {
  const router = useRouter();
  const [scrolled, setScrolled] = useState(false);

  useEffect(() => {
    const onScroll = () => setScrolled(window.scrollY > 30);
    window.addEventListener('scroll', onScroll, { passive: true });
    return () => window.removeEventListener('scroll', onScroll);
  }, []);

  const showMovies = catalogPermissions ? catalogPermissions.movies : true;
  const showSeries = catalogPermissions ? catalogPermissions.series : true;
  const showAdult = Boolean(catalogPermissions?.adult) && !profile?.is_kids;

  return (
    <header className={`videotv-navbar ${scrolled ? 'scrolled' : ''}`}>
      <div style={{ display: 'flex', alignItems: 'center', gap: '2rem', flexWrap: 'wrap' }}>
        <Link href="/browse" className="videotv-logo">
          VideoTV
        </Link>
        {onCategoryChange && (
          <nav className="nav-links">
            <button
              className={`nav-link-btn ${activeCategory === 'all' ? 'active' : ''}`}
              onClick={() => onCategoryChange('all')}
            >
              Inicio
            </button>
            {showMovies && (
              <button
                className={`nav-link-btn ${activeCategory === 'movies' ? 'active' : ''}`}
                onClick={() => onCategoryChange('movies')}
              >
                Películas
              </button>
            )}
            {showSeries && (
              <button
                className={`nav-link-btn ${activeCategory === 'series' ? 'active' : ''}`}
                onClick={() => onCategoryChange('series')}
              >
                Series
              </button>
            )}
            {showAdult && (
              <button
                className={`nav-link-btn ${activeCategory === 'adult' ? 'active' : ''}`}
                style={{
                  color: activeCategory === 'adult' ? '#ff4d5a' : '#ff8a92',
                  fontWeight: 700,
                }}
                onClick={() => onCategoryChange('adult')}
              >
                Adultos +18
              </button>
            )}
            <button
              className={`nav-link-btn ${activeCategory === 'mylist' ? 'active' : ''}`}
              onClick={() => onCategoryChange('mylist')}
            >
              Mi Lista
            </button>
            {isAdmin && (
              <>
                <Link href="/admin/upload" className="nav-link-btn">
                  Admin R2
                </Link>
                <Link href="/admin/users" className="nav-link-btn">
                  Usuarios
                </Link>
              </>
            )}
          </nav>
        )}
      </div>

      <div style={{ display: 'flex', alignItems: 'center', gap: '0.85rem' }}>
        {onSearchChange && (
          <input
            className="input"
            style={{ width: 200, padding: '0.4rem 0.7rem', fontSize: '0.85rem' }}
            placeholder="Buscar título o género..."
            value={searchQuery}
            onChange={(e) => onSearchChange(e.target.value)}
          />
        )}
        {profile && (
          <Link
            href="/profiles"
            style={{ display: 'flex', alignItems: 'center', gap: '0.5rem', fontSize: '0.88rem' }}
            title="Cambiar perfil"
          >
            <img
              src={profile.avatar_url || `https://api.dicebear.com/7.x/bottts/svg?seed=${profile.name}`}
              alt={profile.name}
              width={32}
              height={32}
              style={{ borderRadius: 6, objectFit: 'cover' }}
            />
            <span>{profile.name}</span>
          </Link>
        )}
        <button
          className="btn-secondary"
          style={{ padding: '0.38rem 0.75rem', fontSize: '0.82rem' }}
          onClick={() => {
            localStorage.clear();
            router.push('/login');
          }}
        >
          Salir
        </button>
      </div>
    </header>
  );
}
