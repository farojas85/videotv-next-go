# VideoTV (`videotv-next-go`) — Especificación Técnica y Contrato API para App Flutter (Android & Android TV)

Documento maestro de integración para construir o migrar una aplicación **Flutter (APK para Android Móvil / Tablet / Android TV / Fire TV)** contra el backend en Go de **VideoTV**.

---

## 1. Resumen de la Arquitectura del Sistema

- **Backend API:** Go (`chi/v5` + `pgx/v5` + PostgreSQL 16 + AWS SDK v2 para Cloudflare R2 + FFmpeg/FFprobe).
- **Proxy en producción (Nginx):**
  - `/api/*` y `/up` → Backend Go (`:8080`)
  - `/` → Frontend Web Next.js (`:3000`)
- **Almacenamiento y Streaming:**
  - Los videos, pósters y subtítulos viven en **Cloudflare R2** (o MinIO S3-compatible).
  - El backend entrega **Presigned GET URLs** (válidas 4 horas) para **Direct Play (0% CPU en servidor)**.
  - Cuando un archivo usa un contenedor o códec no soportado por el dispositivo (`.avi`, `.wmv`, `.flv`, `mpeg4`, `dts`, etc.), el backend expone un **stream MP4 fragmentado al vuelo** (`/api/stream/{itemId}/transcode?st=<HMAC>`) con FFmpeg en 3 niveles: `direct` → `remux` → `transcode`.
- **Modelo de Negocio y Seguridad:**
  - **Login exclusivamente por `username`** (en minúsculas, sin espacios ni `@`, NO email).
  - **Multi-perfil configurable por cuenta:** cada cuenta inicia **por defecto con 1 perfil (`max_profiles = 1`)** y el administrador puede ajustarlo hasta **5 perfiles (`1..5`)**; el servidor bloquea estrictamente la creación y el uso de perfiles por encima de ese límite. Cada perfil tiene historial (`watch_history`), `my_list`, preferencia `is_kids` y `pin` opcional de 4 dígitos.
  - **Modo Kids (desactivado por defecto):** cada cuenta inicia con `allow_kids_profile = false` (sin perfil infantil). Solo si el administrador habilita `allow_kids_profile = true` el usuario puede crear/usar perfiles `is_kids`. Cuando está activo, filtra contenido a clasificaciones infantiles (`G`, `TV-Y`, `TV-Y7`, `TV-G`, `PG`), bloquea catálogo `+18`, activa tema visual infantil y exige verificar el PIN del perfil Kids para salir de él.
  - **Permisos de Catálogo por Usuario (`catalog_permissions`):** `{ movies: bool, series: bool, adult: bool }`. El acceso `adult` (+18) viene **desactivado (`false`) por defecto** para todas las cuentas hasta que un administrador lo habilite.
  - **Series agrupadas:** en `/api/home` y `/api/search`, todos los episodios de una misma serie se colapsan en **una sola tarjeta** con `episodes_count` y `seasons_count`. Al reproducir o abrir detalle, el backend devuelve todos los episodios ordenados por `season` y `episode`.

---

## 2. Configuración Base de Red y Headers Globales

- **`BASE_URL` configurable** (sin barra final, ej.: `https://tv.tudominio.com` o `http://192.168.1.10:8090`).
- **Headers recomendados en todas las peticiones autenticadas:**
  ```http
  Accept: application/json
  Content-Type: application/json
  Authorization: Bearer <JWT_TOKEN>
  X-Profile-Id: <ACTIVE_PROFILE_UUID>
  ```
- **Manejo global de códigos HTTP:**
  - `200` / `201`: Éxito (`"status": "success"`).
  - `401 Unauthorized`: Token ausente, inválido o expirado → intentar `POST /api/auth/refresh` si aún es válido, o limpiar sesión y redirigir a **Login**.
  - `403 Forbidden`: Cuenta suspendida (`subscription_status != "active"`), PIN incorrecto, o contenido restringido por permisos / Modo Kids. Mostrar `message` al usuario.
  - `404 Not Found`: Recurso no encontrado.
  - `422 Unprocessable Entity`: Error de validación (mostrar `message`).
  - `429 Too Many Requests`: Rate limit en Login (10 ráfagas / 1 cada 6s por IP) o `verify-pin` (5 ráfagas / 1 cada 12s por perfil).
  - `503 Service Unavailable`: Servidor ocupado transcodificando el máximo de streams concurrentes (máx. 2). Permitir botón *Reintentar*.
