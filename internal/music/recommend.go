package music

// Sugerencias para cuando se acaba la cola. Cada pista de la biblioteca recibe un puntaje frente a las semillas
// (lo último que alguien puso a mano) y salen las mejores, máximo dos por artista. Las señales, de más a menos peso:
// artistas que la gente de PaloBox junta (playlists, sesiones de escucha, me gusta), género sin importar el idioma,
// época, gusto de quien escucha, popularidad y lo que ya saltó. No hay azar puro: lo que no se parece a las
// semillas va al final, ordenado por el gusto del oyente.

import (
	"cmp"
	"log"
	"maps"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"time"
)

// Pesos. Variables y no constantes para que TestEvalSugerencias pruebe otros valores contra el historial real.
var (
	wNear       = 3.0 // artistas que se oyen juntos
	wEra        = 0.5 // misma época; se apaga a los 20 años
	wTaste      = 0.5 // el oyente oye o le gusta ese artista
	wTasteGenre = 1.0 // por la parte de lo que oye que es de ese género: sube artistas que aún no conoce
	wCold       = 3.0 // popularidad cuando no hay ni semillas ni historial: a quien llega se le muestra lo que más se oye
	wPop        = 0.3 // cuánto se oye la pista en PaloBox
	wSkipTrack  = 2.0 // el oyente saltó esa sugerencia
	wSkipArtist = 0.5 // por cada sugerencia saltada de ese artista (hasta 3)
	wNoise      = 1.0 // para que no salgan siempre las mismas
)

const (
	wRelated  = 10 // lo parecido a las semillas va siempre antes que lo demás
	perArtist = 2
)

// Con 20 escuchas de un artista el gusto ya pesa completo; con 50 de una pista, la popularidad.
var logTaste, logPop = math.Log(20), math.Log(50)

// taste es lo aprendido del uso de todos; se recalcula cada hora (tastes).
type taste struct {
	at      time.Time
	id      map[string]int32             // artista (carpeta, fold) → número
	pair    map[uint64]float32           // par de artistas → afinidad 0..1
	plays   map[string]int               // pista → escuchas de todos
	likes   map[int64]map[string]float64 // usuario → artista → escuchas + 3 por me gusta
	byGenre map[int64]map[string]float64 // lo mismo por género sin idioma; "" lleva el total del usuario
}

func pairKey(a, b int32) uint64 { return uint64(min(a, b))<<32 | uint64(max(a, b)) }

func (t *taste) near(a, b string) float64 {
	if a == b {
		return 1
	}
	ia, ok := t.id[a]
	ib, ok2 := t.id[b]
	if !ok || !ok2 {
		return 0
	}
	return float64(t.pair[pairKey(ia, ib)])
}

