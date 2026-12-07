#!/usr/bin/env python3
"""spotDL con caché de álbumes y artistas, y solo con audio de fuentes oficiales.

spotDL 4.6 lee los metadatos con SpotipyFree (el reproductor web de Spotify, sin credenciales) y
cada consulta tarda varios segundos. Por canción hace tres: la pista, su álbum y su artista, sin
recordar nada, así que un álbum de 10 canciones pide diez veces el mismo álbum y el mismo artista.
Aquí esas dos consultas se recuerdan mientras dura el proceso: menos espera y menos peticiones a
Spotify.

spotDL busca cada canción en YouTube Music y, si no encuentra el audio oficial, se queda con el video
que mejor coincida en título y duración: así entran karaokes y versiones de cualquier canal. Aquí
se prefiere la fuente oficial: un canal verificado o un canal «Artista - Topic» (el audio oficial que
publica YouTube Music). Si el video elegido no lo es (o no hubo resultado), hay una segunda oportunidad:
se busca la canción en YouTube y se toma, entre los videos de un canal verificado del propio artista cuyo
título la nombre, el de duración más parecida, sin tope de diferencia (puede ser la versión del videoclip).
Solo si tampoco hay se baja lo que eligió spotDL, y queda anotado en el registro como «sin fuente oficial».
Se apaga con SPOTDL_OFFICIAL=0 (siempre lo que elija spotDL), y PALOBOX_EXPLICIT=1 lo apaga para un
trabajo concreto: cuando la persona pegó el enlace de YouTube, ese video manda aunque su canal no sea oficial.

Lo demás es spotDL tal cual.
"""
import copy
import dataclasses
import json
import os
import re
import sys
import tempfile
import threading
import time

from library import norm  # la misma comparación que el filtro del servicio; no arrastra dependencias


def cached(fn):
    """Recuerda fn(self, clave); con más argumentos (paginación, mercado) no se mete."""
    memo, locks, guard = {}, {}, threading.Lock()

    def wrap(self, key, *args, **kwargs):
        if args or kwargs:
            return fn(self, key, *args, **kwargs)
        with guard:
            lock = locks.setdefault(key, threading.Lock())
        with lock:  # dos hilos que piden lo mismo: el segundo espera la respuesta del primero
            if key not in memo:
                memo[key] = fn(self, key)
            return copy.deepcopy(memo[key])  # quien la recibe puede modificarla sin dañar la guardada

    return wrap


def shared(fn, names):
    """Envuelve un método de spotapi.BaseClient que averigua algo (la sesión, un token): al terminar deja esos
    valores también en la clase. Cada consulta a Spotify crea un cliente nuevo, y así nace con lo que ya averiguó
    el anterior en vez de volver a abrir sesión. El propio cliente renueva lo que vence o lo que Spotify rechaza."""

    def wrap(self, *args, **kwargs):
        out = fn(self, *args, **kwargs)
        for name in names:
            setattr(type(self), name, getattr(self, name))
        remember(type(self))
        return out

    return wrap


# Lo que se averigua de Spotify y sirve por horas, guardado entre procesos (cada trabajo arranca dos): la sesión
# (tokens) y el identificador de cada consulta, que spotapi saca del JavaScript del reproductor web. Averiguarlo
# costaba unos 4 s por trabajo. server.py borra el archivo si un plan falla, por si Spotify cambió algo.
KEPT = os.path.join(os.environ.get("XDG_CACHE_HOME") or tempfile.gettempdir(), "palobox-spotify.json")
SESSION = ("access_token", "client_id", "access_token_expires_at_ms", "js_pack", "server_cfg", "client_version", "device_id", "client_token")


def kept(path=None):
    try:
        with open(path or KEPT, encoding="utf-8") as f:
            data = json.load(f)
        return data if isinstance(data, dict) else {}
    except (OSError, ValueError):
        return {}


