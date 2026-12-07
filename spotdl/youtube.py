"""Enlaces de YouTube: los metadatos con yt-dlp y el plan .spotdl que baja ese mismo video.

spotDL 4.6 no acepta un enlace normal de YouTube (youtube.com/watch): solo uno de YouTube Music
o el par «YouTube|Spotify». Aquí el enlace se resuelve con yt-dlp y se arma el .spotdl que
spotDL entiende, con download_url puesto: al verlo, spotDL no busca nada y baja ese video. Los
campos van completos (album_id, disc_count, tracks_count…) para que spotDL no tenga que
«reinicializar» la canción contra Spotify: sin eso, pediría la ficha de cada una y podría
quedarse sin ella.

Con un enlace de video, yt-dlp entrega los metadatos de YouTube Music si el video los tiene
(track, artist, album); si no, se usan el título y el canal. Con una lista se pide plana
(--flat-playlist): sus entradas traen título y duración, y con eso basta para el plan.
"""

import collections
import re
import unicodedata
import urllib.request

# Ruido de los títulos de YouTube: «(Official Video)», «( Video Lyric )», «(Performance Video)», «(4K)»…
# El paréntesis se quita solo si todas sus palabras son de formato, en cualquier orden. No se quita
# «(Remastered)», «(En Vivo)», «(Live Video)» ni «(Acústico)»: son otra versión, otro audio.
NOISE = re.compile(
    r"[\(\[]\s*(?:(?:official|oficial|music|musical|video|vídeo|videoclip|clip|audio|"
    r"lyrics?|letra|visualizer|performance|hd|hq|4k|8k)\b\s*)+[\)\]]",
    re.I,
)
# «Despacito ft. Daddy Yankee», «Canción (feat. A & B)»: el invitado va a los artistas, no al título.
FEAT = re.compile(r"\s+[\(\[]?\s*(?:ft|feat|featuring)\.?\s+([^\)\]]+?)\s*[\)\]]?\s*$", re.I)
ZERO_WIDTH = re.compile(r"[\u200b-\u200d\ufeff]")
PRIVATE = ("[private video]", "[deleted video]", "private video", "deleted video")
LIVE = ("is_live", "is_upcoming")
# Lo que dice yt-dlp cuando el video ya no se puede bajar: repetirlo no sirve. Un error de red o un
# 403, en cambio, suele ceder al reintentar.
GONE = re.compile(
    r"video (?:is )?unavailable|private video|has been removed|is not available|terminated|"
    r"no video formats found|unsupported url|incomplete youtube id",
    re.I,
)


class Unavailable(Exception):
    """El enlace no tiene audio que bajar (directo, video borrado, sin datos): no se reintenta."""


class NotMusic(Unavailable):
    """El video no es música (YouTube lo clasifica en otra categoría): no se descarga."""


def music(info):
    """¿YouTube lo tiene como música? Categoría «Music», canción de YouTube Music (track) o canal «- Topic».
    Sin categorías no se puede saber (entrada de una lista plana, o YouTube deja de darlas): pasa, y la de
    una lista se revisa al bajarla, cuando spotDL pide sus datos completos (spotdl_fast.py)."""
    cats = info.get("categories")
    if not cats:
        return True
    return "Music" in cats or bool(info.get("track")) or str(info.get("channel") or "").endswith(" - Topic")


def clean(text):
    """Texto del usuario: sin marcas invisibles, sin ruido de formato y con un solo espacio."""
    text = ZERO_WIDTH.sub("", str(text or "")).replace("\u00a0", " ")
    text = NOISE.sub(" ", text)
    return re.sub(r"\s+", " ", text).strip(" -–—|")


def artist_name(name):
    """El artista del canal: «Danny Ocean - Topic» y «DannyOceanVEVO» son el mismo Danny Ocean."""
    name = clean(name)
    name = re.sub(r"\s*-\s*topic$", "", name, flags=re.I)
    name = re.sub(r"\s*vevo$", "", name, flags=re.I)
    return name.strip() or "Desconocido"


