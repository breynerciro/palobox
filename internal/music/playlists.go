package music

// Playlists de cada usuario: las que arma en la app y las de Spotify que descargó spotDL.
// Como en Spotify, nacen públicas: las demás cuentas las encuentran en Buscar, las oyen y las guardan en Tu
// biblioteca (tabla saved, kind 'playlist', path = id), pero solo su dueño las cambia o las vuelve privadas.
// Colaborativa (collab): quien la ve también le agrega, quita y reordena canciones; el nombre, la descripción, la
// carátula y borrarla siguen siendo del dueño. Las carpetas (playlist_folder) son de cada quien, también para las guardadas.

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"palobox/internal/httpx"
)

type playlist struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Updated int64  `json:"updated"`
	Tracks  int    `json:"tracks"`
	Cover   string `json:"cover"` // carpeta del álbum de su primera pista
	Owner   string `json:"owner"`
	Mine    bool   `json:"mine"`
	Public  bool   `json:"public"`
	Collab  bool   `json:"collab"`
	Descr   string `json:"descr"`
	Art     int64  `json:"art"`    // ms; cuándo se subió su carátula propia, 0 = no tiene
	Folder  string `json:"folder"` // carpeta donde la tiene este usuario, "" = suelta
}

// savedPlaylist dice si u guardó la playlist p (alias de la consulta) en Tu biblioteca.
const savedPlaylist = `EXISTS(SELECT 1 FROM saved s WHERE s.user_id = ?1 AND s.kind = 'playlist' AND s.path = CAST(p.id AS TEXT))`

// playlists devuelve las de u y las públicas de otros que guardó; con all, todas las públicas con canciones (Buscar).
func (l *Library) playlists(u httpx.User, all bool) ([]playlist, error) {
	others := `p.public AND ` + savedPlaylist
	if all {
		others = `p.public AND EXISTS(SELECT 1 FROM playlist_tracks e WHERE e.playlist_id = p.id)`
	}
	rows, err := l.DB.Query(`SELECT p.id, p.name, p.updated, COUNT(t.path),
		COALESCE((SELECT x.album_dir FROM playlist_tracks f JOIN tracks x ON x.path = f.path WHERE f.playlist_id = p.id ORDER BY f.pos LIMIT 1), ''),
		COALESCE(o.name, ''), p.user_id = ?1, p.public, p.collab, p.descr, p.art,
		COALESCE((SELECT folder FROM playlist_folder WHERE user_id = ?1 AND playlist_id = p.id), '')
		FROM playlists p LEFT JOIN users o ON o.id = p.user_id LEFT JOIN playlist_tracks pt ON pt.playlist_id = p.id LEFT JOIN tracks t ON t.path = pt.path
		WHERE p.user_id = ?1 OR (`+others+`) GROUP BY p.id ORDER BY p.user_id = ?1 DESC, p.updated DESC, p.id DESC`, u.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []playlist{}
	for rows.Next() {
		var p playlist
		if err := rows.Scan(&p.ID, &p.Name, &p.Updated, &p.Tracks, &p.Cover, &p.Owner, &p.Mine, &p.Public, &p.Collab, &p.Descr, &p.Art, &p.Folder); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// playlistInput lee el nombre y, al crear, las canciones con las que nace (las de una playlist por descripción).
func playlistInput(w http.ResponseWriter, r *http.Request) (string, []string, error) {
	var in struct {
		Name  string
		Paths []string
	}
	if err := httpx.ReadJSON(w, r, &in); err != nil {
		return "", nil, err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || len(name) > 100 || len(in.Paths) > 500 {
		return "", nil, httpx.Error(400, "Escribe un nombre de hasta 100 caracteres.")
	}
	return name, in.Paths, nil
}

// ownPlaylist devuelve el id de la playlist de la ruta solo si es de este usuario; si no, 404.
func (l *Library) ownPlaylist(r *http.Request, u httpx.User) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return 0, fs.ErrNotExist
	}
	return id, l.DB.QueryRow(`SELECT id FROM playlists WHERE id = ? AND user_id = ?`, id, u.ID).Scan(&id)
}

// editPlaylist es ownPlaylist más las colaborativas públicas de otros: para agregar, quitar y reordenar canciones.
func (l *Library) editPlaylist(r *http.Request, u httpx.User) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return 0, fs.ErrNotExist
	}
	return id, l.DB.QueryRow(`SELECT id FROM playlists WHERE id = ? AND (user_id = ? OR (public AND collab))`, id, u.ID).Scan(&id)
}