def keep(change, path=None):
    """Aplica change(data) a lo guardado y lo escribe de una (otro proceso puede estar leyendo)."""
    path = path or KEPT
    data = kept(path)
    change(data)
    try:
        tmp = f"{path}.{os.getpid()}"
        with open(tmp, "w", encoding="utf-8") as f:
            json.dump(data, f)
        os.replace(tmp, path)
    except (OSError, TypeError, ValueError):
        pass  # sin disco o con algo que no es JSON: se averigua de nuevo la próxima vez


def stored(fn, ttl=12 * 3600, path=None):
    """Envuelve BaseClient.part_hash(nombre de la consulta): lo guarda en disco unas horas."""

    def wrap(self, name):
        hit = (kept(path).get("hash") or {}).get(name)
        if hit and time.time() - hit[1] < ttl:
            return hit[0]
        value = fn(self, name)
        keep(lambda d: d.setdefault("hash", {}).__setitem__(name, [value, time.time()]), path)
        return value

    return wrap


def restore(cls, path=None, now=None):
    """Deja en la clase la sesión guardada, si su token todavía vale un rato. Dice si lo hizo."""
    session = kept(path).get("session") or {}
    left = float(session.get("access_token_expires_at_ms") or 0) / 1000 - (now or time.time())
    if left < 120 or any(name not in session for name in SESSION):
        return False
    for name in SESSION:
        setattr(cls, name, session[name])
    return True


def remember(cls, path=None):
    """Guarda la sesión que quedó en la clase, cuando ya está completa (shared la va llenando por partes)."""
    session = {name: getattr(cls, name, None) for name in SESSION}
    if all(isinstance(v, (str, int, float, dict)) and v for v in session.values()):
        keep(lambda d: d.__setitem__("session", session), path)


def ahead(track):
    """Envuelve Spotify.track: apenas llega la pista, su artista y su álbum se piden a la vez por detrás. spotDL
    los pide después uno tras otro; con la caché de cached espera las respuestas que ya vienen en camino."""

    def wrap(self, *args, **kwargs):
        meta = track(self, *args, **kwargs)
        try:
            jobs = [(self.artist, meta["artists"][0]["id"]), (self.album, meta["album"]["id"])]
        except (KeyError, IndexError, TypeError):
            return meta

        def quiet(fn, key):
            try:
                fn(key)
            except Exception:  # pylint: disable=broad-except
                pass  # spotDL lo pedirá él mismo y manejará el error

        for fn, key in jobs:
            threading.Thread(target=quiet, args=(fn, key), daemon=True).start()
        return meta

    return wrap


# Reproducciones de cada resultado de YouTube Music, por id de video. La búsqueda ya las trae («3.7B», «298K») pero
# spotDL no las lee: para desempatar entre candidatos pedía los datos completos de cada uno, uno tras otro (medido:
# 5 consultas de 2,5 a 3,6 s en «Blinding Lights»). Con ellas a la mano no consulta ninguno.
VIEWS = {}


def plays(text):
    """Reproducciones como número. spotDL consulta YouTube Music en alemán: «3,7 Mrd.», «165 Mio.», «12.321
    Wiedergaben»; en inglés serían «3.7B», «298K». Lo que no se entienda, 0 (spotDL consultará el video como antes)."""
    m = re.match(r"\s*([\d.,]+)\s*([A-Za-z]*)", str(text or "").replace("\xa0", " "))
    if not m:
        return 0
    number, unit = m.group(1), m.group(2).lower()
    scale = {"k": 1e3, "m": 1e6, "b": 1e9, "tsd": 1e3, "mio": 1e6, "mrd": 1e9}.get(unit, 1)
    # en inglés el punto es decimal («3.7B»); en alemán separa miles («12.321») y la coma es el decimal («3,7»)
    number = number.replace(",", "") if unit in ("k", "m", "b") else number.replace(".", "").replace(",", ".")
    try:
        return int(float(number) * scale)
    except ValueError:
        return 0


def note_views(search):
    """Envuelve YTMusic.search: anota las reproducciones de cada resultado."""

    def wrap(self, *args, **kwargs):
        out = search(self, *args, **kwargs)
        for r in out or []:
            if isinstance(r, dict) and r.get("videoId"):
                VIEWS[r["videoId"]] = plays(r.get("views"))
        return out

    return wrap


