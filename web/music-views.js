// Música: las vistas. Inicio, Buscar y Tu biblioteca, y las páginas de álbum, artista y playlist.
import { $, el, icon, json, plural, joinText, fmtLong, clock, toast, ask, menu, empty, coverColor, lazyImg } from './lib.js';
import { href, go, render, route } from './nav.js';
import { api, userName } from './session.js';
import * as offline from './offline.js';
import { playAt, isShuffle, markPlaying } from './player.js';
import { library, ensureLib, freshLib, liked, newPlaylist, addAllTo, pinnable, playlistCover, cover, item, card, libRow, trackList, trackMenu, albumMenu, holdMenu, libItems, saveButton, downloadButton, offlineBox, downloadsCover, wipeDownloads } from './music.js';

const OFFLINE = 'Sin conexión con el servidor.';
const frag = (...kids) => { const f = document.createDocumentFragment(); f.append(...kids.flat().filter(Boolean)); return f; };
const heading = (text, count) => el('h2', { className: 'section-title' }, text, count != null && el('span', { textContent: count }));
const note = (text, cls = '') => el('p', { className: `muted note ${cls}`, textContent: text });
const linkBtn = (text, to, glyph) => el('a', { className: 'btn primary', href: to }, icon(glyph), text);
const fold = (s) => s.normalize('NFD').replace(/[̀-ͯ]/g, '').toLowerCase();
const getJSON = async (url, opts) => {
  const r = await api(url, opts);
  if (r.status === 404) return null;
  if (!r.ok) throw new Error('Intenta de nuevo en un momento.');
  return r.json();
};

export function greeting() {
  const h = new Date().getHours();
  return h >= 5 && h < 12 ? 'Buenos días' : h >= 12 && h < 19 ? 'Buenas tardes' : 'Buenas noches';
}

// musicView reparte según la ruta: #/musica, /buscar, /biblioteca, /album/…, /artista/…, /playlist/id, /gustan,
// /descargar/album|playlist|artist/id (uno de Spotify, para ver qué trae antes de bajarlo).
export function musicView(path) {
  const [kind, ...rest] = path.split('/');
  const arg = rest.join('/');
  switch (kind) {
    case '': return homeView();
    case 'buscar': return searchView();
    case 'biblioteca': return libraryView();
    case 'album': return albumView(arg);
    case 'artista': return artistView(arg);
    case 'playlist': return playlistView(arg);
    case 'carpeta': return folderView(arg);
    case 'mix': return mixView(arg);
    case 'resumen': return summaryView();
    case 'gustan': return likedView();
    case 'descargas': return downloadsView();
    case 'descargar': return previewView(arg);
  }
  return Promise.resolve(gone('Esta página no existe'));
}
const gone = (what) => empty('alert', what, 'Puede que se haya movido o borrado de la biblioteca.', linkBtn('Ir a Inicio', href('musica'), 'home'));

// Inicio

// ghostShelf: una estantería vacía con la forma de las de verdad, para el esqueleto de Inicio y las filas que llegan tarde.
export const ghostShelf = () => frag(el('h2', { className: 'section-title ghost-title', textContent: '\u00a0' }), el('div', { className: 'shelf-wrap' },
  el('div', { className: 'shelf' }, Array.from({ length: 4 }, () => el('div', { className: 'ghost-card' }, el('span', { className: 'cover', style: '--tc: var(--surface-2)' }))))));
const shelf = (text, cards) => cards.length > 0 && frag(heading(text), scroller(el('div', { className: 'shelf' }, cards)));

// scroller pone flechas ‹ › a los lados de una fila horizontal, para el mouse (sin barra de desplazamiento no hay cómo arrastrarla).
// Cada flecha se esconde cuando ya no hay más hacia ese lado; en pantallas táctiles el CSS las oculta.
function scroller(row) {
  const arrow = (dir, glyph, label) => {
    const b = el('button', { className: 'icon-btn shelf-arrow ' + dir, tabIndex: -1 }, icon(glyph)); // el teclado ya recorre las tarjetas con Tab
    b.setAttribute('aria-label', label);
    b.onclick = () => row.scrollBy({ left: (dir === 'left' ? -1 : 1) * row.clientWidth * 0.8, behavior: 'smooth' });
    return b;
  };
  const left = arrow('left', 'back', 'Anterior'), right = arrow('right', 'next', 'Siguiente');
  const update = () => {
    left.hidden = row.scrollLeft < 4;
    right.hidden = row.scrollLeft + row.clientWidth > row.scrollWidth - 4;
  };
  row.addEventListener('scroll', update, { passive: true });
  new ResizeObserver(update).observe(row); // también corre al montarse la vista
  return el('div', { className: 'shelf-wrap' }, row, left, right);
}

async function homeView() {
  const d = await freshLib();
  if (!d.albums.length && offline.active) {
    return empty('download', 'No hay música descargada', 'Cuando tengas conexión, toca el botón de descarga en un álbum o una playlist.');
  }
  if (!d.albums.length) {
    return empty('music', 'Tu música empieza aquí', 'La biblioteca está vacía. En Buscar puedes pegar un enlace para descargar música; aparece aquí cuando termine.',
      linkBtn('Buscar música', href('musica', 'buscar'), 'search'));
  }
  // Lo que cambia en cada visita: canciones al azar de toda la biblioteca y uno de los artistas con más música.
  // El artista: uno de tus 3 más escuchados con varias canciones; si aún no hay escuchas, cualquiera de esos.
  const big = d.artists.filter((a) => a.tracks >= 3);
  const heardBig = big.filter((a) => a.plays).sort((a, b) => b.plays - a.plays).slice(0, 3);
  const pool = heardBig.length ? heardBig : big;
  const pick = pool[Math.floor(Math.random() * pool.length)];
  // Esas dos filas no detienen la pantalla: Inicio se pinta ya con lo de la biblioteca y ellas entran al llegar
  // (con datos móviles, esperarlas era una ida y vuelta más con la pantalla vacía).
  const extra = Promise.all([
    getJSON('/api/music/radio').catch(() => null),
    pick ? getJSON(`/api/music/artist?path=${encodeURIComponent(pick.path)}`).catch(() => null) : null,
    offline.active ? null : mixes(),
  ]).then(([random, artist, made]) => ({ random: random || [], artist, made: made || [] }));
  // Accesos rápidos: playlists, me gusta y álbumes de verdad (varias canciones) que tocaste hace poco.
  const heard = d.albums.filter((a) => a.played && a.tracks > 1);
  const quick = [liked.size > 0 && item.liked(), ...[...d.playlists.map(item.playlist), ...heard.map(item.album)].sort((a, b) => b.when - a.when)].filter(Boolean).slice(0, 8);
  return frag(
    quick.length > 0 && el('div', { className: 'quick' }, quick.map((it) => el('a', { className: 'quick-tile', href: it.href }, it.art(true), el('span', { textContent: it.name })))),
    shelves(d, extra));
}

