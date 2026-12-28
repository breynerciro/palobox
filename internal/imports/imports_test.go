package imports

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"palobox/internal/httpx"
	"palobox/internal/media"
	"palobox/internal/module"
)

// jpeg640 es una carátula de prueba: JPEG de 640×640.
func jpeg640(t *testing.T) string {
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewRGBA(image.Rect(0, 0, 640, 640)), nil); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func thumbs(t *testing.T) media.Thumbs {
	return media.Thumbs{Dir: filepath.Join(t.TempDir(), "descargas"), Sem: make(chan struct{}, 2)}
}

func TestLink(t *testing.T) {
	for raw, want := range map[string]string{
		" https://musica.example/album/1?x=y ": "https://musica.example/album/1?x=y",
		"":                                     "",
		"http://musica.example/album/1":        "",
		"ftp://musica.example/1":               "",
		"https://":                             "",
		"https://user@musica.example/1":        "",
		"texto suelto":                         "",
		"https://musica.example/" + strings.Repeat("a", 600): "",
	} {
		if got, err := link(raw); got != want || (err == nil) != (want != "") {
			t.Errorf("link(%q) = %q, %v; quiero %q", raw, got, err, want)
		}
	}
}

var testHosts = Hosts("cdn.example, img.example")

// Lleva cualquier petición a un servidor de prueba: así se ve a qué URL quiso ir el cliente de carátulas.
type fakeCDN struct {
	body  string
	asked []string
}

func (f *fakeCDN) RoundTrip(r *http.Request) (*http.Response, error) {
	f.asked = append(f.asked, r.URL.String())
	rec := httptest.NewRecorder()
	rec.WriteString(f.body)
	return rec.Result(), nil
}

func TestCoverAllowed(t *testing.T) {
	h := &Handler{CoverHosts: testHosts}
	for raw, want := range map[string]bool{
		"https://cdn.example/image/1":              true,
		"https://img.example/a=w120":               true,
		"https://otro.cdn.example/x":               false, // sin comodines: solo los hosts de la lista
		"http://cdn.example/x":                     false, // solo HTTPS
		"https://cdn.example.evil.example/x":       false,
		"https://evil.example/cdn.example/x":       false,
		"https://cdn.example:8443/x":               false,
		"https://user@cdn.example/x":               false,
		"https://169.254.169.254/latest/meta-data": false,
		"https://localhost/x":                      false,
		"":                                         false,
	} {
		if h.coverAllowed(raw) != want {
			t.Errorf("coverAllowed(%q) = %v", raw, !want)
		}
	}
	if (&Handler{CoverHosts: Hosts("")}).coverAllowed("https:///x") || (&Handler{}).coverAllowed("https://cdn.example/x") {
		t.Error("sin lista no se baja nada")
	}
}

// La búsqueda quita las canciones que ya están en la biblioteca, aunque no coincidan con el texto buscado.
func TestSearchHas(t *testing.T) {
	side := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"items": []map[string]string{
			{"kind": "track", "artist": "Rodolfo Aicardi, Los Hispanos", "title": "Cariñito"},
			{"kind": "track", "artist": "Pastor Lopez", "title": "El Hijo Ausente"},
			{"kind": "album", "artist": "Rodolfo Aicardi", "title": "Cariñito"},
		}})
	}))
	defer side.Close()
	has := func(artist, title string) bool {
		return artist == "Rodolfo Aicardi, Los Hispanos" && title == "Cariñito"
	}
	h := &Handler{Module: module.Module{Label: "x", URL: side.URL, Token: "t"}, Has: has}
	rec := httptest.NewRecorder()
	if err := h.Search(rec, httptest.NewRequest("GET", "/api/imports/search?q=pastor", nil), httpx.User{Name: "ana"}); err != nil {
		t.Fatal(err)
	}
	var out struct{ Items []map[string]string }
	json.Unmarshal(rec.Body.Bytes(), &out)
	if len(out.Items) != 2 || out.Items[0]["title"] != "El Hijo Ausente" || out.Items[1]["kind"] != "album" {
		t.Fatalf("resultados: %v", out.Items)
	}
}