def split_title(title):
    """«Artista - Canción» → (artista, canción). Un título sin guion deja el artista vacío."""
    m = re.match(r"^(.{1,80}?)\s+[-–—]\s+(.+)$", title)
    if not m:
        return "", title
    return m.group(1).strip(), m.group(2).strip()


def same(a, b):
    """El mismo nombre sin mayúsculas, tildes, espacios ni signos («Arcángel» = «Arcangel»)."""
    key = lambda t: "".join(c for c in unicodedata.normalize("NFKD", t).casefold() if c.isalnum())
    return key(a) == key(artist_name(b))


def featuring(text):
    """«Canción ft. A, B & C» → («Canción», [A, B, C])."""
    m = FEAT.search(text)
    if not m:
        return text, []
    guests = [artist_name(g) for g in re.split(r"\s*(?:,|&)\s*", m.group(1)) if g.strip()]
    return text[: m.start()].strip(), guests


def music_artists(info):
    """Artistas que trae YouTube Music: `artists` (lista o texto) o `artist`."""
    raw = info.get("artists")
    if isinstance(raw, str):
        raw = [raw]
    names_ = [artist_name(a) for a in (raw or []) if a]
    if not names_ and info.get("artist"):
        names_ = [artist_name(info["artist"])]
    return names_


def names(info, uploader=""):
    """(título, artistas): primero los metadatos de YouTube Music; si no, «Artista - Canción»."""
    title = clean(info.get("track") or info.get("title") or "")
    artists = music_artists(info)
    if info.get("track") and artists:
        return title, artists
    # Desde el título del video, el invitado sale del nombre: así coincide con la misma canción
    # bajada de Spotify («Despacito»). El campo track de YouTube Music se deja tal cual, como Spotify.
    guess, rest = split_title(title)
    if guess:
        main, guests_a = featuring(guess)
        name, guests_t = featuring(rest)
        artists = [artist_name(main), *guests_a, *guests_t]
        # «BELLAKEO - Peso Pluma, Anitta» en el canal de Peso Pluma: el título viene «Canción - Artista».
        right = [artist_name(a) for a in re.split(r"\s*(?:,|&)\s*", name) if a.strip()]
        if uploader and right and same(right[0], uploader) and not same(main, uploader):
            name, artists = main, [*right, *guests_a, *guests_t]
    else:
        name, guests = featuring(title)
        artists = [artist_name(uploader), *guests]
    return name, list(dict.fromkeys(a for a in artists if a))


def _date(info):
    raw = str(info.get("upload_date") or "")
    return f"{raw[:4]}-{raw[4:6]}-{raw[6:]}" if re.fullmatch(r"\d{8}", raw) else ""


# Las miniaturas de un video, de mayor a menor. Siempre en JPG: yt-dlp prefiere la WebP, y spotDL la guarda en el
# M4A marcada como JPEG, así que la app no la puede leer y la canción queda sin carátula. hqdefault existe siempre;
# las grandes, solo si el video se subió con esa resolución.
COVERS = ("maxresdefault", "sddefault", "hqdefault")


def covers(vid):
    return [f"https://i.ytimg.com/vi/{vid}/{name}.jpg" for name in COVERS]


def best_cover(vid, timeout=5):
    """La miniatura más grande que de verdad existe (una petición HEAD por candidata)."""
    urls = covers(vid)
    for url in urls[:-1]:
        try:
            with urllib.request.urlopen(urllib.request.Request(url, method="HEAD"), timeout=timeout) as r:
                if r.status == 200:
                    return url
        except OSError:  # 404 o sin red: la siguiente
            continue
    return urls[-1]