// learn arma la afinidad entre artistas: dos artistas se parecen si aparecen juntos en playlists, en los me gusta
// de alguien o en una misma sesión de escucha (menos de 30 min entre canción y canción), siempre que sus géneros
// no lo contradigan. until deja por fuera las
// escuchas de ahí en adelante (ms; 0 = todas): es para medir contra historial que el modelo no ha visto.
func (l *Library) learn(until int64) (*taste, error) {
	if until == 0 {
		until = math.MaxInt64
	}
	genre, err := l.genres()
	if err != nil {
		return nil, err
	}
	var genreAt []string // número de artista → género
	t := &taste{at: time.Now(), id: map[string]int32{}, pair: map[uint64]float32{}, plays: map[string]int{}, likes: map[int64]map[string]float64{}, byGenre: map[int64]map[string]float64{}}
	baskets := map[[2]int64]map[int32]bool{} // {clase, llave} → artistas
	add := func(kind, key int64, artist string) string {
		a := fold(artist)
		n, ok := t.id[a]
		if !ok {
			n = int32(len(t.id))
			t.id[a] = n
			genreAt = append(genreAt, genre[a])
		}
		k := [2]int64{kind, key}
		if baskets[k] == nil {
			baskets[k] = map[int32]bool{}
		}
		baskets[k][n] = true
		return a
	}
	like := func(user int64, a string, w float64) {
		if t.likes[user] == nil {
			t.likes[user] = map[string]float64{}
		}
		t.likes[user][a] += w
		if t.byGenre[user] == nil {
			t.byGenre[user] = map[string]float64{}
		}
		t.byGenre[user][""] += w
		if g := unified(genre[a]); g != "" {
			t.byGenre[user][g] += w
		}
	}
	each := func(q string, fn func(key, at int64, path, artist string), args ...any) error {
		rows, err := l.DB.Query(q, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var key, at int64
			var path, artist string
			if err := rows.Scan(&key, &at, &path, &artist); err != nil {
				return err
			}
			fn(key, at, path, artist)
		}
		return rows.Err()
	}
	if err := each(`SELECT pt.playlist_id, 0, pt.path, t.artist_dir FROM playlist_tracks pt JOIN tracks t ON t.path = pt.path`,
		func(key, _ int64, _, artist string) { add(0, key, artist) }); err != nil {
		return nil, err
	}
	if err := each(`SELECT l.user_id, l.at, l.path, t.artist_dir FROM likes l JOIN tracks t ON t.path = l.path`,
		func(user, _ int64, _, artist string) { like(user, add(1, user, artist), 3) }); err != nil {
		return nil, err
	}
	var session, lastUser, lastAt int64
	if err := each(`SELECT p.user_id, p.at, p.path, t.artist_dir FROM plays p JOIN tracks t ON t.path = p.path WHERE p.at < ? ORDER BY p.user_id, p.at`,
		func(user, at int64, path, artist string) {
			if user != lastUser || at-lastAt > 30*60*1000 {
				session++
			}
			lastUser, lastAt = user, at
			like(user, add(2, session, artist), 1)
			t.plays[path]++
		}, until); err != nil {
		return nil, err
	}
	n := make([]float32, len(t.id))
	for _, b := range baskets {
		// Una lista con cientos de artistas («toda mi música») no dice quién se parece a quién.
		if len(b) < 2 || len(b) > 150 {
			continue
		}
		// Una lista variada (salsa, rock y reguetón revueltos) no vuelve parecidos a todos sus artistas: dos con
		// género conocido solo suman si sus géneros se parecen; uno sin clasificar solo aprende de listas de una
		// sola familia (7 de cada 10, como inherit).
		ids := slices.Collect(maps.Keys(b))
		families, known, top := map[string]int{}, 0, 0
		for _, a := range ids {
			if g := genreAt[a]; g != "" {
				f := familyOf(g)
				families[f]++
				known++
				top = max(top, families[f])
			}
		}
		pure := top*10 >= known*7
		for i, a := range ids {
			n[a]++
			for _, c := range ids[i+1:] {
				if ga, gc := genreAt[a], genreAt[c]; closeness(ga, gc) > 0 || (pure && (ga == "" || gc == "")) {
					t.pair[pairKey(a, c)]++
				}
			}
		}
	}
	for k, co := range t.pair {
		// Coseno, con +2 abajo: una sola coincidencia entre dos artistas poco vistos no vale como certeza.
		t.pair[k] = co / (float32(math.Sqrt(float64(n[int32(k>>32)]*n[int32(k)]))) + 2)
	}
	return t, nil
}

// tastes da lo aprendido sin hacer esperar a nadie: si está viejo (o aún no existe) se rehace aparte y mientras
// tanto sirve el anterior (o uno vacío: las sugerencias salen solo por género).
func (l *Library) tastes() *taste {
	t := l.taste.Load()
	if (t == nil || time.Since(t.at) > time.Hour) && l.tasteMu.TryLock() {
		go func() {
			defer l.tasteMu.Unlock()
			if nt, err := l.learn(0); err != nil {
				log.Print("afinidad entre artistas: ", err)
			} else {
				l.taste.Store(nt)
			}
		}()
	}
	if t == nil {
		return &taste{}
	}
	return t
}

