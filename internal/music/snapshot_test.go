package music

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"palobox/internal/httpx"
	"palobox/internal/store"
)

// sintetica llena el índice con n pistas inventadas, como la biblioteca real: de cada 3 canciones,
// 2 son un álbum de una sola canción (playlists importadas) y la otra va en un álbum de 10.
// Ana (id 1) tiene escuchas, guardados, me gusta y una playlist. fresh() no recorre el disco.
func sintetica(tb testing.TB, n int) (*Library, httpx.User) {
	tb.Helper()
	data := tb.TempDir()
	db, err := store.Open(data)
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { db.Close() })
	l := &Library{DB: db, Data: data, Sem: make(chan struct{}, 1), idxAt: time.Now().Add(time.Hour)}
	words := strings.Fields("amor noche ciudad Alcolirykoz fuego corazón calle luna sueño camino vida canción mar tiempo barrio flor sol lluvia")
	tx, _ := db.Begin()
	for i := range n {
		ar := fmt.Sprintf("Artista %d %s", i%2000, words[i%len(words)])
		title := fmt.Sprintf("%s %s %d", words[i*7%len(words)], words[i*13%len(words)], i)
		alb := title
		if i%3 == 2 {
			alb = fmt.Sprintf("Disco %s %d", words[i%5], i/30)
		}
		p := ar + "/" + alb + "/" + title + ".mp3"
		if _, err := tx.Exec(`INSERT INTO tracks VALUES(?, 1, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, '', '')`,
			p, int64(i), title, ar, alb, ar+"/"+alb, ar, 1990+i%30, i%10+1, 180+float64(i%120)); err != nil {
			tb.Fatal(err)
		}
		if i%50 == 0 {
			tx.Exec(`INSERT INTO plays(user_id, path, at) VALUES(1, ?, ?)`, p, int64(i))
			tx.Exec(`INSERT INTO likes VALUES(1, ?, ?)`, p, int64(i))
			tx.Exec(`INSERT INTO saved VALUES(1, 'album', ?, ?)`, ar+"/"+alb, int64(i))
			tx.Exec(`INSERT INTO saved VALUES(1, 'artist', ?, ?)`, ar, int64(i))
			tx.Exec(`INSERT INTO playlist_tracks VALUES(1, ?, ?)`, p, i)
		}
	}
	tx.Exec(`INSERT INTO playlists(id, user_id, name, updated) VALUES(1, 1, 'Carretera', 1)`)
	if err := tx.Commit(); err != nil {
		tb.Fatal(err)
	}
	return l, httpx.User{ID: 1, Name: "ana"}
}

// pedir llama al handler como lo haría el enrutador y devuelve el cuerpo.
func pedir(tb testing.TB, h httpx.Handler, url string, u httpx.User) string {
	w := httptest.NewRecorder()
	if err := h(w, httptest.NewRequest("GET", url, nil), u); err != nil {
		tb.Fatal(err)
	}
	return w.Body.String()
}

// completa arma álbumes y artistas como web/music.js: el catálogo de /api/music/catalog más lo de "mine".
func completa(tb testing.TB, l *Library, u httpx.User) string {
	tb.Helper()
	var lib struct {
		Catalog string
		Mine    struct{ Albums, Artists map[string]mine }
	}
	json.Unmarshal([]byte(pedir(tb, l.Lib, "/api/music?catalog=1", u)), &lib)
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/api/music/catalog?v="+lib.Catalog, nil)
	r.Header.Set("Accept-Encoding", "gzip")
	if err := l.Catalog(w, r, u); err != nil || w.Code != 200 || w.Header().Get("Content-Encoding") != "gzip" {
		tb.Fatalf("catálogo: %v %d %v", err, w.Code, w.Header())
	}
	zr, err := gzip.NewReader(w.Body)
	if err != nil {
		tb.Fatal(err)
	}
	raw, _ := io.ReadAll(zr)
	var cat struct {
		Albums  []album
		Artists []artist
	}
	if err := json.Unmarshal(raw, &cat); err != nil {
		tb.Fatal(err)
	}
	for i, al := range cat.Albums {
		m := lib.Mine.Albums[al.Path]
		cat.Albums[i].Played, cat.Albums[i].Plays, cat.Albums[i].Saved = m.Played, m.Plays, m.Saved
	}
	for i, ar := range cat.Artists {
		m := lib.Mine.Artists[ar.Path]
		cat.Artists[i].Played, cat.Artists[i].Plays, cat.Artists[i].Saved = m.Played, m.Plays, m.Saved
	}
	b, _ := json.Marshal(cat)
	return string(b)
}

