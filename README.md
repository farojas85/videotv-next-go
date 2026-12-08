# VideoTV — Next.js 16.5 + TypeScript 7 + Go (Goroutines)

Plataforma privada de streaming multimedia con identidad visual propia (*Midnight Indigo + Ámbar/Turquesa*), diseñada para máximo rendimiento y mínimo consumo de CPU/RAM en VPS compartidos, con reproducción directa desde **Cloudflare R2** mediante **Presigned GET URLs**.

## Stack Tecnológico y Funcionalidades

- **Backend (`backend-go/`):** Go 1.27 (`chi/v5`, `pgx/v5`, `errgroup`, `aws-sdk-go-v2`, `golang-jwt/jwt/v5`, `x/time/rate`).
- **Frontend (`frontend-next/`):** Next.js 16.5 (Turbopack, `output: 'standalone'`), React 19.3, TypeScript 7.0, HLS.js, `next/font` (*Space Grotesk* + *Plus Jakarta Sans* + *JetBrains Mono*), sistema de componentes reutilizables (`components/ui/`).
- **Autenticación por Nombre de Usuario:** login exclusivamente con `username` (normalizado en minúsculas, sin espacios ni email) + rate limit + JWT.
- **Series, Temporadas y Catálogo Adultos (+18):** agrupación automática de episodios por serie, selector de temporadas y capítulos en detalle y reproductor, gestión de usuarios con privilegios de catálogo (`movies`, `series`, `adult` desactivado por defecto para todos) y **Modo Kids** con tema colorido y salida protegida con PIN.
- **Estudio de Carga Admin (`/admin/upload`):** sidebar colapsable, zona Drag & Drop, cola múltiple a R2 con barra de progreso/velocidad/ETA/cancelar/reintentar, subida de póster con vista previa en vivo de tarjeta y tabla paginada con edición rápida.
- **Base de datos:** PostgreSQL 16 (`deploy/init.sql` + migración incremental en `deploy/migrations/20261208_add_username_to_users.sql` y auto-migración idempotente al arrancar).
- **Skills de Navegación Web y Compatibilidad de Códecs / TV:** documentadas en [docs/skills.md](docs/skills.md) y [docs/codecs-and-tv-compatibility.md](docs/codecs-and-tv-compatibility.md) (motor en 3 niveles `Direct Play R2` → `Remux rápido` → `Transcode universal H.264+AAC` para `.avi`/`.mkv`/`.mov` y negociación `?client=` para futuras apps de TV).

## Despliegue rápido con Docker

La imagen del backend (`deploy/Dockerfile.go`) ya incluye `ffmpeg` y `ffprobe`.

### 1. Crear `deploy/.env`
Crea el archivo `deploy/.env` (no lo subas a Git) junto a `deploy/docker-compose.yml`:

```env
DB_PASSWORD=tu-password-segura
JWT_SECRET=cambia-este-secreto-en-produccion

# Cloudflare R2
CLOUDFLARE_R2_ACCESS_KEY_ID=tu_access_key
CLOUDFLARE_R2_SECRET_ACCESS_KEY=tu_secret_key
CLOUDFLARE_R2_BUCKET=videotv-media
CLOUDFLARE_R2_ENDPOINT=https://<ACCOUNT_ID>.r2.cloudflarestorage.com
CLOUDFLARE_R2_PUBLIC_URL=https://media.tudominio.com

# TMDB y OMDb (opcionales: cadena de metadatos TMDB → OMDb → tags ffprobe → miniatura ffmpeg)
TMDB_API_KEY=tu_api_key_v3_de_tmdb
TMDB_LANGUAGE=es-MX
OMDB_API_KEY=tu_api_key_de_omdb

# Jellyfin opcional (por defecto false: modo ligero sin Jellyfin)
JELLYFIN_ACTIVE=false
JELLYFIN_SERVER_URL=http://jellyfin:8096
JELLYFIN_API_KEY=
```

