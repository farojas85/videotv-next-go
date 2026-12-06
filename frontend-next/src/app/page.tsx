'use client';

import { useEffect } from 'react';
import { useRouter } from 'next/navigation';

export default function HomePage() {
  const router = useRouter();
  useEffect(() => {
    const token = localStorage.getItem('videotv_token');
    router.replace(token ? '/browse' : '/login');
  }, [router]);

  return <main style={{ padding: '2rem' }}>Cargando VideoTV...</main>;
}
