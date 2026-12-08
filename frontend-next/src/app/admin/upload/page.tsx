'use client';

import { useState, useEffect, useCallback, useRef, DragEvent, FormEvent } from 'react';
import Image from 'next/image';
import { useRouter } from 'next/navigation';
import { ApiError, apiFetch, buildLoginRedirectUrl, uploadFileWithProgress } from '@/lib/api';
import type { AdminCatalogResponse, AdminSeriesResponse, AdminSeriesSummary, MediaItem } from '@/lib/types';
import { AdminShell } from '@/components/admin/AdminShell';
import { Badge, Button, Card, Field, Input, Modal, Select, TableSkeleton, Textarea, useToast } from '@/components/ui';

interface AdminMediaStatus {
  jellyfin_active: boolean;
  jellyfin_configured: boolean;
  r2_configured: boolean;
  tmdb_configured: boolean;
  omdb_configured: boolean;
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
  warnings?: string[];
  error?: string;
}

interface ScanSummary {
  scanned: number;
  indexed: number;
  failed: number;
  items: ScanItemResult[];
}

interface LookupMetadataData {
  tmdb_id?: number;
  imdb_id?: string;
  source?: string;
  sources?: string[];
  title?: string;
  overview?: string;
  year?: number;
  rating?: string;
  vote_average?: number;
  runtime_minutes?: number;
  genres?: string[];
  primary_image_url?: string;
  backdrop_image_url?: string;
}

interface LookupMetadataResponse {
  status: string;
  matched: boolean;
  message?: string;
  data: LookupMetadataData | null;
}

const PRESET_RATINGS = ['G', 'PG', 'PG-13', 'R', 'TV-MA', '+18'];

function extractYearFromFilename(filename: string): string {
  const stem = filename.replace(/\.[^.]+$/, '');
  const parenMatch = stem.match(/[(\[]((?:19|20)\d{2})[)\]]/);
  if (parenMatch) return parenMatch[1];
  const sepMatch = stem.match(/(?:^|[\s._\-])((?:19|20)\d{2})(?:$|[\s._\-])/);
  return sepMatch ? sepMatch[1] : '';
}

function readLocalVideoDurationMinutes(file: File): Promise<number> {
  return new Promise((resolve) => {
    const ext = file.name.split('.').pop()?.toLowerCase() || '';
    if (!['mp4', 'webm', 'mov', 'mkv', 'avi'].includes(ext)) {
      resolve(0);
      return;
    }
    const objectUrl = URL.createObjectURL(file);
    const video = document.createElement('video');
    video.preload = 'metadata';
    video.muted = true;

    let settled = false;
    const finish = (mins: number) => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      video.onloadedmetadata = null;
      video.onerror = null;
      video.removeAttribute('src');
      video.load();
      URL.revokeObjectURL(objectUrl);
      resolve(mins);
    };

    const timer = window.setTimeout(() => finish(0), 4000);
    video.onloadedmetadata = () => {
      const sec = video.duration;
      if (Number.isFinite(sec) && sec > 0) {
        finish(Math.max(1, Math.round(sec / 60)));
      } else {
        finish(0);
      }
    };
    video.onerror = () => finish(0);
    video.src = objectUrl;
  });
}

interface QueueFileItem {
  id: string;
  file: File;
  status: 'queued' | 'uploading' | 'indexing' | 'done' | 'error' | 'cancelled';
  percent: number;
  speedBps: number;
  etaSec: number;
  season: number;
  episode: number;
  episodeTitle: string;
  targetPath?: string;
  error?: string;
}

function parseEpisodeFromFilename(
  filename: string,
  defaultSeason: number,
  fallbackEpisode: number
): { season: number; episode: number; episodeTitle: string } {
  const stem = filename.replace(/\.[^.]+$/, '').trim();

  // 1. S01E23 - Title or 1x23 - Title
  const seMatch = stem.match(/(?:^|[\s._\-])(?:S(\d{1,2})E(\d{1,3})|(\d{1,2})x(\d{1,3}))(?:[\s._\-:]*(.*))?$/i);
  if (seMatch) {
    const s = Number(seMatch[1] || seMatch[3]) || defaultSeason;
    const e = Number(seMatch[2] || seMatch[4]) || fallbackEpisode;
    const t = (seMatch[5] || '').replace(/^[\s\-–—._:]+/, '').trim();
    return { season: s, episode: e, episodeTitle: t };
  }

  // 2. Cap 23 - Title / Capitulo 23 - Title / Episodio 23 - Title
  const wordMatch = stem.match(/\b(?:cap[ií]tulo|cap|episodio|ep)\.?\s*(\d{1,3})(?:[\s\-–—._:]*(.*))?$/i);
  if (wordMatch) {
    const e = Number(wordMatch[1]) || fallbackEpisode;
    const t = (wordMatch[2] || '').replace(/^[\s\-–—._:]+/, '').trim();
    return { season: defaultSeason, episode: e, episodeTitle: t };
  }

  // 3. "Los Tres Chiflados 023 - Retorno a el Bosque" or "023 - Retorno a el Bosque"
  const dashNumMatch = stem.match(/^(?:.*?\s)?(\d{1,3})\s*[-–—]\s*(.+)$/);
  if (dashNumMatch) {
    const e = Number(dashNumMatch[1]) || fallbackEpisode;
    const t = dashNumMatch[2].trim();
    return { season: defaultSeason, episode: e, episodeTitle: t };
  }

  // 4. Leading number "023 Retorno a el Bosque"
  const leadMatch = stem.match(/^(\d{1,3})[\s._]+(.+)$/);
  if (leadMatch) {
    const e = Number(leadMatch[1]) || fallbackEpisode;
    const t = leadMatch[2].replace(/[._]+/g, ' ').trim();
    return { season: defaultSeason, episode: e, episodeTitle: t };
  }

  return {
    season: defaultSeason,
    episode: fallbackEpisode,
    episodeTitle: stem.replace(/[._]+/g, ' ').trim(),
  };
}

const EPISODE_TOKEN_IN_TITLE_REGEX = /\b(?:S\d{1,2}E\d{1,3}|\d{1,2}x\d{1,3}|(?:cap[ií]tulo|cap|episodio|ep)\.?\s*\d{1,3})\b/i;

function guessCleanSeriesTitle(filenameOrTitle: string): string {
  const stem = filenameOrTitle.replace(/\.[^.]+$/, '').replace(/[._]+/g, ' ').trim();
  const cut = stem
    .replace(/\s*(?:[-–—]\s*)?\b(?:S\d{1,2}E\d{1,3}|\d{1,2}x\d{1,3}|(?:cap[ií]tulo|cap|episodio|ep)\.?\s*\d{1,3})\b.*$/i, '')
    .replace(/\s+\d{2,3}\s*[-–—].*$/, '')
    .replace(/\(\d{4}\)$/, '')
    .trim();
  return cut || stem;
}

const ALLOWED_VIDEO_EXTS = new Set(['mp4', 'mkv', 'webm', 'mov', 'avi', 'srt', 'vtt']);
const ALLOWED_POSTER_EXTS = new Set(['jpg', 'jpeg', 'png', 'webp']);
const MAX_VIDEO_BYTES = 20 * 1024 * 1024 * 1024; // 20 GB
const PRESET_GENRES = ['Acción', 'Animación', 'Aventura', 'Ciencia Ficción', 'Comedia', 'Drama', 'Suspenso', 'Terror'];
const PAGE_SIZE = 10;

function formatBytes(b: number): string {
  if (!b || b <= 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB'];
  let val = b;
  let idx = 0;
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024;
    idx++;
  }
  return `${val.toFixed(idx >= 2 ? 1 : 0)} ${units[idx]}`;
}

function formatEta(sec: number): string {
  if (!Number.isFinite(sec) || sec <= 0) return '--';
  if (sec < 60) return `${Math.ceil(sec)}s`;
  const m = Math.floor(sec / 60);
  const s = Math.ceil(sec % 60);
  return `${m}m ${s}s`;
}

