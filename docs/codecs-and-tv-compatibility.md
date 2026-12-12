# VideoTV — Skill de Códecs, Transcodificación y Compatibilidad para Apps de TV

Guía técnica y contrato de integración para soportar múltiples contenedores (`.mp4`, `.mkv`, `.avi`, `.webm`, `.mov`, `.m3u8`) en **navegadores web** y **futuras apps nativas de TV** (Android TV / Fire TV, Apple TV, Samsung Tizen, LG webOS y Roku) manteniendo un consumo mínimo de CPU y 0 disco temporal en VPS compartido.

---

## 1. Arquitectura de Reproducción en 3 Niveles (`backend-go/internal/transcode/`)

Al consultar `GET /api/stream/{itemId}`, el backend evalúa contenedor + códec de video + códec de audio (extraídos por `ffprobe` al indexar) frente a las capacidades del cliente:

| Nivel | Modo (`recommended_mode`) | Cuándo se activa | CPU en VPS | Disco temporal |
| :--- | :--- | :--- | :--- | :--- |
| **Nivel 1** | `direct` | Contenedor + video + audio compatibles con el cliente (ej. `.mp4` H.264+AAC en Web, o `.mkv` H.264/HEVC+AC3 en Android TV). | **0%** (reproduce directo desde Cloudflare R2) | 0 MB |
| **Nivel 2** | `remux` | Contenedor no nativo (ej. `.mkv` / `.mov` en Web) pero **video ya es H.264**. Copia el stream de video (`-c:v copy`) y convierte solo audio a AAC 192k en MP4 fragmentado al vuelo. | **~2–5%** | 0 MB (pipe HTTP) |
| **Nivel 3** | `transcode` | Contenedor legado (`.avi`, `.wmv`, `.flv`, `.mpg`) o códecs incompatibles (`mpeg4`, `divx`, `xvid`, `hevc` en Web). Transcodifica al vuelo a **H.264 8-bit (`yuv420p`, High@4.1, máx. 1080p) + AAC estéreo 48 kHz** en MP4 fragmentado. | Moderado (limitado a `2` hilos por stream y máx. `2` transcodes concurrentes) | 0 MB (pipe HTTP) |

---

## 2. Matriz de Compatibilidad por Plataforma (Web y Apps de TV)

| Plataforma / App | `client=` | Contenedores Directos | Video Directo | Audio Directo | Motor Recomendado en App |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **Web (Chrome/Edge/Firefox/Safari)** | `web` | `mp4`, `m4v`, `webm`, `m3u8` | H.264, VP9 | AAC, MP3, Opus | HTML5 `<video>` + HLS.js |
| **Android TV / Google TV / Fire TV** | `androidtv` / `firetv` | `mp4`, `mkv`, `webm`, `m3u8` | H.264, HEVC, VP9 | AAC, MP3, Opus, AC3/EAC3 | **Media3 / ExoPlayer** |
| **Apple TV (tvOS) / iOS** | `appletv` / `ios` | `mp4`, `m4v`, `mov`, `m3u8` | H.264, HEVC | AAC, AC3/EAC3 | **AVPlayer** |
| **Samsung Smart TV (Tizen)** | `tizen` | `mp4`, `mkv`, `m3u8` | H.264, HEVC, VP9 | AAC, MP3, AC3/EAC3 | AVPlay / HTML5 |
| **LG Smart TV (webOS)** | `webos` | `mp4`, `mkv`, `m3u8` | H.264, HEVC, VP9 | AAC, MP3, AC3/EAC3 | webOS Media / HTML5 |
| **Roku** | `roku` | `mp4`, `mkv`, `m3u8` | H.264, HEVC, VP9 | AAC, MP3, AC3/EAC3 | SceneGraph Video |

---

## 3. Contrato de Negociación de Capacidades para Apps de TV

Las futuras apps de TV o móviles solo deben enviar sus capacidades como parámetros de consulta en `GET /api/stream/{itemId}`:

```http
GET /api/stream/{itemId}?client=androidtv&supports_hevc=true&supports_mkv=true&supports_ac3=true&supports_dts=false
Authorization: Bearer <JWT>
X-Profile-Id: <PROFILE_UUID>
```

La API responde con todo listo para reproducir sin lógica duplicada en el cliente:

