// Package jam sincroniza la reproducción entre dispositivos. Una sala guarda la cola, la pista y la
// posición; cada dispositivo conectado la recibe por un flujo de eventos (SSE) y manda sus acciones como
// comandos. Sirve para dos cosas con el mismo mecanismo:
//   - Elegir en qué dispositivo suena tu música: una sala de un solo usuario con varios dispositivos.
//   - Un jam: varios usuarios en la misma sala; cada uno oye en su dispositivo y todos manejan la cola.
//
// Todo vive en memoria: un reinicio de la app termina las salas y cada dispositivo sigue con su cola local.
package jam

import (
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"palobox/internal/httpx"
	"palobox/internal/music"
)

const (
	maxQueue   = 500
	beat       = 25 * time.Second // latido del flujo: mantiene viva la conexión tras un proxy y revisa las salas
	soloGrace  = 2 * time.Minute  // una sala personal se disuelve si a su dueño le queda un solo dispositivo
	emptyGrace = 30 * time.Minute // una sala sin nadie conectado se borra
)

type Hub struct {
	Lookup func(paths []string) ([]music.Track, error) // pistas del índice, en el orden pedido
	// More da sugerencias cuando se acaba la cola: parecidas a seeds, para sonar después de after, sin las de have, para users (music.Suggest).
	More func(n int, seeds, after []string, have map[string]bool, users []string) ([]music.Track, error)
	// Audio abre una pista desde el segundo at para el flujo continuo (stream.go) y dice sus bytes por segundo.
	Audio func(path string, dur, at float64) (io.ReadCloser, float64, error)
	Lead  time.Duration // colchón del flujo continuo; 0 = streamLead (las pruebas lo acortan)
	// Alive dice si la sesión de la petición sigue vigente: los flujos duran horas y solo se validan al abrirse.
	// nil = no se vuelve a comprobar.
	Alive func(r *http.Request) bool
	// DB guarda los tokens de push de la app de Android y Push manda el aviso que la despierta (sleep.go). Sin
	// alguno de los dos, un dispositivo que se desconecta sale de la lista como siempre.
	DB   *sql.DB
	Push func(token string) error

	mu    sync.Mutex
	seq   int64 // crece con cada foto enviada: el cliente descarta las que llegan en desorden
	users map[string]*user
	rooms map[string]*jamRoom
}

// conn es un dispositivo conectado al flujo de eventos.
type conn struct {
	id, name string
	wake     chan struct{} // capacidad 1: "hay cambios"
	gone     chan struct{} // se cierra si el mismo dispositivo abre otra conexión
	qrev     int           // versión de la cola que ya se le envió
}

type user struct {
	name   string
	conns  map[string]*conn
	room   *jamRoom
	active map[string]bool // dispositivos en los que suena para este usuario: uno, o varios a la vez
	nonce  string          // última acción aplicada al abrir un flujo (stream.go): el navegador puede repetir la petición
	// Flujos continuos abiertos, por dispositivo: «cut» le pide al suyo que vuelva a empezar donde va la sala.
	cuts map[string]int
	wake map[string]chan struct{}
	// Dónde empieza lo nuevo tras un «cut», en segundos del flujo: el flujo lo anota y Cmd lo devuelve.
	marks map[string]chan float64
	// Último reinicio que el flujo de cada dispositivo hizo por su cuenta, al ver un salto hecho desde otro (stream.go).
	skips map[string]restart
	sleep map[string]sleeper // dispositivos con push, conectados o no (sleep.go); nil = aún no se cargan
}

// restart: el flujo volvió a empezar en el segundo at de lo enviado, con la sala en esa pista y ese instante.
type restart struct {
	n     int64
	at    float64
	pos   int
	stamp time.Time
}

