// A QR-shaped picture drawn locally from a seed. It has the finder, timing
// and alignment patterns of a version 3 code so it reads as a QR code at a
// glance, but its data modules are pseudo-random: it does not scan and it
// carries no link, code or secret.

const QR_SIZE = 29;

function qrRandom(seedText) {
  let h = 2166136261;
  for (const ch of String(seedText)) h = Math.imul(h ^ ch.charCodeAt(0), 16777619);
  return () => {
    h = Math.imul(h ^ (h >>> 15), 2246822507);
    h = Math.imul(h ^ (h >>> 13), 3266489909);
    h ^= h >>> 16;
    return (h >>> 0) / 4294967296;
  };
}

function qrModules(seedText) {
  const n = QR_SIZE;
  const grid = Array.from({ length: n }, () => Array(n).fill(null));
  const put = (x, y, v) => { if (x >= 0 && y >= 0 && x < n && y < n) grid[y][x] = v; };
  const finder = (ox, oy) => {
    for (let y = -1; y <= 7; y++) for (let x = -1; x <= 7; x++) {
      const ring = Math.max(Math.abs(x - 3), Math.abs(y - 3));
      put(ox + x, oy + y, ring !== 2 && ring !== 4);
    }
  };
  finder(0, 0); finder(n - 7, 0); finder(0, n - 7);
  for (let i = 8; i < n - 8; i++) { put(i, 6, i % 2 === 0); put(6, i, i % 2 === 0); }
  for (let y = -2; y <= 2; y++) for (let x = -2; x <= 2; x++) put(22 + x, 22 + y, Math.max(Math.abs(x), Math.abs(y)) !== 1);
  // Leave the middle clear for the mark.
  const mid = (n - 1) / 2;
  const rand = qrRandom(seedText);
  for (let y = 0; y < n; y++) for (let x = 0; x < n; x++) {
    if (grid[y][x] !== null) continue;
    grid[y][x] = Math.abs(x - mid) <= 3.5 && Math.abs(y - mid) <= 3.5 ? false : rand() < 0.48;
  }
  return grid;
}

// The middle of a code shows whose screen it is on: the Multies mark on
// Multies' pages, Mnet's tile (brand/mnet/Mnet-Portal-Tile.svg) in Mnet.
export function qrSvg(seedText, label, brand = 'multies') {
  const grid = qrModules(seedText);
  const q = 3; // quiet zone
  const size = QR_SIZE + q * 2;
  let d = '';
  grid.forEach((row, y) => {
    let x = 0;
    while (x < row.length) {
      if (!row[x]) { x++; continue; }
      let run = 1;
      while (row[x + run]) run++;
      d += `M${x + q} ${y + q}h${run}v1h-${run}z`;
      x += run;
    }
  });
  const c = size / 2;
  return `<svg class="qr" viewBox="0 0 ${size} ${size}" role="img" aria-label="${label}" shape-rendering="crispEdges">`
    + `<rect width="${size}" height="${size}" rx="1.5" fill="#fff"/><path d="${d}" fill="#1d1d1f"/>`
    + (brand === 'mnet'
      ? `<g shape-rendering="geometricPrecision" transform="translate(${c - 3.2} ${c - 3.2}) scale(0.064)"><rect width="100" height="100" rx="22.5" fill="#1D1D1F"/><g transform="translate(50 50) scale(.72) translate(-50 -50)"><path d="M43 22 H27 Q20 22 20 29 V47" fill="none" stroke="#FFFFFF" stroke-width="15" stroke-linecap="round" stroke-linejoin="round"/><path d="M57 78 H73 Q80 78 80 71 V53" fill="none" stroke="#FFFFFF" stroke-width="15" stroke-linecap="round" stroke-linejoin="round"/><path d="M41 37 L59 50 L41 63" fill="none" stroke="#FF6A1A" stroke-width="13" stroke-linecap="round" stroke-linejoin="round"/></g></g></svg>`
      : `<g shape-rendering="geometricPrecision"><rect x="${c - 3.2}" y="${c - 3.2}" width="6.4" height="6.4" rx="1.6" fill="#1d1d1f"/>`
        + `<g transform="translate(${c - 2.3} ${c - 2.3}) scale(0.046)"><g transform="translate(0 0.75)"><polyline points="20,79 20,39 50,67 80,39 80,79" fill="none" stroke="#fff" stroke-width="21" stroke-linecap="round" stroke-linejoin="round"/><circle cx="50" cy="20" r="11" fill="#FF6A1A"/></g></g></g></svg>`);
}