- **Formato estándar de error:**
  ```json
  { "status": "error", "message": "Descripción legible en español o inglés" }
  ```

---

## 3. Catálogo Completo de Endpoints para el APK

### 3.1 Salud y Descubrimiento del Servidor (Públicos)

#### `GET /up`
Verificación rápida de conectividad. Responde `200 OK` con texto plano `ok`.

#### `GET /api/info`
Handshake público para validar que la URL ingresada por el usuario corresponde a un servidor VideoTV compatible.
- **Respuesta `200 OK`:**
  ```json
  {
    "status": "success",
    "app": "VideoTV",
    "api_version": "1.0",
    "auth_mode": "username",
    "features": {
      "profiles": true,
      "kids_mode": true,
      "adult_catalog": true,
      "server_search": true,
      "token_refresh": true,
      "on_the_fly_transcode": true,
      "external_subtitles": true,
      "multi_audio_selection": true
    }
  }
  ```

---

### 3.2 Autenticación y Sesión

#### `POST /api/auth/login` (Público)
Autentica con `username` y `password`. Enviar `"client": "android"` o `"client": "androidtv"` (o `"remember": true`) para obtener un **JWT válido por 30 días** (`2592000` s) en lugar de 24h.
- **Request JSON:**
  ```json
  {
    "username": "admin",
    "password": "tu_password",
    "client": "androidtv",
    "remember": true
  }
  ```
- **Respuesta `200 OK`:**
  ```json
  {
    "status": "success",
    "token": "<JWT_HS256>",
    "expires_in": 2592000,
    "user": {
      "id": "uuid",
      "name": "Admin VideoTV",
      "username": "admin",
      "email": "admin@videotv.app",
      "subscription_status": "active",
      "is_admin": true,
      "max_profiles": 1,
      "allow_kids_profile": false,
      "catalog_permissions": {
        "movies": true,
        "series": true,
        "adult": false
      }
    },
    "profiles": [
      {
        "id": "uuid",
        "name": "Principal",
        "avatar_url": "https://api.dicebear.com/7.x/bottts/svg?seed=Principal&backgroundColor=0f172a",
        "is_kids": false,
        "has_pin": false,
        "preferences": { "audio_language": "es" }
      }
    ]
  }
  ```
- **Nota importante:** El campo `avatar_url` de perfiles por defecto apunta a **SVG** (DiceBear). En Flutter usar `flutter_svg` cuando la URL termine en `.svg` o contenga `/svg`, y `CachedNetworkImage` para PNG/JPG/WEBP (con fallback a inicial del nombre).

#### `GET /api/auth/user` (Auth)
Valida el JWT actual, verifica que la cuenta siga `active` y retorna `user` + `profiles` actualizados.

#### `POST /api/auth/refresh` (Auth)
Renueva silenciosamente el JWT antes de que caduque (recomendado al iniciar la app si han pasado > 7 días desde el último login/refresh).
- **Request JSON (opcional):**
  ```json
  { "client": "androidtv", "remember": true }
  ```
- **Respuesta `200 OK`:** Misma estructura que `/api/auth/login` (`token`, `expires_in`, `user`, `profiles`).

---

### 3.3 Perfiles y Control Parental (Auth)

#### `GET /api/profiles`
Lista los perfiles **activos y permitidos** del usuario autenticado (filtrados por `max_profiles` y `allow_kids_profile`).
- **Respuesta `200 OK`:**
  ```json
  {
    "status": "success",
    "max_profiles": 1,
    "allow_kids_profile": false,
    "profiles_count": 1,
    "can_create_more": false,
    "data": [
      {
        "id": "uuid",
        "name": "Principal",
        "avatar_url": "https://...",
        "is_kids": false,
        "has_pin": false,
        "preferences": { "audio_language": "es" }
      }
    ]
  }
  ```

#### `POST /api/profiles`
Crea un perfil respetando el límite `max_profiles` (`1..5`, por defecto `1`) y el permiso `allow_kids_profile` (por defecto `false`).
- **Request JSON:**
  ```json
  { "name": "Sala", "is_kids": false, "pin": "1234" }
  ```
  (`pin` es opcional; si se envía, debe tener exactamente 4 dígitos `^\d{4}$`).
