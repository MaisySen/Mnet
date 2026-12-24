// Run by TestWebPageScreen in ../web_input_test.go, or: node --test
import {test} from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';

// The page's files are modules by their type on the server, not by a
// package.json, so older Node versions need them handed over as such.
const module = (file, change = s => s) => 'data:text/javascript,' + encodeURIComponent(change(readFileSync(new URL(file, import.meta.url), 'utf8')));
const {Screen, WATCH_MS} = await import(module('./screen.js', s => s.replace("'./input.js'", JSON.stringify(module('./input.js')))));

// A decoder that does as the test says: take moves units out of its queue,
// give brings pictures out.
let decoders;
class Decoder {
  constructor({output, error}) {
    Object.assign(this, {output, error, state: 'unconfigured', queue: [], inside: [], configs: [], heard: []});
    decoders.push(this);
  }
  addEventListener(kind, f) { assert.equal(kind, 'dequeue'); this.heard.push(f); }
  configure(config) {
    if (Decoder.refuses) throw new TypeError('unknown codec');
    this.state = 'configured';
    this.configs.push(config);
  }
  get decodeQueueSize() { return this.queue.length; }
  decode(chunk) {
    if (this.refuses) throw new Error('needs a key');
    this.queue.push(chunk);
  }
  take(n = this.queue.length) {
    this.inside.push(...this.queue.splice(0, n));
    for (const f of this.heard) f();
  }
  give(n = this.inside.length) { return this.inside.splice(0, n).map(c => { const f = frame(c.timestamp); this.output(f); return f; }); }
  close() {
    if (this.state === 'closed') throw new Error('closed twice');
    this.state = 'closed';
  }
  fail() { this.state = 'closed'; this.error(new Error('gone')); }
}
globalThis.VideoDecoder = Decoder;
globalThis.EncodedVideoChunk = class { constructor(c) { Object.assign(this, c); } };

const frame = timestamp => ({timestamp, displayWidth: 64, displayHeight: 48, closed: 0, close() { this.closed++; }});
const sps = level => new Uint8Array([0, 0, 0, 1, 0x67, 100, 0, level, 1, 2, 3, 0, 0, 0, 1, 0x65, 0x88]);
const BARE = new Uint8Array([0, 0, 0, 1, 0x65, 0x88]); // a key without its parameter set
const KEY = sps(42), DELTA = new Uint8Array([0, 0, 0, 1, 0x41, 0x9a]);
const settle = () => new Promise(r => setTimeout(r, 5));

function start() {
  decoders = [];
  Decoder.refuses = false;
  const said = [], shown = [];
  const screen = new Screen({show: (image, width, height) => shown.push({image, width, height})}, m => said.push(m));
  return {
    screen, said, shown,
    seqs: () => shown.map(s => s.image.timestamp / 1000),
    acks: () => said.filter(m => m.t === 'ack').map(m => m.seq),
    asks: () => said.filter(m => m.t !== 'ack' && m.t !== 'shown').map(m => m.t),
    told: () => said.filter(m => m.t === 'shown').length,
    watch: ms => { for (let t = 0; t < ms; t += WATCH_MS) screen.watch(); },
  };
}

test('units are decoded and confirmed once the decoder took them', () => {
  const p = start();
  p.screen.video(1, true, KEY);
  p.screen.video(2, false, DELTA);
  const [d] = decoders;
  assert.deepEqual(d.configs, [{codec: 'avc1.64002a', optimizeForLatency: true}]);
  assert.deepEqual(d.queue.map(c => c.type), ['key', 'delta']);
  assert.deepEqual(p.said, []); // both still wait in the decoder
  d.take(1);
  assert.deepEqual(p.acks(), [1]);
  d.take();
  assert.deepEqual(p.acks(), [1, 2]);
  const frames = d.give();
  assert.deepEqual(p.seqs(), [1, 2]);
  assert.deepEqual([p.shown[0].width, p.shown[0].height], [64, 48]);
  assert.deepEqual(frames.map(f => f.closed), [0, 0]); // the picture closes what it was given
});

