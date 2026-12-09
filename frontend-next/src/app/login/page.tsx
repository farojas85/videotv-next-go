'use client';

import { Suspense, useEffect, useState, FormEvent } from 'react';
import { useRouter, useSearchParams } from 'next/navigation';
import { ApiError, apiFetch } from '@/lib/api';
import type { Profile, User } from '@/lib/types';
import { Button, Card, Field, Footer, Input, Modal, VideoTVLogo, useToast } from '@/components/ui';

function getSafeRedirectPath(raw: string | null): string | null {
  if (!raw) return null;
  const trimmed = raw.trim();
  // Reject backslashes, control chars, protocol-relative URLs, or login loops
  if (!trimmed.startsWith('/') || trimmed.startsWith('//') || trimmed.includes('\\') || /[\r\n\t]/.test(trimmed)) {
    return null;
  }
  try {
    const resolved = new URL(trimmed, window.location.origin);
    if (resolved.origin !== window.location.origin) {
      return null;
    }
    if (!resolved.pathname.startsWith('/') || resolved.pathname.startsWith('//') || resolved.pathname.startsWith('/login')) {
      return null;
    }
    return `${resolved.pathname}${resolved.search}${resolved.hash}`;
  } catch {
    return null;
  }
}

function fmtCountdown(totalSeconds: number): string {
  const m = Math.floor(totalSeconds / 60);
  const s = totalSeconds % 60;
  return `${m}:${String(s).padStart(2, '0')}`;
}

