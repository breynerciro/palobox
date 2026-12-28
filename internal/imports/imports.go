// Package imports trae música a la biblioteca con un servicio externo opcional. La app solo autentica y
// reenvía: el servicio decide qué enlaces acepta, es el dueño de la cola y escribe los archivos en media/musica.
// El servicio no se publica y exige el token del módulo (ver internal/module).
package imports

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"palobox/internal/httpx"
	"palobox/internal/media"
	"palobox/internal/module"
)

type Handler struct {
	Module module.Module // sin URL = sección desactivada
	Full   func() bool   // la biblioteca llegó a su tope de canciones: solo el administrador sigue descargando
	// Playlist crea, a quien pidió la descarga, la playlist que terminó de bajar (una vez por trabajo).
	Playlist func(owner, job, name string, paths []string)
	Covers   media.Thumbs                    // miniaturas de las carátulas de la búsqueda, en su propia carpeta (ver Cover)
	Has      func(artist, title string) bool // la canción ya está en la biblioteca (music.Library.Has): Preview la marca
	// CoverHosts son los únicos sitios de donde se bajan carátulas (IMPORTS_COVER_HOSTS); vacío = sin carátulas.
	CoverHosts map[string]bool

	mu   sync.Mutex
	arts map[string]string // carátulas de la búsqueda aún sin bajar: clave -> URL de origen
}

// room rechaza una descarga nueva cuando la biblioteca está llena. Se revisa al pedirla: una playlist grande
// pedida justo antes del tope puede pasarlo.
func (h *Handler) room(u httpx.User) error {
	if !u.Admin && h.Full != nil && h.Full() {
		return httpx.Error(409, "La biblioteca llegó a su tope de canciones. Pídele al administrador que haga espacio.")
	}
	return nil
}

var idRe = regexp.MustCompile(`^[0-9a-f]{16}$`)

// Job es un trabajo tal como lo devuelve el servicio.
type Job struct {
	ID       string   `json:"id"`
	URL      string   `json:"url"`
	Title    string   `json:"title"`
	Status   string   `json:"status"` // queued | downloading | error (reintentable) | finished (solo aviso)
	Current  string   `json:"current"`
	Total    int      `json:"total"`
	Done     int      `json:"done"`
	Progress *float64 `json:"progress"` // nil mientras no se conoce el total
	Error    string   `json:"error"`    // mensaje para el usuario; el detalle técnico queda en el log del servicio
	Created  int64    `json:"created"`
	Owner    string   `json:"owner"` // quién la pidió
	Attempts int      `json:"attempts"`
	Notice   string   `json:"notice"`           // con status finished: el aviso que la interfaz muestra una vez
	Mine     bool     `json:"mine"`             // lo calcula la app: puede cancelarla, quitarla o reintentarla
	Tracks   []string `json:"tracks,omitempty"` // del servicio a la app: las canciones de una playlist terminada, en orden
}

// link revisa que sea un enlace https; cuáles sirven lo decide el servicio, que responde 400 si no lo acepta.
func link(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 512 || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return "", httpx.Error(400, "Ese enlace no sirve para descargar.")
	}
	return raw, nil
}

// List devuelve las descargas de quien pregunta; la cola completa solo al administrador y solo si la pide
// (?all=1, el panel de administración). Sin servicio configurado responde deshabilitado para que
// la interfaz oculte la sección sin mostrar un error.
func (h *Handler) List(w http.ResponseWriter, r *http.Request, u httpx.User) error {
	if h.Module.URL == "" {
		return httpx.WriteJSON(w, 200, map[string]any{"enabled": false, "items": []Job{}})
	}
	items := []Job{}
	if err := h.Module.Do(u, "GET", "/jobs", nil, &items); err != nil {
		return err
	}
	all := u.Admin && r.URL.Query().Get("all") == "1"
	out := []Job{}
	for i := range items {
		items[i].Mine = items[i].Owner == u.Name || u.Admin
		// La playlist se crea aunque la lista la pida otro: no depende de que su dueño vuelva a entrar.
		if j := items[i]; len(j.Tracks) > 0 && h.Playlist != nil && j.Status == "finished" && strings.Contains(j.URL, "/playlist") {
			h.Playlist(j.Owner, j.ID, j.Title, j.Tracks)
		}
		items[i].Tracks = nil // a la interfaz no le sirven
		if all || items[i].Owner == u.Name {
			out = append(out, items[i])
		}
	}
	return httpx.WriteJSON(w, 200, map[string]any{"enabled": true, "items": out})
}

func (h *Handler) Add(w http.ResponseWriter, r *http.Request, u httpx.User) error {
	var in struct {
		URL string `json:"url"`
	}
	if err := httpx.ReadJSON(w, r, &in); err != nil {
		return err
	}
	url, err := link(in.URL)
	if err != nil {
		return err
	}
	if err := h.room(u); err != nil {
		return err
	}
	var job Job
	if err := h.Module.Do(u, "POST", "/jobs", map[string]string{"url": url}, &job); err != nil {
		return err
	}
	job.Mine = job.Owner == u.Name || u.Admin
	return httpx.WriteJSON(w, 200, job)
}