def with_views(get_results):
    """Envuelve YouTubeMusic.get_results: cada resultado sale con sus reproducciones."""

    def wrap(self, *args, **kwargs):
        return [
            dataclasses.replace(r, views=VIEWS[r.result_id]) if not r.views and VIEWS.get(r.result_id) else r
            for r in get_results(self, *args, **kwargs)
        ]

    return wrap


# Búsquedas de YouTube Music que ya van en camino: (texto, opciones) → resultado pendiente. spotDL hace hasta tres
# por canción, una tras otra (por ISRC, entre canciones y entre videos; medido: de 2 a 4 s). Se lanzan a la vez
# y spotDL las recoge en su orden de siempre: decide igual, sin esperar cada una.
AHEAD = {}


def asked(term, options):
    return term, tuple(sorted(options.items()))


def queries(provider, song):
    """Las búsquedas que AudioProvider.search hará para la canción, con los mismos textos y opciones."""
    from spotdl.utils.formatter import create_song_title

    if provider.search_query:  # búsqueda a la medida: no se adivina
        return []
    title = create_song_title(song.name, song.artists).lower()
    isrc = [(song.isrc, {})] if song.isrc and provider.SUPPORTS_ISRC else []
    return isrc + [(title, options) for options in provider.GET_RESULTS_OPTS]


def together(find, raw, plan=queries):
    """Envuelve AudioProvider.search(canción): lanza sus búsquedas a la vez. raw es YTMusic.search sin collected."""

    def wrap(self, song, *args, **kwargs):
        mine = []
        try:
            for term, options in plan(self, song):
                key = asked(term, options)
                if key not in AHEAD:
                    box = AHEAD[key] = {"done": threading.Event()}
                    mine.append(key)

                    def run(box=box, term=term, options=options):
                        try:
                            box["out"] = raw(self.client, term, **options)
                        except Exception as error:  # pylint: disable=broad-except
                            box["error"] = error  # le sale a spotDL cuando la recoja, como si la hubiera hecho él
                        box["done"].set()

                    threading.Thread(target=run, daemon=True).start()
        except Exception:  # pylint: disable=broad-except
            pass  # si no se pudo adelantar, spotDL busca como siempre
        try:
            return find(self, song, *args, **kwargs)
        finally:
            for key in mine:
                AHEAD.pop(key, None)  # las que spotDL no necesitó

    return wrap


def collected(search):
    """Envuelve YTMusic.search: si esa búsqueda ya va en camino, espera su resultado en vez de repetirla."""

    def wrap(self, term, **options):
        box = AHEAD.pop(asked(term, options), None)
        if not box:
            return search(self, term, **options)
        box["done"].wait()
        if "error" in box:
            raise box["error"]
        return box["out"]

    return wrap


def official(data):
    """El video es del artista: canal verificado, o canal «Artista - Topic» de YouTube Music."""
    return data.get("channel_is_verified") is True or str(data.get("channel") or "").endswith(" - Topic")


def keep_official(env=None):
    """¿Se exige canal oficial? No para un enlace de YouTube elegido por la persona (PALOBOX_EXPLICIT=1)."""
    env = os.environ if env is None else env
    return env.get("SPOTDL_OFFICIAL", "1") != "0" and env.get("PALOBOX_EXPLICIT") != "1"


# Sin fuente oficial se acepta lo que spotDL habría elegido. relaxed apaga el rechazo en este hilo mientras se
# repite su búsqueda; allowed son los videos que quedaron aceptados así, para que la descarga no los rechace.
relaxed = threading.local()
allowed, allowed_guard = set(), threading.Lock()


