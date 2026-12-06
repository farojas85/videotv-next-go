import type { Metadata } from 'next';
import './globals.css';

export const metadata: Metadata = {
  title: 'VideoTV — Next.js 16.5 + Go',
  description: 'Plataforma privada de streaming multimedia con Cloudflare R2',
};

export default function RootLayout({ children }: { children: React.ReactNode }) {
  return (
    <html lang="es">
      <body>{children}</body>
    </html>
  );
}
