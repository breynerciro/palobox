// Letra de la canción que suena: un panel sobre el reproductor. El servidor la trae de LRCLIB la primera vez
// (internal/music/lyrics.go). Si viene sincronizada, el verso que va sonando se resalta y queda a la vista.
import { $, el } from './lib.js';
import { api } from './session.js';

let shown = ''; // ruta de la canción cuya letra está (o se está) pintando
let lines = []; // [{ at, node }], solo si la letra es sincronizada
let active = -1;

// «[01:23.45] verso» -> { at: 83.45, text }
const parse = (lrc) => lrc.split('\n').map((l) => l.match(/^\[(\d+):(\d+(?:\.\d+)?)\]\s*(.*)$/)).filter(Boolean).map((m) => ({ at: m[1] * 60 + +m[2], text: m[3] }));
const say = (text) => el('p', { className: 'muted', textContent: text });

async function load(t) {
  shown = t.path;
  lines = [];
  active = -1;
  const body = $('#lyrics-body');
  $('#lyrics-title').textContent = t.title;
  body.className = '';
  body.replaceChildren(say('Buscando la letra…'));
  const r = await api(`/api/music/lyrics?path=${encodeURIComponent(t.path)}`).catch(() => null);
  const got = r?.ok ? await r.json().catch(() => null) : null;
  if (shown !== t.path) return; // ya cambió la canción: esa otra carga pinta la suya
  if (!got) return body.replaceChildren(say('No se pudo traer la letra. Revisa la conexión e intenta de nuevo.'));
  const sync = parse(got.synced || '');
  if (sync.length) {
    lines = sync.map((l) => ({ at: l.at, node: el('p', { textContent: l.text || '♪' }) }));
    body.className = 'synced';
    body.replaceChildren(...lines.map((l) => l.node));
  } else if (got.plain) {
    body.replaceChildren(...got.plain.split('\n').map((s) => el('p', { textContent: s || ' ' })), say('Esta letra no viene sincronizada con la canción.'));
  } else body.replaceChildren(say('No encontramos la letra de esta canción.'));
  body.scrollTop = 0;
}

export function openLyrics(t) {
  $('#lyrics').showModal();
  load(t);
}
$('#lyrics-close').onclick = () => $('#lyrics').close();
$('#lyrics').onclick = (e) => e.target === e.currentTarget && e.currentTarget.close(); // clic en el telón

// lyricsTick: el reproductor avisa qué canción suena y en qué segundo va. Con el panel abierto, cambia de letra
// cuando cambia la canción y resalta el verso que toca.
export function lyricsTick(t, cur) {
  if (!$('#lyrics').open || !t) return;
  if (t.path !== shown) return void load(t);
  let i = -1;
  while (i + 1 < lines.length && lines[i + 1].at <= cur + 0.2) i++;
  if (i === active) return;
  lines[active]?.node.classList.remove('on');
  active = i;
  const n = lines[i]?.node;
  if (!n) return;
  n.classList.add('on');
  n.scrollIntoView({ block: 'center', behavior: matchMedia('(prefers-reduced-motion: reduce)').matches ? 'auto' : 'smooth' });
}