- **Errores específicos:**
  - `403 Forbidden` (`code: "kids_profile_disabled"`): si envía `is_kids: true` cuando `allow_kids_profile == false`.
  - `422 Unprocessable Entity` (`code: "profile_limit_reached"`): si ya alcanzó `max_profiles` (o el tope global de 5).
- **Respuesta `201 Created`:**
  ```json
  {
    "status": "success",
    "data": { "id": "uuid", "name": "Sala", "is_kids": false, "has_pin": true }
  }
  ```

#### `PUT /api/profiles/{id}`
Actualiza nombre, `is_kids`, `avatar_url`, `preferences` o `pin` del perfil.
- **Request JSON (todos los campos son opcionales):**
  ```json
  {
    "name": "Sala TV",
    "is_kids": false,
    "avatar_url": "https://...",
    "current_pin": "1234",
    "pin": "5678",
    "preferences": { "audio_language": "es", "autoplay_next_episode": true }
  }
  ```
  - Enviar `"pin": ""` elimina el PIN (requiere `current_pin` si ya tenía PIN).
  - Desactivar `is_kids` en un perfil con PIN requiere `current_pin`.
  - Activar `is_kids: true` cuando `allow_kids_profile == false` responde `403 Forbidden` (`code: "kids_profile_disabled"`).

#### `DELETE /api/profiles/{id}`
Elimina un perfil (no permite borrar el último perfil restante).
- **Request JSON (si el perfil tiene PIN):** `{ "current_pin": "1234" }`

#### `POST /api/profiles/{id}/verify-pin`
Valida el PIN de 4 dígitos para entrar a un perfil protegido o **salir del Modo Kids**.
- **Request JSON:** `{ "pin": "1234" }`
- **Respuestas:** `200 OK` (`PIN verified.`), `403 Forbidden` (`Invalid PIN.`), `429 Too Many Requests`.

---

### 3.4 Catálogo, Inicio y Búsqueda (Auth + `X-Profile-Id`)

#### `GET /api/home` (alias: `GET /api/stream/home`)
Devuelve la pantalla principal completa filtrada según `X-Profile-Id` (Kids / Adultos / Permisos del usuario).
- **Respuesta `200 OK`:**
  ```json
  {
    "status": "success",
    "is_admin": true,
    "user": { "id": "uuid", "name": "Admin", "username": "admin", "is_admin": true },
    "profile": {
      "id": "uuid",
      "name": "Principal",
      "avatar_url": "https://...",
      "is_kids": false,
      "has_pin": false
    },
    "catalog_permissions": { "movies": true, "series": true, "adult": false },
    "my_list_ids": ["item_id_1", "item_id_2"],
    "data": {
      "featured": [ /* hasta 5 MediaItem para Hero Billboard */ ],
      "trending": [ /* hasta 16 MediaItem */ ],
      "newest": [ /* hasta 16 MediaItem */ ],
      "recommended": [ /* hasta 16 MediaItem */ ],
      "continue_watching": [
        {
          "progress_id": "uuid",
          "position_seconds": 845,
          "position_ticks": 8450000000,
          "percentage": 23.45,
          "item": { /* MediaItem */ }
        }
      ],
      "my_list": [ /* hasta 20 MediaItem */ ],
      "movies": [ /* hasta 40 MediaItem */ ],
      "series": [ /* hasta 40 MediaItem colapsados */ ],
      "adult": [ /* hasta 40 MediaItem, solo si adult=true y !is_kids */ ],
      "genres": [
        { "genre": "Acción", "items": [ /* hasta 12 MediaItem */ ] }
      ]
    }
  }
  ```

