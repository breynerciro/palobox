package music

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// La letra se pide una vez a LRCLIB (la versión de la misma duración) y después sale de la base, también si no hay.
func TestLetras(t *testing.T) {
	l, u := sintetica(t, 2)
	var paths []string
	rows, _ := l.DB.Query(`SELECT path FROM tracks ORDER BY path LIMIT 2`)
	for rows.Next() {
		var p string
		rows.Scan(&p)
		paths = append(paths, p)
	}
	rows.Close()
	l.exec(t, `UPDATE tracks SET dur = 200, title = 'Con letra' WHERE path = ?`, paths[0])
	l.exec(t, `UPDATE tracks SET title = 'Sin letra (feat. Alguien)' WHERE path = ?`, paths[1])
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Query().Get("track_name") != "Con letra" {
			w.Write([]byte(`[]`))
			return
		}
		json.NewEncoder(w).Encode([]map[string]any{
			{"duration": 260, "syncedLyrics": "[00:01.00] otra versión", "plainLyrics": "otra versión"},
			{"duration": 202.5, "syncedLyrics": "[00:05.00] casi", "plainLyrics": "casi"},
			{"duration": 201, "syncedLyrics": "[00:05.00] la buena", "plainLyrics": "la buena"},
		})
	}))
	defer srv.Close()
	l.LyricsURL = srv.URL
	get := func(p string) string {
		t.Helper()
		return pedir(t, l.Lyrics, "/api/music/lyrics?path="+url.QueryEscape(p), u)
	}
	for range 2 {
		if out := get(paths[0]); !strings.Contains(out, "la buena") || strings.Contains(out, "otra versión") || strings.Contains(out, "casi") {
			t.Fatalf("letra: %s", out)
		}
		if out := get(paths[1]); !strings.Contains(out, `"synced":""`) || !strings.Contains(out, `"plain":""`) {
			t.Fatalf("sin letra: %s", out)
		}
	}
	if calls != 3 { // la que no sale con «(feat. Alguien)» se busca otra vez sin el adorno
		t.Fatalf("LRCLIB se consulta una vez por canción (dos si el título trae adornos), fueron %d", calls)
	}
	// Si LRCLIB falla no se guarda nada: la siguiente vez se vuelve a intentar.
	srv.Close()
	l.exec(t, `DELETE FROM lyrics`)
	w := httptest.NewRecorder()
	if err := l.Lyrics(w, httptest.NewRequest("GET", "/api/music/lyrics?path="+url.QueryEscape(paths[0]), nil), u); err == nil {
		t.Fatal("con LRCLIB caído debe fallar")
	}
	if n := l.lista(t, `SELECT path FROM lyrics`); n != "" {
		t.Fatalf("un fallo no se guarda: %q", n)
	}
}

// Los adornos del título se quitan para el segundo intento; lo que es parte del nombre se queda.
func TestLetrasAdornos(t *testing.T) {
	for in, want := range map[string]string{
		"Hawái (Remix) [feat. The Weeknd]":    "Hawái (Remix)",
		"Bohemian Rhapsody - Remastered 2011": "Bohemian Rhapsody",
		"La Canción ft. Bad Bunny":            "La Canción",
		"Vivir Mi Vida (Versión Pop)":         "Vivir Mi Vida",
		"Live and Let Die":                    "Live and Let Die",
		"Contigo (Te Quiero)":                 "Contigo (Te Quiero)",
	} {
		if got := strings.TrimSpace(decor.ReplaceAllString(in, "")); got != want {
			t.Errorf("%q -> %q, se esperaba %q", in, got, want)
		}
	}
}
