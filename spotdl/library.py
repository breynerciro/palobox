"""La biblioteca en disco: etiquetas de los M4A (lo único que usa mutagen), el índice por artista y
título, el filtro de lo que ya está y las rutas de una playlist terminada."""

import collections
import logging
import os
import re
import unicodedata
import urllib.request

import youtube
from youtube import featuring

log = logging.getLogger("spotdl.servicio")


def norm(s):
    """Texto comparable: sin mayúsculas, tildes, espacios ni signos («Canción» = «CANCION»)."""
    return "".join(c for c in unicodedata.normalize("NFKD", s or "").casefold() if c.isalnum())


def read_tags(path):
    """Artistas (©ART), título, duración y total de pistas del álbum (trkn) de un M4A."""
    from mutagen.mp4 import MP4  # perezoso: viene con spotDL y las pruebas lo sustituyen

    audio = MP4(path)
    tags = audio.tags or {}
    track = (tags.get("trkn") or [(0, 0)])[0]
    return {
        # Los artistas van unidos con «/» (join_artists), pero un nombre puede llevarla («AC/DC»): van ambos.
        "artists": [a for t in tags.get("\xa9ART") or [] for a in (t, *t.split("/"))],
        "title": (tags.get("\xa9nam") or [""])[0],
        "duration": audio.info.length,
        "total": track[1] if len(track) > 1 else 0,
    }


def join_artists(music_dir, since):
    """Deja en una sola etiqueta, unidos con «/», los artistas de los M4A más nuevos que since (ms). spotDL
    escribe un valor por artista y ffprobe, con el que la app arma su índice, solo lee el primero."""
    from mutagen.mp4 import MP4

    for root, _dirs, files in os.walk(music_dir):
        for name in files:
            path = os.path.join(root, name)
            try:
                if not name.lower().endswith(".m4a") or os.path.getmtime(path) * 1000 <= since:
                    continue
                audio = MP4(path)
                artists = (audio.tags or {}).get("\xa9ART") or []
                if len(artists) > 1:
                    audio.tags["\xa9ART"] = ["/".join(artists)]
                    audio.save()
            except Exception as exc:  # ilegible o a medias: drop_partial se encarga
                log.warning("no se pudieron unir los artistas de %s: %s", path, exc)


VIDEO = re.compile(r"[?&]v=([\w-]{11})")


def fetch(url, timeout=10):
    with urllib.request.urlopen(url, timeout=timeout) as r:
        return r.read(2 << 20)


def fill_covers(music_dir, since, get=fetch):
    """Pone carátula a los M4A más nuevos que since (ms) que quedaron sin ella. Spotify no tiene imagen para algunos
    álbumes («Joe Arroyo Milenario, Vol. 5») y spotDL entonces no guarda ninguna: va la miniatura más grande del video
    de YouTube de donde salió el audio (su enlace queda en el comentario, ©cmt), como en las descargas de YouTube."""
    from mutagen.mp4 import MP4, MP4Cover

    for root, _dirs, files in os.walk(music_dir):
        for name in files:
            path = os.path.join(root, name)
            try:
                if not name.lower().endswith(".m4a") or os.path.getmtime(path) * 1000 <= since:
                    continue
                audio = MP4(path)
                tags = audio.tags or {}
                vid = VIDEO.search(str((tags.get("\xa9cmt") or [""])[0]))
                if tags.get("covr") or not vid:
                    continue
                image = get(youtube.best_cover(vid.group(1)))
                if not image.startswith(b"\xff\xd8"):  # solo JPEG: la app no lee otra cosa marcada como JPEG
                    continue
                audio.tags["covr"] = [MP4Cover(image, imageformat=MP4Cover.FORMAT_JPEG)]
                audio.save()
                log.info("carátula de YouTube para %s", path)
            except Exception as exc:  # sin red o ilegible: la canción se queda como estaba
                log.warning("no se pudo poner carátula a %s: %s", path, exc)


def index_library(music_dir):
    """(artista, título) normalizados → rutas, según <Artista>/<Álbum>/<Título>.m4a. No lee
    etiquetas: eso se hace solo con los candidatos."""
    index = collections.defaultdict(list)
    for root, _dirs, files in os.walk(music_dir):
        parts = os.path.relpath(root, music_dir).split(os.sep)
        if parts[0] == ".":
            continue
        for name in files:
            stem, ext = os.path.splitext(name)
            if ext.lower() == ".m4a":
                path = os.path.join(root, name)
                index[(norm(parts[0]), norm(stem))].append(path)
                # También sin el invitado: el «Mía (feat. Drake)» de Spotify es el «Mía» de un video.
                if (bare := norm(featuring(stem)[0])) != norm(stem):
                    index[(norm(parts[0]), bare)].append(path)
    return index


