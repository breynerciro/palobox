// Cómo se porta la app en un dispositivo lento con conexión lenta, contra la copia de prueba que levanta ../e2e.sh
// (LENTO=1 ./e2e.sh): la base es una copia y la música va en solo lectura, así que nada de lo real se toca.
// La conexión lenta la pone un proxy de aquí (latencia y ancho de banda compartido por todas las conexiones, también
// el audio y el service worker); el procesador lento, el freno de CPU de Chromium. Mide, por perfil: carga en frío,
// entrar, Inicio, buscar, empezar a sonar, cortes en 40 s de música, pasar de canción y recarga en caliente.
// Uso: E2E_PASS=… node webtest/lento.mjs 127.0.0.1:8098 usuario      en el Chromium de aquí, con tamaño de celular
//      E2E_ADB=serial …                                              en el Chrome de un Android conectado por adb
import { spawn, execFileSync } from 'node:child_process';
import { mkdtempSync, rmSync } from 'node:fs';
import net from 'node:net';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

const [target, user] = process.argv.slice(2);
const pass = process.env.E2E_PASS;
const adbSerial = process.env.E2E_ADB;
const PORT = 8097, base = `http://127.0.0.1:${PORT}/`;
// down y up en bytes por segundo (0 = sin límite); rtt en ms, ida y vuelta; cpu = cuántas veces más lento.
const PROFILES = [
  { name: 'sin límite', rtt: 0, down: 0, up: 0, cpu: 1 },
  { name: '3G (1,6 Mb/s, 300 ms, CPU ÷4)', rtt: 300, down: 200e3, up: 94e3, cpu: 4 },
  { name: '3G lento (400 kb/s, 400 ms, CPU ÷6)', rtt: 400, down: 50e3, up: 50e3, cpu: 6 },
  { name: 'borde 2G (200 kb/s, 800 ms, CPU ÷6)', rtt: 800, down: 25e3, up: 12e3, cpu: 6 },
];

// Proxy TCP: cada trozo sale cuando le toca según la latencia y el ancho de banda del perfil activo.
let prof = PROFILES[0], bytes = 0;
const free = { down: 0, up: 0 };
const [host, port] = target.split(':');
const server = net.createServer((client) => {
  const upstream = net.connect(+port, host);
  const pipe = (from, to, dir) => {
    const later = (fn, bytesLen) => {
      const at = Math.max(Date.now() + prof.rtt / 2, free[dir]);
      free[dir] = prof[dir] ? at + (bytesLen / prof[dir]) * 1000 : at;
      setTimeout(fn, Math.max(0, at - Date.now()));
      // Que el origen no mande más de lo que el enlace lleva: el servidor debe ver un cliente lento de verdad.
      const lag = free[dir] - Date.now();
      if (lag > 1500 && !from.isPaused()) { from.pause(); setTimeout(() => from.resume(), lag - 500); }
    };
    from.on('data', (buf) => {
      if (dir === 'down') bytes += buf.length;
      for (let o = 0; o < buf.length; o += 2048) {
        const part = buf.subarray(o, o + 2048);
        later(() => to.writable && to.write(part), part.length);
      }
    });
    from.on('end', () => later(() => to.end(), 0));
    from.on('error', () => to.destroy());
  };
  pipe(client, upstream, 'up');
  pipe(upstream, client, 'down');
});
await new Promise((r) => server.listen(PORT, '127.0.0.1', r));

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const adb = (...a) => execFileSync('adb', ['-s', adbSerial, ...a], { stdio: ['ignore', 'pipe', 'ignore'] }).toString();
const profile = mkdtempSync(join(tmpdir(), 'palobox-lento-'));
let chrome, cdp = 'http://127.0.0.1:9334';
if (adbSerial) {
  cdp = 'http://127.0.0.1:9335';
  adb('reverse', `tcp:${PORT}`, `tcp:${PORT}`);
  adb('forward', 'tcp:9335', 'localabstract:chrome_devtools_remote');
  adb('shell', 'input', 'keyevent', 'KEYCODE_WAKEUP');
  adb('shell', 'am', 'start', '-a', 'android.intent.action.VIEW', '-d', base, 'com.android.chrome');
} else {
  chrome = spawn(process.env.CHROMIUM || 'chromium', ['--headless=new', '--remote-debugging-port=9334', `--user-data-dir=${profile}`, '--no-first-run',
    '--autoplay-policy=no-user-gesture-required', '--window-size=390,844', base], { stdio: 'ignore' });
}
let ws, tab;
for (let i = 0; i < 80 && !ws; i++) {
  await sleep(250);
  tab = (await fetch(`${cdp}/json`).then((r) => r.json()).catch(() => [])).find((x) => x.type === 'page' && x.url.startsWith(base));
  if (tab) ws = new WebSocket(tab.webSocketDebuggerUrl);
}
if (!ws) { console.log('lento: el navegador no abrió la copia de prueba (¿pantalla bloqueada?)'); process.exit(1); }
await new Promise((r) => (ws.onopen = r));
let id = 0;
const wait = new Map();
ws.onmessage = (m) => { const d = JSON.parse(m.data); if (d.id) wait.get(d.id)?.(d); };
const send = (method, params = {}) => new Promise((r) => { wait.set(++id, r); ws.send(JSON.stringify({ id, method, params })); });
// userGesture: en Android el audio solo arranca con un gesto del usuario, y un click() por código no lo es.
const js = async (body, arg) => {
  const r = await send('Runtime.evaluate', { expression: `(async (arg) => { ${body} })(${JSON.stringify(arg ?? null)})`, awaitPromise: true, returnByValue: true, userGesture: true });
  if (r.result?.exceptionDetails) throw new Error(r.result.exceptionDetails.exception?.description || 'error en la página');
  return r.result?.result?.value;
};
// until espera una condición de la página y devuelve cuánto tardó (ms) desde t0.
const until = async (cond, what, t0 = Date.now(), ms = 240000) => {
  for (; Date.now() - t0 < ms; await sleep(100)) if (await js(`return !!(${cond})`).catch(() => false)) return Date.now() - t0;
  throw new Error('no llegó: ' + what);
};
const s = (ms) => (ms / 1000).toFixed(1).replace('.', ',') + ' s';
const kb = (n) => Math.round(n / 1024) + ' KB';
const AUDIO = `(await import('/player.js')).audio`;

