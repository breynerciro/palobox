package music

import (
	"math/rand/v2"
	"os"
	"strings"
	"testing"
	"time"

	"palobox/internal/store"
)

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
// sesión posterior (4 canciones o más) da las dos primeras como semillas: acierta si entre 20 sugerencias hay algún
// artista que el usuario sí oyó después en esa sesión (sin contar los de las semillas).
// shortcut: playlists y me gusta no se cortan por fecha, así que el número del nuevo sale algo optimista.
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
	ta, err := l.learn(cut)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := db.Query(`SELECT user_id, at, path FROM plays WHERE at >= ? ORDER BY user_id, at`, cut)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var sessions, hitNew, hitOld int
	var user, last int64
	var paths []string
	check := func() {
		if len(paths) < 4 {
			return
		}
		artist := func(p string) string { dir, _, _ := strings.Cut(p, "/"); return dir }
		want := map[string]bool{}
		for _, p := range paths[2:] {
			if a := artist(p); a != artist(paths[0]) && a != artist(paths[1]) {
				want[a] = true
			}
		}
		if len(want) == 0 {
			return
		}
		hit := func(ts []Track) int {
			for _, tr := range ts {
				if want[tr.ArtistPath] {
					return 1
				}
			}
			return 0
		}
		sessions++
		hitNew += hit(s.suggest(20, paths[:2], nil, ta, listener{ids: []int64{user}}))
		hitOld += hit(viejo(s, 40, paths[1])[:min(20, len(s.tracks)-1)])
	}
	for rows.Next() {
		var u, at int64
		var p string
		rows.Scan(&u, &at, &p)
		if u != user || at-last > 30*60*1000 {
			check()
			paths = nil
		}
		user, last, paths = u, at, append(paths, p)
	}
	check()
	if sessions == 0 {
		t.Skip("no hay sesiones de 4 canciones o más después del corte")
	}
	t.Logf("%d sesiones; aciertan: nuevo %d (%d %%), viejo %d (%d %%)", sessions, hitNew, 100*hitNew/sessions, hitOld, 100*hitOld/sessions)
}