// Search busca lo que aún no está en la biblioteca para descargarlo sin pegar el
// enlace. El servicio valida el texto y guarda las búsquedas unos minutos. Sin servicio responde vacío: la interfaz no
// muestra la sección. Las carátulas salen como ruta propia (Cover): el navegador nunca pide nada afuera.
func (h *Handler) Search(w http.ResponseWriter, r *http.Request, u httpx.User) error {
	w.Header().Set("Cache-Control", "private, no-store") // la interfaz la pide con cada búsqueda: nadie debe guardar una vieja
	out := struct {
		Items []map[string]any `json:"items"`
	}{[]map[string]any{}}
	if h.Module.URL == "" {
		return httpx.WriteJSON(w, 200, out)
	}
	if err := h.Module.Do(u, "GET", "/search?q="+url.QueryEscape(r.URL.Query().Get("q")), nil, &out); err != nil {
		return err
	}
	// Las canciones que ya están se quitan aquí: la interfaz solo conoce lo local que coincide con el texto buscado
	// (al buscar «Pastor López» no sabe que «Cariñito» de Rodolfo Aicardi ya está).
	keep := out.Items[:0]
	for _, it := range out.Items {
		artist, _ := it["artist"].(string)
		title, _ := it["title"].(string)
		if it["kind"] == "track" && h.Has != nil && h.Has(artist, title) {
			continue
		}
		raw, _ := it["cover"].(string)
		it["cover"] = h.art(raw)
		keep = append(keep, it)
	}
	out.Items = keep
	return httpx.WriteJSON(w, 200, out)
}

// Preview abre un álbum, playlist o artista de «Para descargar»: sus canciones (hasta 200; total dice cuántas son),
// cada una con have si ya está en la biblioteca. Se marca aquí porque la interfaz solo tiene álbumes y artistas en
// memoria, no las canciones. El servicio valida el enlace; las carátulas salen por Cover, como en Search.
func (h *Handler) Preview(w http.ResponseWriter, r *http.Request, u httpx.User) error {
	w.Header().Set("Cache-Control", "private, no-store")
	if h.Module.URL == "" {
		return fs.ErrNotExist
	}
	var out map[string]any
	if err := h.Module.Do(u, "GET", "/preview?url="+url.QueryEscape(r.URL.Query().Get("url")), nil, &out); err != nil {
		return err
	}
	raw, _ := out["cover"].(string)
	out["cover"] = h.art(raw)
	tracks, _ := out["tracks"].([]any)
	for _, x := range tracks {
		if t, ok := x.(map[string]any); ok {
			raw, _ := t["cover"].(string)
			t["cover"] = h.art(raw)
			artist, _ := t["artist"].(string)
			title, _ := t["title"].(string)
			t["have"] = h.Has != nil && h.Has(artist, title)
		}
	}
	// Los álbumes y sencillos de un artista: solo la carátula; se abren como cualquier álbum.
	for _, key := range []string{"albums", "singles"} {
		list, _ := out[key].([]any)
		for _, x := range list {
			if a, ok := x.(map[string]any); ok {
				raw, _ := a["cover"].(string)
				a["cover"] = h.art(raw)
			}
		}
	}
	return httpx.WriteJSON(w, 200, out)
}

// Carátulas de la búsqueda: el servidor las baja solo de estos hosts, por HTTPS, sin seguir redirecciones, y guarda
// hasta coverKeep miniaturas en disco (las más viejas se borran).

// Hosts lee la lista separada por comas de IMPORTS_COVER_HOSTS.
func Hosts(list string) map[string]bool {
	out := map[string]bool{}
	for h := range strings.SplitSeq(list, ",") {
		if h = strings.TrimSpace(h); h != "" {
			out[h] = true
		}
	}
	return out
}

var coverKeyRe = regexp.MustCompile(`^[0-9a-f]{32}$`)
var coverClient = &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// Medido en el servidor: las carátulas de 640 px dentro del audio pesan 138 KB en promedio, 229 KB en el p95 y 329 KB
// como máximo; las miniaturas de 400 px que sirve la app, unos 30 KB. La búsqueda pide la de 640 px.
const coverMax = 512 << 10
const coverKeep = 2000

func (h *Handler) coverAllowed(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.User == nil && u.Port() == "" && h.CoverHosts[u.Host]
}

// art guarda la URL de origen bajo una clave (hash de la URL) y devuelve la ruta con que la pide la interfaz.
func (h *Handler) art(raw string) string {
	if !h.coverAllowed(raw) {
		return ""
	}
	sum := sha256.Sum256([]byte(raw))
	key := hex.EncodeToString(sum[:16])
	h.mu.Lock()
	// shortcut: al llenarse se olvidan todas (las ya bajadas siguen en disco); si molesta, olvidar por antigüedad.
	if h.arts == nil || len(h.arts) >= 5000 {
		h.arts = map[string]string{}
	}
	h.arts[key] = raw
	h.mu.Unlock()
	return "/api/imports/cover/" + key
}

