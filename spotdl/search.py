"""Búsqueda de texto para el buscador de la app: lo que aún no está en la biblioteca, para bajarlo sin pegar el enlace.

Primero en Spotify, con la misma sesión del reproductor web que spotDL (sin credenciales) y que spotdl_fast.py
guarda en palobox-spotify.json: una consulta (searchDesktop) trae artistas, canciones, álbumes y playlists. Si Spotify falla o tarda,
se busca en YouTube Music (ytmusicapi, que llega con spotDL). Cada resultado trae un enlace que links.clean_url ya
acepta, así que «Descargar» va por el mismo camino que un enlace pegado: open.spotify.com/track|album|playlist/ID, o de
YouTube el video (watch?v=) o la lista OLAK5uy_ del álbum (playlist?list=).

Un álbum o una playlist de Spotify también se abre (preview) para ver sus canciones antes de bajarlo, con la misma sesión;
un artista, para ver sus canciones populares, álbumes y sencillos y bajar lo que se quiera de eso.
"""

import concurrent.futures
import functools
import logging
import re
import threading
import time

import links

log = logging.getLogger("spotdl.busqueda")

ARTISTS = 3
SONGS = 6
ALBUMS = 4
PLAYLISTS = 4  # solo de Spotify: YouTube Music no las ofrece aquí
# s por fuente (Spotify y, si falla, YouTube Music): las dos caben en los 20 s con que espera la app. Spotify sin sesión
# guardada tardó 5,3 s (abrir sesión y averiguar la consulta); con la que dejan las descargas, mucho menos.
TIMEOUT = 8
TTL = 600  # s: la misma búsqueda (al borrar y volver a escribir) no vuelve a consultar
KEEP = 200  # búsquedas guardadas como máximo
TRACKS = 200  # canciones de un álbum o playlist abierto: una sola consulta; el resto llega con «Descargar todo»
LIST = re.compile(r"^https://open\.spotify\.com/(album|playlist|artist)/([A-Za-z0-9]+)$")  # ya pasado por links.clean_url


class Failed(Exception):
    """Mensaje para el usuario y código HTTP; el detalle queda en el log."""

    def __init__(self, code, msg):
        super().__init__(msg)
        self.code = code


def spotify(kept):
    """Devuelve buscar(q) -> respuesta cruda de searchDesktop. Se importa al usarla: las pruebas no la necesitan."""
    import spotdl_fast as fast
    from spotapi.album import PublicAlbum
    from spotapi.artist import Artist
    from spotapi.client import BaseClient
    from spotapi.playlist import PublicPlaylist
    from spotapi.public import client_pool
    from spotapi.song import Song

    # La sesión y el identificador de la consulta, como en spotdl_fast.py (__main__): compartidos entre clientes y
    # guardados en disco, así no se abre sesión ni se baja el reproductor web en cada búsqueda. Sin la caché en
    # memoria de part_hash: este proceso vive semanas y el identificador cambia cuando Spotify publica otro reproductor.
    fast.KEPT = kept
    BaseClient.part_hash = fast.stored(BaseClient.part_hash)
    token = ("access_token", "client_id", "access_token_expires_at_ms")
    BaseClient._get_auth_vars = fast.shared(BaseClient._get_auth_vars, token)
    BaseClient.get_session = fast.shared(BaseClient.get_session, ("js_pack", "server_cfg", "client_version", "device_id", *token))
    BaseClient.get_client_token = fast.shared(BaseClient.get_client_token, ("client_token",))
    fast.restore(BaseClient)

    def ask(op, run):
        # Los clientes de spotapi se reusan (como en su Public): cada uno nuevo queda registrado en atexit para siempre.
        c = client_pool.get()
        c.timeout = TIMEOUT  # curl_cffi espera 30 s por defecto
        try:
            return run(c)
        except Exception:
            # Por si Spotify cambió el identificador de la consulta: la próxima lo averigua de nuevo.
            fast.keep(lambda d: (d.get("hash") or {}).pop(op, None))
            raise
        finally:
            client_pool.put(c)

    def search(q):
        return ask("searchDesktop", lambda c: Song(client=c).query_songs(q, limit=SONGS))

    def tracks(kind, sid):
        """Respuesta cruda de getAlbum o fetchPlaylist, con las primeras TRACKS canciones, o de queryArtistOverview."""
        if kind == "artist":
            return ask("queryArtistOverview", lambda c: Artist(client=c).get_artist(sid))
        if kind == "album":
            return ask("getAlbum", lambda c: PublicAlbum(sid, client=c).get_album_info(limit=TRACKS))
        return ask("fetchPlaylist", lambda c: PublicPlaylist(sid, client=c).get_playlist_info(limit=TRACKS))

    search.tracks = tracks  # el parcheo de arriba se hace una vez: las dos consultas salen de aquí
    return search


