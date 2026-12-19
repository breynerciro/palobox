#!/usr/bin/env python3
"""Pruebas de la búsqueda del buscador (sin red: Spotify y YouTube Music falsos)."""

import threading
import unittest
from unittest import mock

import links
import search

ART = {"sources": [{"url": "https://i.scdn.co/image/640", "width": 640}, {"url": "https://i.scdn.co/image/64", "width": 64},
                   {"url": "https://i.scdn.co/image/300", "width": 300}]}
BOMBA = {"items": [{"profile": {"name": "Bomba Estéreo"}}, {"profile": {"name": "Rawayana"}}]}
# Lo que responde searchDesktop (recortado a lo que se usa), como llegó en una búsqueda real.
SPOTIFY = {"data": {"searchV2": {
    "tracksV2": {"items": [
        {"item": {"data": {"__typename": "Track", "name": "Somos Dos", "uri": "spotify:track:35u3Isd3DuXKAEC7JCC0lB", "artists": BOMBA,
                           "duration": {"totalMilliseconds": 239500}, "albumOfTrack": {"name": "Amanecer", "coverArt": ART}}}},
        {"item": {"data": {"__typename": "Episode", "name": "Un pódcast", "uri": "spotify:episode:35u3Isd3DuXKAEC7JCC0lB"}}},
        {"item": {"data": {"__typename": "Track", "name": "Sin id", "uri": "spotify:track:x"}}},
    ]},
    "albumsV2": {"items": [{"data": {"__typename": "Album", "name": "ASTROPICAL", "uri": "spotify:album:21U3vjlzUXb642LW0Ventl",
                                     "artists": BOMBA, "date": {"year": 2025}, "coverArt": ART, "type": "ALBUM"}}]},
    "playlists": {"items": [
        {"data": {"__typename": "Playlist", "name": "This Is Bomba Estéreo", "uri": "spotify:playlist:37i9dQZF1DZ06evO2ZpGiQ",
                  "ownerV2": {"data": {"name": "Spotify"}},
                  "images": {"items": [{"sources": [{"url": "https://image-cdn-ak.spotifycdn.com/image/ab67706f", "width": None}]}]}}},
        {"data": {"__typename": "Playlist", "name": "Sin dueño ni carátula", "uri": "spotify:playlist:4FGVW0mImtIxPAUE3nciPL"}},
        {"data": {"__typename": "Playlist", "name": "Id corto", "uri": "spotify:playlist:abc"}},
    ] + [{"data": {"__typename": "Playlist", "name": f"De más {i}", "uri": f"spotify:playlist:{i:022d}"}} for i in range(5)]},
}}}

THUMBS = [{"url": "https://yt3.googleusercontent.com/a=w60-h60", "width": 60}, {"url": "https://yt3.googleusercontent.com/a=w120-h120", "width": 120}]
SONG = {"title": "To My Love", "videoId": "9aoBANSuuZ4", "artists": [{"name": "Bomba Estéreo", "id": "x"}],
        "album": {"name": "Amanecer", "id": "MPREb_1"}, "year": None, "duration_seconds": 252, "thumbnails": THUMBS}
ALBUM = {"title": "ASTROPICAL", "browseId": "MPREb_Vr3FvpXjogY", "playlistId": "OLAK5uy_mvW4XcpUMga7Qt_8rvJ06wYDYkcVIef1Q",
         "year": "2025", "artists": [{"name": "Bomba Estéreo"}, {"name": "Rawayana"}], "thumbnails": THUMBS}


class Spotify:
    def __init__(self, raw=SPOTIFY, fail=None, hold=None):
        self.raw, self.fail, self.hold, self.calls = raw, fail, hold, []

    def __call__(self, q):
        self.calls.append(q)
        if self.hold:
            self.hold.wait(5)
        if self.fail:
            raise self.fail
        return self.raw


class Falso:
    """YouTube Music como ytmusicapi 1.12; cuenta las consultas."""

    def __init__(self, songs=(SONG,), albums=(ALBUM,), fail=None, hold=None):
        self.songs, self.albums, self.fail, self.hold = list(songs), list(albums), fail, hold
        self.calls = []

    def search(self, q, filter=None, limit=None):
        self.calls.append((q, filter, limit))
        if self.hold:
            self.hold.wait(5)
        if self.fail:
            raise self.fail
        return self.songs if filter == "songs" else self.albums

    def get_album(self, browse_id):
        self.calls.append(("album", browse_id))
        return {"audioPlaylistId": "OLAK5uy_desdeGetAlbum12345"}


def caido():
    return Spotify(fail=RuntimeError("Could not get songs"))


