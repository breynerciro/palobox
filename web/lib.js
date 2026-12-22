// Utilidades de interfaz sin estado de la app: nodos, formato de textos, avisos y diálogos.

// Migración única de las preferencias del nombre anterior (ciro.*). lib.js es el primer módulo que corre.
// shortcut: se puede borrar cuando ningún navegador tenga claves ciro.* guardadas.
try {
  for (const k of Object.keys(localStorage)) {
    if (!k.startsWith('ciro.')) continue;
    const nk = 'palobox.' + k.slice(5);
    if (localStorage.getItem(nk) === null) localStorage.setItem(nk, localStorage.getItem(k));
    localStorage.removeItem(k);
  }
} catch {}

export const $ = (s) => document.querySelector(s);
export const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

// el('div', {className: 'x'}, hijo1, hijo2...): crea nodos sin innerHTML (los nombres vienen del usuario).
export function el(tag, props = {}, ...kids) {
  const n = Object.assign(document.createElement(tag), props);
  n.append(...kids.flat().filter((k) => k != null && k !== false));
  return n;
}
export function icon(name, cls) {
  const s = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
  s.setAttribute('aria-hidden', 'true');
  if (cls) s.setAttribute('class', cls);
  const u = document.createElementNS('http://www.w3.org/2000/svg', 'use');
  u.setAttribute('href', '#i-' + name);
  s.append(u);
  return s;
}
// eq: los tres palos del logo, para la fila que suena (style.css los mueve con .playing y los deja quietos con .paused).
export function eq() {
  const e = el('span', { className: 'eq' }, el('i'), el('i'), el('i'));
  e.setAttribute('aria-hidden', 'true');
  return e;
}
export const setIcon = (btn, name) => btn.querySelector('use').setAttribute('href', '#i-' + name);

// Registro de reproducción: los últimos pasos del reproductor, en memoria. Cuando algo falla (report) se mandan al
// servidor, que los deja en su log: así un corte en el celular de otra persona deja evidencia.
const steps = [];
let reported = 0;
export function note(what, data) {
  steps.push([Date.now(), what, data]);
  if (steps.length > 200) steps.shift();
}
export function report(why) {
  note('report', why);
  if (Date.now() - reported < 60000) return; // un fallo en bucle no inunda el servidor
  reported = Date.now();
  fetch('/api/diag', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ why, steps: steps.slice(-80) }) }).catch(() => {});
}
export const json = (method, body) => ({ method, headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });

export function size(n) {
  for (const u of ['B', 'KB', 'MB', 'GB', 'TB']) {
    if (n < 1024 || u === 'TB') return `${n < 10 && u !== 'B' ? n.toFixed(1).replace('.', ',') : Math.round(n)} ${u}`;
    n /= 1024;
  }
}
export const fmtDate = (ms) => new Date(ms).toLocaleDateString('es-CO', { day: 'numeric', month: 'short', year: 'numeric' });
const number = new Intl.NumberFormat('es-CO'); // una sola vez: toLocaleString arma uno por llamada, y hay listas de cientos
export const plural = (n, one, many) => `${number.format(n)} ${n === 1 ? one : many}`;
// clock: 3:07 para una pista; fmtLong: «1 h 12 min» para un álbum entero.
export const clock = (s) => (isFinite(s) ? `${Math.floor(s / 60)}:${String(Math.floor(s % 60)).padStart(2, '0')}` : '0:00');
export const fmtLong = (s) => (s >= 3600 ? `${Math.floor(s / 3600)} h ${Math.floor((s % 3600) / 60)} min` : `${Math.max(1, Math.round(s / 60))} min`);
export const joinText = (...parts) => parts.filter(Boolean).join(' · ');

// Imagen con aparición suave; si no carga, se queda el ícono de respaldo que hay debajo. La que llega enseguida ya
// estaba en caché: sale sin fundido, para que volver a una vista ya vista no se sienta como recargarla.
export function lazyImg(src, alt = '') {
  const img = el('img', { src, alt, loading: 'lazy', decoding: 'async', referrerPolicy: 'no-referrer' });
  const born = performance.now();
  img.onload = () => {
    if (performance.now() - born < 60) img.style.transition = 'none'; // shortcut: umbral a ojo, se ajusta en el teléfono real
    img.classList.add('ok');
  };
  img.onerror = () => img.remove();
  return img;
}

// Avisos (éxito y errores)