// listener es lo reciente de quienes escuchan: no espera a la hora de tastes.
type listener struct {
	ids           []int64
	heard         map[string]bool // oído en las últimas 3 h: no se repite
	skipped       map[string]bool // sugerencias que saltó en los últimos 60 días
	skippedArtist map[string]int  // lo mismo, por carpeta de artista
}

// listenerOf busca a los usuarios por nombre (la sala los conoce así). Un error solo deja las sugerencias sin lo personal.
func (l *Library) listenerOf(users []string) listener {
	who := listener{heard: map[string]bool{}, skipped: map[string]bool{}, skippedArtist: map[string]int{}}
	if len(users) == 0 {
		return who
	}
	in := func(n int) string { return `(?` + strings.Repeat(",?", n-1) + `)` }
	args := make([]any, len(users))
	for i, u := range users {
		args[i] = u
	}
	paths := func(q string, args []any, fn func(path string)) {
		rows, err := l.DB.Query(q, args...)
		if err != nil {
			log.Print("sugerencias: ", err)
			return
		}
		defer rows.Close()
		for rows.Next() {
			var p string
			rows.Scan(&p)
			fn(p)
		}
	}
	rows, err := l.DB.Query(`SELECT id FROM users WHERE name IN `+in(len(users)), args...)
	if err != nil {
		log.Print("sugerencias: ", err)
		return who
	}
	for rows.Next() {
		var id int64
		rows.Scan(&id)
		who.ids = append(who.ids, id)
	}
	rows.Close()
	if len(who.ids) == 0 {
		return who
	}
	now := time.Now()
	ids := make([]any, len(who.ids)+1)
	for i, id := range who.ids {
		ids[i+1] = id
	}
	ids[0] = now.Add(-3 * time.Hour).UnixMilli()
	paths(`SELECT path FROM plays WHERE at > ? AND user_id IN `+in(len(who.ids)), ids, func(p string) { who.heard[p] = true })
	ids[0] = now.Add(-60 * 24 * time.Hour).UnixMilli()
	paths(`SELECT path FROM skips WHERE auto = 1 AND at > ? AND user_id IN `+in(len(who.ids)), ids, func(p string) {
		who.skipped[p] = true
		dir, _, _ := strings.Cut(p, "/")
		who.skippedArtist[dir]++
	})
	return who
}

// Suggest devuelve hasta n pistas para seguir después de seeds (rutas; lo último que se puso a mano), sin las de
// have (lo que ya está en la cola), pensadas para users (nombres). Sin semillas salen por el gusto de users, y si
// tampoco tienen historial, lo que más se oye en PaloBox.
// Van a sonar después de after (rutas, la más reciente al final): salen ordenadas para no repetir artista seguido.
func (l *Library) Suggest(n int, seeds, after []string, have map[string]bool, users []string) ([]Track, error) {
	s, err := l.snap()
	if err != nil {
		return nil, err
	}
	out := s.suggest(n, seeds, have, l.tastes(), l.listenerOf(users))
	recent := make([]string, len(after))
	for i, p := range after {
		recent[i], _, _ = strings.Cut(p, "/")
	}
	spread(out, recent)
	return out, nil
}

// artistGap es cuántas pistas de otros artistas van entre dos del mismo.
const artistGap = 3

// spread reordena ts para que un artista no vuelva antes de artistGap pistas, contando las de recent (carpetas de
// artista de lo que suena justo antes). Mueve lo menos posible el orden por puntaje; si los artistas no alcanzan,
// acorta la distancia en vez de dejar pistas por fuera.
func spread(ts []Track, recent []string) {
	at := func(k int) string { // artista del puesto k; los negativos son lo que suena antes
		if k >= 0 {
			return ts[k].ArtistPath
		}
		if k += len(recent); k >= 0 {
			return recent[k]
		}
		return "\x00"
	}
	move := func(from, to int) { // from >= to
		t := ts[from]
		copy(ts[to+1:from+1], ts[to:from])
		ts[to] = t
	}
next:
	for i := range ts {
		for gap := artistGap; gap > 0; gap-- {
			for k := i; k < len(ts); k++ {
				if a := ts[k].ArtistPath; !slices.ContainsFunc([]int{1, 2, 3}[:gap], func(g int) bool { return at(i-g) == a }) {
					move(k, i)
					continue next
				}
			}
		}
		// Solo quedan pistas del artista que acaba de salir: esta se devuelve al hueco más cercano donde no toque otra suya.
		for p := i - 1; p >= 0; p-- {
			if a := ts[i].ArtistPath; at(p) != a && at(p-1) != a {
				move(i, p)
				break
			}
		}
	}
}

