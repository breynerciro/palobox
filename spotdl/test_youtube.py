#!/usr/bin/env python3
"""Pruebas del plan .spotdl armado con los datos de yt-dlp (sin red)."""

import unittest
import unittest.mock

import youtube


class LimpiezaTest(unittest.TestCase):
    def test_quita_el_ruido_de_formato(self):
        casos = {
            "Never Gonna Give You Up (Official Video)": "Never Gonna Give You Up",
            "One More Time [Official Music Video]": "One More Time",
            "Levitating (Lyric Video)": "Levitating",
            "Tití Me Preguntó (Video Oficial)": "Tití Me Preguntó",
            "Canción (Audio)": "Canción",
            "Canción (4K)": "Canción",
            "FN8 ( Video Lyric )": "FN8",  # en otro orden y con espacios
            "POR EL CONTRARIO (Performance Video)": "POR EL CONTRARIO",
            "Canción \u200bcon marca": "Canción con marca",
        }
        for raw, want in casos.items():
            self.assertEqual(youtube.clean(raw), want, raw)

    def test_conserva_otra_version(self):
        for raw in ("Canción (En Vivo)", "Canción (Remastered)", "Canción (Acústico)", "Canción (Live Video)"):
            self.assertEqual(youtube.clean(raw), raw)

    def test_artista_del_canal(self):
        self.assertEqual(youtube.artist_name("Danny Ocean - Topic"), "Danny Ocean")
        self.assertEqual(youtube.artist_name("DannyOceanVEVO"), "DannyOcean")
        self.assertEqual(youtube.artist_name("Danny Ocean"), "Danny Ocean")

    def test_parte_artista_y_cancion(self):
        self.assertEqual(youtube.split_title("Daft Punk - One More Time"), ("Daft Punk", "One More Time"))
        self.assertEqual(youtube.split_title("Canción sin guion"), ("", "Canción sin guion"))
        self.assertEqual(youtube.split_title("AC/DC - Back In Black"), ("AC/DC", "Back In Black"))

    def test_invitados_van_a_los_artistas(self):
        casos = {
            "Luis Fonsi - Despacito ft. Daddy Yankee": ("Despacito", ["Luis Fonsi", "Daddy Yankee"]),
            "Luis Fonsi ft. Daddy Yankee - Despacito": ("Despacito", ["Luis Fonsi", "Daddy Yankee"]),
            "Becky G - Por el Contrario (Performance Video) ft. Ángela Aguilar, Leonardo Aguilar":
                ("Por el Contrario", ["Becky G", "Ángela Aguilar", "Leonardo Aguilar"]),
            "A - Canción (feat. B & C)": ("Canción", ["A", "B", "C"]),
        }
        for raw, want in casos.items():
            self.assertEqual(youtube.names({"title": raw}), want, raw)
        # El track de YouTube Music se deja como Spotify lo nombra.
        self.assertEqual(youtube.names({"track": "Mía (feat. Drake)", "artist": "Bad Bunny"}), ("Mía (feat. Drake)", ["Bad Bunny"]))

    def test_titulo_al_reves_segun_el_canal(self):
        self.assertEqual(youtube.names({"title": "BELLAKEO (Video Oficial) - Peso Pluma, Anitta"}, "Peso Pluma"),
                         ("BELLAKEO", ["Peso Pluma", "Anitta"]))
        self.assertEqual(youtube.names({"title": "Hello - Adele"}, "AdeleVEVO"), ("Hello", ["Adele"]))
        self.assertEqual(youtube.names({"title": "Arcángel - FN8"}, "Arcangel"), ("FN8", ["Arcángel"]))  # sin tildes también
        self.assertEqual(youtube.names({"title": "Daft Punk - Da Funk"}, "Otro Canal"), ("Da Funk", ["Daft Punk"]))

    def test_reintento_segun_el_error(self):
        self.assertFalse(youtube.retryable("ERROR: Video unavailable"))  # no existe: no se repite
        self.assertFalse(youtube.retryable("ERROR: Private video"))
        self.assertFalse(youtube.retryable("ERROR: This video is not available"))
        self.assertFalse(youtube.retryable("ERROR: [youtube] aaaaaaaaaaa: This video is unavailable"))  # yt-dlp 2026.11
        self.assertTrue(youtube.retryable("ERROR: Unable to download webpage: HTTP Error 503"))
        self.assertTrue(youtube.retryable("ERROR: HTTP Error 503: Service Unavailable"))
        self.assertTrue(youtube.retryable("ERROR: Unable to download API page: Failed to resolve 'www.youtube.com'"))
        self.assertTrue(youtube.retryable("ERROR: HTTP Error 403: Forbidden"))


