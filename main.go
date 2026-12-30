// PaloBox: streaming de música propio en un solo binario.
// Este archivo solo arma las piezas de internal/ y define las rutas.
package main

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"palobox/internal/admin"
	"palobox/internal/auth"
	"palobox/internal/gemini"
	"palobox/internal/httpx"
	"palobox/internal/imports"
	"palobox/internal/jam"
	"palobox/internal/media"
	"palobox/internal/module"
	"palobox/internal/music"
	"palobox/internal/push"
	"palobox/internal/store"
)

//go:embed web
var webFS embed.FS

type app struct {
	auth    *auth.Service
	admin   *admin.Handler
	music   *music.Library
	imports *imports.Handler // sin Module.URL = sección desactivada
	jam     *jam.Hub
}

func open(data string) (*app, error) {
	db, err := store.Open(data)
	if err != nil {
		return nil, err
	}
	sem := make(chan struct{}, 2) // procesos pesados simultáneos (ffmpeg, vips): carátulas e índice de la música
	thumbs := media.Thumbs{Dir: filepath.Join(data, ".palobox", "thumbs"), Sem: sem}
	au := &auth.Service{DB: db}
	lib := &music.Library{DB: db, Data: data, Sem: sem, Thumbs: thumbs}
	return &app{
		auth:    au,
		admin:   &admin.Handler{DB: db, Data: data, Auth: au, Music: lib},
		music:   lib,
		imports: &imports.Handler{CoverHosts: imports.Hosts(os.Getenv("IMPORTS_COVER_HOSTS")), Full: lib.Full, Playlist: lib.ImportPlaylist, Has: lib.Has, Covers: media.Thumbs{Dir: filepath.Join(data, ".palobox", "thumbs", "descargas"), Sem: sem}},
		jam:     &jam.Hub{Lookup: lib.ByPaths, More: lib.Suggest, Audio: lib.OpenStream, Alive: au.Alive, DB: db},
	}, nil
}