let toastTimer;
// action: { label, run } muestra un botón en el aviso (p. ej. «Actualizar»).
export function toast(text, { kind = '', sticky = false, action = null } = {}) {
  clearTimeout(toastTimer);
  const t = $('#toast');
  t.hidden = false;
  t.className = kind;
  setIcon(t.querySelector('.toast-icon'), kind === 'ok' ? 'check' : kind === 'warn' ? 'alert' : 'info');
  $('#toast-text').textContent = text;
  const act = $('#toast-act');
  act.hidden = !action;
  act.textContent = action?.label ?? '';
  act.onclick = action?.run ?? null;
  if (!sticky) toastTimer = setTimeout(hideToast, kind === 'ok' && !action ? 3000 : 5000); // un error o un botón piden más tiempo
}
// hideToast: sale con la transición de .out y solo entonces se esconde; un aviso nuevo en el camino la cancela.
function hideToast() {
  clearTimeout(toastTimer);
  $('#toast').classList.add('out');
  toastTimer = setTimeout(() => ($('#toast').hidden = true), 160);
}
$('#toast-close').onclick = hideToast;

// Diálogo de confirmación o nombre (reemplaza confirm/prompt del navegador)

// input: valor inicial del campo (null = sin campo); label y type para pedir algo distinto de un nombre (p. ej. una contraseña).
// act: lo que hace el botón principal dentro del propio toque (copiar o compartir exigen el gesto del usuario); con él
// el campo es de solo lectura, para mostrar algo que se va a copiar.
export function ask({ heading, text = '', input = null, ok = 'Aceptar', danger = false, cancel = 'Cancelar', label = 'Nombre', type = 'text', act = null }) {
  const d = $('#ask');
  $('#ask-title').textContent = heading;
  $('#ask-text').textContent = text;
  $('#ask-text').hidden = !text;
  const inp = $('#ask-input');
  inp.hidden = input == null;
  inp.value = input ?? '';
  inp.placeholder = input != null ? label : '';
  inp.type = type;
  inp.autocomplete = type === 'password' ? 'new-password' : 'off';
  inp.readOnly = !!act;
  $('#ask-ok').onclick = act ? () => act(inp.value) : null;
  $('#ask-label').textContent = label;
  $('#ask-cancel').textContent = cancel;
  $('#ask-ok').textContent = ok;
  $('#ask-ok').className = `btn ${danger ? 'danger' : 'primary'}`;
  d.returnValue = '';
  d.showModal();
  if (input != null) inp.focus();
  return new Promise((resolve) => {
    d.onclose = () => {
      if (d.returnValue !== 'ok') return resolve(null);
      resolve(input != null ? inp.value.trim() : true);
    };
  });
}
// Enter en el campo acepta: el envío implícito del formulario usaría su primer botón, que es Cancelar.
$('#ask-input').onkeydown = (e) => {
  if (e.key === 'Enter' && !e.isComposing) { e.preventDefault(); $('#ask-ok').click(); }
};

// Menú de acciones anclado a un botón. Es un <dialog> modal: Escape lo cierra y el foco vuelve al botón.
export function menu(anchor, label, items) {
  const d = $('#menu');
  if (d.open) d.close();
  d.setAttribute('aria-label', label);
  $('#menu-list').replaceChildren(...items.filter(Boolean).map((it) => {
    const b = el('button', { className: `menu-item${it.danger ? ' danger' : ''}` }, icon(it.icon), it.label);
    b.setAttribute('role', 'menuitem');
    b.onclick = () => { d.close(); it.run(); };
    const li = el('li', {}, b);
    li.setAttribute('role', 'none');
    return li;
  }));
  d.showModal();
  // En escritorio se abre junto al botón; en celular es una hoja inferior (style.css).
  const wide = matchMedia('(min-width: 900px)').matches;
  const r = anchor.getBoundingClientRect();
  d.style.left = wide ? `${Math.max(8, Math.min(r.right - d.offsetWidth, innerWidth - d.offsetWidth - 8))}px` : '';
  d.style.top = wide ? `${Math.max(8, Math.min(r.bottom + 4, innerHeight - d.offsetHeight - 8))}px` : '';
}
$('#menu').onclick = (e) => e.target === e.currentTarget && e.currentTarget.close(); // clic en el telón
$('#menu').onkeydown = (e) => {
  if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return;
  e.preventDefault();
  const items = [...e.currentTarget.querySelectorAll('.menu-item')];
  items.at((items.indexOf(document.activeElement) + (e.key === 'ArrowDown' ? 1 : -1) + items.length) % items.length).focus();
};

export function empty(iconName, heading, text, action) {
  return el('div', { className: 'empty' },
    el('span', { className: 'type', style: '--tc: var(--accent)' }, icon(iconName)),
    el('h2', { textContent: heading }),
    typeof text === 'string' ? el('p', { className: 'muted', textContent: text }) : text,
    action);
}