class SpotifyTest(unittest.TestCase):
    def test_canciones_y_albumes_con_enlaces_que_el_servicio_acepta(self):
        sp, yt = Spotify(), Falso()
        items = search.Search(sp, yt)("Bomba  Estéreo")
        self.assertEqual(items, [
            {"kind": "track", "title": "Somos Dos", "artist": "Bomba Estéreo, Rawayana", "album": "Amanecer", "year": "", "duration": 239,
             "cover": "https://i.scdn.co/image/300", "url": "https://open.spotify.com/track/35u3Isd3DuXKAEC7JCC0lB"},
            {"kind": "album", "title": "ASTROPICAL", "artist": "Bomba Estéreo, Rawayana", "album": "ASTROPICAL", "year": "2025", "duration": 0,
             "cover": "https://i.scdn.co/image/300", "url": "https://open.spotify.com/album/21U3vjlzUXb642LW0Ventl"},
            {"kind": "playlist", "title": "This Is Bomba Estéreo", "artist": "Spotify", "album": "", "year": "", "duration": 0,
             "cover": "https://image-cdn-ak.spotifycdn.com/image/ab67706f", "url": "https://open.spotify.com/playlist/37i9dQZF1DZ06evO2ZpGiQ"},
            {"kind": "playlist", "title": "Sin dueño ni carátula", "artist": "", "album": "", "year": "", "duration": 0,
             "cover": "", "url": "https://open.spotify.com/playlist/4FGVW0mImtIxPAUE3nciPL"},
            # «Id corto» no pasa por links.clean_url; de las demás llega una sola: hasta PLAYLISTS (4) de la respuesta.
            {"kind": "playlist", "title": "De más 0", "artist": "", "album": "", "year": "", "duration": 0,
             "cover": "", "url": "https://open.spotify.com/playlist/0000000000000000000000"},
        ])
        for x in items:
            self.assertEqual(links.clean_url(x["url"]), x["url"])
        self.assertEqual(sp.calls, ["bomba estéreo"])
        self.assertEqual(yt.calls, [])  # YouTube Music solo si Spotify falla

    def test_si_spotify_falla_busca_en_youtube_music(self):
        yt = Falso()
        with self.assertLogs("spotdl.busqueda", "ERROR"):
            items = search.Search(caido(), yt)("bomba")
        self.assertEqual([x["url"] for x in items], ["https://www.youtube.com/watch?v=9aoBANSuuZ4",
                                                     "https://www.youtube.com/playlist?list=OLAK5uy_mvW4XcpUMga7Qt_8rvJ06wYDYkcVIef1Q"])
        self.assertEqual(items[0]["cover"], "https://yt3.googleusercontent.com/a=w120-h120")
        for x in items:
            self.assertEqual(links.clean_url(x["url"]), x["url"])

    def test_si_spotify_tarda_busca_en_youtube_music(self):
        hold = threading.Event()
        self.addCleanup(hold.set)
        with mock.patch("search.TIMEOUT", 0.2), self.assertLogs("spotdl.busqueda", "WARNING"):
            items = search.Search(Spotify(hold=hold), Falso())("bomba")
        self.assertEqual(items[0]["title"], "To My Love")


class YouTubeTest(unittest.TestCase):
    def test_sin_playlist_id_la_pide_a_get_album(self):
        yt = Falso(songs=[], albums=[{**ALBUM, "playlistId": None}])
        with self.assertLogs("spotdl.busqueda", "ERROR"):
            items = search.Search(caido(), yt)("astropical")
        self.assertEqual(items[0]["url"], "https://www.youtube.com/playlist?list=OLAK5uy_desdeGetAlbum12345")
        self.assertIn(("album", "MPREb_Vr3FvpXjogY"), yt.calls)

    def test_omite_lo_que_no_trae_enlace_valido(self):
        yt = Falso(songs=[{**SONG, "videoId": None}, {**SONG, "videoId": "corto"}, {**SONG, "title": ""}],
                   albums=[{**ALBUM, "playlistId": None, "browseId": None}])
        with self.assertLogs("spotdl.busqueda", "ERROR"):
            self.assertEqual(search.Search(caido(), yt)("nada"), [])

    def test_si_las_dos_fallan_es_502_y_no_se_guarda(self):
        s = search.Search(caido(), Falso(fail=RuntimeError("HTTP 400: Bad Request")))
        with self.assertLogs("spotdl.busqueda", "ERROR"), self.assertRaises(search.Failed) as cm:
            s("algo")
        self.assertEqual(cm.exception.code, 502)
        self.assertNotIn("400", str(cm.exception))  # nada técnico para el usuario
        self.assertEqual(s.cache, {})

    def test_si_youtube_tambien_tarda_es_504(self):
        hold = threading.Event()
        self.addCleanup(hold.set)
        with mock.patch("search.TIMEOUT", 0.2), self.assertLogs("spotdl.busqueda", "WARNING"), self.assertRaises(search.Failed) as cm:
            search.Search(caido(), Falso(hold=hold))("algo")
        self.assertEqual(cm.exception.code, 504)


class CacheTest(unittest.TestCase):
    def test_por_texto_normalizado_y_vence(self):
        sp = Spotify()
        s = search.Search(sp, Falso())
        s("Bomba  Estéreo")
        s(" bomba estéreo ")
        self.assertEqual(len(sp.calls), 1)
        with mock.patch("search.time.monotonic", return_value=1e12):  # vencida
            s("bomba estéreo")
        self.assertEqual(len(sp.calls), 2)

    def test_con_tope(self):
        s = search.Search(Spotify(), Falso())
        with mock.patch("search.KEEP", 3):
            for q in ("uno", "dos", "tres", "cuatro"):
                s(q)
        self.assertEqual(list(s.cache), ["dos", "tres", "cuatro"])


if __name__ == "__main__":
    unittest.main()
