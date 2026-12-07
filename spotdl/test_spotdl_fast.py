#!/usr/bin/env python3
"""Pruebas de spotdl_fast: caché y fuentes oficiales."""

import dataclasses
import json
import os
import tempfile
import threading
import time
import unittest

import results
import spotdl_fast


class CacheTest(unittest.TestCase):
    """spotdl_fast: el álbum y el artista se piden una sola vez por proceso."""

    def test_recuerda_por_clave(self):
        calls = []

        def album(_self, key, *args, **kwargs):
            calls.append((key, args, kwargs))
            time.sleep(0.05)
            return {"id": key, "tracks": []}

        fast = spotdl_fast.cached(album)
        got = []
        hilos = [threading.Thread(target=lambda: got.append(fast(None, "a"))) for _ in range(4)]
        for h in hilos:
            h.start()
        for h in hilos:
            h.join()
        self.assertEqual(len(calls), 1)  # cuatro hilos, una sola consulta
        got[0]["tracks"].append("x")  # cada quien recibe su copia
        self.assertEqual(fast(None, "a"), {"id": "a", "tracks": []})
        fast(None, "b")
        fast(None, "a", limit=50)  # con más argumentos no se guarda
        self.assertEqual([c[0] for c in calls], ["a", "b", "a"])

    def test_la_sesion_pasa_al_cliente_siguiente(self):
        """Cada consulta a Spotify crea un cliente; lo que uno averigua (sesión, tokens) le queda al siguiente."""
        sesiones = []

        class Cliente:
            token = None

            def abrir(self):
                sesiones.append(1)
                self.token = f"token-{len(sesiones)}"

            def consultar(self):
                if self.token is None:
                    self.abrir()
                return self.token

        Cliente.abrir = spotdl_fast.shared(Cliente.abrir, ("token",))
        self.assertEqual([Cliente().consultar() for _ in range(3)], ["token-1"] * 3)
        self.assertEqual(len(sesiones), 1)  # tres clientes, una sola sesión
        viejo = Cliente()
        viejo.token = None  # venció: ese cliente la renueva y los siguientes reciben la nueva
        self.assertEqual(viejo.consultar(), "token-2")
        self.assertEqual(Cliente().consultar(), "token-2")

    def test_solo_musica_en_enlaces_de_youtube(self):
        import youtube

        class Yo:  # el AudioProvider: baja con los datos que ya se pidieron
            class audio_handler:
                @staticmethod
                def process_ie_result(data, download):
                    return {**data, "bajado": download}

        pedidos = []

        def consultar(_self, url, download=False):
            pedidos.append((url, download))
            return {"categories": ["Education"] if "charla" in url else ["Music"], "channel": "Canal"}

        meta = spotdl_fast.only_music(consultar, ValueError, youtube.music)
        with self.assertRaises(ValueError) as e:
            meta(Yo(), "https://www.youtube.com/watch?v=charla", download=True)
        self.assertTrue(str(e.exception).startswith("Not music"))
        self.assertTrue(results.permanent("AudioProviderError", str(e.exception)))  # no se reintenta
        self.assertEqual(pedidos, [("https://www.youtube.com/watch?v=charla", False)])  # sin bajar el audio
        self.assertTrue(meta(Yo(), "https://www.youtube.com/watch?v=cancion", download=True)["bajado"])
        self.assertEqual(pedidos[1:], [("https://www.youtube.com/watch?v=cancion", False)])  # una sola consulta

    def test_datos_ya_pedidos_no_se_consultan_otra_vez(self):
        import youtube

        class Yo:
            class audio_handler:
                falla = False

                @classmethod
                def process_ie_result(cls, data, download):
                    if cls.falla:
                        raise OSError("403")
                    return {**data, "bajado": download}

        pedidos = []

        def consultar(_self, url, download=False):
            pedidos.append(download)
            return {"categories": ["Music"], "id": "abc", "fresco": True}

        url = "https://www.youtube.com/watch?v=abc"
        with tempfile.TemporaryDirectory() as tmp:
            path = os.path.join(tmp, "i.json")
            with open(path, "w", encoding="utf-8") as f:
                json.dump({"id": "abc", "categories": ["Music"]}, f)
            self.assertEqual(spotdl_fast.preloaded(os.path.join(tmp, "no-hay")), {})
            self.assertEqual(spotdl_fast.preloaded(""), {})
            meta = spotdl_fast.only_music(consultar, ValueError, youtube.music, spotdl_fast.preloaded(path))
            self.assertTrue(meta(Yo(), url, download=True)["bajado"])
            self.assertEqual(pedidos, [])  # ni una consulta
            self.assertTrue(meta(Yo(), url, download=True)["fresco"])  # solo sirven una vez: luego, lo de siempre
            # Si con ellos no baja (enlace vencido), el camino de siempre.
            Yo.audio_handler.falla, pedidos[:] = True, []
            meta = spotdl_fast.only_music(consultar, ValueError, youtube.music, spotdl_fast.preloaded(path))
            self.assertTrue(meta(Yo(), url, download=True)["fresco"])
            self.assertEqual(pedidos, [True])

    def test_consulta_rapida_con_respaldo(self):
        class Rapido:
            def __init__(self, out):
                self.out = out

            def extract_info(self, url, download):
                if isinstance(self.out, Exception):
                    raise self.out
                return self.out

        class Yo:
            class audio_handler:
                @staticmethod
                def process_ie_result(data, download):
                    return {**data, "bajado": download}

        lento = lambda _s, url, download=False: {"de": "siempre", "download": download}
        for out, de in (({"de": "rápido"}, "rápido"), (None, "siempre"), (OSError("sin formato 234"), "siempre")):
            creados = []
            yo = Yo()
            meta = spotdl_fast.quick(lento, lambda handler: creados.append(handler) or Rapido(out))
            self.assertEqual(meta(yo, "u", True)["de"], de)
            self.assertEqual(meta(yo, "u").get("bajado"), None)
            self.assertEqual(creados, [Yo.audio_handler])  # se arma una sola vez por proveedor
        self.assertTrue(spotdl_fast.quick(lento, lambda _h: Rapido({"de": "rápido"}))(Yo(), "u", True)["bajado"])

    def test_hls_queda_como_m4a(self):
        with tempfile.TemporaryDirectory() as tmp:
            meta = spotdl_fast.remuxed(lambda _s, _u, download=False: {"id": "abc", "ext": "mp4"}, lambda: tmp)
            self.assertEqual(meta(None, "u", True)["ext"], "mp4")  # no hay M4A: no se toca
            open(os.path.join(tmp, "abc.m4a"), "w").close()
            self.assertEqual(meta(None, "u", True)["ext"], "m4a")
            self.assertEqual(meta(None, "u", False)["ext"], "mp4")  # sin descarga no hay archivo que nombrar

    def test_sesion_de_spotify_guardada(self):
        class Cliente:
            pass

        with tempfile.TemporaryDirectory() as tmp:
            path = os.path.join(tmp, "s.json")
            self.assertFalse(spotdl_fast.restore(Cliente, path))  # nada guardado
            spotdl_fast.remember(Cliente, path)  # incompleta: no se guarda
            self.assertEqual(spotdl_fast.kept(path), {})
            for name in spotdl_fast.SESSION:
                setattr(Cliente, name, "x")
            Cliente.access_token_expires_at_ms = 1_000_000 * 1000
            spotdl_fast.remember(Cliente, path)

            class Otro:
                pass

            self.assertFalse(spotdl_fast.restore(Otro, path, now=1_000_000 - 60))  # le queda un minuto: no
            self.assertTrue(spotdl_fast.restore(Otro, path, now=1_000_000 - 600))
            self.assertEqual(Otro.access_token, "x")
            # Los identificadores de consulta: uno por nombre, y vencen.
            pedidos = []
            hash_ = spotdl_fast.stored(lambda _s, name: pedidos.append(name) or "h-" + name, path=path)
            self.assertEqual([hash_(None, "getTrack"), hash_(None, "getTrack"), hash_(None, "getAlbum")], ["h-getTrack", "h-getTrack", "h-getAlbum"])
            self.assertEqual(pedidos, ["getTrack", "getAlbum"])
            self.assertEqual(spotdl_fast.stored(lambda _s, name: "nuevo", ttl=0, path=path)(None, "getTrack"), "nuevo")
            self.assertTrue(spotdl_fast.restore(Otro, path, now=1_000_000 - 600))  # guardar hashes no pisa la sesión
            with open(path, "w", encoding="utf-8") as f:
                f.write("{dañado")
            self.assertEqual(spotdl_fast.kept(path), {})

    def test_artista_y_album_se_adelantan(self):
        pedidos, listo = [], threading.Barrier(3)

        class Spotify:
            def artist(self, key):
                pedidos.append(("artista", key))
                listo.wait(2)

            def album(self, key):
                pedidos.append(("album", key))
                listo.wait(2)

        track = spotdl_fast.ahead(lambda _s, key: {"artists": [{"id": "a1"}], "album": {"id": "b1"}} if key == "ok" else {})
        self.assertEqual(track(Spotify(), "raro"), {})  # sin artista ni álbum: nada que adelantar
        track(Spotify(), "ok")
        listo.wait(2)  # las dos consultas corren a la vez
        self.assertEqual(sorted(pedidos), [("album", "b1"), ("artista", "a1")])

    def test_reproducciones_de_la_busqueda(self):
        casos = {"3,7 Mrd.": 3_700_000_000, "165 Mio.": 165_000_000, "12.321 Wiedergaben": 12321, "298 Tsd.": 298_000,
                 "3.7B": 3_700_000_000, "298K": 298_000, "1.2M views": 1_200_000, "": 0, None: 0, "muchas": 0}
        for texto, n in casos.items():
            self.assertEqual(spotdl_fast.plays(texto), n, texto)

        @dataclasses.dataclass(frozen=True)
        class Resultado:
            result_id: str
            views: int = 0

        buscar = spotdl_fast.note_views(lambda _s: [{"videoId": "v1", "views": "165 Mio."}, {"videoId": "v2"}, {"browseId": "x"}])
        buscar(None)
        resultados = spotdl_fast.with_views(lambda _s: [Resultado("v1"), Resultado("v2"), Resultado("v1", 7)])(None)
        self.assertEqual([r.views for r in resultados], [165_000_000, 0, 7])  # lo que ya traía no se pisa

    def test_busquedas_a_la_vez(self):
        juntas, pedidas = threading.Barrier(3), []

        def buscar(_cliente, term, **options):
            pedidas.append((term, options))
            if term == "falla":
                raise OSError("sin red")
            juntas.wait(2)  # solo pasa si las tres corren a la vez
            return [term, options]

        recoger = spotdl_fast.collected(buscar)

        class Proveedor:
            client = None

        def spotdl(self, _song):  # las pide una tras otra, y no necesita la última
            return [recoger(self.client, "isrc"), recoger(self.client, "a - b", filter="songs")]

        plan = lambda _p, _s: [("isrc", {}), ("a - b", {"filter": "songs"}), ("a - b", {"filter": "videos"})]
        self.assertEqual(spotdl_fast.together(spotdl, buscar, plan)(Proveedor(), None), [["isrc", {}], ["a - b", {"filter": "songs"}]])
        self.assertEqual(len(pedidas), 3)  # ninguna se repitió
        self.assertEqual(spotdl_fast.AHEAD, {})  # la que sobró no se queda guardada
        # Un error de la búsqueda adelantada le llega a quien la recoge; y si no se pudo planear, se busca como siempre.
        with self.assertRaises(OSError):
            spotdl_fast.together(lambda s, _c: recoger(s.client, "falla"), buscar, lambda _p, _s: [("falla", {})])(Proveedor(), None)
        self.assertEqual(spotdl_fast.together(lambda s, _c: "url", buscar, lambda _p, _s: 1 / 0)(Proveedor(), None), "url")

    def test_solo_fuentes_oficiales(self):
        self.assertTrue(spotdl_fast.official({"channel": "Carin Leon", "channel_is_verified": True}))
        self.assertTrue(spotdl_fast.official({"channel": "Noiseferatu - Topic"}))  # audio oficial de YouTube Music
        self.assertFalse(spotdl_fast.official({"channel": "AmericaEnlaces"}))  # el karaoke «Tono bajo»
        self.assertFalse(spotdl_fast.official({"channel": None, "channel_is_verified": None}))
        self.assertTrue(spotdl_fast.keep_official({}))  # por defecto se exige
        self.assertFalse(spotdl_fast.keep_official({"SPOTDL_OFFICIAL": "0"}))
        self.assertFalse(spotdl_fast.keep_official({"PALOBOX_EXPLICIT": "1"}))  # enlace de YouTube elegido
        datos = {"channel": "AmericaEnlaces"}
        meta = spotdl_fast.only_official(lambda _self, url, download=False: datos, ValueError)
        with self.assertRaises(ValueError) as e:
            meta(None, "https://www.youtube.com/watch?v=x")
        # Así lo escribe spotDL en --save-errors; el servicio no lo reintenta.
        self.assertTrue(results.permanent("AudioProviderError", str(e.exception)))
        datos["channel_is_verified"] = True
        self.assertEqual(meta(None, "u", True), datos)

    def test_la_descarga_reutiliza_la_consulta(self):
        """El video se consulta para decidir y luego se baja con esos datos, sin pedírselo otra vez a YouTube."""
        consultas, bajadas = [], []

        class Handler:
            falla = False

            def process_ie_result(self, info, download=False):
                if self.falla:
                    raise RuntimeError("enlace vencido")
                bajadas.append((info["id"], download))
                info["bajado"] = True  # yt-dlp escribe sobre lo que recibe: debe ser una copia
                return info

        class Provider:
            audio_handler = Handler()

        def consultar(_self, url, download=False):
            consultas.append((url, download))
            return {"id": url, "channel_is_verified": True}

        meta = spotdl_fast.only_official(consultar, ValueError)
        p = Provider()
        self.assertEqual(meta(p, "a"), {"id": "a", "channel_is_verified": True})
        self.assertTrue(meta(p, "a", True)["bajado"])
        self.assertEqual((consultas, bajadas), ([("a", False)], [("a", True)]))  # una sola consulta a YouTube
        self.assertNotIn("bajado", meta(p, "a"))  # lo recordado quedó intacto
        Handler.falla = True  # con los datos guardados no baja: se consulta de nuevo, como antes
        self.assertEqual(meta(p, "a", True), {"id": "a", "channel_is_verified": True})
        self.assertEqual(consultas[-1], ("a", True))
        meta(p, "b", True)  # un video que nunca se consultó antes
        self.assertEqual(consultas[-1], ("b", True))

    def test_lo_recordado_tiene_tope(self):
        """Los datos de un video pesan cientos de KB: la descarga se los lleva y solo quedan los últimos."""
        consultas = []

        class Handler:
            def process_ie_result(self, info, download=False):
                return info

        class Provider:
            audio_handler = Handler()

        def consultar(_self, url, download=False):
            consultas.append((url, download))
            return {"id": url, "channel_is_verified": True}

        meta = spotdl_fast.only_official(consultar, ValueError)
        p = Provider()
        for i in range(40):
            meta(p, f"v{i}")
        del consultas[:]
        meta(p, "v39", True)  # reciente: se baja con lo recordado
        self.assertEqual(consultas, [])
        meta(p, "v39", True)  # la descarga se lo llevó
        meta(p, "v0", True)  # la más vieja ya salió por el tope
        self.assertEqual(consultas, [("v39", True), ("v0", True)])

    def test_segunda_oportunidad(self):
        # Lo que devuelve YouTube al buscar «La Típica» de Alcolirykoz (el álbum dura 162 s).
        vistos = [
            {"id": "fan", "title": "La Típica- Alcolirykoz (Letra)", "channel": "Pineda.715", "duration": 162},
            {"id": "vivo", "title": "AlcolirykoZ - La típica (en vivo) Diciembre 2022", "channel": "AlcolirykoZ", "channel_is_verified": True, "duration": 285},
            {"id": "oficial", "title": "Alcolirykoz - La Típica (Prod. El Arkeólogo)", "channel": "AlcolirykoZ", "channel_is_verified": True, "duration": 197},
            {"id": "otra", "title": "AlcolirykoZ & Armando Hernandez - El Remate", "channel": "AlcolirykoZ", "channel_is_verified": True, "duration": 160},
            {"id": "reaccion", "title": "Alcolirykoz - La Típica // Reacción", "channel": "Disgusting Oficial", "channel_is_verified": True, "duration": 165},
        ]
        url = "https://www.youtube.com/watch?v="
        # Ni el fan (sin verificar), ni otra canción, ni la reacción de otro canal: la oficial más parecida en duración.
        self.assertEqual(spotdl_fast.pick_official(vistos, "La Típica (2.018)", ["Alcolirykoz"], 162), url + "oficial")
        self.assertEqual(spotdl_fast.pick_official(vistos, "Tú", ["Carín León"], 247), None)
        self.assertEqual(spotdl_fast.pick_official(None, "x", ["y"], 1), None)

        class Song:
            pass

        class Provider:
            def get_download_metadata(self, u):
                if u == "fan":
                    raise ValueError("Unofficial source: Pineda.715 - fan")
                if u == "caido":
                    raise ValueError("YT-DLP download error")

        buscar = {"elige": "fan"}
        search = spotdl_fast.second_chance(lambda _self, _song: buscar["elige"], lambda _song: buscar.get("oficial"))
        spotdl_fast.allowed.clear()
        self.assertEqual(search(Provider(), Song()), "fan")  # no hay oficial: queda la de spotDL, y se podrá bajar
        self.assertEqual(spotdl_fast.allowed, {"fan"})
        meta = spotdl_fast.only_official(lambda _self, u, download=False: {"channel": "Pineda.715"}, ValueError)
        self.assertEqual(meta(None, "fan"), {"channel": "Pineda.715"})  # aceptada por falta de oficial
        with self.assertRaises(ValueError):
            meta(None, "otro-fan")  # las demás siguen exigiendo fuente oficial
        spotdl_fast.allowed.clear()
        buscar["oficial"] = "oficial"
        self.assertEqual(search(Provider(), Song()), "oficial")
        self.assertIn("oficial", spotdl_fast.allowed)  # la del canal del artista no se vuelve a poner en duda
        buscar["elige"] = None
        self.assertEqual(search(Provider(), Song()), "oficial")  # spotDL no encontró nada
        buscar["elige"] = "bien"
        self.assertEqual(search(Provider(), Song()), "bien")  # lo oficial no se toca
        buscar["elige"] = "caido"
        self.assertEqual(search(Provider(), Song()), "caido")  # un fallo de red no es motivo para cambiar de video

        # spotDL pide datos de los candidatos mientras busca: el rechazo puede salir de su propia búsqueda.
        def rota(_self, _song):
            raise ValueError("Unofficial source: Rap Metafora - x")

        self.assertEqual(spotdl_fast.second_chance(rota, lambda _song: "oficial")(Provider(), Song()), "oficial")
        with self.assertRaises(ValueError):  # sin oficial y sin nada que elegir: sigue fallando
            spotdl_fast.second_chance(rota, lambda _song: None)(Provider(), Song())

        # Sin oficial, la búsqueda de spotDL se repite sin el filtro y lo que elija queda aceptado.
        def filtrada(_self, _song):
            if not getattr(spotdl_fast.relaxed, "on", False):
                raise ValueError("Unofficial source: Vibra Latina - x")
            return "la-de-spotdl"

        self.assertEqual(spotdl_fast.second_chance(filtrada, lambda _song: None)(Provider(), Song()), "la-de-spotdl")
        self.assertIn("la-de-spotdl", spotdl_fast.allowed)
        self.assertFalse(spotdl_fast.relaxed.on)  # el filtro vuelve a quedar puesto para la siguiente canción
        spotdl_fast.allowed.clear()

        def sin_red(_self, _song):
            raise OSError("sin red")

        with self.assertRaises(OSError):  # un fallo de la búsqueda no se disfraza
            spotdl_fast.second_chance(sin_red, lambda _song: "oficial")(Provider(), Song())

    def test_titulo_sin_letras_latinas(self):
        bts = [{"id": "dyn", "title": "BTS (방탄소년단) 'Dynamite' Official MV", "channel": "HYBE LABELS", "channel_is_verified": True, "duration": 199},
               {"id": "bom", "title": "BTS (방탄소년단) '봄날 (Spring Day)' Official MV", "channel": "HYBE LABELS", "channel_is_verified": True, "duration": 285}]
        url = "https://www.youtube.com/watch?v="
        # Antes «봄날» quedaba vacío y cualquier título lo «contenía»: se colaba Dynamite.
        self.assertEqual(spotdl_fast.pick_official(bts, "봄날", ["HYBE LABELS"], 199), url + "bom")
        self.assertIsNone(spotdl_fast.pick_official(bts[:1], "봄날", ["HYBE LABELS"], 199))
        self.assertIsNone(spotdl_fast.pick_official(bts, "!!!", ["HYBE LABELS"], 199))  # sin nada comparable


if __name__ == "__main__":
    unittest.main()