// Cover sirve una carátula de la búsqueda igual que music.Thumb las de la biblioteca: la miniatura JPEG de 400 px que
// hace media.Thumbs (mismo cupo de procesos), servida con la misma caché. La primera vez baja el original, saca la
// miniatura y lo borra: en disco solo queda la miniatura.
func (h *Handler) Cover(w http.ResponseWriter, r *http.Request, u httpx.User) error {
	key := r.PathValue("key")
	if !coverKeyRe.MatchString(key) || h.Covers.Dir == "" {
		return fs.ErrNotExist
	}
	dst := h.Covers.Path(key, "t")
	if _, err := os.Stat(dst); err != nil {
		h.mu.Lock()
		raw := h.arts[key]
		h.mu.Unlock()
		if !h.coverAllowed(raw) { // también la de una clave que no salió de una búsqueda
			return fs.ErrNotExist
		}
		if dst, err = h.fetchCover(key, raw); err != nil {
			return err
		}
	}
	w.Header().Set("Cache-Control", "private, max-age=86400") // como music.Thumb
	http.ServeFile(w, r, dst)
	return nil
}

// fetchCover baja el original y devuelve la ruta de su miniatura.
func (h *Handler) fetchCover(key, raw string) (string, error) {
	bad := httpx.Error(502, "No se pudo traer la carátula.")
	res, err := coverClient.Get(raw)
	if err != nil {
		return "", bad
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, coverMax+1))
	// Se mira el contenido, no la cabecera: solo pasa a vips si de verdad es una imagen.
	if err != nil || res.StatusCode != 200 || len(b) > coverMax || !strings.HasPrefix(http.DetectContentType(b), "image/") {
		return "", bad
	}
	if err := os.MkdirAll(h.Covers.Dir, 0o755); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(h.Covers.Dir, ".original-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", err
	}
	dst, err := h.Covers.Get(key, f.Name(), "image", "t")
	if err != nil {
		return "", err
	}
	trimCovers(h.Covers.Dir)
	return dst, nil
}

// trimCovers deja las coverKeep más recientes; borra de a tandas para no listar la carpeta en cada carátula nueva.
func trimCovers(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) <= coverKeep+coverKeep/10 {
		return
	}
	type art struct {
		name string
		mod  time.Time
	}
	all := make([]art, 0, len(entries))
	for _, e := range entries {
		if info, err := e.Info(); err == nil {
			all = append(all, art{e.Name(), info.ModTime()})
		}
	}
	slices.SortFunc(all, func(a, b art) int { return a.mod.Compare(b.mod) })
	for _, a := range all[:max(0, len(all)-coverKeep)] {
		os.Remove(filepath.Join(dir, a.name))
	}
}

// Delete cancela o quita un trabajo; el servicio solo lo permite a su dueño o al admin.
func (h *Handler) Delete(w http.ResponseWriter, r *http.Request, u httpx.User) error {
	id := r.PathValue("id")
	if !idRe.MatchString(id) {
		return httpx.Error(400, "Trabajo no válido.")
	}
	if err := h.Module.Do(u, "DELETE", "/jobs/"+id, nil, nil); err != nil {
		return err
	}
	return httpx.WriteJSON(w, 200, map[string]bool{"ok": true})
}

// Retry vuelve a pedir solo lo que falló; el servicio valida el dueño y los intentos.
func (h *Handler) Retry(w http.ResponseWriter, r *http.Request, u httpx.User) error {
	id := r.PathValue("id")
	if !idRe.MatchString(id) {
		return httpx.Error(400, "Trabajo no válido.")
	}
	if err := h.room(u); err != nil {
		return err
	}
	var job Job
	if err := h.Module.Do(u, "POST", "/jobs/"+id+"/retry", nil, &job); err != nil {
		return err
	}
	job.Mine = job.Owner == u.Name || u.Admin
	return httpx.WriteJSON(w, 200, job)
}

// Health es el estado del servicio para el panel de administrador: si responde, versiones y trabajos activos.
func (h *Handler) Health(w http.ResponseWriter, r *http.Request, u httpx.User) error {
	if !u.Admin {
		return httpx.Error(403, "solo para el administrador")
	}
	if h.Module.URL == "" {
		return httpx.WriteJSON(w, 200, map[string]any{"enabled": false})
	}
	out := map[string]any{}
	if err := h.Module.Do(u, "GET", "/health", nil, &out); err != nil {
		var he httpx.Err
		errors.As(err, &he)
		return httpx.WriteJSON(w, 200, map[string]any{"enabled": true, "ok": false, "error": he.Msg})
	}
	out["enabled"] = true
	return httpx.WriteJSON(w, 200, out)
}