type jamRoom struct {
	code    string
	open    bool // jam: admite invitados; las salas personales (elegir dispositivo) no lo están hasta que se invita
	members []*user
	queue   []music.Track
	qrev    int
	shift   int             // pistas ya escuchadas que extend recortó del principio: cada flujo corre su índice lo mismo
	manual  int             // pistas agregadas justo después de la actual: «agregar a la cola» va detrás de ellas
	sugg    map[string]bool // pistas que puso extend: no sirven de semilla para las siguientes sugerencias
	jumps   int             // saltos hechos a mano (siguiente, anterior, saltar, adelantar, otra lista): stream.go
	repeat  int             // 0 apagado, 1 toda la cola, 2 solo la pista actual; solo en la sala propia del flujo continuo
	pos     int
	playing bool
	at      float64   // posición en segundos en el momento stamp
	stamp   time.Time // si playing, la posición actual es at + lo transcurrido desde stamp
	streams int       // flujos continuos abiertos (stream.go): mantienen viva la sala aunque no haya otra conexión
	empty   time.Time // desde cuándo no hay nadie conectado
	solo    time.Time // desde cuándo es una sala personal con menos de dos dispositivos
	// Temporizador de apagado: la sala se pausa a la hora sleepAt, o cuando termine la pista que suena (sleepEnd).
	// Lo cumple el servidor (Cmd «sleep» y advance): un teléfono bloqueado no puede pausarse solo.
	sleepAt  time.Time
	sleepEnd bool
}

func (r *jamRoom) dur() float64 {
	if r.pos >= 0 && r.pos < len(r.queue) {
		return r.queue[r.pos].Dur
	}
	return 0
}

func (r *jamRoom) cur(now time.Time) float64 {
	p := r.at
	if r.playing {
		p += now.Sub(r.stamp).Seconds()
	}
	if d := r.dur(); d > 0 && p > d {
		p = d
	}
	return max(p, 0)
}

// after es la pista que suena cuando termina la i con el modo de repetir rep; -1 si la cola se acaba ahí.
// find devuelve dónde está ahora la pista path que el cliente vio en el puesto i, o -1. La cola pudo recortarse
// (extend) desde la foto del cliente, y un recorte solo la corre hacia atrás. Sin path vale el índice tal cual.
func (r *jamRoom) find(i int, path string) int {
	if path == "" || i >= 0 && i < len(r.queue) && r.queue[i].Path == path {
		if i < 0 || i >= len(r.queue) {
			return -1
		}
		return i
	}
	for k := min(i, len(r.queue)-1); k >= 0; k-- {
		if r.queue[k].Path == path {
			return k
		}
	}
	return -1
}

func (r *jamRoom) after(i, rep int) int {
	switch {
	case rep == 2:
		return i
	case i+1 < len(r.queue):
		return i + 1
	case rep == 1 && len(r.queue) > 0:
		return 0
	}
	return -1
}

// drop suelta las k pistas más viejas de la cola (ya escuchadas); cada flujo corre su índice con shift.
func (r *jamRoom) drop(k int) {
	r.queue = append([]music.Track(nil), r.queue[k:]...) // copia: una foto ya armada puede seguir usando la anterior
	r.pos -= k
	r.shift += k
	r.qrev++
}

func (r *jamRoom) set(pos int, at float64, playing bool) {
	r.pos, r.at, r.playing, r.stamp = pos, at, playing, time.Now()
}

// Lo que recibe cada dispositivo.
type deviceView struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Active bool   `json:"active"`
	User   string `json:"user,omitempty"`   // en un jam, dueño del dispositivo si es de otra persona
	Asleep bool   `json:"asleep,omitempty"` // no está conectado, pero un push lo despierta si se elige
}
type memberView struct {
	Name   string `json:"name"`
	Device string `json:"device"` // dónde le suena; vacío si en ninguno
	Online bool   `json:"online"`
}
type roomView struct {
	Code     string         `json:"code"`
	Open     bool           `json:"open"`
	Pos      int            `json:"pos"`
	Playing  bool           `json:"playing"`
	At       float64        `json:"at"`
	Stamp    int64          `json:"stamp"`
	Qrev     int            `json:"qrev"`
	Manual   int            `json:"manual"` // cuántas de las que siguen las agregó alguien a mano; el resto es la lista o sugerencias
	Repeat   int            `json:"repeat"`
	Sleep    int64          `json:"sleep,omitempty"`    // temporizador de apagado: cuándo se pausa (ms)
	SleepEnd bool           `json:"sleepEnd,omitempty"` // …o al terminar la pista que suena
	Queue    *[]music.Track `json:"queue,omitempty"`    // solo cuando el dispositivo no tiene esta versión
	Auto     []int          `json:"auto,omitempty"`     // puestos de Queue que son sugerencias (extend); viaja con ella
	Members  []memberView   `json:"members"`
}
type view struct {
	Seq     int64        `json:"seq"`
	Now     int64        `json:"now"` // reloj del servidor, para que el cliente calcule su desfase
	Me      string       `json:"me"`
	Devices []deviceView `json:"devices"`
	Room    *roomView    `json:"room"`
	Cut     *float64     `json:"cut,omitempty"` // respuesta a «cut»: segundo del flujo en que empieza lo nuevo
	// El flujo de este dispositivo volvió a empezar solo (alguien saltó desde otro): n cambia con cada reinicio y at
	// es el segundo del flujo donde empieza lo nuevo. El teléfono en segundo plano se adelanta hasta ahí.
	Skip *skipView `json:"skip,omitempty"`
}
type skipView struct {
	N  int64   `json:"n"`
	At float64 `json:"at"`
}