#### `GET /api/search` (alias: `GET /api/catalog`)
Búsqueda y exploración paginada en servidor sobre **todo el catálogo** (sin el límite de 40 ítems de `/api/home`). Respeta automáticamente `X-Profile-Id`, Modo Kids y `catalog_permissions`.
- **Query Params (todos opcionales):**
  - `q`: texto a buscar en `title`, `overview` y `genres`.
  - `type`: `all` (default) | `Movie` | `Series`.
  - `genre`: filtro exacto por género (ej. `Ciencia Ficción`).
  - `adult`: `false` (default, oculta +18) | `true` (incluye +18 si el usuario tiene permiso y no es Kids) | `only` (solo catálogo +18).
  - `sort`: `recent` (default) | `year` | `rating` | `title`.
  - `page`: entero ≥ 1 (default `1`).
  - `limit`: entero `1..60` (default `24`).
- **Respuesta `200 OK`:**
  ```json
  {
    "status": "success",
    "data": {
      "items": [ /* MediaItem[] */ ],
      "total": 128,
      "page": 1,
      "limit": 24,
      "has_more": true,
      "available_genres": ["Acción", "Animación", "Ciencia Ficción", "Drama"]
    }
  }
  ```

#### `GET /api/media/{itemId}`
Detalle completo de una película o serie: metadatos, duración, resolución, lista de episodios (si es serie), estado en Mi Lista, progreso actual y hasta 12 títulos similares.
- **Respuesta `200 OK`:**
  ```json
  {
    "status": "success",
    "data": {
      "media": { /* MediaItem (con episodes_count y seasons_count en Series) */ },
      "duration_seconds": 6420,
      "resolution": "1080p",
      "episodes": [ /* EpisodeItem[] ordenados por season/episode */ ],
      "in_my_list": true,
      "progress": { "position_seconds": 420, "percentage": 6.54 },
      "similar": [ /* hasta 12 MediaItem[] */ ]
    }
  }
  ```

#### `GET /api/stream/{itemId}/episodes`
Retorna únicamente el listado ordenado de episodios de una serie (`data.series_id`, `data.title`, `data.episodes`).

---

### 3.5 Mi Lista y Progreso de Reproducción (Auth + `X-Profile-Id`)

#### `POST /api/my-list/toggle`
Añade o quita un ítem de "Mi Lista" para el perfil indicado.
- **Request JSON:**
  ```json
  { "profile_id": "<PROFILE_UUID>", "jellyfin_item_id": "<ITEM_ID>" }
  ```
- **Respuesta `200 OK`:**
  ```json
  { "status": "success", "in_my_list": true }
  ```

#### `POST /api/progress`
Guarda el avance de reproducción (llamar cada **15 segundos** mientras reproduce, al pausar, al cambiar de episodio, al salir del reproductor y al terminar).
- **Request JSON:**
  ```json
  {
    "profile_id": "<PROFILE_UUID>",
    "jellyfin_item_id": "<PLAYABLE_ITEM_ID>",
    "position_seconds": 1240,
    "percentage": 34.5,
    "completed": false,
    "is_paused": false,
    "play_session_id": "opcional-uuid-sesion"
  }
  ```
  - **MUY IMPORTANTE en Series:** enviar `playable_item_id` (el `jellyfin_item_id` del **episodio activo** devuelto por `/api/stream/{itemId}`), no necesariamente el ID padre de la serie.
  - Si `completed` se omite, el servidor marca `completed = true` automáticamente cuando `percentage >= 90.0` (desapareciendo de "Continuar viendo").
- **Respuesta `200 OK`:** `{ "status": "success", "message": "Progress updated." }`

#### `DELETE /api/progress/{itemId}`
Elimina un ítem de la fila "Continuar viendo" del perfil activo (`X-Profile-Id` o `?profile_id=`).
- **Respuesta `200 OK`:** `{ "status": "success", "message": "Progress removed." }`

---

### 3.6 Reproducción de Video y Transcodificación (Core del Reproductor)

#### `GET /api/stream/{itemId}` (Auth + `X-Profile-Id`)
Negocia el mejor modo de reproducción según el dispositivo y entrega URLs firmadas listas para reproducir.

