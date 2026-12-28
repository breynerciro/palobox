# PaloBox

Tu propio servicio de streaming de música en un solo binario: la biblioteca vive en tu servidor y se
escucha desde una interfaz web que se instala en el celular como app (PWA).

- **Música**: biblioteca compartida con álbumes, artistas, búsqueda, favoritos, listas y cola
  de reproducción.
- **Playlists públicas**: las playlists nacen públicas: las demás cuentas las encuentran en
  Buscar y en Inicio, las oyen y las guardan en Tu biblioteca; solo su dueño las cambia o las vuelve privadas.
  Pueden ser colaborativas (las demás cuentas les agregan, quitan y ordenan canciones), llevar descripción y
  carátula propia, y se organizan en carpetas o se fijan arriba en Tu biblioteca (mantener presionado).
- **Letras**: desde el menú de la canción que suena. Se piden una sola vez a [LRCLIB](https://lrclib.net) (le llegan
  el título y el artista) y quedan en el servidor; si vienen sincronizadas, avanzan con la canción. Necesitan conexión.
- **Hechos para ti**: un mix por cada género que más oyes, uno con lo que no has oído y el resumen del año.
- **Dispositivos y jam**: eliges en cuál de tus dispositivos suena y lo controlas desde otro, o abres
  un jam para que otras personas escuchen lo mismo a la vez y manejen la cola contigo.
- **Sin conexión** (todas las cuentas): descargas álbumes, playlists o canciones al celular y la app abre
  y reproduce sin servidor, con las mismas pantallas armadas solo con lo descargado. Administración vuelve
  con la red. Jam, elegir dispositivo, traer música nueva y los cambios (me gusta, playlists) necesitan conexión.
