package music

// Letras: se piden a LRCLIB (lrclib.net, gratis y sin llave) la primera vez que alguien abre la de una canción y
// quedan en la base. A LRCLIB solo le llegan el título y el artista.
// shortcut: sin conexión no hay letra (no se guarda con la descarga); guardarla en el celular si hace falta.

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io/fs"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"palobox/internal/httpx"
)

const lyricsRetry = 30 * 24 * time.Hour // una canción sin letra se vuelve a buscar pasado este tiempo

// Lyrics devuelve la letra de ?path=: synced (formato LRC, con el segundo de cada verso) y plain; vacías si no hay.
func (l *Library) Lyrics(w http.ResponseWriter, r *http.Request, u httpx.User) error {
	ts, err := l.tracks(`WHERE t.path = ?`, r.URL.Query().Get("path"))
	if err != nil {
		return err
	}
	if len(ts) == 0 {
		return fs.ErrNotExist
	}
	t := ts[0]
	var synced, plain string
	var at int64
	err = l.DB.QueryRow(`SELECT synced, plain, at FROM lyrics WHERE path = ?`, t.Path).Scan(&synced, &plain, &at)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	if err == sql.ErrNoRows || (synced == "" && plain == "" && time.Since(time.UnixMilli(at)) > lyricsRetry) {
		if synced, plain, err = l.fetchLyrics(r.Context(), t); err != nil {
			return httpx.Error(502, "No se pudo consultar la letra. Intenta más tarde.") // sin guardar: se reintenta la próxima vez
		}
		if _, err := l.DB.Exec(`INSERT OR REPLACE INTO lyrics(path, synced, plain, at) VALUES(?, ?, ?, ?)`, t.Path, synced, plain, time.Now().UnixMilli()); err != nil {
			return err
		}
	}
	return httpx.WriteJSON(w, 200, map[string]string{"synced": synced, "plain": plain})
}

// fetchLyrics busca la canción en LRCLIB y escoge la versión de la misma duración (la sincronizada de otra versión
// iría corrida); si ninguna coincide, solo el texto de la primera.
func (l *Library) fetchLyrics(ctx context.Context, t track) (synced, plain string, err error) {
	base := l.LyricsURL
	if base == "" {
		base = "https://lrclib.net"
	}
	artist := t.ArtistPath // la carpeta: la etiqueta trae a los invitados («A/B/C»)
	if artist == "" {
		artist = t.Artist
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", base+"/api/search?"+url.Values{"track_name": {t.Title}, "artist_name": {artist}}.Encode(), nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("User-Agent", "music-player/1.0")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", "", err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return "", "", fmt.Errorf("lrclib: %s", res.Status)
	}
	var found []struct {
		Duration                  float64
		SyncedLyrics, PlainLyrics string
	}
	if err := json.NewDecoder(http.MaxBytesReader(nil, res.Body, 4<<20)).Decode(&found); err != nil {
		return "", "", err
	}
	for _, f := range found {
		if t.Dur > 0 && math.Abs(f.Duration-t.Dur) > 3 {
			continue
		}
		if f.SyncedLyrics != "" { // la primera sincronizada gana; si no hay, el texto de la primera que coincida
			return f.SyncedLyrics, f.PlainLyrics, nil
		}
		if plain == "" {
			plain = f.PlainLyrics
		}
	}
	if plain == "" && len(found) > 0 {
		plain = found[0].PlainLyrics
	}
	return "", strings.TrimSpace(plain), nil
}