> `CLOUDFLARE_R2_PUBLIC_URL`, `TMDB_API_KEY`, `OMDB_API_KEY` y Jellyfin son opcionales:
> - **Modo ligero por defecto (`JELLYFIN_ACTIVE=false`):** no levanta Jellyfin ni envía telemetría/fallback HLS hacia Jellyfin; todo funciona con Cloudflare R2 y el escáner nativo en Go.
> - **Modo híbrido opcional (`JELLYFIN_ACTIVE=true`):** activa la sincronización REST del catálogo desde Jellyfin (`/api/admin/media/sync-jellyfin`), el envío asíncrono de telemetría de progreso y el fallback HLS a Jellyfin cuando un ítem no tiene `DemoHlsUrl`.
> - **Cascada de metadatos:** el escáner consulta en orden `TMDB → OMDb → tags embebidos de ffprobe → miniatura ffmpeg` (y respeta sinopsis/géneros manuales del panel admin), rellenando solo los campos faltantes sin sobrescribir los ya resueltos.
> - **Sin `TMDB_API_KEY` ni `OMDB_API_KEY`:** el escáner igual funciona usando el título/año parseado, tags embebidos del archivo con `ffprobe` y la miniatura generada con `ffmpeg`.
> - **`OMDB_API_KEY` (respaldo opcional tras TMDB):** útil para completar sinopsis, géneros, clasificación o póster cuando TMDB no devuelve coincidencia o tiene datos parciales.
> - **Obtener `TMDB_API_KEY` gratis:** la API v3 de TMDB es gratuita y sin tarjeta de crédito; se genera en minutos en [themoviedb.org/settings/api](https://www.themoviedb.org/settings/api).
> - **Pruebas locales sin Cloudflare R2:** puedes usar **MinIO** en Docker como reemplazo compatible con S3 apuntando `CLOUDFLARE_R2_ENDPOINT` a tu instancia local de MinIO.

### 2. Levantar los contenedores e inicializar la base de datos

**Modo ligero (por defecto, sin Jellyfin, `JELLYFIN_ACTIVE=false`):**

```bash
cd deploy
docker compose up -d --build
docker exec -i videotv-go-postgres psql -U postgres -d videotv < init.sql
```

**Modo híbrido (opcional, con contenedor `jellyfin/jellyfin:latest` en `http://127.0.0.1:8096`):**

```bash
cd deploy
# Configura JELLYFIN_ACTIVE=true y JELLYFIN_API_KEY en deploy/.env
docker compose --profile jellyfin up -d --build
docker exec -i videotv-go-postgres psql -U postgres -d videotv < init.sql
```

Acceso local: `http://127.0.0.1:8090`
- **Credenciales iniciales (solo nombre de usuario, sin email):** `admin` / `admin123456`
- **Perfiles:** `Principal` (adulto) y `Kids` (PIN: `1234`, requerido también para salir del Modo Kids)
- **Panel Admin (Subida R2 y Catálogo):** `http://127.0.0.1:8090/admin/upload`
- **Gestión de Usuarios y Permisos (+18):** `http://127.0.0.1:8090/admin/users`

> [!WARNING]
> **Seguridad en producción:** cambia inmediatamente la contraseña inicial de `admin` desde **Gestión de Usuarios** y reemplaza `JWT_SECRET` y `DB_PASSWORD` por claves aleatorias largas en `deploy/.env`.

### Migración incremental para bases de datos existentes
Al arrancar, el backend ejecuta `EnsureSchema` automáticamente de forma idempotente (sin destruir datos). Si prefieres aplicar la migración de `username` manualmente en PostgreSQL:

```bash
psql -U postgres -d videotv -f deploy/migrations/20261208_add_username_to_users.sql
```

## Despliegue sin Docker (Bare-Metal)

Requisitos en el servidor: **Go 1.27+**, **Node.js 20+**, **PostgreSQL 16**, **Nginx** y **FFmpeg** (`ffmpeg` + `ffprobe` en el `PATH`).

### Instalación y ejecución automatizada (Bash)

Puedes automatizar la verificación de dependencias, creación de `deploy/.env`, inicialización idempotente de PostgreSQL y compilación del backend Go y frontend Next.js:

```bash
# Modo ligero (por defecto, sin Jellyfin)
./deploy/install-baremetal.sh

# Modo híbrido con Jellyfin nativo e inicio inmediato
./deploy/install-baremetal.sh --with-jellyfin --start
```

Para administrar los servicios compilados en segundo plano (PIDs en `deploy/.pids/` y logs en `deploy/logs/`):

```bash
./deploy/run-baremetal.sh start
./deploy/run-baremetal.sh status
./deploy/run-baremetal.sh logs
./deploy/run-baremetal.sh restart
./deploy/run-baremetal.sh stop
```

> Si prefieres realizar el proceso paso a paso de forma manual, conserva la referencia a continuación.

```bash
# En Ubuntu / Debian
sudo apt update && sudo apt install -y ffmpeg
```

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

# Cloudflare R2
export CLOUDFLARE_R2_ACCESS_KEY_ID="tu_access_key"
export CLOUDFLARE_R2_SECRET_ACCESS_KEY="tu_secret_key"
export CLOUDFLARE_R2_BUCKET="videotv-media"
export CLOUDFLARE_R2_ENDPOINT="https://<ACCOUNT_ID>.r2.cloudflarestorage.com"
export CLOUDFLARE_R2_PUBLIC_URL="https://media.tudominio.com"

# TMDB, OMDb y FFmpeg (opcionales)
export TMDB_API_KEY="tu_api_key_v3_de_tmdb"
export TMDB_LANGUAGE="es-MX"
export OMDB_API_KEY="tu_api_key_de_omdb"
# Opcional si ffmpeg/ffprobe no están en el PATH estándar:
# export FFPROBE_PATH="/usr/bin/ffprobe"
# export FFMPEG_PATH="/usr/bin/ffmpeg"

# Jellyfin opcional (por defecto false: modo ligero sin instalar Jellyfin)
export JELLYFIN_ACTIVE="false"
# Si deseas activar el modo híbrido con Jellyfin en el host Linux:
# export JELLYFIN_ACTIVE="true"
# export JELLYFIN_SERVER_URL="http://127.0.0.1:8096"
# export JELLYFIN_API_KEY="tu_api_key_de_jellyfin"

./bin/videotv-api
```

### 2.1. Jellyfin opcional en Bare-Metal (sin Docker)
Por defecto (`JELLYFIN_ACTIVE=false`) **no necesitas instalar Jellyfin**. Si deseas habilitar el modo híbrido en el mismo servidor Linux (Ubuntu/Debian):

1. **Instalar Jellyfin como servicio nativo:**
   ```bash
   curl -s https://repo.jellyfin.org/install-debuntu.sh | sudo bash
   sudo systemctl enable --now jellyfin
   ```
   Queda disponible en `http://127.0.0.1:8096`.

2. **Configurar biblioteca y API Key:**
   - Entra a `http://127.0.0.1:8096` y genera una llave en **Dashboard → API Keys**.
   - *(Opcional, si Jellyfin leerá archivos desde Cloudflare R2)* monta tu bucket en una carpeta local (ej. `/media`) con `rclone mount <remote>:<bucket> /media --vfs-cache-mode full` y agrégala como biblioteca en Jellyfin.

3. **Activar o desactivar cuando quieras:**
   - **Con Jellyfin activo:** exporta `JELLYFIN_ACTIVE="true"`, `JELLYFIN_SERVER_URL="http://127.0.0.1:8096"`, `JELLYFIN_API_KEY="tu_api_key"` y asegúrate de tener el servicio corriendo (`sudo systemctl start jellyfin`).
   - **Modo ligero (0 RAM de Jellyfin):** exporta `JELLYFIN_ACTIVE="false"` y detén el servicio (`sudo systemctl stop jellyfin`).

### 3. Frontend Next.js 16.5
```bash
cd frontend-next
npm ci
npm run build
PORT=3000 npm start
```

### 4. Nginx y límites en `systemd` (opcional para VPS compartido)
En tu bloque `server` de Nginx del host, apunta `/api/` y `/up` a `http://127.0.0.1:8080` y `/` a `http://127.0.0.1:3000` (puedes tomar como base `deploy/nginx.conf`). Si compartes el VPS con otra aplicación, limita el servicio en `systemd` con `CPUQuota=100%` y `MemoryMax=2G`.

## Benchmarks (ApacheBench y k6)

El repositorio incluye el script `benchmarks/run-benchmark.sh` para instalar herramientas y ejecutar pruebas de carga con **ApacheBench (`ab`)** y **k6** tanto en Docker como en Bare-Metal.

### 1. Instalar herramientas (`ab` y `k6`)
```bash
./benchmarks/run-benchmark.sh install-tools
```

### 2. Benchmark con Docker (stack limitado a 2 vCPUs)
```bash
./benchmarks/run-benchmark.sh docker --seed
```
> Si `k6` no está instalado localmente, el modo `docker` usa automáticamente la imagen `grafana/k6` conectada a la red de Docker Compose.

### 3. Benchmark sin Docker / local (Bare-Metal)
```bash
./benchmarks/run-benchmark.sh local --url http://127.0.0.1:8080 --seed
```
> También acepta el alias `baremetal` y carga `PORT` desde `deploy/.env` por defecto.

### 4. Flags útiles
- `--seed`: ejecuta `backend-go/cmd/loadseed` para generar usuarios, ítems y tokens JWT antes de correr las pruebas.
- `--ab-only` / `--k6-only`: ejecuta solo ApacheBench o solo k6.
- `--no-up`: en modo `docker`, omite `docker compose up -d --build`.
- `--install-tools`: instala `ab`/`k6` faltantes antes de iniciar el benchmark.
- `-n, --requests <N>` y `-c, --concurrency <C>`: número total de peticiones y concurrencia para `ab` (por defecto `2000` y `50`).

---

## Crédito del Desarrollador

**Desarrollado por Cristian Figueroa** · Contacto: [933552905](tel:+51933552905) · [WhatsApp](https://wa.me/51933552905)