- **App de Android** (celular y televisor): la misma interfaz, con controles en la pantalla de bloqueo y en la TV.
- **Módulo de importar** (opcional): conecta un servicio propio que traiga música a la biblioteca. Ver
  [Módulo de importar](#módulo-de-importar).

Backend en Go con SQLite, interfaz en JavaScript sin frameworks ni paso de compilación.

## Cómo está hecho

| Carpeta | Qué hace |
| --- | --- |
| `main.go` | rutas, archivos de la interfaz incrustados y protección CSRF |
| `internal/music` | índice de la biblioteca, búsqueda, playlists, mixes, letras y sugerencias |
| `internal/jam` | escucha compartida y control entre dispositivos, en tiempo real |
| `internal/auth`, `internal/admin` | cuentas, sesiones, invitaciones y panel de administración |
| `internal/imports`, `internal/module` | cliente del módulo de importar |
| `internal/media`, `internal/store` | carátulas con vips y ffmpeg; esquema de SQLite |
| `web/` | la PWA, con modo sin conexión por service worker |
| `android/` | la app de Android |
| `webtest/` | pruebas de la interfaz, punta a punta y de carga |

## Instalación

Necesitas un servidor Linux con Docker y Docker Compose.

```sh
git clone https://github.com/breynerciro/palobox.git && cd palobox

# 1. Carpeta de datos, a nombre del usuario 1000 (el que usan los contenedores).
sudo mkdir -p /srv/palobox/media/musica
sudo chown -R 1000:1000 /srv/palobox

# 2. Secretos. Vacíos = función apagada: importar música, Gemini y avisos a la app de Android.
mkdir -p secrets && chmod 700 secrets
touch secrets/imports.token secrets/gemini.key secrets/push.json

# 3. Configuración (opcional): administrador, carpeta de datos y zona horaria.
cp .env.example .env

# 4. Arrancar y crear el primer usuario (contraseña de 8 caracteres o más).
docker compose up -d --build
docker compose run --rm palobox adduser admin 'una-clave-larga'
```

La app queda en `http://127.0.0.1:8080`. El mismo comando `adduser` crea más usuarios o le
cambia la contraseña a uno que ya existe.

Desde el panel de administración también se crean usuarios: la app genera un enlace de un solo uso para que
cada persona defina su propia contraseña (sirve igual para una contraseña olvidada). Todas las cuentas son iguales:
escuchan y arman playlists; solo el administrador ve el panel.

### Acceso desde otros dispositivos

El puerto solo se publica en `127.0.0.1`: la idea es ponerle HTTPS por delante, por ejemplo
con `tailscale serve 8080` o un proxy inverso (Caddy, nginx). Si solo la quieres en tu red
local, cambia `ports` en `compose.yml` a `"8080:8080"`.

Para compartirla con gente que no está en tu tailnet, `compose.yml` trae Cloudflare Tunnel (apagado por defecto):

1. Pasa el dominio a Cloudflare (cambia sus nameservers a los que te da Cloudflare).
2. En Cloudflare Zero Trust → Networks → Tunnels, crea un túnel tipo `cloudflared` y copia su token.
   En *Public Hostname* pon tu dominio con servicio `http://palobox:8080`.
3. En el servidor guarda el token, legible para el contenedor (que no corre como root):
   `(umask 022; echo 'TOKEN' > /srv/apps/palobox/secrets/cloudflared.token)`
4. Agrega `COMPOSE_PROFILES=tunnel` al `.env` y vuelve a desplegar.

### Módulo de importar

PaloBox puede pedirle música a un servicio aparte, que corre en su propio contenedor. La app autentica al usuario y
reenvía la petición con un token compartido; el servicio decide qué enlaces acepta, maneja su cola y escribe los
archivos en `media/musica`. Sin `IMPORTS_URL` la sección no aparece.

1. Pon el mismo token en los dos lados: `openssl rand -hex 32 > secrets/imports.token` (`./deploy.sh` lo crea solo).
2. Conecta el servicio a la red `palobox_importar`.
3. En `.env`: `IMPORTS_URL=http://nombre-del-servicio:puerto` y, para ver carátulas, `IMPORTS_COVER_HOSTS`.

Lo que debe responder (toda petición trae `Authorization: Bearer <token>` y `X-PaloBox-User`):

| Ruta | Respuesta |
| --- | --- |
| `GET /health` | `{"ok": true, "version": "…", "active": 0}` |
| `GET /jobs` · `POST /jobs` `{"url"}` · `DELETE /jobs/{id}` · `POST /jobs/{id}/retry` | la cola (campos en `Job`, `internal/imports/imports.go`) |
| `GET /search?q=` | `{"items": [{"kind", "title", "artist", "cover", "url", "open"}]}` |
| `GET /preview?url=` | un álbum, playlist o artista con sus canciones (`tracks`) |

Usa solo fuentes de las que tengas derecho a guardar música.

### Géneros y playlists por descripción

Con una llave de la API de Gemini (gratis en [aistudio.google.com](https://aistudio.google.com)) en `secrets/gemini.key`:

- **Sugerencias por género.** Cuando la cola se acaba siguen canciones del mismo género y luego de la misma
  familia. El género va por artista: `internal/music/genres.json` trae los clasificados a mano, Gemini clasifica
  una sola vez a cada artista nuevo.
- **Playlists por descripción.** «Merengue de los 90 para una fiesta»: lo que se entiende por palabras (género,
  década, artista) se resuelve sin Gemini; el resto lo traduce y lo escoge Gemini. Cinco al día por cuenta.

A Gemini solo le llegan nombres de artistas, álbumes y canciones, y la descripción que escribe el usuario; en el
plan gratuito Google puede usarlos para mejorar sus modelos. Sin la llave (archivo vacío) las sugerencias siguen
funcionando con los géneros ya conocidos y lo demás se oculta.

## Configuración

Variables de `.env`, todas opcionales:

| Variable | Defecto | Uso |
| --- | --- | --- |
| `ADMIN` | `admin` | usuario que ve el panel de administrador |
| `DATA_PATH` | `/srv/palobox` | carpeta del servidor donde viven los datos |
| `TZ` | `America/Bogota` | zona horaria |
| `MUSIC_MAX` | `15000` | tope de canciones: al llegar, solo el administrador descarga más (`0` = sin tope) |
| `GEMINI_PER_DAY` | `300` | solicitudes a Gemini al día entre todas las cuentas (`0` = sin tope) |
| `IMPORTS_URL` | — | dirección del módulo de importar |
| `IMPORTS_COVER_HOSTS` | — | sitios de donde se pueden bajar sus carátulas, separados por comas |
| `DEPLOY_HOST` | — | `usuario@servidor` para `./deploy.sh` |

Dentro de la carpeta de datos:

```
media/musica/       biblioteca de música, compartida
.palobox/           base de datos, miniaturas y temporales
```

Puedes copiar música directamente a `media/musica/`; la app la indexa sola.

## Desarrollo

```sh
go test ./...                              # app (algunas pruebas usan ffmpeg y vips)
node --test webtest/*.test.mjs             # interfaz, sin navegador
./e2e.sh                                   # punta a punta en el servidor, sobre una copia temporal: antes de desplegar
CARGA=1 ./e2e.sh                           # además, carga con 55/110/220 usuarios: p95, p99 y consumo
```

`./deploy.sh usuario@servidor` compila la imagen en tu equipo y la envía por SSH, para
que el servidor no tenga que guardar el código ni compilar.

## Licencia

[MIT](LICENSE)