- **Query Params obligatorios/recomendados para Flutter Android / Android TV:**
  - `client`: `android` (móvil/tablet) o `androidtv` / `firetv` (TV).
    - Perfil por defecto en servidor para `android` / `androidtv`: `supports_hevc=true`, `supports_mkv=true`, `supports_ac3=true`, `supports_vp9=true`, `supports_dts=false`, `supports_av1=false`.
  - Overrides opcionales según capacidades reales del dispositivo:
    - `supports_hevc=true|false`
    - `supports_mkv=true|false`
    - `supports_ac3=true|false`
    - `supports_dts=true|false`
    - `supports_av1=true|false`
    - `supports_vp9=true|false`
  - `episode_id`: (en Series) ID del episodio específico a reproducir.
  - `audio_stream_index`: (opcional) índice real de `ffprobe` MediaStream de la pista de audio a forzar (ej. `1`, `2`).
  - `audio_track_order`: (opcional) posición 0-based entre pistas de audio (`0`, `1`, ...) como alternativa a `audio_stream_index`.
  - `preferred_audio_language`: (opcional) código ISO de idioma preferido (ej. `es`, `en`); si se omite, el servidor usa `profile.preferences.audio_language` o `'es'` por defecto.
- **Ejemplo de llamada desde Flutter:**
  ```http
  GET /api/stream/{itemId}?client=androidtv&supports_hevc=true&supports_mkv=true&supports_ac3=true&episode_id={epId}&preferred_audio_language=es
  Authorization: Bearer <JWT>
  X-Profile-Id: <PROFILE_UUID>
  ```
- **Respuesta `200 OK`:**
  ```json
  {
    "status": "success",
    "data": {
      "media": { /* MediaItem */ },
      "playable_item_id": "ep_item_id_o_movie_id",
      "active_episode": { /* EpisodeItem | null */ },
      "episodes": [ /* EpisodeItem[] */ ],
      "next_episode": { /* EpisodeItem | null */ },
      "stream": {
        "recommended_mode": "direct | remux | transcode | hls",
        "can_direct_play": true,
        "allow_force_transcode": true,
        "reason": "Reproducción directa desde Cloudflare R2 (0% CPU en servidor).",
        "direct_stream_url": "https://tu-api/api/stream/<playable_item_id>/direct?st=<HMAC_TOKEN>",
        "compatible_stream_url": "/api/stream/<playable_item_id>/transcode?st=<HMAC_TOKEN>",
        "fallback_hls_url": "https://...m3u8 (o null)",
        "selected_audio_stream_index": 2,
        "selected_audio_track_order": 1,
        "preferred_audio_language": "es",
        "has_multiple_audio_tracks": true,
        "preview_url": "https://... (opcional, firmada)",
        "media_info": {
          "container": "mkv",
          "video_codec": "h264",
          "audio_codec": "aac",
          "resolution": "1080p",
          "duration_seconds": 5460
        },
        "client_profile": {
          "client": "androidtv",
          "supports_hevc": true,
          "supports_mkv": true,
          "supports_ac3": true,
          "supports_dts": false,
          "supports_av1": false,
          "supports_vp9": true
        },
        "audio_tracks": [
          {
            "index": 1,
            "track_order": 0,
            "display_title": "Inglés · AC3 5.1",
            "title": "English",
            "language": "eng",
            "language_code": "en",
            "codec": "ac3",
            "channels": 6,
            "is_default": true,
            "is_selected": false
          },
          {
            "index": 2,
            "track_order": 1,
            "display_title": "Español (Latino) · AAC 2.0",
            "title": "Latino",
            "language": "spa",
            "language_code": "es",
            "codec": "aac",
            "channels": 2,
            "is_default": false,
            "is_selected": true
          }
        ],
        "subtitle_tracks": [
          { "index": 3, "codec": "subrip", "language": "spa", "title": "Español", "is_default": false }
        ],
        "external_subtitles": [
          {
            "language": "es",
            "format": "vtt",
            "url": "https://<account>.r2.cloudflarestorage.com/..."
          }
        ]
      },
      "progress": {
        "position_seconds": 320,
        "percentage": 5.86
      }
    }
  }
  ```

#### `GET /api/stream/{itemId}/transcode` (Sin Bearer JWT — Autenticado por `?st=<HMAC>`)
Entrega video `video/mp4` fragmentado al vuelo desde FFmpeg.
- **Query Params:**
  - `st`: Token HMAC firmado (ya viene incluido en `compatible_stream_url`, válido 4 horas).
  - `start`: Segundo inicial para reanudar o hacer seek en modo `remux`/`transcode` (ej. `&start=1240`).
  - `force`: `transcode` para forzar recodificación universal H.264 + AAC si el remux o Direct Play fallan.