test('the same decoder is set up again only for another parameter set', () => {
  const p = start();
  p.screen.video(1, true, KEY);
  p.screen.video(2, true, KEY);
  p.screen.video(3, true, sps(50));
  assert.equal(decoders.length, 1);
  assert.deepEqual(decoders[0].configs.map(c => c.codec), ['avc1.64002a', 'avc1.640032']);
});

test('nothing is decoded before a keyframe, and the server still hears of it', () => {
  const p = start();
  p.screen.video(1, false, DELTA);
  assert.equal(decoders.length, 0);
  assert.deepEqual(p.said, [{t: 'ack', seq: 1}]);
});

test('the first picture there is to draw is told, once', async () => {
  const p = start();
  p.screen.video(1, true, BARE);
  p.screen.video(2, false, DELTA);
  assert.equal(decoders.length, 0);
  assert.deepEqual(p.acks(), [1, 2]);
  p.screen.video(3, true, KEY);
  decoders[0].take();
  assert.equal(p.told(), 0); // taken is not shown
  decoders[0].give();
  assert.equal(p.told(), 1);
  p.screen.video(4, false, DELTA);
  decoders[0].take();
  decoders[0].give();
  const still = {width: 10, height: 20, closed: 0, close() { this.closed++; }};
  globalThis.createImageBitmap = async () => still;
  await p.screen.image(5, new Uint8Array(3));
  assert.equal(p.shown.length, 3);
  assert.equal(p.told(), 1);
  const q = start();
  await q.screen.image(1, new Uint8Array(3));
  assert.equal(q.told(), 1);
});

test('a failed decoder is replaced at the next keyframe', () => {
  const p = start();
  p.screen.video(1, true, KEY);
  p.screen.video(2, false, DELTA);
  const [old] = decoders;
  old.fail();
  assert.deepEqual(p.said, [{t: 'ack', seq: 2}, {t: 'key'}]);
  p.screen.video(3, false, DELTA);
  assert.deepEqual(p.acks(), [2, 3]);
  assert.equal(decoders.length, 1);
  p.screen.video(4, true, KEY);
  assert.equal(decoders.length, 2);
  // What the old one still says counts for nothing, and its frames are closed.
  const late = frame(2000);
  old.output(late);
  old.error(new Error('again'));
  assert.equal(late.closed, 1);
  assert.deepEqual(p.shown, []);
  assert.deepEqual(p.asks(), ['key']);
  decoders[1].take();
  decoders[1].give();
  assert.deepEqual(p.seqs(), [4]);
});

test('a unit the decoder refuses is a failure too', () => {
  const p = start();
  p.screen.video(1, true, KEY);
  decoders[0].refuses = true;
  p.screen.video(2, false, DELTA);
  assert.equal(decoders[0].state, 'closed');
  assert.deepEqual(p.asks(), ['key']);
  assert.ok(p.acks().includes(2));
});

test('after two failures without a picture the software decoder is tried, then it gives up', () => {
  const p = start();
  const setups = [];
  for (let n = 1; n <= 5; n++) {
    p.screen.video(n, true, KEY);
    setups.push(decoders.at(-1).configs[0].hardwareAcceleration);
    decoders.at(-1).fail();
  }
  assert.deepEqual(setups, [undefined, undefined, 'prefer-software', 'prefer-software', 'prefer-software']);
  assert.deepEqual(p.asks(), ['key', 'key', 'key', 'key', 'nodecode']);
});

test('a picture between failures starts the count again', () => {
  const p = start();
  for (let n = 1; n <= 8; n++) {
    p.screen.video(n, true, KEY);
    decoders.at(-1).take();
    decoders.at(-1).give();
    decoders.at(-1).fail();
  }
  assert.ok(p.asks().every(t => t === 'key'));
  assert.equal(decoders.at(-1).configs[0].hardwareAcceleration, undefined);
});

test('a browser that cannot set the decoder up says so in the end', () => {
  const p = start();
  Decoder.refuses = true;
  for (let n = 1; n <= 5; n++) p.screen.video(n, true, KEY);
  assert.deepEqual(p.asks(), ['key', 'key', 'key', 'key', 'nodecode']);
  assert.deepEqual(p.acks(), [1, 2, 3, 4, 5]);
});

