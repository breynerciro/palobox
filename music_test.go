package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// musicSetup crea una biblioteca sin etiquetas (en las pruebas no hay ffprobe) y dos usuarios con sesión.
func musicSetup(t *testing.T) (a *app, data string, ana, luis client) {
	data = t.TempDir()
	a, err := open(data)
	if err != nil {
		t.Fatal(err)
	}
	for rel, body := range map[string]string{
		"Niña Pastori/Cañaílla/01 - Tú me camelas.mp3": "a",
		"Niña Pastori/Cañaílla/02 - Cai.mp3":           "b",
		"Niña Pastori/Cañaílla/notas.txt":              "privado",
		"Niña Pastori/Joyas/1. Amor de San Juan.flac":  "c",
		"Juanes/Un día normal/A Dios le pido.mp3":      "d",
		"suelta.mp3":    "e",
		".oculta/x.mp3": "f",
	} {
		p := filepath.Join(data, "media", "musica", filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(body), 0o644)
	}
	os.MkdirAll(filepath.Join(data, "ana", "archivos"), 0o755)
	os.WriteFile(filepath.Join(data, "ana", "archivos", "x.mp3"), []byte("privado"), 0o644)
	srv := httptest.NewServer(a.routes())
	t.Cleanup(srv.Close)
	for _, n := range []string{"ana", "luis"} {
		if err := a.auth.AddUser(n, "clave-segura"); err != nil {
			t.Fatal(err)
		}
	}
	newClient := func(name string) client {
		jar, _ := cookiejar.New(nil)
		c := client{t, srv.URL, &http.Client{Jar: jar}}
		if c.login(name, "clave-segura") != 200 {
			t.Fatal("login")
		}
		return c
	}
	return a, data, newClient("ana"), newClient("luis")
}

// titles devuelve los títulos de una lista de pistas en JSON, separados por "|".
func titles(v any) string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(map[string]any)["title"].(string))
	}
	return strings.Join(out, "|")
}

func TestIndiceYBusqueda(t *testing.T) {
	a, data, ana, _ := musicSetup(t)
	if code, _, _ := (client{t, ana.base, &http.Client{}}).do("GET", "/api/music", nil); code != 401 {
		t.Fatalf("sin sesión debe dar 401: %d", code)
	}
	code, m, raw := ana.do("GET", "/api/music?catalog=1", nil)
	_, cat, craw := ana.do("GET", fmt.Sprint("/api/music/catalog?v=", m["catalog"]), nil)
	if code != 200 || len(cat["albums"].([]any)) != 4 || len(cat["artists"].([]any)) != 2 {
		t.Fatalf("biblioteca: %d %s %s", code, raw, craw)
	}
	if s := string(raw) + string(craw); strings.Contains(s, "oculta") || strings.Contains(s, "notas") {
		t.Fatalf("el índice solo lleva audio visible: %s", s)
	}

	// Sin etiquetas, título, número, álbum y artista salen de la ruta.
	_, m, raw = ana.do("GET", "/api/music/album?path="+"Ni%C3%B1a%20Pastori/Ca%C3%B1a%C3%ADlla", nil)
	if m["name"] != "Cañaílla" || m["artist"] != "Niña Pastori" || titles(m["tracks"]) != "Tú me camelas|Cai" {
		t.Fatalf("álbum: %s", raw)
	}
	if tr := m["tracks"].([]any)[1].(map[string]any); tr["num"] != float64(2) || tr["artistPath"] != "Niña Pastori" {
		t.Fatalf("pista: %v", tr)
	}
	if code, _, _ := ana.do("GET", "/api/music/album?path=No%20existe", nil); code != 404 {
		t.Fatalf("álbum inexistente: %d", code)
	}
	_, m, raw = ana.do("GET", "/api/music/artist?path=Ni%C3%B1a%20Pastori", nil)
	if len(m["albums"].([]any)) != 2 || len(m["tracks"].([]any)) != 3 || len(m["popular"].([]any)) != 3 {
		t.Fatalf("artista: %s", raw)
	}

	// Búsqueda: sin tildes ni mayúsculas, por título, álbum o artista, y con varias palabras.
	for q, want := range map[string]string{"tu%20me": "Tú me camelas", "NINA%20cai": "Cai", "dia%20normal": "A Dios le pido", "100%25": "", "_": ""} {
		_, m, raw = ana.do("GET", "/api/music/search?q="+q, nil)
		if got := titles(m["tracks"]); got != want {
			t.Fatalf("buscar %q: %q, quiero %q (%s)", q, got, want, raw)
		}
	}
	_, m, raw = ana.do("GET", "/api/music/search?q=pastori", nil)
	if len(m["artists"].([]any)) != 1 || len(m["albums"].([]any)) != 2 || len(m["tracks"].([]any)) != 3 {
		t.Fatalf("buscar artista: %s", raw)
	}

	// El índice sigue al disco: lo borrado desaparece y lo cambiado se vuelve a leer.
	os.Remove(filepath.Join(data, "media", "musica", "Juanes", "Un día normal", "A Dios le pido.mp3"))
	os.WriteFile(filepath.Join(data, "media", "musica", "Juanes", "Un día normal", "La paga.mp3"), []byte("nueva"), 0o644)
	a.music.Reindex()
	_, m, raw = ana.do("GET", "/api/music/search?q=juanes", nil)
	if titles(m["tracks"]) != "La paga" {
		t.Fatalf("índice desactualizado: %s", raw)
	}
}

