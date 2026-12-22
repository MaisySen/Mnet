// Run by TestWebPageInput (web_input_test.go), or: node --test cmd/mnet/web/input.test.mjs
import {test} from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';

// A copy with a module's name: .js files are modules in a browser because the
// page says so, and Node 20 asks for more than that.
const source = readFileSync(new URL('./input.js', import.meta.url), 'utf8');
const {fit, toPicture, Pointer, typed, pressed, codecOf, MOVE_MS, HELD_MS, MOST_TEXT} =
  await import('data:text/javascript;base64,' + Buffer.from(source).toString('base64'));

const phone = {press: 'live', cancel: true, size: true, wheel: -1, wheelAt: true, steps: 1, every: 320, text: true, keys: true, nav: true};
const computer = {press: 'live', cancel: true, right: true, hover: true, size: true, wheel: 1, wheelAt: true, steps: 10, text: true, keys: true, tab: true};
// What says nothing about itself: an older phone. Text without key names is no
// device's today, and still has its form.
const plain = {press: 'click', wheel: -1, wheelAt: true, steps: 1, every: 320};
const characters = {text: true, tab: true};
const scoped = {press: 'only', right: true, hover: true, wheel: 1, steps: 1};

function pointer(can, geo = fit(960, 540, 1920, 1080)) {
  const out = [];
  const p = new Pointer((e, move) => out.push(move ? {...e, dropped: 'ok'} : e));
  p.allow(can);
  p.place(geo);
  return {p, out, take: () => out.splice(0)};
}
const brief = events => events.map(e => [e.action, e.x, e.y].join(' '));

test('the picture is fitted in the middle, whichever side has bars', () => {
  assert.deepEqual(fit(1000, 540, 1920, 1080), {x: 20, y: 0, w: 960, h: 540, picW: 1920, picH: 1080});
  assert.deepEqual(fit(960, 640, 1920, 1080), {x: 0, y: 50, w: 960, h: 540, picW: 1920, picH: 1080});
  // A small phone picture fills the space too.
  assert.deepEqual(fit(400, 800, 200, 400), {x: 0, y: 0, w: 400, h: 800, picW: 200, picH: 400});
  for (const bad of [[0, 1, 1, 1], [1, 1, 0, 1], [NaN, 1, 1, 1]]) assert.equal(fit(...bad), null);
});

test('its edges are on whole pixels of the screen', () => {
  const g = fit(1537, 777, 1920, 1080, 1.25);
  for (const k of ['x', 'y', 'w', 'h']) assert.ok(Math.abs(g[k] * 1.25 - Math.round(g[k] * 1.25)) < 1e-9, k);
  // At 1.5 device pixels to one of the page's, 1920 by 1080 is shown as it is.
  assert.deepEqual(fit(1280, 720, 1920, 1080, 1.5), {x: 0, y: 0, w: 1280, h: 720, picW: 1920, picH: 1080});
});

test('a point lands on the pixel under it, and stays on the picture', () => {
  const g = fit(1000, 540, 1920, 1080);
  assert.deepEqual(toPicture(g, 20, 0), {x: 0, y: 0, inside: true});
  assert.deepEqual(toPicture(g, 500, 270), {x: 960, y: 540, inside: true});
  assert.deepEqual(toPicture(g, 979.9, 539.9), {x: 1919, y: 1079, inside: true});
  assert.deepEqual(toPicture(g, 19, 10), {x: 0, y: 20, inside: false});
  assert.deepEqual(toPicture(g, 5000, 5000), {x: 1919, y: 1079, inside: false});
  assert.equal(toPicture(g, NaN, 1), null);
});

