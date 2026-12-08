# VideoTV — Skills de Navegación Web y Estándares UX

Este documento define las **7 skills de comportamiento y navegación web** aplicadas en `videotv-next-go` como guía viva para todo desarrollo y mantenimiento de la plataforma.

---

## 1. Navegación Predecible
- **Navbar fija persistente (`Navbar.tsx`):** permanece accesible en el catálogo (`/browse`) y en la vista de detalle (`/media/[itemId]`), adaptando su fondo glassmorphic al hacer scroll.
- **Breadcrumbs en administración (`AdminShell.tsx`):** todas las pantallas del panel admin muestran la ruta jerárquica (`VideoTV / Admin / ...`) junto a un sidebar colapsable en escritorio y drawer deslizable en móvil.
- **Botón "Atrás" del navegador sincronizado (`Modal.tsx`):** abrir un modal inserta una entrada en `window.history`; pulsar **Atrás** o **Esc** cierra el modal limpiamente sin sacar al usuario de la página actual. En el reproductor (`/watch/[itemId]`), **Volver** y **Esc** regresan exactamente a la pantalla previa.

## 2. Navegación por Teclado y Control Remoto (TV / Desktop)
- **Foco visible AA:** todos los elementos interactivos muestran anillo de foco de alto contraste (`:focus-visible` en turquesa brillante `--vtv-teal-bright`).
- **Catálogo (`MediaCarouselRow.tsx`):** cada tarjeta es enfocable (`tabIndex={0}`), soporta `ArrowLeft` y `ArrowRight` para desplazarse por la fila con `scrollIntoView` suave, y `Enter` / `Espacio` para abrir el detalle.
- **Reproductor (`watch/[itemId]/page.tsx`):**
  - `Espacio` o `K`: Reproducir / Pausar
  - `←` / `→`: Retroceder / Adelantar 10 segundos
  - `F`: Entrar / Salir de pantalla completa
  - `M`: Silenciar / Activar sonido
  - `Esc`: Salir de pantalla completa o volver atrás
- **Accesibilidad de movimiento:** respeta automáticamente `@media (prefers-reduced-motion: reduce)` en `globals.css`.

## 3. Búsqueda Rápida e Instantánea
- **Atajo global `/`:** desde cualquier punto del catálogo, presionar `/` enfoca inmediatamente el buscador de la navbar.
- **Debounce y sugerencias en vivo (`Navbar.tsx`):** aplica debounce de 180 ms, muestra hasta 6 coincidencias instantáneas con tipo/año y permite abrir directamente el detalle.
- **Historial reciente:** guarda las últimas 5 búsquedas en `localStorage` (`videotv_recent_searches`) con botón para limpiar el historial.

## 4. Descubrimiento de Contenido
- **Filas curadas en `/api/home` y `/browse`:**
  - Hero Billboard destacado con selector de ítems.
  - **Tendencias**, **Nuevos en VideoTV** y **Recomendados para ti**.
  - **Películas**, **Series** (agrupadas en una sola tarjeta por serie con conteo de capítulos), **Catálogo Adultos (+18)** (oculto por defecto hasta activarse por usuario y bloqueado en Modo Kids) y filas dinámicas por **género**.
- **Contenido similar (`/media/[itemId]`):** la página de detalle consulta `GET /api/media/{itemId}` y recomienda títulos afines por género/tipo respetando permisos del usuario y filtros Kids.

## 5. Continuidad de Experiencia
- **Continuar viendo:** guarda progreso cada 15 segundos, al pausar y al cambiar de episodio (`POST /api/progress`), mostrando barra de progreso en las tarjetas y botón *Continuar (mm:ss)* en el detalle.
- **Series y siguiente episodio:** recuerda el progreso por episodio individual, ofrece botón **Siguiente episodio** y avanza automáticamente al concluir un capítulo.
- **Persistencia de perfil y Modo Kids:** recuerda el perfil activo (`videotv_profile_id`). Al activar un perfil infantil se aplica `data-theme="kids"` (interfaz más simple y colorida) y salir hacia `/profiles` requiere validar el **PIN parental**.

## 6. Feedback Inmediato
- **Sistema de Toasts global (`ToastProvider` / `useToast`):** toda acción (login, añadir/quitar de Mi Lista, cambios de permisos, subida a R2, edición rápida, eliminación) comunica éxito, aviso o error de forma inmediata.
- **Estados de carga y vacíos:** todas las vistas emplean *skeleton loaders* con shimmer (`HeroSkeleton`, `CatalogRowSkeleton`, `TableSkeleton`), botones con spinner (`Button loading`), estados vacíos descriptivos y modales de confirmación antes de acciones destructivas.
- **Subida R2 con telemetría real (`uploadFileWithProgress`):** barra de progreso por archivo, velocidad en tiempo real, tiempo restante (ETA), botón **Cancelar** (aborta XHR) y **Reintentar**.

## 7. Rutas Protegidas con Retorno Automático
- **Redirección inteligente (`buildLoginRedirectUrl`):** si una sesión caduca o no existe token al visitar `/browse`, `/media/[itemId]`, `/watch/[itemId]`, `/profiles`, `/admin/upload` o `/admin/users`, se redirige a `/login?redirect=<ruta-original>`.
- **Retorno tras autenticar (`login/page.tsx`):** una vez validado el `username` y contraseña, la app valida que `redirect` sea una ruta interna segura y devuelve al usuario exactamente donde estaba.

## 8. Compatibilidad de Códecs y Preparación para Apps de TV
- Consulta la guía completa y contrato de capacidades (`?client=web|androidtv|appletv|tizen|webos|roku`) en [docs/codecs-and-tv-compatibility.md](codecs-and-tv-compatibility.md).
- Motor en 3 niveles (`direct` → `remux` → `transcode`) con auto-fallback en el reproductor web para soportar `.avi`, `.mkv`, `.mov`, `.webm` y `.mp4` sin bloquear la reproducción.

---

**Desarrollado por Cristian Figueroa · Contacto: [933552905](tel:+51933552905) · [WhatsApp](https://wa.me/51933552905)**