func (a *app) routes() http.Handler {
	mux := http.NewServeMux()
	auth := a.auth.Wrap
	// Solo las listas JSON van comprimidas: el audio y los eventos no se envuelven (ver httpx.Gzip).
	zip := httpx.Gzip
	mux.HandleFunc("POST /api/login", a.auth.Login)
	mux.HandleFunc("POST /api/logout", a.auth.Logout)
	mux.HandleFunc("GET /api/invite", a.auth.InviteInfo)
	mux.HandleFunc("POST /api/invite", a.auth.Accept)
	mux.HandleFunc("GET /api/me", auth(func(w http.ResponseWriter, r *http.Request, u httpx.User) error {
		return httpx.WriteJSON(w, 200, map[string]any{"name": u.Name, "admin": u.Admin, "ai": a.music.Ask != nil})
	}))
	mux.HandleFunc("POST /api/diag", auth(a.diag))
	mux.HandleFunc("GET /api/admin", zip(auth(a.admin.Stats)))
	mux.HandleFunc("POST /api/admin/users", auth(a.admin.CreateUser))
	mux.HandleFunc("POST /api/admin/users/{name}/invite", auth(a.admin.Invite))
	mux.HandleFunc("PUT /api/admin/users/{name}/disabled", auth(a.admin.SetDisabled))
	mux.HandleFunc("DELETE /api/admin/users/{name}", auth(a.admin.DeleteUser))
	mux.HandleFunc("DELETE /api/admin/users/{name}/sessions", auth(a.admin.CloseUserSessions))
	mux.HandleFunc("DELETE /api/admin/sessions/{id}", auth(a.admin.CloseSession))
	mux.HandleFunc("POST /api/admin/music/reindex", auth(a.admin.Reindex))
	mux.HandleFunc("GET /api/admin/genres", zip(auth(a.admin.Genres)))
	mux.HandleFunc("GET /api/admin/imports", auth(a.imports.Health))
	mux.HandleFunc("GET /api/media/thumb", auth(a.music.Thumb))
	mux.HandleFunc("GET /api/music", zip(auth(a.music.Lib)))
	mux.HandleFunc("GET /api/music/catalog", auth(a.music.Catalog)) // ya viene comprimido: sin zip
	mux.HandleFunc("GET /api/music/album", zip(auth(a.music.Album)))
	mux.HandleFunc("GET /api/music/artist", zip(auth(a.music.Artist)))
	mux.HandleFunc("GET /api/music/search", zip(auth(a.music.Search)))
	mux.HandleFunc("GET /api/music/radio", zip(auth(a.music.Radio)))
	mux.HandleFunc("GET /api/music/offline", auth(a.music.Offline)) // audio listo para guardar en el celular (web/offline.js)
	mux.HandleFunc("GET /api/music/likes", zip(auth(a.music.Likes)))
	mux.HandleFunc("PUT /api/music/likes", auth(a.music.LikePut))
	mux.HandleFunc("DELETE /api/music/likes", auth(a.music.LikeDelete))
	mux.HandleFunc("POST /api/music/plays", auth(a.music.Played))
	mux.HandleFunc("POST /api/music/skips", auth(a.music.Skipped))
	mux.HandleFunc("PUT /api/music/saved", auth(a.music.SavePut))
	mux.HandleFunc("DELETE /api/music/saved", auth(a.music.SaveDelete))
	mux.HandleFunc("POST /api/music/playlists", auth(a.music.PlaylistCreate))
	mux.HandleFunc("POST /api/music/playlists/ai", zip(auth(a.music.PlaylistAI)))
	mux.HandleFunc("GET /api/music/playlists/{id}", zip(auth(a.music.PlaylistGet)))
	mux.HandleFunc("PATCH /api/music/playlists/{id}", auth(a.music.PlaylistEdit))
	mux.HandleFunc("DELETE /api/music/playlists/{id}", auth(a.music.PlaylistDelete))
	mux.HandleFunc("POST /api/music/playlists/{id}/tracks", auth(a.music.PlaylistAdd))
	mux.HandleFunc("DELETE /api/music/playlists/{id}/tracks", auth(a.music.PlaylistRemove))
	mux.HandleFunc("PUT /api/music/playlists/{id}/order", auth(a.music.PlaylistOrder))
	mux.HandleFunc("PUT /api/music/playlists/{id}/folder", auth(a.music.PlaylistFolder))
	mux.HandleFunc("GET /api/music/playlists/{id}/cover", auth(a.music.PlaylistCover))
	mux.HandleFunc("PUT /api/music/playlists/{id}/cover", auth(a.music.PlaylistCoverPut))
	mux.HandleFunc("DELETE /api/music/playlists/{id}/cover", auth(a.music.PlaylistCoverDelete))
	mux.HandleFunc("GET /api/music/lyrics", zip(auth(a.music.Lyrics)))
	mux.HandleFunc("GET /api/music/mixes", zip(auth(a.music.Mixes)))
	mux.HandleFunc("GET /api/music/summary", zip(auth(a.music.Summary)))
	mux.HandleFunc("GET /api/jam/events", auth(a.jam.Events))
	mux.HandleFunc("POST /api/jam", auth(a.jam.Cmd))
	mux.HandleFunc("GET /api/jam/stream", auth(a.jam.Stream))
	mux.HandleFunc("GET /api/imports", zip(auth(a.imports.List)))
	mux.HandleFunc("POST /api/imports", auth(a.imports.Add))
	mux.HandleFunc("GET /api/imports/search", auth(a.imports.Search))
	mux.HandleFunc("GET /api/imports/preview", auth(a.imports.Preview))
	mux.HandleFunc("GET /api/imports/cover/{key}", auth(a.imports.Cover))
	mux.HandleFunc("DELETE /api/imports/{id}", auth(a.imports.Delete))
	mux.HandleFunc("POST /api/imports/{id}/retry", auth(a.imports.Retry))
	web, _ := fs.Sub(webFS, "web")
	// Huella de la interfaz: la app instalada la compara para saber si debe recargarse.
	h := sha256.New()
	fs.WalkDir(web, ".", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			b, _ := fs.ReadFile(web, p)
			h.Write(b)
		}
		return nil
	})
	version := hex.EncodeToString(h.Sum(nil))[:12]
	mux.HandleFunc("GET /api/version", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, version) })
	mux.HandleFunc("GET /app", landing) // página de descarga, pública (landing.go)
	mux.HandleFunc("GET /apk", apk)     // corta, para escribirla en el televisor
	mux.HandleFunc("GET /app/archivo.woff2", landingFontHandler)
	mux.HandleFunc("GET /app/version", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, apkVersion()) })
	static := http.FileServerFS(web)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		// private: sin él Cloudflare reemplaza no-cache por su «Browser Cache TTL» (4 h) y el celular se queda con la interfaz vieja.
		w.Header().Set("Cache-Control", "private, no-cache")
		// Los archivos incrustados no tienen fecha: sin ETag el navegador no puede revalidar y baja todo en cada apertura.
		w.Header().Set("ETag", `"`+version+`"`)
		static.ServeHTTP(noStoreErrors{w}, r)
	})
	// CSRF: rechaza con 403 cualquier POST/PUT/PATCH/DELETE que el navegador marque como
	// de otro sitio (Sec-Fetch-Site, o Origin distinto del Host en navegadores viejos).
	guarded := http.NewCrossOriginProtection().Handler(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		// Nadie incrusta la app en otra página (clickjacking) y la interfaz solo carga lo suyo: sin scripts de terceros ni
		// en línea. Los estilos en línea se permiten (colores por elemento); blob: y data: son las carátulas y el audio armados aquí.
		h.Set("X-Frame-Options", "DENY")
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' blob: data:; media-src 'self' blob:; object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" { // el navegador recuerda un año que este sitio solo va por HTTPS
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		guarded.ServeHTTP(w, r)
	})
}