// seePlaylist: la propia o una pública de otra cuenta; una privada ajena no existe (404).
func (l *Library) seePlaylist(r *http.Request, u httpx.User) (id, art int64, err error) {
	return id, art, l.DB.QueryRow(`SELECT id, art FROM playlists WHERE CAST(id AS TEXT) = ? AND (user_id = ? OR public)`, r.PathValue("id"), u.ID).Scan(&id, &art)
}

func (l *Library) touchPlaylist(id int64) {
	l.DB.Exec(`UPDATE playlists SET updated = ? WHERE id = ?`, time.Now().UnixMilli(), id)
}

// ImportPlaylist deja a owner la playlist de Spotify que acaba de descargar (trabajo job), con sus canciones en
// orden. Una sola vez por trabajo: si después la borra o la cambia, no vuelve. Si ya tiene una con ese nombre
// (la pidió antes), le agrega al final las que falten en vez de duplicarla.
func (l *Library) ImportPlaylist(owner, job, name string, paths []string) {
	name = strings.TrimSpace(name)
	if r := []rune(name); len(r) > 100 {
		name = string(r[:100])
	}
	if name == "" || len(paths) == 0 {
		return
	}
	// Se consulta antes: el mismo trabajo se vuelve a anunciar en cada consulta y no vale una escritura cada vez.
	var one int
	if l.DB.QueryRow(`SELECT 1 FROM spotdl_done WHERE job = ?`, job).Scan(&one) == nil {
		return
	}
	if err := l.importPlaylist(owner, job, name, paths); err != nil {
		log.Print("playlist de Spotify: ", err)
		return
	}
	l.inherit(paths)
}

// importPlaylist hace la marca del trabajo y la playlist en una sola transacción: si algo falla a la mitad no
// queda nada, y el trabajo se vuelve a intentar.
func (l *Library) importPlaylist(owner, job, name string, paths []string) error {
	tx, err := l.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`INSERT OR IGNORE INTO spotdl_done(job) VALUES(?)`, job)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil
	}
	var uid, id int64
	if err := tx.QueryRow(`SELECT id FROM users WHERE name = ?`, owner).Scan(&uid); err == sql.ErrNoRows {
		return tx.Commit() // la cuenta ya no existe: queda solo la marca
	} else if err != nil {
		return err
	}
	now := time.Now().UnixMilli()
	if err := tx.QueryRow(`SELECT id FROM playlists WHERE user_id = ? AND name = ?`, uid, name).Scan(&id); err == sql.ErrNoRows {
		res, err := tx.Exec(`INSERT INTO playlists(user_id, name, updated) VALUES(?, ?, ?)`, uid, name, now)
		if err != nil {
			return err
		}
		id, _ = res.LastInsertId()
	} else if err != nil {
		return err
	}
	for _, p := range paths {
		if t := l.twin(tx, p); t != "" {
			p = t
		}
		if _, err := tx.Exec(`INSERT OR IGNORE INTO playlist_tracks(playlist_id, path, pos)
			VALUES(?, ?, (SELECT COALESCE(MAX(pos), -1) + 1 FROM playlist_tracks WHERE playlist_id = ?))`, id, p, id); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`UPDATE playlists SET updated = ? WHERE id = ?`, now, id); err != nil {
		return err
	}
	return tx.Commit()
}

// twin devuelve, para una ruta que no está en el índice, la pista del mismo artista con el mismo nombre de archivo
// ("" si no hay): la limpieza de duplicados pudo borrar justo la copia que spotDL anunció. Si el archivo sigue en
// disco es que aún no se indexó, y la del mismo nombre puede ser otra canción (otro álbum): se deja la anunciada.
func (l *Library) twin(q interface {
	QueryRow(string, ...any) *sql.Row
}, p string) string {
	if _, err := os.Stat(filepath.Join(l.musicRoot(), p)); err == nil {
		return ""
	}
	artist, _, ok := strings.Cut(p, "/")
	if !ok {
		return ""
	}
	var t string
	// Igualdad sobre el final de la ruta y no LIKE: los nombres traen % y _.
	q.QueryRow(`SELECT path FROM tracks WHERE artist_dir = ?1 AND substr(path, -length(?2)) = ?2
		AND NOT EXISTS(SELECT 1 FROM tracks WHERE path = ?3) ORDER BY path LIMIT 1`, artist, "/"+path.Base(p), p).Scan(&t)
	return t
}

