'use client';

import { useState, FormEvent } from 'react';
import Link from 'next/link';
import { apiFetch } from '@/lib/api';

export default function AdminUploadPage() {
  const [title, setTitle] = useState('');
  const [year, setYear] = useState(2026);
  const [type, setType] = useState<'movie' | 'show'>('movie');
  const [season, setSeason] = useState(1);
  const [episode, setEpisode] = useState(1);
  const [episodeTitle, setEpisodeTitle] = useState('');
  const [file, setFile] = useState<File | null>(null);
  const [status, setStatus] = useState('');

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    if (!file) return;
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
      await fetch(presign.upload_url, {
        method: 'PUT',
        headers: presign.headers,
        body: file,
      });
      setStatus(`Subida completada en R2: ${presign.target_path}`);
    } catch (err) {
      setStatus(err instanceof Error ? err.message : 'Error al subir');
    }
  }

  return (
    <main style={{ maxWidth: 640, margin: '0 auto', padding: '2rem' }}>
      <Link href="/browse" className="btn-secondary">← Volver</Link>
      <h1>Subida directa a Cloudflare R2</h1>
      <form onSubmit={onSubmit} className="card" style={{ display: 'grid', gap: '0.85rem' }}>
        <select className="input" value={type} onChange={(e) => setType(e.target.value as 'movie' | 'show')}>
          <option value="movie">Película</option>
          <option value="show">Serie</option>
        </select>
        <input className="input" placeholder="Título" value={title} onChange={(e) => setTitle(e.target.value)} required />
        <input className="input" type="number" value={year} onChange={(e) => setYear(Number(e.target.value))} required />
        {type === 'show' && (
          <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr 2fr', gap: '0.5rem' }}>
            <input className="input" type="number" value={season} onChange={(e) => setSeason(Number(e.target.value))} placeholder="Temp" />
            <input className="input" type="number" value={episode} onChange={(e) => setEpisode(Number(e.target.value))} placeholder="Ep" />
            <input className="input" value={episodeTitle} onChange={(e) => setEpisodeTitle(e.target.value)} placeholder="Título episodio" />
          </div>
        )}
        <input type="file" accept=".mp4,.mkv,.webm,.mov,.avi,.srt,.vtt" onChange={(e) => setFile(e.target.files?.[0] ?? null)} required />
        <button className="btn-primary" type="submit">Firmar y Subir a R2</button>
        {status && <p style={{ color: '#ccc', margin: 0 }}>{status}</p>}
      </form>
    </main>
  );
}
