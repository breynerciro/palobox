package music

// Mixes de Inicio (uno por cada género que más oye el usuario y uno de lo que nunca ha oído) y el resumen del año.
// Todo sale del historial (plays) y del mismo recomendador de la cola (recommend.go).

import (
	"net/http"
	"slices"
	"time"

	"palobox/internal/httpx"
)

const (
	mixTracks = 30
	mixGenres = 4
	mixSeeds  = 5
	mixDays   = 90 // el gusto que cuenta para los mixes: lo oído en este tiempo
)

type mix struct {
	Key    string  `json:"key"` // «familia/género», o "descubre"
	Tracks []Track `json:"tracks"`
}

// mixes arma los del usuario: cada uno empieza por lo que más oye de ese género y sigue con lo parecido del mismo
// género o familia. La interfaz les pone nombre. Cambian en cada pedido (el recomendador tiene algo de azar).
func (l *Library) mixes(u httpx.User) ([]mix, error) {
	s, err := l.snap()
	if err != nil {
		return nil, err
	}
	rows, err := l.DB.Query(`SELECT path, SUM(at > ?) FROM plays WHERE user_id = ? GROUP BY path ORDER BY 2 DESC, path`,
		time.Now().Add(-mixDays*24*time.Hour).UnixMilli(), u.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	heard, count, seeds := map[string]bool{}, map[string]int{}, map[string][]string{}
	var genres []string
	for rows.Next() {
		var p string
		var n int
		if err := rows.Scan(&p, &n); err != nil {
			return nil, err
		}
		heard[p] = true
		g := unified(s.genreOf(p))
		if n == 0 || g == "" {
			continue
		}
		if count[g] == 0 {
			genres = append(genres, g)
		}
		count[g] += n
		if len(seeds[g]) < mixSeeds {
			seeds[g] = append(seeds[g], p)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.SortStableFunc(genres, func(a, b string) int { return count[b] - count[a] })
	ta, who := l.tastes(), l.listenerOf([]string{u.Name})
	who.heard = map[string]bool{} // un mix sí puede traer lo que sonó hace un rato
	out := []mix{}
	for _, g := range genres {
		if len(out) == mixGenres {
			break
		}
		if len(seeds[g]) < 3 { // con menos no hay gusto que seguir
			continue
		}
		ts, err := l.ByPaths(seeds[g])
		if err != nil {
			return nil, err
		}
		for _, t := range s.suggest(mixTracks*5, seeds[g], nil, ta, who) {
			if len(ts) < mixTracks && closeness(s.genreOf(t.Path), g) >= 1.2 {
				ts = append(ts, t)
			}
		}
		if len(ts) >= 10 {
			spread(ts, nil)
			out = append(out, mix{g, ts})
		}
	}
	if len(heard) > 0 {
		if ts := s.suggest(mixTracks, nil, heard, ta, who); len(ts) >= 10 {
			spread(ts, nil)
			out = append(out, mix{"descubre", ts})
		}
	}
	return out, nil
}

func (l *Library) Mixes(w http.ResponseWriter, r *http.Request, u httpx.User) error {
	l.fresh()
	out, err := l.mixes(u)
	if err != nil {
		return err
	}
	return httpx.WriteJSON(w, 200, out)
}

// Summary es el resumen del año en curso del usuario: cuánto oyó y qué fue lo que más.
func (l *Library) Summary(w http.ResponseWriter, r *http.Request, u httpx.User) error {
	l.fresh()
	s, err := l.snap()
	if err != nil {
		return err
	}
	now := time.Now()
	from := time.Date(now.Year(), 1, 1, 0, 0, 0, 0, now.Location()).UnixMilli()
	var plays int
	var secs float64
	if err := l.DB.QueryRow(`SELECT COUNT(*), COALESCE(SUM(t.dur), 0) FROM plays p JOIN tracks t ON t.path = p.path WHERE p.user_id = ? AND p.at >= ?`, u.ID, from).
		Scan(&plays, &secs); err != nil {
		return err
	}
	top, err := l.tracks(`JOIN (SELECT path, COUNT(*) c FROM plays WHERE user_id = ? AND at >= ? GROUP BY path) p ON p.path = t.path
		ORDER BY p.c DESC, t.path LIMIT 5`, u.ID, from)
	if err != nil {
		return err
	}
	rows, err := l.DB.Query(`SELECT t.artist_dir, COUNT(*) FROM plays p JOIN tracks t ON t.path = p.path
		WHERE p.user_id = ? AND p.at >= ? AND t.artist_dir <> '' GROUP BY 1 ORDER BY 2 DESC, 1`, u.ID, from)
	if err != nil {
		return err
	}
	defer rows.Close()
	type heard struct {
		Path  string `json:"path"`
		Name  string `json:"name"`
		Plays int    `json:"plays"`
	}
	artists, byGenre, genres, total := []heard{}, map[string]int{}, []string{}, 0
	for rows.Next() {
		total++
		var a heard
		if err := rows.Scan(&a.Path, &a.Plays); err != nil {
			return err
		}
		a.Name = a.Path
		if len(artists) < 5 {
			artists = append(artists, a)
		}
		if g := unified(s.genre[fold(a.Path)]); g != "" {
			if byGenre[g] == 0 {
				genres = append(genres, g)
			}
			byGenre[g] += a.Plays
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	slices.SortStableFunc(genres, func(a, b string) int { return byGenre[b] - byGenre[a] })
	return httpx.WriteJSON(w, 200, map[string]any{"year": now.Year(), "plays": plays, "minutes": int(secs / 60), "artists": total,
		"topTracks": top, "topArtists": artists, "genres": genres[:min(3, len(genres))]})
}
