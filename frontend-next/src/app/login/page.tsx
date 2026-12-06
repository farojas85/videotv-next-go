'use client';

import { useState, FormEvent } from 'react';
import { useRouter } from 'next/navigation';
import { apiFetch } from '@/lib/api';
import type { Profile, User } from '@/lib/types';

export default function LoginPage() {
  const router = useRouter();
  const [email, setEmail] = useState('admin@videotv.app');
  const [password, setPassword] = useState('admin123456');
  const [error, setError] = useState('');
  const [loading, setLoading] = useState(false);

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    setError('');
    setLoading(true);
    try {
      const res = await apiFetch<{ token: string; user: User; profiles: Profile[] }>('/api/auth/login', {
        method: 'POST',
        body: JSON.stringify({ email, password }),
      });
      localStorage.setItem('videotv_token', res.token);
      localStorage.setItem('videotv_user', JSON.stringify(res.user));
      if (res.profiles.length > 0) {
        localStorage.setItem('videotv_profile_id', res.profiles[0].id);
      }
      router.push('/profiles');
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Error de autenticación');
    } finally {
      setLoading(false);
    }
  }

  return (
    <main style={{ minHeight: '100vh', display: 'grid', placeItems: 'center', padding: '1.5rem' }}>
      <form onSubmit={onSubmit} className="card" style={{ width: '100%', maxWidth: 400, display: 'grid', gap: '1rem' }}>
        <h1 style={{ margin: 0, color: '#e50914' }}>VideoTV</h1>
        <p style={{ margin: 0, color: '#aaa', fontSize: '0.9rem' }}>Next.js 16.5 + TypeScript 7 + Go API</p>
        {error && <div style={{ color: '#ff6b6b', fontSize: '0.9rem' }}>{error}</div>}
        <label style={{ display: 'grid', gap: '0.35rem' }}>
          <span>Email</span>
          <input className="input" type="email" value={email} onChange={(e) => setEmail(e.target.value)} required />
        </label>
        <label style={{ display: 'grid', gap: '0.35rem' }}>
          <span>Contraseña</span>
          <input className="input" type="password" value={password} onChange={(e) => setPassword(e.target.value)} required />
        </label>
        <button className="btn-primary" type="submit" disabled={loading}>
          {loading ? 'Ingresando...' : 'Iniciar sesión'}
        </button>
      </form>
    </main>
  );
}