// Catálogo más lo del usuario da exactamente los álbumes y artistas que /api/music mandaba completos.
func TestCatalogoMasUsuario(t *testing.T) {
	l, u := sintetica(t, 3000)
	_, albums, artists, err := l.library(u)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := json.Marshal(map[string]any{"Albums": albums, "Artists": artists})
	if got := completa(t, l, u); got != string(want) {
		t.Fatal("la combinación no coincide con la respuesta completa")
	}
	if !bytes.Contains(want, []byte(`"saved":`)) || !strings.Contains(pedir(t, l.Lib, "/api/music", u), `"plays":1`) {
		t.Fatal("la prueba no tiene datos del usuario")
	}
	// Una interfaz anterior, sin ?catalog, sigue recibiendo la biblioteca completa en /api/music.
	var vieja struct{ Albums, Artists json.RawMessage }
	json.Unmarshal([]byte(pedir(t, l.Lib, "/api/music", u)), &vieja)
	if got, _ := json.Marshal(map[string]any{"Albums": vieja.Albums, "Artists": vieja.Artists}); string(got) != string(want) {
		t.Fatal("la respuesta completa para interfaces anteriores cambió")
	}
	// Sin gzip sale el mismo JSON, y una versión vieja redirige a la vigente sin quedar en caché.
	s, _ := l.snap()
	w := httptest.NewRecorder()
	l.Catalog(w, httptest.NewRequest("GET", "/api/music/catalog?v="+s.gen, nil), u)
	if w.Header().Get("Content-Encoding") != "" || !strings.HasPrefix(w.Body.String(), `{"albums":[`) || !strings.Contains(w.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("sin gzip: %v %.40s", w.Header(), w.Body)
	}
	w = httptest.NewRecorder()
	l.Catalog(w, httptest.NewRequest("GET", "/api/music/catalog?v=vieja", nil), u)
	if w.Code != 302 || w.Header().Get("Location") != "/api/music/catalog?v="+s.gen || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("versión vieja: %d %v", w.Code, w.Header())
	}
}

func BenchmarkCatalog(b *testing.B) {
	l, u := sintetica(b, 15000)
	s, _ := l.snap()
	r := httptest.NewRequest("GET", "/api/music/catalog?v="+s.gen, nil)
	r.Header.Set("Accept-Encoding", "gzip")
	b.ReportAllocs()
	for b.Loop() {
		w := httptest.NewRecorder()
		if err := l.Catalog(w, r, u); err != nil {
			b.Fatal(err)
		}
		b.SetBytes(int64(w.Body.Len()))
	}
}

func BenchmarkLib(b *testing.B) {
	l, u := sintetica(b, 15000)
	pedir(b, l.Lib, "/api/music?catalog=1", u)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		pedir(b, l.Lib, "/api/music?catalog=1", u)
	}
}

func BenchmarkSearch(b *testing.B) {
	l, u := sintetica(b, 15000)
	for _, q := range []string{"alkolirykos", "amor", "corazon calle"} {
		b.Run(q, func(b *testing.B) {
			url := "/api/music/search?q=" + strings.ReplaceAll(q, " ", "%20")
			pedir(b, l.Search, url, u)
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				pedir(b, l.Search, url, u)
			}
		})
	}
}

// La instantánea sigue al índice: lo que agrega o borra un recorrido aparece o desaparece en Inicio y en Buscar.
func TestInstantaneaSigueAlIndice(t *testing.T) {
	l := biblioteca(t, map[string]time.Time{"Alcolirykoz/Desde Abajo/Changó.mp3": antes})
	u := httpx.User{ID: 1}
	l.Sync()
	buscar := func() string { return pedir(t, l.Search, "/api/music/search?q=alkolirykos", u) }
	lib, uno := completa(t, l, u), buscar()
	if !strings.Contains(uno, "Changó") || !strings.Contains(lib, "Desde Abajo") {
		t.Fatalf("sin la pista inicial: %s %s", uno, lib)
	}
	nueva := filepath.Join(l.musicRoot(), "Alcolirykoz", "Servicios", "Otra.mp3")
	os.MkdirAll(filepath.Dir(nueva), 0o755)
	os.WriteFile(nueva, []byte("otra"), 0o644)
	l.Reindex()
	if s := buscar(); !strings.Contains(s, "Otra") {
		t.Fatalf("la pista nueva no sale en la búsqueda: %s", s)
	}
	if s := completa(t, l, u); !strings.Contains(s, "Alcolirykoz/Servicios") {
		t.Fatalf("el álbum nuevo no sale en Inicio: %s", s)
	}
	os.Remove(nueva)
	l.Reindex()
	if s := buscar(); s != uno {
		t.Fatalf("la pista borrada sigue en la búsqueda: %s", s)
	}
	if s := completa(t, l, u); s != lib {
		t.Fatalf("Inicio no volvió a como estaba:\n%s\n%s", s, lib)
	}
}

