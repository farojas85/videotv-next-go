'use client';

import { useEffect, useMemo, useRef, useState, FormEvent } from 'react';
import Image from 'next/image';
import Link from 'next/link';
import { useRouter } from 'next/navigation';
import { apiFetch } from '@/lib/api';
import type { CatalogPermissions, MediaItem, Profile } from '@/lib/types';
import { Badge, Button, Field, Input, Modal, VideoTVLogo, useToast } from '@/components/ui';

export type BrowseCategory = 'all' | 'movies' | 'series' | 'adult' | 'mylist';

interface NavbarProps {
  profile?: Profile | null;
  username?: string;
  isAdmin?: boolean;
  catalogPermissions?: CatalogPermissions;
  searchQuery?: string;
  onSearchChange?: (q: string) => void;
  searchableItems?: MediaItem[];
  onSelectSuggestion?: (item: MediaItem) => void;
  activeCategory?: BrowseCategory;
  onCategoryChange?: (cat: BrowseCategory) => void;
}

const RECENT_KEY = 'videotv_recent_searches';

export function Navbar({
  profile,
  username,
  isAdmin = false,
  catalogPermissions,
  searchQuery = '',
  onSearchChange,
  searchableItems = [],
  onSelectSuggestion,
  activeCategory = 'all',
  onCategoryChange,
}: NavbarProps) {
  const router = useRouter();
  const toast = useToast();
  const searchInputRef = useRef<HTMLInputElement | null>(null);
  const searchBoxRef = useRef<HTMLDivElement | null>(null);

  const [scrolled, setScrolled] = useState(false);
  const [localInput, setLocalInput] = useState(searchQuery);
  const [searchFocused, setSearchFocused] = useState(false);
  const [recentSearches, setRecentSearches] = useState<string[]>([]);
  const [userMenuOpen, setUserMenuOpen] = useState(false);

  // Kids exit PIN modal
  const [kidsExitOpen, setKidsExitOpen] = useState(false);
  const [kidsPin, setKidsPin] = useState('');
  const [kidsPinError, setKidsPinError] = useState('');
  const [verifyingKidsPin, setVerifyingKidsPin] = useState(false);

  useEffect(() => {
    setLocalInput(searchQuery);
  }, [searchQuery]);

  // Load recent searches
  useEffect(() => {
    try {
      const raw = localStorage.getItem(RECENT_KEY);
      if (raw) {
        const parsed = JSON.parse(raw) as string[];
        if (Array.isArray(parsed)) setRecentSearches(parsed.slice(0, 5));
      }
    } catch {
      // ignore
    }
  }, []);

  // Debounce search callback
  useEffect(() => {
    if (!onSearchChange) return;
    const t = window.setTimeout(() => {
      onSearchChange(localInput);
    }, 180);
    return () => window.clearTimeout(t);
  }, [localInput, onSearchChange]);

  // Scroll glassmorphism + "/" shortcut to focus search
  useEffect(() => {
    const onScroll = () => setScrolled(window.scrollY > 24);
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === '/' && !e.ctrlKey && !e.metaKey && !e.altKey) {
        const tag = (e.target as HTMLElement | null)?.tagName;
        if (tag !== 'INPUT' && tag !== 'TEXTAREA' && tag !== 'SELECT') {
          e.preventDefault();
          searchInputRef.current?.focus();
          setSearchFocused(true);
        }
      }
      if (e.key === 'Escape') {
        setSearchFocused(false);
        setUserMenuOpen(false);
      }
    };
    const onClickOutside = (e: MouseEvent) => {
      if (searchBoxRef.current && !searchBoxRef.current.contains(e.target as Node)) {
        setSearchFocused(false);
      }
    };

    window.addEventListener('scroll', onScroll, { passive: true });
    window.addEventListener('keydown', onKeyDown);
    window.addEventListener('mousedown', onClickOutside);
    return () => {
      window.removeEventListener('scroll', onScroll);
      window.removeEventListener('keydown', onKeyDown);
      window.removeEventListener('mousedown', onClickOutside);
    };
  }, []);

  function saveRecentSearch(term: string) {
    const clean = term.trim();
    if (clean.length < 2) return;
    const next = [clean, ...recentSearches.filter((x) => x.toLowerCase() !== clean.toLowerCase())].slice(0, 5);
    setRecentSearches(next);
    try {
      localStorage.setItem(RECENT_KEY, JSON.stringify(next));
    } catch {
      // ignore
    }
  }

  const suggestions = useMemo(() => {
    const q = localInput.trim().toLowerCase();
    if (!q) return [];
    const seen = new Set<string>();
    const out: MediaItem[] = [];
    for (const item of searchableItems) {
      if (seen.has(item.jellyfin_item_id)) continue;
      if (
        item.title.toLowerCase().includes(q) ||
        (item.genres || []).some((g) => g.toLowerCase().includes(q))
      ) {
        seen.add(item.jellyfin_item_id);
        out.push(item);
        if (out.length >= 6) break;
      }
    }
    return out;
  }, [localInput, searchableItems]);

  const isKids = Boolean(profile?.is_kids);
  const showMovies = catalogPermissions ? catalogPermissions.movies : true;
  const showSeries = catalogPermissions ? catalogPermissions.series : true;
  const showAdult = Boolean(catalogPermissions?.adult) && !isKids;

  function requestProfileSwitch() {
    setUserMenuOpen(false);
    if (isKids && profile) {
      setKidsPin('');
      setKidsPinError('');
      setKidsExitOpen(true);
      return;
    }
    router.push('/profiles');
  }

  async function confirmExitKids(e: FormEvent) {
    e.preventDefault();
    if (!profile) return;
    setVerifyingKidsPin(true);
    setKidsPinError('');
    try {
      const res = await apiFetch<{ token?: string }>(`/api/profiles/${profile.id}/verify-pin`, {
        method: 'POST',
        body: JSON.stringify({ pin: kidsPin, action: 'exit' }),
      });
      if (res.token) {
        localStorage.setItem('videotv_token', res.token);
      }
      localStorage.removeItem('videotv_profile_id');
      localStorage.removeItem('videotv_profile_is_kids');
      setKidsExitOpen(false);
      document.documentElement.removeAttribute('data-theme');
      toast.info('Saliendo del Modo Kids');
      router.push('/profiles');
    } catch (err) {
      setKidsPinError(err instanceof Error ? err.message : 'PIN incorrecto');
    } finally {
      setVerifyingKidsPin(false);
    }
  }

  return (
    <>
      <header className={`vtv-navbar ${scrolled ? 'scrolled' : ''}`}>
        <div style={{ display: 'flex', alignItems: 'center', gap: '1.5rem', flexWrap: 'wrap' }}>
          <Link href="/browse" aria-label="Inicio de VideoTV" style={{ display: 'inline-flex', alignItems: 'center', gap: '0.5rem' }}>
            <VideoTVLogo size="sm" />
            {isKids && <Badge tone="kids">KIDS</Badge>}
          </Link>

          {onCategoryChange ? (
            <nav className="vtv-nav-links" aria-label="Navegación principal">
              <button
                type="button"
                className={`vtv-nav-item ${activeCategory === 'all' ? 'active' : ''}`}
                onClick={() => onCategoryChange('all')}
              >
                Inicio
              </button>
              {showMovies && (
                <button
                  type="button"
                  className={`vtv-nav-item ${activeCategory === 'movies' ? 'active' : ''}`}
                  onClick={() => onCategoryChange('movies')}
                >
                  Películas
                </button>
              )}
              {showSeries && (
                <button
                  type="button"
                  className={`vtv-nav-item ${activeCategory === 'series' ? 'active' : ''}`}
                  onClick={() => onCategoryChange('series')}
                >
                  Series
                </button>
              )}
              {showAdult && (
                <button
                  type="button"
                  className={`vtv-nav-item ${activeCategory === 'adult' ? 'active' : ''}`}
                  style={{ color: activeCategory === 'adult' ? '#fda4af' : '#fb7185' }}
                  onClick={() => onCategoryChange('adult')}
                >
                  Adultos +18
                </button>
              )}
              <button
                type="button"
                className={`vtv-nav-item ${activeCategory === 'mylist' ? 'active' : ''}`}
                onClick={() => onCategoryChange('mylist')}
              >
                Mi Lista
              </button>
              {isAdmin && !isKids && (
                <Link href="/admin/upload" className="vtv-nav-item" style={{ color: 'var(--vtv-teal-bright)' }}>
                  Admin
                </Link>
              )}
            </nav>
          ) : (
            <nav className="vtv-nav-links" aria-label="Navegación rápida">
              <Link href="/browse" className="vtv-nav-item">
                ← Catálogo
              </Link>
              {isAdmin && !isKids && (
                <Link href="/admin/upload" className="vtv-nav-item" style={{ color: 'var(--vtv-teal-bright)' }}>
                  Admin
                </Link>
              )}
            </nav>
          )}
        </div>

        <div style={{ display: 'flex', alignItems: 'center', gap: '0.75rem' }}>
          {onSearchChange && (
            <div ref={searchBoxRef} style={{ position: 'relative' }}>
              <input
                ref={searchInputRef}
                className="vtv-input"
                type="search"
                aria-label="Buscar películas o series (atajo /)"
                style={{ width: 225, padding: '0.45rem 0.78rem', fontSize: '0.85rem' }}
                placeholder="Buscar... (pulsa /)"
                value={localInput}
                onFocus={() => setSearchFocused(true)}
                onChange={(e) => setLocalInput(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter' && localInput.trim()) {
                    saveRecentSearch(localInput);
                    setSearchFocused(false);
                  }
                }}
              />

              {searchFocused && (suggestions.length > 0 || (!localInput.trim() && recentSearches.length > 0)) && (
                <div
                  style={{
                    position: 'absolute',
                    top: 'calc(100% + 6px)',
                    right: 0,
                    width: 310,
                    background: 'rgba(11, 17, 32, 0.98)',
                    border: '1px solid var(--vtv-border-strong)',
                    borderRadius: 12,
                    boxShadow: 'var(--vtv-shadow-lg)',
                    padding: '0.5rem',
                    display: 'grid',
                    gap: '0.25rem',
                    zIndex: 1200,
                  }}
                >
                  {localInput.trim() ? (
                    suggestions.map((item) => (
                      <button
                        key={item.jellyfin_item_id}
                        type="button"
                        onClick={() => {
                          saveRecentSearch(item.title);
                          setSearchFocused(false);
                          if (onSelectSuggestion) {
                            onSelectSuggestion(item);
                          } else {
                            router.push(`/media/${item.jellyfin_item_id}`);
                          }
                        }}
                        style={{
                          display: 'flex',
                          alignItems: 'center',
                          justifyContent: 'space-between',
                          gap: '0.6rem',
                          width: '100%',
                          textAlign: 'left',
                          padding: '0.5rem 0.65rem',
                          borderRadius: 8,
                          background: 'transparent',
                          border: 'none',
                          color: 'var(--vtv-text)',
                          cursor: 'pointer',
                        }}
                      >
                        <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap', fontSize: '0.88rem', fontWeight: 600 }}>
                          {item.title}
                        </span>
                        <Badge tone={item.type === 'Series' ? 'teal' : 'amber'}>
                          {item.type === 'Series' ? 'Serie' : item.year || 'Película'}
                        </Badge>
                      </button>
                    ))
                  ) : (
                    <>
                      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', padding: '0.25rem 0.5rem', fontSize: '0.74rem', color: 'var(--vtv-text-muted)' }}>
                        <span>Búsquedas recientes</span>
                        <button
                          type="button"
                          onClick={() => {
                            setRecentSearches([]);
                            localStorage.removeItem(RECENT_KEY);
                          }}
                          style={{ background: 'none', border: 'none', color: 'var(--vtv-amber-bright)', cursor: 'pointer', fontSize: '0.74rem' }}
                        >
                          Limpiar
                        </button>
                      </div>
                      {recentSearches.map((term) => (
                        <button
                          key={term}
                          type="button"
                          onClick={() => {
                            setLocalInput(term);
                            setSearchFocused(false);
                          }}
                          style={{
                            textAlign: 'left',
                            padding: '0.45rem 0.65rem',
                            borderRadius: 8,
                            background: 'transparent',
                            border: 'none',
                            color: 'var(--vtv-text-secondary)',
                            cursor: 'pointer',
                            fontSize: '0.85rem',
                          }}
                        >
                          ⌕ {term}
                        </button>
                      ))}
                    </>
                  )}
                </div>
              )}
            </div>
          )}

          {isKids ? (
            <Button variant="teal" size="sm" onClick={requestProfileSwitch}>
              🔒 Salir de Kids
            </Button>
          ) : (
            <div style={{ position: 'relative' }}>
              <button
                type="button"
                onClick={() => setUserMenuOpen((prev) => !prev)}
                aria-expanded={userMenuOpen}
                aria-haspopup="menu"
                style={{
                  display: 'inline-flex',
                  alignItems: 'center',
                  gap: '0.5rem',
                  background: 'rgba(15, 23, 42, 0.72)',
                  border: '1px solid var(--vtv-border)',
                  borderRadius: 999,
                  padding: '0.25rem 0.75rem 0.25rem 0.3rem',
                  color: 'var(--vtv-text)',
                  cursor: 'pointer',
                }}
              >
                <Image
                  src={
                    profile?.avatar_url ||
                    `https://api.dicebear.com/7.x/bottts/svg?seed=${encodeURIComponent(profile?.name || username || 'user')}&backgroundColor=0f172a`
                  }
                  alt={profile?.name || 'Perfil'}
                  width={28}
                  height={28}
                  style={{ borderRadius: '50%', objectFit: 'cover' }}
                />
                <span style={{ fontSize: '0.84rem', fontWeight: 600 }}>{profile?.name || username || 'Cuenta'}</span>
                <span style={{ fontSize: '0.7rem', color: 'var(--vtv-text-muted)' }}>▾</span>
              </button>

              {userMenuOpen && (
                <div
                  role="menu"
                  style={{
                    position: 'absolute',
                    top: 'calc(100% + 8px)',
                    right: 0,
                    minWidth: 210,
                    background: 'rgba(11, 17, 32, 0.98)',
                    border: '1px solid var(--vtv-border-strong)',
                    borderRadius: 12,
                    boxShadow: 'var(--vtv-shadow-lg)',
                    padding: '0.5rem',
                    display: 'grid',
                    gap: '0.2rem',
                    zIndex: 1200,
                  }}
                >
                  {username && (
                    <div style={{ padding: '0.45rem 0.65rem', borderBottom: '1px solid var(--vtv-border)', marginBottom: '0.25rem' }}>
                      <div style={{ fontSize: '0.74rem', color: 'var(--vtv-text-muted)' }}>Conectado como</div>
                      <div style={{ fontSize: '0.88rem', fontWeight: 700, color: 'var(--vtv-amber-bright)' }}>@{username}</div>
                    </div>
                  )}
                  <button
                    type="button"
                    role="menuitem"
                    className="vtv-btn vtv-btn-ghost vtv-btn-sm"
                    style={{ justifyContent: 'flex-start' }}
                    onClick={requestProfileSwitch}
                  >
                    Cambiar perfil
                  </button>
                  {isAdmin && (
                    <>
                      <Link
                        href="/admin/upload"
                        role="menuitem"
                        className="vtv-btn vtv-btn-ghost vtv-btn-sm"
                        style={{ justifyContent: 'flex-start' }}
                        onClick={() => setUserMenuOpen(false)}
                      >
                        Panel Admin & Subida R2
                      </Link>
                      <Link
                        href="/admin/users"
                        role="menuitem"
                        className="vtv-btn vtv-btn-ghost vtv-btn-sm"
                        style={{ justifyContent: 'flex-start' }}
                        onClick={() => setUserMenuOpen(false)}
                      >
                        Gestión de Usuarios
                      </Link>
                    </>
                  )}
                  <button
                    type="button"
                    role="menuitem"
                    className="vtv-btn vtv-btn-danger vtv-btn-sm"
                    style={{ justifyContent: 'flex-start', marginTop: '0.25rem' }}
                    onClick={() => {
                      localStorage.clear();
                      document.documentElement.removeAttribute('data-theme');
                      router.push('/login');
                    }}
                  >
                    Cerrar sesión
                  </button>
                </div>
              )}
            </div>
          )}
        </div>
      </header>

      <Modal open={kidsExitOpen} onClose={() => setKidsExitOpen(false)} title="Salir del Modo Kids" maxWidth={380}>
        <form onSubmit={confirmExitKids} style={{ padding: '1.25rem 1.4rem', display: 'grid', gap: '0.95rem' }}>
          <p style={{ margin: 0, fontSize: '0.88rem', color: 'var(--vtv-text-secondary)' }}>
            Ingresa el PIN de control parental (por defecto <strong>1234</strong>) para cambiar a otro perfil.
          </p>
          <Field label="PIN de 4 dígitos" htmlFor="exit-kids-pin" error={kidsPinError}>
            <Input
              id="exit-kids-pin"
              type="password"
              inputMode="numeric"
              maxLength={4}
              placeholder="••••"
              value={kidsPin}
              onChange={(e) => setKidsPin(e.target.value.replace(/\D/g, '').slice(0, 4))}
              autoFocus
              required
            />
          </Field>
          <div style={{ display: 'flex', justifyContent: 'flex-end', gap: '0.55rem' }}>
            <Button type="button" variant="secondary" onClick={() => setKidsExitOpen(false)}>
              Cancelar
            </Button>
            <Button type="submit" loading={verifyingKidsPin}>
              Confirmar y salir
            </Button>
          </div>
        </form>
      </Modal>
    </>
  );
}