// repairPlaylists pasa a su gemela las canciones de playlist que apuntan a una copia ya borrada; si la gemela ya
// está en la playlist, la fila queda quieta (no se ve).
func (l *Library) repairPlaylists() {
	rows, err := l.DB.Query(`SELECT DISTINCT path FROM playlist_tracks WHERE path NOT IN (SELECT path FROM tracks)`)
	if err != nil {
		log.Print("limpieza de música: ", err)
		return
	}
	var lost []string
	for rows.Next() {
		var p string
		rows.Scan(&p)
		lost = append(lost, p)
	}
	rows.Close()
	for _, p := range lost {
		if t := l.twin(l.DB, p); t != "" {
			l.DB.Exec(`UPDATE OR IGNORE playlist_tracks SET path = ? WHERE path = ?`, t, p)
		}
	}
}

func (l *Library) PlaylistCreate(w http.ResponseWriter, r *http.Request, u httpx.User) error {
	name, paths, err := playlistInput(w, r)
	if err != nil {
		return err
	}
	tx, err := l.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`INSERT INTO playlists(user_id, name, updated) VALUES(?, ?, ?)`, u.ID, name, time.Now().UnixMilli())
	if err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	for i, p := range paths { // solo entran pistas del índice: lo demás se ignora
		if _, err := tx.Exec(`INSERT OR IGNORE INTO playlist_tracks(playlist_id, path, pos) SELECT ?, path, ? FROM tracks WHERE path = ?`, id, i, p); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return httpx.WriteJSON(w, 200, map[string]any{"id": id, "name": name})
}

func (l *Library) PlaylistGet(w http.ResponseWriter, r *http.Request, u httpx.User) error {
	// La propia o una pública de otra cuenta; una privada ajena no existe (404).
	var p playlist
	var saved int64
	if err := l.DB.QueryRow(`SELECT p.id, p.name, COALESCE(o.name, ''), p.user_id = ?1, p.public, p.collab, p.descr, p.art,
		COALESCE((SELECT folder FROM playlist_folder WHERE user_id = ?1 AND playlist_id = p.id), ''),
		COALESCE((SELECT s.at FROM saved s WHERE s.user_id = ?1 AND s.kind = 'playlist' AND s.path = CAST(p.id AS TEXT)), 0)
		FROM playlists p LEFT JOIN users o ON o.id = p.user_id WHERE p.id = ?2 AND (p.user_id = ?1 OR p.public)`, u.ID, r.PathValue("id")).
		Scan(&p.ID, &p.Name, &p.Owner, &p.Mine, &p.Public, &p.Collab, &p.Descr, &p.Art, &p.Folder, &saved); err != nil {
		return err
	}
	l.fresh()
	ts, err := l.tracks(`JOIN playlist_tracks pt ON pt.path = t.path WHERE pt.playlist_id = ? ORDER BY pt.pos, pt.rowid`, p.ID)
	if err != nil {
		return err
	}
	return httpx.WriteJSON(w, 200, map[string]any{"id": p.ID, "name": p.Name, "owner": p.Owner, "mine": p.Mine, "public": p.Public, "collab": p.Collab,
		"descr": p.Descr, "art": p.Art, "folder": p.Folder, "saved": saved, "tracks": ts})
}

// PlaylistEdit cambia lo que llegue: nombre, descripción, pública o privada, colaborativa. Privada, quienes la
// guardaron dejan de verla; si vuelve a ser pública, les reaparece.
func (l *Library) PlaylistEdit(w http.ResponseWriter, r *http.Request, u httpx.User) error {
	id, err := l.ownPlaylist(r, u)
	if err != nil {
		return err
	}
	var in struct {
		Name, Descr    *string
		Public, Collab *bool
	}
	if err := httpx.ReadJSON(w, r, &in); err != nil {
		return err
	}
	set := func(col string, v any) {
		if err == nil {
			_, err = l.DB.Exec(`UPDATE playlists SET `+col+` = ? WHERE id = ?`, v, id)
		}
	}
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" || len(name) > 100 {
			return httpx.Error(400, "Escribe un nombre de hasta 100 caracteres.")
		}
		set("name", name)
		set("updated", time.Now().UnixMilli())
	}
	if in.Descr != nil {
		d := strings.TrimSpace(*in.Descr)
		if len(d) > 300 {
			return httpx.Error(400, "La descripción admite hasta 300 caracteres.")
		}
		set("descr", d)
	}
	if in.Public != nil {
		set("public", *in.Public)
	}
	if in.Collab != nil {
		set("collab", *in.Collab)
	}
	return err
}

