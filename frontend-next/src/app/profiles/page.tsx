'use client';

import { useEffect, useState } from 'react';
import { useRouter } from 'next/navigation';
import { apiFetch } from '@/lib/api';
import type { Profile } from '@/lib/types';

export default function ProfilesPage() {
  const router = useRouter();
  const [profiles, setProfiles] = useState<Profile[]>([]);
  const [canCreateMore, setCanCreateMore] = useState(false);
  const [pinTarget, setPinTarget] = useState<Profile | null>(null);
  const [pin, setPin] = useState('');
  const [showCreate, setShowCreate] = useState(false);
  const [newName, setNewName] = useState('');
  const [newIsKids, setNewIsKids] = useState(false);
  const [newPin, setNewPin] = useState('');
  const [error, setError] = useState('');

  const loadProfiles = () =>
    apiFetch<{ data: Profile[]; can_create_more: boolean }>('/api/profiles')
      .then((res) => {
        setProfiles(res.data);
        setCanCreateMore(res.can_create_more);
      })
      .catch(() => router.replace('/login'));

  useEffect(() => {
    loadProfiles();
  }, [router]);

  function selectProfile(profile: Profile) {
    if (profile.has_pin) {
      setPinTarget(profile);
      setPin('');
      setError('');
      return;
    }
    localStorage.setItem('videotv_profile_id', profile.id);
    router.push('/browse');
  }

  async function confirmPin() {
    if (!pinTarget) return;
    setError('');
    try {
      await apiFetch(`/api/profiles/${pinTarget.id}/verify-pin`, {
        method: 'POST',
        body: JSON.stringify({ pin }),
      });
      localStorage.setItem('videotv_profile_id', pinTarget.id);
      router.push('/browse');
    } catch (err) {
      setError(err instanceof Error ? err.message : 'PIN incorrecto');
    }
  }

  async function createProfile() {
    setError('');
    try {
      await apiFetch('/api/profiles', {
        method: 'POST',
        body: JSON.stringify({ name: newName, is_kids: newIsKids, pin: newPin }),
      });
      setShowCreate(false);
      setNewName('');
      setNewPin('');
      setNewIsKids(false);
      await loadProfiles();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'No se pudo crear el perfil');
    }
  }

  return (
    <main className="profiles-screen">
      <div style={{ marginBottom: '2rem' }}>
        <span className="videotv-logo">VideoTV</span>
      </div>
      <h1 style={{ fontWeight: 500, fontSize: '2.2rem', marginBottom: '2rem' }}>¿Quién está viendo ahora?</h1>

      <div style={{ display: 'flex', gap: '1.75rem', justifyContent: 'center', flexWrap: 'wrap' }}>
        {profiles.map((p) => (
          <button key={p.id} className="profile-card" onClick={() => selectProfile(p)}>
            <div className="profile-avatar-wrapper">
              <img
                src={p.avatar_url || `https://api.dicebear.com/7.x/bottts/svg?seed=${p.name}`}
                alt={p.name}
                className="profile-avatar-img"
              />
              {p.is_kids && <span className="profile-kids-badge">KIDS</span>}
              {p.has_pin && <span className="profile-pin-badge">🔒</span>}
            </div>
            <div style={{ fontSize: '1.05rem', color: '#b3b3b3' }}>{p.name}</div>
          </button>
        ))}

        {canCreateMore && (
          <button className="profile-card" onClick={() => setShowCreate(true)}>
            <div
              className="profile-avatar-wrapper"
              style={{ display: 'grid', placeItems: 'center', fontSize: '3rem', color: '#888' }}
            >
              +
            </div>
            <div style={{ fontSize: '1.05rem', color: '#b3b3b3' }}>Añadir perfil</div>
          </button>
        )}
      </div>

      {pinTarget && (
        <div className="modal-backdrop" onClick={() => setPinTarget(null)}>
          <div className="card" style={{ maxWidth: 340, width: '100%', display: 'grid', gap: '0.85rem' }} onClick={(e) => e.stopPropagation()}>
            <h3 style={{ margin: 0 }}>Perfil bloqueado: {pinTarget.name}</h3>
            {error && <div style={{ color: '#ff6b6b', fontSize: '0.85rem' }}>{error}</div>}
            <input className="input" type="password" maxLength={4} value={pin} onChange={(e) => setPin(e.target.value)} placeholder="PIN de 4 dígitos" />
            <div style={{ display: 'flex', gap: '0.5rem', justifyContent: 'flex-end' }}>
              <button className="btn-secondary" onClick={() => setPinTarget(null)}>Cancelar</button>
              <button className="btn-primary" onClick={confirmPin}>Entrar</button>
            </div>
          </div>
        </div>
      )}

      {showCreate && (
        <div className="modal-backdrop" onClick={() => setShowCreate(false)}>
          <div className="card" style={{ maxWidth: 380, width: '100%', display: 'grid', gap: '0.85rem' }} onClick={(e) => e.stopPropagation()}>
            <h3 style={{ margin: 0 }}>Nuevo perfil</h3>
            {error && <div style={{ color: '#ff6b6b', fontSize: '0.85rem' }}>{error}</div>}
            <input className="input" placeholder="Nombre" value={newName} onChange={(e) => setNewName(e.target.value)} />
            <input className="input" type="password" maxLength={4} placeholder="PIN 4 dígitos (opcional)" value={newPin} onChange={(e) => setNewPin(e.target.value)} />
            <label style={{ display: 'flex', alignItems: 'center', gap: '0.5rem', fontSize: '0.9rem' }}>
              <input type="checkbox" checked={newIsKids} onChange={(e) => setNewIsKids(e.target.checked)} />
              Perfil infantil (Kids)
            </label>
            <div style={{ display: 'flex', gap: '0.5rem', justifyContent: 'flex-end' }}>
              <button className="btn-secondary" onClick={() => setShowCreate(false)}>Cancelar</button>
              <button className="btn-primary" onClick={createProfile}>Crear</button>
            </div>
          </div>
        </div>
      )}
    </main>
  );
}
