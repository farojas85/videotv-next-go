'use client';

import { useState, useEffect, useCallback, FormEvent } from 'react';
import Link from 'next/link';
import { apiFetch } from '@/lib/api';
import type { AdminUser, AdminUsersResponse, AdminUsersSummary, CatalogPermissions } from '@/lib/types';

type FilterTab = 'all' | 'active' | 'suspended' | 'admins' | 'adult';

interface UserFormState {
  name: string;
  email: string;
  password: string;
  is_admin: boolean;
  subscription_status: 'active' | 'suspended';
  catalog_permissions: CatalogPermissions;
}

const emptyForm = (): UserFormState => ({
  name: '',
  email: '',
  password: '',
  is_admin: false,
  subscription_status: 'active',
  catalog_permissions: {
    movies: true,
    series: true,
    adult: false,
  },
});

export default function AdminUsersPage() {
  const [users, setUsers] = useState<AdminUser[]>([]);
  const [summary, setSummary] = useState<AdminUsersSummary>({
    total: 0,
    active: 0,
    suspended: 0,
    admins: 0,
    adult_enabled: 0,
  });
  const [currentUserId, setCurrentUserId] = useState<string>('');
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [feedback, setFeedback] = useState('');
  const [searchQuery, setSearchQuery] = useState('');
  const [activeFilter, setActiveFilter] = useState<FilterTab>('all');
  const [busyUserId, setBusyUserId] = useState<string | null>(null);

  const [modalOpen, setModalOpen] = useState(false);
  const [editingUser, setEditingUser] = useState<AdminUser | null>(null);
  const [form, setForm] = useState<UserFormState>(emptyForm());
  const [formError, setFormError] = useState('');
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    try {
      const raw = localStorage.getItem('videotv_user');
      if (raw) {
        const parsed = JSON.parse(raw) as { id?: string };
        if (parsed.id) setCurrentUserId(parsed.id);
      }
    } catch {
      // Ignore invalid localStorage
    }
  }, []);

  const fetchUsers = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      const res = await apiFetch<AdminUsersResponse>('/api/admin/users');
      setUsers(res.data ?? []);
      if (res.summary) setSummary(res.summary);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'No tienes permisos para ver la gestión de usuarios.');
    } finally {
      setLoading(false);
    }
  }, []);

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
      email: u.email,
      password: '',
      is_admin: u.is_admin,
      subscription_status: u.subscription_status === 'suspended' ? 'suspended' : 'active',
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
    setFeedback('');

    try {
      if (editingUser) {
        const payload: Record<string, unknown> = {
          name: form.name.trim(),
          email: form.email.trim(),
          is_admin: form.is_admin,
          subscription_status: form.subscription_status,
          catalog_permissions: form.catalog_permissions,
        };
        if (form.password.trim() !== '') {
          payload.password = form.password;
        }
        const res = await apiFetch<{ message?: string }>(`/api/admin/users/${editingUser.id}`, {
          method: 'PUT',
          body: JSON.stringify(payload),
        });
        setFeedback(res.message || 'Usuario actualizado correctamente.');
      } else {
        const res = await apiFetch<{ message?: string }>('/api/admin/users', {
          method: 'POST',
          body: JSON.stringify({
            name: form.name.trim(),
            email: form.email.trim(),
            password: form.password,
            is_admin: form.is_admin,
            subscription_status: form.subscription_status,
            catalog_permissions: form.catalog_permissions,
          }),
        });
        setFeedback(res.message || 'Usuario creado correctamente.');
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
    setFeedback('');
    setError('');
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
          email: u.email,
          is_admin: u.is_admin,
          subscription_status: u.subscription_status,
          catalog_permissions: nextPerms,
        }),
      });
      const label = key === 'adult' ? 'Adultos +18' : key === 'movies' ? 'Películas' : 'Series';
      setFeedback(`${label} ${nextPerms[key] ? 'activado' : 'desactivado'} para ${u.name}.`);
      await fetchUsers();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'No se pudo actualizar el permiso.');
    } finally {
      setBusyUserId(null);
    }
  }

  async function onDeleteUser(u: AdminUser) {
    if (!confirm(`¿Eliminar definitivamente la cuenta de ${u.name} (${u.email}) y sus perfiles?`)) {
      return;
    }
    setBusyUserId(u.id);
    setFeedback('');
    setError('');
    try {
      const res = await apiFetch<{ message?: string }>(`/api/admin/users/${u.id}`, {
        method: 'DELETE',
      });
      setFeedback(res.message || 'Usuario eliminado.');
      await fetchUsers();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'No se pudo eliminar el usuario.');
    } finally {
      setBusyUserId(null);
    }
  }

  const filteredUsers = users.filter((u) => {
    if (activeFilter === 'active' && u.subscription_status !== 'active') return false;
    if (activeFilter === 'suspended' && u.subscription_status === 'active') return false;
    if (activeFilter === 'admins' && !u.is_admin) return false;
    if (activeFilter === 'adult' && !u.catalog_permissions?.adult) return false;
    const q = searchQuery.trim().toLowerCase();
    if (q && !u.name.toLowerCase().includes(q) && !u.email.toLowerCase().includes(q)) {
      return false;
    }
    return true;
  });

  const pillStyle = (enabled: boolean, isAdult = false) => ({
    padding: '0.3rem 0.65rem',
    borderRadius: 999,
    fontSize: '0.76rem',
    fontWeight: 700,
    cursor: 'pointer',
    border: enabled
      ? isAdult
        ? '1px solid #e50914'
        : '1px solid rgba(110, 231, 168, 0.5)'
      : '1px solid rgba(255, 255, 255, 0.14)',
    background: enabled
      ? isAdult
        ? 'rgba(229, 9, 20, 0.85)'
        : 'rgba(46, 204, 113, 0.18)'
      : 'rgba(255, 255, 255, 0.04)',
    color: enabled ? '#fff' : '#888',
  });

  return (
    <main style={{ maxWidth: 1120, margin: '0 auto', padding: '2rem 1.5rem 4rem', display: 'grid', gap: '1.5rem' }}>
      <header style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: '1rem' }}>
        <div style={{ display: 'flex', alignItems: 'center', gap: '0.85rem', flexWrap: 'wrap' }}>
          <Link href="/browse" className="videotv-logo" style={{ fontSize: '1.5rem' }}>
            VideoTV
          </Link>
          <span className="badge badge-red">ADMIN · GESTIÓN DE USUARIOS</span>
        </div>
        <div style={{ display: 'flex', gap: '0.6rem', flexWrap: 'wrap' }}>
          <Link href="/admin/upload" className="btn-secondary">
            Subir videos (R2)
          </Link>
          <Link href="/browse" className="btn-secondary">
            ← Volver al catálogo
          </Link>
        </div>
      </header>

      <section style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(180px, 1fr))', gap: '0.85rem' }}>
        <div className="card" style={{ textAlign: 'center' }}>
          <div style={{ fontSize: '0.82rem', color: '#aaa' }}>Total usuarios</div>
          <div style={{ fontSize: '2rem', fontWeight: 800 }}>{summary.total}</div>
        </div>
        <div className="card" style={{ textAlign: 'center' }}>
          <div style={{ fontSize: '0.82rem', color: '#aaa' }}>Cuentas activas</div>
          <div style={{ fontSize: '2rem', fontWeight: 800, color: '#6ee7a8' }}>{summary.active}</div>
        </div>
        <div className="card" style={{ textAlign: 'center' }}>
          <div style={{ fontSize: '0.82rem', color: '#aaa' }}>Administradores</div>
          <div style={{ fontSize: '2rem', fontWeight: 800, color: '#f5c542' }}>{summary.admins}</div>
        </div>
        <div className="card" style={{ textAlign: 'center' }}>
          <div style={{ fontSize: '0.82rem', color: '#aaa' }}>Con acceso +18</div>
          <div style={{ fontSize: '2rem', fontWeight: 800, color: '#ff4d5a' }}>{summary.adult_enabled}</div>
        </div>
      </section>

      <section className="card" style={{ display: 'grid', gap: '1.1rem' }}>
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'flex-start', flexWrap: 'wrap', gap: '1rem' }}>
          <div>
            <h1 style={{ margin: '0 0 0.35rem', fontSize: '1.35rem' }}>Cuentas y privilegios de catálogo</h1>
            <p style={{ margin: 0, color: '#aaa', fontSize: '0.88rem' }}>
              Por defecto, el catálogo <strong>Adultos (+18)</strong> está desactivado para todos los usuarios (incluidos administradores). Haz clic en la etiqueta <strong>Adultos +18</strong> o edita la cuenta para habilitarlo.
            </p>
          </div>
          <button type="button" className="btn-primary" onClick={openCreateModal}>
            + Nuevo usuario
          </button>
        </div>

        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: '0.75rem' }}>
          <input
            className="input"
            style={{ maxWidth: 320 }}
            placeholder="Buscar por nombre o correo..."
            value={searchQuery}
            onChange={(e) => setSearchQuery(e.target.value)}
          />
          <div style={{ display: 'flex', gap: '0.45rem', flexWrap: 'wrap' }}>
            {([
              ['all', 'Todos'],
              ['active', 'Activos'],
              ['suspended', 'Suspendidos'],
              ['admins', 'Admins'],
              ['adult', 'Con +18'],
            ] as Array<[FilterTab, string]>).map(([val, label]) => (
              <button
                key={val}
                type="button"
                className={activeFilter === val ? 'btn-primary' : 'btn-secondary'}
                style={{ padding: '0.42rem 0.8rem', fontSize: '0.82rem' }}
                onClick={() => setActiveFilter(val)}
              >
                {label}
              </button>
            ))}
          </div>
        </div>

        {error && <div style={{ color: '#ff6b6b', fontSize: '0.9rem' }}>{error}</div>}
        {feedback && <div style={{ color: '#6ee7a8', fontSize: '0.9rem' }}>{feedback}</div>}

        {loading && users.length === 0 ? (
          <div style={{ padding: '2rem', textAlign: 'center', color: '#aaa' }}>Cargando usuarios...</div>
        ) : filteredUsers.length === 0 ? (
          <div style={{ padding: '2rem', textAlign: 'center', color: '#aaa' }}>
            No se encontraron usuarios con los criterios seleccionados.
          </div>
        ) : (
          <div style={{ overflowX: 'auto' }}>
            <table style={{ width: '100%', borderCollapse: 'collapse', fontSize: '0.9rem' }}>
              <thead>
                <tr style={{ textAlign: 'left', color: '#aaa', fontSize: '0.78rem', textTransform: 'uppercase', borderBottom: '1px solid #333' }}>
                  <th style={{ padding: '0.75rem 0.5rem' }}>Usuario</th>
                  <th style={{ padding: '0.75rem 0.5rem' }}>Rol / Estado</th>
                  <th style={{ padding: '0.75rem 0.5rem' }}>Privilegios de Catálogo (clic para alternar)</th>
                  <th style={{ padding: '0.75rem 0.5rem', textAlign: 'center' }}>Perfiles</th>
                  <th style={{ padding: '0.75rem 0.5rem', textAlign: 'right' }}>Acciones</th>
                </tr>
              </thead>
              <tbody>
                {filteredUsers.map((u) => {
                  const isSelf = u.id === currentUserId;
                  const busy = busyUserId === u.id;
                  return (
                    <tr key={u.id} style={{ borderBottom: '1px solid rgba(255,255,255,0.08)' }}>
                      <td style={{ padding: '0.85rem 0.5rem' }}>
                        <div style={{ fontWeight: 700, display: 'flex', alignItems: 'center', gap: '0.45rem' }}>
                          <span>{u.name}</span>
                          {isSelf && <span className="badge badge-blue">TÚ</span>}
                        </div>
                        <div style={{ fontSize: '0.8rem', color: '#999' }}>{u.email}</div>
                      </td>

                      <td style={{ padding: '0.85rem 0.5rem' }}>
                        <div style={{ display: 'flex', gap: '0.35rem', flexWrap: 'wrap' }}>
                          <span className={`badge ${u.is_admin ? 'badge-red' : 'badge-dark'}`}>
                            {u.is_admin ? 'ADMIN' : 'USUARIO'}
                          </span>
                          <span
                            className="badge"
                            style={{
                              background: u.subscription_status === 'active' ? 'rgba(46,204,113,0.22)' : 'rgba(229,9,20,0.35)',
                              color: u.subscription_status === 'active' ? '#6ee7a8' : '#ff8a92',
                            }}
                          >
                            {u.subscription_status === 'active' ? 'ACTIVO' : 'SUSPENDIDO'}
                          </span>
                        </div>
                      </td>

                      <td style={{ padding: '0.85rem 0.5rem' }}>
                        <div style={{ display: 'flex', gap: '0.4rem', flexWrap: 'wrap' }}>
                          <button
                            type="button"
                            disabled={busy}
                            style={pillStyle(Boolean(u.catalog_permissions?.movies))}
                            onClick={() => togglePermission(u, 'movies')}
                            title="Activar/desactivar Películas"
                          >
                            {u.catalog_permissions?.movies ? '✓ ' : ''}Películas
                          </button>
                          <button
                            type="button"
                            disabled={busy}
                            style={pillStyle(Boolean(u.catalog_permissions?.series))}
                            onClick={() => togglePermission(u, 'series')}
                            title="Activar/desactivar Series"
                          >
                            {u.catalog_permissions?.series ? '✓ ' : ''}Series
                          </button>
                          <button
                            type="button"
                            disabled={busy}
                            style={pillStyle(Boolean(u.catalog_permissions?.adult), true)}
                            onClick={() => togglePermission(u, 'adult')}
                            title="Activar/desactivar catálogo Adultos +18"
                          >
                            {u.catalog_permissions?.adult ? '✓ ' : ''}Adultos +18
                          </button>
                        </div>
                      </td>

                      <td style={{ padding: '0.85rem 0.5rem', textAlign: 'center' }}>
                        <span className="badge badge-dark">{u.profiles_count} / 5</span>
                      </td>

                      <td style={{ padding: '0.85rem 0.5rem', textAlign: 'right' }}>
                        <div style={{ display: 'inline-flex', gap: '0.45rem' }}>
                          <button
                            type="button"
                            className="btn-secondary"
                            style={{ padding: '0.35rem 0.75rem', fontSize: '0.8rem' }}
                            disabled={busy}
                            onClick={() => openEditModal(u)}
                          >
                            Editar
                          </button>
                          {!isSelf && (
                            <button
                              type="button"
                              className="btn-secondary"
                              style={{
                                padding: '0.35rem 0.75rem',
                                fontSize: '0.8rem',
                                background: 'rgba(229,9,20,0.28)',
                                borderColor: 'rgba(229,9,20,0.5)',
                              }}
                              disabled={busy}
                              onClick={() => onDeleteUser(u)}
                            >
                              Eliminar
                            </button>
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
      </section>

      {modalOpen && (
        <div className="modal-backdrop" onClick={() => setModalOpen(false)}>
          <div className="modal-panel" style={{ maxWidth: 520, padding: '1.5rem' }} onClick={(e) => e.stopPropagation()}>
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: '1rem' }}>
              <h2 style={{ margin: 0 }}>{editingUser ? 'Editar usuario' : 'Nuevo usuario'}</h2>
              <button type="button" className="circle-btn btn-videotv-glass" onClick={() => setModalOpen(false)}>
                ✕
              </button>
            </div>

            <form onSubmit={onSubmitModal} style={{ display: 'grid', gap: '0.9rem' }}>
              <label style={{ display: 'grid', gap: '0.3rem', fontSize: '0.88rem' }}>
                <span>Nombre completo</span>
                <input
                  className="input"
                  value={form.name}
                  onChange={(e) => setForm({ ...form, name: e.target.value })}
                  required
                />
              </label>

              <label style={{ display: 'grid', gap: '0.3rem', fontSize: '0.88rem' }}>
                <span>Correo electrónico</span>
                <input
                  className="input"
                  type="email"
                  value={form.email}
                  onChange={(e) => setForm({ ...form, email: e.target.value })}
                  required
                />
              </label>

              <label style={{ display: 'grid', gap: '0.3rem', fontSize: '0.88rem' }}>
                <span>{editingUser ? 'Nueva contraseña (dejar vacío para no cambiar)' : 'Contraseña (mínimo 8 caracteres)'}</span>
                <input
                  className="input"
                  type="password"
                  value={form.password}
                  onChange={(e) => setForm({ ...form, password: e.target.value })}
                  required={!editingUser}
                  minLength={editingUser ? 0 : 8}
                />
              </label>

              <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: '0.75rem' }}>
                <label style={{ display: 'grid', gap: '0.3rem', fontSize: '0.88rem' }}>
                  <span>Rol</span>
                  <select
                    className="input"
                    value={form.is_admin ? 'admin' : 'user'}
                    onChange={(e) => setForm({ ...form, is_admin: e.target.value === 'admin' })}
                  >
                    <option value="user">Usuario estándar</option>
                    <option value="admin">Administrador</option>
                  </select>
                </label>

                <label style={{ display: 'grid', gap: '0.3rem', fontSize: '0.88rem' }}>
                  <span>Estado</span>
                  <select
                    className="input"
                    value={form.subscription_status}
                    onChange={(e) => setForm({ ...form, subscription_status: e.target.value as 'active' | 'suspended' })}
                  >
                    <option value="active">Activo</option>
                    <option value="suspended">Suspendido</option>
                  </select>
                </label>
              </div>

              <div
                style={{
                  padding: '0.85rem',
                  borderRadius: 8,
                  background: 'rgba(255,255,255,0.04)',
                  border: '1px solid #333',
                  display: 'grid',
                  gap: '0.55rem',
                }}
              >
                <strong style={{ fontSize: '0.88rem' }}>Privilegios de catálogo</strong>
                <label style={{ display: 'flex', alignItems: 'center', gap: '0.55rem', cursor: 'pointer' }}>
                  <input
                    type="checkbox"
                    checked={form.catalog_permissions.movies}
                    onChange={(e) =>
                      setForm({
                        ...form,
                        catalog_permissions: { ...form.catalog_permissions, movies: e.target.checked },
                      })
                    }
                  />
                  <span>Películas</span>
                </label>
                <label style={{ display: 'flex', alignItems: 'center', gap: '0.55rem', cursor: 'pointer' }}>
                  <input
                    type="checkbox"
                    checked={form.catalog_permissions.series}
                    onChange={(e) =>
                      setForm({
                        ...form,
                        catalog_permissions: { ...form.catalog_permissions, series: e.target.checked },
                      })
                    }
                  />
                  <span>Series</span>
                </label>
                <label style={{ display: 'flex', alignItems: 'center', gap: '0.55rem', cursor: 'pointer' }}>
                  <input
                    type="checkbox"
                    checked={form.catalog_permissions.adult}
                    onChange={(e) =>
                      setForm({
                        ...form,
                        catalog_permissions: { ...form.catalog_permissions, adult: e.target.checked },
                      })
                    }
                  />
                  <span style={{ color: '#ff8a92', fontWeight: 600 }}>Catálogo Adultos (+18)</span>
                </label>
                <span style={{ fontSize: '0.78rem', color: '#999' }}>
                  El acceso +18 inicia desactivado por defecto y siempre queda bloqueado en perfiles Kids.
                </span>
              </div>

              {formError && <div style={{ color: '#ff6b6b', fontSize: '0.88rem' }}>{formError}</div>}

              <div style={{ display: 'flex', justifyContent: 'flex-end', gap: '0.6rem', marginTop: '0.25rem' }}>
                <button type="button" className="btn-secondary" onClick={() => setModalOpen(false)}>
                  Cancelar
                </button>
                <button type="submit" className="btn-primary" disabled={saving}>
                  {saving ? 'Guardando...' : editingUser ? 'Guardar cambios' : 'Crear usuario'}
                </button>
              </div>
            </form>
          </div>
        </div>
      )}
    </main>
  );
}