test('a phone gets a finger exactly as the phones send it', () => {
  const {p, take} = pointer(phone, fit(540, 1170, 1080, 2340));
  assert.equal(p.down('left', 100, 200, 0), true);
  assert.deepEqual(take(), [{kind: 'pointer', action: 'down', x: 200, y: 400, button: 'left', fw: 1080, fh: 2340}]);
  p.move(110, 200, 5);
  assert.deepEqual(take(), [], 'too soon');
  assert.equal(p.nextAt, MOVE_MS);
  p.move(120, 200, 9);
  p.tick(MOVE_MS);
  assert.deepEqual(take(), [{kind: 'pointer', action: 'move', x: 240, y: 400, button: 'left', fw: 1080, fh: 2340, dropped: 'ok'}], 'the newest point');
  p.up(130, 210, 20);
  assert.deepEqual(take(), [{kind: 'pointer', action: 'up', x: 260, y: 420, button: 'left', fw: 1080, fh: 2340}]);
  assert.equal(p.nextAt, Infinity);
});

test('a phone hears nothing of a mouse that only passes, or of its other buttons', () => {
  const {p, take} = pointer(phone);
  p.move(10, 10, 100);
  assert.equal(p.down('right', 10, 10, 200), false);
  assert.equal(p.down('middle', 10, 10, 200), false);
  assert.deepEqual(take(), []);
});

test('a still button says where it is each second', () => {
  const {p, take} = pointer(computer);
  p.down('left', 10, 10, 0);
  take();
  p.tick(HELD_MS - 1);
  assert.deepEqual(take(), []);
  assert.equal(p.nextAt, HELD_MS);
  p.tick(HELD_MS);
  assert.deepEqual(brief(take()), ['move 20 20']);
  assert.equal(p.nextAt, 2 * HELD_MS);
});

test('letting go never leaves a button down', () => {
  for (const [can, button, want] of [[phone, 'left', 'cancel'], [computer, 'left', 'cancel'], [computer, 'right', 'up'], [plain, 'left', 'up']]) {
    const {p, take} = pointer(can);
    p.down(button, 10, 10, 0);
    p.move(40, 40, 50);
    p.tick(100);
    take();
    p.cancel();
    const [e, ...more] = take();
    assert.deepEqual([e.action, e.button, e.x, e.y, more.length], [want, button, 80, 80, 0]);
    p.up(50, 50, 60);
    p.cancel();
    p.tick(5000);
    assert.deepEqual(take(), [], 'once');
  }
});

test('a picture that moves or changes size lets go against the old one', () => {
  const {p, take} = pointer(phone);
  p.down('left', 10, 10, 0);
  take();
  p.place(fit(960, 540, 1920, 1080));
  assert.deepEqual(take(), [], 'the same place');
  p.place(fit(960, 540, 1080, 1920));
  const [e] = take();
  assert.deepEqual([e.action, e.fw, e.fh], ['cancel', 1920, 1080]);
  p.move(480, 200, 30);
  assert.deepEqual(take(), []);
});

test('a new grant starts with nothing held, and sends nothing made under the old one', () => {
  const {p, take} = pointer(computer);
  p.down('left', 10, 10, 0);
  p.move(20, 20, 1);
  take();
  p.allow(null);
  p.tick(100); p.up(20, 20, 100); p.cancel(); p.move(1, 1, 200);
  assert.equal(p.down('left', 10, 10, 300), false);
  p.allow(computer);
  p.tick(400);
  assert.deepEqual(take(), []);
});

test('a press beside the picture starts nothing, and a drag past its edge stays on it', () => {
  const {p, take} = pointer(computer, fit(1000, 540, 1920, 1080));
  assert.equal(p.down('left', 5, 5, 0), false);
  p.move(5, 5, 0);
  assert.deepEqual(take(), []);
  p.down('left', 30, 5, 10);
  p.move(-50, 5000, 100);
  p.up(-50, 5000, 110);
  assert.deepEqual(brief(take()), ['down 20 10', 'move 0 1079', 'up 0 1079']);
});

test('one button at a time', () => {
  const {p, take} = pointer(computer);
  p.down('left', 10, 10, 0);
  assert.equal(p.down('right', 10, 10, 5), false);
  p.up(10, 10, 9);
  assert.deepEqual(take().map(e => e.action + e.button), ['downleft', 'upleft']);
});