def youtube_music():
    from ytmusicapi import YTMusic
    import requests

    s = requests.Session()
    s.request = functools.partial(s.request, timeout=TIMEOUT)  # la forma que documenta ytmusicapi; trae 30 s
    return YTMusic(requests_session=s)


def cover(thumbs):
    """La más grande (en Spotify, la de 640 px): la app saca de ella su miniatura de 400 px igual que de la carátula de
    640 que spotDL guarda en cada canción, así las de «Para descargar» quedan como las de la biblioteca."""
    thumbs = [t for t in thumbs or [] if t.get("url")]
    return max(thumbs, key=lambda t: t.get("width") or 0)["url"] if thumbs else ""


def item(kind, title, artist, album, year, duration, art, url):
    url = links.clean_url(url)
    if not url or not title:
        return None
    return {"kind": kind, "title": title, "artist": artist, "album": album or "", "year": str(year or ""),
            "duration": duration or 0, "cover": art, "url": url}


def names(d):
    return ", ".join(a["profile"]["name"] for a in (d.get("artists") or {}).get("items") or [] if (a.get("profile") or {}).get("name"))


def track_url(d):
    return f"https://open.spotify.com/track/{(d.get('uri') or '').rpartition(':')[2]}"


def spotify_url(kind, d):
    return f"https://open.spotify.com/{kind}/{(d.get('uri') or '').rpartition(':')[2]}"


def from_spotify(raw):
    found = raw["data"]["searchV2"]
    out = []
    # Primero los artistas: al buscar un nombre se espera ver al artista antes que sus canciones sueltas.
    for x in ((found.get("artists") or {}).get("items") or [])[:ARTISTS]:
        d = x.get("data") or {}
        if d.get("__typename") == "Artist":
            out.append(item("artist", (d.get("profile") or {}).get("name"), "", "", "", 0,
                            cover(((d.get("visuals") or {}).get("avatarImage") or {}).get("sources")), spotify_url("artist", d)))
    for x in found["tracksV2"]["items"][:SONGS]:
        d = (x.get("item") or {}).get("data") or {}
        alb = d.get("albumOfTrack") or {}
        if d.get("__typename") == "Track":
            out.append(item("track", d.get("name"), names(d), alb.get("name"), (alb.get("date") or {}).get("year"),
                            ((d.get("duration") or {}).get("totalMilliseconds") or 0) // 1000, cover((alb.get("coverArt") or {}).get("sources")),
                            track_url(d)))
    for x in found["albumsV2"]["items"][:ALBUMS]:
        d = x.get("data") or {}
        if d.get("__typename") == "Album":
            out.append(item("album", d.get("name"), names(d), d.get("name"), (d.get("date") or {}).get("year"), 0,
                            cover((d.get("coverArt") or {}).get("sources")), f"https://open.spotify.com/album/{(d.get('uri') or '').rpartition(':')[2]}"))
    for x in ((found.get("playlists") or {}).get("items") or [])[:PLAYLISTS]:
        d = x.get("data") or {}
        if d.get("__typename") == "Playlist":  # el «artista» es su dueño: «Spotify» o quien la armó
            images = (d.get("images") or {}).get("items") or [{}]
            out.append(item("playlist", d.get("name"), ((d.get("ownerV2") or {}).get("data") or {}).get("name") or "", "", "", 0,
                            cover(images[0].get("sources")), f"https://open.spotify.com/playlist/{(d.get('uri') or '').rpartition(':')[2]}"))
    return [x for x in out if x]