// La búsqueda devuelve carátulas como ruta propia; el servidor solo baja las de hosts permitidos y si son imágenes.
func TestSearchCovers(t *testing.T) {
	side := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"items": []map[string]string{
			{"title": "Somos Dos", "cover": "https://cdn.example/image/640"},
			{"title": "Ajena", "cover": "https://evil.example/x.jpg"},
			{"title": "Texto", "cover": "https://cdn.example/image/texto"},
		}})
	}))
	defer side.Close()
	if _, err := exec.LookPath("vipsthumbnail"); err != nil {
		t.Skip("sin vipsthumbnail")
	}
	cdn := &fakeCDN{body: jpeg640(t)}
	old := coverClient.Transport
	coverClient.Transport = cdn
	defer func() { coverClient.Transport = old }()
	h := &Handler{Module: module.Module{Label: "x", URL: side.URL, Token: "t"}, Covers: thumbs(t), CoverHosts: testHosts}
	u := httpx.User{Name: "ana"}

	rec := httptest.NewRecorder()
	if err := h.Search(rec, httptest.NewRequest("GET", "/api/imports/search?q=bomba", nil), u); err != nil {
		t.Fatal(err)
	}
	var out struct{ Items []map[string]string }
	json.Unmarshal(rec.Body.Bytes(), &out)
	ok, evil, text := out.Items[0]["cover"], out.Items[1]["cover"], out.Items[2]["cover"]
	if !strings.HasPrefix(ok, "/api/imports/cover/") || evil != "" || rec.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("carátulas: %q %q %q", ok, evil, rec.Header().Get("Cache-Control"))
	}
	cover := func(path string) (*httptest.ResponseRecorder, error) {
		req := httptest.NewRequest("GET", path, nil)
		req.SetPathValue("key", strings.TrimPrefix(path, "/api/imports/cover/"))
		rec := httptest.NewRecorder()
		return rec, h.Cover(rec, req, u)
	}
	rec, err := cover(ok)
	if err != nil || rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "image/jpeg") || rec.Header().Get("Cache-Control") != "private, max-age=86400" {
		t.Fatalf("carátula: %v %d %q", err, rec.Code, rec.Header())
	}
	// Como las de la biblioteca: la miniatura JPEG de 400 px, no la original de 640.
	if cfg, format, err := image.DecodeConfig(rec.Body); err != nil || format != "jpeg" || cfg.Width != 400 || cfg.Height != 400 {
		t.Fatalf("miniatura: %v %s %dx%d", err, format, cfg.Width, cfg.Height)
	}
	// La segunda vez sale de disco, sin volver a pedirla.
	if _, err := cover(ok); err != nil || len(cdn.asked) != 1 || cdn.asked[0] != "https://cdn.example/image/640" {
		t.Fatalf("segunda vez: %v %v", err, cdn.asked)
	}
	// En disco solo queda la miniatura, con el nombre de las de la biblioteca (<clave>_t.jpg); la original se borra.
	if left, _ := os.ReadDir(h.Covers.Dir); len(left) != 1 || left[0].Name() != strings.TrimPrefix(ok, "/api/imports/cover/")+"_t.jpg" {
		t.Fatalf("en disco: %v", left)
	}
	// Una clave que no salió de una búsqueda (o de un host no permitido) no se baja.
	for _, path := range []string{"/api/imports/cover/0123456789abcdef0123456789abcdef", "/api/imports/cover/../../etc"} {
		if _, err := cover(path); err == nil {
			t.Fatalf("%s debía fallar", path)
		}
	}
	// Lo que no es imagen no se guarda.
	cdn.body = "<html>no</html>"
	if _, err := cover(text); err == nil {
		t.Fatal("un HTML no es carátula")
	}
	if len(cdn.asked) != 2 {
		t.Fatalf("pedidas: %v", cdn.asked)
	}
}

func TestTrimCovers(t *testing.T) {
	dir := t.TempDir()
	old := time.Now().Add(-time.Hour)
	for i := range coverKeep + coverKeep/10 + 1 {
		p := filepath.Join(dir, fmt.Sprint(i))
		os.WriteFile(p, nil, 0o644)
		if i == 0 {
			os.Chtimes(p, old, old) // la más vieja
		}
	}
	trimCovers(dir)
	entries, _ := os.ReadDir(dir)
	if _, err := os.Stat(filepath.Join(dir, "0")); len(entries) != coverKeep || err == nil {
		t.Fatalf("quedaron %d; la más vieja: %v", len(entries), err)
	}
}

// Una imagen que pasa del tope no se guarda.
func TestCoverMax(t *testing.T) {
	cdn := &fakeCDN{body: "\xff\xd8\xff\xe0" + strings.Repeat("x", coverMax)}
	old := coverClient.Transport
	coverClient.Transport = cdn
	defer func() { coverClient.Transport = old }()
	h := &Handler{Covers: thumbs(t), CoverHosts: testHosts}
	if _, err := h.fetchCover("0123456789abcdef0123456789abcdef", "https://cdn.example/image/grande"); err == nil {
		t.Fatal("aceptó una carátula de más de 512 KB")
	}
	if len(cdn.asked) != 1 {
		t.Fatalf("pedidas: %v", cdn.asked)
	}
}
