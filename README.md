# PaloBox

Tu propio servicio de streaming de música en un solo binario: la biblioteca vive en tu servidor y se
escucha desde una interfaz web que se instala en el celular como app (PWA).

- **Música**: biblioteca compartida con álbumes, artistas, búsqueda, favoritos, listas y cola
  de reproducción.
- **Playlists públicas**: como en Spotify, las playlists nacen públicas: las demás cuentas las encuentran en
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
  con la red. Jam, elegir dispositivo, descargar música (enlaces de Spotify o YouTube) y los cambios (me gusta, playlists) necesitan conexión.
- **Descargas de música** (opcional): pegas un enlace de Spotify o de YouTube, o en Buscar eliges lo que
  aparece en «Para descargar» (se busca en Spotify, que recibe lo que escribes; un álbum o una playlist se
  abre para ver sus canciones y bajarlo entero o canción por canción), y un servicio aparte lo
  baja (con [spotDL](https://github.com/spotDL/spotify-downloader) y yt-dlp). Ver [`spotdl/README.md`](spotdl/README.md).

Backend en Go con SQLite, interfaz en JavaScript sin frameworks ni paso de compilación.

## Instalación

Necesitas un servidor Linux con Docker y Docker Compose.

```sh
git clone https://github.com/breynerciro/palobox.git && cd palobox

# 1. Carpeta de datos, a nombre del usuario 1000 (el que usan los contenedores).
sudo mkdir -p /srv/palobox/media/musica /srv/palobox/.palobox/spotdl
sudo chown -R 1000:1000 /srv/palobox

# 2. Token compartido entre la app y el servicio de descargas.
mkdir -p secrets && chmod 700 secrets
openssl rand -hex 32 > secrets/spotdl.token
touch secrets/gemini.key   # vacío = sin Gemini; ver «Géneros y playlists por descripción»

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
escuchan, arman playlists y piden descargas; solo el administrador ve el panel.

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

### Sin descargas de música

```sh
docker compose up -d --build palobox
```

Y quita `SPOTDL_URL` de `compose.yml`: la sección desaparece de la interfaz.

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
cd spotdl && python3 -m unittest           # servicio de descargas, sin red
./e2e.sh                                   # punta a punta en el servidor, sobre una copia temporal: antes de desplegar
CARGA=1 ./e2e.sh                           # además, carga con 55/110/220 usuarios: p95, p99 y consumo
```

`./deploy.sh usuario@servidor` compila las imágenes en tu equipo y las envía por SSH, para
que el servidor no tenga que guardar el código ni compilar.

## Aviso

El módulo de descargas es para uso personal. Lo que bajes con él y el cumplimiento de los
términos de Spotify y YouTube y de las leyes de derechos de autor de tu país corren por tu
cuenta.

## Licencia

[MIT](LICENSE)
