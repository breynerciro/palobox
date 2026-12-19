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
AVATAR = {"avatarImage": {"sources": [{"url": "https://i.scdn.co/image/a640", "width": 640}, {"url": "https://i.scdn.co/image/a160", "width": 160}]}}
SPOTIFY = {"data": {"searchV2": {
    "artists": {"items": [
        {"data": {"__typename": "Artist", "profile": {"name": "Bomba Estéreo"}, "uri": "spotify:artist:5n9bMYfz9qss2VOW89EVs2", "visuals": AVATAR}},
        {"data": {"__typename": "Artist", "profile": {"name": "Sin foto"}, "uri": "spotify:artist:0000000000000000000001"}},
        {"data": {"__typename": "Artist", "profile": {"name": "Id corto"}, "uri": "spotify:artist:abc"}},
        {"data": {"__typename": "Artist", "profile": {"name": "De más"}, "uri": "spotify:artist:0000000000000000000002"}},
    ]},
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

def pista(i, **extra):
    return {"__typename": "Track", "name": f"Canción {i}", "uri": f"spotify:track:{i:022d}", "artists": BOMBA,
            "duration": {"totalMilliseconds": 200500}, **extra}


# getAlbum y fetchPlaylist (recortados a lo que se usa), como llegaron de Spotify.
ALBUM_RAW = {"data": {"albumUnion": {"__typename": "Album", "name": "ASTROPICAL", "uri": "spotify:album:21U3vjlzUXb642LW0Ventl", "artists": BOMBA,
                                     "date": {"isoString": "2025-03-07T00:00:00Z"}, "coverArt": ART,
                                     "tracksV2": {"totalCount": 12, "items": [{"track": pista(1)}, {"track": pista(2)}, {"track": {"name": "Sin id", "uri": "x"}}]}}}}
LIST_RAW = {"data": {"playlistV2": {"__typename": "Playlist", "name": "This Is Bomba Estéreo", "ownerV2": {"data": {"name": "Spotify"}},
                                    "images": {"items": [{"sources": [{"url": "https://pickasso.spotifycdn.com/image/x", "width": None}]}]},
                                    "content": {"totalCount": 50, "items": [
                                        {"itemV2": {"data": {**pista(3), "duration": None, "trackDuration": {"totalMilliseconds": 61000},
                                                             "albumOfTrack": {"name": "Amanecer", "coverArt": ART}}}},
                                        {"itemV2": {"data": {"__typename": "Episode", "name": "Un pódcast", "uri": "spotify:episode:0000000000000000000001"}}},
                                    ]}}}}

# queryArtistOverview (recortado a lo que se usa), como llegó de Spotify: las carátulas de topTracks no traen el ancho.
def lanzamiento(i, year):
    return {"releases": {"items": [{"name": f"Disco {i}", "uri": f"spotify:album:{i:022d}", "date": {"year": year}, "coverArt": ART}]}}


ARTIST_RAW = {"data": {"artistUnion": {"__typename": "Artist", "profile": {"name": "Bomba Estéreo"}, "visuals": AVATAR, "discography": {
    "topTracks": {"items": [{"track": {**pista(7), "albumOfTrack": {"coverArt": {"sources": [{"url": "https://i.scdn.co/image/300"},
                                                                                             {"url": "https://i.scdn.co/image/640"}]}}}},
                            {"track": {"name": "Sin id", "uri": "x"}}]},
    "albums": {"totalCount": 9, "items": [lanzamiento(1, 2025), lanzamiento(2, 2023)]},
    "singles": {"totalCount": 42, "items": [lanzamiento(3, 2026)]},
}}}}


THUMBS = [{"url": "https://yt3.googleusercontent.com/a=w60-h60", "width": 60}, {"url": "https://yt3.googleusercontent.com/a=w120-h120", "width": 120}]
SONG = {"title": "To My Love", "videoId": "9aoBANSuuZ4", "artists": [{"name": "Bomba Estéreo", "id": "x"}],
        "album": {"name": "Amanecer", "id": "MPREb_1"}, "year": None, "duration_seconds": 252, "thumbnails": THUMBS}
ALBUM = {"title": "ASTROPICAL", "browseId": "MPREb_Vr3FvpXjogY", "playlistId": "OLAK5uy_mvW4XcpUMga7Qt_8rvJ06wYDYkcVIef1Q",
         "year": "2025", "artists": [{"name": "Bomba Estéreo"}, {"name": "Rawayana"}], "thumbnails": THUMBS}


class Spotify:
    def __init__(self, raw=SPOTIFY, fail=None, hold=None, lists=None):
        self.raw, self.fail, self.hold, self.calls = raw, fail, hold, []
        self.lists = lists or {"album": ALBUM_RAW, "playlist": LIST_RAW, "artist": ARTIST_RAW}

    def tracks(self, kind, sid):
        self.calls.append((kind, sid))
        if self.hold:
            self.hold.wait(5)
        if self.fail:
            raise self.fail
        return self.lists[kind]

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
            # Hasta ARTISTS (3) de la respuesta; «Id corto» no pasa por links.clean_url.
            {"kind": "artist", "title": "Bomba Estéreo", "artist": "", "album": "", "year": "", "duration": 0,
             "cover": "https://i.scdn.co/image/a640", "url": "https://open.spotify.com/artist/5n9bMYfz9qss2VOW89EVs2"},
            {"kind": "artist", "title": "Sin foto", "artist": "", "album": "", "year": "", "duration": 0,
             "cover": "", "url": "https://open.spotify.com/artist/0000000000000000000001"},
            {"kind": "track", "title": "Somos Dos", "artist": "Bomba Estéreo, Rawayana", "album": "Amanecer", "year": "", "duration": 239,
             "cover": "https://i.scdn.co/image/640", "url": "https://open.spotify.com/track/35u3Isd3DuXKAEC7JCC0lB"},
            {"kind": "album", "title": "ASTROPICAL", "artist": "Bomba Estéreo, Rawayana", "album": "ASTROPICAL", "year": "2025", "duration": 0,
             "cover": "https://i.scdn.co/image/640", "url": "https://open.spotify.com/album/21U3vjlzUXb642LW0Ventl"},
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


class PreviewTest(unittest.TestCase):
    def test_album_con_sus_canciones(self):
        sp = Spotify()
        s = search.Search(sp, Falso())
        al = s.preview("https://open.spotify.com/intl-es/album/21U3vjlzUXb642LW0Ventl?si=x")
        self.assertEqual({k: v for k, v in al.items() if k != "tracks"},
                         {"kind": "album", "title": "ASTROPICAL", "artist": "Bomba Estéreo, Rawayana", "year": "2025", "cover": "https://i.scdn.co/image/640",
                          "url": "https://open.spotify.com/album/21U3vjlzUXb642LW0Ventl", "total": 12})
        self.assertEqual(al["tracks"][0], {"kind": "track", "title": "Canción 1", "artist": "Bomba Estéreo, Rawayana", "album": "ASTROPICAL", "year": "",
                                           "duration": 200, "cover": "https://i.scdn.co/image/640", "url": "https://open.spotify.com/track/0000000000000000000001"})
        self.assertEqual(len(al["tracks"]), 2)  # la que no trae id no pasa por links.clean_url
        s.preview("https://open.spotify.com/album/21U3vjlzUXb642LW0Ventl")
        self.assertEqual(sp.calls, [("album", "21U3vjlzUXb642LW0Ventl")])  # la segunda sale de la caché

    def test_playlist_sin_podcast(self):
        pl = search.Search(Spotify(), Falso()).preview("https://open.spotify.com/playlist/37i9dQZF1DZ06evO2ZpGiQ")
        self.assertEqual((pl["kind"], pl["title"], pl["artist"], pl["total"], pl["cover"]),
                         ("playlist", "This Is Bomba Estéreo", "Spotify", 50, "https://pickasso.spotifycdn.com/image/x"))
        self.assertEqual([(t["title"], t["album"], t["duration"], t["cover"]) for t in pl["tracks"]], [("Canción 3", "Amanecer", 61, "https://i.scdn.co/image/640")])

    def test_artista_con_populares_albumes_y_sencillos(self):
        sp = Spotify()
        ar = search.Search(sp, Falso()).preview("https://open.spotify.com/intl-es/artist/5n9bMYfz9qss2VOW89EVs2?si=x")
        self.assertEqual(sp.calls, [("artist", "5n9bMYfz9qss2VOW89EVs2")])
        self.assertEqual((ar["kind"], ar["title"], ar["cover"], ar["url"], ar["total"]),
                         ("artist", "Bomba Estéreo", "https://i.scdn.co/image/a640", "https://open.spotify.com/artist/5n9bMYfz9qss2VOW89EVs2", 1))
        self.assertEqual(ar["tracks"], [{"kind": "track", "title": "Canción 7", "artist": "Bomba Estéreo, Rawayana", "album": "", "year": "",
                                         "duration": 200, "cover": "https://i.scdn.co/image/640", "url": "https://open.spotify.com/track/0000000000000000000007"}])
        self.assertEqual(ar["albums"][0], {"kind": "album", "title": "Disco 1", "artist": "Bomba Estéreo", "album": "Disco 1", "year": "2025", "duration": 0,
                                           "cover": "https://i.scdn.co/image/640", "url": "https://open.spotify.com/album/0000000000000000000001"})
        self.assertEqual([(a["title"], a["year"]) for a in ar["albums"]], [("Disco 1", "2025"), ("Disco 2", "2023")])
        self.assertEqual([a["title"] for a in ar["singles"]], ["Disco 3"])
        gone = Spotify(lists={"artist": {"data": {"artistUnion": {"__typename": "NotFound"}}}})
        with self.assertRaises(search.Failed) as cm:
            search.Search(gone, Falso()).preview("https://open.spotify.com/artist/5n9bMYfz9qss2VOW89EVs2")
        self.assertEqual(cm.exception.code, 404)

    def test_tope_de_canciones(self):
        many = {"data": {"albumUnion": {**ALBUM_RAW["data"]["albumUnion"], "tracksV2": {"totalCount": 300, "items": [{"track": pista(i)} for i in range(250)]}}}}
        with mock.patch("search.TRACKS", 200):
            al = search.Search(Spotify(lists={"album": many}), Falso()).preview("https://open.spotify.com/album/21U3vjlzUXb642LW0Ventl")
        self.assertEqual((len(al["tracks"]), al["total"]), (200, 300))

    def test_solo_albumes_y_playlists_de_spotify(self):
        sp = Spotify()
        s = search.Search(sp, Falso())
        for url in ("https://open.spotify.com/track/35u3Isd3DuXKAEC7JCC0lB",
                    "https://www.youtube.com/playlist?list=OLAK5uy_mvW4XcpUMga7Qt_8rvJ06wYDYkcVIef1Q", "https://evil.example/album/21U3vjlzUXb642LW0Ventl", "", None):
            with self.assertRaises(search.Failed) as cm:
                s.preview(url)
            self.assertEqual(cm.exception.code, 400, url)
        self.assertEqual(sp.calls, [])

    def test_errores_de_spotify(self):
        s = search.Search(caido(), Falso())
        with self.assertLogs("spotdl.busqueda", "ERROR"), self.assertRaises(search.Failed) as cm:
            s.preview("https://open.spotify.com/album/21U3vjlzUXb642LW0Ventl")
        self.assertEqual(cm.exception.code, 502)
        self.assertEqual(s.lists, {})  # los errores no se guardan
        gone = Spotify(lists={"playlist": {"data": {"playlistV2": {"__typename": "NotFound"}}}})
        with self.assertRaises(search.Failed) as cm:
            search.Search(gone, Falso()).preview("https://open.spotify.com/playlist/37i9dQZF1DZ06evO2ZpGiQ")
        self.assertEqual(cm.exception.code, 404)
        hold = threading.Event()
        self.addCleanup(hold.set)
        with mock.patch("search.TIMEOUT", 0.2), self.assertLogs("spotdl.busqueda", "WARNING"), self.assertRaises(search.Failed) as cm:
            search.Search(Spotify(hold=hold), Falso()).preview("https://open.spotify.com/album/21U3vjlzUXb642LW0Ventl")
        self.assertEqual(cm.exception.code, 504)


if __name__ == "__main__":
    unittest.main()
