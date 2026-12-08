'use client';

import { Suspense, useState, FormEvent } from 'react';
import { useRouter, useSearchParams } from 'next/navigation';
import { apiFetch } from '@/lib/api';
import type { Profile, User } from '@/lib/types';
import { Button, Card, Field, Footer, Input, VideoTVLogo, useToast } from '@/components/ui';

function LoginFormContent() {
  const router = useRouter();
  const searchParams = useSearchParams();
  const toast = useToast();

  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [showPassword, setShowPassword] = useState(false);
  const [error, setError] = useState('');
  const [loading, setLoading] = useState(false);

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    setError('');

    const normalizedUser = username.trim().toLowerCase();
    if (!normalizedUser || !password) {
      setError('Ingresa tu nombre de usuario y contraseña.');
      return;
    }

    setLoading(true);
    try {
      const res = await apiFetch<{ token: string; user: User; profiles: Profile[] }>('/api/auth/login', {
        method: 'POST',
        body: JSON.stringify({ username: normalizedUser, password }),
      });
      localStorage.setItem('videotv_token', res.token);
      localStorage.setItem('videotv_user', JSON.stringify(res.user));
      if (res.profiles.length > 0 && !localStorage.getItem('videotv_profile_id')) {
        localStorage.setItem('videotv_profile_id', res.profiles[0].id);
      }

      toast.success(`Bienvenido, ${res.user.name}`);

      const redirect = searchParams.get('redirect');
      if (redirect && redirect.startsWith('/') && !redirect.startsWith('//') && !redirect.startsWith('/login')) {
        router.push(redirect);
      } else {
        router.push('/profiles');
      }
    } catch (err) {
      const msg = err instanceof Error ? err.message : 'Usuario o contraseña incorrectos';
      setError(msg);
      toast.error(msg);
    } finally {
      setLoading(false);
    }
  }

  return (
    <div style={{ minHeight: '100vh', display: 'flex', flexDirection: 'column' }}>
      <main
        style={{
          flex: 1,
          display: 'grid',
          placeItems: 'center',
          padding: '2rem 1.25rem',
        }}
      >
        <div style={{ width: '100%', maxWidth: 430, display: 'grid', gap: '1.25rem' }}>
          <div style={{ display: 'flex', justifyContent: 'center' }}>
            <VideoTVLogo size="lg" />
          </div>

          <Card style={{ padding: '1.75rem', display: 'grid', gap: '1.15rem' }}>
            <div>
              <h1 style={{ margin: '0 0 0.3rem', fontSize: '1.5rem' }}>Iniciar sesión</h1>
              <p style={{ margin: 0, color: 'var(--vtv-text-muted)', fontSize: '0.88rem' }}>
                Accede con tu nombre de usuario privado de VideoTV.
              </p>
            </div>

            {error && (
              <div
                role="alert"
                style={{
                  padding: '0.72rem 0.9rem',
                  borderRadius: 10,
                  background: 'rgba(244, 63, 94, 0.14)',
                  border: '1px solid rgba(244, 63, 94, 0.42)',
                  color: '#fda4af',
                  fontSize: '0.88rem',
                }}
              >
                {error}
              </div>
            )}

            <form onSubmit={onSubmit} style={{ display: 'grid', gap: '1rem' }}>
              <Field label="Nombre de usuario" htmlFor="login-username">
                <Input
                  id="login-username"
                  name="username"
                  type="text"
                  autoComplete="username"
                  autoCapitalize="none"
                  autoCorrect="off"
                  spellCheck={false}
                  placeholder="ej. admin"
                  value={username}
                  onChange={(e) => setUsername(e.target.value)}
                  required
                />
              </Field>

              <Field label="Contraseña" htmlFor="login-password">
                <div style={{ position: 'relative' }}>
                  <Input
                    id="login-password"
                    name="password"
                    type={showPassword ? 'text' : 'password'}
                    autoComplete="current-password"
                    placeholder="••••••••"
                    value={password}
                    onChange={(e) => setPassword(e.target.value)}
                    style={{ paddingRight: '5.5rem' }}
                    required
                  />
                  <button
                    type="button"
                    onClick={() => setShowPassword((prev) => !prev)}
                    aria-label={showPassword ? 'Ocultar contraseña' : 'Mostrar contraseña'}
                    style={{
                      position: 'absolute',
                      right: 8,
                      top: '50%',
                      transform: 'translateY(-50%)',
                      background: 'rgba(30, 41, 59, 0.85)',
                      border: '1px solid var(--vtv-border)',
                      borderRadius: 6,
                      color: 'var(--vtv-text-secondary)',
                      fontSize: '0.76rem',
                      fontWeight: 600,
                      padding: '0.28rem 0.55rem',
                      cursor: 'pointer',
                    }}
                  >
                    {showPassword ? 'Ocultar' : 'Mostrar'}
                  </button>
                </div>
              </Field>

              <Button type="submit" size="lg" loading={loading} style={{ width: '100%', marginTop: '0.25rem' }}>
                {loading ? 'Verificando acceso...' : 'Entrar a VideoTV'}
              </Button>
            </form>
          </Card>
        </div>
      </main>

      <Footer />
    </div>
  );
}

export default function LoginPage() {
  return (
    <Suspense fallback={<main style={{ minHeight: '100vh', display: 'grid', placeItems: 'center' }}>Cargando...</main>}>
      <LoginFormContent />
    </Suspense>
  );
}
