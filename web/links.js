// downloadLinks saca del texto los enlaces, sin repetir; cuáles sirven lo decide el servicio al pedirlos. Varios
// pegados de una vez pueden llegar sin separación (el campo quita los saltos de línea): cada https:// empieza otro.
export function downloadLinks(text) {
  const out = new Set();
  for (const chunk of text.split(/(?=https?:\/\/)/)) {
    if (!/^https?:\/\//.test(chunk)) continue;
    try { out.add(new URL(chunk.split(/\s/)[0].replace(/^http:/, 'https:').replace(/[)\].,;:!?'"»]+$/, '')).href); } catch {} // a medio escribir
  }
  return [...out].map((url) => ({ url }));
}
