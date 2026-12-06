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

## Despliegue sin Docker (Bare-Metal)

Requisitos en el servidor: **Go 1.24+**, **Node.js 20+**, **PostgreSQL 16** y **Nginx**.

### 1. Base de datos PostgreSQL
```bash
sudo -u postgres createdb videotv
sudo -u postgres psql -d videotv -f deploy/init.sql
```

### 2. Backend Go
```bash
cd backend-go
go build -ldflags="-s -w" -o bin/videotv-api ./cmd/api

export PORT=8080
export DATABASE_URL="postgres://postgres:TU_PASSWORD@127.0.0.1:5432/videotv?sslmode=disable"
export JWT_SECRET="cambia-este-secreto-en-produccion"
export CLOUDFLARE_R2_ACCESS_KEY_ID="tu_access_key"
export CLOUDFLARE_R2_SECRET_ACCESS_KEY="tu_secret_key"
export CLOUDFLARE_R2_BUCKET="videotv-media"
export CLOUDFLARE_R2_ENDPOINT="https://<ACCOUNT_ID>.r2.cloudflarestorage.com"

./bin/videotv-api
```

### 3. Frontend Next.js 16.5
```bash
cd frontend-next
npm ci
npm run build
PORT=3000 npm start
```

### 4. Nginx y límites en `systemd` (opcional para VPS compartido)
En tu bloque `server` de Nginx del host, apunta `/api/` y `/up` a `http://127.0.0.1:8080` y `/` a `http://127.0.0.1:3000` (puedes tomar como base `deploy/nginx.conf`). Si compartes el VPS con otra aplicación, limita el servicio en `systemd` con `CPUQuota=100%` y `MemoryMax=2G`.
