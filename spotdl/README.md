# Descargas de música

Servicio propio (no la imagen oficial de spotDL) que recibe enlaces de Spotify o de YouTube,
los resuelve y deja los archivos en `/data/media/musica/{artista}/{álbum}/{título}.m4a`. Los
enlaces de Spotify se resuelven con [spotDL](https://spotdl.github.io/spotify-downloader/); los de
YouTube, con yt-dlp (que es el mismo motor con el que spotDL baja el audio). La app Go lo consulta
como proxy autenticado; el servicio no publica puerto, solo se alcanza por la red de compose y exige
el token del módulo en cada petición (ver `../internal/module/module.go`).

## API que consume la interfaz (a través de la app)

Todas requieren sesión.

```
GET /api/spotdl
200 {"enabled": true, "items": [job, ...]}
200 {"enabled": false, "items": []}          # SPOTDL_URL sin configurar
503 "El servicio de descargas de música no responde."

POST /api/spotdl   {"url": "https://open.spotify.com/..."}   # o un enlace de YouTube
200 job                                       # también si ya estaba en cola
400 "Ese enlace no sirve para descargar."
429 "Ya tienes 2 descargas en cola; espera a que terminen."
429 "Hay demasiadas descargas en cola."
503

GET /api/spotdl/search?q=bomba%20estereo
200 {"items": [item, ...]}                    # también {"items": []} con SPOTDL_URL sin configurar
400 "Escribe entre 2 y 100 caracteres para buscar."
502 "No se pudo buscar música para descargar. Intenta de nuevo en un momento."
504 "La búsqueda está tardando. Intenta de nuevo en un momento."
503

GET /api/spotdl/preview?url=https://open.spotify.com/album/ID   # o /playlist/ID: sus canciones, antes de bajarlo
200 preview                                   # Cache-Control: private, no-store
400 "Solo se pueden abrir álbumes y playlists de Spotify."
404 "Este álbum ya no está disponible."        # o la playlist; "no encontrado" con SPOTDL_URL sin configurar
502 "No se pudo abrir. Intenta de nuevo en un momento."
504 "Está tardando en abrir. Intenta de nuevo en un momento."
503

GET /api/spotdl/cover/{clave}                 # carátula de un resultado de la búsqueda (o de un álbum o playlist abierto)
200 imagen                                    # Cache-Control: private, max-age=86400
404                                           # clave que no salió de una búsqueda
502 "No se pudo traer la carátula."

DELETE /api/spotdl/{id}
200 {"ok": true}                              # lo cancela si corre y lo quita de la lista; con un aviso, lo da por visto
400 "Trabajo no válido."
403 "Solo quien pidió esta descarga puede cancelarla o quitarla."
404

POST /api/spotdl/{id}/retry                   # sin cuerpo
200 job                                       # vuelve a la cola pidiendo solo lo que falló
400 "Trabajo no válido."
403 "Solo quien pidió esta descarga puede reintentarla."
404
409 "Esta descarga ya no se puede reintentar."
429                                           # mismos límites que un alta
```

```json
{
  "id": "a1b2c3d4e5f60708",
  "url": "https://open.spotify.com/playlist/37i9dQZF1DXcBWIGoYBM5M",
  "title": "Mix para el carro",
  "status": "downloading",
  "current": "Daft Punk - One More Time",
  "total": 42,
  "done": 7,
  "progress": 0.1667,
  "error": "",
  "created": 1763400000000,
  "owner": "ana",
  "attempts": 1,
  "notice": "",
  "mine": true
}
```

- `status`: `queued | downloading` (corre), `error` (algo falló y se puede reintentar: la
  interfaz muestra `error` y «Reintentar»), `finished` (ya no hay nada que hacer).
- `finished` no es una fila: es un aviso para su dueño (`notice`, p. ej. «Tomá» ya está en tu
  biblioteca.) que la interfaz muestra una vez y borra con `DELETE`. Solo lo ve su dueño (los
  trabajos sin dueño, el administrador). Con fallos, `error` trae el resumen y el aviso va en tono de advertencia.
- `error` y `notice` son texto para el usuario («22 canciones no se pudieron descargar:
  Canción — Artista, …»). Nunca traen URLs, excepciones ni trazas; eso queda en el log del servicio.
- `attempts`: ejecuciones pedidas (1 la original); `> 1` es un reintento.
- `progress`: `0..1`, o `null` mientras no se conoce el total. En un reintento, `total` es el
  número de canciones que se vuelven a pedir.
- `owner`: usuario que la pidió; `mine` (lo calcula la app): si este usuario puede
  cancelarla, quitarla o reintentarla (su dueño o el administrador). La música descargada es de todos.
- Un `POST` repetido de una URL que el mismo usuario ya tiene en cola devuelve el mismo trabajo; otro usuario recibe el suyo.
- `item` de la búsqueda: `{"kind": "track"|"album", "title", "artist", "album", "year", "duration", "cover", "url"}`
  (lo que no haya, vacío o `0`; `duration` en segundos; `cover` es `/api/spotdl/cover/{clave}`). Ver «Buscar para descargar».
- `preview`: `{"kind": "album"|"playlist", "title", "artist" (en una playlist, su dueño), "year", "cover", "url", "total",
  "tracks": [{"title", "artist", "album", "duration", "cover", "url", "have"}, ...]}`. `tracks` trae hasta 200; `total`, cuántas
  tiene de verdad. `url` de cada canción es `open.spotify.com/track/ID`, para bajarla sola. `have` lo pone la app.
- La interfaz consulta cada 4 s mientras haya trabajos activos (aunque cambie de vista, para
  que llegue el aviso) y no bloquea la biblioteca si responde `503`.

### Reintentos

- Máximo 3 ejecuciones por trabajo: la original, **un reintento automático** inmediato si
  quedó algo transitorio, y uno que pide el usuario. Vale la pena el automático: los fallos
  de yt-dlp suelen ceder al repetir y solo cuesta volver a pedir las fallidas.
- Un reintento de un enlace de Spotify pide a spotDL solo las URLs de canción que fallaron
  (spotDL acepta varias); las 124 que ya están no se vuelven a pedir. Si no se sabe cuáles
  fallaron (toda la ejecución falló, o un trabajo viejo sin su `errors-{id}.txt`), se repite el
  enlace entero y `--overwrite skip` salta lo descargado. Un enlace de YouTube se repite
  siempre entero: se vuelve a resolver con yt-dlp, el plan es el mismo y `--overwrite skip`
  deja pasar solo lo que falte.
- Clasificación de cada línea de `--save-errors` (spotDL 4.6: `{url} - {Excepción}: {mensaje}`):
  - **Permanente** (no se reintenta): `LookupError` (sin resultados en el proveedor),
    `AudioProviderError: No metadata found…` (yt-dlp no obtuvo el video) y las líneas sin URL
    de canción (`Song is missing required fields`, `Error occurred while reinitializing song`),
    porque no hay cómo pedir solo esa.
  - **Transitorio**: todo lo demás (`AudioProviderError: YT-DLP download error`, ffmpeg,
    metadatos, red, límites). También es transitorio que la ejecución entera falle (código de
    salida, tiempo máximo).
- Sin nada transitorio, o sin intentos, el trabajo pasa a `finished` con un aviso que dice qué
  quedó sin descargar («3 canciones de «Tomá» no están disponibles: …»). Los nombres salen del
  `--save-file` que spotDL escribe al terminar, sin consultas extra.
- Si falla yt-dlp al resolver un enlace de YouTube, su mensaje decide: «Video unavailable»,
  «Private video», «not available» o un video terminado no se reintentan; un error de red, un
  403 o un 503 sí.

### Canciones que ya están en la biblioteca

La misma canción existe en Spotify como sencillo y dentro de un álbum, con ids distintos. Como
la ruta incluye el álbum, `--overwrite skip` no la detecta. Por eso la primera ejecución de un
trabajo (no los reintentos) va en dos pasos:

1. `spotdl save <enlace> --save-file plan-{id}.spotdl --lyrics` (sin proveedores de letras):
   la lista de canciones con artista, título, duración y pistas del álbum, sin buscar en YouTube.
2. Se salta la canción que ya está en disco con el mismo artista (cualquiera del `TPE1`) y
   título normalizados (sin mayúsculas, tildes ni signos), ±3 s de duración y un álbum con
   igual o más pistas (`TRCK n/total`). Si solo está el sencillo, la versión del álbum sí se
   baja: la app borra luego el duplicado y conserva el álbum. El resto va a
   `to-download-{id}.spotdl` y se baja con `spotdl download` sobre ese archivo, sin volver a
   consultar Spotify por cada canción. Si no queda nada, no se ejecuta `download`.

El aviso final dice cuántas ya estaban («3 canciones ya estaban en la biblioteca.»). Si `save`
falla, cuenta como un fallo de la ejecución (con su reintento automático); si el filtro falla
por otra cosa, se baja el enlace entero como antes: es mejor bajar de más que perder canciones.
Un enlace de YouTube no necesita el paso 1: yt-dlp ya trae el plan, y el filtro usa solo la
coincidencia de artista, título y duración.

Solo se aceptan enlaces de Spotify (`https://open.spotify.com/(intl-xx/)?{track|album|playlist|artist}/ID`)
y de YouTube (video, `youtu.be/ID`, o lista). En Spotify, spotDL resuelve el enlace y busca cada pista
en YouTube; en YouTube, se baja el video elegido. La búsqueda de texto del buscador (abajo) entrega
esos mismos enlaces, así que no es un camino aparte.

## Buscar para descargar

En Buscar, con 3 letras o más y descargas activas, debajo de lo de la biblioteca aparece «Para descargar»:
canciones, álbumes y playlists que no están en la biblioteca, cada uno con su botón. Se pide sola 600 ms después de
que la persona deja de escribir (más los 200 ms del buscador) y seguir escribiendo la cancela; lo que ya
está (mismo primer artista y título, sin mayúsculas ni tildes) se esconde; una playlist, solo si hay una en
PaloBox con el mismo nombre. «Descargar» hace el mismo
`POST` que un enlace pegado.

- **Spotify primero** (`search.py`): la consulta `searchDesktop` del reproductor web, la misma que usa
  `SpotipyFree.search` de spotDL, pero cruda, porque esa solo devuelve canciones y aquí una sola consulta trae
  canciones (6), álbumes (4) y playlists (4, con su dueño como «artista»: «Spotify» o quien la armó). Sin credenciales y con la sesión y el identificador de la consulta que
  `spotdl_fast.py` guarda en `palobox-spotify.json` (medido: 5,3 s sin nada guardado, el primer arranque).
  Resultados: `open.spotify.com/track/ID`, `/album/ID` y `/playlist/ID`, que siguen el camino de Spotify (fuente
  oficial, duplicados; una playlist queda además en Tu biblioteca).
- **YouTube Music de respaldo**, si Spotify falla o tarda: ytmusicapi (llega con spotDL), canciones y
  álbumes a la vez. Una canción es `watch?v={videoId}`; un álbum, su lista `OLAK5uy_…`, que ytmusicapi 1.12
  ya trae en el resultado (`playlistId`); si falta se pide con `get_album`, y el álbum que no la consiga a
  tiempo se omite. De YouTube Music no salen playlists.
- Cada fuente tiene 8 s (las dos caben en los 20 s con que espera la app). Si las dos fallan responde 502;
  si YouTube también tarda, 504; el detalle queda solo en el log. Las búsquedas se guardan 10 min (hasta
  200, por texto sin mayúsculas ni espacios de más) para que borrar y volver a escribir no consulte otra vez;
  los errores no se guardan.
- **Carátulas, igual que las de la biblioteca**: el navegador nunca le pide nada a Spotify ni a Google (la CSP
  no cambia). La búsqueda trae la carátula más grande (en Spotify la de 640 px, la misma que spotDL guarda en
  cada canción) y la app (Go) cambia cada `cover` por `/api/spotdl/cover/{clave}` (la clave es un hash de la
  URL). La primera vez la app la baja: solo por HTTPS, solo de `i.scdn.co`, `mosaic.scdn.co`,
  `image-cdn-ak`/`image-cdn-fa.spotifycdn.com` y `pickasso.spotifycdn.com` (playlists; las automáticas
  «Mix», «Radio» y «This Is» vienen de este), `lh3`/`yt3.googleusercontent.com` e `i.ytimg.com`, sin seguir
  redirecciones, hasta 512 KB y solo si el contenido es una imagen. De ahí sale la miniatura con
  `media.Thumbs` como las de la biblioteca (JPEG de 400 px con vips, el mismo cupo de procesos), se borra el
  original y se sirve igual que `music.Thumb` (con sesión, `private, max-age=86400`). Quedan como
  `{clave}_t.jpg` en `.palobox/thumbs/descargas/`, aparte de las de la biblioteca (unas 2000; las más viejas
  se borran).

### Abrir un álbum o una playlist

En «Para descargar», tocar un álbum o una playlist de Spotify (no el botón) abre `#/musica/descargar/{album|playlist}/{ID}`:
su carátula, título, artista o dueño, cuántas canciones trae, «Descargar todo» (el mismo `POST` con el enlace del álbum) y
cada canción con su propio «Descargar» (el enlace de la canción). Las canciones sueltas y lo que vino de YouTube Music no se
abren.

- El servicio (`/preview`) usa la consulta `getAlbum` o `fetchPlaylist` del reproductor web, con la misma sesión e
  identificadores guardados que la búsqueda (si falla, el identificador de esa consulta se olvida, como el de la búsqueda).
  Una sola consulta con las primeras 200 canciones; si hay más, la vista dice «Y N canciones más: se bajan con Descargar
  todo». Los pódcast de una playlist se omiten. Mismo tiempo (8 s, sin respaldo: 502 o 504) y la misma caché de 10 min,
  por enlace.
- La app marca `have` en cada canción que ya está en la biblioteca, con la regla con que «Para descargar» esconde lo que ya
  está (primer artista y título, sin mayúsculas ni tildes), y la vista la muestra «En PaloBox», sin botón. Se marca en el
  servidor porque la interfaz solo guarda álbumes y artistas en memoria, no las canciones (`music.Library.Has`, sobre la
  instantánea del índice).
- Las carátulas, del álbum y de cada canción, pasan por `/api/spotdl/cover/{clave}` como las de la búsqueda.

## Enlaces de YouTube

Se aceptan `youtube.com/watch?v=ID` (también con `music.` o `m.`), `youtu.be/ID` y
`youtube.com/playlist?list=ID`. No se aceptan Shorts, directos ni canales. Un enlace que
traiga `v=` y `list=` se toma como el video (sin `v=`, como la lista). Cualquiera se guarda
canónico (`https://www.youtube.com/watch?v=ID` o `.../playlist?list=ID`), sin parámetros de
seguimiento.

spotDL 4.6 solo entiende un enlace normal de YouTube cuando viene en pareja con uno de Spotify;
suelto, intenta buscar su texto y falla. Por eso el servicio no le pasa el enlace: yt-dlp entrega
los metadatos (`--dump-single-json`, y `--flat-playlist` para una lista) y con ellos se arma el
`.spotdl` a mano, con `download_url` puesto en el video. Al verlo, spotDL no busca nada y baja
ese mismo audio. El video, el título y el artista se limpian del ruido de YouTube («(Official
Video)», «[Lyric Video]», «(Audio)», «(4K)», los sufijos «- Topic» y «VEVO»); para un título
«Artista - Canción» se toman las dos partes, y si el canal coincide con la de después del guion
(«BELLAKEO - Peso Pluma, Anitta» en el canal de Peso Pluma) se invierten. Un «ft.» o «feat.» del
título pasa a los artistas («Despacito ft. Daddy Yankee» → «Despacito»); el nombre que trae YouTube
Music se deja tal cual, como lo nombra Spotify. Un mismo video repetido en la lista se baja una vez.
Una lista `OLAK5uy_…` es un álbum de YouTube Music: sus canciones van juntas en la carpeta del
álbum, con el artista que más se repite. Las entradas privadas o borradas de una lista se
saltan y se avisan al final. Un directo o un video que ya no existe termina el trabajo sin
reintento (es «no está disponible», no un fallo transitorio).

Solo se descarga música. YouTube clasifica cada video en una categoría: pasa el de categoría «Music»,
el que YouTube Music tiene como canción (`track`) o el de un canal «- Topic»; lo demás (una charla, un
tutorial) termina con el aviso «no es música». Un video suelto se decide con los datos que yt-dlp ya
trajo. En una lista la categoría no viene en la lista plana, así que cada video se decide al bajarlo,
con los datos que spotDL pide de todas formas antes del audio (`only_music` en `spotdl_fast.py`):
clasificar no cuesta consultas de más y de un video que no es música no se baja el audio (medido: 10
videos rechazados en 13 s). Si YouTube deja de entregar la categoría, todo pasa como antes.

Como el video lo eligió la persona, no se le exige canal oficial: por eso ese trabajo corre con
`PALOBOX_EXPLICIT=1` (ver «Primero la fuente oficial»). Una lista queda además como playlist en
Tu biblioteca, igual que una de Spotify. Para no saltar una versión distinta por error, en
YouTube el filtro de duplicados solo mira artista, título y ±3 s de duración (sin la regla del
sencillo, que ahí compara un álbum que YouTube no trae). El título se compara también sin el
invitado: un «Mía» de YouTube reconoce el «Mía (feat. Drake)» que ya bajó Spotify.

## Servicio interno

Toda petición, incluida `/health`, lleva `Authorization: Bearer <token>` (si no, 401).
`GET /jobs`, `POST` y `DELETE` además llevan `X-PaloBox-User: <usuario>` y, si es el administrador,
`X-PaloBox-Admin: 1`; la app los pone después de validar la sesión.

| Método | Ruta | Uso |
| --- | --- | --- |
| GET | `/health` | `{"ok":true,"active":N,"spotdl":"4.6.0","yt-dlp":"…","deno":"…"}`; 503 si falta spotDL |
| GET | `/jobs` | lista de trabajos |
| GET | `/search?q=` | `{"items":[...]}` de Spotify, o de YouTube Music si falla (ver «Buscar para descargar»); `cover` es la URL de origen; 400 si `q` no tiene de 2 a 100 caracteres, 502/504 si las dos fallan o tardan |
| GET | `/preview?url=` | un álbum o playlist de Spotify con sus canciones (ver «Abrir un álbum o una playlist»); `cover` es la URL de origen; 400 si no es uno de esos, 404 si ya no existe, 502/504 si Spotify falla o tarda |
| POST | `/jobs` | `{"url": ...}` → 201 job |
| POST | `/jobs/{id}/retry` | 200 job en cola; 403 ajeno, 409 si no está en `error` o sin intentos, 429 por límites |
| DELETE | `/jobs/{id}` | cancela (mata spotDL, ffmpeg e yt-dlp) y quita de la lista, o descarta un aviso |

La cola vive en `/data/.palobox/spotdl/jobs.sqlite` (WAL). Al arrancar, los trabajos
`queued`/`downloading` vuelven a la cola y spotDL salta lo ya descargado
(`--overwrite skip`). Se conservan los últimos 30 terminados (filas `error` y avisos
`finished` sin ver) y hay un timeout de 12 h.

La base agrega sola al arrancar las columnas que le falten (`attempts`, `failed`, `notice`...).

## Variables de entorno

| Variable | Defecto | Uso |
| --- | --- | --- |
| `DATA_DIR` | `/data` | raíz compartida con la app |
| `PORT` | `8801` | puerto interno |
| `THREADS` | `4` | canciones a la vez (el valor por defecto de spotDL); en compose sale de `SPOTDL_THREADS` |
| `TOKEN_FILE` | `/run/secrets/spotdl_token` | token compartido con la app; sin él no arranca |
| `MAX_ACTIVE` | `5` | trabajos en cola a la vez |
| `MAX_PER_USER` | `2` | álbumes, playlists y artistas en cola a la vez por usuario |
| `MAX_TRACKS` | `20` | canciones sueltas en cola a la vez por usuario; no cuentan en los dos topes de arriba |
| `JOB_TIMEOUT` | `43200` | segundos por trabajo |
| `SPOTDL_OFFICIAL` | `1` | `1`: una canción se baja de un canal verificado o «Artista - Topic», y solo si no existe, del video que mejor coincida; `0`: siempre de ese (como hace spotDL) |
| `SPOTDL_BIN` | `spotdl` | binario (los tests usan uno falso) |
| `YTDLP_BIN` | `yt-dlp` | binario que resuelve los enlaces de YouTube (viene con spotDL) |
| `SPOTIFY_CLIENT_ID` / `SPOTIFY_CLIENT_SECRET` | — | credenciales propias de Spotify; se pasan a spotDL por su `config.json` (0600), nunca por la línea de comandos. spotDL 4.6 no las usa salvo con su API oficial, que aquí no se activa (ver «Velocidad») |
| `SPOTDL_COOKIE_FILE` | — | `cookies.txt` de YouTube si aparecen bloqueos |
| `SPOTDL_WARM` | `1` | mantiene un spotDL ya cargado en espera (~100 MB); `0` lo apaga (ver «Velocidad») |

## Primero la fuente oficial

spotDL busca el audio oficial en YouTube Music y, si no lo encuentra, se queda con el video que mejor
coincida en título y duración; así entró un karaoke («Tono bajo», de un canal cualquiera) en lugar de la
canción. `spotdl_fast.py` revisa el canal antes de bajar: pasa si está verificado o si es un canal
«Artista - Topic».

Probado contra 30 canciones al azar de la biblioteca: 24 venían de canales verificados, 4 de canales
«Topic» y 2 (el mismo video con letra subido por un fan) no eran oficiales.

- La marca de verificado la da yt-dlp (`channel_is_verified`). Si YouTube o yt-dlp dejan de entregarla, casi
  todo pasaría por el camino de «sin fuente oficial»; con `SPOTDL_OFFICIAL=0` se apaga el filtro entero.
- **Segunda oportunidad**: si el video elegido no es oficial (o spotDL no encontró nada), se busca la canción
  en YouTube y se toma, entre los videos de un canal verificado del propio artista cuyo título la nombre, el
  de duración más parecida, sin tope de diferencia. Puede ser la versión del videoclip: «La Típica» dura 2:42
  en el álbum y 3:17 en el canal de AlcolirykoZ.
- **Sin fuente oficial**: solo si tampoco hay ninguna se baja el video que eligió spotDL, que puede ser otra
  versión o de un canal cualquiera. Queda en el registro del servicio como «sin fuente oficial: … se baja de …».
  Antes esas canciones quedaban como «no disponible».
- **Enlaces de YouTube**: cuando la persona pega el video, ese manda. El trabajo corre con
  `PALOBOX_EXPLICIT=1` y `spotdl_fast.py` no revisa el canal: se baja exactamente ese audio, sea de
  quien sea el canal.

## Velocidad

Medido en el servidor (i5-5200U por Wi-Fi), una canción suelta: de Spotify, entre 12 y 17 s (antes unos 30 s);
de un enlace de YouTube, unos 9 s. El audio es el mismo AAC de 128 kbps de siempre, sin recodificar.

| Paso (canción de Spotify) | Tiempo | Qué es |
| --- | --- | --- |
| Plan (metadatos de Spotify) | ~2 s | hasta 8 s si no hay sesión guardada (la primera de cada hora, más o menos) |
| Búsqueda en YouTube Music | 3–4 s | |
| Datos del audio (yt-dlp) | ~2,5 s | |
| Descarga | 3–4 s | unos 50 fragmentos HLS, uno tras otro |

Lo que se hace para acortarlo, todo en `spotdl_fast.py` salvo donde se indica:

- **spotDL en espera** (`server.py`, `SPOTDL_WARM`): importar spotDL y lo suyo cuesta ~3 s y cada trabajo arranca
  dos procesos (plan y descarga). El servicio mantiene uno ya cargado esperando su orden, y al usarlo deja listo
  el siguiente. Cuesta unos 100 MB de memoria en reposo; con `SPOTDL_WARM=0` se apaga.
- **Sesión de Spotify guardada** entre procesos (`cache/palobox-spotify.json` en el estado del servicio): tokens
  e identificadores de consulta, que costaban ~4 s por trabajo. Si un plan falla o llega incompleto, `server.py`
  borra el archivo y el reintento lo averigua todo de nuevo.
- **Consultas a la vez**: el álbum y el artista de la pista se piden juntos, y las hasta tres búsquedas de
  YouTube Music (ISRC, canciones, videos) salen al tiempo; spotDL las recoge en su orden y decide igual.
- **Reproducciones desde la búsqueda**: para desempatar candidatos spotDL pedía los datos completos de cada
  video (2,5–3,6 s cada uno); la búsqueda ya los trae.
- **Audio en HLS** (itag 234, `YTDLP_ARGS` en `server.py`): por HTTPS YouTube obliga a esperar ~6 s por canción.
- **Consulta corta del video**: con un solo cliente de YouTube (el que entrega el HLS), sin resolver el reto de
  JavaScript de los formatos que no se usan. Si no trae el itag 234 o falla, sigue la consulta completa de siempre.
- **Enlaces de YouTube**: los datos que `server.py` pide para planear (`yt-dlp -J`) se le pasan a spotDL
  (`PALOBOX_INFO`) y la descarga no consulta el video otra vez.
- spotDL recuerda el álbum y el artista durante el trabajo, y no hace su búsqueda de prueba en cada arranque.
- No se buscan letras (`--lyrics` sin proveedores): eran ~7 s por canción en sitios que casi siempre rechazan.

Probado y descartado: bajar los fragmentos HLS en paralelo (`-N`). Falla de forma intermitente en audios largos
(yt-dlp 2026.11.23, «No such file … .part-FragNN»).

Lo que queda a decisión de quien instala:

- **API oficial de Spotify** (credenciales propias): haría el plan casi instantáneo, pero no se usa. Desde
  2026 una app en modo desarrollo exige cuenta Premium y solo entrega las canciones de playlists propias,
  así que las playlists ajenas, el caso más común, dejarían de bajar.
- **`THREADS`** (`SPOTDL_THREADS` en `.env`): canciones a la vez. Va en 4, el valor por defecto de spotDL.
  Bajarlo le pide menos a YouTube a cambio de velocidad; es lo primero que tocar si empieza a pedir verificación.

## Desarrollo

`server.py` (HTTP, trabajador y spotDL), `store.py` (cola en SQLite), `library.py` (biblioteca en
disco y etiquetas MP3), `results.py` (salida de spotDL y reglas de resultado), `links.py` (enlaces
aceptados), `youtube.py` (metadatos de yt-dlp y plan de YouTube), `search.py` (búsqueda del
buscador) y `spotdl_fast.py` (el spotDL que se ejecuta). Cada módulo tiene su `test_*.py`.

```sh
python3 -m unittest -v        # todas las pruebas, sin red
docker build -t palobox-spotdl . # imagen propia
```

El despliegue normal lo hace `../deploy.sh`, que compila y transfiere esta imagen junto
con la de la app. Para actualizar spotDL cuando YouTube cambie, sube la versión en
`requirements.txt` y vuelve a desplegar.