// device resume el navegador y el sistema a partir del User-Agent: «Chrome en Android».
export function deviceName(ua) {
  if (!ua) return 'Dispositivo sin registrar'; // sesiones abiertas antes de que se guardara el navegador
  const os = [[/iPhone/, 'iPhone'], [/iPad/, 'iPad'], [/Android/, 'Android'], [/Windows/, 'Windows'], [/Mac OS X/, 'Mac'], [/CrOS/, 'ChromeOS'], [/Linux/, 'Linux']].find(([re]) => re.test(ua))?.[1];
  const br = [[/PaloBoxApp\//, 'PaloBox'], [/Edg\//, 'Edge'], [/OPR\//, 'Opera'], [/Firefox\/|FxiOS/, 'Firefox'], [/Chrome\/|CriOS/, 'Chrome'], [/Safari\//, 'Safari'], [/curl|Go-http|python/i, 'Script']].find(([re]) => re.test(ua))?.[1];
  return os ? `${br ?? 'Navegador'} en ${os}` : br ?? 'Dispositivo desconocido';
}

// dominant: el color con más presencia entre los píxeles (RGBA) de una carátula, no el promedio: rojo y azul daban
// un morado gris. Cada píxel vota por su tono (12 franjas de 30°) con su croma, así negros, blancos y grises casi
// no cuentan; gana la franja más votada junto con sus vecinas. Luz fija (30 %) para que el texto blanco se lea encima.
const hue = (r, g, b, max, d) => (max === r ? ((g - b) / d + 6) % 6 : max === g ? (b - r) / d + 2 : (r - g) / d + 4); // de 0 a 6
export function dominant(px) {
  const bins = Array.from({ length: 12 }, () => [0, 0, 0, 0]); // peso y suma de r, g, b
  for (let i = 0; i < px.length; i += 4) {
    const [r, g, b] = [px[i] / 255, px[i + 1] / 255, px[i + 2] / 255];
    const max = Math.max(r, g, b);
    const d = max - Math.min(r, g, b);
    if (d < .08 || max < .12) continue;
    const h = hue(r, g, b, max, d);
    const bin = bins[Math.floor(h * 2) % 12];
    [d, r * d, g * d, b * d].forEach((v, k) => { bin[k] += v; });
  }
  // La franja se suma con sus dos vecinas: un rojo repartido a los dos lados de un borde no pierde contra otro color.
  const near = bins.map((_, i) => [0, 1, 2, 3].map((k) => bins[(i + 11) % 12][k] + bins[i][k] + bins[(i + 1) % 12][k]));
  const [w, r, g, b] = near.reduce((best, n) => (n[0] > best[0] ? n : best));
  if (w < px.length / 4 * .02) return 'hsl(0 0% 30%)'; // carátula en blanco y negro: gris, no un tono inventado
  const max = Math.max(r, g, b);
  const d = max - Math.min(r, g, b);
  const h = hue(r, g, b, max, d);
  const l = (max + Math.min(r, g, b)) / 2 / w;
  const s = d / w / (1 - Math.abs(2 * l - 1) || 1);
  return `hsl(${Math.round(h * 60) % 360} ${Math.round(Math.min(70, s * 130))}% 30%)`;
}

// coverColor: el color dominante de una carátula ya cargada; null si el canvas falla.
export function coverColor(img) {
  try {
    const c = el('canvas', { width: 8, height: 8 }).getContext('2d');
    c.drawImage(img, 0, 0, 8, 8);
    return dominant(c.getImageData(0, 0, 8, 8).data);
  } catch { return null; }
}

// sheetDrag: en celular, una hoja inferior se arrastra con el dedo desde cualquier parte, no solo desde el encabezado.
// Hacia abajo se encoge o se cierra; con grow, hacia arriba pasa de media pantalla a completa (clase .full).
// La lista de adentro solo se desplaza con la hoja completa (o sin grow), y estando arriba el arrastre hacia abajo
// vuelve a ser de la hoja. Son eventos touch y no pointer: Safari no deja repartir el gesto con touch-action.
export function sheetDrag(d, scroller, { grow = false } = {}) {
  const phone = matchMedia('(max-width: 899px)');
  const reduce = matchMedia('(prefers-reduced-motion: reduce)');
  let g = null; // { y, t, h, top, on }
  d.addEventListener('touchstart', (e) => {
    g = phone.matches && e.touches.length === 1 && !e.target.closest('.grip, input')
      ? { y: e.touches[0].clientY, t: e.timeStamp, h: d.offsetHeight, top: scroller.scrollTop <= 0 || !scroller.contains(e.target), on: false } : null;
  }, { passive: true });
  d.addEventListener('touchmove', (e) => {
    if (!g) return;
    const dy = e.touches[0].clientY - g.y;
    const half = grow && !d.classList.contains('full');
    // Se decide en el primer movimiento: después el navegador ya empezó a desplazar y no suelta el gesto.
    if (!g.on && !(half || (dy > 0 && g.top))) return (g = null);
    g.on = true;
    if (e.cancelable) e.preventDefault();
    d.style.transition = 'none';
    d.style.height = half && dy < 0 ? `${Math.min(innerHeight, g.h - dy)}px` : '';
    d.style.transform = `translateY(${Math.max(0, dy)}px)`;
  }, { passive: false });
  const end = async (e) => {
    if (!g?.on) return (g = null);
    const { y, t, h } = g;
    g = null;
    const dy = e.changedTouches[0].clientY - y;
    if (Math.abs(dy) > 10 && e.cancelable) e.preventDefault(); // el botón donde empezó el gesto no se activa
    const ok = e.type === 'touchend';
    const flick = Math.abs(dy) > 30 && Math.abs(dy) / (e.timeStamp - t) > 0.5;
    const ms = reduce.matches ? 0 : 200;
    d.style.transition = `transform ${ms}ms var(--ease), height ${ms}ms var(--ease)`;
    if (ok && grow && dy < 0 && (flick || -dy > 60)) d.classList.add('full');
    else if (ok && dy > 0 && (flick || dy > h / 4)) {
      if (d.classList.contains('full') && dy < h / 2) d.classList.remove('full'); // de completa a media
      else {
        d.style.transform = 'translateY(100%)';
        await sleep(ms);
        d.close();
      }
    }
    d.style.transform = d.style.height = '';
    setTimeout(() => (d.style.transition = ''), ms); // vuelve a mandar la hoja de estilos: su transición de salida
  };
  d.addEventListener('touchend', end);
  d.addEventListener('touchcancel', end);
}
sheetDrag($('#menu'), $('#menu'));

// closeSheet: en celular el reproductor, la cola y dispositivos bajan antes de cerrarse, igual que al arrastrarlos
// (su flecha, su X, el telón y Escape cerraban en seco). En escritorio y televisor cierra de una, sin esperar.
// Va por JS y no con overlay allow-discrete: Safari no lo soporta.
export async function closeSheet(d) {
  if (!d.open || d.classList.contains('closing')) return;
  if (matchMedia('(max-width: 899px)').matches && !matchMedia('(prefers-reduced-motion: reduce)').matches) {
    d.classList.add('closing'); // funde el telón (style.css)
    d.style.transition = 'transform 180ms var(--ease)';
    d.style.transform = 'translateY(100%)';
    await sleep(180);
    d.classList.remove('closing');
  }
  d.close();
  d.style.transform = d.style.transition = '';
}
const SHEETS = '#np, #queue, #jam';
for (const d of document.querySelectorAll(SHEETS)) d.addEventListener('cancel', (e) => { e.preventDefault(); closeSheet(d); }); // Escape

// «Atrás» cierra lo que está encima: la tecla o el gesto de atrás (Android, el borde en el iPhone, el televisor)
// retrocede en el historial. Por eso cada diálogo que se abre deja una entrada (con cuántos hay abiertos): atrás lo
// cierra en vez de mover la página de abajo. Con toggle y no beforetoggle: llega después de que un menú ya navegó,
// y no deshace esa navegación. Donde el navegador no manda toggle en los diálogos, todo queda como antes.
const modals = () => [...document.querySelectorAll('dialog:modal')];
const depth = () => history.state?.dialog ?? 0;
if (depth()) history.go(-depth()); // recargada con diálogos abiertos: sus entradas sobreviven y ellos no; se sale de ellas (misma página debajo, no repinta)
let backing = false; // hay un retroceso en camino: dos diálogos cerrados en el mismo turno no retroceden dos veces cada uno
document.addEventListener('toggle', (e) => {
  if (!(e.target instanceof HTMLDialogElement)) return;
  const n = modals().length;
  // Un menú que abre otro diálogo deja libre su entrada: se reutiliza, y atrás no da un paso en falso.
  if (e.newState === 'open') history[depth() < n ? 'pushState' : 'replaceState']({ ...history.state, dialog: n }, '');
  // Se cerró con su botón: su entrada sobra. Un turno después: si al cerrarse navega (un nombre y luego ir a la
  // playlist), la entrada actual ya es la nueva y no se retrocede sobre ella.
  else setTimeout(() => {
    const extra = depth() - modals().length;
    if (extra <= 0 || backing) return;
    backing = true;
    history.go(-extra);
  });
}, true);
addEventListener('hashchange', () => (backing = false)); // una navegación cancela el retroceso y su popstate no llega
addEventListener('popstate', () => {
  backing = false;
  const open = modals();
  if (open.length < depth()) return history.back(); // entrada de un diálogo que ya no está (cerró y navegó)
  for (const d of open.slice(depth())) d.matches(SHEETS) ? closeSheet(d) : d.close();
});