func (h *Hub) get(name string) *user {
	if h.users == nil {
		h.users, h.rooms = map[string]*user{}, map[string]*jamRoom{}
	}
	u := h.users[name]
	if u == nil {
		u = &user{name: name, conns: map[string]*conn{}}
		h.users[name] = u
	}
	return u
}

// snapshot arma la foto para un dispositivo; have es la versión de la cola que ya tiene.
func (h *Hub) snapshot(u *user, device string, have int) view {
	h.seq++
	now := time.Now()
	v := view{Seq: h.seq, Now: now.UnixMilli(), Me: device, Devices: []deviceView{}}
	if s, ok := u.skips[device]; ok {
		v.Skip = &skipView{s.n, s.at}
	}
	for _, c := range u.conns {
		v.Devices = append(v.Devices, deviceView{c.id, c.name, u.active[c.id], "", false})
	}
	v.Devices = append(v.Devices, h.asleep(u, "")...)
	if r := u.room; r != nil && r.open { // en un jam se eligen también los dispositivos de los demás
		for _, m := range r.members {
			if m != u {
				for _, c := range m.conns {
					v.Devices = append(v.Devices, deviceView{c.id, c.name, m.active[c.id], m.name, false})
				}
				v.Devices = append(v.Devices, h.asleep(m, m.name)...)
			}
		}
	}
	sort.Slice(v.Devices, func(i, j int) bool {
		a, b := v.Devices[i], v.Devices[j]
		return a.User+"\x00"+a.Name+a.ID < b.User+"\x00"+b.Name+b.ID
	})
	if r := u.room; r != nil {
		rv := &roomView{Code: r.code, Open: r.open, Pos: r.pos, Playing: r.playing, At: r.cur(now), Stamp: now.UnixMilli(), Qrev: r.qrev, Manual: r.manual, Repeat: r.repeat, SleepEnd: r.sleepEnd}
		if !r.sleepAt.IsZero() {
			rv.Sleep = r.sleepAt.UnixMilli()
		}
		if have != r.qrev {
			q := r.queue
			if q == nil {
				q = []music.Track{}
			}
			rv.Queue = &q
			for i, t := range q {
				if r.sugg[t.Path] {
					rv.Auto = append(rv.Auto, i)
				}
			}
		}
		for _, m := range r.members {
			mv := memberView{Name: m.name, Online: len(m.conns) > 0}
			var names []string
			for _, d := range v.Devices { // ya ordenados; para otro miembro se recorren los suyos
				if m == u && d.Active && d.User == "" {
					names = append(names, d.Name)
				}
			}
			if m != u {
				for id := range m.active {
					if c := m.conns[id]; c != nil {
						names = append(names, c.name)
					}
				}
				sort.Strings(names)
			}
			mv.Device = strings.Join(names, ", ")
			rv.Members = append(rv.Members, mv)
		}
		v.Room = rv
	}
	return v
}

// listen elige dónde suena: con add, device se suma a los que ya suenan (o se quita si ya estaba);
// sin add, pasa a sonar solo ahí.
func (u *user) listen(device string, add bool) {
	switch {
	case !add:
		u.active = map[string]bool{device: true}
	case u.active[device]:
		delete(u.active, device)
	default:
		for id := range u.active { // de paso se olvidan los que ya no están conectados (y no se pueden despertar)
			if _, ok := u.sleep[id]; u.conns[id] == nil && !ok {
				delete(u.active, id)
			}
		}
		u.active[device] = true
	}
}

func (u *user) poke() {
	for _, c := range u.conns {
		select {
		case c.wake <- struct{}{}:
		default:
		}
	}
}

