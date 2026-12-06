'use client';

import { useEffect, useState } from 'react';
import Link from 'next/link';
import { useRouter } from 'next/navigation';
import type { Profile } from '@/lib/types';

interface NavbarProps {
  profile?: Profile | null;
  searchQuery?: string;
  onSearchChange?: (q: string) => void;
  activeCategory?: 'all' | 'movies' | 'series' | 'mylist';
  onCategoryChange?: (cat: 'all' | 'movies' | 'series' | 'mylist') => void;
}

export function Navbar({
  profile,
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

  return (
    <header className={`videotv-navbar ${scrolled ? 'scrolled' : ''}`}>
      <div style={{ display: 'flex', alignItems: 'center', gap: '2rem' }}>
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
            <button
              className={`nav-link-btn ${activeCategory === 'movies' ? 'active' : ''}`}
              onClick={() => onCategoryChange('movies')}
            >
              Películas
            </button>
            <button
              className={`nav-link-btn ${activeCategory === 'series' ? 'active' : ''}`}
              onClick={() => onCategoryChange('series')}
            >
              Series
            </button>
            <button
              className={`nav-link-btn ${activeCategory === 'mylist' ? 'active' : ''}`}
              onClick={() => onCategoryChange('mylist')}
            >
              Mi Lista
            </button>
            <Link href="/admin/upload" className="nav-link-btn">
              Admin R2
            </Link>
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