export default function AdminUploadPage() {
  const router = useRouter();
  const toast = useToast();
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const posterInputRef = useRef<HTMLInputElement | null>(null);
  const xhrMapRef = useRef<Map<string, XMLHttpRequest>>(new Map());

  // Metadata form state
  const [type, setType] = useState<'movie' | 'show' | 'adult'>('movie');
  const [title, setTitle] = useState('');
  const [year, setYear] = useState('');
  const [durationMin, setDurationMin] = useState('');
  const [rating, setRating] = useState('');
  const [overview, setOverview] = useState('');
  const [genres, setGenres] = useState<string[]>([]);
  const [genreDraft, setGenreDraft] = useState('');
  const [season, setSeason] = useState(1);
  const [episode, setEpisode] = useState(1);
  const [episodeTitle, setEpisodeTitle] = useState('');

  // Live TMDB + local video metadata detection state
  const [tmdbPosterPreview, setTmdbPosterPreview] = useState('');
  const [tmdbLookupLoading, setTmdbLookupLoading] = useState(false);
  const [tmdbLookupInfo, setTmdbLookupInfo] = useState('');
  const [localDurationDetected, setLocalDurationDetected] = useState(false);

  // Poster upload state
  const [posterFile, setPosterFile] = useState<File | null>(null);
  const [posterPreview, setPosterPreview] = useState<string>('');

  // Drag & drop queue state
  const [dropState, setDropState] = useState<'idle' | 'dragging' | 'error' | 'success'>('idle');
  const [dropMessage, setDropMessage] = useState('');
  const [queue, setQueue] = useState<QueueFileItem[]>([]);
  const [processingQueue, setProcessingQueue] = useState(false);

  // R2 scan & status
  const [mediaStatus, setMediaStatus] = useState<AdminMediaStatus | null>(null);
  const [scanPrefix, setScanPrefix] = useState('');
  const [scanning, setScanning] = useState(false);
  const [scanSummary, setScanSummary] = useState<ScanSummary | null>(null);

  // Catalog table state
  const [loadingCatalog, setLoadingCatalog] = useState(true);
  const [catalogItems, setCatalogItems] = useState<MediaItem[]>([]);
  const [catalogCounts, setCatalogCounts] = useState({ movies: 0, series: 0, adult: 0, total: 0 });
  const [catalogFilter, setCatalogFilter] = useState<'all' | 'movies' | 'series' | 'adult'>('all');
  const [catalogSearch, setCatalogSearch] = useState('');
  const [page, setPage] = useState(1);
  const [availableSeries, setAvailableSeries] = useState<AdminSeriesSummary[]>([]);
  const [seriesMode, setSeriesMode] = useState<'existing' | 'new'>('new');
  const [selectedSeriesFolder, setSelectedSeriesFolder] = useState('');

  // Quick edit & delete confirmation modals
  const [editingItem, setEditingItem] = useState<MediaItem | null>(null);
  const [editForm, setEditForm] = useState({
    title: '',
    year: 2026,
    rating: '',
    overview: '',
    genresText: '',
    is_adult: false,
    season: 1,
    episode: 1,
    episode_title: '',
  });
  const [savingEdit, setSavingEdit] = useState(false);
  const [deleteTarget, setDeleteTarget] = useState<MediaItem | null>(null);
  const [deleting, setDeleting] = useState(false);

  // Series manager (merge / rename + TMDB enrich)
  const [selectedMergeFolders, setSelectedMergeFolders] = useState<string[]>([]);
  const [mergeModalOpen, setMergeModalOpen] = useState(false);
  const [mergeForm, setMergeForm] = useState({ targetTitle: '', targetYear: 0, enrichTMDB: true });
  const [mergingSeries, setMergingSeries] = useState(false);

  const loadCatalog = useCallback(async () => {
    setLoadingCatalog(true);
    try {
      const [catRes, serRes, statusRes] = await Promise.all([
        apiFetch<AdminCatalogResponse>('/api/admin/media/catalog'),
        apiFetch<AdminSeriesResponse>('/api/admin/media/series').catch(() => ({ status: 'ok', data: [] })),
        apiFetch<AdminMediaStatus>('/api/admin/media/status').catch(() => null),
      ]);
      setCatalogItems(catRes.data ?? []);
      if (catRes.counts) setCatalogCounts(catRes.counts);
      setAvailableSeries(serRes.data ?? []);
      if (statusRes) setMediaStatus(statusRes);
    } catch (err) {
      if (err instanceof ApiError && (err.status === 401 || err.status === 403)) {
        router.replace(buildLoginRedirectUrl('/admin/upload'));
        return;
      }
      toast.error(err instanceof Error ? err.message : 'No se pudo cargar el catálogo admin.');
    } finally {
      setLoadingCatalog(false);
    }
  }, [router, toast]);

  useEffect(() => {
    loadCatalog();
  }, [loadCatalog]);

  useEffect(() => {
    return () => {
      if (posterPreview) URL.revokeObjectURL(posterPreview);
    };
  }, [posterPreview]);

  function onSelectExistingSeries(folderName: string) {
    setSelectedSeriesFolder(folderName);
    const found = availableSeries.find((s) => s.folder_name === folderName);
    if (!found) return;
    setTitle(found.title);
    setYear(found.year ? String(found.year) : '');
    setSeason(found.latest_season || 1);
    setEpisode(found.next_episode || 1);
    if (found.poster_url) {
      setTmdbPosterPreview(found.poster_url);
    }
  }

  const runTMDBLookup = useCallback(
    async (
      rawTitle: string,
      rawYear: string,
      targetType: 'movie' | 'show' | 'adult',
      opts?: { silent?: boolean; forceOverwrite?: boolean }
    ) => {
      const cleanTitle = (targetType === 'show' ? guessCleanSeriesTitle(rawTitle) : rawTitle).trim();
      if (!cleanTitle) {
        if (!opts?.silent) toast.info('Escribe un título primero para buscar en TMDB.');
        return;
      }
      if (targetType === 'adult') {
        if (!opts?.silent) toast.info('El autocompletado de TMDB aplica solo a Películas y Series.');
        return;
      }

      setTmdbLookupLoading(true);
      try {
        const params = new URLSearchParams({
          type: targetType,
          title: cleanTitle,
        });
        const yNum = Number(rawYear);
        if (yNum >= 1900 && yNum <= 2100) {
          params.set('year', String(yNum));
        }
        const res = await apiFetch<LookupMetadataResponse>(`/api/admin/media/lookup?${params.toString()}`);
        if (!res.matched || !res.data) {
          setTmdbLookupInfo('');
          if (!opts?.silent) {
            toast.info(res.message || 'No se encontraron coincidencias en TMDB para este título.');
          }
          return;
        }

        const d = res.data;
        const overwrite = Boolean(opts?.forceOverwrite);

        if (overwrite && d.title) {
          setTitle(d.title);
        }
        if (d.year && d.year > 0) {
          setYear((prev) => (overwrite || !prev.trim() ? String(d.year) : prev));
        }
        if (d.runtime_minutes && d.runtime_minutes > 0) {
          setDurationMin((prev) => (overwrite || !prev.trim() ? String(d.runtime_minutes) : prev));
        }
        if (d.rating) {
          setRating((prev) => (overwrite || !prev.trim() ? d.rating || '' : prev));
        }
        if (d.overview) {
          setOverview((prev) => (overwrite || !prev.trim() ? d.overview || '' : prev));
        }
        if (d.genres && d.genres.length > 0) {
          setGenres((prev) => (overwrite || prev.length === 0 ? d.genres || [] : prev));
        }
        const previewImg = d.primary_image_url || d.backdrop_image_url || '';
        if (previewImg) {
          setTmdbPosterPreview(previewImg);
        }

        const summaryParts = [
          d.title || cleanTitle,
          d.year ? `(${d.year})` : '',
          d.runtime_minutes ? `· ${d.runtime_minutes} min` : '',
        ].filter(Boolean);
        setTmdbLookupInfo(`TMDB: ${summaryParts.join(' ')}`);

        if (!opts?.silent) {
          toast.success(`Metadatos completados desde TMDB: ${d.title || cleanTitle}`);
        }
      } catch (err) {
        if (!opts?.silent) {
          toast.error(err instanceof Error ? err.message : 'Error consultando TMDB');
        }
      } finally {
        setTmdbLookupLoading(false);
      }
    },
    [toast]
  );

  function onSeasonChange(rawVal: number) {
    const nextSeason = Math.max(1, rawVal || 1);
    setSeason(nextSeason);

    let nextEp = 1;
    if (seriesMode === 'existing' && selectedSeriesFolder) {
      const found = availableSeries.find((s) => s.folder_name === selectedSeriesFolder);
      if (found) {
        const bySeason = found.season_next_episode?.[String(nextSeason)];
        if (typeof bySeason === 'number' && bySeason > 0) {
          nextEp = bySeason;
        } else if (nextSeason === found.latest_season) {
          nextEp = found.next_episode || 1;
        } else {
          nextEp = 1;
        }
      }
    }
    setEpisode(nextEp);

    // Sync pending queue items to the newly selected season
    setQueue((prev) =>
      prev.map((it) => (it.status === 'done' || it.status === 'uploading' ? it : { ...it, season: nextSeason }))
    );
  }

  function addGenreChip(raw: string) {
    const clean = raw.trim();
    if (!clean) return;
    setGenres((prev) => (prev.some((g) => g.toLowerCase() === clean.toLowerCase()) ? prev : [...prev, clean]));
    setGenreDraft('');
  }

  function removeGenreChip(target: string) {
    setGenres((prev) => prev.filter((g) => g !== target));
  }

  function handlePosterSelect(file: File | null) {
    if (!file) return;
    const ext = file.name.split('.').pop()?.toLowerCase() || '';
    if (!ALLOWED_POSTER_EXTS.has(ext)) {
      toast.error('Formato de póster no válido. Usa JPG, PNG o WebP.');
      return;
    }
    if (file.size > 10 * 1024 * 1024) {
      toast.error('La imagen de portada no debe superar 10 MB.');
      return;
    }
    if (posterPreview) URL.revokeObjectURL(posterPreview);
    setPosterFile(file);
    setPosterPreview(URL.createObjectURL(file));
  }

  function enqueueFiles(fileList: FileList | File[]) {
    const incoming = Array.from(fileList).sort((a, b) =>
      a.name.localeCompare(b.name, undefined, { numeric: true, sensitivity: 'base' })
    );
    if (incoming.length === 0) return;

    const valid: QueueFileItem[] = [];
    const rejected: string[] = [];

    const existingMaxEp = queue.reduce((max, it) => Math.max(max, it.episode || 0), 0);
    let nextFallbackEp = existingMaxEp > 0 ? existingMaxEp + 1 : episode;

    for (const file of incoming) {
      const ext = file.name.split('.').pop()?.toLowerCase() || '';
      if (!ALLOWED_VIDEO_EXTS.has(ext)) {
        rejected.push(`${file.name} (extensión no permitida)`);
        continue;
      }
      if (file.size > MAX_VIDEO_BYTES) {
        rejected.push(`${file.name} (supera 20 GB)`);
        continue;
      }
      const parsedEp = parseEpisodeFromFilename(file.name, season || 1, nextFallbackEp);
      nextFallbackEp = Math.max(nextFallbackEp + 1, parsedEp.episode + 1);

      valid.push({
        id: `${Date.now()}-${Math.random().toString(36).slice(2, 8)}`,
        file,
        status: 'queued',
        percent: 0,
        speedBps: 0,
        etaSec: 0,
        season: parsedEp.season,
        episode: parsedEp.episode,
        episodeTitle: parsedEp.episodeTitle,
      });
    }

    if (rejected.length > 0) {
      setDropState('error');
      setDropMessage(`Rechazados: ${rejected.join(', ')}`);
      toast.error(`Algunos archivos no son válidos: ${rejected[0]}`);
    } else {
      setDropState('success');
      setDropMessage(`${valid.length} archivo(s) añadidos a la cola.`);
    }

    if (valid.length > 0) {
      const firstFile = valid[0].file;
      let resolvedTitle = title.trim();
      let resolvedYear = year.trim();

      if (!resolvedTitle) {
        resolvedTitle = guessCleanSeriesTitle(firstFile.name);
        setTitle(resolvedTitle);
      }
      if (!resolvedYear) {
        const detectedYear = extractYearFromFilename(firstFile.name);
        if (detectedYear) {
          resolvedYear = detectedYear;
          setYear(detectedYear);
        }
      }
      setQueue((prev) => [...prev, ...valid]);

      // 1. Instant local duration extraction from the video file (0 bytes uploaded)
      void readLocalVideoDurationMinutes(firstFile).then((mins) => {
        if (mins > 0) {
          setDurationMin(String(mins));
          setLocalDurationDetected(true);
        }
      });

      // 2. Live TMDB metadata auto-fill (movie or new series)
      if (type !== 'adult' && (type === 'movie' || seriesMode === 'new') && resolvedTitle) {
        void runTMDBLookup(resolvedTitle, resolvedYear, type, { silent: true });
      }
    }
  }

  function moveQueueItem(index: number, delta: -1 | 1) {
    setQueue((prev) => {
      const target = index + delta;
      if (target < 0 || target >= prev.length) return prev;
      const copy = [...prev];
      const [moved] = copy.splice(index, 1);
      copy.splice(target, 0, moved);
      return copy;
    });
  }

  function autoNumberQueue() {
    let epCursor = Math.max(1, episode || 1);
    const sNum = Math.max(1, season || 1);
    setQueue((prev) =>
      prev.map((it) => {
        if (it.status === 'done') return it;
        const assigned = epCursor++;
        return { ...it, season: sNum, episode: assigned };
      })
    );
    toast.info(`Cola renumerada desde T${sNum}·E${Math.max(1, episode || 1)}`);
  }

  function onDrop(e: DragEvent<HTMLDivElement>) {
    e.preventDefault();
    setDropState('idle');
    enqueueFiles(e.dataTransfer.files);
  }

  function updateQueueItem(id: string, patch: Partial<QueueFileItem>) {
    setQueue((prev) => prev.map((it) => (it.id === id ? { ...it, ...patch } : it)));
  }

  function cancelQueueItem(id: string) {
    const xhr = xhrMapRef.current.get(id);
    if (xhr) {
      xhr.abort();
      xhrMapRef.current.delete(id);
    }
    updateQueueItem(id, { status: 'cancelled', error: 'Subida cancelada' });
  }

  function removeQueueItem(id: string) {
    cancelQueueItem(id);
    setQueue((prev) => prev.filter((it) => it.id !== id));
  }

  async function uploadPosterIfSelected(): Promise<{ posterKey: string; posterUrl: string }> {
    if (!posterFile) return { posterKey: '', posterUrl: '' };
    const presign = await apiFetch<{
      target_path: string;
      poster_url: string;
      upload_url: string;
      headers: Record<string, string>;
    }>('/api/admin/media/presigned-poster-url', {
      method: 'POST',
      body: JSON.stringify({ title: title.trim() || 'poster', year: Number(year) || 0, filename: posterFile.name }),
    });
    const putRes = await fetch(presign.upload_url, {
      method: 'PUT',
      headers: presign.headers,
      body: posterFile,
    });
    if (!putRes.ok) {
      throw new Error(`No se pudo subir el póster a R2 (HTTP ${putRes.status})`);
    }
    return { posterKey: presign.target_path, posterUrl: presign.poster_url || '' };
  }

  async function processSingleItem(
    item: QueueFileItem,
    posterMeta: { posterKey: string; posterUrl: string }
  ) {
    const baseTitle = title.trim() || item.file.name.replace(/\.[^.]+$/, '');
    const parsedYear = Number(year) || 0;
    const epSeason = type === 'show' ? Math.max(1, item.season || season || 1) : 0;
    const epNumber = type === 'show' ? Math.max(1, item.episode || episode || 1) : 0;
    const epTitle = type === 'show' ? (item.episodeTitle || episodeTitle || '').trim() : '';

    updateQueueItem(item.id, { status: 'uploading', percent: 0, error: undefined });

    try {
      const presign = await apiFetch<{
        target_path: string;
        upload_url: string;
        headers: Record<string, string>;
      }>('/api/admin/media/presigned-upload-url', {
        method: 'POST',
        body: JSON.stringify({
          type,
          title: baseTitle,
          year: parsedYear,
          filename: item.file.name,
          season: epSeason,
          episode: epNumber,
          episode_title: epTitle,
        }),
      });

      updateQueueItem(item.id, { targetPath: presign.target_path });

      await uploadFileWithProgress(
        presign.upload_url,
        item.file,
        presign.headers,
        (prog) => {
          updateQueueItem(item.id, {
            percent: prog.percent,
            speedBps: prog.bytesPerSecond,
            etaSec: prog.etaSeconds,
          });
        },
        (xhr) => {
          xhrMapRef.current.set(item.id, xhr);
        }
      );
      xhrMapRef.current.delete(item.id);

      updateQueueItem(item.id, { status: 'indexing', percent: 100 });

      const durSecs = Number(durationMin) > 0 ? Math.round(Number(durationMin) * 60) : 0;
      await apiFetch('/api/admin/media/index', {
        method: 'POST',
        body: JSON.stringify({
          key: presign.target_path,
          type,
          is_adult: type === 'adult',
          title: baseTitle,
          year: parsedYear,
          rating: type === 'adult' ? '+18' : rating.trim(),
          duration_seconds: durSecs,
          poster_key: posterMeta.posterKey || undefined,
          poster_url: posterMeta.posterUrl || undefined,
          overview: overview.trim() || undefined,
          genres: genres.length > 0 ? genres : undefined,
          season: epSeason,
          episode: epNumber,
          episode_title: epTitle,
        }),
      });

      updateQueueItem(item.id, { status: 'done', percent: 100 });
      toast.success(
        type === 'show'
          ? `Subido T${epSeason}·E${epNumber}${epTitle ? ` — ${epTitle}` : ''}`
          : `Subido e indexado: ${item.file.name}`
      );
    } catch (err) {
      xhrMapRef.current.delete(item.id);
      const msg = err instanceof Error ? err.message : 'Error al subir archivo';
      const isCancelled = msg.toLowerCase().includes('cancelada');
      updateQueueItem(item.id, { status: isCancelled ? 'cancelled' : 'error', error: msg });
      if (!isCancelled) toast.error(`${item.file.name}: ${msg}`);
    }
  }

  async function startUploadQueue(e?: FormEvent) {
    if (e) e.preventDefault();
    const pending = queue.filter((q) => q.status === 'queued' || q.status === 'error' || q.status === 'cancelled');
    if (pending.length === 0) {
      toast.info('Arrastra o selecciona al menos un archivo de video para subir.');
      return;
    }
    if (!title.trim()) {
      toast.error('Ingresa el título antes de iniciar la subida.');
      return;
    }

    setProcessingQueue(true);
    try {
      let posterMeta = { posterKey: '', posterUrl: '' };
      if (posterFile) {
        toast.info('Subiendo póster de portada a R2...');
        posterMeta = await uploadPosterIfSelected();
      }

      let maxEpUploaded = episode;
      for (const item of pending) {
        await processSingleItem(item, posterMeta);
        if (type === 'show' && item.episode >= maxEpUploaded) {
          maxEpUploaded = item.episode + 1;
        }
      }
      if (type === 'show') setEpisode(maxEpUploaded);
      await loadCatalog();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Error en la cola de subida');
    } finally {
      setProcessingQueue(false);
    }
  }

  async function retrySingleItem(item: QueueFileItem) {
    setProcessingQueue(true);
    try {
      const posterMeta = posterFile ? await uploadPosterIfSelected() : { posterKey: '', posterUrl: '' };
      await processSingleItem(item, posterMeta);
      await loadCatalog();
    } finally {
      setProcessingQueue(false);
    }
  }

  async function onScanCatalog() {
    setScanning(true);
    setScanSummary(null);
    try {
      const summary = await apiFetch<ScanSummary>('/api/admin/media/scan', {
        method: 'POST',
        body: JSON.stringify({ prefix: scanPrefix.trim() }),
      });
      setScanSummary(summary);
      toast.success(`Escaneo R2 completado: ${summary.indexed} indexados`);
      await loadCatalog();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Error al escanear R2');
    } finally {
      setScanning(false);
    }
  }

  function openQuickEdit(item: MediaItem) {
    setEditingItem(item);
    setEditForm({
      title: item.title,
      year: item.year || 2026,
      rating: item.rating || '',
      overview: item.overview || '',
      genresText: (item.genres || []).join(', '),
      is_adult: Boolean(item.is_adult),
      season: item.season || 1,
      episode: item.episode || 1,
      episode_title: item.episode_title || '',
    });
  }

  async function saveQuickEdit(e: FormEvent) {
    e.preventDefault();
    if (!editingItem) return;
    setSavingEdit(true);
    try {
      const parsedGenres = editForm.genresText
        .split(',')
        .map((g) => g.trim())
        .filter(Boolean);
      const payload: Record<string, unknown> = {
        title: editForm.title.trim(),
        year: Number(editForm.year) || 2026,
        rating: editForm.rating.trim(),
        overview: editForm.overview.trim(),
        genres: parsedGenres,
        is_adult: editForm.is_adult,
      };
      if (editingItem.type === 'Series') {
        payload.season = Number(editForm.season) || 1;
        payload.episode = Number(editForm.episode) || 1;
        payload.episode_title = editForm.episode_title.trim();
      }
      const res = await apiFetch<{ message?: string }>(`/api/admin/media/catalog/${editingItem.jellyfin_item_id}`, {
        method: 'PATCH',
        body: JSON.stringify(payload),
      });
      toast.success(res.message || 'Catálogo actualizado');
      setEditingItem(null);
      await loadCatalog();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Error al guardar cambios');
    } finally {
      setSavingEdit(false);
    }
  }

  async function confirmDeleteItem() {
    if (!deleteTarget) return;
    setDeleting(true);
    try {
      await apiFetch(`/api/admin/media/catalog/${deleteTarget.jellyfin_item_id}`, { method: 'DELETE' });
      toast.success(`"${deleteTarget.title}" eliminado del catálogo`);
      setDeleteTarget(null);
      await loadCatalog();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Error al eliminar');
    } finally {
      setDeleting(false);
    }
  }

  function toggleSeriesForMerge(folderName: string) {
    setSelectedMergeFolders((prev) =>
      prev.includes(folderName) ? prev.filter((f) => f !== folderName) : [...prev, folderName]
    );
  }

  function openMergeModal(folders: string[]) {
    if (folders.length === 0) return;
    setSelectedMergeFolders(folders);
    const firstSeries = availableSeries.find((s) => s.folder_name === folders[0]);
    const cleaned = guessCleanSeriesTitle(firstSeries?.title || folders[0]);
    setMergeForm({
      targetTitle: cleaned,
      targetYear: firstSeries?.year || 0,
      enrichTMDB: true,
    });
    setMergeModalOpen(true);
  }

  async function submitMergeSeries(e: FormEvent) {
    e.preventDefault();
    if (!mergeForm.targetTitle.trim() || selectedMergeFolders.length === 0) return;
    setMergingSeries(true);
    try {
      const res = await apiFetch<{ message?: string; tmdb_matched?: boolean }>('/api/admin/media/series/merge', {
        method: 'POST',
        body: JSON.stringify({
          source_folders: selectedMergeFolders,
          target_title: mergeForm.targetTitle.trim(),
          target_year: Number(mergeForm.targetYear) || 0,
          enrich_tmdb: mergeForm.enrichTMDB,
        }),
      });
      toast.success(
        `${res.message || 'Series unificadas'}${res.tmdb_matched ? ' · Portada y sinopsis actualizadas con TMDB' : ''}`
      );
      setMergeModalOpen(false);
      setSelectedMergeFolders([]);
      await loadCatalog();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'No se pudieron unificar las series');
    } finally {
      setMergingSeries(false);
    }
  }

  const titleHasEpisodeToken = type === 'show' && EPISODE_TOKEN_IN_TITLE_REGEX.test(title);
  const similarExistingSeries =
    type === 'show' && seriesMode === 'new' && title.trim().length >= 3
      ? availableSeries.find((s) => {
          const a = guessCleanSeriesTitle(s.title).toLowerCase();
          const b = guessCleanSeriesTitle(title).toLowerCase();
          return a === b || a.includes(b) || b.includes(a);
        })
      : undefined;

  const filteredCatalog = catalogItems.filter((item) => {
    if (catalogFilter === 'adult' && !item.is_adult) return false;
    if (catalogFilter === 'movies' && (item.is_adult || item.type !== 'Movie')) return false;
    if (catalogFilter === 'series' && (item.is_adult || item.type !== 'Series')) return false;
    const q = catalogSearch.trim().toLowerCase();
    if (q && !item.title.toLowerCase().includes(q) && !(item.episode_title || '').toLowerCase().includes(q)) return false;
    return true;
  });

  const totalPages = Math.max(1, Math.ceil(filteredCatalog.length / PAGE_SIZE));
  const currentPage = Math.min(page, totalPages);
  const paginatedCatalog = filteredCatalog.slice((currentPage - 1) * PAGE_SIZE, currentPage * PAGE_SIZE);

  return (
    <AdminShell
      breadcrumb="Subida & Catálogo R2"
      title="Estudio de Carga y Catálogo"
      subtitle="Sube múltiples videos directamente a Cloudflare R2 con progreso en vivo, gestiona portadas y edita tu biblioteca."
      actions={
        mediaStatus && (
          <div style={{ display: 'flex', gap: '0.4rem', flexWrap: 'wrap' }}>
            <Badge tone={mediaStatus.r2_configured ? 'teal' : 'rose'}>R2 {mediaStatus.r2_configured ? 'OK' : 'Off'}</Badge>
            <Badge tone={mediaStatus.tmdb_configured ? 'teal' : 'slate'}>TMDB {mediaStatus.tmdb_configured ? 'OK' : 'Off'}</Badge>
          </div>
        )
      }
    >
      {/* Dashboard Metrics */}
      <section style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(185px, 1fr))', gap: '0.9rem' }}>
        <Card style={{ display: 'grid', gap: '0.25rem' }}>
          <span style={{ fontSize: '0.8rem', color: 'var(--vtv-text-muted)' }}>Total indexado</span>
          <strong className="font-display" style={{ fontSize: '1.9rem' }}>{catalogCounts.total}</strong>
        </Card>
        <Card style={{ display: 'grid', gap: '0.25rem' }}>
          <span style={{ fontSize: '0.8rem', color: 'var(--vtv-text-muted)' }}>Películas</span>
          <strong className="font-display" style={{ fontSize: '1.9rem', color: 'var(--vtv-amber-bright)' }}>{catalogCounts.movies}</strong>
        </Card>
        <Card style={{ display: 'grid', gap: '0.25rem' }}>
          <span style={{ fontSize: '0.8rem', color: 'var(--vtv-text-muted)' }}>Episodios de Series</span>
          <strong className="font-display" style={{ fontSize: '1.9rem', color: 'var(--vtv-teal-bright)' }}>{catalogCounts.series}</strong>
        </Card>
        <Card style={{ display: 'grid', gap: '0.25rem' }}>
          <span style={{ fontSize: '0.8rem', color: 'var(--vtv-text-muted)' }}>Catálogo Adultos (+18)</span>
          <strong className="font-display" style={{ fontSize: '1.9rem', color: '#fda4af' }}>{catalogCounts.adult}</strong>
        </Card>
      </section>

      {/* Two-column Upload Studio */}
      <form
        onSubmit={startUploadQueue}
        style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(330px, 1fr))', gap: '1.25rem', alignItems: 'start' }}
      >
        {/* Left: Drag & Drop + Queue + Live Card Preview */}
        <div style={{ display: 'grid', gap: '1.25rem' }}>
          <Card style={{ display: 'grid', gap: '1rem' }}>
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
              <h2 style={{ margin: 0, fontSize: '1.12rem' }}>1. Archivos de video (Presigned PUT)</h2>
              <Badge tone="teal">Subida directa R2</Badge>
            </div>

            <div
              role="button"
              tabIndex={0}
              onClick={() => fileInputRef.current?.click()}
              onKeyDown={(e) => {
                if (e.key === 'Enter' || e.key === ' ') {
                  e.preventDefault();
                  fileInputRef.current?.click();
                }
              }}
              onDragOver={(e) => {
                e.preventDefault();
                setDropState('dragging');
              }}
              onDragLeave={() => setDropState('idle')}
              onDrop={onDrop}
              style={{
                border:
                  dropState === 'dragging'
                    ? '2px dashed var(--vtv-teal-bright)'
                    : dropState === 'error'
                      ? '2px dashed var(--vtv-rose)'
                      : dropState === 'success'
                        ? '2px dashed var(--vtv-amber-bright)'
                        : '2px dashed var(--vtv-border-strong)',
                background:
                  dropState === 'dragging'
                    ? 'var(--vtv-teal-dim)'
                    : 'rgba(7, 11, 20, 0.55)',
                borderRadius: 14,
                padding: '2.2rem 1.25rem',
                textAlign: 'center',
                cursor: 'pointer',
                display: 'grid',
                gap: '0.55rem',
                transition: 'all 0.2s ease',
              }}
            >
              <div style={{ fontSize: '2rem' }} aria-hidden="true">
                {dropState === 'dragging' ? '⬇' : '☁'}
              </div>
              <strong style={{ fontSize: '1rem' }}>
                {dropState === 'dragging'
                  ? 'Suelta tus archivos aquí'
                  : 'Arrastra y suelta videos aquí o haz clic para explorar'}
              </strong>
              <span style={{ fontSize: '0.82rem', color: 'var(--vtv-text-muted)' }}>
                Soporta carga múltiple en cola · MP4, MKV, WebM, MOV, AVI, SRT, VTT (máx. 20 GB c/u)
              </span>
              {dropMessage && (
                <span style={{ fontSize: '0.82rem', color: dropState === 'error' ? '#fda4af' : 'var(--vtv-teal-bright)' }}>
                  {dropMessage}
                </span>
              )}
              <input
                ref={fileInputRef}
                type="file"
                multiple
                accept=".mp4,.mkv,.webm,.mov,.avi,.srt,.vtt"
                style={{ display: 'none' }}
                onChange={(e) => {
                  if (e.target.files) enqueueFiles(e.target.files);
                  e.target.value = '';
                }}
              />
            </div>

            {queue.length > 0 && (
              <div style={{ display: 'grid', gap: '0.65rem' }}>
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: '0.45rem' }}>
                  <strong style={{ fontSize: '0.88rem' }}>Cola de subida ({queue.length})</strong>
                  <div style={{ display: 'flex', gap: '0.4rem' }}>
                    {type === 'show' && (
                      <Button
                        type="button"
                        variant="secondary"
                        size="sm"
                        disabled={processingQueue}
                        onClick={autoNumberQueue}
                        title="Renumerar capítulos en orden desde Temp / Ep inicial"
                      >
                        Autonumerar (T{season}·E{episode}+)
                      </Button>
                    )}
                    <Button
                      type="button"
                      variant="ghost"
                      size="sm"
                      disabled={processingQueue}
                      onClick={() => setQueue([])}
                    >
                      Limpiar cola
                    </Button>
                  </div>
                </div>

                {queue.map((q, idx) => (
                  <div
                    key={q.id}
                    style={{
                      padding: '0.85rem',
                      borderRadius: 10,
                      background: 'rgba(7, 11, 20, 0.72)',
                      border: '1px solid var(--vtv-border)',
                      display: 'grid',
                      gap: '0.55rem',
                    }}
                  >
                    <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: '0.5rem' }}>
                      <div style={{ minWidth: 0 }}>
                        <div style={{ fontWeight: 600, fontSize: '0.86rem', whiteSpace: 'nowrap', overflow: 'hidden', textOverflow: 'ellipsis' }}>
                          {q.file.name}
                        </div>
                        <div style={{ fontSize: '0.75rem', color: 'var(--vtv-text-muted)' }}>
                          {formatBytes(q.file.size)}
                          {q.status === 'uploading' && (
                            <>
                              {' '}· {formatBytes(q.speedBps)}/s · Restante: {formatEta(q.etaSec)}
                            </>
                          )}
                        </div>
                      </div>

                      <div style={{ display: 'flex', alignItems: 'center', gap: '0.3rem', flexShrink: 0 }}>
                        {type === 'show' && q.status !== 'uploading' && q.status !== 'done' && queue.length > 1 && (
                          <>
                            <Button
                              type="button"
                              variant="ghost"
                              size="sm"
                              disabled={idx === 0 || processingQueue}
                              onClick={() => moveQueueItem(idx, -1)}
                              aria-label="Subir posición"
                              style={{ padding: '0.25rem 0.45rem' }}
                            >
                              ↑
                            </Button>
                            <Button
                              type="button"
                              variant="ghost"
                              size="sm"
                              disabled={idx === queue.length - 1 || processingQueue}
                              onClick={() => moveQueueItem(idx, 1)}
                              aria-label="Bajar posición"
                              style={{ padding: '0.25rem 0.45rem' }}
                            >
                              ↓
                            </Button>
                          </>
                        )}
                        <Badge
                          tone={
                            q.status === 'done'
                              ? 'teal'
                              : q.status === 'error' || q.status === 'cancelled'
                                ? 'rose'
                                : q.status === 'uploading' || q.status === 'indexing'
                                  ? 'amber'
                                  : 'slate'
                          }
                        >
                          {q.status === 'uploading'
                            ? `${q.percent}%`
                            : q.status === 'indexing'
                              ? 'Indexando...'
                              : q.status === 'done'
                                ? 'Listo'
                                : q.status === 'error'
                                  ? 'Error'
                                  : q.status === 'cancelled'
                                    ? 'Cancelado'
                                    : 'En cola'}
                        </Badge>
                        {q.status === 'uploading' && (
                          <Button type="button" variant="danger" size="sm" onClick={() => cancelQueueItem(q.id)}>
                            Cancelar
                          </Button>
                        )}
                        {(q.status === 'error' || q.status === 'cancelled') && (
                          <Button type="button" variant="secondary" size="sm" disabled={processingQueue} onClick={() => retrySingleItem(q)}>
                            Reintentar
                          </Button>
                        )}
                        {q.status !== 'uploading' && (
                          <Button type="button" variant="ghost" size="sm" onClick={() => removeQueueItem(q.id)} aria-label="Quitar de la cola">
                            ✕
                          </Button>
                        )}
                      </div>
                    </div>

                    {type === 'show' && (
                      <div style={{ display: 'grid', gridTemplateColumns: '68px 76px 1fr', gap: '0.45rem', alignItems: 'center' }}>
                        <Input
                          type="number"
                          min={1}
                          aria-label="Temporada del archivo"
                          disabled={q.status === 'uploading' || q.status === 'done'}
                          value={q.season}
                          onChange={(e) => updateQueueItem(q.id, { season: Math.max(1, Number(e.target.value) || 1) })}
                          style={{ padding: '0.38rem 0.5rem', fontSize: '0.82rem' }}
                          title="Temporada"
                        />
                        <Input
                          type="number"
                          min={1}
                          aria-label="Número de capítulo"
                          disabled={q.status === 'uploading' || q.status === 'done'}
                          value={q.episode}
                          onChange={(e) => updateQueueItem(q.id, { episode: Math.max(1, Number(e.target.value) || 1) })}
                          style={{ padding: '0.38rem 0.5rem', fontSize: '0.82rem' }}
                          title="Número de capítulo"
                        />
                        <Input
                          type="text"
                          aria-label="Título individual del capítulo"
                          disabled={q.status === 'uploading' || q.status === 'done'}
                          value={q.episodeTitle}
                          onChange={(e) => updateQueueItem(q.id, { episodeTitle: e.target.value })}
                          placeholder="Título del capítulo"
                          style={{ padding: '0.38rem 0.6rem', fontSize: '0.82rem' }}
                        />
                      </div>
                    )}

                    <div style={{ width: '100%', height: 6, borderRadius: 999, background: 'rgba(148, 163, 184, 0.2)', overflow: 'hidden' }}>
                      <div
                        style={{
                          width: `${q.percent}%`,
                          height: '100%',
                          background:
                            q.status === 'error' || q.status === 'cancelled'
                              ? 'var(--vtv-rose)'
                              : 'linear-gradient(90deg, var(--vtv-amber), var(--vtv-teal-bright))',
                          transition: 'width 0.15s ease',
                        }}
                      />
                    </div>

                    {q.error && <div style={{ fontSize: '0.78rem', color: '#fda4af' }}>{q.error}</div>}
                  </div>
                ))}
              </div>
            )}
          </Card>

          {/* Live Catalog Card Preview */}
          <Card style={{ display: 'grid', gap: '0.85rem' }}>
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: '0.5rem' }}>
              <h2 style={{ margin: 0, fontSize: '1.05rem' }}>Vista previa en el catálogo</h2>
              {tmdbPosterPreview && !posterPreview && <Badge tone="teal">Portada TMDB</Badge>}
            </div>
            <div style={{ display: 'flex', justifyContent: 'center' }}>
              <div className="vtv-media-card" style={{ width: 290, cursor: 'default', transform: 'none' }}>
                <div className="vtv-media-thumb">
                  <Image
                    src={
                      posterPreview ||
                      tmdbPosterPreview ||
                      'https://images.unsplash.com/photo-1518709268805-4e9042af9f23?auto=format&fit=crop&w=640&q=80'
                    }
                    alt={title || 'Vista previa'}
                    fill
                    unoptimized={Boolean(tmdbPosterPreview && !posterPreview)}
                    style={{ objectFit: 'cover' }}
                  />
                  <Badge
                    tone={type === 'adult' ? 'rose' : type === 'show' ? 'teal' : 'amber'}
                    style={{ position: 'absolute', top: 8, left: 8 }}
                  >
                    {type === 'adult' ? 'ADULTOS +18' : type === 'show' ? 'SERIE' : 'PELÍCULA'}
                  </Badge>
                  {(rating || type === 'adult') && (
                    <Badge tone="slate" style={{ position: 'absolute', top: 8, right: 8 }}>
                      {type === 'adult' ? '+18' : rating}
                    </Badge>
                  )}
                </div>
                <div style={{ padding: '0.75rem' }}>
                  <div style={{ fontWeight: 700, fontSize: '0.96rem', whiteSpace: 'nowrap', overflow: 'hidden', textOverflow: 'ellipsis' }}>
                    {title || 'Título de tu película o serie'}
                  </div>
                  <div style={{ fontSize: '0.78rem', color: 'var(--vtv-text-muted)', marginTop: 4 }}>
                    {year || 'Año auto'}
                    {durationMin ? ` · ${durationMin} min` : ''}
                    {genres.length > 0 ? ` · ${genres.slice(0, 2).join(', ')}` : ' · Géneros auto'}
                  </div>
                </div>
              </div>
            </div>
          </Card>
        </div>

        {/* Right: Metadata Form */}
        <Card style={{ display: 'grid', gap: '0.95rem' }}>
          <h2 style={{ margin: 0, fontSize: '1.12rem' }}>2. Metadatos y portada</h2>

          <Field label="Categoría de destino" htmlFor="up-type">
            <Select
              id="up-type"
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
            </Select>
          </Field>

          {type === 'show' && (
            <div style={{ display: 'grid', gap: '0.55rem', padding: '0.75rem', borderRadius: 10, background: 'rgba(7,11,20,0.6)', border: '1px solid var(--vtv-border)' }}>
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: '0.45rem' }}>
                <span style={{ fontSize: '0.82rem', fontWeight: 600 }}>
                  {seriesMode === 'existing' ? `Serie existente (${availableSeries.length})` : 'Nueva serie'}
                </span>
                <div style={{ display: 'flex', gap: '0.35rem' }}>
                  {availableSeries.length > 0 && (
                    <Button
                      type="button"
                      size="sm"
                      variant={seriesMode === 'existing' ? 'primary' : 'secondary'}
                      onClick={() => {
                        setSeriesMode('existing');
                        if (availableSeries[0]) onSelectExistingSeries(selectedSeriesFolder || availableSeries[0].folder_name);
                      }}
                    >
                      Existente
                    </Button>
                  )}
                  <Button
                    type="button"
                    size="sm"
                    variant={seriesMode === 'new' ? 'primary' : 'secondary'}
                    onClick={() => {
                      setSeriesMode('new');
                      setSelectedSeriesFolder('');
                      setSeason(1);
                      setEpisode(1);
                    }}
                  >
                    + Nueva
                  </Button>
                </div>
              </div>
              {seriesMode === 'existing' && availableSeries.length > 0 && (
                <Select value={selectedSeriesFolder} onChange={(e) => onSelectExistingSeries(e.target.value)}>
                  <option value="">Selecciona una serie...</option>
                  {availableSeries.map((s) => {
                    const isSelected = s.folder_name === selectedSeriesFolder;
                    const displaySeason = isSelected ? season : s.latest_season;
                    const displayNextEp = isSelected ? episode : s.next_episode;
                    return (
                      <option key={s.folder_name} value={s.folder_name}>
                        {s.title} {s.year ? `(${s.year})` : ''} · {s.episodes_count} cap. (sig: T{displaySeason}·E{displayNextEp})
                      </option>
                    );
                  })}
                </Select>
              )}
              <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr 2fr', gap: '0.5rem' }}>
                <Field label="Temp" htmlFor="up-season">
                  <Input id="up-season" type="number" min={1} value={season} onChange={(e) => onSeasonChange(Number(e.target.value))} />
                </Field>
                <Field label="Ep inicial" htmlFor="up-ep">
                  <Input id="up-ep" type="number" min={1} value={episode} onChange={(e) => setEpisode(Number(e.target.value))} />
                </Field>
                <Field label="Nombre capítulo" htmlFor="up-eptitle">
                  <Input id="up-eptitle" value={episodeTitle} onChange={(e) => setEpisodeTitle(e.target.value)} placeholder="Opcional" />
                </Field>
              </div>
            </div>
          )}

          <Field label="Título" htmlFor="up-title">
            <div style={{ display: 'flex', gap: '0.45rem', alignItems: 'center' }}>
              <Input
                id="up-title"
                value={title}
                onChange={(e) => setTitle(e.target.value)}
                placeholder="ej. Rescatando al Soldado Ryan"
                required
                style={{ flex: 1 }}
              />
              {type !== 'adult' && (
                <Button
                  type="button"
                  variant="teal"
                  size="sm"
                  loading={tmdbLookupLoading}
                  disabled={!title.trim()}
                  onClick={() => runTMDBLookup(title, year, type, { silent: false, forceOverwrite: true })}
                  title="Buscar año, duración, sinopsis, géneros y portada en TMDB"
                  style={{ whiteSpace: 'nowrap', flexShrink: 0 }}
                >
                  ✨ Autocompletar TMDB
                </Button>
              )}
            </div>
            {tmdbLookupInfo && (
              <div style={{ marginTop: '0.3rem', fontSize: '0.78rem', color: 'var(--vtv-teal-bright)' }}>
                ✓ {tmdbLookupInfo}
              </div>
            )}
            {titleHasEpisodeToken && (
              <div
                style={{
                  marginTop: '0.35rem',
                  padding: '0.5rem 0.7rem',
                  borderRadius: 8,
                  background: 'var(--vtv-amber-dim)',
                  border: '1px solid rgba(245, 158, 11, 0.4)',
                  fontSize: '0.8rem',
                  display: 'flex',
                  alignItems: 'center',
                  justifyContent: 'space-between',
                  gap: '0.5rem',
                  flexWrap: 'wrap',
                }}
              >
                <span style={{ color: 'var(--vtv-amber-bright)' }}>
                  El título incluye número de capítulo. Usa solo el nombre base de la serie para no duplicarla.
                </span>
                <Button
                  type="button"
                  size="sm"
                  variant="secondary"
                  onClick={() => setTitle(guessCleanSeriesTitle(title))}
                >
                  Limpiar a &ldquo;{guessCleanSeriesTitle(title)}&rdquo;
                </Button>
              </div>
            )}
            {similarExistingSeries && (
              <div
                style={{
                  marginTop: '0.35rem',
                  padding: '0.5rem 0.7rem',
                  borderRadius: 8,
                  background: 'var(--vtv-teal-dim)',
                  border: '1px solid rgba(20, 184, 166, 0.4)',
                  fontSize: '0.8rem',
                  display: 'flex',
                  alignItems: 'center',
                  justifyContent: 'space-between',
                  gap: '0.5rem',
                  flexWrap: 'wrap',
                }}
              >
                <span style={{ color: 'var(--vtv-teal-bright)' }}>
                  Ya existe una serie similar: <strong>{similarExistingSeries.title}</strong> ({similarExistingSeries.episodes_count} cap.)
                </span>
                <Button
                  type="button"
                  size="sm"
                  variant="teal"
                  onClick={() => {
                    setSeriesMode('existing');
                    onSelectExistingSeries(similarExistingSeries.folder_name);
                  }}
                >
                  Usar serie existente
                </Button>
              </div>
            )}
          </Field>

          <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr 1fr', gap: '0.6rem' }}>
            <Field label="Año" htmlFor="up-year">
              <Input
                id="up-year"
                type="number"
                min={1900}
                max={2100}
                placeholder="Auto (TMDB)"
                value={year}
                onChange={(e) => setYear(e.target.value)}
              />
            </Field>
            <Field
              label={localDurationDetected ? 'Duración (min · auto)' : 'Duración (min)'}
              htmlFor="up-dur"
            >
              <Input
                id="up-dur"
                type="number"
                min={1}
                placeholder="Auto"
                value={durationMin}
                onChange={(e) => {
                  setDurationMin(e.target.value);
                  setLocalDurationDetected(false);
                }}
              />
            </Field>
            <Field label="Clasificación" htmlFor="up-rating">
              <Select id="up-rating" value={type === 'adult' ? '+18' : rating} onChange={(e) => setRating(e.target.value)}>
                <option value="">Automático (TMDB)</option>
                {rating && !PRESET_RATINGS.includes(rating) && (
                  <option value={rating}>{rating} (TMDB)</option>
                )}
                <option value="G">G (Kids)</option>
                <option value="PG">PG (Kids)</option>
                <option value="PG-13">PG-13</option>
                <option value="R">R</option>
                <option value="TV-MA">TV-MA</option>
                <option value="+18">+18</option>
              </Select>
            </Field>
          </div>

          <Field label="Descripción / Sinopsis" htmlFor="up-overview">
            <Textarea id="up-overview" rows={3} value={overview} onChange={(e) => setOverview(e.target.value)} placeholder="Sinopsis opcional (si queda vacía se completa automáticamente con TMDB)..." />
          </Field>

          {/* Genre Chips */}
          <Field
            label="Géneros (chips)"
            hint={genres.length === 0 ? 'Si lo dejas vacío, TMDB asignará los géneros reales automáticamente.' : undefined}
          >
            <div style={{ display: 'flex', flexWrap: 'wrap', gap: '0.4rem', marginBottom: '0.35rem' }}>
              {genres.map((g) => (
                <button
                  key={g}
                  type="button"
                  onClick={() => removeGenreChip(g)}
                  className="vtv-badge vtv-badge-teal"
                  style={{ cursor: 'pointer' }}
                  title="Quitar género"
                >
                  {g} ✕
                </button>
              ))}
            </div>
            <div style={{ display: 'flex', gap: '0.45rem' }}>
              <Input
                placeholder="Añadir género y pulsar +"
                value={genreDraft}
                onChange={(e) => setGenreDraft(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') {
                    e.preventDefault();
                    addGenreChip(genreDraft);
                  }
                }}
              />
              <Button type="button" variant="secondary" onClick={() => addGenreChip(genreDraft)}>
                +
              </Button>
            </div>
            <div style={{ display: 'flex', flexWrap: 'wrap', gap: '0.35rem', marginTop: '0.35rem' }}>
              {PRESET_GENRES.filter((g) => !genres.includes(g)).map((g) => (
                <button
                  key={g}
                  type="button"
                  onClick={() => addGenreChip(g)}
                  className="vtv-badge vtv-badge-slate"
                  style={{ cursor: 'pointer' }}
                >
                  + {g}
                </button>
              ))}
            </div>
          </Field>

          {/* Poster Upload */}
          <Field label="Póster / Portada (opcional)" hint="JPG, PNG o WebP hasta 10 MB. Si no subes uno, TMDB buscará la carátula.">
            <div style={{ display: 'flex', alignItems: 'center', gap: '0.75rem', flexWrap: 'wrap' }}>
              <Button type="button" variant="secondary" size="sm" onClick={() => posterInputRef.current?.click()}>
                {posterFile ? 'Cambiar portada' : 'Seleccionar portada'}
              </Button>
              {posterFile && (
                <>
                  <span style={{ fontSize: '0.82rem', color: 'var(--vtv-teal-bright)' }}>{posterFile.name}</span>
                  <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    onClick={() => {
                      setPosterFile(null);
                      setPosterPreview('');
                    }}
                  >
                    Quitar
                  </Button>
                </>
              )}
              <input
                ref={posterInputRef}
                type="file"
                accept=".jpg,.jpeg,.png,.webp"
                style={{ display: 'none' }}
                onChange={(e) => handlePosterSelect(e.target.files?.[0] ?? null)}
              />
            </div>
          </Field>

          <Button type="submit" size="lg" loading={processingQueue} style={{ width: '100%' }}>
            {processingQueue
              ? 'Subiendo e indexando cola...'
              : `Iniciar subida (${queue.filter((q) => q.status !== 'done').length} archivo/s)`}
          </Button>
        </Card>
      </form>

      {/* Series Manager: Merge duplicate series / Rename / Re-enrich TMDB */}
      {availableSeries.length > 0 && (
        <Card style={{ display: 'grid', gap: '0.9rem' }}>
          <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: '0.6rem' }}>
            <div>
              <h2 style={{ margin: '0 0 0.2rem', fontSize: '1.15rem' }}>Gestor de Series ({availableSeries.length})</h2>
              <p style={{ margin: 0, color: 'var(--vtv-text-muted)', fontSize: '0.85rem' }}>
                Marca 2 o más series duplicadas para <strong>unificarlas en una sola</strong> (con todas sus temporadas) o renombra una serie y actualiza su portada desde TMDB sin mover archivos en R2.
              </p>
            </div>
            <Button
              type="button"
              variant="primary"
              size="sm"
              disabled={selectedMergeFolders.length < 2}
              onClick={() => openMergeModal(selectedMergeFolders)}
            >
              Unificar seleccionadas ({selectedMergeFolders.length})
            </Button>
          </div>

          <div style={{ display: 'grid', gap: '0.5rem' }}>
            {availableSeries.map((s) => {
              const checked = selectedMergeFolders.includes(s.folder_name);
              return (
                <div
                  key={s.folder_name}
                  style={{
                    display: 'flex',
                    alignItems: 'center',
                    justifyContent: 'space-between',
                    gap: '0.75rem',
                    padding: '0.72rem 0.9rem',
                    borderRadius: 10,
                    background: checked ? 'var(--vtv-amber-dim)' : 'rgba(7, 11, 20, 0.65)',
                    border: checked ? '1px solid var(--vtv-amber)' : '1px solid var(--vtv-border)',
                    flexWrap: 'wrap',
                  }}
                >
                  <label style={{ display: 'flex', alignItems: 'center', gap: '0.65rem', cursor: 'pointer', flex: 1, minWidth: 220 }}>
                    <input
                      type="checkbox"
                      checked={checked}
                      onChange={() => toggleSeriesForMerge(s.folder_name)}
                    />
                    <div>
                      <div style={{ fontWeight: 700, fontSize: '0.94rem', display: 'flex', alignItems: 'center', gap: '0.45rem', flexWrap: 'wrap' }}>
                        <span>{s.title}</span>
                        {s.year && <Badge tone="slate">{s.year}</Badge>}
                        <Badge tone="teal">
                          {s.seasons_count} {s.seasons_count === 1 ? 'temp.' : 'temps.'} · {s.episodes_count} cap.
                        </Badge>
                      </div>
                      <div className="font-mono" style={{ fontSize: '0.75rem', color: 'var(--vtv-text-muted)', marginTop: 2 }}>
                        Carpeta: {s.folder_name}
                      </div>
                    </div>
                  </label>

                  <Button
                    type="button"
                    variant="secondary"
                    size="sm"
                    onClick={() => openMergeModal([s.folder_name])}
                  >
                    Renombrar / TMDB
                  </Button>
                </div>
              );
            })}
          </div>
        </Card>
      )}

      {/* R2 Bucket Scanner */}
      <Card style={{ display: 'grid', gap: '0.85rem' }}>
        <h2 style={{ margin: 0, fontSize: '1.12rem' }}>Escanear catálogo existente en Cloudflare R2</h2>
        <p style={{ margin: 0, color: 'var(--vtv-text-muted)', fontSize: '0.88rem' }}>
          Indexa automáticamente videos de <code>movies/</code>, <code>shows/</code> y <code>adult/</code> (estos últimos quedan clasificados como +18 y ocultos por defecto).
        </p>
        <div style={{ display: 'flex', gap: '0.6rem', flexWrap: 'wrap' }}>
          <Input
            style={{ flex: 1, minWidth: 220 }}
            placeholder="Prefijo opcional (ej. movies/, shows/ o adult/)"
            value={scanPrefix}
            onChange={(e) => setScanPrefix(e.target.value)}
          />
          <Button type="button" variant="teal" loading={scanning} onClick={onScanCatalog}>
            {scanning ? 'Escaneando R2...' : 'Escanear catálogo R2'}
          </Button>
        </div>
        {scanSummary && (
          <div style={{ display: 'flex', gap: '1rem', flexWrap: 'wrap', fontSize: '0.9rem' }}>
            <Badge tone="slate">Escaneados: {scanSummary.scanned}</Badge>
            <Badge tone="teal">Indexados: {scanSummary.indexed}</Badge>
            {scanSummary.failed > 0 && <Badge tone="rose">Fallidos: {scanSummary.failed}</Badge>}
          </div>
        )}
      </Card>

      {/* Paginated Catalog Table */}
      <Card style={{ display: 'grid', gap: '1rem' }}>
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: '0.75rem' }}>
          <h2 style={{ margin: 0, fontSize: '1.15rem' }}>Biblioteca indexada ({filteredCatalog.length})</h2>
          <div style={{ display: 'flex', gap: '0.5rem', flexWrap: 'wrap', alignItems: 'center' }}>
            <Input
              style={{ width: 220, padding: '0.45rem 0.75rem', fontSize: '0.86rem' }}
              placeholder="Buscar título o capítulo..."
              value={catalogSearch}
              onChange={(e) => {
                setCatalogSearch(e.target.value);
                setPage(1);
              }}
            />
            {(['all', 'movies', 'series', 'adult'] as const).map((tab) => (
              <Button
                key={tab}
                type="button"
                size="sm"
                variant={catalogFilter === tab ? 'primary' : 'secondary'}
                onClick={() => {
                  setCatalogFilter(tab);
                  setPage(1);
                }}
              >
                {tab === 'all' ? 'Todos' : tab === 'movies' ? 'Películas' : tab === 'series' ? 'Series' : 'Adultos +18'}
              </Button>
            ))}
          </div>
        </div>

        {loadingCatalog ? (
          <TableSkeleton rows={5} />
        ) : paginatedCatalog.length === 0 ? (
          <div style={{ textAlign: 'center', padding: '2.5rem 1rem', display: 'grid', justifyItems: 'center', gap: '0.6rem', color: 'var(--vtv-text-muted)' }}>
            <svg width="56" height="56" viewBox="0 0 64 64" fill="none" aria-hidden="true">
              <rect x="6" y="14" width="52" height="36" rx="8" stroke="#475569" strokeWidth="2.5" />
              <path d="M27 25L39 32L27 39V25Z" fill="#334155" />
            </svg>
            <strong>No hay elementos para mostrar</strong>
            <span style={{ fontSize: '0.86rem' }}>Sube un video arriba o escanea tu bucket de R2.</span>
          </div>
        ) : (
          <>
            <div style={{ overflowX: 'auto' }}>
              <table style={{ width: '100%', borderCollapse: 'collapse', fontSize: '0.88rem' }}>
                <thead>
                  <tr style={{ textAlign: 'left', color: 'var(--vtv-text-muted)', fontSize: '0.76rem', textTransform: 'uppercase', borderBottom: '1px solid var(--vtv-border)' }}>
                    <th style={{ padding: '0.7rem 0.5rem' }}>Título</th>
                    <th style={{ padding: '0.7rem 0.5rem' }}>Tipo</th>
                    <th style={{ padding: '0.7rem 0.5rem' }}>Año / Rating</th>
                    <th style={{ padding: '0.7rem 0.5rem', textAlign: 'right' }}>Acciones</th>
                  </tr>
                </thead>
                <tbody>
                  {paginatedCatalog.map((item) => (
                    <tr key={item.jellyfin_item_id} style={{ borderBottom: '1px solid rgba(148,163,184,0.1)' }}>
                      <td style={{ padding: '0.75rem 0.5rem' }}>
                        <div style={{ fontWeight: 700, display: 'flex', alignItems: 'center', gap: '0.45rem', flexWrap: 'wrap' }}>
                          <span>{item.title}</span>
                          {item.type === 'Series' && (item.season || item.episode) ? (
                            <Badge tone="teal">
                              T{item.season || 1}·E{item.episode || 1}
                            </Badge>
                          ) : null}
                          {item.episode_title && (
                            <span style={{ fontWeight: 400, color: 'var(--vtv-text-muted)' }}>— {item.episode_title}</span>
                          )}
                        </div>
                        {item.genres?.length > 0 && (
                          <div style={{ fontSize: '0.76rem', color: 'var(--vtv-text-muted)', marginTop: 2 }}>
                            {item.genres.join(', ')}
                          </div>
                        )}
                      </td>
                      <td style={{ padding: '0.75rem 0.5rem' }}>
                        <Badge tone={item.is_adult ? 'rose' : item.type === 'Series' ? 'teal' : 'amber'}>
                          {item.is_adult ? 'ADULTOS +18' : item.type === 'Series' ? 'SERIE' : 'PELÍCULA'}
                        </Badge>
                      </td>
                      <td style={{ padding: '0.75rem 0.5rem', color: 'var(--vtv-text-secondary)' }}>
                        {item.year ?? '—'} {item.rating ? `· ${item.rating}` : ''}
                      </td>
                      <td style={{ padding: '0.75rem 0.5rem', textAlign: 'right' }}>
                        <div style={{ display: 'inline-flex', gap: '0.4rem' }}>
                          <Button type="button" variant="secondary" size="sm" onClick={() => openQuickEdit(item)}>
                            Editar
                          </Button>
                          <Button type="button" variant="danger" size="sm" onClick={() => setDeleteTarget(item)}>
                            Eliminar
                          </Button>
                        </div>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>

            {totalPages > 1 && (
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', paddingTop: '0.5rem' }}>
                <span style={{ fontSize: '0.84rem', color: 'var(--vtv-text-muted)' }}>
                  Página {currentPage} de {totalPages}
                </span>
                <div style={{ display: 'flex', gap: '0.45rem' }}>
                  <Button type="button" variant="secondary" size="sm" disabled={currentPage <= 1} onClick={() => setPage((p) => Math.max(1, p - 1))}>
                    ← Anterior
                  </Button>
                  <Button type="button" variant="secondary" size="sm" disabled={currentPage >= totalPages} onClick={() => setPage((p) => Math.min(totalPages, p + 1))}>
                    Siguiente →
                  </Button>
                </div>
              </div>
            )}
          </>
        )}
      </Card>

      {/* Quick Edit Modal */}
      <Modal open={Boolean(editingItem)} onClose={() => setEditingItem(null)} title="Edición rápida de contenido" maxWidth={520}>
        <form onSubmit={saveQuickEdit} style={{ padding: '1.25rem 1.4rem', display: 'grid', gap: '0.9rem' }}>
          <Field label="Título" htmlFor="ed-title">
            <Input id="ed-title" value={editForm.title} onChange={(e) => setEditForm({ ...editForm, title: e.target.value })} required />
          </Field>
          {editingItem?.type === 'Series' && (
            <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr 2fr', gap: '0.55rem' }}>
              <Field label="Temporada" htmlFor="ed-season">
                <Input id="ed-season" type="number" min={1} value={editForm.season} onChange={(e) => setEditForm({ ...editForm, season: Number(e.target.value) })} />
              </Field>
              <Field label="Capítulo #" htmlFor="ed-ep">
                <Input id="ed-ep" type="number" min={1} value={editForm.episode} onChange={(e) => setEditForm({ ...editForm, episode: Number(e.target.value) })} />
              </Field>
              <Field label="Título del capítulo" htmlFor="ed-eptitle">
                <Input id="ed-eptitle" value={editForm.episode_title} onChange={(e) => setEditForm({ ...editForm, episode_title: e.target.value })} />
              </Field>
            </div>
          )}
          <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: '0.65rem' }}>
            <Field label="Año" htmlFor="ed-year">
              <Input id="ed-year" type="number" value={editForm.year} onChange={(e) => setEditForm({ ...editForm, year: Number(e.target.value) })} />
            </Field>
            <Field label="Clasificación" htmlFor="ed-rating">
              <Input id="ed-rating" value={editForm.rating} onChange={(e) => setEditForm({ ...editForm, rating: e.target.value })} placeholder="PG-13, G, +18..." />
            </Field>
          </div>
          <Field label="Géneros (separados por coma)" htmlFor="ed-genres">
            <Input id="ed-genres" value={editForm.genresText} onChange={(e) => setEditForm({ ...editForm, genresText: e.target.value })} />
          </Field>
          <Field label="Sinopsis" htmlFor="ed-ov">
            <Textarea id="ed-ov" rows={3} value={editForm.overview} onChange={(e) => setEditForm({ ...editForm, overview: e.target.value })} />
          </Field>
          <label style={{ display: 'flex', alignItems: 'center', gap: '0.55rem', cursor: 'pointer', fontSize: '0.9rem' }}>
            <input
              type="checkbox"
              checked={editForm.is_adult}
              onChange={(e) => setEditForm({ ...editForm, is_adult: e.target.checked })}
            />
            <span style={{ color: '#fda4af', fontWeight: 600 }}>Pertenece al catálogo Adultos (+18)</span>
          </label>
          <div style={{ display: 'flex', justifyContent: 'flex-end', gap: '0.55rem' }}>
            <Button type="button" variant="secondary" onClick={() => setEditingItem(null)}>
              Cancelar
            </Button>
            <Button type="submit" loading={savingEdit}>
              Guardar cambios
            </Button>
          </div>
        </form>
      </Modal>

      {/* Delete Confirmation Modal */}
      <Modal open={Boolean(deleteTarget)} onClose={() => setDeleteTarget(null)} title="Confirmar eliminación" maxWidth={420}>
        <div style={{ padding: '1.25rem 1.4rem', display: 'grid', gap: '1rem' }}>
          <p style={{ margin: 0, color: 'var(--vtv-text-secondary)', fontSize: '0.92rem' }}>
            ¿Eliminar <strong>{deleteTarget?.title}</strong> del catálogo de PostgreSQL? El archivo en Cloudflare R2 se conservará intacto.
          </p>
          <div style={{ display: 'flex', justifyContent: 'flex-end', gap: '0.55rem' }}>
            <Button type="button" variant="secondary" onClick={() => setDeleteTarget(null)}>
              Cancelar
            </Button>
            <Button type="button" variant="danger" loading={deleting} onClick={confirmDeleteItem}>
              Sí, eliminar
            </Button>
          </div>
        </div>
      </Modal>

      {/* Merge / Rename Series Modal */}
      <Modal
        open={mergeModalOpen}
        onClose={() => setMergeModalOpen(false)}
        title={selectedMergeFolders.length > 1 ? `Unificar ${selectedMergeFolders.length} series en una` : 'Renombrar serie y actualizar TMDB'}
        maxWidth={500}
      >
        <form onSubmit={submitMergeSeries} style={{ padding: '1.25rem 1.4rem', display: 'grid', gap: '0.95rem' }}>
          <div style={{ fontSize: '0.84rem', color: 'var(--vtv-text-muted)' }}>
            Series incluidas:
            <ul style={{ margin: '0.35rem 0 0', paddingLeft: '1.2rem', color: 'var(--vtv-text-secondary)' }}>
              {selectedMergeFolders.map((f) => (
                <li key={f}>{f}</li>
              ))}
            </ul>
          </div>

          <Field
            label="Nombre oficial final de la serie"
            htmlFor="merge-title"
            hint="Ej: The Mask: The Animated Series (sin 1x01 ni nombre de capítulo)"
          >
            <Input
              id="merge-title"
              value={mergeForm.targetTitle}
              onChange={(e) => setMergeForm({ ...mergeForm, targetTitle: e.target.value })}
              required
            />
          </Field>

          <Field label="Año de estreno (opcional, ayuda a TMDB)" htmlFor="merge-year" hint="Ej: 1995 para The Mask">
            <Input
              id="merge-year"
              type="number"
              min={1900}
              max={2100}
              value={mergeForm.targetYear || ''}
              onChange={(e) => setMergeForm({ ...mergeForm, targetYear: Number(e.target.value) || 0 })}
              placeholder="1995"
            />
          </Field>

          <label style={{ display: 'flex', alignItems: 'center', gap: '0.55rem', cursor: 'pointer', fontSize: '0.9rem' }}>
            <input
              type="checkbox"
              checked={mergeForm.enrichTMDB}
              onChange={(e) => setMergeForm({ ...mergeForm, enrichTMDB: e.target.checked })}
            />
            <span>Buscar sinopsis, géneros y portada oficial en TMDB</span>
          </label>

          <div style={{ display: 'flex', justifyContent: 'flex-end', gap: '0.55rem' }}>
            <Button type="button" variant="secondary" onClick={() => setMergeModalOpen(false)}>
              Cancelar
            </Button>
            <Button type="submit" loading={mergingSeries}>
              {selectedMergeFolders.length > 1 ? 'Unificar series' : 'Guardar y actualizar'}
            </Button>
          </div>
        </form>
      </Modal>
    </AdminShell>
  );
}