// notify avisa a todos los dispositivos que ven lo mismo que u.
func notify(u *user) {
	if u.room == nil {
		u.poke()
		return
	}
	for _, m := range u.room.members {
		m.poke()
	}
}

func (h *Hub) leave(u *user) {
	r := u.room
	if r == nil {
		return
	}
	for i, m := range r.members {
		if m == u {
			r.members = append(r.members[:i], r.members[i+1:]...)
			break
		}
	}
	u.room = nil
	u.poke()
	if len(r.members) == 0 {
		delete(h.rooms, r.code)
		return
	}
	for _, m := range r.members {
		m.poke()
	}
}

// sweep disuelve las salas que ya no hacen falta y olvida a los usuarios sin nada pendiente.
func (h *Hub) sweep() {
	now := time.Now()
	for _, r := range h.rooms {
		online := false
		for _, m := range r.members {
			online = online || len(m.conns) > 0
		}
		// Un iPhone en segundo plano pierde el flujo de eventos pero sigue oyendo por el de audio: la sala es suya.
		online = online || r.streams > 0
		lonely := !r.open && len(r.members) == 1 && len(r.members[0].conns) < 2 && r.streams == 0
		switch {
		case online:
			r.empty = time.Time{}
		case r.empty.IsZero():
			r.empty = now
		}
		switch {
		case !lonely:
			r.solo = time.Time{}
		case r.solo.IsZero():
			r.solo = now
		}
		if (!r.empty.IsZero() && now.Sub(r.empty) > emptyGrace) || (lonely && now.Sub(r.solo) > soloGrace) {
			for _, m := range append([]*user(nil), r.members...) {
				h.leave(m)
			}
		}
	}
	for name, u := range h.users {
		if len(u.conns) == 0 && u.room == nil {
			delete(h.users, name)
		}
	}
}

var deviceRe = regexp.MustCompile(`^[a-z0-9]{8,32}$`)

// Events es el flujo de eventos de un dispositivo: una foto al conectarse y otra con cada cambio.
func (h *Hub) Events(w http.ResponseWriter, r *http.Request, hu httpx.User) error {
	id, name := r.URL.Query().Get("device"), strings.TrimSpace(r.URL.Query().Get("name"))
	fl, ok := w.(http.Flusher)
	if !deviceRe.MatchString(id) || !ok {
		return httpx.Error(400, "Dispositivo no válido.")
	}
	if name == "" {
		name = "Dispositivo"
	}
	if len(name) > 40 {
		name = name[:40]
	}
	c := &conn{id: id, name: name, wake: make(chan struct{}, 1), gone: make(chan struct{})}
	h.mu.Lock()
	u := h.get(hu.Name)
	if old := u.conns[id]; old != nil {
		close(old.gone)
	}
	u.conns[id] = c
	h.sweep()
	notify(u)
	<-c.wake // el aviso propio sobra: la primera foto sale enseguida
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		if u.conns[id] == c {
			delete(u.conns, id)
			notify(u)
		}
		h.sweep()
		h.mu.Unlock()
	}()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no") // que un proxy no retenga los eventos
	tick := time.NewTicker(beat)
	defer tick.Stop()
	for {
		h.mu.Lock()
		v := h.snapshot(u, id, c.qrev)
		if v.Room != nil {
			c.qrev = v.Room.Qrev
		} else {
			c.qrev = 0
		}
		h.mu.Unlock()
		b, _ := json.Marshal(v)
		if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
			return nil
		}
		fl.Flush()
		select {
		case <-c.wake:
		case <-tick.C:
			if h.Alive != nil && !h.Alive(r) { // sesión cerrada o cuenta desactivada
				return nil
			}
			h.mu.Lock()
			h.sweep()
			h.mu.Unlock()
		case <-c.gone:
			return nil
		case <-r.Context().Done():
			return nil
		}
	}
}

const codeChars = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789" // sin 0/O ni 1/I: el código se dicta o se escribe a mano

func (h *Hub) newCode() string {
	for {
		b := make([]byte, 6)
		rand.Read(b)
		for i := range b {
			b[i] = codeChars[int(b[i])%len(codeChars)]
		}
		if h.rooms[string(b)] == nil {
			return string(b)
		}
	}
}

