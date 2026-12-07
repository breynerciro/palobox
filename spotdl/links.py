"""Los enlaces que acepta el servicio: de Spotify y de YouTube.

Un enlace canónico de Spotify es como antes (track|album|playlist|artist/ID). Uno de YouTube
queda como https://www.youtube.com/watch?v=ID (video) o .../playlist?list=ID (lista): se
descartan los parámetros de seguimiento (?si=, &t=, &list= cuando también hay v=).

No se aceptan Shorts, directos, canales ni enlaces de otros dominios. Se descarta cualquiera
con el host mal escrito (youtube.com.evil.example) porque el host se compara completo.
"""

import re
import urllib.parse

# Un enlace de Spotify: track, álbum, playlist o artista, con o sin prefijo de idioma.
SPOTIFY = re.compile(
    r"^https://open\.spotify\.com/(?:intl-[A-Za-z-]{2,10}/)?"
    r"(track|album|playlist|artist)/([A-Za-z0-9]{16,40})(?:[/?#].*)?$"
)
VIDEO = re.compile(r"^[A-Za-z0-9_-]{11}$")  # id de video de YouTube
LIST = re.compile(r"^[A-Za-z0-9_-]{12,64}$")  # id de lista (PL…, OLAK5uy_…, RD…)
HOSTS = {"youtube.com", "www.youtube.com", "m.youtube.com", "music.youtube.com"}


def clean_url(raw):
    """Devuelve el enlace canónico (de Spotify o de YouTube) o None si no es válido."""
    if not isinstance(raw, str):
        return None
    raw = raw.strip()
    if not raw or len(raw) > 512:
        return None
    parts = urllib.parse.urlsplit(raw)
    host = (parts.hostname or "").lower()
    if host == "open.spotify.com":
        m = SPOTIFY.match(raw)
        return f"https://open.spotify.com/{m.group(1)}/{m.group(2)}" if m else None
    if host in HOSTS:
        path = parts.path.rstrip("/")
        query = urllib.parse.parse_qs(parts.query)
        if path == "/watch":  # con v= manda el video, aunque además traiga &list=
            vid = (query.get("v") or [""])[0]
            if VIDEO.match(vid):
                return f"https://www.youtube.com/watch?v={vid}"
            lid = (query.get("list") or [""])[0]  # sin video: es la página de una lista
            return f"https://www.youtube.com/playlist?list={lid}" if LIST.match(lid) else None
        if path == "/playlist":
            lid = (query.get("list") or [""])[0]
            return f"https://www.youtube.com/playlist?list={lid}" if LIST.match(lid) else None
        return None
    if host in ("youtu.be", "www.youtu.be"):
        vid = parts.path.strip("/")
        return f"https://www.youtube.com/watch?v={vid}" if VIDEO.match(vid) else None
    return None


def youtube(url):
    """El trabajo viene de YouTube (los enlaces guardados siempre son canónicos)."""
    return urllib.parse.urlsplit(url).hostname in HOSTS


def single(url):
    """Cuenta como canción suelta (tope y orden de la cola), no como álbum o playlist."""
    return "/track/" in url or "/watch" in url