def entry(info, position=1, total=1, channel=""):
    """Los campos de Song que spotDL lee de un .spotdl, sin consultar Spotify."""
    vid = str(info.get("id") or "")
    uploader = info.get("uploader") or info.get("channel") or channel or ""
    name, artists = names(info, uploader)
    artist = artists[0]
    url = f"https://www.youtube.com/watch?v={vid}"
    date = _date(info)
    try:
        year = int(info.get("release_year") or (date[:4] if date else 0))
    except (TypeError, ValueError):
        year = 0
    return {
        "name": name or "Sin título",
        "artists": artists,
        "artist": artist,
        "artist_id": None,
        "album_id": "",  # no None: que spotDL no vuelva a Spotify a completar la canción
        "album_name": clean(info.get("album") or "") or name or "Sin título",
        "album_artist": artist,
        "album_type": "single" if total == 1 else "album",
        "copyright_text": "",
        "genres": [],
        "disc_number": 1,
        "disc_count": 1,
        "duration": int(info.get("duration") or 0),
        "year": year,
        "date": date,
        "track_number": position,
        "tracks_count": total,
        "isrc": None,
        "song_id": vid,
        "explicit": bool(info.get("age_limit")),
        "publisher": uploader,
        "url": url,
        "download_url": url,
        "cover_url": covers(vid)[-1] if vid else None,  # el servicio la cambia por la más grande que exista
        "list_name": None,
        "list_url": None,
        "list_position": position if total > 1 else None,
        "list_length": total if total > 1 else None,
    }


def available(info):
    """Una entrada de la lista que sí se puede bajar (las privadas y borradas llegan con título de aviso)."""
    return (
        bool(info.get("id"))
        and info.get("is_available") is not False
        and clean(info.get("title")).casefold() not in PRIVATE
        and info.get("live_status") not in LIVE
    )


def retryable(error):
    """¿Vale la pena repetir un fallo de yt-dlp? No si el video ya no está; sí si fue la red."""
    return not GONE.search(error or "")


def plan(info):
    """(título del trabajo, canciones para el .spotdl, cuántas de la lista no están) de yt-dlp -J."""
    if info.get("is_live") or info.get("live_status") in LIVE:
        raise Unavailable("es un directo")
    if info.get("entries") is not None:
        listed = [e for e in info["entries"] if e]
        # Un mismo video dos veces en la lista se baja y se lista una sola vez.
        seen = set()
        songs = [e for e in listed if available(e) and not (e["id"] in seen or seen.add(e["id"]))]
        gone = sum(1 for e in listed if not available(e))
        channel = info.get("uploader") or info.get("channel") or ""
        total = len(songs)
        title = clean(info.get("title") or "") or "Playlist de YouTube"
        out = [entry(e, i, total, channel) for i, e in enumerate(songs, 1)]
        # Una lista OLAK5uy_ es un álbum de YouTube Music: sus canciones van juntas en la carpeta del
        # álbum (la lista plana no trae el álbum de cada una), con el artista que más se repite.
        if str(info.get("id") or "").startswith("OLAK5uy_") and out:
            artist = collections.Counter(s["artist"] for s in out).most_common(1)[0][0]
            for s in out:
                s.update(album_name=title, album_artist=artist, album_type="album" if total > 1 else "single")
        return title, out, gone
    if not info.get("id") or not info.get("title"):
        raise Unavailable("yt-dlp no devolvió datos del video")
    if not music(info):
        raise NotMusic(clean(info["title"]))
    song = entry(info)
    return f"{song['artist']} - {song['name']}", [song], 0


AUDIO = "234/bestaudio[ext=m4a]/bestaudio/best"  # el formato que se baja; server.py explica por qué el 234 va primero


def fetch_argv(binary, url, cookie_file="", lean=False):
    """Cómo pedirle a yt-dlp los metadatos del enlace (planos si es una lista). lean: la consulta corta de un
    video, con el único cliente de YouTube que hace falta y solo si trae el audio en HLS (la mitad del tiempo;
    spotdl_fast.py, quick). Si falla, se repite sin lean."""
    argv = [binary, "--dump-single-json", "--no-warnings", "--no-progress"]
    if "/playlist" in url:
        argv.append("--flat-playlist")
    elif lean:
        argv += ["-f", "234", "--extractor-args", "youtube:player_client=visionos"]
    else:  # con el mismo formato de la descarga, o YouTube rechaza (403) esos datos al reutilizarlos para bajar
        argv += ["-f", AUDIO]
    if cookie_file:
        argv += ["--cookies", cookie_file]
    return argv + [url]