// Carátula propia: la imagen subida queda en .palobox/covers/<id> y se sirve como miniatura, igual que las demás.

func (l *Library) coverFile(id int64) string {
	return filepath.Join(l.Data, ".palobox", "covers", strconv.FormatInt(id, 10))
}

// coverThumb es la miniatura de la carátula de id subida en art, hecha desde src (la primera vez).
func (l *Library) coverThumb(id, art int64, src string) (string, error) {
	sum := sha256.Sum256(fmt.Appendf(nil, "playlist|%d|%d", id, art))
	return l.Thumbs.Get(hex.EncodeToString(sum[:]), src, "image", "t")
}

func (l *Library) PlaylistCoverPut(w http.ResponseWriter, r *http.Request, u httpx.User) error {
	id, err := l.ownPlaylist(r, u)
	if err != nil {
		return err
	}
	img, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8<<20))
	if err != nil {
		return httpx.Error(400, "La imagen pesa más de 8 MB.")
	}
	if err := os.MkdirAll(filepath.Dir(l.coverFile(id)), 0o755); err != nil {
		return err
	}
	// Aparte hasta saber que es una imagen: una que no sirve no le quita a la playlist la carátula que tenía.
	tmp := l.coverFile(id) + ".new"
	defer os.Remove(tmp)
	if err := os.WriteFile(tmp, img, 0o644); err != nil {
		return err
	}
	art := time.Now().UnixMilli()
	if _, err := l.coverThumb(id, art, tmp); err != nil {
		return httpx.Error(400, "No se pudo leer la imagen. Prueba con un JPG o PNG.")
	}
	if err := os.Rename(tmp, l.coverFile(id)); err != nil {
		return err
	}
	if _, err := l.DB.Exec(`UPDATE playlists SET art = ? WHERE id = ?`, art, id); err != nil {
		return err
	}
	return httpx.WriteJSON(w, 200, map[string]any{"art": art})
}

func (l *Library) PlaylistCoverDelete(w http.ResponseWriter, r *http.Request, u httpx.User) error {
	id, err := l.ownPlaylist(r, u)
	if err != nil {
		return err
	}
	os.Remove(l.coverFile(id))
	_, err = l.DB.Exec(`UPDATE playlists SET art = 0 WHERE id = ?`, id)
	return err
}

func (l *Library) PlaylistCover(w http.ResponseWriter, r *http.Request, u httpx.User) error {
	id, art, err := l.seePlaylist(r, u)
	if err != nil {
		return err
	}
	if art == 0 {
		return fs.ErrNotExist
	}
	dst, err := l.coverThumb(id, art, l.coverFile(id))
	if err != nil {
		return err
	}
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable") // la dirección lleva ?v=art
	http.ServeFile(w, r, dst)
	return nil
}

// PlaylistFolder pone la playlist (propia o guardada) en una carpeta de este usuario; "" la saca. Una carpeta
// existe mientras tenga playlists.
func (l *Library) PlaylistFolder(w http.ResponseWriter, r *http.Request, u httpx.User) error {
	id, _, err := l.seePlaylist(r, u)
	if err != nil {
		return err
	}
	var in struct{ Folder string }
	if err := httpx.ReadJSON(w, r, &in); err != nil {
		return err
	}
	name := strings.TrimSpace(in.Folder)
	if len(name) > 100 || strings.Contains(name, "/") { // la carpeta va en la ruta de la interfaz (#/musica/carpeta/nombre)
		return httpx.Error(400, "Escribe un nombre de hasta 100 caracteres, sin «/».")
	}
	if name == "" {
		_, err = l.DB.Exec(`DELETE FROM playlist_folder WHERE user_id = ? AND playlist_id = ?`, u.ID, id)
	} else {
		_, err = l.DB.Exec(`INSERT OR REPLACE INTO playlist_folder(user_id, playlist_id, folder) VALUES(?, ?, ?)`, u.ID, id, name)
	}
	return err
}

