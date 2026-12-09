'use client';

import { useCallback, useEffect, useState, FormEvent } from 'react';
import Image from 'next/image';
import { useRouter } from 'next/navigation';
import { apiFetch, buildLoginRedirectUrl } from '@/lib/api';
import type { Profile } from '@/lib/types';
import { Badge, Button, Field, Footer, Input, Modal, Skeleton, VideoTVLogo, useToast } from '@/components/ui';

export default function ProfilesPage() {
  const router = useRouter();
  const toast = useToast();

  const [profiles, setProfiles] = useState<Profile[]>([]);
  const [loading, setLoading] = useState(true);
  const [canCreateMore, setCanCreateMore] = useState(false);
  const [maxProfiles, setMaxProfiles] = useState(1);
  const [allowKidsProfile, setAllowKidsProfile] = useState(false);
  const [pinTarget, setPinTarget] = useState<Profile | null>(null);
  const [pin, setPin] = useState('');
  const [verifyingPin, setVerifyingPin] = useState(false);
  const [showCreate, setShowCreate] = useState(false);
  const [creating, setCreating] = useState(false);
  const [newName, setNewName] = useState('');
  const [newIsKids, setNewIsKids] = useState(false);
  const [newPin, setNewPin] = useState('');
  const [error, setError] = useState('');

  const loadProfiles = useCallback(async () => {
    setLoading(true);
    try {
      const res = await apiFetch<{
        data: Profile[];
        can_create_more: boolean;
        max_profiles?: number;
        allow_kids_profile?: boolean;
      }>('/api/profiles');
      setProfiles(res.data ?? []);
      setCanCreateMore(Boolean(res.can_create_more));
      setMaxProfiles(typeof res.max_profiles === 'number' ? res.max_profiles : 1);
      setAllowKidsProfile(Boolean(res.allow_kids_profile));
    } catch {
      router.replace(buildLoginRedirectUrl('/profiles'));
    } finally {
      setLoading(false);
    }
  }, [router]);

  useEffect(() => {
    document.documentElement.removeAttribute('data-theme');
    loadProfiles();
  }, [loadProfiles]);

  async function enterProfile(profile: Profile, pinCode?: string) {
    try {
      const res = await apiFetch<{ token: string; profile: Profile }>(`/api/profiles/${profile.id}/select`, {
        method: 'POST',
        body: JSON.stringify(pinCode ? { pin: pinCode } : {}),
      });
      if (res.token) {
        localStorage.setItem('videotv_token', res.token);
      }
      localStorage.setItem('videotv_profile_id', profile.id);
      localStorage.setItem('videotv_profile_is_kids', profile.is_kids ? '1' : '0');
      toast.info(`Perfil activo: ${profile.name}`);
      router.push('/browse');
    } catch (err) {
      const msg = err instanceof Error ? err.message : 'No se pudo activar el perfil';
      setError(msg);
      toast.error(msg);
      throw err;
    }
  }

  function selectProfile(profile: Profile) {
    if (profile.has_pin) {
      setPinTarget(profile);
      setPin('');
      setError('');
      return;
    }
    void enterProfile(profile).catch(() => {});
  }

  async function confirmPin(e: FormEvent) {
    e.preventDefault();
    if (!pinTarget) return;
    setError('');
    setVerifyingPin(true);
    try {
      await enterProfile(pinTarget, pin);
      setPinTarget(null);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'PIN incorrecto');
    } finally {
      setVerifyingPin(false);
    }
  }

  async function createProfile(e: FormEvent) {
    e.preventDefault();
    setError('');
    setCreating(true);
    try {
      await apiFetch('/api/profiles', {
        method: 'POST',
        body: JSON.stringify({
          name: newName.trim(),
          is_kids: allowKidsProfile ? newIsKids : false,
          pin: newPin.trim(),
        }),
      });
      toast.success(`Perfil "${newName.trim()}" creado`);
      setShowCreate(false);
      setNewName('');
      setNewPin('');
      setNewIsKids(false);
      await loadProfiles();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'No se pudo crear el perfil');
    } finally {
      setCreating(false);
    }
  }

  return (
    <div className="vtv-profiles-screen">
      <div style={{ width: '100%', maxWidth: 960, display: 'grid', justifyItems: 'center', gap: '1.75rem', margin: 'auto 0' }}>
        <VideoTVLogo size="lg" />

        <div style={{ textAlign: 'center' }}>
          <h1 style={{ fontWeight: 700, fontSize: 'clamp(1.75rem, 3.5vw, 2.4rem)', margin: '0 0 0.45rem' }}>
            ¿Quién está viendo ahora?
          </h1>
          <p style={{ margin: 0, color: 'var(--vtv-text-muted)', fontSize: '0.95rem' }}>
            Elige tu perfil para cargar tu lista, recomendaciones y progreso guardado.
          </p>
          {!loading && (
            <div style={{ marginTop: '0.65rem', display: 'inline-flex', gap: '0.45rem', flexWrap: 'wrap', justifyContent: 'center' }}>
              <Badge tone="slate">
                Perfiles: {profiles.length} / {maxProfiles}
              </Badge>
              {allowKidsProfile && <Badge tone="kids">Modo Kids habilitado</Badge>}
            </div>
          )}
        </div>

        {loading ? (
          <div style={{ display: 'flex', gap: '1.5rem', flexWrap: 'wrap', justifyContent: 'center' }}>
            {[1, 2].map((i) => (
              <div key={i} style={{ display: 'grid', justifyItems: 'center', gap: '0.6rem' }}>
                <Skeleton width={142} height={142} style={{ borderRadius: 18 }} />
                <Skeleton width={90} height={18} />
              </div>
            ))}
          </div>
        ) : (
          <div style={{ display: 'flex', gap: '1.75rem', justifyContent: 'center', flexWrap: 'wrap' }}>
            {profiles.map((p) => (
              <button
                key={p.id}
                type="button"
                className="vtv-profile-tile"
                onClick={() => selectProfile(p)}
                aria-label={`Entrar con el perfil ${p.name}${p.is_kids ? ' (Modo Kids)' : ''}${p.has_pin ? ' protegido con PIN' : ''}`}
              >
                <div className="vtv-profile-avatar">
                  <Image
                    src={p.avatar_url || `https://api.dicebear.com/7.x/bottts/svg?seed=${encodeURIComponent(p.name)}&backgroundColor=0f172a`}
                    alt={p.name}
                    width={142}
                    height={142}
                    style={{ width: '100%', height: '100%', objectFit: 'cover' }}
                  />
                  {p.is_kids && (
                    <Badge tone="kids" style={{ position: 'absolute', bottom: 8, right: 8 }}>
                      KIDS
                    </Badge>
                  )}
                  {p.has_pin && (
                    <span
                      aria-hidden="true"
                      style={{
                        position: 'absolute',
                        top: 8,
                        right: 8,
                        background: 'rgba(7, 11, 20, 0.82)',
                        border: '1px solid var(--vtv-border)',
                        borderRadius: 8,
                        padding: '0.18rem 0.42rem',
                        fontSize: '0.75rem',
                      }}
                    >
                      🔒
                    </span>
                  )}
                </div>
                <div style={{ fontSize: '1.05rem', fontWeight: 600, color: 'var(--vtv-text-secondary)' }}>{p.name}</div>
              </button>
            ))}

            {canCreateMore && (
              <button
                type="button"
                className="vtv-profile-tile"
                onClick={() => {
                  setError('');
                  setNewIsKids(false);
                  setShowCreate(true);
                }}
              >
                <div
                  className="vtv-profile-avatar"
                  style={{ display: 'grid', placeItems: 'center', fontSize: '2.8rem', color: 'var(--vtv-teal-bright)' }}
                >
                  +
                </div>
                <div style={{ fontSize: '1.02rem', fontWeight: 600, color: 'var(--vtv-text-muted)' }}>Añadir perfil</div>
              </button>
            )}
          </div>
        )}

        <Button
          variant="ghost"
          size="sm"
          onClick={() => {
            localStorage.clear();
            router.push('/login');
          }}
        >
          Cerrar sesión
        </Button>
      </div>

      <Modal open={Boolean(pinTarget)} onClose={() => setPinTarget(null)} title={pinTarget ? `Perfil protegido: ${pinTarget.name}` : ''} maxWidth={380}>
        <form onSubmit={confirmPin} style={{ padding: '1.25rem 1.4rem', display: 'grid', gap: '0.95rem' }}>
          <Field label="Ingresa el PIN de 4 dígitos" htmlFor="profile-pin" error={error}>
            <Input
              id="profile-pin"
              type="password"
              inputMode="numeric"
              maxLength={4}
              value={pin}
              onChange={(e) => setPin(e.target.value.replace(/\D/g, '').slice(0, 4))}
              placeholder="••••"
              autoFocus
              required
            />
          </Field>
          <div style={{ display: 'flex', justifyContent: 'flex-end', gap: '0.55rem' }}>
            <Button type="button" variant="secondary" onClick={() => setPinTarget(null)}>
              Cancelar
            </Button>
            <Button type="submit" loading={verifyingPin}>
              Entrar
            </Button>
          </div>
        </form>
      </Modal>

      <Modal open={showCreate} onClose={() => setShowCreate(false)} title="Crear nuevo perfil" maxWidth={420}>
        <form onSubmit={createProfile} style={{ padding: '1.25rem 1.4rem', display: 'grid', gap: '0.95rem' }}>
          <Field label="Nombre del perfil" htmlFor="new-profile-name">
            <Input
              id="new-profile-name"
              placeholder="ej. Sala, Invitados, Niños"
              value={newName}
              onChange={(e) => setNewName(e.target.value)}
              required
            />
          </Field>
          <Field label="PIN de 4 dígitos (opcional)" htmlFor="new-profile-pin" hint={allowKidsProfile ? 'Recomendado en perfiles Kids para bloquear la salida.' : 'Opcional para proteger el acceso a este perfil.'}>
            <Input
              id="new-profile-pin"
              type="password"
              inputMode="numeric"
              maxLength={4}
              placeholder="1234"
              value={newPin}
              onChange={(e) => setNewPin(e.target.value.replace(/\D/g, '').slice(0, 4))}
            />
          </Field>
          {allowKidsProfile ? (
            <label style={{ display: 'flex', alignItems: 'center', gap: '0.55rem', fontSize: '0.9rem', cursor: 'pointer' }}>
              <input type="checkbox" checked={newIsKids} onChange={(e) => setNewIsKids(e.target.checked)} />
              <span>Activar Modo Kids (catálogo infantil y tema colorido)</span>
            </label>
          ) : (
            <div style={{ fontSize: '0.8rem', color: 'var(--vtv-text-muted)', padding: '0.55rem 0.7rem', borderRadius: 8, background: 'rgba(15, 23, 42, 0.65)', border: '1px solid var(--vtv-border)' }}>
              El perfil infantil (Kids) no está habilitado para esta cuenta.
            </div>
          )}
          {error && (
            <div role="alert" style={{ color: '#fda4af', fontSize: '0.86rem' }}>
              {error}
            </div>
          )}
          <div style={{ display: 'flex', justifyContent: 'flex-end', gap: '0.55rem' }}>
            <Button type="button" variant="secondary" onClick={() => setShowCreate(false)}>
              Cancelar
            </Button>
            <Button type="submit" loading={creating}>
              Crear perfil
            </Button>
          </div>
        </form>
      </Modal>

      <Footer />
    </div>
  );
}