def only_official(fn, error):
    """Envuelve AudioProvider.get_download_metadata: los datos del video llegan antes de bajar el audio.
    Los datos sin descarga se recuerdan por URL: la segunda oportunidad ya los pidió para decidir, y la
    descarga los reutiliza en vez de volver a consultar el video. Cada uno pesa cientos de KB: la descarga
    se lo lleva y solo se guardan los últimos, o una playlist larga llenaba la memoria."""
    memo, guard = {}, threading.Lock()

    def wrap(self, url, download=False):
        with guard:
            known = memo.pop(url, None) if download else memo.get(url)
        data = None if download else known
        if download and known is not None:
            # El video ya se consultó para decidir si era el oficial: se baja con esos mismos datos. Pedírselo
            # otra vez a YouTube era resolver de nuevo su protección (un proceso de deno, más de un segundo de
            # procesador por canción). Si con ellos no baja (enlace vencido), sigue el camino de siempre.
            try:
                data = self.audio_handler.process_ie_result(copy.deepcopy(known), download=True)
            except Exception:  # pylint: disable=broad-except
                data = None
        if data is None:
            data = fn(self, url, download)
            if not download:
                with guard:
                    memo[url] = data
                    if len(memo) > 32:
                        del memo[next(iter(memo))]  # la más vieja
        with allowed_guard:
            ok = url in allowed
        if not ok and not getattr(relaxed, "on", False) and not official(data):
            raise error(f"Unofficial source: {data.get('channel')} - {url}")
        return data

    return wrap


def lean(handler):
    """Un yt-dlp como el de spotDL pero que consulta el video con un solo cliente de YouTube, el que entrega el
    audio en HLS (itag 234), y solo acepta ese formato."""
    from yt_dlp import YoutubeDL

    args = {**(handler.params.get("extractor_args") or {}), "youtube": {"player_client": ["visionos"]}}
    return YoutubeDL({**handler.params, "format": "234", "extractor_args": args})


def quick(fn, make=lean):
    """Envuelve AudioProvider.get_download_metadata. Por defecto yt-dlp consulta el video con varios clientes y
    resuelve un reto de JavaScript para formatos que aquí no se usan (medido en el servidor: 5,3 s; con un solo
    cliente, la mitad, y el mismo archivo byte a byte). Si así no sale (sin ese formato, video restringido,
    YouTube cambió algo), sigue el camino de siempre: nunca se baja un audio peor por ir rápido."""

    def wrap(self, url, download=False):
        try:
            if not hasattr(self, "lean_handler"):
                self.lean_handler = make(self.audio_handler)
            data = self.lean_handler.extract_info(url, download=False)
            if data and download:  # baja el yt-dlp de spotDL, que es el que avisa el progreso
                data = self.audio_handler.process_ie_result(data, download=True)
            if data:
                return data
        except Exception:  # pylint: disable=broad-except
            pass
        return fn(self, url, download)

    return wrap


def remuxed(fn, temp):
    """Envuelve AudioProvider.get_download_metadata. El audio se pide en HLS (server.py, YTDLP_ARGS) y yt-dlp lo
    deja ya como M4A, pero los datos que devuelve siguen diciendo «mp4»: spotDL buscaría ese archivo para
    convertirlo y no lo hallaría. Si el M4A está, se le dice la extensión real y spotDL solo lo mueve."""

    def wrap(self, url, download=False):
        data = fn(self, url, download)
        if download and data and data.get("ext") != "m4a" and os.path.exists(os.path.join(temp(), f"{data.get('id')}.m4a")):
            data = {**data, "ext": "m4a"}
        return data

    return wrap


def preloaded(path):
    """url → datos del video que el servicio ya pidió para planear (server.py los deja en PALOBOX_INFO): con ellos
    la descarga no vuelve a consultar el video, que era repetir unos 3 s de trabajo por canción."""
    try:
        with open(path, encoding="utf-8") as f:
            info = json.load(f)
        return {f"https://www.youtube.com/watch?v={info['id']}": info}
    except (OSError, ValueError, KeyError, TypeError):
        return {}


def only_music(fn, error, is_music, known=None):
    """Envuelve AudioProvider.get_download_metadata para un enlace de YouTube que pegó la persona: primero los
    datos del video (traen la categoría) y solo si es música se baja el audio, con esos mismos datos. Clasificar
    no cuesta ninguna consulta de más: son los datos que la descarga pedía de todas formas."""

    def wrap(self, url, download=False):
        data = (known or {}).pop(url, None) or fn(self, url, False)  # pop: si con ellos no baja, se piden de nuevo
        if not is_music(data):
            raise error(f"Not music: {data.get('categories')} - {url}")
        if not download:
            return data
        try:
            return self.audio_handler.process_ie_result(copy.deepcopy(data), download=True)
        except Exception:  # pylint: disable=broad-except
            return fn(self, url, True)  # con esos datos no bajó (enlace vencido): el camino de siempre

    return wrap