func TestMeGustaEHistorial(t *testing.T) {
	a, _, ana, luis := musicSetup(t)
	cai := "Ni%C3%B1a%20Pastori/Ca%C3%B1a%C3%ADlla/02%20-%20Cai.mp3"
	for _, p := range []string{cai, "Juanes/Un%20d%C3%ADa%20normal/A%20Dios%20le%20pido.mp3", cai} { // repetir no duplica
		if code, _, raw := ana.do("PUT", "/api/music/likes?path="+p, nil); code != 200 {
			t.Fatalf("me gusta: %d %s", code, raw)
		}
	}
	_, _, raw := ana.do("GET", "/api/music/likes", nil)
	var liked []any
	json.Unmarshal(raw, &liked)
	if titles(liked) != "A Dios le pido|Cai" {
		t.Fatalf("me gusta, lo más reciente primero: %s", raw)
	}
	// Solo se guardan pistas reales de la biblioteca, en su ruta exacta.
	for _, p := range []string{
		"../../ana/archivos/x.mp3", // fuera de la biblioteca
		"Juanes/../Juanes/Un%20d%C3%ADa%20normal/A%20Dios%20le%20pido.mp3", // con ".."
		"/suelta.mp3", // no canónica
		"Ni%C3%B1a%20Pastori/Ca%C3%B1a%C3%ADlla/notas.txt", // no es audio
		"Juanes", // carpeta
		"no-existe.mp3",
		"",
	} {
		if code, _, _ := ana.do("PUT", "/api/music/likes?path="+p, nil); code != 404 {
			t.Fatalf("me gusta a %q debe dar 404, dio %d", p, code)
		}
		if code, _, _ := ana.do("POST", "/api/music/plays", mustJSON(map[string]string{"path": strings.ReplaceAll(p, "%20", " ")})); code != 404 {
			t.Fatalf("escucha de %q debe dar 404, dio %d", p, code)
		}
	}
	// Cada usuario tiene los suyos.
	_, m, _ := luis.do("GET", "/api/music?catalog=1", nil)
	if len(m["likes"].([]any)) != 0 {
		t.Fatalf("luis no ha marcado nada: %v", m["likes"])
	}
	luis.do("DELETE", "/api/music/likes?path="+cai, nil)
	if _, m, _ = ana.do("GET", "/api/music?catalog=1", nil); len(m["likes"].([]any)) != 2 {
		t.Fatalf("luis no puede quitar los de ana: %v", m["likes"])
	}
	ana.do("DELETE", "/api/music/likes?path="+cai, nil)
	if _, m, _ = ana.do("GET", "/api/music?catalog=1", nil); len(m["likes"].([]any)) != 1 {
		t.Fatalf("quitar me gusta: %v", m["likes"])
	}

	// Una playlist de Spotify recién descargada queda a quien la pidió, en orden y una sola vez por trabajo.
	a.music.ImportPlaylist("ana", "trabajo1", "De Spotify", []string{"suelta.mp3", "Niña Pastori/Joyas/1. Amor de San Juan.flac", "no-existe.mp3"})
	a.music.ImportPlaylist("ana", "trabajo1", "De Spotify", []string{"suelta.mp3"})
	a.music.ImportPlaylist("ana", "trabajo2", "De Spotify", []string{"suelta.mp3", "Niña Pastori/Cañaílla/02 - Cai.mp3"}) // la misma, pedida otra vez: se completa
	_, m, raw = ana.do("GET", "/api/music?catalog=1", nil)
	var sp map[string]any
	for _, x := range m["playlists"].([]any) {
		if p := x.(map[string]any); p["name"] == "De Spotify" {
			if sp != nil {
				t.Fatalf("playlist de Spotify duplicada: %s", raw)
			}
			sp = p
		}
	}
	if sp == nil {
		t.Fatalf("falta la playlist de Spotify: %s", raw)
	}
	if _, m, raw = ana.do("GET", fmt.Sprintf("/api/music/playlists/%v", sp["id"]), nil); titles(m["tracks"]) != "suelta|Amor de San Juan|Cai" {
		t.Fatalf("canciones de la playlist de Spotify: %s", raw)
	}
	// A otra cuenta no le aparece en su biblioteca: se le ofrece en Inicio, por si la quiere guardar.
	if _, m, raw = luis.do("GET", "/api/music?catalog=1", nil); len(m["playlists"].([]any)) != 0 || len(m["shared"].([]any)) != 1 {
		t.Fatalf("la playlist de ana, para luis: %s", raw)
	}

	// Historial: alimenta lo más escuchado, lo reciente y los populares del artista, por usuario.
	for _, p := range []string{"Niña Pastori/Joyas/1. Amor de San Juan.flac", "suelta.mp3", "Niña Pastori/Joyas/1. Amor de San Juan.flac"} {
		if code, _, raw := ana.do("POST", "/api/music/plays", mustJSON(map[string]string{"path": p})); code != 200 {
			t.Fatalf("escucha: %d %s", code, raw)
		}
		a.music.DB.Exec(`UPDATE plays SET at = at - 31000`) // la misma canción dentro de 30 s no vuelve a contar
	}
	_, m, raw = ana.do("GET", "/api/music?catalog=1", nil)
	if titles(m["top"]) != "Amor de San Juan|suelta" {
		t.Fatalf("lo más escuchado: %s", raw)
	}
	if titles(m["recent"]) != "Amor de San Juan|suelta" { // la última escucha primero, cada canción una vez
		t.Fatalf("escuchado recientemente: %s", raw)
	}
	if len(m["fresh"].([]any)) == 0 {
		t.Fatalf("agregado recientemente: %s", raw)
	}
	for dir, x := range m["mine"].(map[string]any)["albums"].(map[string]any) { // solo los álbumes con algo de ana
		if al := x.(map[string]any); (dir == "Niña Pastori/Joyas") != (al["plays"] == float64(2)) || (al["played"].(float64) > 0) != (al["plays"].(float64) > 0) {
			t.Fatalf("escuchas por álbum: %s %v", dir, al)
		}
	}
	_, m, raw = ana.do("GET", "/api/music/artist?path=Ni%C3%B1a%20Pastori", nil)
	if !strings.HasPrefix(titles(m["popular"]), "Amor de San Juan|") {
		t.Fatalf("populares: %s", raw)
	}
	if _, m, _ = luis.do("GET", "/api/music", nil); len(m["top"].([]any)) != 0 {
		t.Fatalf("el historial de ana no es de luis: %v", m["top"])
	}
	// Resumen del año: sale del mismo historial, por usuario. Los mixes responden aunque la biblioteca no dé para armar uno.
	if _, m, raw = ana.do("GET", "/api/music/summary", nil); m["plays"] != float64(3) || titles(m["topTracks"]) != "Amor de San Juan|suelta" ||
		len(m["topArtists"].([]any)) != 1 || m["topArtists"].([]any)[0].(map[string]any)["plays"] != float64(2) {
		t.Fatalf("resumen del año: %s", raw)
	}
	if _, m, raw = luis.do("GET", "/api/music/summary", nil); m["plays"] != float64(0) {
		t.Fatalf("el resumen de ana no es de luis: %s", raw)
	}
	if code, _, raw := ana.do("GET", "/api/music/mixes", nil); code != 200 || strings.TrimSpace(string(raw)) != "[]" {
		t.Fatalf("mixes: %d %s", code, raw)
	}
}

