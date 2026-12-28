package music

import (
	"math/rand/v2"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"palobox/internal/store"
)

func TestSpread(t *testing.T) {
	// Entran como salen por puntaje (los del mismo artista juntos); recent es lo que suena antes.
	for _, c := range []struct{ recent, in, want string }{
		{"a", "a a b b c c d d e", ""},
		{"", "a a b b c c d d e e", ""}, // al final solo quedan dos del mismo: una se devuelve
		{"", "a b c d x x", "a b c x d x"},
		{"", "b a a", "a b a"},
		{"a", "a b a d c", ""},
		{"a", "a a", "a a"}, // sin más artistas no se pierde nada
		{"", "", ""},
	} {
		var ts []Track
		for _, a := range strings.Fields(c.in) {
			ts = append(ts, Track{ArtistPath: a, Path: a + "/" + strconv.Itoa(len(ts))})
		}
		spread(ts, strings.Fields(c.recent))
		got, prev, seen := "", c.recent, map[string]bool{}
		for _, tr := range ts {
			got = strings.TrimSpace(got + " " + tr.ArtistPath)
			if tr.ArtistPath == prev && c.want == "" {
				t.Errorf("%q tras %q: dos seguidas de %s", c.in, c.recent, prev)
			}
			prev, seen[tr.Path] = tr.ArtistPath, true
		}
		if len(seen) != len(strings.Fields(c.in)) || (c.want != "" && got != c.want) {
			t.Errorf("%q tras %q: salió %q", c.in, c.recent, got)
		}
		t.Logf("%q tras %q → %q", c.in, c.recent, got)
	}
}

// viejo es el algoritmo anterior (género → familia → azar, con una sola semilla), para comparar.
func viejo(s *snapshot, n int, seed string) []Track {
	out, used, perArtist := []Track{}, map[int]bool{}, map[string]int{}
	perm := rand.Perm(len(s.tracks))
	fill := func(max int, ok func(genre string) bool) {
		for _, each := range []int{2, len(perm)} {
			for _, i := range perm {
				if len(out) >= max {
					return
				}
				t := s.tracks[i]
				if !used[i] && t.Path != seed && perArtist[t.ArtistPath] < each && ok(s.genreOf(t.Path)) {
					used[i] = true
					perArtist[t.ArtistPath]++
					out = append(out, t)
				}
			}
		}
	}
	if g := s.genreOf(seed); g != "" {
		family, _, _ := strings.Cut(g, "/")
		fill(n/2, func(x string) bool { return x == g })
		fill(n, func(x string) bool { return strings.HasPrefix(x, family+"/") })
	}
	fill(n, func(string) bool { return true })
	return out
}