test('a device that says nothing about itself gets whole clicks, and a button once it drags', () => {
  const {p, take} = pointer(plain);
  p.down('left', 10, 10, 0);
  p.move(12, 12, 30);
  assert.deepEqual(take(), []);
  p.up(12, 12, 60);
  assert.deepEqual(take(), [{kind: 'pointer', action: 'click', x: 20, y: 20, button: 'left'}]);
  p.down('left', 10, 10, 100);
  p.move(100, 10, 200);
  p.tick(300);
  p.up(110, 10, 400);
  assert.deepEqual(brief(take()), ['down 20 20', 'move 200 20', 'up 220 20']);
  p.down('left', 10, 10, 500);
  p.cancel();
  assert.deepEqual(take(), []);
});

test('pointer permission alone gets moves, clicks and single notches, nothing else', () => {
  const {p, take} = pointer(scoped);
  p.move(10, 10, 0);
  p.down('right', 10, 10, 20);
  p.up(10, 10, 40);
  p.wheel(0, 200, 0, 10, 10, 50);
  assert.deepEqual(take(), [
    {kind: 'pointer', action: 'move', x: 20, y: 20, dropped: 'ok'},
    {kind: 'pointer', action: 'click', x: 20, y: 20, button: 'right'},
    {kind: 'pointer', action: 'scroll', dy: 1}, {kind: 'pointer', action: 'scroll', dy: 1}]);
  p.down('left', 10, 10, 60);
  p.move(100, 100, 80);
  p.up(100, 100, 90);
  assert.deepEqual(take(), [], 'a drag is not a click');
});

test('moves are at most sixty a second and the last one always goes', () => {
  const {p, take} = pointer(computer);
  for (let t = 0; t <= 1000; t++) { p.move(t / 2, 10, t); if (t >= p.nextAt) p.tick(t); }
  p.tick(2000);
  const sent = take();
  assert.ok(sent.length > 50 && sent.length <= 60, sent.length + ' moves');
  assert.equal(sent.at(-1).x, 1000);
});

test('the wheel turns the right way on each kind of device', () => {
  const c = pointer(computer);
  c.p.wheel(0, 100, 0, 10, 10, 0);
  c.p.wheel(0, -300, 0, 10, 10, 1);
  c.p.wheel(100, 0, 0, 10, 10, 2);
  c.p.wheel(0, 3, 1, 10, 10, 3); // Firefox: three lines a notch
  c.p.wheel(0, 90000, 0, 10, 10, 4);
  assert.deepEqual(c.take().map(e => [e.dx || 0, e.dy || 0]), [[0, 1], [0, -3], [1, 0], [0, 1], [0, 10]]);
  // On a phone a negative scroll swipes up, which moves the content up.
  const f = pointer(phone);
  f.p.wheel(0, 100, 0, 10, 10, 0);
  assert.deepEqual(f.take(), [{kind: 'pointer', action: 'scroll', x: 20, y: 20, fw: 1920, fh: 1080, dy: -1}]);
});

test('a touchpad adds up, and what is left of one way does not count for the other', () => {
  const {p, take} = pointer(computer);
  for (let i = 0; i < 25; i++) p.wheel(0, 10, 0, 10, 10, i);
  assert.equal(take().length, 2);
  p.wheel(0, -60, 0, 10, 10, 30);
  p.wheel(0, -60, 0, 10, 10, 31);
  assert.deepEqual(take().map(e => e.dy), [-1]);
});

test('a phone gets one swipe at a time, and few wait', () => {
  const {p, take} = pointer(phone);
  for (let i = 0; i < 20; i++) p.wheel(0, 100, 0, 10, 10, i);
  assert.equal(take().length, 1);
  let swipes = 0;
  for (let t = 20; t < 5000; t++) if (t >= p.nextAt) { p.tick(t); swipes += take().length; }
  assert.equal(swipes, 3);
  p.wheel(0, 100, 0, 10, 10, 6000); p.wheel(0, 100, 0, 10, 10, 6001);
  take();
  p.down('left', 10, 10, 6002);
  take();
  p.wheel(0, 100, 0, 10, 10, 6003);
  assert.deepEqual(take(), [], 'never under a finger');
});