// lead deja solo el artista principal: spotDL escribe a los invitados con barras («A/B/C»).
const lead = (s) => String(s || '').split('/')[0];
const single = (d) => { const n = new Map(d.albums.map((a) => [a.path, a.tracks])); return (t) => (n.get(t.albumPath) ?? 1) < 2; };
// songCard: una canción de un álbum suena con un toque (list es la fila, para que siga con las demás); un sencillo
// (one) abre su página, como un álbum de una canción. Mantener presionada abre el menú de la canción.
function songCard(t, list, one) {
  const kids = [cover(t.albumPath), el('p', { textContent: t.title }), el('p', { className: 'muted', textContent: lead(t.artist) })];
  const b = one ? el('a', { className: 'card', href: href('musica', `album/${t.albumPath}`) }, kids) : el('button', { className: 'card' }, kids);
  if (!one) {
    b.setAttribute('aria-label', `Reproducir ${joinText(t.title, lead(t.artist))}`);
    b.onclick = () => playAt(list, list.indexOf(t));
  }
  holdMenu(b, () => trackMenu(b, t));
  return b;
}
// albumCard: la tarjeta de un álbum, con su menú al mantenerla presionada.
function albumCard(a, sub) {
  const c = card(item.album(a), sub);
  holdMenu(c, () => albumMenu(c, a));
  return c;
}
// shelves arma Inicio sin repetir: cada canción y cada álbum aparece una sola vez. Casi todo llega de playlists de
// Spotify (una canción por álbum), así que las filas son de canciones; un álbum con varias se muestra como álbum.
// extra: promesa de { random, artist }, lo que se pide aparte (canciones al azar y un artista). Sus dos filas entran
// en su sitio cuando llega, sin tocar las que ya están: rearmarlas hacía parpadear todas las carátulas.
function shelves(d, extra) {
  const seen = new Set();
  const isSingle = single(d);
  const albums = new Map(d.albums.map((a) => [a.path, a]));
  const fresh = (ts, n = 12) => ts.filter((t) => !seen.has(t.path)).slice(0, n);
  const mark = (ts) => { for (const t of ts) seen.add(t.path); return ts; };
  const songs = (text, ts, link) => {
    if (ts.length < 2) return null;
    mark(ts);
    return frag(el('h2', { className: 'section-title' }, text, link), scroller(el('div', { className: 'shelf' }, ts.map((t) => songCard(t, ts, isSingle(t))))));
  };
  // Agregado recientemente: las canciones nuevas; las de un álbum con varias se juntan en una tarjeta del álbum.
  const added = [];
  const addedSongs = [];
  for (const t of d.fresh || []) {
    if (added.length >= 12 || seen.has(t.path)) continue;
    if (isSingle(t)) { addedSongs.push(t); added.push(t); } else if (albums.has(t.albumPath) && !added.some((x) => x.path === t.albumPath)) added.push(albums.get(t.albumPath));
  }
  const recent = fresh(d.recent || []);
  const out = [
    songs('Escuchado recientemente', recent),
    songs('Lo que más escuchas', fresh(d.top || [])),
  ];
  const addedFresh = added.filter((x) => !seen.has(x.path));
  if (addedFresh.length >= 2) {
    mark(addedSongs);
    const list = addedSongs.filter((t) => addedFresh.includes(t));
    out.push(frag(heading('Agregado recientemente'), scroller(el('div', { className: 'shelf' },
      addedFresh.map((x) => (x.albumPath !== undefined ? songCard(x, list, true) : albumCard(x, lead(x.artist))))))));
  }
  const late = el('div', { style: 'display: contents' }); // sin caja propia: sus filas se acomodan como las demás
  if (extra) late.append(ghostShelf(), ghostShelf()); // les guarda el sitio: al llegar no empujan lo de abajo
  out.push(late);
  extra?.then(({ random, artist, made }) => {
    // Hechos para ti: un mix por género que más oyes, uno de lo que no has oído y el resumen del año.
    const rows = [shelf('Hechos para ti', [...made.map((m) => card(mixItem(m))),
      (d.top || []).length > 0 && !offline.active && card({ href: href('musica', 'resumen'), name: `Tu ${new Date().getFullYear()}`, sub: 'Resumen del año', art: () => cover(null, { glyph: 'activity' }) })].filter(Boolean))];
    if (artist) {
      const more = fresh([...artist.popular, ...artist.tracks.filter((t) => !artist.popular.some((p) => p.path === t.path))]);
      rows.push(songs(`Más de ${artist.name}`, more, el('a', { className: 'section-link', href: href('musica', `artista/${artist.path}`), textContent: 'Ver artista' })));
    }
    rows.push(songs('Descubre en tu biblioteca', fresh(random)));
    late.replaceChildren(frag(rows)); // si el usuario ya se fue de Inicio, esto queda en una vista descartada
  });
  out.push(shelf('Playlists de otras cuentas', (d.shared || []).map((p) => card(item.playlist(p)))));
  // Artistas con varias canciones: los de una sola ya salen en las filas de canciones.
  out.push(shelf('Tus artistas', d.artists.filter((a) => a.tracks >= 3).sort((a, b) => b.plays - a.plays || b.tracks - a.tracks).slice(0, 12).map((a) => card(item.artist(a)))));
  return frag(out);
}

// Mixes: se piden una vez por sesión, para que la página de un mix traiga lo mismo que mostró su tarjeta.
let mixesOf = null; // { user, list: promesa }
function mixes() {
  if (mixesOf?.user !== userName) mixesOf = { user: userName, list: getJSON('/api/music/mixes').catch(() => { mixesOf = null; return null; }) };
  return mixesOf.list;
}
const mixName = (key) => (key === 'descubre' ? 'Descubrimiento' : `Mix ${genreName(key)}`);
const mixItem = (m) => ({ href: href('musica', `mix/${m.key}`), name: mixName(m.key), sub: [...new Set(m.tracks.map((t) => lead(t.artist)))].slice(0, 3).join(', '),
  art: (small) => cover(m.tracks[0].albumPath, { small }) });

// Buscar: un solo campo. Un enlace de Spotify o de YouTube se ofrece para descargar; cualquier otro
// texto busca en la biblioteca.

let query = ''; // texto del buscador
let searchTimer;
let searching; // petición de búsqueda en curso: escribir otra letra la cancela
function setQuery(value) {
  clearTimeout(searchTimer);
  query = value.trim();
  if (route().path === 'buscar') render();
}
$('#search').oninput = (e) => {
  clearTimeout(searchTimer);
  $('#search-clear').hidden = !e.target.value;
  // Espera a que deje de escribir; un enlace pegado no tiene nada que autocompletar.
  searchTimer = setTimeout(() => setQuery(e.target.value), downloadLinks(e.target.value).length ? 0 : 200);
};
$('#searchbox').onsubmit = (e) => {
  e.preventDefault();
  const v = $('#search').value.trim();
  if (downloadLinks(v).length) {
    if (v === query) return $('#view .dl-go')?.click(); // Enter sobre el enlace ya mostrado: descargar
  } else remember(v);
  $('#search').blur();
  setQuery(v);
};
$('#search-clear').onclick = () => { $('#search').value = ''; setQuery(''); $('#search').focus(); };
// Modo de búsqueda (celular): con el campo enfocado o algo escrito, la barra deja solo la flecha de volver y el campo.
// Con clase y no con :has(:focus): en el teléfono el estilo no se enteraba del foco puesto con el dedo.
function searchMode() {
  const inp = $('#search');
  document.body.classList.toggle('searching', route().path === 'buscar' && (document.activeElement === inp || !!inp.value));
}
for (const ev of ['focus', 'blur', 'input']) $('#search').addEventListener(ev, searchMode);
// La flecha cancela la búsqueda: borra lo escrito y suelta el campo.
$('#search-back').onclick = () => { $('#search').value = ''; setQuery(''); $('#search').blur(); searchMode(); };
export function syncSearchBox() {
  const inp = $('#search');
  if (inp.value.trim() !== query) inp.value = query;
  $('#search-clear').hidden = !inp.value;
  searchMode();
}

// downloadLinks saca del texto los enlaces de Spotify (open.spotify.com, con intl-xx y ?si=, o URI
// spotify:) y los de YouTube (watch?v=, youtu.be y playlist?list=), canónicos y sin repetir. Varios
// pegados de una vez pueden llegar sin separación (el campo quita los saltos de línea): el id se
// corta donde empieza el siguiente enlace.
const ID = '([A-Za-z0-9]{16,40}?)(?=https?:|spotify:|[^A-Za-z0-9]|$)';
const SPOTIFY = new RegExp(`open\\.spotify\\.com/(?:intl-[A-Za-z-]{2,10}/)?(track|album|playlist|artist)/${ID}|spotify:(track|album|playlist|artist):${ID}`, 'g');
const KINDS = { track: 'canción', album: 'álbum', playlist: 'playlist', artist: 'artista' };

