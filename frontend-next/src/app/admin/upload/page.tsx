'use client';

import { useState, useEffect, useCallback, FormEvent } from 'react';
import Link from 'next/link';
import { apiFetch } from '@/lib/api';
import type { AdminCatalogResponse, AdminSeriesResponse, AdminSeriesSummary, MediaItem } from '@/lib/types';

interface AdminMediaStatus {
  jellyfin_active: boolean;
  jellyfin_configured: boolean;
  r2_configured: boolean;
  tmdb_configured: boolean;
  omdb_configured: boolean;
}

interface JellyfinSyncSummary {
  total: number;
  synced: number;
  failed: number;
  errors?: string[];
}

interface ScanItemResult {
  item_id: string;
  key: string;
  title: string;
  type: string;
  is_adult?: boolean;
  year?: number;
  tmdb_matched: boolean;
  probe_ok: boolean;
  preview_generated: boolean;
  metadata_sources?: string[];
  warnings?: string[];
  error?: string;
}

interface ScanSummary {
  scanned: number;
  indexed: number;
  failed: number;
  items: ScanItemResult[];
}

export default function AdminUploadPage() {
  const [title, setTitle] = useState('');
  const [year, setYear] = useState(2026);
  const [type, setType] = useState<'movie' | 'show' | 'adult'>('movie');
  const [overview, setOverview] = useState('');
  const [genresInput, setGenresInput] = useState('');
  const [season, setSeason] = useState(1);
  const [episode, setEpisode] = useState(1);
  const [episodeTitle, setEpisodeTitle] = useState('');
  const [file, setFile] = useState<File | null>(null);
  const [status, setStatus] = useState('');
  const [uploading, setUploading] = useState(false);
  const [indexResult, setIndexResult] = useState<ScanItemResult | null>(null);

  const [scanPrefix, setScanPrefix] = useState('');
  const [scanning, setScanning] = useState(false);
  const [scanError, setScanError] = useState('');
  const [scanSummary, setScanSummary] = useState<ScanSummary | null>(null);

  const [mediaStatus, setMediaStatus] = useState<AdminMediaStatus | null>(null);
  const [syncingJellyfin, setSyncingJellyfin] = useState(false);
  const [jellyfinError, setJellyfinError] = useState('');
  const [jellyfinSummary, setJellyfinSummary] = useState<JellyfinSyncSummary | null>(null);

  const [catalogItems, setCatalogItems] = useState<MediaItem[]>([]);
  const [catalogCounts, setCatalogCounts] = useState({ movies: 0, series: 0, adult: 0, total: 0 });
  const [catalogFilter, setCatalogFilter] = useState<'all' | 'movies' | 'series' | 'adult'>('all');
  const [catalogSearch, setCatalogSearch] = useState('');
  const [catalogBusyId, setCatalogBusyId] = useState<string | null>(null);
  const [catalogMessage, setCatalogMessage] = useState('');
  const [availableSeries, setAvailableSeries] = useState<AdminSeriesSummary[]>([]);
  const [seriesMode, setSeriesMode] = useState<'existing' | 'new'>('new');
  const [selectedSeriesFolder, setSelectedSeriesFolder] = useState('');

  const loadCatalog = useCallback(async () => {
    try {
      const [catRes, serRes] = await Promise.all([
        apiFetch<AdminCatalogResponse>('/api/admin/media/catalog'),
        apiFetch<AdminSeriesResponse>('/api/admin/media/series').catch(() => ({ status: 'ok', data: [] })),
      ]);
      setCatalogItems(catRes.data ?? []);
      if (catRes.counts) {
        setCatalogCounts(catRes.counts);
      }
      const seriesList = serRes.data ?? [];
      setAvailableSeries(seriesList);
    } catch {
      // Non-fatal
    }
  }, []);

  function onSelectExistingSeries(folderName: string) {
    setSelectedSeriesFolder(folderName);
    const found = availableSeries.find((s) => s.folder_name === folderName);
    if (!found) return;
    setTitle(found.title);
    if (found.year) setYear(found.year);
    setSeason(found.latest_season || 1);
    setEpisode(found.next_episode || 1);
  }

  useEffect(() => {
    let cancelled = false;
    apiFetch<AdminMediaStatus>('/api/admin/media/status')
      .then((res) => {
        if (!cancelled) setMediaStatus(res);
      })
      .catch(() => {});
    loadCatalog();
    return () => {
      cancelled = true;
    };
  }, [loadCatalog]);

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    if (!file) return;
    setUploading(true);
    setIndexResult(null);
    setStatus('Generando Presigned PUT URL...');
    try {
      const presign = await apiFetch<{ target_path: string; upload_url: string; headers: Record<string, string> }>(
        '/api/admin/media/presigned-upload-url',
        {
          method: 'POST',
          body: JSON.stringify({
            type,
            title,
            year,
            filename: file.name,
            season,
            episode,
            episode_title: episodeTitle,
          }),
        }
      );

      setStatus(`URL generada para ${presign.target_path}. Subiendo a R2...`);
      const uploadRes = await fetch(presign.upload_url, {
        method: 'PUT',
        headers: presign.headers,
        body: file,
      });
      if (!uploadRes.ok) {
        throw new Error(`Error al subir a R2 (HTTP ${uploadRes.status})`);
      }

      setStatus(`Subida completada en R2: ${presign.target_path}. Indexando metadatos...`);
      const parsedGenres = genresInput
        .split(',')
        .map((g) => g.trim())
        .filter(Boolean);
      const indexed = await apiFetch<ScanItemResult>('/api/admin/media/index', {
        method: 'POST',
        body: JSON.stringify({
          key: presign.target_path,
          type,
          is_adult: type === 'adult',
          title,
          year,
          overview: overview.trim() || undefined,
          genres: parsedGenres.length > 0 ? parsedGenres : undefined,
          season: type === 'show' ? season : 0,
          episode: type === 'show' ? episode : 0,
          episode_title: type === 'show' ? episodeTitle : '',
        }),
      });
      setIndexResult(indexed);
      setStatus(`Subida e indexación completadas: ${indexed.title} (${indexed.item_id})`);
      await loadCatalog();
    } catch (err) {
      setStatus(err instanceof Error ? err.message : 'Error al subir');
    } finally {
      setUploading(false);
    }
  }

  async function onScanCatalog() {
    setScanning(true);
    setScanError('');
    setScanSummary(null);
    try {
      const summary = await apiFetch<ScanSummary>('/api/admin/media/scan', {
        method: 'POST',
        body: JSON.stringify({ prefix: scanPrefix.trim() }),
      });
      setScanSummary(summary);
      await loadCatalog();
    } catch (err) {
      setScanError(err instanceof Error ? err.message : 'Error al escanear catálogo R2');
    } finally {
      setScanning(false);
    }
  }

  async function onSyncJellyfin() {
    setSyncingJellyfin(true);
    setJellyfinError('');
    setJellyfinSummary(null);
    try {
      const summary = await apiFetch<JellyfinSyncSummary>('/api/admin/media/sync-jellyfin', {
        method: 'POST',
      });
      setJellyfinSummary(summary);
      await loadCatalog();
    } catch (err) {
      setJellyfinError(err instanceof Error ? err.message : 'Error al sincronizar catálogo desde Jellyfin');
    } finally {
      setSyncingJellyfin(false);
    }
  }

  async function onToggleAdult(item: MediaItem) {
    setCatalogBusyId(item.jellyfin_item_id);
    setCatalogMessage('');
    try {
      const res = await apiFetch<{ message?: string }>(`/api/admin/media/catalog/${item.jellyfin_item_id}`, {
        method: 'PATCH',
        body: JSON.stringify({ is_adult: !item.is_adult }),
      });
      if (res.message) setCatalogMessage(res.message);
      await loadCatalog();
    } catch (err) {
      setCatalogMessage(err instanceof Error ? err.message : 'Error al actualizar categoría');
    } finally {
      setCatalogBusyId(null);
    }
  }

  async function onDeleteItem(item: MediaItem) {
    if (!confirm(`¿Eliminar "${item.title}" del catálogo de la base de datos? (El archivo en R2 no se borra)`)) {
      return;
    }
    setCatalogBusyId(item.jellyfin_item_id);
    setCatalogMessage('');
    try {
      await apiFetch(`/api/admin/media/catalog/${item.jellyfin_item_id}`, { method: 'DELETE' });
      setCatalogMessage(`"${item.title}" eliminado del catálogo.`);
      await loadCatalog();
    } catch (err) {
      setCatalogMessage(err instanceof Error ? err.message : 'Error al eliminar');
    } finally {
      setCatalogBusyId(null);
    }
  }

  const filteredCatalog = catalogItems.filter((item) => {
    if (catalogFilter === 'adult' && !item.is_adult) return false;
    if (catalogFilter === 'movies' && (item.is_adult || item.type !== 'Movie')) return false;
    if (catalogFilter === 'series' && (item.is_adult || item.type !== 'Series')) return false;
    const q = catalogSearch.trim().toLowerCase();
    if (q && !item.title.toLowerCase().includes(q)) return false;
    return true;
  });

  const badgeStyle = (active: boolean) => ({
    display: 'inline-flex',
    alignItems: 'center',
    gap: '0.35rem',
    padding: '0.2rem 0.6rem',
    borderRadius: 999,
    fontSize: '0.78rem',
    fontWeight: 600,
    background: active ? 'rgba(46, 204, 113, 0.16)' : 'rgba(255, 255, 255, 0.07)',
    color: active ? '#6ee7a8' : '#aaa',
    border: `1px solid ${active ? 'rgba(46, 204, 113, 0.4)' : 'rgba(255, 255, 255, 0.12)'}`,
  });

  return (
    <main style={{ maxWidth: 880, margin: '0 auto', padding: '2rem', display: 'grid', gap: '1.5rem' }}>
      <div style={{ display: 'grid', gap: '0.65rem' }}>
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: '0.6rem' }}>
          <Link href="/browse" className="btn-secondary">← Volver al catálogo</Link>
          <Link href="/admin/users" className="btn-primary">Gestión de Usuarios</Link>
        </div>
        <h1 style={{ margin: 0 }}>Subida directa a Cloudflare R2</h1>
        {mediaStatus && (
          <div style={{ display: 'flex', flexWrap: 'wrap', gap: '0.45rem' }}>
            <span style={badgeStyle(mediaStatus.r2_configured)}>
              R2: {mediaStatus.r2_configured ? 'Configurado' : 'Sin configurar'}
            </span>
            <span style={badgeStyle(mediaStatus.tmdb_configured)}>
              TMDB: {mediaStatus.tmdb_configured ? 'Configurado' : 'Sin configurar'}
            </span>
            <span style={badgeStyle(mediaStatus.omdb_configured)}>
              OMDb: {mediaStatus.omdb_configured ? 'Configurado' : 'Sin configurar'}
            </span>
            <span style={badgeStyle(mediaStatus.jellyfin_active)}>
              Jellyfin: {mediaStatus.jellyfin_active ? 'Activo' : 'Desactivado'}
            </span>
          </div>
        )}
      </div>

      <form onSubmit={onSubmit} className="card" style={{ display: 'grid', gap: '0.85rem' }}>
        <select
          className="input"
          value={type}
          onChange={(e) => {
            const next = e.target.value as 'movie' | 'show' | 'adult';
            setType(next);
            if (next === 'show' && availableSeries.length > 0 && seriesMode === 'existing' && !selectedSeriesFolder) {
              onSelectExistingSeries(availableSeries[0].folder_name);
            }
          }}
        >
          <option value="movie">Película (movies/)</option>
          <option value="show">Serie (shows/)</option>
          <option value="adult">Adultos +18 (adult/)</option>
        </select>

        {type === 'show' && (
          <div style={{ display: 'grid', gap: '0.55rem', padding: '0.75rem', borderRadius: 8, background: 'rgba(255,255,255,0.03)', border: '1px solid #333' }}>
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: '0.5rem', flexWrap: 'wrap' }}>
              <span style={{ fontSize: '0.85rem', color: '#ccc', fontWeight: 600 }}>
                {seriesMode === 'existing' ? `Serie existente (${availableSeries.length})` : 'Nueva serie'}
              </span>
              <div style={{ display: 'flex', gap: '0.4rem' }}>
                {availableSeries.length > 0 && (
                  <button
                    type="button"
                    className={seriesMode === 'existing' ? 'btn-primary' : 'btn-secondary'}
                    style={{ padding: '0.3rem 0.65rem', fontSize: '0.78rem' }}
                    onClick={() => {
                      setSeriesMode('existing');
                      if (availableSeries[0]) onSelectExistingSeries(selectedSeriesFolder || availableSeries[0].folder_name);
                    }}
                  >
                    Usar serie existente
                  </button>
                )}
                <button
                  type="button"
                  className={seriesMode === 'new' ? 'btn-primary' : 'btn-secondary'}
                  style={{ padding: '0.3rem 0.65rem', fontSize: '0.78rem' }}
                  onClick={() => {
                    setSeriesMode('new');
                    setSelectedSeriesFolder('');
                    setTitle('');
                    setSeason(1);
                    setEpisode(1);
                  }}
                >
                  + Nueva serie
                </button>
              </div>
            </div>

            {seriesMode === 'existing' && availableSeries.length > 0 && (
              <select
                className="input"
                value={selectedSeriesFolder}
                onChange={(e) => onSelectExistingSeries(e.target.value)}
              >
                <option value="">Selecciona una serie...</option>
                {availableSeries.map((s) => (
                  <option key={s.folder_name} value={s.folder_name}>
                    {s.title} {s.year ? `(${s.year})` : ''} · {s.episodes_count} {s.episodes_count === 1 ? 'capítulo' : 'capítulos'} (sig: T{s.latest_season}·E{s.next_episode})
                  </option>
                ))}
              </select>
            )}
          </div>
        )}

        <input className="input" placeholder="Título" value={title} onChange={(e) => setTitle(e.target.value)} required />
        <input className="input" type="number" value={year} onChange={(e) => setYear(Number(e.target.value))} required />
        <textarea
          className="input"
          placeholder="Sinopsis (opcional)"
          value={overview}
          onChange={(e) => setOverview(e.target.value)}
          rows={3}
        />
        <input
          className="input"
          placeholder="Géneros (opcional, separados por coma)"
          value={genresInput}
          onChange={(e) => setGenresInput(e.target.value)}
        />
        {type === 'show' && (
          <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr 2fr', gap: '0.5rem' }}>
            <input className="input" type="number" value={season} onChange={(e) => setSeason(Number(e.target.value))} placeholder="Temp" />
            <input className="input" type="number" value={episode} onChange={(e) => setEpisode(Number(e.target.value))} placeholder="Ep" />
            <input className="input" value={episodeTitle} onChange={(e) => setEpisodeTitle(e.target.value)} placeholder="Título episodio" />
          </div>
        )}
        <input type="file" accept=".mp4,.mkv,.webm,.mov,.avi,.srt,.vtt" onChange={(e) => setFile(e.target.files?.[0] ?? null)} required />
        <button className="btn-primary" type="submit" disabled={uploading}>
          {uploading ? 'Procesando...' : 'Firmar, Subir e Indexar'}
        </button>
        {status && <p style={{ color: '#ccc', margin: 0 }}>{status}</p>}

        {indexResult && (
          <div style={{ padding: '0.75rem', borderRadius: 8, background: 'rgba(255,255,255,0.05)', fontSize: '0.9rem', display: 'grid', gap: '0.35rem' }}>
            <strong>Resultado de indexación</strong>
            <div>
              ID: <code>{indexResult.item_id}</code> · {indexResult.is_adult ? 'Adultos +18' : indexResult.type}
              {indexResult.year ? ` (${indexResult.year})` : ''}
            </div>
            <div>
              TMDB: {indexResult.tmdb_matched ? 'Encontrado' : 'Sin coincidencia'} ·
              ffprobe: {indexResult.probe_ok ? 'OK' : 'No disponible'} ·
              Miniatura: {indexResult.preview_generated ? 'Generada' : 'No generada'}
            </div>
            {indexResult.metadata_sources && indexResult.metadata_sources.length > 0 && (
              <div style={{ color: '#9ecbff' }}>
                Fuentes: {indexResult.metadata_sources.join(', ')}
              </div>
            )}
            {indexResult.warnings && indexResult.warnings.length > 0 && (
              <ul style={{ margin: '0.25rem 0 0', paddingLeft: '1.2rem', color: '#f5c542' }}>
                {indexResult.warnings.map((w, idx) => (
                  <li key={idx}>{w}</li>
                ))}
              </ul>
            )}
          </div>
        )}
      </form>

      <section className="card" style={{ display: 'grid', gap: '0.85rem' }}>
        <h2 style={{ margin: 0 }}>Escanear catálogo R2</h2>
        <p style={{ color: '#aaa', margin: 0, fontSize: '0.9rem' }}>
          Recorre <code>movies/</code>, <code>shows/</code> y <code>adult/</code> en Cloudflare R2, obtiene metadatos de TMDB, analiza pistas con ffprobe y clasifica automáticamente los videos en <code>adult/</code> como <strong>+18</strong>.
        </p>
        <div style={{ display: 'flex', gap: '0.5rem', flexWrap: 'wrap' }}>
          <input
            className="input"
            placeholder="Prefijo opcional (ej. movies/, shows/ o adult/)"
            value={scanPrefix}
            onChange={(e) => setScanPrefix(e.target.value)}
            style={{ flex: 1, minWidth: 220 }}
          />
          <button className="btn-primary" type="button" onClick={onScanCatalog} disabled={scanning}>
            {scanning ? 'Escaneando...' : 'Escanear catálogo R2'}
          </button>
        </div>

        {scanError && <p style={{ color: '#ff6b6b', margin: 0 }}>{scanError}</p>}

        {scanSummary && (
          <div style={{ display: 'grid', gap: '0.75rem' }}>
            <div style={{ display: 'flex', gap: '1.25rem', fontSize: '0.95rem' }}>
              <span><strong>Escaneados:</strong> {scanSummary.scanned}</span>
              <span><strong>Indexados:</strong> {scanSummary.indexed}</span>
              <span><strong>Fallidos:</strong> {scanSummary.failed}</span>
            </div>

            {scanSummary.items.length > 0 && (
              <div style={{ display: 'grid', gap: '0.5rem', maxHeight: 320, overflowY: 'auto' }}>
                {scanSummary.items.map((item) => (
                  <div
                    key={item.item_id}
                    style={{ padding: '0.65rem', borderRadius: 6, background: 'rgba(255,255,255,0.04)', fontSize: '0.85rem', display: 'grid', gap: '0.2rem' }}
                  >
                    <div style={{ display: 'flex', alignItems: 'center', gap: '0.45rem', flexWrap: 'wrap' }}>
                      <strong>{item.title}</strong> {item.year ? `(${item.year})` : ''} · {item.type}
                      {item.is_adult && <span className="badge badge-red">+18</span>}
                    </div>
                    <div style={{ color: '#999', wordBreak: 'break-all' }}>{item.key}</div>
                    <div>
                      TMDB: {item.tmdb_matched ? 'Sí' : 'No'} ·
                      ffprobe: {item.probe_ok ? 'OK' : 'No'} ·
                      Miniatura: {item.preview_generated ? 'Sí' : 'No'}
                    </div>
                    {item.metadata_sources && item.metadata_sources.length > 0 && (
                      <div style={{ color: '#9ecbff' }}>Fuentes: {item.metadata_sources.join(', ')}</div>
                    )}
                    {item.error && <div style={{ color: '#ff6b6b' }}>Error: {item.error}</div>}
                    {item.warnings && item.warnings.length > 0 && (
                      <div style={{ color: '#f5c542' }}>Avisos: {item.warnings.join(' | ')}</div>
                    )}
                  </div>
                ))}
              </div>
            )}
          </div>
        )}
      </section>

      <section className="card" style={{ display: 'grid', gap: '0.85rem' }}>
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: '0.5rem' }}>
          <h2 style={{ margin: 0 }}>Catálogo indexado ({catalogCounts.total})</h2>
          <div style={{ display: 'flex', gap: '0.4rem', flexWrap: 'wrap', fontSize: '0.8rem' }}>
            <span className="badge badge-dark">Películas: {catalogCounts.movies}</span>
            <span className="badge badge-blue">Series: {catalogCounts.series}</span>
            <span className="badge badge-red">Adultos +18: {catalogCounts.adult}</span>
          </div>
        </div>

        <div style={{ display: 'flex', gap: '0.5rem', flexWrap: 'wrap', alignItems: 'center' }}>
          <input
            className="input"
            placeholder="Filtrar por título..."
            value={catalogSearch}
            onChange={(e) => setCatalogSearch(e.target.value)}
            style={{ flex: 1, minWidth: 200 }}
          />
          {(['all', 'movies', 'series', 'adult'] as const).map((tab) => (
            <button
              key={tab}
              type="button"
              className={catalogFilter === tab ? 'btn-primary' : 'btn-secondary'}
              style={{ padding: '0.45rem 0.85rem', fontSize: '0.82rem' }}
              onClick={() => setCatalogFilter(tab)}
            >
              {tab === 'all' ? 'Todos' : tab === 'movies' ? 'Películas' : tab === 'series' ? 'Series' : 'Adultos +18'}
            </button>
          ))}
        </div>

        {catalogMessage && <p style={{ color: '#6ee7a8', margin: 0, fontSize: '0.9rem' }}>{catalogMessage}</p>}

        {filteredCatalog.length === 0 ? (
          <p style={{ color: '#999', margin: 0, fontSize: '0.9rem' }}>No hay ítems en esta vista.</p>
        ) : (
          <div style={{ display: 'grid', gap: '0.5rem', maxHeight: 400, overflowY: 'auto' }}>
            {filteredCatalog.map((item) => {
              const busy = catalogBusyId === item.jellyfin_item_id;
              return (
                <div
                  key={item.jellyfin_item_id}
                  style={{
                    display: 'flex',
                    alignItems: 'center',
                    justifyContent: 'space-between',
                    gap: '0.75rem',
                    padding: '0.65rem 0.8rem',
                    borderRadius: 8,
                    background: 'rgba(255,255,255,0.04)',
                    border: '1px solid rgba(255,255,255,0.08)',
                    flexWrap: 'wrap',
                  }}
                >
                  <div style={{ minWidth: 0, flex: 1 }}>
                    <div style={{ display: 'flex', alignItems: 'center', gap: '0.45rem', flexWrap: 'wrap' }}>
                      <strong>{item.title}</strong>
                      {item.type === 'Series' && (item.season || item.episode) ? (
                        <span className="badge badge-blue">
                          T{item.season || 1}·E{item.episode || 1}
                        </span>
                      ) : null}
                      {item.type === 'Series' && item.episode_title && (
                        <span style={{ color: '#ddd', fontSize: '0.84rem' }}>— {item.episode_title}</span>
                      )}
                      {item.year && <span style={{ color: '#aaa', fontSize: '0.82rem' }}>({item.year})</span>}
                      <span className={`badge ${item.is_adult ? 'badge-red' : item.type === 'Series' ? 'badge-blue' : 'badge-dark'}`}>
                        {item.is_adult ? 'ADULTOS +18' : item.type === 'Series' ? 'SERIE' : 'PELÍCULA'}
                      </span>
                    </div>
                  </div>
                  <div style={{ display: 'flex', gap: '0.45rem' }}>
                    <button
                      type="button"
                      className="btn-secondary"
                      style={{ padding: '0.35rem 0.7rem', fontSize: '0.78rem' }}
                      disabled={busy}
                      onClick={() => onToggleAdult(item)}
                    >
                      {item.is_adult ? 'Mover a Estándar' : 'Marcar +18'}
                    </button>
                    <button
                      type="button"
                      className="btn-secondary"
                      style={{ padding: '0.35rem 0.7rem', fontSize: '0.78rem', background: 'rgba(229,9,20,0.28)', borderColor: 'rgba(229,9,20,0.5)' }}
                      disabled={busy}
                      onClick={() => onDeleteItem(item)}
                    >
                      Eliminar
                    </button>
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </section>

      {mediaStatus?.jellyfin_active && (
        <section className="card" style={{ display: 'grid', gap: '0.85rem' }}>
          <h2 style={{ margin: 0 }}>Sincronizar catálogo desde Jellyfin</h2>
          <p style={{ color: '#aaa', margin: 0, fontSize: '0.9rem' }}>
            Consulta la API REST de Jellyfin e importa películas y series en <code>media_catalog</code>.
          </p>
          <div>
            <button
              className="btn-primary"
              type="button"
              onClick={onSyncJellyfin}
              disabled={syncingJellyfin}
            >
              {syncingJellyfin ? 'Sincronizando...' : 'Sincronizar catálogo desde Jellyfin'}
            </button>
          </div>

          {jellyfinError && <p style={{ color: '#ff6b6b', margin: 0 }}>{jellyfinError}</p>}

          {jellyfinSummary && (
            <div style={{ display: 'grid', gap: '0.5rem' }}>
              <div style={{ display: 'flex', gap: '1.25rem', fontSize: '0.95rem' }}>
                <span><strong>Total:</strong> {jellyfinSummary.total}</span>
                <span><strong>Sincronizados:</strong> {jellyfinSummary.synced}</span>
                <span><strong>Fallidos:</strong> {jellyfinSummary.failed}</span>
              </div>
              {jellyfinSummary.errors && jellyfinSummary.errors.length > 0 && (
                <ul style={{ margin: 0, paddingLeft: '1.2rem', color: '#ff6b6b', fontSize: '0.85rem' }}>
                  {jellyfinSummary.errors.map((errMsg, idx) => (
                    <li key={idx}>{errMsg}</li>
                  ))}
                </ul>
              )}
            </div>
          )}
        </section>
      )}
    </main>
  );
}