#### Reglas Obligatorias del Reproductor Flutter
1. **Resolución de URL relativa:** `compatible_stream_url` llega como ruta relativa (`/api/stream/...`). En Flutter **siempre anteponer `BASE_URL`** si empieza con `/`:
   ```dart
   final fullUrl = path.startsWith('http') ? path : '$baseUrl$path';
   ```
2. **Selección inicial de fuente:**
   - Si `recommended_mode == "direct"` o `"hls"`: reproducir `direct_stream_url` (o `fallback_hls_url` si `direct_stream_url` está vacío). Hacer seek nativo a `progress.position_seconds` si `> 5` y `< duration - 10`.
   - Si `recommended_mode == "remux"` o `"transcode"`: usar `${baseUrl}${compatible_stream_url}` añadiendo `&start=${resumeAt}` (si `resumeAt > 5`) y `&force=transcode` cuando `recommended_mode == "transcode"`.
3. **Cálculo de tiempo y Seek en modo `remux` / `transcode`:**
   - Como FFmpeg envía un MP4 fragmentado desde `start`, el reloj interno del player arranca en `0:00`.
   - Mantener `streamOffset` (segundos).
   - **Tiempo mostrado / reportado a `/api/progress`:** `displayTime = isTranscoded ? streamOffset + playerPosition : playerPosition`.
   - **Duración total:** usar `media_info.duration_seconds` cuando `isTranscoded == true` (porque el stream pipe no trae duración en cabecera).
   - **Seek del usuario en modo `remux`/`transcode`:** actualizar `streamOffset = targetSeconds` y recargar el player con `&start=$targetSeconds`.
4. **Auto-Fallback obligatorio:** Si el player nativo (`media_kit` / ExoPlayer) lanza un error de decodificación o formato en modo `direct` o `remux`, cambiar automáticamente 1 vez a:
   `${baseUrl}${compatible_stream_url}&force=transcode&start=${displayTime.floor()}`
   y mostrar un toast/aviso *"Activando modo compatible (H.264 + AAC)"*.
5. **Selección y cambio de pistas de audio (Multi-Audio):**
   - El backend ya selecciona automáticamente la pista preferida (`preferred_audio_language` → `profile.preferences.audio_language` → `'es'`, priorizando variantes Latino cuando hay varias pistas en español) y devuelve `selected_audio_stream_index`, `selected_audio_track_order` y `audio_tracks` (con `is_selected: true`).
   - **En `remux` / `transcode`:** `compatible_stream_url` ya lleva el `AudioTrackOrder` firmado dentro del token `?st=<HMAC>` (FFmpeg mapea `-map 0:v:0 -map 0:a:<track_order>?`), por lo que el stream arranca en Español directamente.
   - **En `direct` (`direct_stream_url`):** el archivo MKV/MP4 llega completo desde R2 (0% CPU). Al cargarse las pistas nativas en `media_kit` / ExoPlayer, NO dejar la pista 0 por defecto del contenedor: activar automáticamente la pista que corresponda a `selected_audio_track_order` / `is_selected == true` (emparejando primero por idioma normalizado `es`/`spa`/`es-419`/`lat` y luego por posición `track_order`). Si el reproductor nativo no soporta cambio de pista en Direct Play para ese archivo, hacer fallback a `${baseUrl}${compatible_stream_url}&start=${displayTime.floor()}` (que ya hace remux rápido en español).
   - **Al cambiar de audio manualmente desde la UI:** en `direct` con soporte nativo, cambiar la pista en caliente sin recargar; en `remux`/`transcode` (o sin cambio en caliente), llamar nuevamente a `GET /api/stream/{itemId}?client=androidtv&episode_id={epId}&audio_stream_index={track.index}` y reanudar en `displayTime` (`&start=${pos}`).
   - **Persistencia en el perfil:** permitir guardar el idioma preferido con `PUT /api/profiles/{id}` enviando `{ "preferences": { "audio_language": "es" } }`.