func (l *Library) PlaylistDelete(w http.ResponseWriter, r *http.Request, u httpx.User) error {
	id, err := l.ownPlaylist(r, u)
	if err != nil {
		return err
	}
	if _, err := l.DB.Exec(`DELETE FROM playlist_tracks WHERE playlist_id = ?`, id); err != nil {
		return err
	}
	// SQLite reutiliza los id: sin esto, quien la guardó vería después la playlist nueva que herede el número.
	if _, err := l.DB.Exec(`DELETE FROM saved WHERE kind = 'playlist' AND path = ?`, strconv.FormatInt(id, 10)); err != nil {
		return err
	}
	if _, err := l.DB.Exec(`DELETE FROM playlist_folder WHERE playlist_id = ?`, id); err != nil {
		return err
	}
	os.Remove(l.coverFile(id))
	_, err = l.DB.Exec(`DELETE FROM playlists WHERE id = ?`, id)
	return err
}

// PlaylistAdd agrega al final una canción (path) o varias (paths: copiar otra playlist); de las varias solo entran
// las del índice, y las que ya estaban se saltan.
func (l *Library) PlaylistAdd(w http.ResponseWriter, r *http.Request, u httpx.User) error {
	id, err := l.editPlaylist(r, u)
	if err != nil {
		return err
	}
	var in struct {
		Path  string
		Paths []string
	}
	// 1 MiB, como el orden: una playlist grande no cabe en los 64 KB de ReadJSON.
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in) != nil {
		return httpx.Error(400, "petición inválida")
	}
	known := `FROM tracks WHERE path = ?2`
	if in.Paths == nil {
		rel, err := l.musicRel(in.Path)
		if err != nil {
			return err
		}
		in.Paths, known = []string{rel}, `WHERE ?2 <> ''` // ya validada contra el disco: entra aunque aún no esté en el índice
	}
	tx, err := l.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var n int64
	for _, p := range in.Paths {
		res, err := tx.Exec(`INSERT OR IGNORE INTO playlist_tracks(playlist_id, path, pos)
			SELECT ?1, ?2, (SELECT COALESCE(MAX(pos), -1) + 1 FROM playlist_tracks WHERE playlist_id = ?1) `+known, id, p)
		if err != nil {
			return err
		}
		k, _ := res.RowsAffected()
		n += k
	}
	if _, err := tx.Exec(`UPDATE playlists SET updated = ? WHERE id = ?`, time.Now().UnixMilli(), id); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return httpx.WriteJSON(w, 200, map[string]any{"added": n > 0, "count": n}) // added false: ya estaba en la playlist
}

func (l *Library) PlaylistRemove(w http.ResponseWriter, r *http.Request, u httpx.User) error {
	id, err := l.editPlaylist(r, u)
	if err != nil {
		return err
	}
	_, err = l.DB.Exec(`DELETE FROM playlist_tracks WHERE playlist_id = ? AND path = ?`, id, r.URL.Query().Get("path"))
	l.touchPlaylist(id)
	return err
}

// playlistOrder deja las pistas en el orden recibido; todas deben estar ya en la playlist.
func (l *Library) PlaylistOrder(w http.ResponseWriter, r *http.Request, u httpx.User) error {
	id, err := l.editPlaylist(r, u)
	if err != nil {
		return err
	}
	var in struct{ Paths []string }
	// 1 MiB y no los 64 KB de ReadJSON: el orden de una playlist de más de mil canciones no cabe.
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in) != nil {
		return httpx.Error(400, "petición inválida")
	}
	tx, err := l.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i, p := range in.Paths {
		// Posiciones negativas: las pistas que el cliente no ve (borradas del disco) quedan al final sin chocar.
		res, err := tx.Exec(`UPDATE playlist_tracks SET pos = ? WHERE playlist_id = ? AND path = ?`, i-len(in.Paths), id, p)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return httpx.Error(400, "El orden no coincide con la playlist.")
		}
	}
	// Dentro de la transacción: desde otra conexión esperaría el candado de escritura que esta tiene tomado.
	if _, err := tx.Exec(`UPDATE playlists SET updated = ? WHERE id = ?`, time.Now().UnixMilli(), id); err != nil {
		return err
	}
	return tx.Commit()
}