// Has reconoce una canción por su primer artista y título, sin mayúsculas ni tildes (lo que manda el servicio).
func TestHas(t *testing.T) {
	l, _ := sintetica(t, 3)
	ts, _ := l.tracks(`WHERE t.rowid = 1`)
	ar, title := ts[0].Artist, ts[0].Title
	for _, ok := range [][2]string{{ar, title}, {strings.ToUpper(ar) + ", Otro", strings.ToUpper(title)}} {
		if !l.Has(ok[0], ok[1]) {
			t.Fatalf("no reconoce %q — %q", ok[0], ok[1])
		}
	}
	if l.Has("Otro, "+ar, title) || l.Has(ar, title+" 2") {
		t.Fatal("reconoce una que no está")
	}
	// Los M4A unen los artistas con «/»: el servicio manda «Rodolfo Aicardi, Los Hispanos» y el archivo dice «Rodolfo Aicardi/Los Hispanos».
	if _, err := l.DB.Exec(`UPDATE tracks SET artist = 'Rodolfo Aicardi/Los Hispanos', title = 'Cariñito' WHERE rowid = 1`); err != nil {
		t.Fatal(err)
	}
	l.rebuild()
	for _, a := range []string{"Rodolfo Aicardi, Los Hispanos", "Los Hispanos", "rodolfo aicardi"} {
		if !l.Has(a, "Carinito") {
			t.Fatalf("no reconoce %q — Cariñito con los artistas unidos por «/»", a)
		}
	}
}

// Las sugerencias siguen a las semillas: primero su género sin importar el idioma, luego su familia y las afines,
// nunca más de dos por artista, y nada ajeno mientras haya de lo parecido. Sin género conocido igual salen.
func TestSuggestSigueElGenero(t *testing.T) {
	l, _ := sintetica(t, 600) // un artista por pista
	s, _ := l.snap()
	s.genre = map[string]string{}
	var seed, sinGenero string
	for i, tr := range s.tracks {
		switch {
		case i < 8:
			s.genre[fold(tr.ArtistPath)] = "rap/rap-espanol"
			seed = tr.Path
		case i < 14:
			s.genre[fold(tr.ArtistPath)] = "rap/hip-hop"
		case i < 20:
			s.genre[fold(tr.ArtistPath)] = "urbano/regueton" // familia afín al rap
		case i < 200:
			s.genre[fold(tr.ArtistPath)] = "tropical/salsa"
		default:
			sinGenero = tr.Path
		}
	}
	have := map[string]bool{s.tracks[0].Path: true}
	out := s.suggest(20, []string{seed}, have, &taste{}, listener{})
	if len(out) != 20 {
		t.Fatalf("%d pistas", len(out))
	}
	for i, tr := range out {
		g := s.genreOf(tr.Path)
		// 7 de rap en español (sin la semilla) menos la que ya está en la cola, más 6 de hip hop: 12 primero.
		if tr.Path == seed || have[tr.Path] || (i < 12 && !strings.HasPrefix(g, "rap/")) || (i >= 12 && i < 18 && g != "urbano/regueton") {
			t.Fatalf("pista %d: %s (%q)", i, tr.Path, g)
		}
	}
	if out, _ := l.Suggest(40, []string{sinGenero}, nil, nil, nil); len(out) != 40 {
		t.Fatalf("sin género: %d pistas", len(out))
	}
}

// Lo aprendido del uso manda sobre el género: el artista que la gente junta con la semilla sale primero aunque
// nadie lo haya clasificado; lo que el oyente saltó o acaba de oír no vuelve, y un artista no llena la cola.
func TestSuggestAprendeDelUso(t *testing.T) {
	l, u := sintetica(t, 40) // 40 artistas de una pista
	s, _ := l.snap()
	s.genre = map[string]string{}
	seed, junto, saltada, oida := s.tracks[0], s.tracks[1], s.tracks[2], s.tracks[3]
	l.DB.Exec(`INSERT INTO users(id, name, pass) VALUES(1, ?, '')`, u.Name)
	for pl := 10; pl < 13; pl++ { // tres playlists juntan a los cuatro artistas
		for _, tr := range []track{seed, junto, saltada, oida} {
			l.DB.Exec(`INSERT INTO playlist_tracks VALUES(?, ?, 0)`, pl, tr.Path)
		}
	}
	l.DB.Exec(`INSERT INTO skips VALUES(1, ?, ?, 1)`, saltada.Path, time.Now().UnixMilli())
	l.DB.Exec(`INSERT INTO plays(user_id, path, at) VALUES(1, ?, ?)`, oida.Path, time.Now().UnixMilli())
	ta, err := l.learn(0)
	if err != nil {
		t.Fatal(err)
	}
	if n := ta.near(fold(seed.ArtistPath), fold(junto.ArtistPath)); n <= 0 {
		t.Fatalf("afinidad %v entre artistas que comparten tres playlists", n)
	}
	out := s.suggest(5, []string{seed.Path}, nil, ta, l.listenerOf([]string{u.Name}))
	if len(out) != 5 || out[0].Path != junto.Path {
		t.Fatalf("primero %v; quería %s", out, junto.Path)
	}
	for _, tr := range out {
		if tr.Path == oida.Path || tr.Path == saltada.Path {
			t.Fatalf("volvió %s (recién oída o saltada)", tr.Path)
		}
	}
}

