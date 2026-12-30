// Prueba punta a punta contra una instancia de prueba de PaloBox (la levanta ../e2e.sh), con Chromium sin
// ventana por su protocolo de depuración: sin dependencias. Uso: E2E_PASS=… node webtest/e2e.mjs URL usuario
// El usuario debe ser el administrador de esa instancia. Sale con código 1 si algo falla.
// E2E_CDP=http://127.0.0.1:PUERTO corre lo mismo en un Chrome ya abierto (el del celular, por adb forward): usa la
// pestaña que ya tenga abierta esta dirección y la cierra al terminar. E2E_SHOTS=carpeta guarda capturas de los pasos que las piden.
// E2E_SIZE=390,844 corre en el navegador de aquí con tamaño de celular.
// E2E_SIN_GEMINI=1 salta los pasos que gastan cupo de Gemini (la playlist por descripción y su borrado) y no exige la IA.
// «Buscar para descargar» se salta si la instancia no tiene el servicio de descargas (la copia de e2e.sh no lo tiene).
// Con él, E2E_DESCARGA=1 además pulsa «Descargar» en una canción y espera a verla en la biblioteca: es una descarga
// real a la biblioteca de esa instancia, así que nunca contra la de verdad.
import { spawn } from 'node:child_process';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

const [base, user] = process.argv.slice(2);
const pass = process.env.E2E_PASS;
const profile = mkdtempSync(join(tmpdir(), 'palobox-e2e-'));
const cdp = process.env.E2E_CDP;
const chrome = cdp ? null : spawn(process.env.CHROMIUM || 'chromium', ['--headless=new', '--remote-debugging-port=9334', `--user-data-dir=${profile}`, '--no-first-run', `--window-size=${process.env.E2E_SIZE || '1280,900'}`, 'about:blank'], { stdio: 'ignore' });
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
let ws, tab;
for (let i = 0; cdp && i < 60 && !ws; i++) { // la pestaña ya la abrió e2e.sh con un intent: Chrome de Android no deja crearla por aquí
  await sleep(250);
  tab = (await fetch(`${cdp}/json`).then((r) => r.json()).catch(() => [])).find((x) => x.type === 'page' && x.url.startsWith(base));
  if (tab) ws = new WebSocket(tab.webSocketDebuggerUrl);
}
if (cdp && !ws) { console.log('e2e: el Chrome del celular no abrió la copia de prueba'); process.exit(1); }
for (let i = 0; !cdp && i < 60 && !ws; i++) {
  await sleep(250);
  const tabs = await fetch('http://127.0.0.1:9334/json').then((r) => r.json()).catch(() => null);
  const t = tabs?.find((x) => x.type === 'page');
  if (t) ws = new WebSocket(t.webSocketDebuggerUrl);
}
await new Promise((r) => (ws.onopen = r));
let id = 0;
const wait = new Map(), errors = [];
ws.onmessage = (m) => {
  const d = JSON.parse(m.data);
  if (d.id) wait.get(d.id)?.(d);
  if (d.method === 'Runtime.exceptionThrown') errors.push(d.params.exceptionDetails.exception?.description || d.params.exceptionDetails.text);
  if (d.method === 'Runtime.consoleAPICalled' && d.params.type === 'error') errors.push(d.params.args.map((a) => a.value ?? a.description).join(' '));
};
const send = (method, params = {}) => new Promise((r) => { wait.set(++id, r); ws.send(JSON.stringify({ id, method, params })); });
// js corre código en la página (con la sesión del usuario) y devuelve su resultado.
const js = async (body, arg) => {
  const r = await send('Runtime.evaluate', { expression: `(async (arg) => { ${body} })(${JSON.stringify(arg ?? null)})`, awaitPromise: true, returnByValue: true });
  if (r.result.exceptionDetails) throw new Error(r.result.exceptionDetails.exception?.description || 'error en la página');
  return r.result.result.value;
};
const until = async (cond, what, ms = 30000) => {
  for (const t0 = Date.now(); Date.now() - t0 < ms; await sleep(200)) if (await js(`return !!(${cond})`)) return;
  throw new Error('no llegó: ' + what);
};
// api hace una petición desde la página: mismo origen, misma sesión que usaría la interfaz.
const api = (path, method = 'GET', body) => js(`
  const r = await fetch(arg.path, { method: arg.method, headers: arg.body ? { 'Content-Type': 'application/json' } : {}, body: arg.body && JSON.stringify(arg.body) });
  const text = await r.text();
  let data = null; try { data = JSON.parse(text); } catch {}
  return { status: r.status, data, text: text.slice(0, 200), type: r.headers.get('content-type'), bytes: text.length };`, { path, method, body });

const shot = async (name) => {
  if (!process.env.E2E_SHOTS) return;
  const r = await send('Page.captureScreenshot', { format: 'jpeg', quality: 60 });
  writeFileSync(join(process.env.E2E_SHOTS, name + '.jpg'), Buffer.from(r.result.data, 'base64'));
};
const click = (sel) => js(`const n = document.querySelector(arg); if (!n) throw new Error('no está ' + arg); n.click();`, sel);
// answer acepta el diálogo de confirmación; con texto, lo escribe antes en su campo.
const answer = async (text) => {
  await until(`document.querySelector('#ask').open`, 'el diálogo');
  if (text != null) await js(`document.querySelector('#ask-input').value = arg`, text);
  await click('#ask-ok');
  await until(`!document.querySelector('#ask').open`, 'que cierre el diálogo');
};
// out pide desde fuera del navegador: otra persona, con su propia sesión (cookie) o sin ninguna.
const out = async (path, method = 'GET', body, cookie) => {
  const r = await fetch(new URL(path, base), { method, headers: { ...(body ? { 'Content-Type': 'application/json' } : {}), ...(cookie ? { Cookie: cookie } : {}) }, body: body && JSON.stringify(body) });
  const text = await r.text();
  let data = null; try { data = JSON.parse(text); } catch {}
  return { status: r.status, data, text: text.slice(0, 200), cookie: r.headers.getSetCookie().map((c) => c.split(';')[0]).join('; ') };
};

let failed = 0;
async function step(name, fn) {
  const t0 = Date.now();
  try {
    const note = await fn();
    console.log(`  ok    ${name}${note ? ' — ' + note : ''} (${((Date.now() - t0) / 1000).toFixed(1)} s)`);
  } catch (e) {
    failed++;
    console.log(`  FALLA ${name}: ${e.message}`);
  }
}
const must = (cond, msg) => { if (!cond) throw new Error(msg); };
const q = (s) => `document.querySelector(${JSON.stringify(s)})`;
const noGemini = process.env.E2E_SIN_GEMINI === '1';

