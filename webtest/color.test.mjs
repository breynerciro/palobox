// dominant (web/lib.js): el color de una carátula es el que más presencia tiene, no el promedio.
// lib.js usa document al cargar y no se puede importar aquí: se toma solo el texto de la función.
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const src = readFileSync(new URL('../web/lib.js', import.meta.url), 'utf8');
const dominant = new Function(`${src.slice(src.indexOf('const hue ='), src.indexOf('// coverColor:')).replace('export ', '')}; return dominant;`)();
const px = (...runs) => runs.flatMap(([n, r, g, b]) => Array.from({ length: n }, () => [r, g, b, 255]).flat());
const hue = (c) => +c.match(/hsl\((\d+)/)[1];

test('entre rojo y azul gana el que más hay, no el morado del promedio', () => {
  assert.equal(hue(dominant(px([40, 220, 30, 30], [24, 30, 40, 220]))), 0);
  assert.ok(Math.abs(hue(dominant(px([24, 220, 30, 30], [40, 30, 40, 220]))) - 237) < 5);
});

test('un detalle de color sobre fondo negro o blanco da ese color', () => {
  assert.ok(Math.abs(hue(dominant(px([58, 5, 5, 5], [6, 250, 210, 20]))) - 50) < 6);
  assert.match(dominant(px([58, 250, 250, 250], [6, 20, 160, 60])), /^hsl\(1\d\d [4-7]\d% 30%\)$/);
});

test('el rojo repartido a los dos lados de 0° no pierde contra un color con menos píxeles', () => {
  assert.ok([355, 356, 357, 358, 359, 0, 1, 2, 3, 4, 5].includes(hue(dominant(px([20, 220, 30, 60], [20, 220, 60, 30], [24, 30, 200, 60])))));
});

test('blanco y negro da gris, no un tono inventado', () => {
  assert.equal(dominant(px([20, 0, 0, 0], [24, 128, 126, 130], [20, 255, 255, 255])), 'hsl(0 0% 30%)');
  assert.equal(dominant(px([64, 12, 6, 6])), 'hsl(0 0% 30%)'); // casi negro con ruido de JPEG
});