test('a decoder that takes nothing has failed', () => {
  const p = start();
  // The server sends no more than four units that are not confirmed.
  p.screen.video(1, true, KEY);
  for (let n = 2; n <= 4; n++) p.screen.video(n, false, DELTA);
  p.watch(1500);
  assert.deepEqual(p.said, []);
  p.watch(1000);
  assert.equal(decoders[0].state, 'closed');
  assert.deepEqual(p.said, [{t: 'ack', seq: 4}, {t: 'key'}]);
});

test('a slow decoder that still takes units has not', () => {
  const p = start();
  p.screen.video(1, true, KEY);
  for (let n = 2; n <= 20; n++) {
    p.screen.video(n, false, DELTA);
    p.watch(1500);
    decoders[0].take(1);
    decoders[0].give();
  }
  assert.deepEqual(p.asks(), []);
  // Nor one that had nothing to do for a while.
  decoders[0].take();
  decoders[0].give();
  p.watch(10000);
  p.screen.video(21, false, DELTA);
  p.watch(1500);
  assert.deepEqual(p.asks(), []);
});

test('a decoder that takes units and shows nothing has failed', () => {
  const p = start();
  p.screen.video(1, true, KEY);
  for (let n = 2; n <= 5; n++) p.screen.video(n, false, DELTA);
  decoders[0].take();
  p.watch(1500);
  assert.deepEqual(p.asks(), []);
  p.watch(1000);
  assert.deepEqual(p.asks(), ['key']);
});

test('a still covers the video before it, until the next keyframe', async () => {
  const p = start();
  const still = {width: 10, height: 20, closed: 0, close() { this.closed++; }};
  globalThis.createImageBitmap = async () => still;
  p.screen.video(1, true, KEY);
  await p.screen.image(2, new Uint8Array(3));
  assert.deepEqual(p.shown, [{image: still, width: 10, height: 20}]);
  assert.deepEqual(p.acks(), [2]);
  const [d] = decoders;
  d.take();
  assert.deepEqual(d.give().map(f => f.closed), [1]); // older than the still
  p.screen.video(3, false, DELTA);
  d.take();
  assert.deepEqual(d.give().map(f => f.closed), [1]); // goes on from what is covered
  p.screen.video(4, true, KEY);
  d.take();
  d.give();
  assert.deepEqual(p.shown.slice(1).map(s => s.image.timestamp), [4000]);
});

test('of several stills only the newest is decoded, and one that video overtook is closed', async () => {
  const p = start();
  const made = [];
  globalThis.createImageBitmap = async blob => {
    const size = blob.size;
    await settle();
    made.push({size, closed: 0, close() { this.closed++; }});
    return made.at(-1);
  };
  const first = p.screen.image(1, new Uint8Array(1));
  p.screen.image(2, new Uint8Array(2));
  p.screen.image(3, new Uint8Array(3));
  await first;
  assert.deepEqual(made.map(m => m.size), [1, 3]);
  assert.deepEqual(p.acks().sort(), [1, 2, 3]);
  const last = p.screen.image(4, new Uint8Array(4));
  p.screen.video(5, true, KEY);
  await last;
  assert.equal(made.at(-1).closed, 1);
  assert.equal(p.shown.length, 2);
});

test('a still that cannot be read is confirmed and skipped', async () => {
  const p = start();
  globalThis.createImageBitmap = async () => { throw new Error('no picture'); };
  await p.screen.image(1, new Uint8Array(1));
  assert.deepEqual(p.said, [{t: 'ack', seq: 1}]);
  assert.deepEqual(p.shown, []);
});

test('drop closes the decoder once and leaves nothing unconfirmed', () => {
  const p = start();
  p.screen.video(1, true, KEY);
  p.screen.video(2, false, DELTA);
  p.screen.drop();
  p.screen.drop();
  assert.equal(decoders[0].state, 'closed');
  assert.deepEqual(p.said, [{t: 'ack', seq: 2}]);
});
