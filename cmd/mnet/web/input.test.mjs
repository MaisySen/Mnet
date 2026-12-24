// Run by TestWebPageInput (web_input_test.go), or: node --test cmd/mnet/web/input.test.mjs
import {test} from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';

// A copy with a module's name: .js files are modules in a browser because the
// page says so, and Node 20 asks for more than that.
const source = readFileSync(new URL('./input.js', import.meta.url), 'utf8');
const {fit, toPicture, Pointer, Keyboard, KEYS, hint, mouse, typed, pressed, codecOf, MOVE_MS, HELD_MS, MOST_TEXT} =
  await import('data:text/javascript;base64,' + Buffer.from(source).toString('base64'));

const phone = {press: 'live', cancel: true, size: true, wheel: -1, wheelAt: true, steps: 1, every: 320, text: true, keys: true, nav: true};
const computer = {press: 'live', cancel: true, right: true, hover: true, size: true, wheel: 1, wheelAt: true, steps: 10, text: true, keys: true, tab: true};
// What says nothing about itself: an older phone. Text without key names is no
// device's today, and still has its form.
const plain = {press: 'click', wheel: -1, wheelAt: true, steps: 1, every: 320};
const characters = {text: true, tab: true};
const whole = {...computer, shortcuts: true};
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

test('a mouse says that it is one before its first press, and a finger does not', () => {
  const press = (can, passes, before = () => {}) => {
    const {p, take} = pointer(can);
    before(p);
    take();
    p.down('left', 10, 10, 100, [], passes);
    p.up(10, 10, 110);
    return take().map(e => e.action + (e.button || ''));
  };
  assert.deepEqual(press(computer, true), ['move', 'downleft', 'upleft']);
  assert.deepEqual(press(computer, false), ['downleft', 'upleft'], 'a finger');
  assert.deepEqual(press(computer, true, p => p.move(5, 5, 0)), ['downleft', 'upleft'], 'it moved before');
  assert.deepEqual(press(computer, true, p => { p.move(5, 5, 0); p.allow(null); p.allow(computer); }), ['move', 'downleft', 'upleft'], 'a new grant');
  const tap = p => { p.down('left', 5, 5, 0); p.up(5, 5, 10); };
  assert.deepEqual(press(computer, true, tap), ['move', 'downleft', 'upleft'], 'a finger tapped before');
  assert.deepEqual(press(computer, true, p => { p.down('left', 5, 5, 0); p.move(30, 30, 50); p.up(30, 30, 90); }), ['move', 'downleft', 'upleft'], 'a finger drew before');
  assert.deepEqual(press(computer, true, p => { p.down('left', 5, 5, 0, [], true); p.up(5, 5, 10); }), ['downleft', 'upleft'], 'it said so already');
  assert.deepEqual(press(phone, true), ['downleft', 'upleft'], 'a phone has no mouse');
  assert.deepEqual(press(scoped, true), ['clickleft'], 'whole clicks');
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

test('modifiers go with a press, a click and the wheel, and with nothing else', () => {
  const {p, take} = pointer(whole);
  p.down('left', 10, 10, 0, ['ctrl']);
  p.move(40, 10, 50);
  p.up(50, 10, 100);
  p.down('left', 10, 10, 200);
  p.up(10, 10, 210);
  p.down('right', 10, 10, 300, ['shift']);
  p.cancel();
  p.wheel(0, 100, 0, 10, 10, 400, ['ctrl']);
  p.wheel(0, 100, 0, 10, 10, 401);
  assert.deepEqual(take().map(e => e.action + (e.mods ? ' ' + e.mods.join('+') : '')),
    ['down ctrl', 'move', 'up', 'down', 'up', 'down shift', 'up', 'scroll ctrl', 'scroll']);
  p.down('left', 10, 10, 500, []);
  assert.ok(!('mods' in take()[0]), 'none is left out');
  const clicks = pointer({...whole, press: 'click'});
  clicks.p.down('left', 10, 10, 0, ['ctrl', 'shift']);
  clicks.p.up(10, 10, 10);
  assert.deepEqual(clicks.take().map(e => [e.action, e.mods]), [['click', ['ctrl', 'shift']]]);
});

test('a device without shortcuts hears of no modifier with the mouse', () => {
  for (const can of [phone, computer, plain, scoped]) {
    const {p, take} = pointer(can);
    p.down('left', 10, 10, 0, ['ctrl']);
    p.up(10, 10, 10);
    p.wheel(0, 100, 0, 10, 10, 1000, ['shift']);
    const sent = take();
    assert.ok(sent.length >= 2 && sent.every(e => !('mods' in e)));
  }
});

test('the wheel with modifiers: what is left of a turn does not carry over, and Shift turns it', () => {
  const {p, take} = pointer(whole);
  const turns = () => take().map(e => [e.dx || 0, e.dy || 0, ...e.mods || []]);
  p.wheel(0, 60, 0, 10, 10, 0);
  p.wheel(0, 60, 0, 10, 10, 1, ['ctrl']);
  assert.deepEqual(turns(), []);
  p.wheel(0, 60, 0, 10, 10, 2, ['ctrl']);
  assert.deepEqual(turns(), [[0, 1, 'ctrl']]);
  // Browsers turn the wheel sideways themselves with Shift, or do not.
  p.wheel(100, 0, 0, 10, 10, 3, ['shift']);
  p.wheel(0, 100, 0, 10, 10, 4, ['shift']);
  p.wheel(-100, 0, 0, 10, 10, 5, ['ctrl', 'shift']);
  p.wheel(100, 0, 0, 10, 10, 6);
  p.wheel(100, 0, 0, 10, 10, 7, ['ctrl']);
  assert.deepEqual(turns(), [[0, 1, 'shift'], [0, 1, 'shift'], [0, -1, 'ctrl', 'shift'], [1, 0], [1, 0, 'ctrl']]);
  // Where Shift is not told of, the wheel stays as the browser says it.
  const old = pointer(computer);
  old.p.wheel(100, 0, 0, 10, 10, 0, ['shift']);
  assert.deepEqual(old.take().map(e => [e.dx, e.dy]), [[1, undefined]]);
});

// A mouse event: the button and the modifiers, as in board.
const event = (button, mods, altgr = mods.includes('g')) => ({button, ctrlKey: mods.includes('c'), altKey: mods.includes('a'), shiftKey: mods.includes('s'), metaKey: mods.includes('m'),
  getModifierState: m => m === 'AltGraph' && altgr});

test('the button and the modifiers of a mouse event', () => {
  for (const [button, mods, mac, want] of [
    [0, '', false, ['left']],
    [1, 'c', false, ['middle', 'ctrl']],
    [2, 'cas', false, ['right', 'ctrl', 'alt', 'shift']],
    [0, 'm', false, ['left']], // the Windows key is never held there
    [0, 'cag', false, ['left']], // AltGr is no Ctrl and Alt
    [0, 'cags', false, ['left', 'shift']],
    [3, 'c', false, [undefined, 'ctrl']],
    [0, 'm', true, ['left', 'ctrl']],
    [0, 'ms', true, ['left', 'ctrl', 'shift']],
    [0, 'a', true, ['left', 'alt']],
    [0, 'c', true, ['right']], // the right click of a Mac
    [2, 'c', true, ['right']], // as Firefox says it
    [0, 'cm', true, ['right', 'ctrl']],
    [0, 'cs', true, ['right', 'shift']],
    [1, 'c', true, ['middle', 'ctrl']],
    [2, 'm', true, ['right', 'ctrl']],
    [3, 'c', true, [undefined, 'ctrl']], // back and forward are no click
    [4, 'c', true, [undefined, 'ctrl']],
  ]) {
    const got = mouse(event(button, mods, mac ? mods.includes('a') : undefined), whole, mac);
    assert.deepEqual([got.button, ...got.mods], want, `${button} ${mods} ${mac}`);
  }
  // The wheel has no button, and keeps its Control: a pinch is said so too.
  const wheel = {...event(0, 'c'), button: 0, type: 'wheel'};
  assert.deepEqual(mouse(wheel, whole, true).mods, ['ctrl']);
  for (const can of [computer, phone, null]) assert.deepEqual(mouse(event(0, 'c'), can, true), {button: 'left', mods: []}, 'as before');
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

// A keyboard and what it sends. down and up take KeyboardEvent.key, its code
// and the modifiers that are down: c, a, s, m, and g for AltGr. Firefox on a
// Mac calls Option AltGr as well, always.
function board(can = whole, mac = false) {
  const out = [];
  const k = new Keyboard((e, late) => out.push(late ? {...e, late} : e), mac);
  k.allow(can);
  const event = (key, code, mods, more) => ({key, code, ctrlKey: mods.includes('c'), altKey: mods.includes('a'), shiftKey: mods.includes('s'), metaKey: mods.includes('m'),
    getModifierState: m => m === 'AltGraph' && (mods.includes('g') || mac && mods.includes('a')), repeat: false, isComposing: false, keyCode: 0, ...more});
  return {k, take: () => out.splice(0), down: (key, code = key, mods = '', more = {}) => k.down(event(key, code, mods, more)), up: (key, code = key, mods = '') => k.up(event(key, code, mods, {})),
    again: (key, code = key, mods = '') => k.down(event(key, code, mods, {repeat: true}))};
}
const press = (key, ...mods) => ({kind: 'key', key, mods});

test('a key goes down, repeats as the keyboard does, and goes up', () => {
  const {down, again, up, take} = board();
  assert.equal(down('ArrowLeft'), 'take');
  assert.equal(again('ArrowLeft'), 'take');
  assert.equal(up('ArrowLeft'), null);
  up('ArrowLeft');
  assert.deepEqual(take(), [{kind: 'key', key: 'left', action: 'down'}, {kind: 'key', key: 'left', action: 'down', repeat: true, late: true}, {kind: 'key', key: 'left', action: 'up'}]);
  for (const [key, name] of Object.entries(KEYS)) {
    down(key); up(key);
    assert.deepEqual(take(), [{kind: 'key', key: name, action: 'down'}, {kind: 'key', key: name, action: 'up'}]);
  }
  for (const key of ['Escape', 'Tab', 'Delete', 'PageUp', 'F1', 'F12']) assert.ok(KEYS[key], key);
});

test('letters are text, and shortcuts with a modifier', () => {
  const {down, again, take} = board();
  for (const mods of ['', 's']) for (const key of ['a', '1', ' ', '\u00e9']) assert.equal(down(key, 'KeyA', mods), null, key + mods);
  assert.equal(down('@', 'KeyQ', 'cag'), null, 'AltGr types');
  assert.deepEqual(take(), []);
  assert.equal(down('s', 'KeyS', 'c'), 'take');
  assert.equal(again('s', 'KeyS', 'c'), 'take');
  down('S', 'KeyS', 'cs'); down('f', 'KeyF', 'a'); down('e', 'KeyE', 'm'); down(' ', 'Space', 'c'); down('ArrowLeft', 'ArrowLeft', 's'); down('Tab', 'Tab', 's'); down('F4', 'F4', 'a');
  assert.deepEqual(take(), [press('s', 'ctrl'), {...press('s', 'ctrl'), repeat: true, late: true}, press('s', 'ctrl', 'shift'), press('f', 'alt'), press('e', 'meta'), press('space', 'ctrl'),
    press('left', 'shift'), press('tab', 'shift'), press('f4', 'alt')]);
  // A named key with AltGr is that key.
  down('Enter', 'Enter', 'cag');
  assert.deepEqual(take(), [{kind: 'key', key: 'enter', action: 'down'}]);
});

test('a shortcut is found on keyboards of other languages', () => {
  const {down, take} = board();
  down('\u044f', 'KeyZ', 'c'); // Russian
  down('z', 'KeyY', 'c'); // German: the letter counts, not the place
  down('!', 'Digit1', 'cs'); down('&', 'Digit1', 'c'); // French
  down('7', 'Numpad7', 'c');
  assert.deepEqual(take(), [press('z', 'ctrl'), press('z', 'ctrl'), press('1', 'ctrl', 'shift'), press('1', 'ctrl'), press('7', 'ctrl')]);
  for (const [key, code] of [['*', 'BracketRight'], ['\u00fc', 'BracketLeft'], ['\u00f6', 'Semicolon'], ['#', 'Backslash'], ['F13', 'F13'], ['CapsLock', 'CapsLock'], ['Unidentified', 'KeyA'], ['constructor', '']]) assert.equal(down(key, code, 'c'), null, key);
  assert.deepEqual(take(), []);
});

test('a shortcut with a sign goes by its name, wherever the sign is', () => {
  const {down, again, take} = board();
  const names = {'-': 'minus', '=': 'equals', ',': 'comma', '.': 'period', '/': 'slash', '\\': 'backslash', ';': 'semicolon', "'": 'quote', '[': 'bracketleft', ']': 'bracketright', '`': 'backquote'};
  const places = ['Minus', 'Equal', 'Comma', 'Period', 'Slash', 'Backslash', 'Semicolon', 'Quote', 'BracketLeft', 'BracketRight', 'Backquote'];
  Object.entries(names).forEach(([sign, name], i) => {
    assert.equal(down(sign, places[i], 'c'), 'take', sign);
    assert.deepEqual(take(), [press(name, 'ctrl')]);
    assert.equal(down(sign, places[i]), null, 'typed');
  });
  // With Shift, US keyboards make another sign, and it is the first that counts.
  ['_', '+', '<', '>', '?', '|', ':', '"', '{', '}', '~'].forEach((sign, i) => {
    down(sign, places[i], 'cs');
    assert.deepEqual(take(), [sign === '+' ? press('plus', 'ctrl') : press(Object.values(names)[i], 'ctrl', 'shift')], sign);
    assert.equal(down(sign, places[i], 's'), null, 'typed');
  });
  for (const [key, code, mods, want] of [
    ['+', 'BracketRight', 'c', press('plus', 'ctrl')], // German: no Shift there
    ['-', 'Slash', 'c', press('minus', 'ctrl')],
    ['+', 'BracketRight', 'a', press('plus', 'alt')],
    ['/', 'Digit7', 'cs', press('slash', 'ctrl')], // the Shift made the sign
    ['=', 'Digit0', 'cs', press('equals', 'ctrl')],
    [';', 'Comma', 'cs', press('semicolon', 'ctrl')],
    ['-', 'Digit6', 'c', press('6', 'ctrl')], // French: Windows takes it for the digit too
    ['+', 'NumpadAdd', 'c', press('plus', 'ctrl')],
    ['-', 'NumpadSubtract', 'cs', press('minus', 'ctrl', 'shift')],
    ['-', 'Minus', 'cs', press('minus', 'ctrl', 'shift')], // some systems leave the Shift out of the sign
    ['.', 'Period', 'm', press('period', 'meta')],
    ['/', 'Slash', 'a', press('slash', 'alt')],
  ]) {
    assert.equal(down(key, code, mods), 'take', key);
    assert.deepEqual(take(), [want], key + ' at ' + code);
  }
  again(',', 'Comma', 'c');
  down(',', 'Comma', 'c'); again(',', 'Comma', 'c');
  assert.deepEqual(take(), [press('comma', 'ctrl'), {...press('comma', 'ctrl'), repeat: true, late: true}]);
  assert.equal(down('\\', 'Minus', 'cag'), null, 'AltGr types');
  assert.equal(down('>', 'IntlBackslash', 'cs'), null, 'a sign without a name');
});

test('on a Mac, Cmd goes with signs, and Option that makes one is no Alt', () => {
  const {down, take} = board(whole, true);
  down('-', 'Minus', 'm'); down('+', 'Equal', 'ms'); down('[', 'BracketLeft', 'm');
  assert.deepEqual(take(), [press('minus', 'ctrl'), press('plus', 'ctrl'), press('bracketleft', 'ctrl')]);
  down('[', 'Digit5', 'ma'); // a German Mac
  assert.deepEqual(take(), [press('bracketleft', 'ctrl')]);
  assert.equal(down('[', 'Digit5', 'a'), null, 'typed');
  down('-', 'Minus', 'ca');
  assert.deepEqual(take(), [press('minus', 'ctrl', 'alt')]);
});

test('on a Mac, Cmd is Ctrl there and Option types', () => {
  const {down, take} = board(whole, true);
  down('c', 'KeyC', 'm'); down('z', 'KeyZ', 'ms'); down('c', 'KeyC', 'c'); down('ArrowLeft', 'ArrowLeft', 'a');
  assert.deepEqual(take(), [press('c', 'ctrl'), press('z', 'ctrl', 'shift'), press('c', 'ctrl'), press('left', 'alt')]);
  assert.equal(down('@', 'KeyL', 'a'), null);
  assert.equal(down('1', 'Digit1', 'a'), null);
  down('\u0192', 'KeyF', 'am');
  down('\u0192', 'KeyF', 'ca');
  assert.deepEqual(take(), [press('f', 'ctrl', 'alt'), press('f', 'ctrl', 'alt')]);
  // Control, Option and Shift leave the picture on a Mac as well.
  const b = board(whole, true);
  b.down('Control', 'ControlLeft', 'c'); b.down('Alt', 'AltLeft', 'ca'); b.down('Shift', 'ShiftLeft', 'cas');
  assert.equal(b.up('Shift', 'ShiftLeft', 'ca'), 'leave');
});

test('Ctrl, Alt and Shift together leave the picture, and Esc does not', () => {
  const {down, up, again, take} = board();
  assert.equal(down('Escape'), 'take');
  up('Escape');
  take();
  const chord = () => { down('Control', 'ControlLeft', 'c'); down('Alt', 'AltLeft', 'ca'); down('Shift', 'ShiftLeft', 'cas'); };
  chord();
  assert.equal(up('Shift', 'ShiftLeft', 'ca'), 'leave');
  assert.equal(up('Alt', 'AltLeft', 'c'), null, 'once');
  // Linux gives Alt another name while Shift is down, and may not count it yet.
  down('Shift', 'ShiftLeft', 's'); down('Control', 'ControlLeft', 'cs'); down('Meta', 'AltLeft', 'cs');
  assert.equal(up('Control', 'ControlLeft', 'as'), 'leave');
  // Not when it was the beginning of a shortcut, or only two of them.
  chord();
  down('S', 'KeyS', 'cas');
  again('Shift', 'ShiftLeft', 'cas');
  assert.equal(up('Shift', 'ShiftLeft', 'ca'), null);
  down('Control', 'ControlLeft', 'c'); down('Shift', 'ShiftLeft', 'cs');
  assert.equal(up('Shift', 'ShiftLeft', 'c'), null);
  chord();
  assert.equal(up('s', 'KeyS', 'cas'), null, 'the lift of another key');
  // AltGr is Ctrl and Alt on Windows, and Shift goes with it to type.
  down('Shift', 'ShiftLeft', 'casg');
  assert.equal(up('Shift', 'ShiftLeft', 'cag'), null, 'AltGr');
  assert.deepEqual(take(), [press('s', 'ctrl', 'alt', 'shift')]);
});

test('a click or the wheel with Ctrl, Alt and Shift does not leave the picture', () => {
  const {k, down, up} = board();
  down('Control', 'ControlLeft', 'c'); down('Alt', 'AltLeft', 'ca'); down('Shift', 'ShiftLeft', 'cas');
  k.pointed();
  assert.equal(up('Shift', 'ShiftLeft', 'ca'), null);
});

test('Alt alone does not open the menu of this browser', () => {
  assert.equal(board().down('Alt', 'AltLeft', 'a'), 'take');
  assert.equal(board().down('AltGraph', 'AltRight', 'g'), null);
  assert.equal(board().down('Shift', 'ShiftLeft', 's'), null);
  assert.equal(board(computer).down('Alt', 'AltLeft', 'a'), null);
});

test('a held key is lifted before anything else goes', () => {
  const up = {kind: 'key', key: 'left', action: 'up'};
  for (const [what, act, then] of [
    ['another key', b => b.down('End'), [{kind: 'key', key: 'end', action: 'down'}]],
    ['a modifier', b => b.down('Shift', 'ShiftLeft', 's'), []],
    ['a letter', b => b.down('a', 'KeyA'), []],
    ['a shortcut', b => b.down('c', 'KeyC', 'c'), [press('c', 'ctrl')]],
    ['looking elsewhere', b => { b.k.cancel(); b.k.cancel(); }, []],
  ]) {
    const b = board();
    b.down('ArrowLeft');
    b.take();
    act(b);
    assert.deepEqual(b.take(), [up, ...then], what);
    b.up('ArrowLeft');
    assert.deepEqual(b.take(), [], what + ': once');
  }
});

test('a held key goes on after Shift, as another press', () => {
  const b = board();
  b.down('ArrowLeft');
  b.down('Shift', 'ShiftLeft', 's');
  b.again('ArrowLeft', 'ArrowLeft', 's');
  b.up('Shift', 'ShiftLeft', '');
  b.again('ArrowLeft');
  b.up('ArrowLeft');
  const held = action => ({kind: 'key', key: 'left', action});
  assert.deepEqual(b.take(), [held('down'), held('up'), {...press('left', 'shift'), repeat: true, late: true}, held('down'), held('up')]);
});

test('a key that went down elsewhere does nothing here', () => {
  const b = board();
  // The Enter that pressed a button of the page, still down.
  assert.equal(b.again('Enter'), 'take');
  assert.equal(b.again('Enter'), 'take');
  b.up('Enter');
  assert.deepEqual(b.take(), []);
  b.down('ArrowLeft');
  b.k.cancel();
  b.take();
  b.again('ArrowLeft');
  assert.deepEqual(b.take(), []);
});

test('a new grant starts with no key held, and sends nothing for the old one', () => {
  const b = board();
  b.down('ArrowLeft');
  b.take();
  b.k.allow(null);
  assert.equal(b.down('ArrowLeft'), null);
  b.k.allow(whole);
  b.up('ArrowLeft'); b.k.cancel();
  assert.deepEqual(b.take(), []);
});

test('the input method keeps its keys', () => {
  const b = board();
  for (const more of [{isComposing: true}, {keyCode: 229}]) assert.equal(b.down('Enter', 'Enter', '', more), null);
  assert.equal(b.down('Dead', 'KeyE', 'a'), null);
  assert.deepEqual(b.take(), []);
});

test('a device without shortcuts gets what it did before', () => {
  const b = board(computer);
  assert.equal(b.down('Enter'), 'take');
  b.up('Enter');
  b.down('Tab');
  assert.deepEqual(b.take(), [{kind: 'key', key: 'enter'}, {kind: 'key', text: '\t'}]);
  assert.equal(b.down('Escape'), 'leave');
  assert.equal(b.down('s', 'KeyS', 'c'), null);
  assert.equal(b.down('ArrowLeft'), null);
  assert.equal(b.down('Shift', 'ShiftLeft', 'cas'), null);
  assert.equal(b.up('Shift', 'ShiftLeft', 'ca'), null);
  assert.equal(board(null).down('Escape'), 'leave');
  assert.deepEqual(b.take(), []);
});

test('the page says how to leave, and what stays here', () => {
  assert.equal(hint(null), '');
  assert.match(hint(computer), /Esc leaves the picture/);
  assert.match(hint(scoped), /Only the pointer/);
  for (const mac of [false, true]) assert.doesNotMatch(hint(whole, mac), /Esc leaves the picture/);
  assert.match(hint(whole), /Press Ctrl\+Alt\+Shift together to leave/);
  assert.match(hint(whole), /Ctrl\+T.*Alt\+Tab.*Keys/);
  assert.match(hint(whole, true), /Press Control\+Option\+Shift together to leave/);
  assert.match(hint(whole, true), /Cmd works as Ctrl/);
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