var errNoRoom = httpx.Error(409, "Esa sesión ya terminó.")

// extend agrega sugerencias cuando a la cola le quedan menos de tres pistas por delante. Con la cola llena (una
// lista larga) primero recorta las ya escuchadas, dejando unas cuantas para «anterior».
func (h *Hub) extend(r *jamRoom) {
	if r.repeat == 0 && len(r.queue)-(r.pos+1) < 3 && h.More != nil && len(r.queue) > 0 {
		if cut := r.pos - 50; len(r.queue) >= maxQueue && cut > 0 {
			r.drop(cut)
		}
		have := map[string]bool{}
		for _, t := range r.queue {
			have[t.Path] = true
		}
		// Las semillas son lo último que alguien puso, no sugerencias: así la cola no se va alejando de la música con
		// la que empezó; varias, para que una canción suelta no la desvíe.
		// shortcut: sugg solo crece (una ruta por sugerencia); se vacía sola cuando la sala se cierra.
		var seeds []string
		for i := len(r.queue) - 1; i >= 0 && len(seeds) < 5; i-- {
			if !r.sugg[r.queue[i].Path] {
				seeds = append(seeds, r.queue[i].Path)
			}
		}
		if len(seeds) == 0 {
			seeds = []string{r.queue[r.pos].Path}
		}
		var users []string
		for _, m := range r.members {
			users = append(users, m.name)
		}
		if r.sugg == nil {
			r.sugg = map[string]bool{}
		}
		var after []string // el final de la cola: las sugerencias no repiten esos artistas enseguida
		for _, t := range r.queue[max(0, len(r.queue)-3):] {
			after = append(after, t.Path)
		}
		more, _ := h.More(20, seeds, after, have, users)
		for _, t := range more {
			if !have[t.Path] && len(r.queue) < maxQueue {
				have[t.Path] = true
				r.queue = append(r.queue, t)
				r.sugg[t.Path] = true
				r.qrev++
			}
		}
	}
}

// advance pasa a la siguiente pista (ended: porque terminó la actual, no a mano); sin repetir, si la cola se
// acaba pide sugerencias y si no hay, se detiene.
func (h *Hub) advance(r *jamRoom, ended bool) {
	h.extend(r)
	rep := r.repeat
	if !ended && rep == 2 {
		rep = 1 // «siguiente» a mano sí cambia de canción, como en el reproductor local
	}
	n := r.after(r.pos, rep)
	if n < 0 {
		r.set(r.pos, 0, false)
		return
	}
	stop := ended && r.sleepEnd // temporizador «al terminar la canción»: queda lista la siguiente, en pausa
	if stop {
		r.sleepAt, r.sleepEnd = time.Time{}, false
	}
	defer func() { r.playing = r.playing && !stop }()
	if n > r.pos {
		r.manual = max(0, r.manual-1)
	} else if n < r.pos {
		r.manual = 0 // volvió al principio: lo agregado a mano quedó atrás
	}
	r.set(n, 0, true)
}

