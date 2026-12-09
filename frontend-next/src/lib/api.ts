const API_BASE = process.env.NEXT_PUBLIC_API_URL ?? '';

export class ApiError extends Error {
  status: number;
  code?: string;
  locked?: boolean;
  retryAfterSeconds?: number;
  constructor(message: string, status: number, opts?: { code?: string; locked?: boolean; retryAfterSeconds?: number }) {
    super(message);
    this.status = status;
    this.code = opts?.code;
    this.locked = opts?.locked;
    this.retryAfterSeconds = opts?.retryAfterSeconds;
  }
}

export function getAuthHeaders(): Record<string, string> {
  if (typeof window === 'undefined') return { Accept: 'application/json' };
  const token = localStorage.getItem('videotv_token');
  const profileId = localStorage.getItem('videotv_profile_id');
  const headers: Record<string, string> = {
    Accept: 'application/json',
    'Content-Type': 'application/json',
  };
  if (token) headers.Authorization = `Bearer ${token}`;
  if (profileId) headers['X-Profile-Id'] = profileId;
  return headers;
}

export function buildLoginRedirectUrl(currentPath?: string): string {
  if (typeof window === 'undefined') return '/login';
  const target = currentPath ?? `${window.location.pathname}${window.location.search}`;
  if (!target || target === '/' || target.startsWith('/login')) {
    return '/login';
  }
  return `/login?redirect=${encodeURIComponent(target)}`;
}

export async function apiFetch<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(`${API_BASE}${path}`, {
    ...init,
    headers: {
      ...getAuthHeaders(),
      ...(init?.headers ?? {}),
    },
  });
  const data = (await res.json().catch(() => ({}))) as T & {
    message?: string;
    code?: string;
    locked?: boolean;
    retry_after_seconds?: number;
  };
  if (!res.ok) {
    const headerRetry = Number(res.headers.get('Retry-After') || 0);
    const retryAfterSeconds =
      typeof data.retry_after_seconds === 'number' && data.retry_after_seconds > 0
        ? data.retry_after_seconds
        : Number.isFinite(headerRetry) && headerRetry > 0
          ? headerRetry
          : undefined;
    throw new ApiError(data.message || `HTTP ${res.status}`, res.status, {
      code: data.code,
      locked: data.locked,
      retryAfterSeconds,
    });
  }
  return data;
}

export interface UploadProgressInfo {
  loaded: number;
  total: number;
  percent: number;
  bytesPerSecond: number;
  etaSeconds: number;
}

export function uploadFileWithProgress(
  url: string,
  file: File,
  headers: Record<string, string>,
  onProgress: (info: UploadProgressInfo) => void,
  onXhr?: (xhr: XMLHttpRequest) => void
): Promise<void> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    if (onXhr) onXhr(xhr);

    const startedAt = Date.now();
    xhr.upload.onprogress = (ev) => {
      if (!ev.lengthComputable) return;
      const elapsedSec = Math.max((Date.now() - startedAt) / 1000, 0.1);
      const bps = ev.loaded / elapsedSec;
      const remaining = Math.max(ev.total - ev.loaded, 0);
      const eta = bps > 0 ? remaining / bps : 0;
      onProgress({
        loaded: ev.loaded,
        total: ev.total,
        percent: Math.min(100, Math.round((ev.loaded / ev.total) * 100)),
        bytesPerSecond: bps,
        etaSeconds: eta,
      });
    };

    xhr.onload = () => {
      if (xhr.status >= 200 && xhr.status < 300) {
        resolve();
      } else {
        reject(new Error(`Error al subir a R2 (HTTP ${xhr.status})`));
      }
    };
    xhr.onerror = () => reject(new Error('Error de red al subir a Cloudflare R2. Verifica conexión y CORS.'));
    xhr.onabort = () => reject(new Error('Subida cancelada por el usuario.'));

    xhr.open('PUT', url, true);
    for (const [k, v] of Object.entries(headers)) {
      xhr.setRequestHeader(k, v);
    }
    xhr.send(file);
  });
}