func (s *snapshot) suggest(n int, seeds []string, have map[string]bool, ta *taste, who listener) []Track {
	type seed struct{ artist, genre string }
	var from []seed
	isSeed := map[string]bool{}
	for _, p := range seeds {
		if dir, _, ok := strings.Cut(p, "/"); ok {
			a := fold(dir)
			from = append(from, seed{a, s.genre[a]})
			isSeed[p] = true
		}
	}
	year, years := 0, 0
	for i := range s.tracks {
		if t := &s.tracks[i]; t.Year > 0 && isSeed[t.Path] {
			year, years = year+t.Year, years+1
		}
	}
	if years > 0 {
		year /= years
	}

	// Sin semillas ni historial (alguien que acaba de llegar abre Inicio) manda lo que más oyen los demás.
	pop := wPop
	if len(from) == 0 {
		pop = wCold
		for _, id := range who.ids {
			if len(ta.likes[id]) > 0 {
				pop = wPop
			}
		}
	}

	// Lo que depende solo del artista se calcula una vez por artista.
	type score struct{ related, extra float64 }
	artists := make(map[string]score, len(s.artists))
	of := func(dir string) score {
		if v, ok := artists[dir]; ok {
			return v
		}
		a := fold(dir)
		var v score
		for _, sd := range from {
			v.related += wNear*ta.near(a, sd.artist) + closeness(s.genre[a], sd.genre)
		}
		if len(from) > 0 {
			v.related /= float64(len(from))
		}
		heard, share := 0.0, 0.0
		g := unified(s.genre[a])
		for _, id := range who.ids {
			heard = max(heard, ta.likes[id][a])
			if total := ta.byGenre[id][""]; total > 0 && g != "" {
				share = max(share, ta.byGenre[id][g]/total)
			}
		}
		v.extra = wTaste*min(1, math.Log1p(heard)/logTaste) + wTasteGenre*share - wSkipArtist*float64(min(3, who.skippedArtist[dir]))
		artists[dir] = v
		return v
	}

	type cand struct {
		i     int
		score float64
	}
	cands := make([]cand, 0, len(s.tracks))
	for i := range s.tracks {
		t := &s.tracks[i]
		if have[t.Path] || isSeed[t.Path] || who.heard[t.Path] {
			continue
		}
		a := of(t.ArtistPath)
		sc := a.related + a.extra + wNoise*rand.Float64()
		if n := ta.plays[t.Path]; n > 0 {
			sc += pop * min(1, math.Log1p(float64(n))/logPop)
		}
		if who.skipped[t.Path] { // una sugerencia que saltó no vuelve por parecida que sea
			sc -= wSkipTrack
		} else if a.related > 0 {
			sc += wRelated
		}
		if year > 0 && t.Year > 0 {
			sc += wEra * (1 - min(20, math.Abs(float64(t.Year-year)))/20)
		}
		cands = append(cands, cand{i, sc})
	}
	slices.SortFunc(cands, func(a, b cand) int { return cmp.Compare(b.score, a.score) })

	out, per := []Track{}, map[string]int{}
	// El tope por artista solo se suelta si la biblioteca no da para más.
	for _, each := range []int{perArtist, len(cands)} {
		for k := range cands {
			if len(out) >= n {
				return out
			}
			c := &cands[k]
			if c.i < 0 {
				continue
			}
			if t := s.tracks[c.i]; per[t.ArtistPath] < each {
				per[t.ArtistPath]++
				out = append(out, t)
				c.i = -1
			}
		}
	}
	return out
}
