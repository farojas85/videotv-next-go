# VideoTV — Next.js 16.5 + TypeScript 7 + Go (Goroutines)

Plataforma privada de streaming multimedia estilo Netflix diseñada para máximo rendimiento y mínimo consumo de CPU/RAM en VPS compartidos, con reproducción directa desde **Cloudflare R2** mediante **Presigned GET URLs**.

## Stack Tecnológico

- **Backend (`backend-go/`):** Go 1.27 (`chi/v5`, `pgx/v5`, `errgroup`, `aws-sdk-go-v2`, `golang-jwt/jwt/v5`, `x/time/rate`).
- **Frontend (`frontend-next/`):** Next.js 16.5 (Turbopack, `output: 'standalone'`), React 19.3, TypeScript 7.0, HLS.js.
- **Base de datos:** PostgreSQL 16 (`deploy/init.sql` con índice GIN en `media_catalog.genres`).
- **Almacenamiento / Streaming:** Cloudflare R2 (`Presigned PUT` para subida admin y `Presigned GET` directo para reproducción).

## Despliegue rápido con Docker

```bash
cd deploy
docker compose up -d --build
docker exec -i videotv-go-postgres psql -U postgres -d videotv < init.sql
```

Acceso local: `http://127.0.0.1:8090`
- **Usuario inicial:** `admin@videotv.app` / `admin123456`
- **Perfiles:** `Principal` (adulto) y `Kids` (PIN: `1234`)