def playlist_tracks(songs, index, music_dir):
    """Las rutas (relativas a la biblioteca) de las canciones de una playlist, en su orden; las que
    no están en disco (fallaron) se omiten. songs: [[artistas], título]."""
    out = []
    for artists, title in songs:
        paths = next((index[(norm(a), norm(title))] for a in artists if (norm(a), norm(title)) in index), None)
        if paths:
            out.append(os.path.relpath(sorted(paths)[0], music_dir).replace(os.sep, "/"))
    return out


def drop_partial(music_dir, since, titles):
    """Borra los M4A que dejó a medias un spotDL cortado (cancelar, tiempo máximo, apagar): escribe
    directo a la ruta final y etiqueta después, y al reintentar los saltaría por existir. Solo toca
    archivos más nuevos que el trabajo (since, en ms), sin título en sus etiquetas y con el nombre de una
    de sus canciones (titles): un M4A sin etiquetas copiado por Samba en ese rato no es del trabajo."""
    titles = {norm(t) for t in titles if t}
    if not titles:
        return
    for root, _dirs, files in os.walk(music_dir):
        for name in files:
            path = os.path.join(root, name)
            try:
                if not name.lower().endswith(".m4a") or norm(name[:-4]) not in titles or os.path.getmtime(path) * 1000 <= since:
                    continue
                if not read_tags(path)["title"]:
                    log.warning("se borra un M4A a medias: %s", path)
                    os.remove(path)
            except Exception as exc:  # ilegible o ya borrado: no se toca
                log.warning("no se pudo revisar %s: %s", path, exc)


MAX_SONG = 3600  # segundos: más de una hora es un programa de radio, un mixtape o un concierto entero


def split_long(songs):
    """(a bajar, fallidas): lo que pasa de MAX_SONG no se descarga y sale en el aviso como «no es música».
    Sin duración (0) no se puede saber: pasa."""
    ok = [s for s in songs if (s.get("duration") or 0) <= MAX_SONG]
    long = [{"url": "", "name": s.get("name") or "", "retry": False, "notmusic": True}
            for s in songs if (s.get("duration") or 0) > MAX_SONG]
    return ok, long


def filter_plan(songs, index, album_rules=True):
    """(a bajar, saltadas): se salta la canción que ya está en disco con el mismo artista y
    título, ±3 s de duración y un álbum igual o más grande. Si llega un sencillo y en disco está
    la versión de un álbum, se salta aunque duren distinto (radio edit, otra intro). Si solo está
    el sencillo, la versión del álbum sí se baja (la app Go borra luego el sencillo).

    album_rules=False (enlaces de YouTube, sin álbum ni totales de Spotify): solo la coincidencia
    de artista, título y duración; sin la regla del sencillo, que ahí saltaría otra versión."""
    tags = {}

    def read(path):
        if path not in tags:
            try:
                tags[path] = read_tags(path)
            except Exception as exc:  # un M4A dañado no frena la descarga: cuenta como ausente
                log.warning("no se pudieron leer las etiquetas de %s: %s", path, exc)
                tags[path] = None
        return tags[path]

    todo, skipped = [], []
    for song in songs:
        artists = {norm(a) for a in [song.get("artist"), *(song.get("artists") or [])] if norm(a)}
        title = norm(song.get("name"))
        paths = {p for a in artists for p in index.get((a, title), ())}
        # spotDL nombra la carpeta del sencillo como la canción; Spotify solo llama sencillo a un
        # lanzamiento de 1 a 3 canciones, así que un álbum que se llama como una de ellas no lo es.
        single = (
            album_rules
            and norm(song.get("album_name")) == title
            and (song.get("tracks_count") or 0) <= 3
        )

        def known(path, t):
            if not (t and artists & {norm(a) for a in t["artists"]}):
                return False
            # De YouTube el título llega sin el invitado; en disco puede tenerlo (bajado de Spotify).
            if title not in (norm(t["title"]), *(() if album_rules else (norm(featuring(t["title"])[0]),))):
                return False
            near = abs(t["duration"] - (song.get("duration") or 0)) <= 3
            if not album_rules:  # de YouTube solo se comparan artista, título y duración
                return near
            return (near and t["total"] >= (song.get("tracks_count") or 0)) or (
                single and (norm(os.path.basename(os.path.dirname(path))) != title or t["total"] > 3)
            )

        found = any(known(p, read(p)) for p in sorted(paths))
        (skipped if found else todo).append(song)
    return todo, skipped
