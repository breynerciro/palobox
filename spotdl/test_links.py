#!/usr/bin/env python3
"""Pruebas de los enlaces aceptados y de cómo se clasifican."""

import unittest

import links


class CleanUrlTest(unittest.TestCase):
    def test_spotify_sigue_igual(self):
        self.assertEqual(
            links.clean_url(" https://open.spotify.com/intl-es/track/4uLU6hMCjMI75M1A2tKUQC?si=abc "),
            "https://open.spotify.com/track/4uLU6hMCjMI75M1A2tKUQC",
        )

    def test_youtube(self):
        casos = {
            "https://youtu.be/dQw4w9WgXcQ?si=x": "https://www.youtube.com/watch?v=dQw4w9WgXcQ",
            "https://YouTube.com/watch?v=dQw4w9WgXcQ&t=42": "https://www.youtube.com/watch?v=dQw4w9WgXcQ",
            "https://m.youtube.com/watch?v=dQw4w9WgXcQ": "https://www.youtube.com/watch?v=dQw4w9WgXcQ",
            "https://music.youtube.com/watch?v=dQw4w9WgXcQ": "https://www.youtube.com/watch?v=dQw4w9WgXcQ",
            "https://www.youtube.com/watch?v=dQw4w9WgXcQ&list=PL1234567890abcdef": "https://www.youtube.com/watch?v=dQw4w9WgXcQ",
            "https://music.youtube.com/watch?list=OLAK5uy_abcdefghijklmnop": "https://www.youtube.com/playlist?list=OLAK5uy_abcdefghijklmnop",
            "https://www.youtube.com/playlist?list=PL1234567890abcdef&si=x": "https://www.youtube.com/playlist?list=PL1234567890abcdef",
        }
        for raw, want in casos.items():
            self.assertEqual(links.clean_url(raw), want, raw)

    def test_rechaza(self):
        for raw in (
            None, "", 123,
            "https://www.youtube.com/shorts/dQw4w9WgXcQ",
            "https://www.youtube.com/live/dQw4w9WgXcQ",
            "https://www.youtube.com/embed/dQw4w9WgXcQ",
            "https://www.youtube.com/watch?v=corto",
            "https://www.youtube.com/playlist?list=corta",
            "https://youtube.com.evil.example/watch?v=dQw4w9WgXcQ",
            "https://open.spotify.com.evil.example/track/4uLU6hMCjMI75M1A2tKUQC",
        ):
            self.assertIsNone(links.clean_url(raw), repr(raw))


class ClasificacionTest(unittest.TestCase):
    def test_youtube(self):
        self.assertTrue(links.youtube("https://www.youtube.com/watch?v=dQw4w9WgXcQ"))
        self.assertTrue(links.youtube("https://www.youtube.com/playlist?list=PL1234567890abcdef"))
        self.assertFalse(links.youtube("https://open.spotify.com/track/4uLU6hMCjMI75M1A2tKUQC"))

    def test_cancion_suelta(self):
        self.assertTrue(links.single("https://open.spotify.com/track/4uLU6hMCjMI75M1A2tKUQC"))
        self.assertTrue(links.single("https://www.youtube.com/watch?v=dQw4w9WgXcQ"))
        self.assertFalse(links.single("https://open.spotify.com/album/1ATL5GLyefJaxhQzSPVrLX"))
        self.assertFalse(links.single("https://www.youtube.com/playlist?list=PL1234567890abcdef"))


if __name__ == "__main__":
    unittest.main()