async function run(p) {
  console.log(`\n== ${p.name} ==`);
  const line = (what, value) => console.log(`  ${what.padEnd(34)} ${value}`);
  prof = PROFILES[0]; // la limpieza va sin freno
  await send('Emulation.setCPUThrottlingRate', { rate: 1 });
  await send('Page.navigate', { url: 'about:blank' });
  // Se borra lo que hace «en frío» la carga y la sesión, no localStorage: ahí vive el nombre de este dispositivo, y
  // con otro nombre la app creería que la música del perfil anterior suena en un equipo distinto.
  await send('Storage.clearDataForOrigin', { origin: base.slice(0, -1), storageTypes: 'cache_storage,service_workers,cookies' });
  await send('Network.setCacheDisabled', { cacheDisabled: true });
  await sleep(500);
  prof = p; free.down = free.up = 0; bytes = 0;
  await send('Emulation.setCPUThrottlingRate', { rate: p.cpu });

  let t0 = Date.now();
  await send('Page.navigate', { url: base });
  line('carga en frío hasta poder entrar', `${s(await until(`document.querySelector('#login') && !document.querySelector('#login').hidden`, 'pantalla de entrada', t0))} · ${kb(bytes)}`);
  await send('Network.setCacheDisabled', { cacheDisabled: false });

  t0 = Date.now(); bytes = 0;
  await js(`document.querySelector('#u').value = arg.user; document.querySelector('#p').value = arg.pass; document.querySelector('#login-btn').click();`, { user, pass });
  line('entrar hasta ver la app', s(await until(`!document.querySelector('#app').hidden`, 'la app', t0)));
  line('Inicio con sus primeras tarjetas', `${s(await until(`document.querySelector('#view .card')`, 'tarjetas de Inicio', t0))} · ${kb(bytes)}`);

  await js(`location.hash = '#/musica/buscar'`);
  await sleep(1000);
  t0 = Date.now(); bytes = 0;
  await js(`const i = document.querySelector('#search'); i.value = 'grupo niche'; i.dispatchEvent(new Event('input', { bubbles: true }));`);
  line('buscar «grupo niche»', `${s(await until(`document.querySelector('#view [data-track]')`, 'resultados', t0))} · ${kb(bytes)}`);

  // Cortes: cada 250 ms se mira si el audio avanzó; si debía sonar y no avanzó, es silencio.
  await js(`const a = ${AUDIO}; a.muted = true; const m = window.__lento = { stalled: 0, waits: 0, last: -1 };
    a.addEventListener('waiting', () => m.waits++);
    setInterval(() => { if (!a.paused && m.last >= 0 && a.currentTime === m.last) m.stalled += 250; m.last = a.currentTime; }, 250);`);
  t0 = Date.now(); bytes = 0;
  await js(`document.querySelector('#view [data-track]').click()`);
  line('tocar una canción hasta que suena', s(await until(`(() => { const a = window.__a; return a && !a.paused && a.currentTime > 0.3; })() || (import('/player.js').then((m) => (window.__a = m.audio)), false)`, 'el audio', t0)));
  await js(`window.__lento.stalled = 0; window.__lento.waits = 0;`);
  await sleep(40000);
  const m = await js(`return window.__lento`);
  line('40 s de música', `${m.stalled ? s(m.stalled) + ' en silencio' : 'sin cortes'} (${m.waits} esperas del audio) · ${Math.round(bytes / 1024 / 40 * 8)} kb/s recibidos`);

  const title = await js(`return document.querySelector('#now').textContent`);
  t0 = Date.now();
  await js(`document.querySelector('#next').click()`);
  line('siguiente: cambia el título', s(await until(`document.querySelector('#now').textContent !== ${JSON.stringify(title)}`, 'el título nuevo', t0)));
  await js(`window.__from = window.__a.currentTime; window.__at = Date.now();`);
  // Vuelve a sonar: el audio avanza de corrido medio segundo después del cambio (o empezó de cero).
  line('siguiente: vuelve a sonar', s(await until(`!window.__a.paused && (window.__a.currentTime > window.__from + 0.5 || (window.__a.currentTime < window.__from && window.__a.currentTime > 0.5))`, 'el audio de la siguiente', t0)));

  t0 = Date.now();
  await js(`location.hash = '#/musica'`);
  line('volver a Inicio con música sonando', s(await until(`document.querySelector('#view .card')`, 'Inicio', t0)));

  const lt = await js(`return window.__lt || []`);
  line('tareas largas (traban la pantalla)', lt.length ? `${lt.length}, la peor de ${Math.round(Math.max(...lt))} ms, ${s(lt.reduce((x, y) => x + y, 0))} en total` : 'ninguna');

  // En pausa: que la recarga no comparta el enlace con el audio.
  await js(`if (!window.__a.paused) document.querySelector('#playpause').click()`);
  await sleep(3000);
  t0 = Date.now(); bytes = 0;
  await send('Page.reload');
  await sleep(300);
  line('recarga en caliente hasta Inicio', `${s(await until(`document.querySelector('#app') && !document.querySelector('#app').hidden && document.querySelector('#view .card')`, 'Inicio tras recargar', t0))} · ${kb(bytes)}`);
}