// Sugerencias con la biblioteca objetivo (15.000 pistas) y géneros repartidos: lo que cuesta cada «radio».
func BenchmarkRandom(b *testing.B) {
	l, _ := sintetica(b, 15000)
	s, _ := l.snap()
	for i, tr := range s.tracks {
		s.genre[fold(tr.ArtistPath)] = Genres[i%len(Genres)]
	}
	seed := s.tracks[0].Path
	b.ResetTimer()
	for b.Loop() {
		l.Suggest(20, []string{seed}, nil, nil, nil)
	}
}

// Una playlist variada no vuelve parecidos a artistas de géneros que no se llevan; los que sí, siguen sumando.
func TestLearnIgnoraListasVariadas(t *testing.T) {
	l, _ := sintetica(t, 40)
	s, _ := l.snap()
	a := func(i int) string { return fold(s.tracks[i].ArtistPath) }
	for i, g := range []string{"tropical/salsa", "tropical/merengue", "rock/rock", "rap/hip-hop", "rap/rap-espanol", ""} {
		l.DB.Exec(`INSERT INTO artist_genre VALUES(?, ?, 'gemini')`, a(i), g)
		l.DB.Exec(`INSERT INTO playlist_tracks VALUES(10, ?, 0)`, s.tracks[i].Path)
	}
	ta, err := l.learn(0)
	if err != nil {
		t.Fatal(err)
	}
	if ta.near(a(0), a(1)) <= 0 || ta.near(a(3), a(4)) <= 0 {
		t.Fatal("salsa con merengue y rap en español con hip hop deben sumar")
	}
	if n := ta.near(a(0), a(2)) + ta.near(a(0), a(3)) + ta.near(a(5), a(0)); n != 0 {
		t.Fatalf("la lista variada juntó géneros ajenos o al artista sin clasificar: %v", n)
	}
}

// Sin semilla: a quien no tiene historial le sale lo que más oyen los demás; a quien sí, lo de los géneros que oye,
// también de artistas que nunca ha puesto.
func TestSuggestSinSemilla(t *testing.T) {
	l, _ := sintetica(t, 200)
	s, _ := l.snap()
	fav, mismo, popular := s.tracks[0], s.tracks[1], s.tracks[2]
	for _, tr := range s.tracks[:60] { // 60 artistas de salsa; el resto, sin género
		l.DB.Exec(`INSERT INTO artist_genre VALUES(?, 'tropical/salsa', 'gemini')`, fold(tr.ArtistPath))
	}
	l.rebuild()
	s, _ = l.snap()
	for i := range 30 { // el usuario 7 solo oye a un salsero; el 8 hace popular otra pista
		l.DB.Exec(`INSERT INTO plays(user_id, path, at) VALUES(7, ?, ?)`, fav.Path, i*3600000)
		l.DB.Exec(`INSERT INTO plays(user_id, path, at) VALUES(8, ?, ?)`, popular.Path, i*3600000)
	}
	ta, err := l.learn(0)
	if err != nil {
		t.Fatal(err)
	}
	if out := s.suggest(5, nil, nil, ta, listener{ids: []int64{99}}); out[0].Path != popular.Path && out[0].Path != fav.Path {
		t.Fatalf("a un usuario nuevo le salió primero %s, no lo más oído", out[0].Path)
	}
	salsa := 0
	out := s.suggest(20, nil, nil, ta, listener{ids: []int64{7}})
	for _, tr := range out {
		if s.genreOf(tr.Path) == "tropical/salsa" {
			salsa++
		}
	}
	if salsa < 15 || !slices.ContainsFunc(out, func(tr Track) bool {
		return tr.ArtistPath != fav.ArtistPath && tr.Path != mismo.Path && s.genreOf(tr.Path) == "tropical/salsa"
	}) {
		t.Fatalf("a quien solo oye salsa le salieron %d de 20 de salsa", salsa)
	}
}