test('typed text goes in the form the device takes', () => {
  assert.deepEqual(typed('h\u00e9llo\r\n\u{1F600}\n', phone), [{kind: 'key', text: 'h\u00e9llo'}, {kind: 'key', key: 'enter'}, {kind: 'key', text: '\u{1F600}'}, {kind: 'key', key: 'enter'}]);
  assert.deepEqual(typed('a\nb', characters), [{kind: 'key', text: 'a'}, {kind: 'key', text: '\n'}, {kind: 'key', text: 'b'}]);
  assert.deepEqual(typed('\x00\x1b\x7f\x85', phone), []);
  const long = typed('x' + '\u{1F600}'.repeat(MOST_TEXT), phone);
  assert.ok(long.every(e => e.text.length <= MOST_TEXT && e.text.isWellFormed()));
  assert.equal(long.map(e => e.text).join('').length, 1 + 2 * MOST_TEXT);
});

test('keys: what is sent, what leaves the picture and what stays with the browser', () => {
  const key = (k, more = {}) => ({key: k, getModifierState: m => m === 'AltGraph' && !!more.altgr, ...more});
  assert.deepEqual(pressed(key('Enter'), phone), [{kind: 'key', key: 'enter'}]);
  assert.deepEqual(pressed(key('Backspace'), phone), [{kind: 'key', key: 'backspace'}]);
  assert.deepEqual(pressed(key('Backspace'), characters), [{kind: 'key', text: '\b'}]);
  assert.deepEqual(pressed(key('Tab'), computer), [{kind: 'key', text: '\t'}]);
  assert.equal(pressed(key('Tab', {shiftKey: true}), computer), null);
  assert.equal(pressed(key('Tab'), phone), null);
  assert.equal(pressed(key('Escape'), computer), 'leave');
  assert.equal(pressed(key('Escape'), null), 'leave');
  assert.equal(pressed(key('Enter'), scoped), null, 'no typing under pointer permission');
  assert.equal(pressed(key('Enter', {ctrlKey: true}), computer), null);
  assert.equal(pressed(key('Enter', {ctrlKey: true, altKey: true, altgr: true}), computer).length, 1);
  assert.equal(pressed(key('Escape', {isComposing: true}), computer), null, 'the input method has it');
});

test('the codec comes from the parameter set', () => {
  const unit = Uint8Array.from([0, 0, 0, 1, 9, 16, 0, 0, 0, 1, 0x67, 0x64, 0x00, 0x2a, 0xac, 0xd9, 0, 0, 1, 0x68, 1, 2]);
  assert.deepEqual(codecOf(unit), {codec: 'avc1.64002a', sps: '6764002aacd9'});
  assert.equal(codecOf(Uint8Array.from([0, 0, 1, 0x65, 1, 2, 3, 4, 5])), null);
  assert.equal(codecOf(new Uint8Array(0)), null);
});

test('a key the input method took does nothing', () => {
  // Safari ends the composition first, so only the old code number tells.
  for (const key of ['Enter', 'Backspace', 'Escape', 'Tab']) assert.equal(pressed({key, isComposing: false, keyCode: 229}, phone), null);
  assert.deepEqual(pressed({key: 'Enter', keyCode: 13}, phone), [{kind: 'key', key: 'enter'}]);
});

test('a point belongs to the pixel it is in, not to the nearest corner', () => {
  const geo = fit(100, 100, 100, 100);
  assert.deepEqual(toPicture(geo, 10.9, 20.1), {x: 10, y: 20, inside: true});
  assert.deepEqual(toPicture(geo, 99.9, 99.9), {x: 99, y: 99, inside: true});
  assert.equal(toPicture(geo, 100, 50).inside, false);
});