func TestPlaylists(t *testing.T) {
	ap, data, ana, luis := musicSetup(t)
	for _, body := range []string{`{"name":"  "}`, `{"name":"` + strings.Repeat("x", 101) + `"}`, `no es json`} {
		if code, _, _ := ana.do("POST", "/api/music/playlists", []byte(body)); code != 400 {
			t.Fatalf("nombre inválido %q debe dar 400, dio %d", body, code)
		}
	}
	code, m, raw := ana.do("POST", "/api/music/playlists", []byte(`{"name":" Para el carro "}`))
	if code != 200 || m["name"] != "Para el carro" {
		t.Fatalf("crear: %d %s", code, raw)
	}
	pl := "/api/music/playlists/" + strings.TrimSpace(string(mustJSON(m["id"])))
	a, b, c := "Niña Pastori/Cañaílla/01 - Tú me camelas.mp3", "Niña Pastori/Cañaílla/02 - Cai.mp3", "suelta.mp3"
	for _, p := range []string{a, b, c} {
		if code, m, raw := ana.do("POST", pl+"/tracks", mustJSON(map[string]string{"path": p})); code != 200 || m["added"] != true {
			t.Fatalf("agregar: %d %s", code, raw)
		}
	}
	if _, m, _ := ana.do("POST", pl+"/tracks", mustJSON(map[string]string{"path": a})); m["added"] != false {
		t.Fatal("una pista no entra dos veces")
	}
	for _, p := range []string{"../../ana/archivos/x.mp3", "Juanes/../suelta.mp3", "Niña Pastori/Cañaílla/notas.txt", "Juanes", ""} {
		if code, _, _ := ana.do("POST", pl+"/tracks", mustJSON(map[string]string{"path": p})); code != 404 {
			t.Fatalf("agregar %q debe dar 404, dio %d", p, code)
		}
	}
	order := func(want string) {
		t.Helper()
		_, m, raw := ana.do("GET", pl, nil)
		if titles(m["tracks"]) != want {
			t.Fatalf("orden: %s, quiero %s", raw, want)
		}
	}
	order("Tú me camelas|Cai|suelta")
	if code, _, raw := ana.do("PUT", pl+"/order", mustJSON(map[string]any{"paths": []string{c, a, b}})); code != 200 {
		t.Fatalf("reordenar: %d %s", code, raw)
	}
	order("suelta|Tú me camelas|Cai")
	// Un orden con pistas ajenas a la playlist no cambia nada.
	if code, _, _ := ana.do("PUT", pl+"/order", mustJSON(map[string]any{"paths": []string{b, "Juanes/Un día normal/A Dios le pido.mp3"}})); code != 400 {
		t.Fatalf("orden inválido debe dar 400, dio %d", code)
	}
	order("suelta|Tú me camelas|Cai")
	ana.do("DELETE", pl+"/tracks?path=Ni%C3%B1a%20Pastori/Ca%C3%B1a%C3%ADlla/01%20-%20T%C3%BA%20me%20camelas.mp3", nil)
	ana.do("POST", pl+"/tracks", mustJSON(map[string]string{"path": "Juanes/Un día normal/A Dios le pido.mp3"}))
	order("suelta|Cai|A Dios le pido") // lo nuevo va al final aunque se haya reordenado antes
	if code, _, _ := ana.do("PATCH", pl, []byte(`{"name":"Carretera"}`)); code != 200 {
		t.Fatalf("renombrar: %d", code)
	}
	_, m, raw = ana.do("GET", "/api/music", nil)
	if p := m["playlists"].([]any)[0].(map[string]any); p["name"] != "Carretera" || p["tracks"] != float64(3) || p["cover"] != "" {
		t.Fatalf("lista de playlists: %s", raw)
	}
	if _, m, raw = ana.do("GET", "/api/music/search?q=carre", nil); len(m["playlists"].([]any)) != 1 {
		t.Fatalf("buscar playlist: %s", raw)
	}

	// Una pista que desaparece del disco sale de la lista sin romper la playlist.
	os.Remove(filepath.Join(data, "media", "musica", "suelta.mp3"))
	ap.music.Reindex()
	order("Cai|A Dios le pido")
	if code, _, raw := ana.do("PUT", pl+"/order", mustJSON(map[string]any{"paths": []string{"Juanes/Un día normal/A Dios le pido.mp3", b}})); code != 200 {
		t.Fatalf("reordenar lo visible: %d %s", code, raw)
	}
	order("A Dios le pido|Cai")

	// Pública (así nace): otra cuenta la encuentra, la oye y la guarda en Tu biblioteca, pero no la cambia.
	id := strings.TrimPrefix(pl, "/api/music/playlists/")
	saved := "/api/music/saved?kind=playlist&path=" + id
	if _, m, _ := luis.do("GET", "/api/music", nil); len(m["playlists"].([]any)) != 0 {
		t.Fatalf("sin guardarla no sale en la biblioteca de luis: %v", m["playlists"])
	}
	if _, m, raw := luis.do("GET", "/api/music/search?q=carre", nil); len(m["playlists"].([]any)) != 1 || m["playlists"].([]any)[0].(map[string]any)["owner"] != "ana" {
		t.Fatalf("luis debe encontrar la playlist pública de ana: %s", raw)
	}
	if code, m, raw := luis.do("GET", pl, nil); code != 200 || m["mine"] != false || m["owner"] != "ana" || len(m["tracks"].([]any)) != 2 {
		t.Fatalf("luis debe poder abrirla: %d %s", code, raw)
	}
	if code, _, _ := ana.do("PUT", saved, nil); code != 404 {
		t.Fatalf("la propia no se guarda: %d", code)
	}
	if code, _, _ := luis.do("PUT", saved, nil); code != 200 {
		t.Fatalf("guardar la playlist de ana: %d", code)
	}
	if _, m, raw := luis.do("GET", "/api/music", nil); len(m["playlists"].([]any)) != 1 || m["playlists"].([]any)[0].(map[string]any)["mine"] != false {
		t.Fatalf("guardada, sale en la biblioteca de luis como ajena: %s", raw)
	}
	if _, m, _ := luis.do("GET", pl, nil); m["saved"] == float64(0) {
		t.Fatal("la playlist debe decir que luis la guardó")
	}
	// Privada: para los demás deja de existir, incluso para quien la guardó.
	if code, _, _ := ana.do("PATCH", pl, []byte(`{"public":false}`)); code != 200 {
		t.Fatalf("volverla privada: %d", code)
	}
	if code, _, _ := luis.do("PUT", saved, nil); code != 404 {
		t.Fatalf("una privada no se guarda: %d", code)
	}
	if _, m, _ := luis.do("GET", "/api/music", nil); len(m["playlists"].([]any)) != 0 {
		t.Fatalf("luis no debe ver la playlist privada de ana: %v", m["playlists"])
	}
	if _, m, _ := luis.do("GET", "/api/music/search?q=carre", nil); len(m["playlists"].([]any)) != 0 {
		t.Fatal("luis no debe encontrar la playlist privada de ana")
	}
	if _, m, _ := ana.do("GET", "/api/music/search?q=carre", nil); len(m["playlists"].([]any)) != 1 {
		t.Fatal("ana sí encuentra su playlist privada")
	}
	// Colaborativa y pública: luis le agrega, quita y reordena canciones, pero no la renombra ni la borra.
	ana.do("PATCH", pl, []byte(`{"public":true,"collab":true,"descr":" Para viajar "}`))
	if code, m, raw := luis.do("POST", pl+"/tracks", mustJSON(map[string]any{"paths": []string{"Juanes/Un día normal/A Dios le pido.mp3", "Niña Pastori/Joyas/1. Amor de San Juan.flac", "no-existe.mp3"}})); code != 200 || m["count"] != float64(1) {
		t.Fatalf("luis agrega varias a la colaborativa (entra solo la nueva): %d %s", code, raw)
	}
	if code, _, _ := luis.do("DELETE", pl+"/tracks?path=Ni%C3%B1a%20Pastori/Joyas/1.%20Amor%20de%20San%20Juan.flac", nil); code != 200 {
		t.Fatalf("luis quita de la colaborativa: %d", code)
	}
	if code, _, _ := luis.do("PATCH", pl, []byte(`{"name":"robada"}`)); code != 404 {
		t.Fatalf("el nombre de la colaborativa es de ana: %d", code)
	}
	if _, m, raw := luis.do("GET", pl, nil); m["collab"] != true || m["descr"] != "Para viajar" || len(m["tracks"].([]any)) != 2 {
		t.Fatalf("colaborativa: %s", raw)
	}
	// Carpetas y fijados son de cada quien: luis guarda la de ana en una carpeta suya y la fija.
	if code, _, _ := luis.do("PUT", pl+"/folder", []byte(`{"folder":" Viajes "}`)); code != 200 {
		t.Fatalf("carpeta: %d", code)
	}
	luis.do("PUT", "/api/music/saved?kind=pin&path=playlist/"+id, nil)
	if _, m, raw := luis.do("GET", "/api/music", nil); m["playlists"].([]any)[0].(map[string]any)["folder"] != "Viajes" || m["pins"].(map[string]any)["playlist/"+id] == nil {
		t.Fatalf("carpeta y fijado de luis: %s", raw)
	}
	if _, m, raw := ana.do("GET", "/api/music", nil); m["playlists"].([]any)[0].(map[string]any)["folder"] != "" || len(m["pins"].(map[string]any)) != 0 {
		t.Fatalf("la carpeta de luis no es de ana: %s", raw)
	}
	luis.do("PUT", pl+"/folder", []byte(`{"folder":""}`))
	// Carátula propia: lo que no es una imagen no entra (ni le quita la que ya tenía; eso lo prueba e2e con vips).
	if code, _, _ := ana.do("PUT", pl+"/cover", []byte("no soy una imagen")); code != 400 {
		t.Fatalf("carátula inválida: %d", code)
	}
	if code, _, _ := luis.do("GET", pl+"/cover", nil); code != 404 {
		t.Fatalf("sin carátula propia: %d", code)
	}

	// Privada o pública, solo ana la cambia.
	for _, public := range []string{"false", "true"} {
		ana.do("PATCH", pl, []byte(`{"public":`+public+`,"collab":false}`))
		for _, req := range [][3]string{
			{"PATCH", pl, `{"name":"robada"}`}, {"DELETE", pl, ""}, {"PATCH", pl, `{"public":false}`}, {"PUT", pl + "/cover", "x"}, {"DELETE", pl + "/cover", ""},
			{"POST", pl + "/tracks", `{"path":"` + b + `"}`}, {"DELETE", pl + "/tracks?path=suelta.mp3", ""},
			{"PUT", pl + "/order", `{"paths":[]}`}, {"GET", "/api/music/playlists/abc", ""}, {"GET", "/api/music/playlists/999", ""},
		} {
			if code, _, _ := luis.do(req[0], req[1], []byte(req[2])); code != 404 {
				t.Fatalf("%s %s de otro usuario debe dar 404, dio %d", req[0], req[1], code)
			}
		}
		if code, _, _ := luis.do("GET", pl, nil); (code == 200) != (public == "true") {
			t.Fatalf("abrir la playlist de ana con public=%s: %d", public, code)
		}
	}
	if _, m, _ := ana.do("GET", pl, nil); m["name"] != "Carretera" || len(m["tracks"].([]any)) != 2 {
		t.Fatalf("la playlist de ana cambió: %v", m)
	}

	if code, _, _ := ana.do("DELETE", pl, nil); code != 200 {
		t.Fatalf("borrar: %d", code)
	}
	if code, _, _ := ana.do("GET", pl, nil); code != 404 {
		t.Fatalf("la playlist borrada debe dar 404, dio %d", code)
	}
	// Borrada, no le queda guardada a nadie: la próxima playlist hereda su número.
	if _, m, _ := ana.do("POST", "/api/music/playlists", []byte(`{"name":"Otra"}`)); fmt.Sprint(m["id"]) != id {
		t.Skipf("el id no se reutilizó: %v", m["id"])
	}
	if _, m, _ := luis.do("GET", "/api/music", nil); len(m["playlists"].([]any)) != 0 {
		t.Fatalf("luis heredó una playlist que no guardó: %v", m["playlists"])
	}
}