def pick_official(entries, name, artists, duration):
    """De los resultados de una búsqueda en YouTube, el video oficial de la canción: canal verificado del
    propio artista (el nombre de uno está en el del canal, o al revés) y el título nombra la canción. Entre
    varios, el de duración más parecida. Así no entran reacciones ni covers de otros canales verificados."""
    base = norm(re.sub(r"\s*[\(\[].*?[\)\]]", "", name).split(" - ")[0]) or norm(name)  # sin «(Remaster)», «- En vivo»
    if not base:  # un título vacío estaría «en» cualquier otro
        return None
    who = [a for a in map(norm, artists) if a]
    good = []
    for e in entries or []:
        channel = norm(e.get("channel"))
        if e.get("channel_is_verified") is not True or not e.get("id") or not channel:
            continue
        if not any(a in channel or channel in a for a in who) or base not in norm(e.get("title")):
            continue
        good.append((abs((e.get("duration") or 0) - (duration or 0)), e["id"]))
    return f"https://www.youtube.com/watch?v={min(good)[1]}" if good else None


def second_chance(search, find):
    """Envuelve AudioProvider.search: si lo elegido no es oficial (o no hubo nada), busca la versión oficial.
    Solo si tampoco existe se queda con lo que eligió spotDL, y lo anota en allowed para que se pueda bajar."""

    def wrap(self, song, *args, **kwargs):
        url = rejected = None
        try:
            # spotDL también pide los datos de algunos candidatos mientras busca (para comparar reproducciones),
            # así que el rechazo de only_official puede saltar desde su propia búsqueda.
            url = search(self, song, *args, **kwargs)
            if url:
                self.get_download_metadata(url)
                return url  # ya es oficial
        except Exception as error:  # pylint: disable=broad-except
            if "Unofficial source" not in str(error):
                if url:
                    return url  # otro problema con el elegido (red, video caído): que lo maneje spotDL como siempre
                raise
            rejected = error
        alt = find(song)
        if alt:
            # La eligió pick_official en el canal verificado del artista. Al pedir sus datos completos yt-dlp a
            # veces no repite la marca de verificado («Danny Ocean»): se acepta de una vez para que no se rechace.
            with allowed_guard:
                allowed.add(alt)
            return alt
        if not rejected:
            return url
        # No hay fuente oficial: se baja lo que spotDL habría elegido sin el filtro (puede ser otra versión o un
        # canal cualquiera), solo en este caso. Si el rechazo saltó dentro de su búsqueda, se repite sin él.
        relaxed.on = True
        try:
            url = url or search(self, song, *args, **kwargs)
        finally:
            relaxed.on = False
        if not url:
            raise rejected
        with allowed_guard:
            allowed.add(url)
        print(f"sin fuente oficial: «{getattr(song, 'name', '')}» se baja de {url} ({str(rejected)[:80]})", file=sys.stderr, flush=True)
        return url

    return wrap


def youtube_official(song):
    """Busca la canción en YouTube (resultados planos: una sola petición) y elige con pick_official."""
    from yt_dlp import YoutubeDL

    query = f"ytsearch10:{song.artist} {song.name}"
    try:
        with YoutubeDL({"quiet": True, "no_warnings": True, "extract_flat": True, "skip_download": True}) as ydl:
            found = ydl.extract_info(query, download=False) or {}
    except Exception as error:  # pylint: disable=broad-except
        print(f"segunda oportunidad: la búsqueda de «{song.name}» falló: {error}", file=sys.stderr, flush=True)
        return None  # sin búsqueda no hay segunda oportunidad; la canción queda como la dejó spotDL
    return pick_official(found.get("entries"), song.name, song.artists or [song.artist], song.duration)