```json
{
  "status": "success",
  "data": {
    "stream": {
      "recommended_mode": "direct | remux | transcode | hls",
      "can_direct_play": true,
      "reason": "Reproducción directa desde Cloudflare R2 (0% CPU en servidor).",
      "direct_stream_url": "https://<account>.r2.cloudflarestorage.com/...",
      "compatible_stream_url": "/api/stream/<itemId>/transcode?st=<HMAC_TOKEN>",
      "r2_key": "movies/...",
      "media_info": {
        "container": "avi",
        "video_codec": "mpeg4",
        "audio_codec": "mp3",
        "resolution": "720p",
        "duration_seconds": 5460
      }
    }
  }
}
```

### Reglas para Clientes (Web y Apps de TV)
1. Si `recommended_mode === "direct"` (o `"hls"`), reproducir `direct_stream_url` directamente (redirige 302 a Cloudflare R2 con 0% CPU). En archivos multi-audio, activar la pista indicada por `selected_audio_track_order` / `audio_tracks` (`is_selected == true`) en el reproductor nativo (`media_kit` / ExoPlayer / AVPlayer).
2. Si `recommended_mode === "remux"` o `"transcode"`, reproducir `compatible_stream_url` (añadiendo `&start=<segundos>` para reanudar o hacer seek). El token firmado `?st=<HMAC>` ya incluye la pista de audio seleccionada (`-map 0:a:<track_order>?`).
3. **Cambio de pista de audio:** enviar `?audio_stream_index={track.index}` (o `?preferred_audio_language=es`) a `GET /api/stream/{itemId}` cuando se necesite recargar en modo `remux`/`transcode`; en `direct` sobre reproductores nativos, cambiar la pista en caliente usando `track_order` o idioma.
4. **Auto-fallback obligatorio:** si el reproductor del dispositivo dispara error de decodificación al intentar `direct_stream_url`, cambiar automáticamente a `${compatible_stream_url}&force=transcode&start=<segundo_actual>`. Si falla solo el cambio de pista de audio en Direct Play sobre video H.264, usar `${compatible_stream_url}&start=<segundo_actual>` (sin `force=transcode`) para remux rápido (~2–5% CPU).
5. **Seguridad del endpoint `/transcode`:** usa un token HMAC-SHA256 firmado de corta duración (`?st=`, vinculado a `itemId`, `user_id`, `profile_id`, `r2_key` y `audio_track_order`), por lo que el reproductor nativo (ExoPlayer, AVPlayer, `<video>`) nunca necesita enviar el JWT en la URL.

---

## 4. Configuración Recomendada para Reverse Proxy (Apache + Nginx)

Para que las transmisiones en vivo de FFmpeg no se corten ni queden retenidas en buffer:
- En `deploy/nginx.conf`: ya está configurado `proxy_buffering off` y `proxy_read_timeout 3600s` para `/api/stream/*/transcode`.
- En tu VirtualHost de **Apache** (si usas `ProxyPass` hacia `127.0.0.1:8090` o `127.0.0.1:8080`), añade `flushpackets=on` y un timeout amplio si vas a ver películas largas transcodificadas:
  ```apache
  ProxyTimeout 3600
  ProxyPass /api/stream/ http://127.0.0.1:8090/api/stream/ flushpackets=on
  ProxyPassReverse /api/stream/ http://127.0.0.1:8090/api/stream/
  ```

---

## 5. Buenas Prácticas al Subir Nuevos Videos (0% CPU en VPS)

Aunque VideoTV reproduce `.avi`, `.mkv`, `.mov` y `.webm` automáticamente, cuando quieras **máxima velocidad de arranque y 0% de uso de CPU** en cualquier dispositivo (Web + Smart TVs), el formato universal ideal es:
- **Contenedor:** `.mp4` con `+faststart`
- **Video:** H.264 (`libx264`, 8-bit `yuv420p`, High@4.1)
- **Audio:** AAC estéreo (`192 kbps`, `48 kHz`)

Comando rápido local con FFmpeg antes de subir archivos `.avi` muy pesados:
```bash
ffmpeg -i "entrada.avi" -c:v libx264 -preset fast -crf 21 -pix_fmt yuv420p -c:a aac -b:a 192k -ac 2 -movflags +faststart "salida.mp4"
```

---

**Desarrollado por Cristian Figueroa · Contacto: [933552905](tel:+51933552905) · [WhatsApp](https://wa.me/51933552905)**
