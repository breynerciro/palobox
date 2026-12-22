// Letra de la canción que suena, como en Spotify: una tarjeta del color de la carátula debajo del reproductor a
// pantalla completa (se llega deslizando hacia arriba) y, al expandirla, la letra a pantalla completa. Con letra
// sincronizada el verso que suena avanza solo y, en pantalla completa, tocar un verso salta a ese punto.
// El servidor la trae de LRCLIB la primera vez (internal/music/lyrics.go). Se pide solo con el reproductor a
// pantalla completa abierto, no por cada canción que suena.
import { $, el, clock } from './lib.js';
import { api } from './session.js';
import { seekTo } from './player.js';
import * as offline from './offline.js';

const card = $('#np-lyrics');
const full = $('#lyrics');
const got = new Map(); // ruta -> promesa de { sync, plain } (null si falló: se reintenta la próxima vez)
let track = null; // la pista cuya letra está pintada (o cargándose)
let sync = []; // [{ at, nodes: [en la tarjeta, en pantalla completa] }]
let active = -2;
let last = 0; // último segundo que avisó el reproductor

// «[01:23.45] verso» -> { at: 83.45, text }
const parse = (lrc) => lrc.split('\n').map((l) => l.match(/^\[(\d+):(\d+(?:\.\d+)?)\]\s*(.*)$/)).filter(Boolean).map((m) => ({ at: m[1] * 60 + +m[2], text: m[3] }));
const reduce = matchMedia('(prefers-reduced-motion: reduce)');

function fetchLyrics(t) {
  if (!got.has(t.path)) {
    got.set(t.path, api(`/api/music/lyrics?path=${encodeURIComponent(t.path)}`).then((r) => (r.ok ? r.json() : null)).catch(() => null)
      .then((d) => (d ? { sync: parse(d.synced || ''), plain: (d.plain || '').trim() } : (got.delete(t.path), null))));
  }
  return got.get(t.path);
}

// load pinta la letra de t en la tarjeta y en la pantalla completa; sin letra, la tarjeta no sale.
async function load(t) {
  track = t;
  sync = [];
  active = -2;
  $('#lyrics-title').textContent = t.title;
  $('#lyrics-sub').textContent = t.artist;
  const d = offline.active ? null : await fetchLyrics(t);
  if (track !== t) return; // ya cambió la canción: esa otra carga pinta la suya
  const has = !!(d && (d.sync.length || d.plain));
  card.hidden = !has;
  const boxes = [$('#np-lyrics-body'), $('#lyrics-body')];
  for (const b of boxes) b.classList.toggle('synced', !!d?.sync.length);
  if (!has) {
    $('#lyrics-body').replaceChildren(el('p', { className: 'lyr-note', textContent: offline.active ? 'La letra necesita conexión.' : 'No encontramos la letra de esta canción.' }));
    return;
  }
  if (d.sync.length) {
    sync = d.sync.map((l) => {
      const text = l.text || '♪';
      const tap = el('button', { textContent: text });
      tap.onclick = () => seekTo(l.at);
      return { at: l.at, nodes: [el('p', { textContent: text }), tap] };
    });
    boxes.forEach((b, i) => b.replaceChildren(...sync.map((l) => l.nodes[i])));
    mark(last, true);
  } else {
    const lines = d.plain.split('\n').map((s) => s || ' ');
    const note = () => el('p', { className: 'lyr-note', textContent: 'Esta letra no viene sincronizada con la canción.' });
    boxes[0].replaceChildren(...lines.slice(0, 8).map((s) => el('p', { textContent: s })));
    boxes[1].replaceChildren(...lines.map((s) => el('p', { textContent: s })), note());
  }
  for (const b of boxes) b.scrollTop = 0;
}

// Leer a mano la letra a pantalla completa pausa el seguimiento unos segundos: si no, cada verso devuelve al que suena.
let handsAt = 0;
for (const ev of ['touchstart', 'touchmove', 'wheel']) $('#lyrics-body').addEventListener(ev, () => (handsAt = Date.now()), { passive: true });
// mark apaga lo cantado hasta el segundo cur, resalta el verso que suena (.now) y lo deja a un tercio del alto de cada caja.
function mark(cur, now = false) {
  let i = -1;
  while (i + 1 < sync.length && sync[i + 1].at <= cur + 0.25) i++;
  if (i === active && !now) return;
  sync.forEach((l, k) => l.nodes.forEach((n) => { n.classList.toggle('sung', k <= i); n.classList.toggle('now', k === i); }));
  active = i;
  const behavior = now || reduce.matches ? 'auto' : 'smooth';
  [$('#np-lyrics-body'), $('#lyrics-body')].forEach((b, k) => {
    const n = sync[Math.max(0, i)]?.nodes[k];
    if (k && !now && Date.now() - handsAt < 4000) return; // la tarjeta pequeña (k = 0) no se desplaza a mano
    if (n && b.isConnected) b.scrollTo({ top: Math.max(0, n.offsetTop - b.offsetTop - b.clientHeight / 3), behavior });
  });
}

// lyricsTick: el reproductor avisa en qué canción y segundo va. Solo hace algo con la pantalla completa abierta.
export function lyricsTick(t, cur) {
  last = cur;
  $('#lyrics-cur').textContent = clock(cur);
  if (t) $('#lyrics-dur').textContent = clock(t.dur || 0);
  if (!t || !($('#np').open || full.open)) return;
  if (t.path !== track?.path) return void load(t);
  mark(cur);
}

export function openLyrics(t) {
  full.showModal();
  if (t.path !== track?.path) load(t);
  else mark(last, true);
}
// Al abrir el reproductor a pantalla completa se busca la letra de lo que suena (puede estar en pausa: sin avisos).
let current = () => null;
export const lyricsSource = (f) => (current = f);
new MutationObserver(() => {
  if (!$('#np').open) return;
  $('#np').scrollTop = 0; // abre siempre en el reproductor, no donde quedó la última vez
  const t = current();
  if (t && t.path !== track?.path) load(t);
  else if (t) requestAnimationFrame(() => mark(last, true)); // la tarjeta ya tiene tamaño: centrar el verso
}).observe($('#np'), { attributes: true, attributeFilter: ['open'] });

card.onclick = () => track && openLyrics(track);
$('#lyrics-close').onclick = () => full.close();
// El botón de reproducir de la letra es el mismo de la pantalla completa: se copia su ícono y su nombre.
$('#lyrics-play').onclick = () => $('#np-play').click();
const mirror = () => { $('#lyrics-play').innerHTML = $('#np-play').innerHTML; $('#lyrics-play').setAttribute('aria-label', $('#np-play').getAttribute('aria-label')); };
new MutationObserver(mirror).observe($('#np-play'), { attributes: true, childList: true, subtree: true });
mirror();