if __name__ == "__main__":
    from SpotipyFree import Spotify
    from spotdl import console_entry_point
    from spotdl.providers.audio.base import AudioProvider, AudioProviderError

    from spotapi.client import BaseClient

    if sys.argv[1:] == ["--wait"]:
        # En espera (server.py, Runner.warm): todo lo pesado ya quedó cargado (importar spotDL y lo suyo son unos
        # 3 s, y cada trabajo arranca dos procesos). La orden llega por la entrada: los argumentos y lo que cambie
        # del entorno. Si la entrada se cierra sin orden, el servicio ya no lo necesita.
        import yt_dlp  # noqa: F401  pylint: disable=unused-import
        import spotdl.console.entry_point  # noqa: F401  pylint: disable=unused-import
        import spotdl.download.downloader  # noqa: F401  pylint: disable=unused-import
        import spotdl.providers.audio  # noqa: F401  pylint: disable=unused-import

        order = sys.stdin.readline()
        if not order.strip():
            sys.exit(0)
        order = json.loads(order)
        sys.argv[1:] = order["args"]
        os.environ.update(order.get("env") or {})

    Spotify.album = cached(Spotify.album)
    Spotify.artist = cached(Spotify.artist)
    # Cada consulta a Spotify crea un cliente nuevo, y ese cliente baja el reproductor web entero (unos 77
    # archivos de JavaScript) solo para leer de ahí el identificador de la consulta, que es el mismo para todas
    # las del proceso. Recordarlo por nombre de consulta deja cada una en lo suyo (medido: de 79 peticiones a 4).
    # Si Spotify publica otro reproductor a mitad de un trabajo largo, lo que falle se reintenta en un proceso nuevo.
    BaseClient.part_hash = cached(stored(BaseClient.part_hash))
    # Lo mismo con la sesión: sin esto cada consulta abría la página de Spotify y pedía dos tokens antes de preguntar.
    token = ("access_token", "client_id", "access_token_expires_at_ms")
    BaseClient._get_auth_vars = shared(BaseClient._get_auth_vars, token)
    BaseClient.get_session = shared(BaseClient.get_session, ("js_pack", "server_cfg", "client_version", "device_id", *token))
    BaseClient.get_client_token = shared(BaseClient.get_client_token, ("client_token",))
    restore(BaseClient)
    Spotify.track = ahead(cached(Spotify.track))  # spotDL pide la pista dos veces al planear
    # spotDL hace una búsqueda de prueba en YouTube Music en cada arranque (1,5 s). Si YouTube Music no responde,
    # cada canción falla igual con su propio error, y ese sí se reintenta.
    import spotdl.console.entry_point as entry

    entry.check_ytmusic_connection = lambda: True
    from spotdl.providers.audio import YouTubeMusic
    from ytmusicapi import YTMusic

    AudioProvider.get_download_metadata = quick(AudioProvider.get_download_metadata)  # por dentro de los demás
    YTMusic.search = note_views(YTMusic.search)
    direct = YTMusic.search
    YTMusic.search = collected(direct)
    YouTubeMusic.get_results = with_views(YouTubeMusic.get_results)
    if keep_official():
        AudioProvider.get_download_metadata = only_official(AudioProvider.get_download_metadata, AudioProviderError)
        AudioProvider.search = second_chance(AudioProvider.search, youtube_official)
    elif os.environ.get("PALOBOX_EXPLICIT") == "1":
        from youtube import music

        AudioProvider.get_download_metadata = only_music(
            AudioProvider.get_download_metadata, AudioProviderError, music, preloaded(os.environ.get("PALOBOX_INFO", "")))
    AudioProvider.search = together(AudioProvider.search, direct)  # por fuera de second_chance: una vez por canción
    from spotdl.utils.config import get_temp_path

    # Por fuera de los demás: only_official y only_music bajan con datos que ya tenían, sin pasar por el original.
    AudioProvider.get_download_metadata = remuxed(AudioProvider.get_download_metadata, get_temp_path)
    sys.exit(console_entry_point())