// TestEvalSugerencias mide el recomendador contra historial real que no ha visto. Solo corre con
// PALOBOX_DATA=<carpeta con una COPIA de .palobox/db.sqlite>. Aprende del 80 % más viejo de las escuchas y en cada
// sesión posterior (4 canciones o más) da las dos primeras como semillas. Dos medidas sobre 20 sugerencias:
// «acierta» = hay algún artista que el usuario sí oyó después en esa sesión (sin contar los de las semillas), y
// cuántas de las 20 son de esos artistas. Compara el algoritmo viejo, el nuevo, el nuevo sin lo aprendido del uso y
// el nuevo con cada peso cambiado, para escoger pesos con datos. También dice lo que cuesta en esta máquina.
// shortcut: playlists y me gusta no se cortan por fecha, así que lo aprendido sale algo optimista.
func TestEvalSugerencias(t *testing.T) {
	data := os.Getenv("PALOBOX_DATA")
	if data == "" {
		t.Skip("sin PALOBOX_DATA")
	}
	db, err := store.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	l := &Library{DB: db, Data: data, Sem: make(chan struct{}, 1), idxAt: time.Now().Add(time.Hour)}
	s, err := l.snap()
	if err != nil {
		t.Fatal(err)
	}
	var cut int64
	db.QueryRow(`SELECT at FROM plays ORDER BY at LIMIT 1 OFFSET (SELECT COUNT(*) * 8 / 10 FROM plays)`).Scan(&cut)
	t0 := time.Now()
	ta, err := l.learn(cut)
	if err != nil {
		t.Fatal(err)
	}
	var plays, lists int
	db.QueryRow(`SELECT (SELECT COUNT(*) FROM plays), (SELECT COUNT(DISTINCT playlist_id) FROM playlist_tracks)`).Scan(&plays, &lists)
	t.Logf("biblioteca: %d pistas, %d artistas; %d escuchas, %d playlists; aprender tarda %v y deja %d pares de artistas",
		len(s.tracks), len(s.artists), plays, lists, time.Since(t0).Round(time.Millisecond), len(ta.pair))

	type session struct {
		user  int64
		seeds []string
		want  map[string]bool
	}
	var sessions []session
	artist := func(p string) string { dir, _, _ := strings.Cut(p, "/"); return dir }
	var user, last int64
	var paths []string
	flush := func() {
		if len(paths) < 4 {
			return
		}
		want := map[string]bool{}
		for _, p := range paths[2:] {
			if a := artist(p); a != artist(paths[0]) && a != artist(paths[1]) {
				want[a] = true
			}
		}
		if len(want) > 0 {
			sessions = append(sessions, session{user, paths[:2], want})
		}
	}
	rows, err := db.Query(`SELECT user_id, at, path FROM plays WHERE at >= ? ORDER BY user_id, at`, cut)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var u, at int64
		var p string
		rows.Scan(&u, &at, &p)
		if u != user || at-last > 30*60*1000 {
			flush()
			paths = nil
		}
		user, last, paths = u, at, append(paths, p)
	}
	rows.Close()
	flush()
	if len(sessions) == 0 {
		t.Skip("no hay sesiones de 4 canciones o más después del corte")
	}

	const rounds = 5 // las sugerencias llevan azar: se promedia
	measure := func(name string, suggest func(se session) []Track) {
		hits, good := 0, 0
		for range rounds {
			for _, se := range sessions {
				n := 0
				for _, tr := range suggest(se) {
					if se.want[tr.ArtistPath] {
						n++
					}
				}
				good += n
				if n > 0 {
					hits++
				}
			}
		}
		total := float64(rounds * len(sessions))
		t.Logf("%-28s acierta %5.1f %%   %.2f sugerencias son de artistas que sí oyó", name, 100*float64(hits)/total, float64(good)/total)
	}
	nuevo := func(ta *taste) func(session) []Track {
		return func(se session) []Track { return s.suggest(20, se.seeds, nil, ta, listener{ids: []int64{se.user}}) }
	}
	t.Logf("%d sesiones de examen, %d rondas", len(sessions), rounds)
	measure("viejo", func(se session) []Track { return viejo(s, 40, se.seeds[1])[:min(20, len(s.tracks)-1)] })
	measure("nuevo", nuevo(ta))
	measure("nuevo sin lo aprendido", nuevo(&taste{}))
	// Unir géneros por idioma fue un pedido, no una medición: esto dice lo que cuesta o aporta.
	twins := sameGenre
	sameGenre = nil
	apart, _ := l.learn(cut)
	measure("nuevo sin unir idiomas", nuevo(apart))
	measure("  y sin lo aprendido", nuevo(&taste{}))
	sameGenre = twins
	for _, v := range []struct {
		name string
		w    *float64
		vals []float64
	}{{"wNear", &wNear, []float64{1, 6, 12}}, {"wNoise", &wNoise, []float64{0.3, 2}}, {"wTaste", &wTaste, []float64{0, 1.5, 3}}, {"wTasteGenre", &wTasteGenre, []float64{0, 0.5, 2, 4}},
		{"wPop", &wPop, []float64{0, 1, 2}}, {"wEra", &wEra, []float64{0, 1.5}}} {
		was := *v.w
		for _, x := range v.vals {
			*v.w = x
			measure(v.name+" = "+strconv.FormatFloat(x, 'g', -1, 64), nuevo(ta))
		}
		*v.w = was
	}

	// Inicio sin semilla: 40 pistas. Con su historial (hasta el corte), ¿aparece algún artista de lo que oyó después?
	home := func(who func(se session) listener) func(session) []Track {
		return func(se session) []Track { return s.suggest(40, nil, nil, ta, who(se)) }
	}
	known := func(se session) listener { return listener{ids: []int64{se.user}} }
	fresh := func(session) listener { return listener{} }
	t.Log("Inicio (40 sugerencias, sin semilla):")
	measure("Inicio, con su historial", home(known))
	was := wTasteGenre
	wTasteGenre = 0
	measure("  sin gusto por género", home(known))
	wTasteGenre = was
	measure("Inicio, usuario nuevo", home(fresh))
	cold := wCold
	wCold = wPop
	measure("  sin lo más oído (antes)", home(fresh))
	wCold = cold

	// Lo que cuesta de verdad una tanda en esta máquina, por el mismo camino que la sala: con sus consultas.
	var name string
	db.QueryRow(`SELECT u.name FROM plays p JOIN users u ON u.id = p.user_id GROUP BY p.user_id ORDER BY COUNT(*) DESC LIMIT 1`).Scan(&name)
	full, _ := l.learn(0)
	l.taste.Store(full)
	t0 = time.Now()
	for _, se := range sessions[:min(50, len(sessions))] {
		l.Suggest(20, se.seeds, nil, nil, []string{name})
	}
	t.Logf("una tanda para el usuario que más oye: %v", (time.Since(t0) / time.Duration(min(50, len(sessions)))).Round(100*time.Microsecond))
	var skipped, heard int
	// Las oídas solo se cuentan desde que existe plays.auto: los saltos se miran desde esa misma fecha.
	db.QueryRow(`SELECT (SELECT COUNT(*) FROM skips WHERE auto = 1 AND at >= (SELECT MIN(at) FROM plays WHERE auto = 1)), (SELECT COUNT(*) FROM plays WHERE auto = 1)`).Scan(&skipped, &heard)
	var before, days int
	db.QueryRow(`SELECT COUNT(*), COUNT(DISTINCT at / 86400000) FROM skips WHERE auto = 1 AND at < COALESCE((SELECT MIN(at) FROM plays WHERE auto = 1), 1e18)`).Scan(&before, &days)
	t.Logf("en producción, desde que se cuentan las oídas: %d sugerencias saltadas y %d oídas; antes: %d saltadas en %d días con saltos", skipped, heard, before, days)
}