class EntryTest(unittest.TestCase):
    def test_metadatos_de_youtube_music(self):
        info = {
            "id": "dQw4w9WgXcQ", "track": "One More Time", "artist": "Daft Punk", "album": "Discovery",
            "duration": 320, "release_year": 2001, "thumbnail": "https://i.ytimg.com/x.jpg",
            "upload_date": "20010201", "channel_is_verified": True,
        }
        s = youtube.entry(info)
        self.assertEqual((s["name"], s["artist"], s["album_name"]), ("One More Time", "Daft Punk", "Discovery"))
        self.assertEqual((s["tracks_count"], s["track_number"]), (1, 1))
        self.assertEqual((s["year"], s["date"]), (2001, "2001-02-01"))
        self.assertEqual(s["url"], "https://www.youtube.com/watch?v=dQw4w9WgXcQ")
        self.assertEqual(s["download_url"], s["url"])  # spotDL baja ese video, no busca otro
        # Campos que spotDL pide para no volver a Spotify a «reinicializar» la canción.
        for campo in ("genres", "disc_count", "tracks_count", "track_number", "album_id", "album_artist"):
            self.assertIsNotNone(s[campo], campo)

    def test_sin_metadatos_de_musica(self):
        info = {
            "id": "abc", "title": "Daft Punk - One More Time (Official Video)",
            "uploader": "DaftPunkVEVO", "duration": 320, "upload_date": "20010201",
        }
        s = youtube.entry(info)
        self.assertEqual((s["artist"], s["name"]), ("Daft Punk", "One More Time"))
        self.assertEqual(s["album_name"], "One More Time")  # sencillo: su carpeta es la canción

    def test_un_solo_artista_texto(self):
        s = youtube.entry({"id": "abc", "track": "One More Time", "artist": "Daft Punk", "title": "x"})
        self.assertEqual((s["name"], s["artists"]), ("One More Time", ["Daft Punk"]))
        s = youtube.entry({"id": "abc", "track": "One More Time", "artists": "Daft Punk", "title": "x"})
        self.assertEqual(s["artists"], ["Daft Punk"])

    def test_canal_sin_guion_en_el_titulo(self):
        s = youtube.entry({"id": "abc", "title": "Mix del verano (Official Audio)", "uploader": "Canal", "duration": 90})
        self.assertEqual((s["artist"], s["name"]), ("Canal", "Mix del verano"))

    def test_playlist_con_privadas(self):
        info = {
            "_type": "playlist", "title": "Mix de prueba", "uploader": "Canal",
            "entries": [
                {"id": "aaaaaaaaaaa", "title": "Daft Punk - One More Time", "duration": 320},
                {"id": "bbbbbbbbbbb", "title": "Deleted video", "is_available": False},
                {"id": "ccccccccccc", "title": "Dua Lipa - Levitating", "duration": 203},
            ],
        }
        title, songs, gone = youtube.plan(info)
        self.assertEqual((title, gone), ("Mix de prueba", 1))
        self.assertEqual([s["name"] for s in songs], ["One More Time", "Levitating"])
        self.assertEqual([s["track_number"] for s in songs], [1, 2])
        self.assertEqual([s["tracks_count"] for s in songs], [2, 2])
        self.assertEqual([s["list_position"] for s in songs], [1, 2])

    def test_portada_siempre_jpg(self):
        # yt-dlp prefiere la WebP, que la app no puede leer dentro del M4A: se pide la JPG del mismo video.
        info = {"id": "Fo89b8zAIE4", "title": "A - B", "thumbnail": "https://i.ytimg.com/vi_webp/Fo89b8zAIE4/maxresdefault.webp"}
        self.assertEqual(youtube.entry(info)["cover_url"], "https://i.ytimg.com/vi/Fo89b8zAIE4/hqdefault.jpg")
        vistas = []

        class Resp:
            status = 200
            def __enter__(self): return self
            def __exit__(self, *a): return False

        def abrir(req, timeout=0):
            vistas.append(req.full_url)
            if "maxres" in req.full_url:
                raise OSError("404")
            return Resp()

        with unittest.mock.patch("urllib.request.urlopen", abrir):
            self.assertEqual(youtube.best_cover("abc"), "https://i.ytimg.com/vi/abc/sddefault.jpg")
        self.assertEqual(len(vistas), 2)

    def test_album_de_youtube_music_y_repetidas(self):
        info = {
            "_type": "playlist", "id": "OLAK5uy_mO0MfJBBIK7oDGPcvfjsZE-RP85HfG3Bk", "title": "Da Funk",
            "entries": [
                {"id": "PwILkY9gRrc", "title": "Daft Punk - Da Funk (Official Audio)", "channel": "Daft Punk"},
                {"id": "JwdZy7OExlY", "title": "Musique", "channel": "Daft Punk"},
                {"id": "PwILkY9gRrc", "title": "Daft Punk - Da Funk (Official Audio)", "channel": "Daft Punk"},
            ],
        }
        title, songs, gone = youtube.plan(info)
        self.assertEqual(([s["name"] for s in songs], gone), (["Da Funk", "Musique"], 0))
        self.assertEqual({(s["album_name"], s["album_artist"], s["album_type"]) for s in songs}, {("Da Funk", "Daft Punk", "album")})
        self.assertEqual([(s["track_number"], s["tracks_count"]) for s in songs], [(1, 2), (2, 2)])
        # Una lista cualquiera (PL…) no es un álbum: cada canción va como sencillo.
        info["id"] = "PL1234567890abcdef"
        self.assertEqual([s["album_name"] for s in youtube.plan(info)[1]], ["Da Funk", "Musique"])

    def test_solo_musica(self):
        self.assertTrue(youtube.music({"categories": ["Music"]}))
        self.assertFalse(youtube.music({"categories": ["Education"]}))
        self.assertTrue(youtube.music({"categories": ["People & Blogs"], "track": "Canción"}))  # YouTube Music la tiene
        self.assertTrue(youtube.music({"categories": ["Entertainment"], "channel": "Daft Punk - Topic"}))
        self.assertTrue(youtube.music({"id": "abc", "title": "x"}))  # lista plana: sin categorías no se sabe aún
        with self.assertRaises(youtube.NotMusic) as e:
            youtube.plan({"id": "abc", "title": "Qué es una red neuronal (4K)", "categories": ["Education"]})
        self.assertEqual(str(e.exception), "Qué es una red neuronal")
        self.assertEqual(len(youtube.plan({"id": "abc", "title": "A - B", "categories": ["Music"]})[1]), 1)

    def test_video_suelto(self):
        title, songs, gone = youtube.plan({"id": "abc", "title": "Daft Punk - One More Time", "uploader": "Daft Punk"})
        self.assertEqual((title, gone, len(songs)), ("Daft Punk - One More Time", 0, 1))

    def test_directo_y_vacio_no(self):
        for info in (
            {"id": "abc", "title": "Concierto", "is_live": True},
            {"id": "abc", "title": "Concierto", "live_status": "is_upcoming"},
            {"id": "abc"},
            {},
        ):
            with self.assertRaises(youtube.Unavailable, msg=info):
                youtube.plan(info)

    def test_argv(self):
        self.assertEqual(
            youtube.fetch_argv("yt-dlp", "https://www.youtube.com/watch?v=x", "/tmp/c.txt"),
            ["yt-dlp", "--dump-single-json", "--no-warnings", "--no-progress", "-f", youtube.AUDIO, "--cookies", "/tmp/c.txt",
             "https://www.youtube.com/watch?v=x"],
        )
        self.assertIn("--flat-playlist", youtube.fetch_argv("yt-dlp", "https://www.youtube.com/playlist?list=PL1234567890abcdef"))
        self.assertIn(youtube.AUDIO, youtube.fetch_argv("yt-dlp", "https://www.youtube.com/watch?v=x"))
        corta = youtube.fetch_argv("yt-dlp", "https://www.youtube.com/watch?v=x", lean=True)
        self.assertEqual(corta[4:8], ["-f", "234", "--extractor-args", "youtube:player_client=visionos"])
        self.assertNotIn("--extractor-args", youtube.fetch_argv("yt-dlp", "https://www.youtube.com/playlist?list=PL1234567890abcdef", lean=True))


if __name__ == "__main__":
    unittest.main()
