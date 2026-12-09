'use client';

import { useState, useEffect, useCallback, FormEvent } from 'react';
import { useRouter } from 'next/navigation';
import { ApiError, apiFetch, buildLoginRedirectUrl } from '@/lib/api';
import type {
  AdminUser,
  AdminUserProfile,
  AdminUserProfilesResponse,
  AdminUsersResponse,
  AdminUsersSummary,
  CatalogPermissions,
} from '@/lib/types';
import { AdminShell } from '@/components/admin/AdminShell';
import { Badge, Button, Card, Field, Input, Modal, Select, TableSkeleton, useToast } from '@/components/ui';

type FilterTab = 'all' | 'active' | 'suspended' | 'admins' | 'multi' | 'kids' | 'adult';

interface UserFormState {
  name: string;
  username: string;
  email: string;
  password: string;
  is_admin: boolean;
  subscription_status: 'active' | 'suspended';
  max_profiles: number;
  allow_kids_profile: boolean;
  catalog_permissions: CatalogPermissions;
}

const emptyForm = (): UserFormState => ({
  name: '',
  username: '',
  email: '',
  password: '',
  is_admin: false,
  subscription_status: 'active',
  max_profiles: 1,
  allow_kids_profile: false,
  catalog_permissions: {
    movies: true,
    series: true,
    adult: false,
  },
});