6. **Subtítulos externos:** Cargar `stream.external_subtitles` (`.vtt` / `.srt`) en el reproductor usando sus URLs firmadas.
7. **Episodio siguiente automático:** Al terminar (`onCompleted`), guardar progreso (`completed: true`) y si `next_episode != null`, mostrar countdown de 5s o pasar automáticamente a `GET /api/stream/{itemId}?episode_id={next_episode.jellyfin_item_id}&preferred_audio_language={activeLang}`.
8. **Renovación de URL R2:** Las URLs presigned y el token `st` duran `STREAM_URL_TTL_MINUTES` (60 min por defecto). Si falla por `401`/`403` tras pausar largo tiempo, re-llamar a `GET /api/stream/{itemId}`.

---

## 4. Identidad Visual (Design Tokens para Flutter `ThemeData`)

El proyecto usa estética **Midnight Indigo + Ámbar Luminoso + Turquesa Eléctrico** y un tema secundario **Modo Kids**:

| Token | Tema Principal (Dark) | Tema Modo Kids (`is_kids == true`) | Uso |
| :--- | :--- | :--- | :--- |
| `bg` | `#070B14` | `#0C1938` | Fondo scaffold principal |
| `bgAlt` | `#0B1120` | `#11224D` | Fondo secundario / AppBar glass |
| `surface` | `#0F172A` | `#162C63` | Tarjetas, modales, sheets |
| `surfaceElevated` | `#142038` | `#1D397D` | Cards elevadas / inputs activos |
| `card` | `#111B2E` | `#18326E` | Poster card container |
| `amber` (Primary) | `#F59E0B` | `#FACC15` | CTA principal (Reproducir), badges Película |
| `amberBright` | `#FBBF24` | `#FDE047` | Hover/Active CTA |
| `teal` (Secondary) | `#14B8A6` | `#22D3EE` | Badges Serie, acciones secundarias |
| `tealBright` (Focus) | `#2DD4BF` | `#67E8F9` | **Borde de foco D-Pad (2.5px) en Android TV** |
| `rose` (Danger/+18) | `#F43F5E` | `#F43F5E` | Errores, eliminar, badge Adultos +18 |
| `textPrimary` | `#F8FAFC` | `#F8FAFC` | Títulos y texto principal |
| `textSecondary` | `#CBD5E1` | `#CBD5E1` | Subtítulos y descripciones |
| `textMuted` | `#94A3B8` | `#94A3B8` | Metadatos secundarios |

- **Tipografía:** `Space Grotesk` (títulos/display), `Plus Jakarta Sans` (cuerpo/UI), `JetBrains Mono` (tiempos del reproductor, códigos técnicos).

---

## 5. Arquitectura y Paquetes Recomendados en Flutter

- **Motor de Video (clave para MKV/HEVC/AC3/SRT en Android & Android TV):**
  - **Opción 1 (Recomendada):** `media_kit` + `media_kit_video` + `media_kit_libs_android_video` (basado en `libmpv` — reproduce MKV, MP4, HEVC, AC3, DTS, subtítulos embebidos y externos con aceleración por hardware y casi 100% Direct Play desde R2!).
  - **Opción 2 (Nativa Android):** `video_player` (Media3/ExoPlayer) + controles personalizados con soporte D-Pad + fallback automático a `/transcode`.
- **Red y Almacenamiento:** `dio` (interceptors para `Authorization`, `X-Profile-Id`, auto-refresh y manejo de `401`), `flutter_secure_storage` (JWT y URL del servidor), `shared_preferences` (perfil activo, búsquedas recientes).
- **Imágenes y SVGs:** `cached_network_image` (pósters/backdrops) + `flutter_svg` (avatares DiceBear `.svg`).
- **Estado y Navegación:** `flutter_riverpod` (o `provider`/`bloc` según lo ya avanzado en el proyecto previo) + `go_router`.
- **Android / Android TV:**
  - `wakelock_plus` durante reproducción de video.
  - `SystemChrome.setPreferredOrientations` (landscape inmersivo en reproductor).
  - Soporte completo **D-Pad / Control Remoto** (`FocusableActionDetector`, `Shortcuts`, `LogicalKeyboardKey.select/arrowLeft/arrowRight/arrowUp/arrowDown/mediaPlayPause`) con borde de foco `#2DD4BF`.
  - En `AndroidManifest.xml`: `INTERNET`, `android:usesCleartextTraffic="true"` (opcional si el usuario se conecta a IP local HTTP en LAN), y `<category android:name="android.intent.category.LEANBACK_LAUNCHER"/>` + `android:required="false"` en `android.hardware.touchscreen` si el APK también correrá en Android TV / Fire TV.