// Tu biblioteca: cada usuario guarda álbumes y sigue artistas; empieza vacía.
func TestTuBiblioteca(t *testing.T) {
	ap, _, ana, luis := musicSetup(t)
	ap.music.Reindex()
	saved := func(c client, key, path string) float64 {
		t.Helper()
		_, m, _ := c.do("GET", "/api/music?catalog=1", nil)
		_, cat, raw := c.do("GET", fmt.Sprint("/api/music/catalog?v=", m["catalog"]), nil)
		for _, x := range cat[key].([]any) {
			if it := x.(map[string]any); it["path"] == path {
				mine, _ := m["mine"].(map[string]any)[key].(map[string]any)[path].(map[string]any)
				saved, _ := mine["saved"].(float64) // sin datos del usuario no viene: 0
				return saved
			}
		}
		t.Fatalf("%s no está en %s: %s", path, key, raw)
		return 0
	}
	album, artist := "Niña Pastori/Cañaílla", "Juanes"
	q := func(kind, path string) string {
		return "/api/music/saved?kind=" + kind + "&path=" + url.QueryEscape(path)
	}
	if saved(ana, "albums", album) != 0 || saved(ana, "artists", artist) != 0 {
		t.Fatal("la biblioteca debe empezar vacía")
	}
	for _, u := range []string{q("album", album), q("artist", artist), q("album", album)} { // repetir no falla
		if code, _, raw := ana.do("PUT", u, nil); code != 200 {
			t.Fatalf("guardar %s: %d %s", u, code, raw)
		}
	}
	if saved(ana, "albums", album) == 0 || saved(ana, "artists", artist) == 0 {
		t.Fatal("ana guardó el álbum y sigue al artista")
	}
	if saved(luis, "albums", album) != 0 || saved(luis, "artists", artist) != 0 {
		t.Fatal("lo guardado por ana no es de luis")
	}
	if _, m, _ := ana.do("GET", "/api/music/album?path="+url.QueryEscape(album), nil); m["saved"].(float64) == 0 {
		t.Fatalf("la página del álbum debe saber que está guardado: %v", m["saved"])
	}
	if _, m, _ := ana.do("GET", "/api/music/artist?path="+artist, nil); m["saved"].(float64) == 0 {
		t.Fatalf("la página del artista debe saber que lo sigue: %v", m["saved"])
	}
	// Solo carpetas que existen en el índice, y del tipo correcto.
	for _, u := range []string{q("album", "Juanes"), q("artist", album), q("album", ""), q("artist", "../ana"), q("album", "No existe")} {
		if code, _, _ := ana.do("PUT", u, nil); code != 404 {
			t.Fatalf("%s debe dar 404, dio %d", u, code)
		}
	}
	if code, _, _ := ana.do("PUT", q("cancion", album), nil); code != 400 {
		t.Fatalf("tipo inválido debe dar 400, dio %d", code)
	}
	luis.do("DELETE", q("album", album), nil)
	if saved(ana, "albums", album) == 0 {
		t.Fatal("luis no puede quitar lo de ana")
	}
	ana.do("DELETE", q("album", album), nil)
	ana.do("DELETE", q("artist", artist), nil)
	if saved(ana, "albums", album) != 0 || saved(ana, "artists", artist) != 0 {
		t.Fatal("quitar de la biblioteca")
	}
}

func TestRadio(t *testing.T) {
	_, _, ana, _ := musicSetup(t)
	code, _, raw := ana.do("GET", "/api/music/radio?path=Ni%C3%B1a%20Pastori/Ca%C3%B1a%C3%ADlla/02%20-%20Cai.mp3", nil)
	var ts []any
	if json.Unmarshal(raw, &ts); code != 200 {
		t.Fatalf("radio: %d %s", code, raw)
	}
	// Cualquier pista menos la que suena.
	if len(ts) != 4 || strings.Contains(titles(ts), "Cai") {
		t.Fatalf("radio: %s", titles(ts))
	}
}