export default function AdminUsersPage() {
  const router = useRouter();
  const toast = useToast();

  const [users, setUsers] = useState<AdminUser[]>([]);
  const [summary, setSummary] = useState<AdminUsersSummary>({
    total: 0,
    active: 0,
    suspended: 0,
    admins: 0,
    adult_enabled: 0,
    kids_enabled: 0,
    multi_profile: 0,
  });
  const [currentUserId, setCurrentUserId] = useState<string>('');
  const [loading, setLoading] = useState(true);
  const [searchQuery, setSearchQuery] = useState('');
  const [activeFilter, setActiveFilter] = useState<FilterTab>('all');
  const [busyUserId, setBusyUserId] = useState<string | null>(null);

  const [modalOpen, setModalOpen] = useState(false);
  const [editingUser, setEditingUser] = useState<AdminUser | null>(null);
  const [form, setForm] = useState<UserFormState>(emptyForm());
  const [formError, setFormError] = useState('');
  const [saving, setSaving] = useState(false);

  const [deleteTarget, setDeleteTarget] = useState<AdminUser | null>(null);
  const [deleting, setDeleting] = useState(false);

  const [profilesModalUser, setProfilesModalUser] = useState<AdminUser | null>(null);
  const [userProfiles, setUserProfiles] = useState<AdminUserProfile[]>([]);
  const [loadingUserProfiles, setLoadingUserProfiles] = useState(false);
  const [deletingProfileId, setDeletingProfileId] = useState<string | null>(null);

  useEffect(() => {
    try {
      const raw = localStorage.getItem('videotv_user');
      if (raw) {
        const parsed = JSON.parse(raw) as { id?: string };
        if (parsed.id) setCurrentUserId(parsed.id);
      }
    } catch {
      // ignore
    }
  }, []);

  const fetchUsers = useCallback(async () => {
    setLoading(true);
    try {
      const res = await apiFetch<AdminUsersResponse>('/api/admin/users');
      setUsers(res.data ?? []);
      if (res.summary) setSummary(res.summary);
    } catch (err) {
      if (err instanceof ApiError && (err.status === 401 || err.status === 403)) {
        router.replace(buildLoginRedirectUrl('/admin/users'));
        return;
      }
      toast.error(err instanceof Error ? err.message : 'No se pudieron cargar los usuarios.');
    } finally {
      setLoading(false);
    }
  }, [router, toast]);

  useEffect(() => {
    fetchUsers();
  }, [fetchUsers]);

  function openCreateModal() {
    setEditingUser(null);
    setForm(emptyForm());
    setFormError('');
    setModalOpen(true);
  }

  function openEditModal(u: AdminUser) {
    setEditingUser(u);
    setForm({
      name: u.name,
      username: u.username,
      email: u.email || '',
      password: '',
      is_admin: u.is_admin,
      subscription_status: u.subscription_status === 'suspended' ? 'suspended' : 'active',
      max_profiles: Math.min(5, Math.max(1, u.max_profiles ?? 1)),
      allow_kids_profile: Boolean(u.allow_kids_profile),
      catalog_permissions: {
        movies: Boolean(u.catalog_permissions?.movies ?? true),
        series: Boolean(u.catalog_permissions?.series ?? true),
        adult: Boolean(u.catalog_permissions?.adult ?? false),
      },
    });
    setFormError('');
    setModalOpen(true);
  }

  async function onSubmitModal(e: FormEvent) {
    e.preventDefault();
    setSaving(true);
    setFormError('');

    const normalizedUsername = form.username.trim().toLowerCase().replace(/\s+/g, '');
    try {
      if (editingUser) {
        const payload: Record<string, unknown> = {
          name: form.name.trim(),
          username: normalizedUsername,
          email: form.email.trim(),
          is_admin: form.is_admin,
          subscription_status: form.subscription_status,
          max_profiles: form.max_profiles,
          allow_kids_profile: form.allow_kids_profile,
          catalog_permissions: form.catalog_permissions,
        };
        if (form.password.trim() !== '') {
          payload.password = form.password;
        }
        const res = await apiFetch<{ message?: string }>(`/api/admin/users/${editingUser.id}`, {
          method: 'PUT',
          body: JSON.stringify(payload),
        });
        toast.success(res.message || 'Usuario actualizado.');
      } else {
        const res = await apiFetch<{ message?: string }>('/api/admin/users', {
          method: 'POST',
          body: JSON.stringify({
            name: form.name.trim(),
            username: normalizedUsername,
            email: form.email.trim(),
            password: form.password,
            is_admin: form.is_admin,
            subscription_status: form.subscription_status,
            max_profiles: form.max_profiles,
            allow_kids_profile: form.allow_kids_profile,
            catalog_permissions: form.catalog_permissions,
          }),
        });
        toast.success(res.message || 'Usuario creado.');
      }
      setModalOpen(false);
      await fetchUsers();
    } catch (err) {
      setFormError(err instanceof Error ? err.message : 'Error al guardar usuario.');
    } finally {
      setSaving(false);
    }
  }

  async function togglePermission(u: AdminUser, key: keyof CatalogPermissions) {
    setBusyUserId(u.id);
    const nextPerms: CatalogPermissions = {
      movies: Boolean(u.catalog_permissions?.movies ?? true),
      series: Boolean(u.catalog_permissions?.series ?? true),
      adult: Boolean(u.catalog_permissions?.adult ?? false),
      [key]: !u.catalog_permissions?.[key],
    };
    try {
      await apiFetch(`/api/admin/users/${u.id}`, {
        method: 'PUT',
        body: JSON.stringify({
          name: u.name,
          username: u.username,
          email: u.email || '',
          is_admin: u.is_admin,
          subscription_status: u.subscription_status,
          max_profiles: u.max_profiles ?? 1,
          allow_kids_profile: Boolean(u.allow_kids_profile),
          catalog_permissions: nextPerms,
        }),
      });
      const label = key === 'adult' ? 'Adultos +18' : key === 'movies' ? 'Películas' : 'Series';
      toast.success(`${label} ${nextPerms[key] ? 'activado' : 'desactivado'} para @${u.username}`);
      await fetchUsers();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'No se pudo actualizar el permiso.');
    } finally {
      setBusyUserId(null);
    }
  }

  async function toggleKidsProfilePermission(u: AdminUser) {
    setBusyUserId(u.id);
    const nextAllowKids = !u.allow_kids_profile;
    try {
      await apiFetch(`/api/admin/users/${u.id}`, {
        method: 'PUT',
        body: JSON.stringify({
          allow_kids_profile: nextAllowKids,
        }),
      });
      toast.success(`Perfil Kids ${nextAllowKids ? 'habilitado' : 'deshabilitado'} para @${u.username}`);
      await fetchUsers();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'No se pudo actualizar el permiso de perfil Kids.');
    } finally {
      setBusyUserId(null);
    }
  }

  async function quickUpdateMaxProfiles(u: AdminUser, nextMax: number) {
    if (nextMax < 1 || nextMax > 5 || nextMax === (u.max_profiles ?? 1)) return;
    setBusyUserId(u.id);
    try {
      await apiFetch(`/api/admin/users/${u.id}`, {
        method: 'PUT',
        body: JSON.stringify({
          max_profiles: nextMax,
        }),
      });
      toast.success(`Límite de perfiles de @${u.username} actualizado a ${nextMax}`);
      await fetchUsers();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'No se pudo actualizar el límite de perfiles.');
    } finally {
      setBusyUserId(null);
    }
  }

  async function openUserProfilesModal(u: AdminUser) {
    setProfilesModalUser(u);
    setUserProfiles([]);
    setLoadingUserProfiles(true);
    try {
      const res = await apiFetch<AdminUserProfilesResponse>(`/api/admin/users/${u.id}/profiles`);
      setUserProfiles(res.data ?? []);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'No se pudieron cargar los perfiles del usuario.');
    } finally {
      setLoadingUserProfiles(false);
    }
  }

  async function deleteUserProfile(profile: AdminUserProfile) {
    if (!profilesModalUser) return;
    setDeletingProfileId(profile.id);
    try {
      const res = await apiFetch<{ message?: string }>(
        `/api/admin/users/${profilesModalUser.id}/profiles/${profile.id}`,
        { method: 'DELETE' }
      );
      toast.success(res.message || `Perfil "${profile.name}" eliminado.`);
      const refreshed = await apiFetch<AdminUserProfilesResponse>(`/api/admin/users/${profilesModalUser.id}/profiles`);
      setUserProfiles(refreshed.data ?? []);
      await fetchUsers();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'No se pudo eliminar el perfil.');
    } finally {
      setDeletingProfileId(null);
    }
  }

  async function unlockUserAccount(u: AdminUser) {
    setBusyUserId(u.id);
    try {
      const res = await apiFetch<{ message?: string }>(`/api/admin/users/${u.id}/unlock`, {
        method: 'POST',
      });
      toast.success(res.message || `Cuenta @${u.username} desbloqueada.`);
      await fetchUsers();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'No se pudo desbloquear la cuenta.');
    } finally {
      setBusyUserId(null);
    }
  }

  async function confirmDeleteUser() {
    if (!deleteTarget) return;
    setDeleting(true);
    try {
      const res = await apiFetch<{ message?: string }>(`/api/admin/users/${deleteTarget.id}`, {
        method: 'DELETE',
      });
      toast.success(res.message || 'Usuario eliminado.');
      setDeleteTarget(null);
      await fetchUsers();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'No se pudo eliminar el usuario.');
    } finally {
      setDeleting(false);
    }
  }

  const filteredUsers = users.filter((u) => {
    if (activeFilter === 'active' && u.subscription_status !== 'active') return false;
    if (activeFilter === 'suspended' && u.subscription_status === 'active') return false;
    if (activeFilter === 'admins' && !u.is_admin) return false;
    if (activeFilter === 'multi' && (u.max_profiles ?? 1) <= 1) return false;
    if (activeFilter === 'kids' && !u.allow_kids_profile) return false;
    if (activeFilter === 'adult' && !u.catalog_permissions?.adult) return false;
    const q = searchQuery.trim().toLowerCase();
    if (
      q &&
      !u.name.toLowerCase().includes(q) &&
      !u.username.toLowerCase().includes(q) &&
      !(u.email || '').toLowerCase().includes(q)
    ) {
      return false;
    }
    return true;
  });

  return (
    <AdminShell
      breadcrumb="Gestión de Usuarios"
      title="Cuentas, Perfiles y Privilegios"
      subtitle="Por defecto cada cuenta inicia con 1 perfil (configurable hasta 5), sin perfil Kids y sin catálogo Adultos (+18)."
      actions={
        <Button type="button" onClick={openCreateModal}>
          + Nuevo usuario
        </Button>
      }
    >
      {/* KPI Metrics */}
      <section style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(165px, 1fr))', gap: '0.9rem' }}>
        <Card style={{ display: 'grid', gap: '0.25rem' }}>
          <span style={{ fontSize: '0.8rem', color: 'var(--vtv-text-muted)' }}>Total usuarios</span>
          <strong className="font-display" style={{ fontSize: '1.9rem' }}>{summary.total}</strong>
        </Card>
        <Card style={{ display: 'grid', gap: '0.25rem' }}>
          <span style={{ fontSize: '0.8rem', color: 'var(--vtv-text-muted)' }}>Cuentas activas</span>
          <strong className="font-display" style={{ fontSize: '1.9rem', color: 'var(--vtv-teal-bright)' }}>{summary.active}</strong>
        </Card>
        <Card style={{ display: 'grid', gap: '0.25rem' }}>
          <span style={{ fontSize: '0.8rem', color: 'var(--vtv-text-muted)' }}>Multi-perfil (2-5)</span>
          <strong className="font-display" style={{ fontSize: '1.9rem', color: 'var(--vtv-amber-bright)' }}>{summary.multi_profile ?? 0}</strong>
        </Card>
        <Card style={{ display: 'grid', gap: '0.25rem' }}>
          <span style={{ fontSize: '0.8rem', color: 'var(--vtv-text-muted)' }}>Con perfil Kids</span>
          <strong className="font-display" style={{ fontSize: '1.9rem', color: '#67e8f9' }}>{summary.kids_enabled ?? 0}</strong>
        </Card>
        <Card style={{ display: 'grid', gap: '0.25rem' }}>
          <span style={{ fontSize: '0.8rem', color: 'var(--vtv-text-muted)' }}>Con acceso +18</span>
          <strong className="font-display" style={{ fontSize: '1.9rem', color: '#fda4af' }}>{summary.adult_enabled}</strong>
        </Card>
      </section>

      <Card style={{ display: 'grid', gap: '1.1rem' }}>
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: '0.75rem' }}>
          <Input
            style={{ maxWidth: 320 }}
            placeholder="Buscar por nombre o @usuario..."
            value={searchQuery}
            onChange={(e) => setSearchQuery(e.target.value)}
          />
          <div style={{ display: 'flex', gap: '0.45rem', flexWrap: 'wrap' }}>
            {([
              ['all', 'Todos'],
              ['active', 'Activos'],
              ['suspended', 'Suspendidos'],
              ['admins', 'Admins'],
              ['multi', 'Multi-perfil'],
              ['kids', 'Con Kids'],
              ['adult', 'Con +18'],
            ] as Array<[FilterTab, string]>).map(([val, label]) => (
              <Button
                key={val}
                type="button"
                size="sm"
                variant={activeFilter === val ? 'primary' : 'secondary'}
                onClick={() => setActiveFilter(val)}
              >
                {label}
              </Button>
            ))}
          </div>
        </div>

        {loading && users.length === 0 ? (
          <TableSkeleton rows={4} />
        ) : filteredUsers.length === 0 ? (
          <div style={{ padding: '2rem', textAlign: 'center', color: 'var(--vtv-text-muted)' }}>
            No se encontraron usuarios con los criterios seleccionados.
          </div>
        ) : (
          <div style={{ overflowX: 'auto' }}>
            <table style={{ width: '100%', borderCollapse: 'collapse', fontSize: '0.9rem' }}>
              <thead>
                <tr style={{ textAlign: 'left', color: 'var(--vtv-text-muted)', fontSize: '0.76rem', textTransform: 'uppercase', borderBottom: '1px solid var(--vtv-border)' }}>
                  <th style={{ padding: '0.75rem 0.5rem' }}>Usuario</th>
                  <th style={{ padding: '0.75rem 0.5rem' }}>Rol / Estado</th>
                  <th style={{ padding: '0.75rem 0.5rem' }}>Privilegios (clic para alternar)</th>
                  <th style={{ padding: '0.75rem 0.5rem', textAlign: 'center' }}>Perfiles</th>
                  <th style={{ padding: '0.75rem 0.5rem', textAlign: 'right' }}>Acciones</th>
                </tr>
              </thead>
              <tbody>
                {filteredUsers.map((u) => {
                  const isSelf = u.id === currentUserId;
                  const busy = busyUserId === u.id;
                  return (
                    <tr key={u.id} style={{ borderBottom: '1px solid rgba(148,163,184,0.1)' }}>
                      <td style={{ padding: '0.85rem 0.5rem' }}>
                        <div style={{ fontWeight: 700, display: 'flex', alignItems: 'center', gap: '0.45rem' }}>
                          <span>{u.name}</span>
                          {isSelf && <Badge tone="teal">TÚ</Badge>}
                        </div>
                        <div className="font-mono" style={{ fontSize: '0.8rem', color: 'var(--vtv-amber-bright)' }}>
                          @{u.username}
                        </div>
                      </td>

                      <td style={{ padding: '0.85rem 0.5rem' }}>
                        <div style={{ display: 'flex', gap: '0.35rem', flexWrap: 'wrap' }}>
                          <Badge tone={u.is_admin ? 'amber' : 'slate'}>{u.is_admin ? 'ADMIN' : 'USUARIO'}</Badge>
                          <Badge tone={u.subscription_status === 'active' ? 'teal' : 'rose'}>
                            {u.subscription_status === 'active' ? 'ACTIVO' : 'SUSPENDIDO'}
                          </Badge>
                          {u.is_locked && <Badge tone="rose">BLOQUEADO</Badge>}
                        </div>
                      </td>

                      <td style={{ padding: '0.85rem 0.5rem' }}>
                        <div style={{ display: 'flex', gap: '0.4rem', flexWrap: 'wrap' }}>
                          <button
                            type="button"
                            disabled={busy}
                            className={`vtv-badge ${u.catalog_permissions?.movies ? 'vtv-badge-teal' : 'vtv-badge-slate'}`}
                            style={{ cursor: 'pointer', opacity: u.catalog_permissions?.movies ? 1 : 0.55 }}
                            onClick={() => togglePermission(u, 'movies')}
                          >
                            {u.catalog_permissions?.movies ? '✓ ' : ''}Películas
                          </button>
                          <button
                            type="button"
                            disabled={busy}
                            className={`vtv-badge ${u.catalog_permissions?.series ? 'vtv-badge-teal' : 'vtv-badge-slate'}`}
                            style={{ cursor: 'pointer', opacity: u.catalog_permissions?.series ? 1 : 0.55 }}
                            onClick={() => togglePermission(u, 'series')}
                          >
                            {u.catalog_permissions?.series ? '✓ ' : ''}Series
                          </button>
                          <button
                            type="button"
                            disabled={busy}
                            className={`vtv-badge ${u.allow_kids_profile ? 'vtv-badge-kids' : 'vtv-badge-slate'}`}
                            style={{ cursor: 'pointer', opacity: u.allow_kids_profile ? 1 : 0.55 }}
                            onClick={() => toggleKidsProfilePermission(u)}
                          >
                            {u.allow_kids_profile ? '✓ ' : ''}Kids
                          </button>
                          <button
                            type="button"
                            disabled={busy}
                            className={`vtv-badge ${u.catalog_permissions?.adult ? 'vtv-badge-rose' : 'vtv-badge-slate'}`}
                            style={{ cursor: 'pointer', opacity: u.catalog_permissions?.adult ? 1 : 0.55 }}
                            onClick={() => togglePermission(u, 'adult')}
                          >
                            {u.catalog_permissions?.adult ? '✓ ' : ''}Adultos +18
                          </button>
                        </div>
                      </td>

                      <td style={{ padding: '0.85rem 0.5rem', textAlign: 'center' }}>
                        {(() => {
                          const maxP = u.max_profiles ?? 1;
                          const activeP = u.active_profiles_count ?? Math.min(u.profiles_count, maxP);
                          const hasRestricted = u.profiles_count > activeP;
                          return (
                            <div style={{ display: 'inline-flex', alignItems: 'center', gap: '0.4rem', flexWrap: 'wrap', justifyContent: 'center' }}>
                              <select
                                aria-label={`Límite de perfiles para ${u.username}`}
                                disabled={busy}
                                value={maxP}
                                onChange={(e) => quickUpdateMaxProfiles(u, Number(e.target.value))}
                                style={{
                                  background: 'rgba(15, 23, 42, 0.9)',
                                  color: 'var(--vtv-text-primary)',
                                  border: '1px solid var(--vtv-border)',
                                  borderRadius: 8,
                                  padding: '0.22rem 0.45rem',
                                  fontSize: '0.82rem',
                                  fontWeight: 600,
                                  cursor: 'pointer',
                                }}
                              >
                                {[1, 2, 3, 4, 5].map((n) => (
                                  <option key={n} value={n}>
                                    Máx. {n}
                                  </option>
                                ))}
                              </select>
                              <button
                                type="button"
                                onClick={() => openUserProfilesModal(u)}
                                className={`vtv-badge ${hasRestricted ? 'vtv-badge-amber' : 'vtv-badge-slate'}`}
                                style={{ cursor: 'pointer' }}
                                title={
                                  hasRestricted
                                    ? `${activeP} activos de ${u.profiles_count} creados (clic para gestionar)`
                                    : `${u.profiles_count} de ${maxP} perfiles usados (clic para ver)`
                                }
                              >
                                {activeP}/{maxP}
                                {hasRestricted ? ` (${u.profiles_count} tot.)` : ''}
                              </button>
                            </div>
                          );
                        })()}
                      </td>

                      <td style={{ padding: '0.85rem 0.5rem', textAlign: 'right' }}>
                        <div style={{ display: 'inline-flex', gap: '0.45rem' }}>
                          {u.is_locked && (
                            <Button type="button" variant="primary" size="sm" disabled={busy} onClick={() => unlockUserAccount(u)}>
                              Desbloquear
                            </Button>
                          )}
                          <Button type="button" variant="secondary" size="sm" disabled={busy} onClick={() => openEditModal(u)}>
                            Editar
                          </Button>
                          {!isSelf && (
                            <Button type="button" variant="danger" size="sm" disabled={busy} onClick={() => setDeleteTarget(u)}>
                              Eliminar
                            </Button>
                          )}
                        </div>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </Card>

      {/* Create / Edit User Modal */}
      <Modal
        open={modalOpen}
        onClose={() => setModalOpen(false)}
        title={editingUser ? `Editar @${editingUser.username}` : 'Crear nuevo usuario'}
        maxWidth={520}
      >
        <form onSubmit={onSubmitModal} style={{ padding: '1.25rem 1.4rem', display: 'grid', gap: '0.9rem' }}>
          <Field label="Nombre completo" htmlFor="u-name">
            <Input id="u-name" value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} required />
          </Field>

          <Field
            label="Nombre de usuario (para iniciar sesión)"
            htmlFor="u-username"
            hint="Minúsculas, sin espacios (3-40 caracteres: letras, números, . _ -)"
          >
            <Input
              id="u-username"
              value={form.username}
              onChange={(e) => setForm({ ...form, username: e.target.value.toLowerCase().replace(/\s+/g, '') })}
              placeholder="ej. juan.perez"
              required
            />
          </Field>

          <Field label="Correo de contacto (opcional, no se usa para login)" htmlFor="u-email">
            <Input id="u-email" type="email" value={form.email} onChange={(e) => setForm({ ...form, email: e.target.value })} placeholder="opcional@correo.com" />
          </Field>

          <Field
            label={editingUser ? 'Nueva contraseña (opcional)' : 'Contraseña (mínimo 8 caracteres)'}
            htmlFor="u-pass"
          >
            <Input
              id="u-pass"
              type="password"
              value={form.password}
              onChange={(e) => setForm({ ...form, password: e.target.value })}
              required={!editingUser}
              minLength={editingUser ? 0 : 8}
            />
          </Field>

          <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: '0.75rem' }}>
            <Field label="Rol" htmlFor="u-role">
              <Select id="u-role" value={form.is_admin ? 'admin' : 'user'} onChange={(e) => setForm({ ...form, is_admin: e.target.value === 'admin' })}>
                <option value="user">Usuario estándar</option>
                <option value="admin">Administrador</option>
              </Select>
            </Field>
            <Field label="Estado" htmlFor="u-status">
              <Select
                id="u-status"
                value={form.subscription_status}
                onChange={(e) => setForm({ ...form, subscription_status: e.target.value as 'active' | 'suspended' })}
              >
                <option value="active">Activo</option>
                <option value="suspended">Suspendido</option>
              </Select>
            </Field>
          </div>

          <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: '0.75rem' }}>
            <Field
              label="Límite de perfiles (1 a 5)"
              htmlFor="u-max-profiles"
              hint="Por defecto 1 perfil. El usuario no podrá usar ni crear más de este límite."
            >
              <Select
                id="u-max-profiles"
                value={String(form.max_profiles)}
                onChange={(e) => setForm({ ...form, max_profiles: Number(e.target.value) })}
              >
                <option value="1">1 perfil (por defecto)</option>
                <option value="2">2 perfiles</option>
                <option value="3">3 perfiles</option>
                <option value="4">4 perfiles</option>
                <option value="5">5 perfiles (máximo)</option>
              </Select>
            </Field>
            <div style={{ display: 'grid', alignContent: 'start', gap: '0.4rem', paddingTop: '0.15rem' }}>
              <span style={{ fontSize: '0.82rem', fontWeight: 600, color: 'var(--vtv-text-secondary)' }}>Perfil infantil (Kids)</span>
              <label style={{ display: 'flex', alignItems: 'center', gap: '0.55rem', cursor: 'pointer', fontSize: '0.88rem', padding: '0.52rem 0.7rem', borderRadius: 10, background: 'rgba(7,11,20,0.65)', border: '1px solid var(--vtv-border)' }}>
                <input
                  type="checkbox"
                  checked={form.allow_kids_profile}
                  onChange={(e) => setForm({ ...form, allow_kids_profile: e.target.checked })}
                />
                <span style={{ color: '#67e8f9', fontWeight: 600 }}>Permitir Kids</span>
              </label>
              <span style={{ fontSize: '0.74rem', color: 'var(--vtv-text-muted)' }}>
                Desactivado por defecto.
              </span>
            </div>
          </div>

          {editingUser &&
            (editingUser.profiles_count > form.max_profiles ||
              ((editingUser.kids_profiles_count ?? 0) > 0 && !form.allow_kids_profile)) && (
              <div
                style={{
                  padding: '0.72rem 0.85rem',
                  borderRadius: 10,
                  background: 'rgba(245, 158, 11, 0.14)',
                  border: '1px solid rgba(245, 158, 11, 0.42)',
                  color: '#fcd34d',
                  fontSize: '0.82rem',
                }}
              >
                Aviso: esta cuenta tiene {editingUser.profiles_count} perfil(es) creados
                {(editingUser.kids_profiles_count ?? 0) > 0 ? ` (${editingUser.kids_profiles_count} Kids)` : ''}. Los perfiles que excedan el límite o sean Kids deshabilitados quedarán bloqueados de inmediato y se cerrarán sus sesiones activas.
              </div>
            )}

          <div style={{ padding: '0.85rem', borderRadius: 10, background: 'rgba(7,11,20,0.65)', border: '1px solid var(--vtv-border)', display: 'grid', gap: '0.5rem' }}>
            <strong style={{ fontSize: '0.86rem' }}>Privilegios de catálogo</strong>
            <label style={{ display: 'flex', alignItems: 'center', gap: '0.55rem', cursor: 'pointer', fontSize: '0.9rem' }}>
              <input
                type="checkbox"
                checked={form.catalog_permissions.movies}
                onChange={(e) => setForm({ ...form, catalog_permissions: { ...form.catalog_permissions, movies: e.target.checked } })}
              />
              <span>Películas</span>
            </label>
            <label style={{ display: 'flex', alignItems: 'center', gap: '0.55rem', cursor: 'pointer', fontSize: '0.9rem' }}>
              <input
                type="checkbox"
                checked={form.catalog_permissions.series}
                onChange={(e) => setForm({ ...form, catalog_permissions: { ...form.catalog_permissions, series: e.target.checked } })}
              />
              <span>Series</span>
            </label>
            <label style={{ display: 'flex', alignItems: 'center', gap: '0.55rem', cursor: 'pointer', fontSize: '0.9rem' }}>
              <input
                type="checkbox"
                checked={form.catalog_permissions.adult}
                onChange={(e) => setForm({ ...form, catalog_permissions: { ...form.catalog_permissions, adult: e.target.checked } })}
              />
              <span style={{ color: '#fda4af', fontWeight: 600 }}>Catálogo Adultos (+18)</span>
            </label>
            <span style={{ fontSize: '0.76rem', color: 'var(--vtv-text-muted)' }}>
              Por seguridad, +18 siempre inicia desactivado y jamás es accesible desde perfiles Kids.
            </span>
          </div>

          {formError && <div role="alert" style={{ color: '#fda4af', fontSize: '0.88rem' }}>{formError}</div>}

          <div style={{ display: 'flex', justifyContent: 'flex-end', gap: '0.55rem' }}>
            <Button type="button" variant="secondary" onClick={() => setModalOpen(false)}>
              Cancelar
            </Button>
            <Button type="submit" loading={saving}>
              {editingUser ? 'Guardar cambios' : 'Crear usuario'}
            </Button>
          </div>
        </form>
      </Modal>

      {/* Manage User Profiles Modal */}
      <Modal
        open={Boolean(profilesModalUser)}
        onClose={() => setProfilesModalUser(null)}
        title={profilesModalUser ? `Perfiles de @${profilesModalUser.username}` : 'Perfiles'}
        maxWidth={540}
      >
        <div style={{ padding: '1.2rem 1.4rem', display: 'grid', gap: '0.9rem' }}>
          {profilesModalUser && (
            <div style={{ display: 'flex', gap: '0.5rem', flexWrap: 'wrap', alignItems: 'center' }}>
              <Badge tone="slate">Límite: {profilesModalUser.max_profiles ?? 1} perfil(es)</Badge>
              <Badge tone={profilesModalUser.allow_kids_profile ? 'kids' : 'slate'}>
                Kids: {profilesModalUser.allow_kids_profile ? 'Habilitado' : 'Deshabilitado'}
              </Badge>
            </div>
          )}

          {loadingUserProfiles ? (
            <div style={{ padding: '1rem', color: 'var(--vtv-text-muted)', fontSize: '0.9rem' }}>Cargando perfiles...</div>
          ) : userProfiles.length === 0 ? (
            <div style={{ padding: '1rem', color: 'var(--vtv-text-muted)', fontSize: '0.9rem' }}>Este usuario no tiene perfiles registrados.</div>
          ) : (
            <div style={{ display: 'grid', gap: '0.6rem' }}>
              {userProfiles.map((p) => (
                <div
                  key={p.id}
                  style={{
                    display: 'flex',
                    alignItems: 'center',
                    justifyContent: 'space-between',
                    gap: '0.75rem',
                    padding: '0.7rem 0.85rem',
                    borderRadius: 10,
                    background: 'rgba(15, 23, 42, 0.72)',
                    border: `1px solid ${p.is_active ? 'var(--vtv-border)' : 'rgba(245, 158, 11, 0.45)'}`,
                  }}
                >
                  <div style={{ display: 'grid', gap: '0.2rem' }}>
                    <div style={{ display: 'flex', alignItems: 'center', gap: '0.45rem', flexWrap: 'wrap' }}>
                      <strong style={{ fontSize: '0.92rem' }}>{p.name}</strong>
                      {p.is_kids && <Badge tone="kids">KIDS</Badge>}
                      {p.has_pin && <Badge tone="slate">PIN</Badge>}
                      {p.is_active ? (
                        <Badge tone="teal">ACTIVO</Badge>
                      ) : p.restriction_reason === 'kids_disabled' ? (
                        <Badge tone="rose">KIDS BLOQUEADO</Badge>
                      ) : (
                        <Badge tone="amber">EXCEDE LÍMITE</Badge>
                      )}
                    </div>
                  </div>
                  {userProfiles.length > 1 && (
                    <Button
                      type="button"
                      variant="danger"
                      size="sm"
                      loading={deletingProfileId === p.id}
                      onClick={() => deleteUserProfile(p)}
                    >
                      Eliminar
                    </Button>
                  )}
                </div>
              ))}
            </div>
          )}

          <div style={{ display: 'flex', justifyContent: 'flex-end' }}>
            <Button type="button" variant="secondary" onClick={() => setProfilesModalUser(null)}>
              Cerrar
            </Button>
          </div>
        </div>
      </Modal>

      {/* Delete User Confirmation Modal */}
      <Modal open={Boolean(deleteTarget)} onClose={() => setDeleteTarget(null)} title="Eliminar cuenta" maxWidth={420}>
        <div style={{ padding: '1.25rem 1.4rem', display: 'grid', gap: '1rem' }}>
          <p style={{ margin: 0, color: 'var(--vtv-text-secondary)', fontSize: '0.92rem' }}>
            ¿Eliminar definitivamente la cuenta <strong>@{deleteTarget?.username}</strong> ({deleteTarget?.name}) y todos sus perfiles?
          </p>
          <div style={{ display: 'flex', justifyContent: 'flex-end', gap: '0.55rem' }}>
            <Button type="button" variant="secondary" onClick={() => setDeleteTarget(null)}>
              Cancelar
            </Button>
            <Button type="button" variant="danger" loading={deleting} onClick={confirmDeleteUser}>
              Sí, eliminar cuenta
            </Button>
          </div>
        </div>
      </Modal>
    </AdminShell>
  );
}