// youtubeLink lee un enlace ya aislado del texto (el servidor repite esta validación).
function youtubeLink(raw) {
  let u;
  try { u = new URL(raw.replace(/[)\].,;:!?'"»]+$/, '')); } catch { return null; }
  if (u.hostname === 'youtu.be' || u.hostname === 'www.youtu.be') {
    const id = u.pathname.slice(1).replace(/\/+$/, '');
    return /^[A-Za-z0-9_-]{11}$/.test(id) ? { kind: 'track', url: `https://www.youtube.com/watch?v=${id}` } : null;
  }
  if (!['youtube.com', 'www.youtube.com', 'm.youtube.com', 'music.youtube.com'].includes(u.hostname)) return null;
  if (u.pathname === '/watch') { // con v= manda el video, aunque además traiga &list=
    const id = u.searchParams.get('v');
    if (/^[A-Za-z0-9_-]{11}$/.test(id || '')) return { kind: 'track', url: `https://www.youtube.com/watch?v=${id}` };
    const list = u.searchParams.get('list'); // sin video: es la página de una lista
    return /^[A-Za-z0-9_-]{12,64}$/.test(list || '') ? { kind: 'playlist', url: `https://www.youtube.com/playlist?list=${list}` } : null;
  }
  if (u.pathname === '/playlist') {
    const list = u.searchParams.get('list');
    return /^[A-Za-z0-9_-]{12,64}$/.test(list || '') ? { kind: 'playlist', url: `https://www.youtube.com/playlist?list=${list}` } : null;
  }
  return null; // Shorts, directos y canales no se descargan
}

function downloadLinks(text) {
  const out = new Map();
  for (const m of text.matchAll(SPOTIFY)) {
    const kind = m[1] || m[3], url = `https://open.spotify.com/${kind}/${m[2] || m[4]}`;
    out.set(url, { kind, url });
  }
  // Un enlace por trozo: el split deja cada https:// al comienzo de su trozo, así un watch con
  // &list= cuenta como el video y no como su lista.
  for (const chunk of text.split(/(?=https?:\/\/)/)) {
    const link = youtubeLink(chunk.split(/\s/)[0]);
    if (link) out.set(link.url, link);
  }
  return [...out.values()];
}

// Búsquedas recientes: solo en este navegador y por usuario.
const recentKey = () => `palobox.searches.${userName}`;
const KEEP = 20; // se guardan las últimas 20; se ven 3 y el resto con «Ver más»
function recentSearches() {
  try {
    const v = JSON.parse(localStorage.getItem(recentKey()));
    return Array.isArray(v) ? v.filter((x) => typeof x === 'string').slice(0, KEEP) : [];
  } catch { return []; }
}
function saveSearches(list) {
  try { localStorage.setItem(recentKey(), JSON.stringify(list.slice(0, KEEP))); } catch {} // modo privado o cupo lleno: no se recuerdan
}
function remember(q) {
  if (q.length >= 2) saveSearches([q, ...recentSearches().filter((x) => fold(x) !== fold(q))]);
}

function searchView() {
  searching?.abort();
  const links = downloadLinks(query);
  if (links.length && !offline.active) return linkView(links); // descargar necesita conexión
  return query.length < 2 ? suggestView() : resultsView(query);
}

// Con el campo vacío: búsquedas recientes y el índice de artistas. Las descargas se ven en Tu biblioteca.
async function suggestView() {
  const d = await ensureLib().catch(() => null);
  const recents = recentSearches();
  // Para explorar sin escribir: los artistas con varias canciones, en orden alfabético. Inicio ya muestra lo
  // reciente; los artistas de una o dos canciones se encuentran escribiendo.
  let browse = (d?.artists || []).filter((a) => a.tracks >= 3);
  if (browse.length < 6) browse = d?.artists || []; // biblioteca pequeña: todos
  browse = [...browse].sort((a, b) => a.name.localeCompare(b.name, 'es'));
  const recentRow = (q) => {
    const b = el('button', { className: 'row' }, el('span', { className: 'type', style: '--tc: var(--muted)' }, icon('search')),
      el('div', { className: 'row-text' }, el('p', { className: 'ellipsis', textContent: q })));
    b.setAttribute('aria-label', `Buscar ${q}`);
    b.onclick = () => { remember(q); setQuery(q); };
    const x = el('button', { className: 'icon-btn' }, icon('x'));
    x.setAttribute('aria-label', `Quitar «${q}» de las búsquedas recientes`);
    x.onmousedown = (e) => e.preventDefault(); // no le quita el foco al campo: el teclado queda como estaba
    // Se quita solo la fila, sin volver a pintar la vista; la siguiente sube sola (el CSS oculta de la 4.ª en adelante).
    x.onclick = () => {
      saveSearches(recentSearches().filter((r) => r !== q));
      const ul = x.closest('ul');
      x.parentNode.remove();
      if (!ul.children.length) ul.parentNode.querySelectorAll('.recent-searches').forEach((n) => n.remove());
      else ul.nextElementSibling.hidden = ul.children.length <= 3 || !ul.classList.contains('collapsed');
    };
    return el('li', { className: 'row-wrap' }, b, x);
  };
  const ul = el('ul', { className: 'list collapsed recent-searches' }, recents.map(recentRow));
  const more = el('button', { className: 'icon-btn recent-searches recent-more', hidden: recents.length <= 3 }, icon('more'));
  more.setAttribute('aria-label', 'Ver todas las búsquedas recientes');
  more.onmousedown = (e) => e.preventDefault();
  more.onclick = () => { ul.classList.remove('collapsed'); more.hidden = true; };
  return frag(
    recents.length > 0 && frag(Object.assign(heading('Búsquedas recientes'), { className: 'section-title recent-searches' }), ul, more),
    browse.length ? frag(heading('Explora por artista', browse.length), el('div', { className: 'cards compact' }, browse.map((a) => card(item.artist(a), songs(a.tracks)))))
      : empty('search', 'Busca en tu música', 'Artistas, álbumes, canciones o playlists. Pega uno o varios enlaces para descargar lo que falta.'));
}

async function resultsView(q) {
  const { signal } = (searching = new AbortController());
  const [found, d] = await Promise.all([getJSON(`/api/music/search?q=${encodeURIComponent(q)}`, { signal }), ensureLib().catch(() => {})]);
  const { tracks, albums, artists, playlists } = found;
  const out = [];
  const starts = (x) => ` ${fold(x.name)}`.includes(` ${fold(q)}`);
  // Resultado principal: un artista o álbum con una palabra que empiece por lo escrito; si no, la primera canción.
  const best = artists.find(starts) ? item.artist(artists.find(starts)) : albums.find(starts) ? item.album(albums.find(starts))
    : !tracks.length && (artists[0] ? item.artist(artists[0]) : albums[0] ? item.album(albums[0]) : playlists[0] && item.playlist(playlists[0]));
  let top = best && el('a', { className: 'top-result', href: best.href }, best.art(false), el('p', { textContent: best.name }), el('p', { className: 'muted', textContent: best.sub }));
  if (!best && tracks.length) {
    const t = tracks[0];
    // El resultado principal abre el álbum (o la página del sencillo); la canción suena desde la lista de al lado.
    top = el('a', { className: 'top-result', href: href('musica', `album/${t.albumPath}`) }, cover(t.albumPath), el('p', { textContent: t.title }),
      el('p', { className: 'muted', textContent: joinText(d && single(d)(t) ? 'Sencillo' : 'Canción', t.artist) }));
    holdMenu(top, () => trackMenu(top, t));
  }
  if (top) {
    out.push(el('div', { className: 'search-top' },
      el('section', {}, heading('Resultado principal'), top),
      tracks.length > 0 && el('section', {}, heading('Canciones'), trackList(tracks.slice(0, 5), { covers: true, sub: (t) => joinText(t.artist, t.album), solo: true }))));
  } else out.push(note('Aún no está en PaloBox. Si no aparece abajo para descargar, pega aquí su enlace.', 'first'));
  out.push(shelf('Artistas', artists.map((a) => card(item.artist(a)))),
    shelf('Álbumes', albums.filter((a) => a.tracks > 1).map((a) => albumCard(a, joinText(a.artist, a.year)))), // los de una canción ya salen como canción
    shelf('Playlists', playlists.map((p) => card(item.playlist(p)))));
  if (tracks.length > 5) out.push(heading('Más canciones'), trackList(tracks.slice(5), { covers: true, sub: (t) => joinText(t.artist, t.album), solo: true }));
  if (!offline.active && q.length >= 3) {
    out.push(webResults(q, signal, [...tracks.map((t) => [t.artist, t.title]), ...albums.map((a) => [a.artist, a.name])], playlists.map((p) => p.name)));
  }
  // Lo que se abre o reproduce desde aquí queda en las búsquedas recientes.
  return el('div', { onclick: (e) => e.target.closest('a, button') && remember(q) }, out);
}

// webResults: lo que no está en la biblioteca (de Spotify, o de YouTube Music si Spotify falla), debajo de lo de la
// biblioteca. Llega después y no la detiene; si las descargas están apagadas o la búsqueda falla, la sección no aparece.
// mine: [artista, título] de lo local; lists: nombres de las playlists que ve el usuario (una de Spotify se esconde
// solo si hay una con el mismo nombre: su dueño casi nunca coincide). Las carátulas las sirve PaloBox (/api/spotdl/cover/…), no Spotify ni Google.
function webResults(q, signal, mine, lists) {
  const box = el('section', {});
  const key = (artist, title) => `${fold(artist.split(', ')[0])}\n${fold(title)}`; // el servicio junta los artistas con «, »
  // Lo local puede unir los artistas con «/» (M4A) o «, » (MP3): cuenta cualquiera, y el nombre entero («AC/DC»).
  const have = new Set(mine.flatMap(([a = '', t = '']) => [...a.split(/, |\//), a].map((x) => key(x, t))));
  const haveList = new Set(lists.map((n) => fold(n || '')));
  (async () => {
    await new Promise((ok) => setTimeout(ok, 600)); // Spotify no se consulta por cada letra: solo al dejar de escribir
    if (signal.aborted || !box.isConnected || $('#search').value.trim() !== q) return;
    const r = await api(`/api/spotdl/search?q=${encodeURIComponent(q)}`, { signal }).catch(() => null);
    const items = r?.ok ? (await r.json().catch(() => ({}))).items || [] : [];
    const rows = items.filter((x) => (x.kind === 'playlist' ? !haveList.has(fold(x.title)) : !have.has(key(x.artist, x.title)))).map((x) => webRow(x));
    if (rows.length && !signal.aborted) box.replaceChildren(heading('Para descargar'), el('ul', { className: 'list' }, rows));
  })();
  return box;
}

// webRow: un resultado de Spotify o YouTube Music (canción, álbum, playlist o artista) con su botón Descargar. sub: la
// segunda línea, si no es la de siempre. Un artista no trae botón: su discografía entera es demasiado; se abre y se elige.
function webRow(x, sub) {
  const album = x.kind === 'album', list = x.kind === 'playlist', artist = x.kind === 'artist';
  const art = cover(null, { small: true, round: artist, glyph: artist ? 'user' : 'music' });
  if (x.cover) art.append(lazyImg(x.cover));
  let btn = null;
  if (!artist) {
    btn = el('button', { className: 'btn secondary' }, icon('download'), el('span', { className: 'wide', textContent: 'Descargar' }));
    btn.setAttribute('aria-label', `Descargar ${list ? 'la playlist ' : ''}${joinText(x.title, x.artist)}`);
    btn.onclick = () => requestDownloads([{ url: x.url }], btn, { stay: true });
  }
  const text = [art, el('div', { className: 'row-text' }, el('p', { className: 'ellipsis', textContent: x.title }),
    el('p', { className: 'muted ellipsis', textContent: sub ?? joinText(album ? 'Álbum' : list ? 'Playlist' : artist ? 'Artista' : 'Canción', x.artist, album && x.year) }))];
  // Un álbum, playlist o artista de Spotify se abre para ver qué trae; los de YouTube Music (respaldo) no.
  const open = SPOTIFY_LIST.exec(x.url);
  return el('li', { className: 'row-wrap' }, open ? el('a', { className: 'row', href: href('musica', `descargar/${open[1]}/${open[2]}`) }, text)
    : el('div', { className: 'row static' }, text), btn);
}

const SPOTIFY_LIST = /^https:\/\/open\.spotify\.com\/(album|playlist|artist)\/([A-Za-z0-9]{16,40})$/;

// previewView: un álbum o playlist de Spotify abierto desde «Para descargar», para ver qué trae antes de bajarlo, entero
// o canción por canción. El servidor marca las que ya están (have): aquí no están las canciones de la biblioteca, solo
// álbumes y artistas. Trae hasta 200; las demás llegan con «Descargar todo».
async function previewView(arg) {
  const url = `https://open.spotify.com/${arg}`;
  if (!SPOTIFY_LIST.test(url)) return gone('Esta página no existe');
  const album = arg.startsWith('album/'), artist = arg.startsWith('artist/');
  const what = album ? 'el álbum' : artist ? 'el artista' : 'la playlist';
  const back = linkBtn('Volver a Buscar', href('musica', 'buscar'), 'search');
  if (offline.active) return empty('alert', `No se puede abrir ${what}`, 'Sin conexión no se ve lo que hay para descargar.', back);
  const r = await api(`/api/spotdl/preview?url=${encodeURIComponent(url)}`).catch(() => null);
  if (!r?.ok) {
    const why = r ? await r.text().catch(() => '') : OFFLINE;
    // «no encontrado» es el 404 de la app: el servicio de descargas está apagado; el del servicio ya trae su mensaje.
    return empty('alert', `No se pudo abrir ${what}`, why === 'no encontrado' ? 'Las descargas no están activadas en este servidor.' : why || 'Intenta de nuevo en un momento.', back);
  }
  const d = await r.json();
  if (artist) return artistPreview(d);
  const art = cover(null);
  if (d.cover) art.append(lazyImg(d.cover));
  const all = el('button', { className: 'btn primary' }, icon('download'), 'Descargar todo');
  all.setAttribute('aria-label', `Descargar todo ${what} ${d.title}`);
  all.onclick = () => requestDownloads([{ url: d.url }], all, { stay: true });
  const rows = d.tracks.map((t, i) => {
    let act;
    if (t.have) act = el('span', { className: 'muted have' }, icon('check'), 'En PaloBox');
    else {
      act = el('button', { className: 'btn secondary' }, icon('download'), el('span', { className: 'wide', textContent: 'Descargar' }));
      act.setAttribute('aria-label', `Descargar ${joinText(t.title, t.artist)}`);
      act.onclick = () => requestDownloads([{ url: t.url }], act, { stay: true });
    }
    const art = !album && cover(null, { small: true });
    if (art && t.cover) art.append(lazyImg(t.cover));
    return el('li', { className: 'row-wrap' }, el('div', { className: 'row static' }, album ? el('span', { className: 'num', textContent: i + 1 }) : art,
      el('div', { className: 'row-text' }, el('p', { className: 'ellipsis', textContent: t.title }),
        el('p', { className: 'muted ellipsis', textContent: album ? t.artist : joinText(t.artist, t.album) }))),
    el('span', { className: 'dur muted', textContent: t.duration ? clock(t.duration) : '' }), act);
  });
  const more = d.total - d.tracks.length;
  return page({
    label: album ? 'Álbum' : 'Playlist', title: d.title, art, tracks: [], play: false, actions: [all],
    meta: [d.artist, album && d.year, songs(d.total || d.tracks.length)],
    body: frag(rows.length ? el('ul', { className: 'list preview' }, rows) : note('No se ven sus canciones, pero Descargar todo las baja.', 'first'),
      more > 0 && note(`Y ${plural(more, 'canción más', 'canciones más')}: se bajan con Descargar todo.`, 'first')),
  });
}

// artistPreview: un artista de Spotify (previewView): sus canciones populares, álbumes y sencillos, para bajar lo que se
// quiera. Los álbumes se abren como cualquiera de «Para descargar». Sin «Descargar todo»: serían decenas de lanzamientos.
function artistPreview(d) {
  const art = cover(null, { round: true, glyph: 'user' });
  if (d.cover) art.append(lazyImg(d.cover));
  const list = (xs, sub) => el('ul', { className: 'list' }, xs.map((x) => webRow(x, sub(x))));
  const top = d.tracks.filter((t) => !t.have);
  const body = frag(
    top.length > 0 && frag(heading('Populares'), list(top, (t) => joinText(t.artist, t.duration && clock(t.duration)))),
    d.albums?.length > 0 && frag(heading('Álbumes'), list(d.albums, (a) => a.year)),
    d.singles?.length > 0 && frag(heading('Sencillos y EP'), list(d.singles, (a) => a.year)));
  return page({
    label: 'Artista', title: d.title, art, tracks: [], play: false,
    meta: [plural((d.albums?.length || 0) + (d.singles?.length || 0), 'lanzamiento', 'lanzamientos')],
    body: body.childNodes.length ? body : note('Spotify no muestra nada de este artista para descargar.', 'first'),
  });
}

// Uno o varios enlaces pegados: la acción destacada es descargarlo, no buscarlo. downloads() solo dice si el servicio está
// activo; la lista con el avance queda en Tu biblioteca.
async function linkView(links) {
  const dl = await downloads();
  const many = links.length > 1;
  const what = many ? (links.every((l) => l.kind === 'track') ? `${links.length} canciones` : `${links.length} enlaces`) : KINDS[links[0].kind];
  if (!dl) {
    return empty('alert', 'No se puede descargar ahora', dl === false
      ? 'Las descargas no están activadas en este servidor. Pídele al administrador que las active.'
      : 'El servicio de descargas no responde. Intenta de nuevo en un momento.');
  }
  const btn = el('button', { className: 'btn primary dl-go' }, icon('download'), `Descargar ${what}`);
  btn.onclick = () => requestDownloads(links, btn);
  return frag(el('section', { className: 'dl-card' },
    el('span', { className: 'type', style: '--tc: var(--t-audio)' }, icon('download')),
    el('div', { className: 'row-text' }, el('p', { textContent: many ? `Enlaces para descargar: ${what}` : `Enlace para descargar: ${what}` }),
      el('p', { className: 'muted', textContent: 'El avance se ve en Tu biblioteca; al terminar aparece en Inicio.' })),
    btn));
}

// requestDownloads pide las descargas (enlaces pegados o lo elegido en «Para descargar»). Con enlaces pegados lleva a Tu
// biblioteca; desde «Para descargar» (stay) se queda donde está, para seguir eligiendo, y el botón queda como «En cola».
async function requestDownloads(links, btn, { stay = false } = {}) {
  btn.disabled = true;
  let bad = 0, why = OFFLINE;
  for (const l of links) { // de a uno: el servicio revisa el tope de la cola en cada pedido
    const r = await api('/api/spotdl', json('POST', { url: l.url })).catch(() => null);
    if (!r?.ok) { bad++; if (r) why = await r.text(); }
  }
  btn.disabled = false;
  if (bad === links.length) return toast(why, { kind: 'warn' });
  if (stay) {
    btn.replaceChildren(icon('check'), el('span', { className: 'wide', textContent: 'En cola' }));
    btn.disabled = true; // ya está en la cola: otro toque la pediría de nuevo
    return toast('Quedó en la cola. El avance lo ves en Tu biblioteca.', { kind: 'ok' });
  }
  if (bad) toast(`${plural(bad, 'enlace no se pudo', 'enlaces no se pudieron')} pedir: ${why}`, { kind: 'warn', sticky: true });
  else toast(links.length > 1 ? 'Quedaron pedidos. El avance lo ves aquí, en Tu biblioteca.' : 'Quedó pedido. El avance lo ves aquí, en Tu biblioteca.', { kind: 'ok' });
  setQuery('');
  go('musica', 'biblioteca'); // el avance de las descargas solo se muestra ahí
}

// Descargas de música (/api/spotdl): el avance se ve solo en Tu biblioteca.
// downloads devuelve { node, paint }, false si el servicio no está activado o null si no responde.
// El servicio decide los estados: queued/downloading corren, error se puede reintentar y
// finished ya no es una fila sino un aviso que se muestra una vez y se borra.
const ACTIVE = { queued: 'En cola', downloading: 'Descargando' };
export function jobRow(j, repaint) {
  const active = j.status in ACTIVE;
  const again = j.attempts > 1; // un reintento: solo las canciones que fallaron
  const title = j.title || 'Descarga';
  const pct = j.progress == null ? null : Math.round(j.progress * 100);
  // Antes de bajar, el servicio busca cada canción en YouTube (minutos en una playlist) y aún no hay nombre ni avance.
  // shortcut: también sale los segundos que tarda la primera canción en bajar; si molesta, que el servicio marque la fase.
  const searching = j.status === 'downloading' && !again && !j.done && !j.current;
  const state = searching ? (j.total > 1 ? `Buscando ${j.total} canciones` : 'Buscando la canción')
    : j.status === 'downloading' ? joinText(j.total ? `${again ? 'Reintentando' : 'Descargando'} ${j.done} de ${j.total}` : again ? 'Reintentando' : 'Descargando', j.current)
    : j.status === 'queued' ? (again ? 'Reintento en cola' : 'En cola') : j.error;
  const row = el('div', { className: 'row static' }, el('span', { className: 'type', style: '--tc: var(--t-audio)' }, icon('music')),
    el('div', { className: 'row-text' }, el('p', { textContent: title }),
      el('p', { className: 'muted', textContent: joinText(state, !j.mine && j.owner && `pedida por ${j.owner}`) }),
      active && pct != null && el('div', { className: 'bar' }, el('span', { style: `width: ${pct}%` }))));
  // Solo quien la pidió (o el admin) la cancela, quita o reintenta; el servicio lo vuelve a validar.
  if (!j.mine) return el('li', { className: 'row-wrap' }, row);
  const send = async (url, opts) => {
    const r = await api(url, opts).catch(() => null);
    if (!r?.ok) return toast(r ? await r.text() : OFFLINE, { kind: 'warn' });
    repaint();
  };
  const del = el('button', { className: 'icon-btn' }, icon(active ? 'x' : 'trash'));
  del.setAttribute('aria-label', `${active ? 'Cancelar la descarga de' : 'Quitar de la lista'} ${title}`);
  del.onclick = async () => {
    if (active && !(await ask({ heading: `¿Cancelar «${j.title || 'esta descarga'}»?`, text: 'Lo que ya bajó se queda en la biblioteca.', ok: 'Cancelar descarga', danger: true }))) return;
    send(`/api/spotdl/${j.id}`, { method: 'DELETE' });
  };
  if (j.status !== 'error') return el('li', { className: 'row-wrap' }, row, del);
  // En celular solo el ícono (con aria-label), para que el mensaje de la fila tenga espacio.
  const retry = el('button', { className: 'btn secondary' }, icon('repeat'), el('span', { className: 'wide', textContent: 'Reintentar' }));
  retry.setAttribute('aria-label', `Reintentar lo que falló de ${title}`);
  retry.onclick = () => send(`/api/spotdl/${j.id}/retry`, { method: 'POST' });
  return el('li', { className: 'row-wrap' }, row, retry, del);
}

let dlGen = 0; // solo la última sección de descargas pintada sigue consultando
let dlTimer;
const shown = new Set(); // avisos ya mostrados en esta pestaña, por si el borrado tarda
async function downloads() {
  const jobs = el('section', {});
  const gen = ++dlGen;
  let busy = false; // había descargas activas en la pasada anterior
  const paint = async () => {
    clearTimeout(dlTimer);
    const r = await api('/api/spotdl').catch(() => null);
    if (gen !== dlGen) return null;
    if (!r?.ok) return null; // las descargas son un extra: si fallan, la vista se muestra igual
    const { enabled, items } = await r.json();
    if (!enabled) return false;
    const rows = items.filter((j) => j.status !== 'finished');
    const news = items.filter((j) => j.status === 'finished' && !shown.has(j.id));
    const live = rows.some((j) => j.status in ACTIVE);
    jobs.replaceChildren(...(rows.length ? [heading('Descargas', rows.length), el('ul', { className: 'list' }, rows.map((j) => jobRow(j, paint)))] : []));
    if (news.length) {
      // El servicio guarda el aviso hasta que se ve; al mostrarlo se borra.
      for (const n of news) { shown.add(n.id); api(`/api/spotdl/${n.id}`, { method: 'DELETE' }).catch(() => {}); }
      toast(news.map((n) => n.notice).join(' '), { kind: news.some((n) => n.error) ? 'warn' : 'ok' });
    }
    if ((busy && !live) || news.length) {
      // Terminó algo: la barra lateral muestra lo nuevo y Tu biblioteca se vuelve a pintar.
      library().then(() => news.length && jobs.isConnected && route().path === 'biblioteca' && render()).catch(() => {});
    }
    busy = live;
    if (live) tick();
    return true;
  };
  // Mientras haya descargas activas se consulta cada 4 s, aunque se cambie de vista (así llega el
  // aviso); con el foco en la lista se espera, para no quitárselo al teclado.
  const tick = () => {
    dlTimer = setTimeout(() => gen === dlGen && (jobs.contains(document.activeElement) ? tick() : paint()), 4000);
  };
  const ok = await paint();
  return ok && { node: jobs, paint };
}

// Tu biblioteca: lo que el usuario guardó (ver libItems), en lista o cuadrícula.

let filter = ''; // '' = todo; 'playlists' | 'artists' | 'albums'
let recent = true; // orden: recientes o alfabético
let grid = (() => { try { return localStorage.getItem('palobox.libgrid') === '1'; } catch { return false; } })();

async function libraryView() {
  const [d, dl] = await Promise.all([library(), downloads()]);
  const box = el('div', {});
  const chips = [['playlists', 'Playlists'], ['artists', 'Artistas'], ['albums', 'Álbumes']].map(([k, text]) => {
    const b = el('button', { className: 'chip', textContent: text });
    b.onclick = () => { filter = filter === k ? '' : k; paint(); };
    b.dataset.k = k;
    return b;
  });
  const order = el('button', { className: 'btn ghost' });
  order.onclick = () => { recent = !recent; paint(); };
  const layout = el('button', { className: 'icon-btn' });
  layout.onclick = () => {
    grid = !grid;
    try { localStorage.setItem('palobox.libgrid', grid ? '1' : '0'); } catch {}
    paint();
  };
  const add = el('button', { className: 'btn secondary' }, icon('plus'), 'Crear playlist');
  add.onclick = () => newPlaylist(add);
  // Los filtros repintan la lista sin volver a pedir la biblioteca.
  function paint() {
    for (const b of chips) b.setAttribute('aria-pressed', filter === b.dataset.k);
    order.replaceChildren(icon(recent ? 'down' : 'up'), recent ? 'Recientes' : 'Alfabético');
    order.setAttribute('aria-label', `Orden: ${recent ? 'recientes primero' : 'alfabético'}. Cambiar`);
    layout.replaceChildren(icon(grid ? 'list' : 'grid'));
    layout.setAttribute('aria-label', grid ? 'Ver como lista' : 'Ver como cuadrícula');
    const items = libItems(d, { show: filter, recent });
    box.replaceChildren(grid ? el('div', { className: 'cards compact' }, items.map((it) => pinnable(card(it), it)))
      : el('ul', { className: 'list lib' }, items.map((it) => el('li', {}, pinnable(libRow(it), it)))));
  }
  paint();
  const filters = el('div', { className: 'toolbar' }, chips);
  filters.setAttribute('role', 'group');
  filters.setAttribute('aria-label', 'Filtrar la biblioteca');
  const saved = offlineBox();
  // Con algo encima (descargas o lo guardado en el celular), el título separa la biblioteca de eso.
  return frag(filters,
    el('div', { className: 'toolbar lib-tools' }, order, el('span', { className: 'spacer' }), layout, !offline.active && add),
    dl?.node, saved, (dl || saved) && heading('Biblioteca'), box);
}

// Páginas de álbum, artista y playlist: encabezado grande, botones de reproducir y lista de pistas

// tint tiñe el encabezado con el color de la carátula; si el canvas falla queda el fondo normal.
const tint = (hero, art) => art.querySelector('img')?.addEventListener('load', (e) => hero.style.setProperty('--tint', coverColor(e.target) ?? ''));

// Etiquetas de género de una playlist: una por cada género que tiene, de más a menos canciones; tocar una deja
// solo esas canciones (y Reproducir suena esas). El género es el del artista (catálogo); con uno solo no salen.
const GENRES = { regueton: 'Reguetón', norteno: 'Norteño', 'hip-hop': 'Rap', rnb: 'R&B' }; // el servidor ya une rap, rock y pop sin importar el idioma
const genreName = (g) => { const k = g.split('/').pop(); return GENRES[k] ?? k[0].toUpperCase() + k.slice(1); };
// byGenre devuelve { body, shown }. list(pistas, filtrada) pinta la lista; shown() son las pistas a la vista.
// Además de las etiquetas, una lista larga trae un campo para buscar en ella y un botón para ordenarla; con
// cualquiera de los tres puesto la lista cuenta como filtrada (no se reordena a mano).
// shortcut: sin conexión no hay catálogo de artistas y las etiquetas no salen; guardar el género con lo descargado si hace falta.
const SORTS = [['', 'Orden de la lista'], ['title', 'Título'], ['artist', 'Artista'], ['album', 'Álbum'], ['dur', 'Duración']];
function byGenre(d, tracks, list) {
  const of = new Map((d?.artists || []).map((a) => [a.path, a.genre]));
  const genre = (t) => of.get(t.path.split('/')[0]); // la carpeta del artista, como en el servidor
  const count = new Map();
  for (const t of tracks) if (genre(t)) count.set(genre(t), (count.get(genre(t)) || 0) + 1);
  if (count.size < 2 && tracks.length < 3) return { body: list(tracks, false), shown: () => tracks };
  let on = '', text = '', sort = '';
  let shown = tracks;
  const box = el('div', {});
  const again = () => { paint(); markPlaying(); };
  const chips = count.size < 2 ? [] : [...count].sort((a, b) => b[1] - a[1]).map(([g]) => {
    const b = el('button', { className: 'chip', textContent: genreName(g) });
    b.onclick = () => { on = on === g ? '' : g; again(); };
    b.dataset.k = g;
    return b;
  });
  const find = tracks.length >= 8 && el('input', { type: 'search', className: 'chip find', placeholder: 'Buscar en la lista' });
  if (find) {
    find.setAttribute('aria-label', 'Buscar en esta lista');
    find.oninput = () => { text = fold(find.value.trim()); again(); };
  }
  const order = tracks.length >= 3 && el('button', { className: 'chip' });
  if (order) order.onclick = () => menu(order, 'Ordenar por', SORTS.map(([k, label]) => ({ icon: k === sort ? 'check' : 'list', label, run: () => { sort = k; again(); } })));
  function paint() {
    shown = tracks.filter((t) => (!on || genre(t) === on) && (!text || fold(`${t.title} ${t.artist} ${t.album}`).includes(text)));
    if (sort) shown = [...shown].sort((a, b) => (sort === 'dur' ? a.dur - b.dur : String(a[sort]).localeCompare(String(b[sort]), 'es')));
    for (const b of chips) b.setAttribute('aria-pressed', on === b.dataset.k);
    if (order) order.textContent = sort ? `Por ${SORTS.find(([k]) => k === sort)[1].toLowerCase()}` : 'Ordenar';
    box.replaceChildren(shown.length ? list(shown, !!(on || text || sort)) : note('Nada en esta lista coincide.'));
  }
  paint();
  const bar = el('div', { className: 'toolbar' }, find, order, chips);
  bar.setAttribute('role', 'group');
  bar.setAttribute('aria-label', 'Buscar, ordenar y filtrar por género');
  return { body: frag(bar, box), shown: () => shown };
}

// page arma una página de colección. meta: textos o nodos bajo el título; actions: botones extra; body: lo que va bajo los botones.
// shown: las pistas que suenan con Reproducir cuando la lista se puede filtrar.
// play: false quita Reproducir y Aleatorio (lo que aún no está en la biblioteca).
function page({ label, title, art, meta, tracks, actions = [], body, shown = () => tracks, play: playable = true }) {
  document.title = `${title} · PaloBox`;
  const hero = el('header', { className: 'hero' }, art, el('div', { className: 'hero-text' },
    el('p', { className: 'hero-label', textContent: label }), el('h1', { textContent: title }),
    el('p', { className: 'hero-meta' }, meta.filter(Boolean).flatMap((m, i) => (i ? [' · ', m] : [m])))));
  tint(hero, art);
  const play = el('button', { className: 'icon-btn play-big' }, icon('play'));
  play.setAttribute('aria-label', `Reproducir ${title}`);
  play.disabled = !tracks.length;
  play.onclick = () => { const ts = shown(); playAt(ts, isShuffle() ? Math.floor(Math.random() * ts.length) : 0); };
  const mix = el('button', { className: 'icon-btn toggle' }, icon('shuffle'));
  mix.dataset.act = 'shuffle';
  mix.setAttribute('aria-label', 'Aleatorio');
  mix.setAttribute('aria-pressed', isShuffle());
  return frag(hero, el('div', { className: 'actions' }, playable && [play, mix], actions), body);
}
const total = (tracks) => { const s = tracks.reduce((n, t) => n + t.dur, 0); return s > 0 && fmtLong(s); };
const songs = (n) => plural(n, 'canción', 'canciones');

async function albumView(path) {
  const [al] = await Promise.all([getJSON(`/api/music/album?path=${encodeURIComponent(path)}`), ensureLib().catch(() => {})]);
  if (!al) return gone('Este álbum ya no está');
  return page({
    label: al.tracks.length === 1 ? 'Sencillo' : 'Álbum', title: al.name, art: cover(al.path), tracks: al.tracks, actions: [saveButton('album', al), downloadButton(al.tracks)],
    meta: [al.artistPath && el('a', { href: href('musica', `artista/${al.artistPath}`), textContent: al.artist }), al.year || null, songs(al.tracks.length), total(al.tracks)],
    body: trackList(al.tracks),
  });
}

async function artistView(path) {
  const [ar] = await Promise.all([getJSON(`/api/music/artist?path=${encodeURIComponent(path)}`), ensureLib().catch(() => {})]);
  if (!ar) return gone('Este artista ya no está');
  return page({
    label: 'Artista', title: ar.name, art: cover(ar.path, { round: true, glyph: 'user' }), tracks: ar.tracks, actions: [saveButton('artist', ar)],
    meta: [plural(ar.albums.length, 'álbum', 'álbumes'), songs(ar.tracks.length)],
    body: frag(heading('Populares'), trackList(ar.popular, { covers: true, sub: (t) => t.album }),
      heading('Discografía'), el('div', { className: 'cards' }, ar.albums.map((a) => albumCard(a, joinText(a.year || null, a.tracks === 1 ? 'Sencillo' : songs(a.tracks)))))),
  });
}

const emptyList = () => empty('music', 'Aún no hay canciones aquí', 'Agrégalas desde el menú de cualquier canción.', linkBtn('Buscar música', href('musica', 'buscar'), 'search'));

async function likedView() {
  const tracks = await getJSON('/api/music/likes');
  const d = await ensureLib().catch(() => {});
  const { body, shown } = byGenre(d, tracks, (ts) => trackList(ts, { covers: true, sub: (t) => joinText(t.artist, t.album) }));
  return page({
    shown,
    label: 'Playlist', title: 'Canciones que te gustan', art: el('div', { className: 'cover liked' }, icon('heart')), tracks, actions: [downloadButton(tracks)],
    meta: [songs(tracks.length), total(tracks)],
    body: tracks.length ? body
      : empty('heart', 'Aún no te gusta ninguna', 'Toca el corazón de una canción y queda guardada aquí.', linkBtn('Buscar música', href('musica', 'buscar'), 'search')),
  });
}

// Canciones descargadas: todo lo que hay en este celular, con o sin conexión. Desde aquí se quitan.
async function downloadsView() {
  await ensureLib().catch(() => {});
  const tracks = offline.tracks();
  const del = el('button', { className: 'icon-btn' }, icon('trash'));
  del.setAttribute('aria-label', 'Borrar todas las descargas');
  del.onclick = wipeDownloads;
  return page({
    label: 'Playlist', title: 'Canciones descargadas', art: downloadsCover(), tracks, actions: [tracks.length > 0 && del],
    meta: [songs(tracks.length), total(tracks), tracks.length > 0 && `${Math.round(offline.bytes() / 1048576)} MB en este celular`],
    body: tracks.length ? trackList(tracks, { covers: true, sub: (t) => joinText(t.artist, t.album) })
      : empty('download', 'Aún no hay descargas', offline.active ? 'Cuando tengas conexión, toca el botón de descarga en un álbum o una playlist.' : 'Toca el botón de descarga en un álbum o una playlist para escucharlos sin conexión.'),
  });
}

async function playlistView(id) {
  const base = `/api/music/playlists/${encodeURIComponent(id)}`;
  const [pl, d] = await Promise.all([getJSON(base), ensureLib().catch(() => {})]);
  if (!pl) return gone('Esta playlist ya no está');
  const { tracks } = pl;
  // Una playlist descargada se pone al día cada vez que se abre con conexión: sin conexión mostrará de estas
  // canciones las que estén en el celular.
  if (!offline.active && offline.keeps(pl.id)) offline.keepPlaylist(pl, tracks);
  const send = async (url, opts, fail) => {
    const r = await api(url, opts).catch(() => null);
    if (!r?.ok) return toast(r ? fail : OFFLINE, { kind: 'warn' });
    await library().catch(() => {});
    return true;
  };
  const move = async (from, to) => {
    const paths = tracks.map((t) => t.path);
    paths.splice(to, 0, ...paths.splice(from, 1));
    if (await send(`${base}/order`, json('PUT', { paths }), 'No se pudo cambiar el orden.')) render();
  };
  // La playlist de otra cuenta se oye, se guarda en Tu biblioteca y se descarga; solo si es colaborativa se le
  // agregan, quitan y reordenan canciones. Nombre, descripción, carátula y borrarla son del dueño.
  const mine = pl.mine !== false; // sin conexión no viene: todas se ven igual y ninguna se edita
  const canEdit = mine || pl.collab;
  const sv = { path: pl.id, name: pl.name, saved: pl.saved };
  const patch = async (body, fail, done) => {
    if (!(await send(base, json('PATCH', body), fail))) return;
    if (done) toast(done, { kind: 'ok' });
    render();
  };
  const pickCover = () => {
    const f = el('input', { type: 'file', accept: 'image/*' });
    f.onchange = async () => {
      if (f.files[0] && await send(`${base}/cover`, { method: 'PUT', body: f.files[0] }, 'No se pudo usar esa imagen. Prueba con un JPG o PNG de menos de 8 MB.')) render();
    };
    f.click();
  };
  const toFolder = async (folder) => { if (await send(`${base}/folder`, json('PUT', { folder }), 'No se pudo mover la playlist. El nombre de la carpeta no puede llevar «/».')) render(); };
  const more = el('button', { className: 'icon-btn' }, icon('more'));
  more.setAttribute('aria-label', `Más acciones para ${pl.name}`);
  more.setAttribute('aria-haspopup', 'menu');
  more.onclick = () => menu(more, `Acciones de ${pl.name}`, [
    mine && { icon: 'edit', label: 'Cambiar nombre', run: async () => {
      const name = await ask({ heading: 'Cambiar nombre', input: pl.name, ok: 'Guardar' });
      if (name && name !== pl.name) patch({ name }, 'No se pudo cambiar el nombre.');
    } },
    mine && { icon: 'info', label: pl.descr ? 'Cambiar descripción' : 'Agregar descripción', run: async () => {
      const descr = await ask({ heading: 'Descripción', text: 'Hasta 300 caracteres. Déjala vacía para quitarla.', input: pl.descr || '', label: 'Descripción', ok: 'Guardar' });
      if (descr != null && descr !== (pl.descr || '')) patch({ descr }, 'No se pudo guardar la descripción.');
    } },
    mine && { icon: 'image', label: pl.art ? 'Cambiar carátula' : 'Subir carátula', run: pickCover },
    mine && pl.art > 0 && { icon: 'x', label: 'Quitar carátula', run: async () => { if (await send(`${base}/cover`, { method: 'DELETE' }, 'No se pudo quitar la carátula.')) render(); } },
    mine && { icon: 'user', label: pl.public === false ? 'Hacer pública' : 'Hacer privada',
      run: () => patch({ public: pl.public === false }, 'No se pudo cambiar la playlist.', pl.public === false ? 'Ahora las demás cuentas pueden encontrarla y guardarla.' : 'Ahora solo tú la ves.') },
    mine && pl.public !== false && { icon: 'list-plus', label: pl.collab ? 'Dejar de ser colaborativa' : 'Hacer colaborativa',
      run: () => patch({ collab: !pl.collab }, 'No se pudo cambiar la playlist.', pl.collab ? 'Ahora solo tú le cambias las canciones.' : 'Ahora las demás cuentas pueden agregarle, quitarle y ordenarle canciones.') },
    tracks.length > 0 && { icon: 'music', label: 'Agregar a otra playlist…', run: () => addAllTo(more, tracks, pl.name, pl.id) },
    (mine || sv.saved > 0) && { icon: 'library', label: 'Mover a carpeta…', run: () => menu(more, 'Mover a carpeta', [
      { icon: 'plus', label: 'Nueva carpeta', run: async () => { const n = await ask({ heading: 'Nueva carpeta', input: '', ok: 'Crear' }); if (n) toFolder(n); } },
      ...[...new Set((d?.playlists || []).map((p) => p.folder).filter(Boolean))].filter((f) => f !== pl.folder).map((f) => ({ icon: 'library', label: f, run: () => toFolder(f) })),
      pl.folder && { icon: 'x', label: `Sacar de «${pl.folder}»`, run: () => toFolder('') },
    ]) },
    mine && { icon: 'trash', label: 'Eliminar playlist', danger: true, run: async () => {
      if (!(await ask({ heading: `¿Eliminar «${pl.name}»?`, text: 'Las canciones siguen en la biblioteca.', ok: 'Eliminar', danger: true }))) return;
      if (await send(base, { method: 'DELETE' }, 'No se pudo eliminar la playlist.')) go('musica', 'biblioteca');
    } },
  ]);
  const save = !mine && saveButton('playlist', sv);
  const dl = downloadButton(tracks, pl);
  // Descargarla la guarda antes, como en Spotify: sin eso el celular la olvida al refrescar la biblioteca.
  const down = dl?.onclick;
  if (down && save) dl.onclick = async () => { if (!sv.saved && dl.getAttribute('aria-pressed') === 'false') await save.onclick(); return down(); };
  // Sin conexión la playlist se ve y suena, pero no se edita. Filtrada por género tampoco se reordena:
  // las posiciones a la vista no son las de la playlist.
  const { body, shown } = byGenre(d, tracks, (ts, filtered) => trackList(ts, {
      covers: true, sub: (t) => joinText(t.artist, t.album), onMove: offline.active || filtered || !canEdit ? undefined : move,
      extra: (t, i) => !offline.active && canEdit && [
        !filtered && i > 0 && { icon: 'up', label: 'Subir', run: () => move(i, i - 1) },
        !filtered && i < tracks.length - 1 && { icon: 'down', label: 'Bajar', run: () => move(i, i + 1) },
        { icon: 'x', label: 'Quitar de esta playlist', danger: true, run: async () => {
          if (await send(`${base}/tracks?path=${encodeURIComponent(t.path)}`, { method: 'DELETE' }, 'No se pudo quitar la canción.')) render();
        } },
      ],
    }));
  return page({
    label: pl.collab ? 'Playlist colaborativa' : 'Playlist', title: pl.name, art: playlistCover({ id: pl.id, art: pl.art, tracks: tracks.length, cover: tracks[0]?.albumPath }),
    tracks, actions: [save, dl, !offline.active && more],
    meta: [pl.owner, mine && pl.public === false && 'Privada', songs(tracks.length), total(tracks)], shown,
    body: frag(pl.descr && note(pl.descr),
      tracks.length ? body : canEdit ? emptyList() : empty('music', 'Aún no hay canciones aquí', `${pl.owner} todavía no le ha agregado canciones.`)),
  });
}

// Carpeta de playlists de Tu biblioteca.
async function folderView(name) {
  const d = await ensureLib();
  const pls = d.playlists.filter((p) => p.folder === name);
  if (!pls.length) return gone('Esta carpeta ya no está');
  document.title = `${name} · PaloBox`;
  return frag(heading(name, pls.length), el('ul', { className: 'list lib' }, pls.map((p) => el('li', {}, libRow(item.playlist(p))))));
}

// Un mix de Inicio: canciones escogidas por lo que oyes. No se guarda solo; «Agregar a otra playlist» lo deja fijo.
async function mixView(key) {
  const [list] = await Promise.all([mixes(), ensureLib().catch(() => {})]);
  const m = list?.find((x) => x.key === key);
  if (!m) return gone('Este mix ya no está');
  const keep = el('button', { className: 'icon-btn' }, icon('list-plus'));
  keep.setAttribute('aria-label', 'Guardar como playlist');
  keep.onclick = () => addAllTo(keep, m.tracks, mixName(key));
  return page({
    label: 'Mix', title: mixName(key), art: cover(m.tracks[0].albumPath), tracks: m.tracks, actions: [!offline.active && keep, downloadButton(m.tracks)],
    meta: ['Hecho para ti', songs(m.tracks.length), total(m.tracks)],
    body: trackList(m.tracks, { covers: true, sub: (t) => joinText(t.artist, t.album) }),
  });
}

// Resumen del año: cuánto oíste y qué fue lo que más.
async function summaryView() {
  const s = await getJSON('/api/music/summary');
  if (!s?.plays) return empty('activity', 'Aún no hay resumen', 'Cuando lleves un tiempo oyendo música este año, aquí verás tus canciones y artistas más escuchados.', linkBtn('Ir a Inicio', href('musica'), 'home'));
  return page({
    label: 'Resumen del año', title: `Tu ${s.year} en PaloBox`, art: cover(s.topTracks[0]?.albumPath ?? null), tracks: s.topTracks,
    meta: [plural(s.minutes, 'minuto', 'minutos'), plural(s.plays, 'reproducción', 'reproducciones'), plural(s.artists, 'artista', 'artistas')],
    body: frag(s.genres.length > 0 && note(`Lo que más sonó: ${s.genres.map(genreName).join(', ')}.`),
      heading('Tus canciones del año'), trackList(s.topTracks, { covers: true, sub: (t) => joinText(t.artist, t.album) }),
      heading('Tus artistas del año'), el('div', { className: 'cards' }, s.topArtists.map((a) => card(item.artist({ ...a, played: 0, saved: 0 }), plural(a.plays, 'reproducción', 'reproducciones'))))),
  });
}
