import { test } from 'node:test';
import assert from 'node:assert/strict';
import { downloadLinks } from '../web/links.js';

const urls = (text) => downloadLinks(text).map((l) => l.url);

test('downloadLinks: enlaces pegados, sin repetir y aunque lleguen sin separación', () => {
  assert.deepEqual(urls('bomba estéreo'), []);
  assert.deepEqual(urls('https://'), []);
  assert.deepEqual(urls('mira (https://a.example/1), y http://a.example/1'), ['https://a.example/1']);
  assert.deepEqual(urls('https://a.example/1?x=yhttps://b.example/2'), ['https://a.example/1?x=y', 'https://b.example/2']);
});
