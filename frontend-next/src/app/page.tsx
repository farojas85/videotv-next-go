'use client';

import { useEffect } from 'react';
import { useRouter } from 'next/navigation';
import { VideoTVLogo } from '@/components/ui';

export default function HomePage() {
  const router = useRouter();
  useEffect(() => {
    const token = localStorage.getItem('videotv_token');
    router.replace(token ? '/browse' : '/login');
  }, [router]);

  return (
    <main style={{ minHeight: '100vh', display: 'grid', placeItems: 'center', padding: '2rem' }}>
      <div style={{ display: 'grid', justifyItems: 'center', gap: '1rem' }}>
        <VideoTVLogo size="lg" />
        <div style={{ color: 'var(--vtv-text-muted)', fontSize: '0.92rem' }}>Cargando plataforma...</div>
      </div>
    </main>
  );
}