let failed = 0;
try {
  await send('Page.enable');
  await send('Network.enable');
  await send('Page.addScriptToEvaluateOnNewDocument', { source: `navigator.wakeLock?.request('screen').catch(() => {}); /* que el celular no apague la pantalla a media prueba */ window.__lt = []; try { new PerformanceObserver((l) => { for (const e of l.getEntries()) window.__lt.push(e.duration); }).observe({ type: 'longtask', buffered: true }); } catch {}` });
  if (!adbSerial) await send('Emulation.setDeviceMetricsOverride', { width: 390, height: 844, deviceScaleFactor: 2, mobile: true });
  for (const p of PROFILES) {
    try { await run(p); } catch (e) { failed++; console.log(`  FALLA: ${e.message}`); }
  }
} finally {
  prof = PROFILES[0];
  await send('Emulation.setCPUThrottlingRate', { rate: 1 }).catch(() => {});
  await send('Storage.clearDataForOrigin', { origin: base.slice(0, -1), storageTypes: 'all' }).catch(() => {});
  if (adbSerial) {
    await fetch(`${cdp}/json/close/${tab.id}`).catch(() => {});
    try { adb('reverse', '--remove', `tcp:${PORT}`); adb('forward', '--remove', 'tcp:9335'); } catch {}
  }
  ws.close();
  chrome?.kill();
  server.close();
  await sleep(300);
  rmSync(profile, { recursive: true, force: true });
}
process.exit(failed ? 1 : 0);