let genres, seed, playlistId, ai;
try {
  await send('Runtime.enable');
  await send('Page.enable');
  await send('Page.navigate', { url: base });

  await step('entrar con el usuario de prueba', async () => {
    await until(`${q('#login')} && !${q('#login')}.hidden`, 'pantalla de entrada');
    await js(`document.querySelector('#u').value = arg.user; document.querySelector('#p').value = arg.pass; document.querySelector('#login-btn').click();`, { user, pass });
    await until(`!${q('#app')}.hidden`, 'la app');
    const me = await api('/api/me');
    must(me.data?.name === user && me.data.admin && (me.data.ai || noGemini), `/api/me: ${me.text}`);
    ai = me.data.ai;
  });

  await step('inicio y catálogo de música', async () => {
    const lib = await api('/api/music');
    must(lib.status === 200, `/api/music ${lib.status}`);
    const s = await api('/api/music/search?q=merengue');
    must(s.status === 200 && s.data.tracks, `buscar ${s.status}`);
    return `biblioteca ${Math.round(lib.bytes / 1024)} KB`;
  });

  await step('Inicio: las filas que llegan después no rearman las que ya estaban', async () => {
    // Rearmarlas reinicia la aparición de cada carátula: se ve como un parpadeo de toda la pantalla.
    // Las sugerencias se demoran a propósito y se entra a Inicio de nuevo: así las primeras filas se ven solas.
    await js(`const real = window.fetch; window.fetch = (u, o) => (String(u).includes('/api/music/radio') ? new Promise((r) => setTimeout(r, 2000)).then(() => real(u, o)) : real(u, o)); location.hash = '#/musica/buscar';`);
    await sleep(500);
    await js(`location.hash = '#/musica'`);
    await until(`document.querySelector('#view .card') && ![...document.querySelectorAll('#view h2')].some((h) => h.textContent.includes('Descubre'))`, 'las primeras filas');
    const n = await js(`const cs = document.querySelectorAll('#view .card'); for (const c of cs) c.dataset.first = '1'; return cs.length;`);
    await until(`[...document.querySelectorAll('#view h2')].some((h) => h.textContent.includes('Descubre'))`, 'la fila «Descubre en tu biblioteca»');
    const r = await js(`return { kept: document.querySelectorAll('#view .card[data-first]').length, total: document.querySelectorAll('#view .card').length }`);
    must(r.kept === n, `de ${n} tarjetas iniciales quedaron ${r.kept}: se rearmaron`);
    must(r.total > n, 'no entraron filas nuevas');
    return `${n} tarjetas intactas, ${r.total - n} nuevas`;
  });

  await step('géneros por artista', async () => {
    const g = await api('/api/admin/genres');
    must(g.status === 200 && g.data.genres.length > 20, `géneros ${g.status}`);
    genres = Object.fromEntries(g.data.artists.map((a) => [a.name, a.genre]));
    const none = g.data.artists.filter((a) => !a.genre).length;
    return `${g.data.artists.length} artistas, ${none} sin género`;
  });

  await step('sugerencias: parecidas a la semilla y repartidas', async () => {
    // Semilla: el artista de merengue con más canciones de la biblioteca.
    const artist = Object.keys(genres).filter((a) => genres[a] === 'tropical/merengue')[0];
    must(artist, 'no hay artistas de merengue');
    const a = await api('/api/music/artist?path=' + encodeURIComponent(artist));
    seed = a.data.tracks[0];
    const r = await api('/api/music/radio?path=' + encodeURIComponent(seed.path));
    must(r.status === 200 && r.data.length === 40, `radio ${r.status}, ${r.data?.length} pistas`);
    const per = {};
    for (const t of r.data) {
      // Tropical o su familia afín (popular); un artista sin clasificar solo entra si la gente lo junta con la semilla.
      const family = (genres[t.artistPath] || '').split('/')[0];
      must(['tropical', 'popular', ''].includes(family), `sugirió ${t.artistPath} (${genres[t.artistPath]}) después de un merengue`);
      must((per[t.artistPath] = (per[t.artistPath] || 0) + 1) <= 2, `tres de ${t.artistPath}`);
    }
    const merengues = r.data.slice(0, 20).filter((t) => genres[t.artistPath] === 'tropical/merengue').length;
    must(merengues >= 10, `solo ${merengues} merengues entre las primeras 20`);
    must(!r.data.some((t) => t.path === seed.path), 'repitió la semilla');
    return `tras «${seed.title}» (${artist}): ${merengues} merengues entre las primeras 20, ${Object.keys(per).length} artistas en 40`;
  });

  await step('el audio de una canción se entrega', async () => {
    const r = await js(`const r = await fetch('/api/music/offline?path=' + encodeURIComponent(arg)); const b = await r.arrayBuffer(); return { status: r.status, bytes: b.byteLength };`, seed.path);
    must(r.status === 200 && r.bytes > 100000, `audio ${r.status}, ${r.bytes} bytes`);
    return `${(r.bytes / 1e6).toFixed(1)} MB`;
  });

  await step('registrar una escucha y un salto', async () => {
    must((await api('/api/music/plays', 'POST', { path: seed.path })).status === 200, 'escucha');
    must((await api('/api/music/skips', 'POST', { path: seed.path, auto: true })).status === 200, 'salto');
    must((await api('/api/music/skips', 'POST', { path: 'no/existe.mp3', auto: true })).status === 404, 'aceptó un salto de una pista que no existe');
  });

  await step('etiquetas de género: filtran la playlist y vuelven a mostrarla entera', async () => {
    const salsero = Object.keys(genres).find((x) => genres[x] === 'tropical/salsa');
    must(salsero, 'no hay artistas de salsa');
    const salsa = (await api('/api/music/artist?path=' + encodeURIComponent(salsero))).data.tracks[0];
    for (const t of [seed, salsa]) must((await api('/api/music/likes?path=' + encodeURIComponent(t.path), 'PUT')).status === 200, 'me gusta');
    await js(`location.hash = '#/musica/gustan'`);
    await until(`document.querySelectorAll('#view .toolbar .chip').length === 2`, 'las dos etiquetas (Merengue y Salsa)');
    const rows = `document.querySelectorAll('#view .tracks [data-track]').length`;
    must(await js(`return ${rows}`) === 2, 'sin filtro debían verse las dos canciones');
    const label = await js(`const c = [...document.querySelectorAll('#view .toolbar .chip')].find((c) => c.textContent === 'Salsa'); c?.click(); return c?.textContent;`);
    must(label === 'Salsa', 'no salió la etiqueta Salsa');
    const only = await js(`return [...document.querySelectorAll('#view .tracks [data-track]')].map((r) => r.dataset.track)`);
    must(only.length === 1 && only[0] === salsa.path, `con Salsa quedó: ${only}`);
    await js(`document.querySelector('#view .chip[aria-pressed=true]').click()`);
    must(await js(`return ${rows}`) === 2, 'al soltar la etiqueta no volvieron todas');
    for (const t of [seed, salsa]) await api('/api/music/likes?path=' + encodeURIComponent(t.path), 'DELETE');
    return 'Merengue y Salsa';
  });

  await step('playlist por descripción sin IA (solo palabras) no gasta cupo', async () => {
    if (!ai) return 'se salta: la instancia no tiene llave de Gemini (sin ella la sección no existe)';
    const before = await api('/api/music/playlists/ai', 'POST', { prompt: 'x' });
    must(before.status === 400, `pedido de una letra: ${before.status}`);
    const artist = seed.artistPath;
    const r = await api('/api/music/playlists/ai', 'POST', { prompt: `canciones de ${artist}` });
    must(r.status === 200 && r.data.tracks.length > 0, `${r.status} ${r.text}`);
    must(r.data.tracks.every((t) => t.artistPath === artist), 'trajo canciones de otro artista');
    return `${r.data.tracks.length} canciones, quedan ${r.data.left} de hoy`;
  });

  await step('playlist por descripción desde la interfaz (con Gemini)', async () => {
    if (noGemini) return 'se salta: E2E_SIN_GEMINI';
    await js(`location.hash = '#/musica'`);
    await until(q('#side-new'), 'botón de crear');
    await sleep(800);
    await js(`${q('#side-new')}.click()`);
    await until(`${q('#menu')}.open`, 'menú de crear');
    const items = await js(`return [...document.querySelectorAll('#menu-list button')].map((b) => b.textContent)`);
    must(items.length === 2, `opciones del menú: ${items}`);
    await js(`[...document.querySelectorAll('#menu-list button')].find((b) => b.textContent.includes('Describe')).click()`);
    await until(`${q('#ask')}.open`, 'diálogo de descripción');
    await js(`${q('#ask-input')}.value = 'salsa romántica de los 90'; ${q('#ask-ok')}.click();`);
    await until(`${q('#ask')}.open && ${q('#ask-ok')}.textContent === 'Guardar'`, 'la propuesta', 60000);
    const name = await js(`return ${q('#ask-input')}.value`);
    await js(`${q('#ask-ok')}.click()`);
    await until(`location.hash.includes('playlist/')`, 'la playlist guardada');
    playlistId = (await js(`return location.hash`)).split('playlist/')[1];
    const p = await api('/api/music/playlists/' + playlistId);
    must(p.status === 200 && p.data.tracks.length >= 5, `playlist guardada: ${p.status}, ${p.data?.tracks?.length} canciones`);
    // La biblioteca real sigue creciendo mientras corre la prueba: se vuelve a leer qué género tiene cada artista.
    genres = Object.fromEntries((await api('/api/admin/genres')).data.artists.map((a) => [a.name, a.genre]));
    const off = p.data.tracks.filter((t) => genres[t.artistPath] !== 'tropical/salsa' || t.year < 1990 || t.year > 1999);
    must(off.length === 0, `fuera del pedido: ${off.slice(0, 3).map((t) => `${t.title} (${t.artistPath}, ${t.year})`).join('; ')}`);
    return `«${name}», ${p.data.tracks.length} canciones de salsa de los 90`;
  });

  await step('borrar la playlist de prueba', async () => {
    if (noGemini) return 'se salta: E2E_SIN_GEMINI';
    must(playlistId, 'no se creó');
    must((await api('/api/music/playlists/' + playlistId, 'DELETE')).status === 200, 'no se pudo borrar');
  });

  // ---- El resto de la app, sin reproducir música: biblioteca, playlists, cuentas y sesión ----
  const mobile = await js(`return matchMedia('(max-width: 899px)').matches`);

  let album, tracks3;
  await step('música: inicio, álbum, artista y búsqueda desde la interfaz', async () => {
    await js(`location.hash = '#/musica'`);
    await until(q('#view .quick-tile, #view .card'), 'el inicio de música');
    await until(`document.fonts.check('400 16px Sora') && document.fonts.check('700 20px Sora')`, 'la letra de la app en la primera pantalla', 5000);
    await shot('musica-inicio');
    must(await js(`return document.querySelectorAll('#mtabs a').length`) === 3, 'la barra inferior de Música debe tener solo Inicio, Buscar y Tu biblioteca');
    // Sin zoom con gesto; y ningún campo bajo 16 px, porque el iPhone acercaría al enfocarlo y ya no se podría alejar.
    if (mobile) must(await js(`return /user-scalable=no/.test(document.querySelector('meta[name=viewport]').content) && getComputedStyle(document.documentElement).touchAction === 'pan-x pan-y' && [...document.querySelectorAll('input:not([type=range]), textarea, select')].every((i) => parseFloat(getComputedStyle(i).fontSize) >= 16)`), 'el zoom con gesto sigue activo o hay un campo de menos de 16 px');
    const a = await api('/api/music/artist?path=' + encodeURIComponent(seed.artistPath));
    must(a.status === 200 && a.data.tracks.length, `artista ${a.status}`);
    album = (await api('/api/music/album?path=' + encodeURIComponent(seed.albumPath))).data;
    must(album?.name && album.tracks.length, 'el álbum de la canción de prueba no abrió');
    tracks3 = (await api('/api/music/search?q=merengue')).data.tracks.slice(0, 3);
    must(tracks3.length === 3, 'la búsqueda de prueba trajo menos de 3 canciones');
    await js(`location.hash = '#/musica/album/' + arg`, album.path.split('/').map(encodeURIComponent).join('/'));
    await until(`${q('#view .hero h1')} && ${q('#view .tracks [data-track]')}`, 'la página del álbum');
    must(await js(`return document.querySelector('#view .hero h1').textContent`) === album.name, 'el título del álbum no coincide');
    await shot('musica-album');
    // Toda la fila responde: cada punto es de la canción, de «me gusta» o de los tres puntos. Y el texto no se selecciona.
    // (14 px a cada lado: en escritorio la lista tiene las esquinas redondeadas.)
    const dead = await js(`const w = document.querySelector('#view .tracks .row-wrap'); w.scrollIntoView({ block: 'center' }); const r = w.getBoundingClientRect(); const out = [];
      for (let y = r.top + 2; y < r.bottom - 1; y += 6) for (let x = r.left + 14; x < r.right - 13; x += 6) if (!document.elementFromPoint(x, y)?.closest('.row, .like, .more')) out.push([Math.round(x - r.left), Math.round(y - r.top)]);
      return out;`);
    must(!dead.length, `la fila de la canción tiene ${dead.length} puntos que no responden: ${JSON.stringify(dead.slice(0, 5))}`);
    must(await js(`return getComputedStyle(document.querySelector('#view .row-text p')).userSelect === 'none' && getComputedStyle(document.querySelector('#search')).userSelect !== 'none'`), 'el texto se puede seleccionar, o el del buscador no');
    must(await js(`return [...document.fonts].some((f) => f.family === 'Sora' && f.status === 'loaded') && [...document.querySelectorAll('body *')].every((n) => ![...n.childNodes].some((c) => c.nodeType === 3 && c.data.trim()) || getComputedStyle(n).fontFamily.startsWith('Sora'))`), 'la letra de la app no cargó, o algún texto usa otra');
    // Al presionar se resalta la fila completa, no solo el título. Se suelta fuera de ella para que no suene.
    const at = await js(`const r = document.querySelector('#view .tracks .row-wrap').getBoundingClientRect(); return { x: r.left + 120, y: r.top + r.height / 2 }`);
    const mouse = (type, y = at.y) => send('Input.dispatchMouseEvent', { type, x: at.x, y, button: 'left', buttons: type === 'mouseReleased' ? 0 : 1, clickCount: 1 });
    await mouse('mousePressed');
    await sleep(100);
    const lit = await js(`const w = document.querySelector('#view .tracks .row-wrap'), c = getComputedStyle(w.querySelector('.row'), '::after'); return { bg: c.backgroundColor, w: parseFloat(c.width), li: w.clientWidth }`);
    await shot('fila-presionada');
    await mouse('mouseMoved', at.y + 120);
    await mouse('mouseReleased', at.y + 120);
    must(lit.bg !== 'rgba(0, 0, 0, 0)' && Math.abs(lit.w - lit.li) < 2, `al presionar no se resalta toda la fila: ${JSON.stringify(lit)}`);
    await js(`location.hash = '#/musica/artista/' + encodeURIComponent(arg)`, seed.artistPath);
    await until(`${q('#view .hero h1')} && ${q('#view .tracks [data-track]')}`, 'la página del artista');
    await shot('musica-artista');
    // Buscar escribiendo en el campo, como lo haría una persona.
    await js(`location.hash = '#/musica/buscar'`);
    await until(`!${q('#searchbox')}.hidden`, 'el buscador');
    await js(`const i = document.querySelector('#search'); i.focus(); i.value = arg; i.dispatchEvent(new Event('input', { bubbles: true }));`, seed.title);
    await until(`[...document.querySelectorAll('#view [data-track]')].some((r) => r.dataset.track === ${JSON.stringify(seed.path)})`, `«${seed.title}» en los resultados`);
    if (mobile) must(await js(`return document.body.classList.contains('searching') && getComputedStyle(document.querySelector('#title')).display === 'none' && getComputedStyle(document.querySelector('#search-back')).display !== 'none'`), 'el modo de búsqueda no se activó');
    await shot('musica-buscar');
    // Salir de Buscar con texto escrito no deja la barra en modo de búsqueda (escondía el avatar y el título del inicio).
    await js(`location.hash = '#/musica'`);
    await until(`${q('#searchbox')}.hidden`, 'el inicio');
    must(!(await js(`return document.body.classList.contains('searching')`)), 'al salir de Buscar la barra siguió en modo de búsqueda');
    await js(`location.hash = '#/musica/buscar'`);
    await until(`!${q('#searchbox')}.hidden`, 'el buscador otra vez');
    // Un enlace (o varios) se ofrece para descargar; en esta copia el servicio de descargas no está activado.
    await js(`const i = document.querySelector('#search'); i.value = arg; i.dispatchEvent(new Event('input', { bubbles: true }));`, 'https://musica.example/1 https://musica.example/2');
    await until(q('#view .empty, #view .dl-card'), 'la respuesta al enlace pegado');
    const said = await js(`return document.querySelector('#view').textContent`);
    must(/no están activadas|Descargar 2 enlaces/.test(said), `respuesta inesperada al pegar enlaces: ${said.slice(0, 120)}`);
    await click(mobile ? '#search-back' : '#search-clear');
    await until(`document.querySelector('#search').value === ''`, 'que se borre la búsqueda');
    if (mobile) { await js(`document.querySelector('#search').blur()`); must(!(await js(`return document.body.classList.contains('searching')`)), 'el modo de búsqueda no se cerró'); }
  });

  await step('buscar para descargar: lo que no está, con carátulas servidas por PaloBox', async () => {
    const probe = process.env.E2E_BUSCA || 'bomba estereo';
    const s = await api('/api/imports/search?q=' + encodeURIComponent(probe));
    must(s.status === 200 && Array.isArray(s.data?.items), `búsqueda: ${s.status} ${s.text}`);
    if (!s.data.items.length) return 'se salta: sin servicio de descargas (o sin resultados)';
    const type = (text) => js(`const i = document.querySelector('#search'); i.focus(); i.value = arg; i.dispatchEvent(new Event('input', { bubbles: true }));`, text);
    const section = `[...document.querySelectorAll('#view h2')].find((h) => h.textContent === 'Para descargar')?.parentNode`;
    await js(`location.hash = '#/musica/buscar'`);
    await until(`!${q('#searchbox')}.hidden`, 'el buscador');
    await type(probe);
    await until(section, 'la sección «Para descargar»', 20000);
    const rows = await js(`return [...(${section}).querySelectorAll('li')].map((li) => ({ sub: li.querySelector('.muted')?.textContent, label: li.querySelector('button')?.getAttribute('aria-label'), btn: li.querySelector('button')?.textContent }))`);
    const artists = rows.filter((r) => r.sub === 'Artista');
    must(artists.every((r) => !r.btn) && (!artists.length || rows.indexOf(artists[0]) === 0), `los artistas van primero y sin botón: ${JSON.stringify(rows.slice(0, 4))}`);
    must(rows.length > artists.length && rows.filter((r) => r.sub !== 'Artista').every((r) => /^Descargar /.test(r.label || '') && r.btn === 'Descargar'), `filas sin botón o sin aria-label: ${JSON.stringify(rows.slice(0, 3))}`);
    must(rows.filter((r) => r.sub.startsWith('Playlist')).every((r) => r.label.startsWith('Descargar la playlist ')), 'una playlist no lo dice en su aria-label');
    // Las carátulas: rutas propias, y cargan (las diferidas, al llegar a la vista).
    await js(`(${section}).scrollIntoView()`);
    await until(`[...(${section}).querySelectorAll('img')].some((i) => i.naturalWidth > 0)`, 'alguna carátula cargada', 15000);
    const imgs = await js(`return [...(${section}).querySelectorAll('img')].map((i) => ({ src: i.getAttribute('src'), w: i.complete ? i.naturalWidth : -1 }))`);
    must(imgs.every((i) => i.src.startsWith('/api/imports/cover/')), `carátula que no pasa por PaloBox: ${imgs.find((i) => !i.src.startsWith('/api/imports/cover/'))?.src}`);
    must(imgs.every((i) => i.w !== 0), 'una carátula no cargó');
    const outside = await js(`return performance.getEntriesByType('resource').map((e) => e.name).filter((u) => /^http/.test(u) && !u.startsWith(location.origin))`);
    must(outside.length === 0, `la página pidió fuera de PaloBox: ${outside[0]}`);
    if (mobile) must(await js(`return document.documentElement.scrollWidth <= innerWidth`), 'la vista se desborda a lo ancho');
    await shot('buscar-descargar');
    const kinds = ['Artista', 'Canción', 'Álbum', 'Playlist'].map((k) => `${rows.filter((r) => r.sub.startsWith(k)).length} ${k.toLowerCase()}`).join(', ');

    // Un álbum y una playlist se abren para ver sus canciones (el botón de la fila sigue siendo Descargar);
    // una canción suelta no. «atrás» vuelve a la búsqueda.
    must(await js(`return [...(${section}).querySelectorAll('li')].filter((li) => li.querySelector('.muted').textContent.startsWith('Canción')).every((li) => !li.querySelector('a'))`), 'una canción suelta se puede abrir');
    let opened = 0;
    for (const kind of ['Álbum', 'Playlist']) {
      const link = await js(`const a = [...(${section}).querySelectorAll('li')].find((li) => li.querySelector('.muted').textContent.startsWith(arg))?.querySelector('a.row'); a?.click(); return a?.getAttribute('href')`, kind);
      if (!link) continue;
      await until(`location.hash === ${JSON.stringify(link)} && ${q('#view .hero h1')} && document.querySelector('#view .hero-label').textContent === ${JSON.stringify(kind)}`, `la página del ${kind.toLowerCase()}`, 20000);
      const page = await js(`const v = document.querySelector('#view');
        return { meta: v.querySelector('.hero-meta').textContent, play: !!v.querySelector('.play-big'), all: [...v.querySelectorAll('.actions button')].map((b) => [b.textContent, b.getAttribute('aria-label')]),
          rows: [...v.querySelectorAll('.preview li')].map((li) => ({ have: !!li.querySelector('.have'), label: li.querySelector('button')?.getAttribute('aria-label'), title: li.querySelector('p').textContent })) }`);
      must(/\d+ canci(ó|o)n/.test(page.meta) && !page.play, `cabecera: ${JSON.stringify(page)}`);
      must(page.all.length === 1 && page.all[0][0] === 'Descargar todo' && page.all[0][1].startsWith('Descargar todo '), `botón principal: ${JSON.stringify(page.all)}`);
      must(page.rows.length && page.rows.every((r) => r.title && (r.have || /^Descargar /.test(r.label || ''))), `canciones: ${JSON.stringify(page.rows.slice(0, 3))}`);
      await until(`[...document.querySelectorAll('#view img')].some((i) => i.naturalWidth > 0)`, 'la carátula del ' + kind.toLowerCase(), 15000);
      must(await js(`return [...document.querySelectorAll('#view img')].every((i) => i.getAttribute('src').startsWith('/api/imports/cover/'))`), 'una carátula no pasa por PaloBox');
      if (mobile) must(await js(`return document.documentElement.scrollWidth <= innerWidth`), `la página del ${kind.toLowerCase()} se desborda a lo ancho`);
      await shot('descargar-' + (kind === 'Álbum' ? 'album' : 'playlist'));
      await js(`history.back()`);
      await until(section, 'la búsqueda al volver atrás', 20000);
      opened++;
    }
    // Un artista se abre con sus populares, álbumes y sencillos; cada fila con su Descargar, sin «Descargar todo».
    const artistLink = await js(`const a = [...(${section}).querySelectorAll('li')].find((li) => li.querySelector('.muted').textContent === 'Artista')?.querySelector('a.row'); a?.click(); return a?.getAttribute('href')`);
    if (artistLink) {
      await until(`location.hash === ${JSON.stringify(artistLink)} && document.querySelector('#view .hero-label')?.textContent === 'Artista'`, 'la página del artista', 20000);
      const ap = await js(`const v = document.querySelector('#view');
        return { meta: v.querySelector('.hero-meta').textContent, all: v.querySelectorAll('.actions button').length, heads: [...v.querySelectorAll('h2')].map((h) => h.textContent),
          rows: [...v.querySelectorAll('li')].map((li) => li.querySelector('button')?.getAttribute('aria-label')) }`);
      must(/\d+ lanzamiento/.test(ap.meta) && ap.all === 0, `cabecera del artista: ${JSON.stringify(ap)}`);
      must(ap.heads.includes('Álbumes') || ap.heads.includes('Sencillos y EP'), `el artista sin álbumes: ${JSON.stringify(ap.heads)}`);
      must(ap.rows.length && ap.rows.every((l) => /^Descargar /.test(l || '')), `filas del artista sin Descargar: ${JSON.stringify(ap.rows.slice(0, 3))}`);
      await until(`[...document.querySelectorAll('#view img')].some((i) => i.naturalWidth > 0)`, 'la foto del artista', 15000);
      must(await js(`return [...document.querySelectorAll('#view img')].every((i) => i.getAttribute('src').startsWith('/api/imports/cover/'))`), 'una carátula del artista no pasa por PaloBox');
      if (mobile) must(await js(`return document.documentElement.scrollWidth <= innerWidth`), 'la página del artista se desborda a lo ancho');
      await shot('descargar-artista');
      await js(`history.back()`);
      await until(section, 'la búsqueda al volver del artista', 20000);
      opened++;
    }
    const outside2 = await js(`return performance.getEntriesByType('resource').map((e) => e.name).filter((u) => /^http/.test(u) && !u.startsWith(location.origin))`);
    must(outside2.length === 0, `la página pidió fuera de PaloBox: ${outside2[0]}`);

    // Sin nada afuera, o con la búsqueda de afuera caída: la vista no se rompe y la sección no sale. El servicio casi
    // nunca responde vacío (busca parecidos), así que la respuesta se fuerza en la página.
    for (const [why, reply] of [['vacía', `new Response('{"items":[]}')`], ['caída', `new Response('No se pudo buscar.', { status: 502 })`]]) {
      await js(`const real = window.__realFetch ||= window.fetch; window.fetch = (u, o) => (String(u).includes('/api/imports/search') ? Promise.resolve(${reply}) : real(u, o));`);
      await type('zqxjv wkpfh ' + why);
      await until(`document.querySelector('#view .note.first')`, `la vista sin resultados (${why})`);
      await sleep(1500); // la espera de 600 ms antes de buscar afuera, y algo más
      must(!(await js(`return !!(${section})`)), `salió «Para descargar» con la búsqueda ${why}`);
      if (mobile) must(await js(`return document.documentElement.scrollWidth <= innerWidth`), `la vista sin resultados se desborda (${why})`);
    }
    await js(`window.fetch = window.__realFetch`);
    await shot('buscar-sin-nada');

    if (process.env.E2E_DESCARGA !== '1') return `${kinds}; ${opened} abiertos`;
    // Una descarga real de una sola canción: llega a la biblioteca. Desde «Para descargar» la vista se queda en Buscar
    // y el botón queda como «En cola» (solo un enlace pegado lleva a Tu biblioteca).
    await type(probe);
    await until(section, 'la sección otra vez', 20000);
    const title = await js(`const li = [...(${section}).querySelectorAll('li')].find((li) => li.querySelector('.muted').textContent.startsWith('Canción')); li.querySelector('button').click(); window.__pedida = li.querySelector('button'); return li.querySelector('p').textContent;`);
    await until(`window.__pedida.disabled && window.__pedida.textContent === 'En cola'`, 'el botón «En cola»');
    must(await js(`return location.hash.includes('buscar')`), 'pedir desde «Para descargar» sacó de Buscar');
    await shot('descarga-pedida');
    for (const t0 = Date.now(); ; await sleep(3000)) {
      const jobs = (await api('/api/imports')).data.items;
      const bad = jobs.find((j) => j.status === 'error');
      must(!bad, `la descarga falló: ${bad?.error}`);
      const found = (await api('/api/music/search?q=' + encodeURIComponent(title))).data.tracks.find((t) => t.title === title);
      if (found) break;
      must(Date.now() - t0 < 150000, `«${title}» no llegó a la biblioteca en 2,5 min`);
    }
    await js(`location.hash = '#/musica/buscar'`);
    await type(title);
    await until(`[...document.querySelectorAll('#view [data-track]')].length`, `«${title}» en los resultados de la biblioteca`);
    await shot('descarga-en-biblioteca');
    return `${kinds}; «${title}» descargada`;
  });

  await step('música: playlist a mano (crear, agregar, ordenar, renombrar, quitar, borrar)', async () => {
    const made = await api('/api/music/playlists', 'POST', { name: 'e2e manual' });
    must(made.status === 200 && made.data.id, `crear: ${made.status} ${made.text}`);
    const base = '/api/music/playlists/' + made.data.id;
    for (const t of tracks3) must((await api(base + '/tracks', 'POST', { path: t.path })).status === 200, 'agregar canción');
    must((await api(base + '/tracks', 'POST', { path: 'no/existe.mp3' })).status >= 400, 'aceptó una canción que no existe');
    const paths = async () => (await api(base)).data.tracks.map((t) => t.path);
    must((await paths()).join() === tracks3.map((t) => t.path).join(), 'las canciones no quedaron en el orden en que se agregaron');
    const flipped = tracks3.map((t) => t.path).reverse();
    must((await api(base + '/order', 'PUT', { paths: flipped })).status === 200, 'ordenar');
    must((await paths()).join() === flipped.join(), 'el orden nuevo no se guardó');
    must((await api(base, 'PATCH', { name: 'e2e renombrada' })).status === 200, 'renombrar');
    await js(`location.hash = '#/musica/playlist/' + arg`, made.data.id);
    await until(`${q('#view .hero h1')}?.textContent === 'e2e renombrada' && document.querySelectorAll('#view .tracks [data-track]').length === 3`, 'la playlist en pantalla');
    await shot('musica-playlist');
    // Mantener presionada una canción abre su menú (el celular manda contextmenu).
    await js(`document.querySelector('#view .tracks > li').dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, cancelable: true }))`);
    await until(`${q('#menu')}.open && ${q('#menu .menu-item')}`, 'el menú de la canción');
    await js(`document.querySelector('#menu').close()`);
    must((await api(base + '/tracks?path=' + encodeURIComponent(flipped[0]), 'DELETE')).status === 200, 'quitar canción');
    must((await paths()).length === 2, 'la canción no se quitó');
    // En Tu biblioteca aparece, y se borra.
    await js(`location.hash = '#/musica/biblioteca'`);
    await until(`[...document.querySelectorAll('#view .row-text p:first-child, #view .card p:first-of-type')].some((p) => p.textContent === 'e2e renombrada')`, 'la playlist en Tu biblioteca');
    await shot('musica-biblioteca');
    must((await api(base, 'DELETE')).status === 200, 'borrar');
    must((await api(base)).status === 404, 'la playlist borrada sigue ahí');
  });

  await step('música: guardar un álbum, seguir a un artista y me gusta', async () => {
    const saved = async () => { const d = (await api('/api/music?catalog=1')).data; return JSON.stringify(d); };
    for (const [kind, path] of [['album', album.path], ['artist', seed.artistPath]]) {
      const u = `/api/music/saved?kind=${kind}&path=${encodeURIComponent(path)}`;
      must((await api(u, 'PUT')).status === 200, `guardar ${kind}`);
      must((await api(`/api/music/saved?kind=${kind}&path=no-existe`, 'PUT')).status >= 400, `guardó un ${kind} que no existe`);
      must((await api(u, 'DELETE')).status === 200, `quitar ${kind}`);
    }
    must((await api('/api/music/saved?kind=otro&path=x', 'PUT')).status === 400, 'aceptó un tipo inválido');
    const like = '/api/music/likes?path=' + encodeURIComponent(seed.path);
    must((await api(like, 'PUT')).status === 200, 'me gusta');
    must((await api('/api/music/likes')).data.some((t) => t.path === seed.path), 'el me gusta no quedó');
    must((await api(like, 'DELETE')).status === 200, 'quitar me gusta');
    must(!(await api('/api/music/likes')).data.some((t) => t.path === seed.path), 'el me gusta sigue');
    must((await saved()).length > 100, 'la biblioteca no respondió');
  });

  // otra crea una cuenta de prueba más (con su sesión) para lo que se comparte entre cuentas; gone() la borra.
  const otra = async (name) => {
    await api('/api/admin/users/' + name, 'DELETE');
    const made = await api('/api/admin/users', 'POST', { name });
    const inv = await out('/api/invite', 'POST', { token: made.data.token, pass: 'clave-' + pass });
    must(inv.status === 200 && inv.cookie, `cuenta ${name}: ${inv.status} ${inv.text}`);
    return { cookie: inv.cookie, gone: () => api('/api/admin/users/' + name, 'DELETE') };
  };

  let shared; // la playlist de prueba que se comparte: { id, base }
  await step('playlists compartidas: otra cuenta la encuentra, la guarda y, colaborativa, le agrega', async () => {
    const ten = (await api('/api/music/search?q=merengue')).data.tracks.slice(0, 10);
    must(ten.length === 10, 'la búsqueda de prueba trajo menos de 10 canciones');
    const made = await api('/api/music/playlists', 'POST', { name: 'e2e compartida zq', paths: ten.slice(0, 9).map((t) => t.path) });
    must(made.status === 200, `crear: ${made.text}`);
    shared = { id: made.data.id, base: '/api/music/playlists/' + made.data.id, ten };
    const o = await otra('e2eotra');
    try {
      const found = await out('/api/music/search?q=compartida%20zq', 'GET', null, o.cookie);
      must(found.data?.playlists?.some((p) => p.id === shared.id && p.owner === user), `la otra cuenta no la encuentra: ${found.text}`);
      const pl = await out(shared.base, 'GET', null, o.cookie);
      must(pl.status === 200 && pl.data.mine === false && pl.data.tracks.length === 9, `la otra cuenta no la abre: ${pl.status}`);
      for (const [m, b, sub = ''] of [['PATCH', { name: 'x' }], ['DELETE'], ['PUT', null, '/cover']]) {
        must((await out(shared.base + sub, m, b, o.cookie)).status === 404, `la otra cuenta pudo ${m} ${sub || 'la playlist'}`);
      }
      const save = `/api/music/saved?kind=playlist&path=${shared.id}`;
      must((await out(save, 'PUT', null, o.cookie)).status === 200, 'guardarla');
      must((await out('/api/music', 'GET', null, o.cookie)).data.playlists.some((p) => p.id === shared.id), 'guardada, no sale en su biblioteca');
      const add = { paths: [ten[9].path] };
      must((await out(shared.base + '/tracks', 'POST', add, o.cookie)).status === 404, 'agregó sin ser colaborativa');
      must((await api(shared.base, 'PATCH', { collab: true, descr: 'Playlist de prueba de punta a punta' })).status === 200, 'hacerla colaborativa');
      const r = await out(shared.base + '/tracks', 'POST', add, o.cookie);
      must(r.status === 200 && r.data.count === 1, `colaborativa, la otra cuenta no agregó: ${r.status} ${r.text}`);
      must((await out(shared.base + '/folder', 'PUT', { folder: 'e2e carpeta' }, o.cookie)).status === 200, 'carpeta de la otra cuenta');
      must((await api(shared.base)).data.folder === '', 'la carpeta de la otra cuenta le apareció al dueño');
      must((await api(shared.base, 'PATCH', { public: false })).status === 200, 'volverla privada');
      must((await out(shared.base, 'GET', null, o.cookie)).status === 404, 'privada, la otra cuenta la sigue viendo');
      must(!(await out('/api/music', 'GET', null, o.cookie)).data.playlists.some((p) => p.id === shared.id), 'privada, sigue en la biblioteca de la otra cuenta');
      must((await api(shared.base, 'PATCH', { public: true })).status === 200, 'volverla pública');
    } finally { await o.gone(); }
    return '10 canciones, colaborativa';
  });

  await step('playlist: carátula propia, descripción, buscar y ordenar en la lista', async () => {
    // Una imagen de verdad, hecha en la página: 300×300 con un degradado.
    const art = await js(`
      const c = document.createElement('canvas'); c.width = c.height = 300;
      const g = c.getContext('2d'); const d = g.createLinearGradient(0, 0, 300, 300); d.addColorStop(0, '#161535'); d.addColorStop(1, '#00ffce');
      g.fillStyle = d; g.fillRect(0, 0, 300, 300);
      const blob = await new Promise((r) => c.toBlob(r, 'image/png'));
      const r = await fetch(arg + '/cover', { method: 'PUT', body: blob });
      const bad = await fetch(arg + '/cover', { method: 'PUT', body: 'no soy una imagen' });
      const img = await fetch(arg + '/cover?v=1'); // la mala no se lleva la buena
      return { put: r.status, bad: bad.status, img: img.status, type: img.headers.get('content-type') };`, shared.base);
    must(art.put === 200 && art.bad === 400, `carátula: ${JSON.stringify(art)}`);
    must(art.img === 200 && /image/.test(art.type), `una carátula inválida borró la buena: ${JSON.stringify(art)}`);
    await js(`location.hash = '#/musica/playlist/' + arg`, shared.id);
    await until(`${q('#view .hero h1')}?.textContent === 'e2e compartida zq' && document.querySelectorAll('#view .tracks [data-track]').length === 10`, 'la playlist en pantalla');
    must(await js(`return !!document.querySelector('#view .hero img[src*="/cover?v="]')`), 'la carátula propia no sale en el encabezado');
    must(await js(`return document.querySelector('#view').textContent.includes('Playlist de prueba de punta a punta')`), 'la descripción no sale');
    must(await js(`return document.querySelector('#view .hero-label').textContent === 'Playlist colaborativa'`), 'no dice que es colaborativa');
    await until(`document.querySelector('#view .hero img[src*="/cover?v="]')?.complete`, 'que cargue la carátula');
    await shot('playlist-propia');
    // Buscar dentro de la lista: con 10 canciones sale el campo.
    const word = shared.ten[3].title.split(/\s+/).find((w) => w.length > 3) || shared.ten[3].title;
    await js(`const i = document.querySelector('#view input.find'); i.value = arg; i.dispatchEvent(new Event('input'));`, word);
    const left = await js(`return [...document.querySelectorAll('#view .tracks [data-track]')].map((r) => r.dataset.track)`);
    must(left.length >= 1 && left.length < 10 && left.includes(shared.ten[3].path), `buscar «${word}» dejó ${left.length}`);
    await js(`const i = document.querySelector('#view input.find'); i.value = ''; i.dispatchEvent(new Event('input'));`);
    // Ordenar por título.
    await js(`[...document.querySelectorAll('#view .toolbar .chip')].find((b) => b.textContent === 'Ordenar').click()`);
    await until(`${q('#menu')}.open`, 'el menú de ordenar');
    await js(`[...document.querySelectorAll('#menu .menu-item')].find((b) => b.textContent === 'Título').click()`);
    const titles = await js(`return [...document.querySelectorAll('#view .tracks [data-track] .row-text p:first-child')].map((p) => p.textContent)`);
    must(titles.length === 10 && titles.every((t, i) => !i || titles[i - 1].localeCompare(t, 'es') <= 0), `no quedó por título: ${titles.join(' | ')}`);
    await shot('playlist-ordenada');
    // El menú de la playlist trae lo nuevo.
    await js(`document.querySelector('#view .actions [aria-haspopup=menu]').click()`);
    await until(`${q('#menu')}.open`, 'el menú de la playlist');
    const items = await js(`return [...document.querySelectorAll('#menu .menu-item')].map((b) => b.textContent)`);
    for (const want of ['Cambiar descripción', 'Cambiar carátula', 'Hacer privada', 'Dejar de ser colaborativa', 'Agregar a otra playlist…', 'Mover a carpeta…']) must(items.includes(want), `falta «${want}» en el menú: ${items.join(', ')}`);
    await shot('playlist-menu');
    await js(`document.querySelector('#menu').close()`);
  });

  await step('Tu biblioteca: carpetas y fijados', async () => {
    must((await api(shared.base + '/folder', 'PUT', { folder: 'e2e carpeta' })).status === 200, 'mover a carpeta');
    must((await api(shared.base + '/folder', 'PUT', { folder: 'con/barra' })).status === 400, 'aceptó una carpeta con «/»');
    await js(`location.hash = '#/musica/buscar'`); // pasar por otra vista: si ya estaba en Tu biblioteca no se repinta
    await sleep(300);
    await js(`location.hash = '#/musica/biblioteca'`);
    const row = (name) => `[...document.querySelectorAll('#view .row, #view .card')].find((r) => r.querySelector('p')?.textContent === ${JSON.stringify(name)})`;
    await until(row('e2e carpeta'), 'la carpeta en Tu biblioteca');
    must(!(await js(`return !!(${row('e2e compartida zq')})`)), 'la playlist de la carpeta sale también suelta');
    // Mantener presionada la carpeta: Fijar arriba.
    await js(`${row('e2e carpeta')}.dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, cancelable: true }))`);
    await until(`${q('#menu')}.open`, 'el menú de fijar');
    await js(`[...document.querySelectorAll('#menu .menu-item')].find((b) => b.textContent === 'Fijar arriba').click()`);
    await until(`${row('e2e carpeta')}?.textContent.includes('Fijado')`, 'que quede fijada');
    must(await js(`const r = [...document.querySelectorAll('#view .row, #view .card')]; return r.indexOf(${row('e2e carpeta')}) <= 1`), 'lo fijado no quedó arriba (después de Canciones que te gustan)');
    await shot('biblioteca-carpeta-fijada');
    await js(`location.hash = '#/musica/carpeta/' + encodeURIComponent('e2e carpeta')`);
    await until(row('e2e compartida zq'), 'la playlist dentro de la carpeta');
    await shot('carpeta');
    must((await api('/api/music/saved?kind=pin&path=' + encodeURIComponent('carpeta/e2e carpeta'), 'DELETE')).status === 200, 'desfijar');
  });

  await step('hechos para ti: mixes por género y resumen del año', async () => {
    // Escuchas de merengue suficientes para que salga su mix (3 canciones del mismo género, como mínimo).
    for (const t of shared.ten.slice(0, 6)) must((await api('/api/music/plays', 'POST', { path: t.path })).status === 200, 'escucha');
    const m = await api('/api/music/mixes');
    must(m.status === 200 && Array.isArray(m.data), `mixes: ${m.status}`);
    const sum = await api('/api/music/summary');
    must(sum.status === 200 && sum.data.plays >= 6 && sum.data.topTracks.length > 0, `resumen: ${sum.text}`);
    // Los mixes se piden una vez por sesión: recargar para que Inicio vea los nuevos.
    await js(`location.hash = '#/musica'; location.reload()`);
    await sleep(1500);
    await until(`!${q('#app')}.hidden && [...document.querySelectorAll('#view h2')].some((h) => h.textContent.includes('Hechos para ti'))`, 'la fila «Hechos para ti»');
    await shot('inicio-hechos-para-ti');
    const keys = m.data.map((x) => x.key);
    if (keys.length) {
      await js(`location.hash = '#/musica/mix/' + arg`, keys[0]);
      await until(`${q('#view .hero h1')} && document.querySelectorAll('#view .tracks [data-track]').length >= 10`, 'la página del mix');
      await shot('mix');
    }
    await js(`location.hash = '#/musica/resumen'`);
    await until(`${q('#view .hero h1')}?.textContent.startsWith('Tu ')`, 'el resumen del año');
    await shot('resumen');
    return `mixes: ${keys.join(', ') || 'ninguno'}; resumen: ${sum.data.plays} reproducciones, ${sum.data.minutes} min`;
  });

  await step('letras: el panel trae la letra de LRCLIB y la segunda vez sale de la base', async () => {
    const t0 = Date.now();
    const first = await api('/api/music/lyrics?path=' + encodeURIComponent(seed.path));
    const ms1 = Date.now() - t0;
    must(first.status === 200 && typeof first.data.synced === 'string', `letra: ${first.status} ${first.text}`);
    const t1 = Date.now();
    must((await api('/api/music/lyrics?path=' + encodeURIComponent(seed.path))).status === 200, 'segunda consulta');
    const ms2 = Date.now() - t1;
    must((await api('/api/music/lyrics?path=no/existe.mp3')).status === 404, 'letra de una canción que no existe');
    // Una canción muy conocida, para ver una sincronizada de verdad en el panel.
    const famous = (await api('/api/music/search?q=' + encodeURIComponent('A Dios le pido'))).data.tracks[0] || seed;
    // Con la canción sonando, la tarjeta de la letra sale bajo el reproductor y avanza con la canción.
    await js(`const p = await import('/player.js'); p.playAt([arg], 0);`, famous);
    await until(`${q('#np-title')}.textContent === ${JSON.stringify(famous.title)}`, 'la canción en el reproductor');
    await js(`document.querySelector('#np').showModal()`);
    await until(`!${q('#np-lyrics')}.hidden && ${q('#np-lyrics-body')}.children.length > 3`, 'la tarjeta de la letra', 20000);
    const synced = await js(`return document.querySelector('#np-lyrics-body').classList.contains('synced')`);
    if (synced) {
      const at = (await api('/api/music/lyrics?path=' + encodeURIComponent(famous.path))).data.synced.match(/\[(\d+):(\d+)/);
      await js(`const p = await import('/player.js'); p.seekTo(arg + 1);`, +at[1] * 60 + +at[2]);
      await until(`document.querySelector('#np-lyrics-body .sung')`, 'que el verso que suena se marque', 20000);
    }
    await js(`const np = document.querySelector('#np'), c = document.querySelector('#np-lyrics'); np.scrollTo({ top: c.offsetTop + c.offsetHeight + 24 - np.clientHeight })`);
    await sleep(800);
    await shot('letra-tarjeta');
    await click('#np-lyrics');
    await until(`${q('#lyrics')}.open && ${q('#lyrics-body')}.children.length > 3`, 'la letra en pantalla completa');
    await sleep(800);
    await shot('letra');
    const state = await js(`const b = document.querySelector('#lyrics-body'); return { synced: b.classList.contains('synced'), lines: b.children.length, sung: b.querySelectorAll('.sung').length }`);
    if (state.synced) { // tocar un verso salta a ese punto
      const before = state.sung;
      await js(`document.querySelectorAll('#lyrics-body button')[Math.min(15, document.querySelectorAll('#lyrics-body button').length - 1)].click()`);
      await until(`document.querySelectorAll('#lyrics-body .sung').length > ${before + 3}`, 'que tocar un verso salte a él', 15000);
    }
    await js(`document.querySelector('#lyrics-close').click(); document.querySelector('#np').close(); const p = await import('/player.js'); if (p.playing()) p.toggle();`);
    return `«${seed.title}»: ${first.data.synced ? 'sincronizada' : first.data.plain ? 'texto' : 'sin letra'} (${ms1} ms, luego ${ms2} ms); «${famous.title}»: ${state.synced ? 'sincronizada, avanza y salta al tocar' : 'no sincronizada'}, ${state.lines} líneas`;
  });

  await step('borrar la playlist compartida', async () => {
    must((await api(shared.base, 'DELETE')).status === 200, 'borrar');
    must((await api(shared.base + '/cover?v=' + Date.now())).status === 404, 'la carátula quedó'); // otra v: la de antes queda en la caché del navegador
  });

  await step('descargas: cada quien ve las suyas y la cola completa es del panel', async () => {
    // En esta copia el servicio no está activado: las dos listas responden vacías y deshabilitadas, sin error.
    for (const u of ['/api/imports', '/api/imports?all=1']) {
      const r = await api(u);
      must(r.status === 200 && Array.isArray(r.data.items), `${u}: ${r.status} ${r.text}`);
    }
    must((await api('/api/imports', 'POST', { url: 'texto suelto' })).status === 400, 'aceptó un enlace que no sirve');
    must((await api('/api/imports', 'POST', { url: 'http://musica.example/1' })).status === 400, 'aceptó un enlace sin https');
  });

  await step('dispositivos y jam: el panel abre y un código falso no entra', async () => {
    await js(`location.hash = '#/musica'`);
    await until(q('#view .quick-tile, #view .card'), 'el inicio de música');
    if (mobile) {
      must(await js(`return getComputedStyle(document.querySelector('#me-btn')).display !== 'none' && getComputedStyle(document.querySelector('#logout')).display === 'none'`), 'falta el avatar o sobran los botones de arriba');
      await click('#me-btn');
      await until(`${q('#me')}.open && document.querySelectorAll('#me .menu-item').length >= 3`, 'el menú de la cuenta');
      await shot('menu-cuenta');
      await js(`[...document.querySelectorAll('#me .menu-item')].find((b) => b.textContent.includes('jam')).click()`);
    } else await click('#jam-link');
    await until(`${q('#jam')}.open && ${q('#jam-body .row')}`, 'el panel de dispositivos');
    must((await js(`return document.querySelector('#jam-body').textContent`)).includes('Este dispositivo'), 'el panel no muestra este dispositivo');
    must(await js(`return !!document.querySelector('#jam-body .jam-now') && !!document.querySelector('#jam-body .jam-card .btn.primary')`), 'faltan el encabezado de dónde suena o la tarjeta del jam');
    await shot('jam');
    // Iniciar un jam de verdad necesita algo sonando; si la app lo deja abrir sin eso, se revisa la tarjeta y se sale.
    await js(`[...document.querySelectorAll('#jam-body .jam-card .btn')].find((b) => b.textContent.includes('Iniciar')).click()`);
    await sleep(2500);
    if (await js(`return !!document.querySelector('#jam-body .jam-code')`)) {
      must(/^[A-Z0-9]{6}$/.test(await js(`return document.querySelector('#jam-body .jam-code').textContent`)), 'el código del jam no tiene 6 caracteres');
      await shot('jam-abierto');
      await js(`[...document.querySelectorAll('#jam-body .jam-card .btn')].find((b) => b.textContent.includes('Salir')).click()`);
      await until(`!document.querySelector('#jam-body .jam-code')`, 'salir del jam');
    }
    await click('#jam-close');
    const dev = await js(`return localStorage.getItem('palobox.device')`);
    const bad = await api('/api/jam', 'POST', { device: dev, op: 'join', code: 'ZZZZZZ' });
    must(bad.status >= 400, `entró a un jam con un código falso: ${bad.status} ${bad.text}`);
  });

  await step('administración: panel, secciones y géneros', async () => {
    const s = await api('/api/admin');
    must(s.status === 200 && s.data.users.some((u) => u.name === user && u.admin), `/api/admin ${s.status}`);
    for (const sec of ['', 'usuarios', 'actividad', 'musica']) {
      await js(`location.hash = '#/admin' + (arg ? '/' + arg : '')`, sec);
      await until(`${q('#view .chip')} && !${q('#view .skeleton')}`, `la sección ${sec || 'resumen'}`);
      must(!(await js(`return !!document.querySelector('#view .empty .type[style*=danger]')`)), `la sección ${sec} mostró un error`);
    }
    // Actividad: sesiones plegadas por usuario; cerrar una ajena pide confirmación y cancelar no la cierra.
    await js(`location.hash = '#/admin/actividad'`);
    await until(q('#view details.acc'), 'las sesiones por usuario');
    must(!(await js(`return !!document.querySelector('#view details.acc[open]')`)), 'las sesiones debían llegar plegadas');
    const n0 = (await api('/api/admin')).data.sessions.length;
    const close = `document.querySelector('#view details.acc .row-wrap .icon-btn')`;
    const other = await js(`for (const d of document.querySelectorAll('#view details.acc')) d.open = true; return !!${close}`);
    await shot('admin-actividad');
    if (other) { // la copia trae sesiones de otras cuentas
      await js(`${close}.click()`);
      await until(`${q('#ask')}.open`, 'la confirmación para cerrar una sesión');
      must((await js(`return document.querySelector('#ask-title').textContent`)).startsWith('¿Cerrar la sesión de'), 'la confirmación no dice de quién es la sesión');
      await click('#ask-cancel');
      await sleep(400);
      must((await api('/api/admin')).data.sessions.length === n0, 'cancelar cerró la sesión de todos modos');
      await js(`${close}.click()`);
      await answer();
      await until(`(await (await fetch('/api/admin')).json()).sessions.length === ${n0 - 1}`, 'que la sesión confirmada se cierre');
    }
    await js(`[...document.querySelectorAll('#view .toolbar .chip')].find((c) => c.textContent.startsWith('Entradas')).click()`);
    await until(`${q('#view .list .row.static')} && !${q('#view details.acc')}`, 'las entradas recientes');
    await shot('admin-entradas');
    await js(`[...document.querySelectorAll('#view .toolbar .chip')].find((c) => c.textContent.startsWith('Sesiones')).click()`);
    await until(q('#view details.acc'), 'volver a las sesiones');
    await js(`location.hash = '#/admin/usuarios'`);
    await until(`[...document.querySelectorAll('#view .row-text p:first-child')].some((p) => p.textContent.includes(${JSON.stringify(user)}))`, 'la lista de usuarios');
    await shot('admin-usuarios');
  });

  if (mobile) await step('administración en el celular: el reproductor queda sobre la franja del iPhone y se oculta deslizando', async () => {
    const inset = (await send('Emulation.setSafeAreaInsetsOverride', { insets: { bottom: 34 } })).error ? 0 : 34;
    await js(`const p = await import('/player.js'); p.playAt([arg], 0);`, seed);
    await until(`document.body.classList.contains('has-player')`, 'el reproductor');
    // Sin un toque real el navegador puede no dejar sonar, y en pausa el reproductor no se ve en Administración.
    await js(`document.body.classList.remove('paused'); document.body.classList.add('player-tucked')`);
    const box = (sel) => js(`const r = document.querySelector(arg).getBoundingClientRect(); return { x: r.x + r.width / 2, y: r.y + r.height / 2, h: r.height, gap: innerHeight - r.bottom }`, sel);
    const ball = await box('#player-tab');
    must(ball.h > 0 && ball.gap >= inset + 8, `la esfera quedó a ${ball.gap} px del borde`);
    await shot('admin-esfera');
    await click('#player-tab');
    const b = await box('#player');
    must(b.h > 0 && b.gap >= inset + 8, `el reproductor quedó a ${b.gap} px del borde`);
    await js(`document.body.classList.remove('paused')`);
    await shot('admin-reproductor');
    // El dedo baja desde el centro de la barra y se levanta antes de llegar a la franja.
    const touch = (type, y) => send('Input.dispatchTouchEvent', { type, touchPoints: type === 'touchEnd' ? [] : [{ x: 120, y }] });
    await touch('touchStart', b.y);
    for (let d = 8; d <= 56; d += 8) { await touch('touchMove', b.y + d); await sleep(30); }
    await touch('touchEnd');
    await until(`document.body.classList.contains('player-tucked')`, 'que deslizar hacia abajo lo oculte', 3000);
    await js(`const p = await import('/player.js'); p.audio.pause()`);
    await send('Emulation.setSafeAreaInsetsOverride', { insets: {} });
    return `a ${b.gap} px del borde`;
  });

  await step('cuentas: invitar, entrar como invitado, desactivar y borrar', async () => {
    const name = 'e2einvitado';
    await api('/api/admin/users/' + name, 'DELETE'); // por si quedó de una corrida anterior
    const made = await api('/api/admin/users', 'POST', { name });
    must(made.status === 200 && /^[a-f0-9]{64}$/.test(made.data.token), `crear usuario: ${made.status} ${made.text}`);
    must((await api('/api/admin/users', 'POST', { name: 'Nombre Inválido' })).status >= 400, 'aceptó un nombre de usuario inválido');
    const token = made.data.token;
    must((await out('/api/invite?token=' + token)).data?.name === name, 'la invitación no reconoce al invitado');
    must((await out('/api/invite', 'POST', { token, pass: 'corta' })).status >= 400, 'aceptó una contraseña corta');
    const guestPass = 'clave-' + pass;
    const inv = await out('/api/invite', 'POST', { token, pass: guestPass });
    must(inv.status === 200 && inv.cookie, `aceptar invitación: ${inv.status} ${inv.text}`);
    must((await out('/api/invite?token=' + token)).status === 404, 'la invitación sirvió dos veces');
    const me = await out('/api/me', 'GET', null, inv.cookie);
    must(me.data?.name === name && !me.data.admin, `/api/me del invitado: ${me.text}`);
    // Entra a la música y a nada del administrador.
    must((await out('/api/music', 'GET', null, inv.cookie)).status === 200, 'el invitado no ve la música');
    for (const u of ['/api/admin', '/api/admin/genres', '/api/imports?all=1']) {
      const r = await out(u, 'GET', null, inv.cookie);
      must(u.startsWith('/api/imports') ? r.status === 200 : r.status === 403, `el invitado en ${u}: ${r.status}`);
    }
    must((await out('/api/admin/users', 'POST', { name: 'otro' }, inv.cookie)).status === 403, 'el invitado pudo crear usuarios');
    // Lo de una persona no lo toca otra.
    const mine = await api('/api/music/playlists', 'POST', { name: 'e2e privada' });
    must((await api('/api/music/playlists/' + mine.data.id, 'PATCH', { public: false })).status === 200, 'volverla privada');
    for (const [m, b] of [['GET'], ['PATCH', { name: 'x' }], ['DELETE']]) must((await out('/api/music/playlists/' + mine.data.id, m, b, inv.cookie)).status === 404, `el invitado pudo ${m} una playlist ajena`);
    await api('/api/music/playlists/' + mine.data.id, 'DELETE');
    // Entrar con contraseña: la buena sí, la mala no.
    must((await out('/api/login', 'POST', { name, pass: 'no-es-la-clave' })).status === 401, 'entró con una contraseña equivocada');
    const login = await out('/api/login', 'POST', { name, pass: guestPass });
    must(login.status === 200 && login.cookie, `entrar con contraseña: ${login.status}`);
    // El administrador lo desactiva y lo borra.
    const path = '/api/admin/users/' + name;
    must((await api(path + '/disabled', 'PUT', { disabled: true })).status === 200, 'desactivar');
    must((await out('/api/me', 'GET', null, login.cookie)).status === 401, 'la sesión de una cuenta desactivada sigue viva');
    must((await out('/api/login', 'POST', { name, pass: guestPass })).status >= 400, 'una cuenta desactivada pudo entrar');
    must((await api(path, 'DELETE')).status === 200, 'borrar usuario');
    must(!(await api('/api/admin')).data.users.some((u) => u.name === name), 'el usuario borrado sigue en la lista');
    must((await api('/api/admin/users/' + user, 'DELETE')).status >= 400, 'el administrador pudo borrarse a sí mismo');
  });

  await step('sin sesión no se entra a nada', async () => {
    for (const u of ['/api/me', '/api/music', '/api/admin', '/api/imports', '/api/music/offline?path=' + encodeURIComponent(seed.path), '/api/music/likes']) {
      must((await out(u)).status === 401, `${u} respondió sin sesión`);
    }
    must((await out('/api/version')).status === 200, '/api/version debe ser pública');
    const h = (await fetch(base)).headers; // cabeceras de seguridad en cada respuesta
    must(h.get('x-frame-options') === 'DENY' && /frame-ancestors 'none'/.test(h.get('content-security-policy') || '') && h.get('x-content-type-options') === 'nosniff' && h.get('referrer-policy') === 'same-origin', 'faltan cabeceras de seguridad');
    must((await fetch(base, { headers: { 'X-Forwarded-Proto': 'https' } })).headers.get('strict-transport-security'), 'por HTTPS falta la cabecera HSTS');
  });

  await step('sin errores en la consola del navegador', async () => {
    // Las respuestas 4xx que estas pruebas provocan a propósito también salen en la consola: no cuentan.
    const real = errors.filter((e) => !/Failed to load resource/.test(e));
    must(real.length === 0, real.join(' | '));
  });
  await step('cerrar sesión desde la interfaz', async () => {
    await js(`location.hash = '#/musica'`);
    await until(q('#view .quick-tile, #view .card'), 'el inicio de música');
    if (mobile) {
      await click('#me-btn');
      await until(`${q('#me')}.open`, 'el menú de la cuenta');
      await js(`[...document.querySelectorAll('#me .menu-item')].find((b) => b.textContent.includes('Cerrar sesión')).click()`);
    } else await click('#logout');
    await answer();
    await until(`!${q('#login')}.hidden && ${q('#app')}.hidden`, 'la pantalla de entrada');
    await shot('entrada');
    must((await api('/api/me')).status === 401, 'la sesión siguió abierta');
  });
} catch (e) {
  failed++;
  console.log('  FALLA (preparación):', e.message);
}
ws.close();
if (cdp) await fetch(`${cdp}/json/close/${tab.id}`).catch(() => {});
else {
  chrome.kill();
  await new Promise((r) => chrome.on('exit', r)); // el perfil no se puede borrar mientras Chromium sigue cerrando
}
try { rmSync(profile, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 }); } catch {}
console.log(failed ? `\n${failed} pruebas fallaron.` : '\nTodas las pruebas punta a punta pasaron.');
process.exit(failed ? 1 : 0);
