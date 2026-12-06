const API_BASE = process.env.NEXT_PUBLIC_API_URL ?? '';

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

export async function apiFetch<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(`${API_BASE}${path}`, {
    ...init,
    headers: {
      ...getAuthHeaders(),
      ...(init?.headers ?? {}),
    },
  });
  const data = (await res.json().catch(() => ({}))) as T & { message?: string };
  if (!res.ok) {
    throw new Error(data.message || `HTTP ${res.status}`);
  }
  return data;
}