def from_album(raw, url):
    d = raw["data"]["albumUnion"]
    if d.get("__typename") != "Album":
        raise Failed(404, "Este álbum ya no está disponible.")
    art = cover((d.get("coverArt") or {}).get("sources"))
    songs = [item("track", (x.get("track") or {}).get("name"), names(x.get("track") or {}), d.get("name"), "",
                  (((x.get("track") or {}).get("duration") or {}).get("totalMilliseconds") or 0) // 1000, art, track_url(x.get("track") or {}))
             for x in d["tracksV2"]["items"][:TRACKS]]
    return {"kind": "album", "title": d.get("name") or "", "artist": names(d), "year": ((d.get("date") or {}).get("isoString") or "")[:4],
            "cover": art, "url": url, "total": d["tracksV2"].get("totalCount") or 0, "tracks": [x for x in songs if x]}


def from_playlist(raw, url):
    d = raw["data"]["playlistV2"]
    if d.get("__typename") != "Playlist":
        raise Failed(404, "Esta playlist ya no está disponible.")
    songs = []
    for x in d["content"]["items"][:TRACKS]:
        t = (x.get("itemV2") or {}).get("data") or {}
        if t.get("__typename") == "Track":  # los pódcast y archivos locales de la lista no se bajan
            alb = t.get("albumOfTrack") or {}
            songs.append(item("track", t.get("name"), names(t), alb.get("name"), "", ((t.get("trackDuration") or {}).get("totalMilliseconds") or 0) // 1000,
                              cover((alb.get("coverArt") or {}).get("sources")), track_url(t)))
    images = (d.get("images") or {}).get("items") or [{}]
    return {"kind": "playlist", "title": d.get("name") or "", "artist": ((d.get("ownerV2") or {}).get("data") or {}).get("name") or "", "year": "",
            "cover": cover(images[0].get("sources")), "url": url, "total": d["content"].get("totalCount") or 0, "tracks": [x for x in songs if x]}


def from_artist(raw, url):
    """Un artista: sus canciones populares (tracks, como en un álbum o playlist), sus álbumes y sus sencillos y EP."""
    d = raw["data"]["artistUnion"]
    if d.get("__typename") != "Artist":
        raise Failed(404, "Este artista ya no está disponible.")
    name = (d.get("profile") or {}).get("name") or ""
    disc = d.get("discography") or {}
    songs = []
    for x in ((disc.get("topTracks") or {}).get("items") or []):
        t = x.get("track") or {}
        alb = t.get("albumOfTrack") or {}
        # Aquí las carátulas no traen el ancho: la última es la de 640 px.
        art = ([s for s in (alb.get("coverArt") or {}).get("sources") or [] if s.get("url")] or [{"url": ""}])[-1]["url"]
        songs.append(item("track", t.get("name"), names(t), "", "", ((t.get("duration") or {}).get("totalMilliseconds") or 0) // 1000, art, track_url(t)))
    songs = [x for x in songs if x]

    def releases(key):
        out = []
        for x in ((disc.get(key) or {}).get("items") or []):
            for r in ((x.get("releases") or {}).get("items") or []):
                out.append(item("album", r.get("name"), name, r.get("name"), (r.get("date") or {}).get("year"), 0,
                                cover((r.get("coverArt") or {}).get("sources")), spotify_url("album", r)))
        return [x for x in out if x]

    return {"kind": "artist", "title": name, "artist": "", "year": "", "url": url,
            "cover": cover(((d.get("visuals") or {}).get("avatarImage") or {}).get("sources")),
            "total": len(songs), "tracks": songs, "albums": releases("albums"), "singles": releases("singles")}


def artists(r):
    return ", ".join(a["name"] for a in r.get("artists") or [] if a.get("name"))


def song(r):
    return item("track", r.get("title"), artists(r), (r.get("album") or {}).get("name"), r.get("year"), r.get("duration_seconds"),
                cover(r.get("thumbnails")), f"https://www.youtube.com/watch?v={r.get('videoId') or ''}")


def album(r, playlist):
    return item("album", r.get("title"), artists(r), r.get("title"), r.get("year"), 0, cover(r.get("thumbnails")),
                f"https://www.youtube.com/playlist?list={playlist or ''}")


class Search:
    def __init__(self, spotify=None, youtube=None, kept=""):
        self._spotify, self._youtube, self.kept = spotify, youtube, kept
        self.lock = threading.Lock()
        self.cache = {}  # texto normalizado -> (cuándo, resultados); en orden de llegada
        self.lists = {}  # enlace de un álbum o playlist abierto -> (cuándo, sus canciones); igual que cache
        # Pocos hilos y compartidos: una consulta colgada no puede multiplicar hilos con cada letra escrita.
        self.pool = concurrent.futures.ThreadPoolExecutor(6, thread_name_prefix="busqueda")

    def client(self, name):
        with self.lock:
            if name == "spotify" and self._spotify is None:
                self._spotify = spotify(self.kept)
            if name == "youtube" and self._youtube is None:
                self._youtube = youtube_music()
            return self._spotify if name == "spotify" else self._youtube

    def __call__(self, q):
        key = " ".join(q.lower().split())
        return self.cached(self.cache, key, lambda: self.fetch(key))

    def cached(self, cache, key, get):
        with self.lock:
            hit = cache.get(key)
        if hit and time.monotonic() - hit[0] < TTL:
            return hit[1]
        out = get()  # un error no se guarda
        with self.lock:
            cache.pop(key, None)
            cache[key] = (time.monotonic(), out)
            while len(cache) > KEEP:
                cache.pop(next(iter(cache)))
        return out

    def preview(self, url):
        """Un álbum, playlist o artista de Spotify con sus canciones, para verlo antes de bajarlo. Sin respaldo: los de
        YouTube Music no se abren."""
        url = links.clean_url(url)
        m = LIST.match(url or "")
        if not m:
            raise Failed(400, "Solo se pueden abrir álbumes, playlists y artistas de Spotify.")
        parse = {"album": from_album, "playlist": from_playlist, "artist": from_artist}[m[1]]
        return self.cached(self.lists, url, lambda: self.fetch_list(m[1], m[2], url, parse))

    def fetch_list(self, kind, sid, url, parse):
        job = self.pool.submit(lambda: parse(self.client("spotify").tracks(kind, sid), url))
        try:
            return job.result(timeout=TIMEOUT)
        except concurrent.futures.TimeoutError:
            log.warning("abrir %s: Spotify tardó más de %d s", url, TIMEOUT)
            raise Failed(504, "Está tardando en abrir. Intenta de nuevo en un momento.")
        except Failed:
            raise
        except Exception:
            log.exception("abrir %s: falló Spotify", url)
            raise Failed(502, "No se pudo abrir. Intenta de nuevo en un momento.")

    def fetch(self, q):
        try:
            job = self.pool.submit(lambda: from_spotify(self.client("spotify")(q)))
            return job.result(timeout=TIMEOUT)
        except concurrent.futures.TimeoutError:
            log.warning("búsqueda %r: Spotify tardó más de %d s; se busca en YouTube Music", q, TIMEOUT)
        except Exception:
            log.exception("búsqueda %r: falló Spotify; se busca en YouTube Music", q)
        return self.youtube(q)

    def youtube(self, q):
        try:
            yt = self.client("youtube")
        except Exception:
            log.exception("no se pudo preparar YouTube Music")
            raise Failed(502, "No se pudo buscar música para descargar. Intenta de nuevo en un momento.")
        deadline = time.monotonic() + TIMEOUT
        songs = self.pool.submit(yt.search, q, filter="songs", limit=SONGS)
        albums = self.pool.submit(yt.search, q, filter="albums", limit=ALBUMS)
        done, _ = concurrent.futures.wait([songs, albums], timeout=TIMEOUT)
        if len(done) < 2:
            log.warning("búsqueda %r: YouTube Music tardó más de %d s", q, TIMEOUT)
            raise Failed(504, "La búsqueda está tardando. Intenta de nuevo en un momento.")
        try:
            songs, albums = songs.result()[:SONGS], albums.result()[:ALBUMS]
        except Exception:
            log.exception("búsqueda %r: falló YouTube Music", q)
            raise Failed(502, "No se pudo buscar música para descargar. Intenta de nuevo en un momento.")
        # La búsqueda ya trae la lista del álbum (playlistId); si falta, la da get_album. Un álbum que no la
        # consiga a tiempo se omite: es un extra, las canciones ya están.
        lists = {i: self.pool.submit(yt.get_album, r["browseId"])
                 for i, r in enumerate(albums) if not r.get("playlistId") and r.get("browseId")}
        concurrent.futures.wait(lists.values(), timeout=max(0, deadline - time.monotonic()))
        out = [song(r) for r in songs]
        for i, r in enumerate(albums):
            playlist = r.get("playlistId")
            if i in lists and lists[i].done() and not lists[i].exception():
                playlist = (lists[i].result() or {}).get("audioPlaylistId")
            out.append(album(r, playlist))
        return [x for x in out if x]