---

## 6. Flujo de Pantallas del APK

1. **Splash / Verificación de Servidor:**
   - Lee `BASE_URL` y `JWT` de almacenamiento seguro.
   - Si no hay `BASE_URL` (o en modo multi-servidor), pide URL y valida con `GET /api/info`.
   - Si hay `JWT`, llama a `GET /api/auth/user` (o `POST /api/auth/refresh`) para validar sesión y traer perfiles.
2. **Login (`username` + `password`):**
   - Campo usuario (sin validación de email, normalizado en minúsculas, sin espacios).
   - Llama `POST /api/auth/login` con `client: isTv ? "androidtv" : "android"` y `remember: true`.
3. **Selector de Perfiles ("¿Quién está viendo?"):**
   - Grid de perfiles (`GET /api/profiles`), badge `KIDS`, candado si `has_pin == true`, botón *Crear perfil* (si `can_create_more`), editar/eliminar perfil.
   - Si `has_pin == true`, pide PIN de 4 dígitos y valida con `POST /api/profiles/{id}/verify-pin`.
4. **Inicio / Catálogo (`GET /api/home`):**
   - Aplica tema Kids si `profile.is_kids == true`.
   - Tabs/Navegación: **Inicio**, **Películas** (si `permissions.movies`), **Series** (si `permissions.series`), **Adultos +18** (solo si `permissions.adult && !is_kids`), **Mi Lista**, **Buscar**.
   - Secciones en Inicio: Hero Billboard (con botón Reproducir / Info / +Mi Lista), **Continuar viendo** (con barra de progreso y opción *Quitar* vía `DELETE /api/progress/{itemId}`), **Mi Lista**, **Tendencias**, **Nuevos en VideoTV**, **Recomendados**, **Películas**, **Series**, **Adultos +18** y carruseles por **Género**.
   - **Salir de Modo Kids:** exige modal PIN llamando a `POST /api/profiles/{id}/verify-pin` antes de volver al selector de perfiles.
5. **Búsqueda y Exploración (`GET /api/search`):**
   - Debounce 300 ms, chips de filtro por tipo (`Todos`, `Películas`, `Series`, `+18` si aplica), chips de `available_genres`, orden (`Recientes`, `Año`, `Rating`, `A-Z`), scroll infinito con `page` + `has_more`, e historial local de últimas 5 búsquedas.
6. **Detalle de Película / Serie (`GET /api/media/{itemId}`):**
   - Backdrop con gradiente, badges (año, rating, resolución, duración, temporadas/episodios), botón **Reproducir** o **Continuar (mm:ss)**, toggle **Mi Lista** (`POST /api/my-list/toggle`), selector de **Temporadas y Episodios** (si es Serie) y carrusel **Similares**.
7. **Reproductor Fullscreen (`GET /api/stream/{itemId}`):**
   - Controles táctiles + D-Pad (`Play/Pause`, `-10s`, `+10s`, barra seek, velocidad `0.5x..2x`, pistas de audio/subtítulos, selector de episodios, botón **Siguiente episodio** y botón manual **Modo Compatible / Direct Play**).
   - Reporta `POST /api/progress` cada 15s, al pausar, al cambiar episodio y al salir.

---

## 7. Endpoints de Administración (Referencia Opcional — Uso Web)

Normalmente la app Flutter es solo de consumo (streaming), pero si en el futuro se agrega sección admin (`user.is_admin == true`):
- `GET /api/admin/media/status`, `GET /api/admin/media/catalog`, `GET /api/admin/media/series`, `GET /api/admin/media/lookup`
- `POST /api/admin/media/presigned-upload-url`, `POST /api/admin/media/presigned-poster-url`, `POST /api/admin/media/index`, `POST /api/admin/media/scan`, `POST /api/admin/media/series/merge`, `POST /api/admin/media/sync-jellyfin`
- `PATCH /api/admin/media/catalog/{itemId}`, `DELETE /api/admin/media/catalog/{itemId}`
- `GET /api/admin/users`, `POST /api/admin/users`, `PUT /api/admin/users/{id}`, `DELETE /api/admin/users/{id}`