function LoginFormContent() {
  const router = useRouter();
  const searchParams = useSearchParams();
  const toast = useToast();

  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [showPassword, setShowPassword] = useState(false);
  const [error, setError] = useState('');
  const [loading, setLoading] = useState(false);
  const [lockSeconds, setLockSeconds] = useState(0);

  // Mandatory password rotation modal (e.g. seeded admin still using default password)
  const [mustRotate, setMustRotate] = useState(false);
  const [pendingRedirect, setPendingRedirect] = useState<string>('/profiles');
  const [newPassword, setNewPassword] = useState('');
  const [confirmPassword, setConfirmPassword] = useState('');
  const [rotateError, setRotateError] = useState('');
  const [rotating, setRotating] = useState(false);

  useEffect(() => {
    if (lockSeconds <= 0) return;
    const timer = window.setInterval(() => {
      setLockSeconds((prev) => (prev > 1 ? prev - 1 : 0));
    }, 1000);
    return () => window.clearInterval(timer);
  }, [lockSeconds]);

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    if (lockSeconds > 0) return;
    setError('');

    const normalizedUser = username.trim().toLowerCase();
    if (!normalizedUser || !password) {
      setError('Ingresa tu nombre de usuario y contraseña.');
      return;
    }

    setLoading(true);
    try {
      const res = await apiFetch<{
        token: string;
        user: User;
        profiles: Profile[];
        must_change_password?: boolean;
      }>('/api/auth/login', {
        method: 'POST',
        body: JSON.stringify({ username: normalizedUser, password }),
      });
      localStorage.setItem('videotv_token', res.token);
      localStorage.setItem('videotv_user', JSON.stringify(res.user));
      localStorage.removeItem('videotv_profile_id');

      const safeNext = getSafeRedirectPath(searchParams.get('redirect')) ?? '/profiles';

      if (res.must_change_password || res.user.must_change_password) {
        setPendingRedirect(safeNext);
        setMustRotate(true);
        setNewPassword('');
        setConfirmPassword('');
        setRotateError('');
        toast.info('Por seguridad, debes cambiar la contraseña inicial antes de continuar.');
        return;
      }

      toast.success(`Bienvenido, ${res.user.name}`);
      router.push(safeNext);
    } catch (err) {
      if (err instanceof ApiError && err.status === 429 && err.retryAfterSeconds) {
        setLockSeconds(err.retryAfterSeconds);
      }
      const msg = err instanceof Error ? err.message : 'Usuario o contraseña incorrectos';
      setError(msg);
      toast.error(msg);
    } finally {
      setLoading(false);
    }
  }

  async function onRotatePassword(e: FormEvent) {
    e.preventDefault();
    setRotateError('');
    if (newPassword.length < 8) {
      setRotateError('La nueva contraseña debe tener al menos 8 caracteres.');
      return;
    }
    if (newPassword !== confirmPassword) {
      setRotateError('Las contraseñas no coinciden.');
      return;
    }
    if (newPassword === password) {
      setRotateError('La nueva contraseña debe ser diferente a la actual.');
      return;
    }

    setRotating(true);
    try {
      const res = await apiFetch<{ token?: string; message?: string }>('/api/auth/change-password', {
        method: 'POST',
        body: JSON.stringify({
          current_password: password,
          new_password: newPassword,
        }),
      });
      if (res.token) {
        localStorage.setItem('videotv_token', res.token);
      }
      toast.success('Contraseña actualizada. ¡Bienvenido!');
      setMustRotate(false);
      router.push(pendingRedirect);
    } catch (err) {
      setRotateError(err instanceof Error ? err.message : 'No se pudo actualizar la contraseña.');
    } finally {
      setRotating(false);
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

            {lockSeconds > 0 && (
              <div
                role="alert"
                style={{
                  padding: '0.8rem 0.95rem',
                  borderRadius: 10,
                  background: 'rgba(245, 158, 11, 0.14)',
                  border: '1px solid rgba(245, 158, 11, 0.45)',
                  color: '#fcd34d',
                  fontSize: '0.88rem',
                  display: 'grid',
                  gap: '0.25rem',
                }}
              >
                <strong>Acceso bloqueado temporalmente</strong>
                <span>
                  Demasiados intentos fallidos. Podrás volver a intentar en{' '}
                  <strong className="font-mono">{fmtCountdown(lockSeconds)}</strong>.
                </span>
              </div>
            )}

            {error && lockSeconds === 0 && (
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

              <Button
                type="submit"
                size="lg"
                loading={loading}
                disabled={lockSeconds > 0}
                style={{ width: '100%', marginTop: '0.25rem' }}
              >
                {lockSeconds > 0
                  ? `Bloqueado (${fmtCountdown(lockSeconds)})`
                  : loading
                    ? 'Verificando acceso...'
                    : 'Entrar a VideoTV'}
              </Button>
            </form>
          </Card>
        </div>
      </main>

      <Modal open={mustRotate} onClose={() => {}} title="Cambio obligatorio de contraseña" maxWidth={430}>
        <form onSubmit={onRotatePassword} style={{ padding: '1.25rem 1.4rem', display: 'grid', gap: '0.95rem' }}>
          <p style={{ margin: 0, fontSize: '0.88rem', color: 'var(--vtv-text-secondary)' }}>
            Tu cuenta utiliza una contraseña inicial o requiere rotación por seguridad. Define una contraseña nueva (mínimo 8 caracteres).
          </p>
          <Field label="Nueva contraseña" htmlFor="rotate-new-password">
            <Input
              id="rotate-new-password"
              type="password"
              autoComplete="new-password"
              value={newPassword}
              onChange={(e) => setNewPassword(e.target.value)}
              minLength={8}
              required
            />
          </Field>
          <Field label="Confirmar nueva contraseña" htmlFor="rotate-confirm-password">
            <Input
              id="rotate-confirm-password"
              type="password"
              autoComplete="new-password"
              value={confirmPassword}
              onChange={(e) => setConfirmPassword(e.target.value)}
              minLength={8}
              required
            />
          </Field>
          {rotateError && (
            <div role="alert" style={{ color: '#fda4af', fontSize: '0.86rem' }}>
              {rotateError}
            </div>
          )}
          <div style={{ display: 'flex', justifyContent: 'flex-end', gap: '0.55rem' }}>
            <Button type="submit" loading={rotating}>
              Guardar y continuar
            </Button>
          </div>
        </form>
      </Modal>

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