// Cmd aplica una acción de un dispositivo y le devuelve la foto resultante.
func (h *Hub) Cmd(w http.ResponseWriter, r *http.Request, hu httpx.User) error {
	var in struct {
		Device, Op, Code, Target, Path, Token string
		User                                  string // dueño de Target en un jam; vacío si es mío
		Paths                                 []string
		Pos, Index, Qrev, Repeat              int
		Manual                                int
		At                                    float64
		Playing, Open, Next, Add, End         bool
	}
	// Una cola de 500 rutas no cabe en el límite de httpx.ReadJSON.
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in) != nil || !deviceRe.MatchString(in.Device) || len(in.Paths) > maxQueue {
		return httpx.Error(400, "petición inválida")
	}
	var tracks []music.Track
	if len(in.Paths) > 0 {
		var err error
		if tracks, err = h.Lookup(in.Paths); err != nil {
			return err
		}
	}
	var mark chan float64 // «cut»: el flujo dirá dónde empieza lo nuevo
	// La foto se escribe al teléfono sin el candado: uno con mala señal no debe frenar a los demás.
	v, err := func() (view, error) {
		h.mu.Lock()
		defer h.mu.Unlock()
		u := h.get(hu.Name)
		room := u.room
		clampPos := func(n int) int { return max(0, min(in.Pos, n-1)) }
		switch in.Op {
		case "start": // crea la sala con la cola de este dispositivo; target = dónde debe sonar
			if room == nil {
				if len(tracks) > maxQueue {
					tracks = tracks[:maxQueue]
				}
				room = &jamRoom{code: h.newCode(), queue: tracks, qrev: 1}
				h.rooms[room.code] = room
				room.set(clampPos(len(tracks)), max(in.At, 0), in.Playing && len(tracks) > 0)
				room.repeat = max(0, min(in.Repeat, 2))
				room.manual = max(0, min(in.Manual, len(room.queue)-room.pos-1)) // lo que ya se había puesto en cola antes de sonar
				room.members, u.room = []*user{u}, room
				u.listen(in.Device, false)
			}
			if h.reachable(u, in.Target) {
				u.listen(in.Target, in.Add)
				h.wake(u, in.Target)
			}
			room.open = room.open || in.Open
			if room.open {
				room.repeat = 0 // en un jam no se repite: al acabarse la cola siguen sugerencias
			}
		case "join":
			target := h.rooms[strings.ToUpper(strings.TrimSpace(in.Code))]
			if target == nil || !target.open {
				return view{}, httpx.Error(404, "No hay un jam con ese código.")
			}
			if room != target {
				h.leave(u)
				target.members, u.room = append(target.members, u), target
			}
			u.listen(in.Device, false)
			room = target
		case "leave":
			h.leave(u)
			room = nil
		case "push": // la app de Android deja su token: si se duerme, sigue en la lista y se puede despertar
			h.remember(u, in.Device, in.Token)
		case "state": // solo la foto: el teléfono en segundo plano pregunta así cuando pierde el flujo de eventos
		case "cut":
			// El dispositivo va a saltarse su colchón (stream.go): su flujo vuelve a empezar en lo que la sala suena
			// ahora mismo, y lo que llegue después de esta respuesta ya es eso.
			// El flujo ya volvió a empezar solo por este mismo cambio: se contesta con ese punto, sin reiniciarlo otra vez.
			// Si ya pasó un rato el teléfono pudo haber dejado atrás ese punto: se reinicia otra vez, como antes.
			if s, ok := u.skips[in.Device]; ok && room != nil && s.pos == room.pos && s.stamp.Equal(room.stamp) && time.Since(s.stamp).Seconds() < streamSlip {
				v := h.snapshot(u, in.Device, in.Qrev)
				v.Cut = &s.at
				return v, nil
			}
			if u.cuts == nil {
				u.cuts = map[string]int{}
			}
			u.cuts[in.Device]++
			if u.marks == nil {
				u.marks = map[string]chan float64{}
			}
			mark = make(chan float64, 1)
			u.marks[in.Device] = mark
			if ch := u.wake[in.Device]; ch != nil {
				select {
				case ch <- struct{}{}:
				default:
				}
			}
		default:
			if room == nil {
				return view{}, errNoRoom
			}
			now := time.Now()
			switch in.Op {
			case "open":
				room.open, room.repeat = true, 0
			case "sleep": // temporizador de apagado: at segundos desde ya, o end = al terminar la canción; sin ninguno se apaga
				room.sleepAt, room.sleepEnd = time.Time{}, in.End
				if in.At > 0 && !in.End {
					d := time.Duration(min(in.At, 24*3600) * float64(time.Second))
					at := now.Add(d)
					room.sleepAt = at
					time.AfterFunc(d, func() {
						h.mu.Lock()
						defer h.mu.Unlock()
						if !room.sleepAt.Equal(at) { // se apagó o se cambió entretanto
							return
						}
						room.sleepAt = time.Time{}
						room.set(room.pos, room.cur(time.Now()), false) // el flujo lo ve en su siguiente tick y deja de mandar
						for _, m := range room.members {
							m.poke()
						}
					})
				}
			case "repeat":
				if !room.open {
					room.repeat = max(0, min(in.Repeat, 2))
				}
			case "here":
				owner := u
				if in.User != "" && in.User != u.name && room.open {
					owner = nil
					for _, m := range room.members {
						if m.name == in.User {
							owner = m
						}
					}
				}
				if owner == nil || !h.reachable(owner, in.Target) {
					return view{}, httpx.Error(409, "Ese dispositivo ya no está conectado.")
				}
				if !in.Add && room.open { // «solo ahí»: se calla en los dispositivos de todos los del jam
					for _, m := range room.members {
						m.active = map[string]bool{}
					}
				}
				owner.listen(in.Target, in.Add)
				h.wake(owner, in.Target)
			case "queue": // alguien puso a sonar otra lista
				if len(tracks) == 0 {
					return view{}, httpx.Error(404, "Esa música ya no está en la biblioteca.")
				}
				room.queue, room.manual, room.sugg = tracks, 0, nil // lista nueva: nada en ella es sugerencia
				room.qrev++
				room.set(clampPos(len(tracks)), 0, true)
			case "add":
				if len(tracks) == 0 {
					return view{}, httpx.Error(404, "Esa canción ya no está en la biblioteca.")
				}
				// Cola llena (una lista grande): primero se suelta lo ya escuchado (queda la anterior, que el flujo
				// aún puede estar terminando) y, si no alcanza, el final de la cola, nunca lo agregado a mano.
				if over := len(room.queue) + len(tracks) - maxQueue; over > 0 && room.pos > 1 {
					room.drop(min(over, room.pos-1))
				}
				if keep := max(maxQueue-len(tracks), room.pos+1+room.manual); len(room.queue) > keep {
					room.queue = room.queue[:keep]
				}
				if len(room.queue)+len(tracks) > maxQueue {
					return view{}, httpx.Error(409, "La cola está llena.")
				}
				if len(room.queue) == 0 {
					room.queue = tracks
					room.set(0, 0, true)
				} else {
					i := room.pos + 1
					if !in.Next {
						i += room.manual
					}
					i = min(i, len(room.queue))
					room.queue = append(room.queue[:i:i], append(tracks, room.queue[i:]...)...)
					room.manual += len(tracks)
				}
				for _, t := range tracks {
					delete(room.sugg, t.Path) // pudo haber sido sugerida antes: ahora la puso alguien
				}
				room.qrev++
			case "remove":
				i := in.Index
				if i <= room.pos || i >= len(room.queue) || room.queue[i].Path != in.Path {
					break // la cola cambió mientras tanto: la foto que vuelve lo muestra
				}
				if i <= room.pos+room.manual {
					room.manual--
				}
				room.queue = append(room.queue[:i:i], room.queue[i+1:]...)
				room.qrev++
			case "tail": // reemplaza lo que sigue después de la pista actual (aleatorio en el flujo continuo)
				if len(room.queue) == 0 {
					break
				}
				keep := room.pos + 1
				if len(tracks) > maxQueue-keep {
					tracks = tracks[:max(0, maxQueue-keep)]
				}
				// manual: cuántas del principio son de la cola del usuario (al reordenar o quitar desde la cola).
				room.queue, room.manual = append(room.queue[:keep:keep], tracks...), max(0, min(in.Manual, len(tracks)))
				room.qrev++
			case "jump":
				i := room.find(in.Index, in.Path)
				if i < 0 {
					break // la cola cambió mientras tanto: la foto que vuelve lo muestra
				}
				room.manual = max(0, room.manual-(i-room.pos))
				room.set(i, 0, true)
			case "next":
				h.advance(room, false)
			case "prev":
				room.manual = 0
				room.set(max(room.pos-1, 0), 0, room.playing || room.pos > 0)
			case "play":
				room.set(room.pos, room.cur(now), len(room.queue) > 0)
			case "pause":
				room.set(room.pos, room.cur(now), false)
			case "seek":
				at := max(in.At, 0)
				if d := room.dur(); d > 0 {
					at = min(at, d)
				}
				room.set(room.pos, at, room.playing)
			default:
				return view{}, httpx.Error(400, "petición inválida")
			}
			switch in.Op {
			case "queue", "jump", "next", "prev", "seek":
				room.jumps++
			}
		}
		h.sweep()
		if in.Op != "state" { // preguntar no cambia nada: no hay por qué despertar a los demás dispositivos
			notify(u)
		}
		return h.snapshot(u, in.Device, in.Qrev), nil
	}()
	if err != nil {
		return err
	}
	if mark != nil {
		select {
		case at := <-mark:
			v.Cut = &at
		case <-time.After(2 * time.Second): // el flujo está trabado o ya no existe: el teléfono salta como antes
		case <-r.Context().Done():
		}
	}
	return httpx.WriteJSON(w, 200, v)
}