// noStoreErrors marca los errores de la interfaz (un 404) para que nadie los guarde. Go les quita Cache-Control, y
// sin él Cloudflare les ponía sus 4 h: quien pidiera un archivo nuevo antes del despliegue se quedaba sin la app.
type noStoreErrors struct{ http.ResponseWriter }

func (w noStoreErrors) WriteHeader(code int) {
	if code >= 400 {
		w.Header().Set("Cache-Control", "no-store")
	}
	w.ResponseWriter.WriteHeader(code)
}

func main() {
	// Tipos que Go no trae y que el navegador necesita (la letra, el manifiesto y los audios originales).
	for ext, t := range map[string]string{".webmanifest": "application/manifest+json", ".woff2": "font/woff2", ".webm": "video/webm", ".mp3": "audio/mpeg",
		".m4a": "audio/mp4", ".aac": "audio/aac", ".flac": "audio/flac", ".wav": "audio/wav", ".ogg": "audio/ogg", ".opus": "audio/ogg"} {
		mime.AddExtensionType(ext, t)
	}
	data := os.Getenv("DATA_DIR")
	if data == "" {
		data = "/data"
	}
	a, err := open(data)
	if err != nil {
		log.Fatal(err)
	}
	a.imports.Module = module.Load("IMPORTS", "El servicio de descargas")
	// Push: despierta la app de Android cuando le pasan la música (internal/jam/sleep.go). Sin la cuenta de servicio
	// de Firebase en PUSH_KEY_FILE la app solo se entera de eso mientras está despierta.
	if f, err := push.Load(); err != nil {
		log.Printf("push apagado: %v", err)
	} else if f != nil {
		a.jam.Push = func(token string) error { return f.Send(token, map[string]string{"op": "play"}) }
	}
	if g := gemini.Load(); g != nil { // sin llave: no se clasifican artistas nuevos ni hay playlists por descripción
		a.music.Ask = g.Ask
	}
	a.music.Max = 15000 // tope de canciones para las descargas de quienes no son el administrador
	if v := os.Getenv("MUSIC_MAX"); v != "" {
		if _, err := fmt.Sscan(v, &a.music.Max); err != nil {
			log.Fatal("MUSIC_MAX no es un número: ", v)
		}
	}
	if a.auth.Admin = os.Getenv("ADMIN"); a.auth.Admin == "" {
		a.auth.Admin = "admin"
	}
	if len(os.Args) == 4 && os.Args[1] == "adduser" {
		if err := a.auth.AddUser(os.Args[2], os.Args[3]); err != nil {
			log.Fatal(err)
		}
		fmt.Println("usuario listo:", os.Args[2])
		return
	}
	go a.music.Sync() // el primer recorrido de una biblioteca grande tarda: que empiece antes de la primera visita
	log.Println("escuchando en :8080, datos en", data)
	// Sin ReadTimeout ni WriteTimeout: el audio y los flujos del jam duran lo que dure la música.
	srv := &http.Server{Addr: ":8080", Handler: a.routes(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	log.Fatal(srv.ListenAndServe())
}

// diag recibe el registro de reproducción (web/lib.js, report): lo que el reproductor venía haciendo cuando algo
// falló. Queda en el log del servidor: `docker compose logs palobox | grep diag:`.
func (a *app) diag(w http.ResponseWriter, r *http.Request, u httpx.User) error {
	var in struct {
		Why   string
		Steps []any
	}
	if err := httpx.ReadJSON(w, r, &in); err != nil { // tope de 64 KB
		return err
	}
	steps, _ := json.Marshal(in.Steps) // vuelto a escribir: en una sola línea, sin saltos que falsifiquen el log
	log.Printf("diag: %s: %q %s %q", u.Name, in.Why, steps, r.UserAgent())
	w.WriteHeader(204)
	return nil
}
