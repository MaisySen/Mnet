// What the person does, as events for the other device. Nothing here touches
// the page or the network, so input.test.mjs can run it alone. What a device
// takes is said by the server ("can", see webAbilities in web_input.go).

// One move each 17 ms at most: 1/60 s, rounded up.
export const MOVE_MS = 17;
// A button held still says where it is again this often. Phones let go of a
// finger they have heard nothing of for two seconds, and so does the server.
export const HELD_MS = 1000;
// How far, in the page's pixels, a press may wander and still be a click.
const CLICK_PX = 5;
// One wheel notch in the page's pixels.
const NOTCH = 100;
// The most text one event types, in UTF-16 units: what phones take.
export const MOST_TEXT = 1000;

// Where a picture of picW by picH pixels is shown in a space of boxW by boxH:
// as large as fits, in the middle, on whole pixels of the screen (scale is
// devicePixelRatio), so that a picture shown at its own size stays sharp.
export function fit(boxW, boxH, picW, picH, scale = 1) {
  if (!(boxW > 0 && boxH > 0 && picW > 0 && picH > 0 && scale > 0)) return null;
  const by = Math.min(boxW / picW, boxH / picH);
  const whole = v => Math.round(v * scale) / scale;
  const w = Math.max(whole(picW * by), 1 / scale), h = Math.max(whole(picH * by), 1 / scale);
  return {x: whole((boxW - w) / 2), y: whole((boxH - h) / 2), w, h, picW, picH};
}

// A point of the space in the picture's own pixels, kept on the picture.
// inside says whether it was on it.
export function toPicture(geo, px, py) {
  const fx = (px - geo.x) / geo.w * geo.picW, fy = (py - geo.y) / geo.h * geo.picH;
  if (!Number.isFinite(fx) || !Number.isFinite(fy)) return null;
  return {
    x: Math.min(Math.max(Math.floor(fx), 0), geo.picW - 1),
    y: Math.min(Math.max(Math.floor(fy), 0), geo.picH - 1),
    inside: fx >= 0 && fy >= 0 && fx < geo.picW && fy < geo.picH,
  };
}

// The button of a mouse event and the modifiers that go with it, for a device
// that takes them. A Mac's Cmd is Ctrl there, and its Control+click is a right
// click and no more. The Windows key never goes with the mouse, and AltGr is no
// Ctrl and Alt.
export function mouse(e, can, mac) {
  const button = ['left', 'middle', 'right'][e.button];
  if (!can?.shortcuts) return {button, mods: []};
  const altgr = altGr(e, mac), right = mac && e.ctrlKey && e.type !== 'wheel' && !!button && button !== 'middle';
  const ctrl = e.ctrlKey && !altgr && !right || mac && e.metaKey;
  return {button: right ? 'right' : button, mods: [ctrl && 'ctrl', e.altKey && !altgr && 'alt', e.shiftKey && 'shift'].filter(Boolean)};
}

// AltGr is Ctrl and Alt together on Windows, and types characters. A Mac has
// none, though Firefox there says so of each Option.
const altGr = (e, mac) => !mac && !!e.getModifierState?.('AltGraph');

const sameGeo = (a, b) => a === b || !!a && !!b && ['x', 'y', 'w', 'h', 'picW', 'picH'].every(k => a[k] === b[k]);

// The mouse, or one finger or pen, on the picture. The caller gives the time
// in milliseconds and calls tick when nextAt says so. One button at a time:
// what is pressed while another is held starts nothing.
export class Pointer {
  // send(event, move): a move may be dropped by a line that is behind.
  constructor(send) {
    this.send = send;
    this.can = null;
    this.geo = null;
    this.forget();
  }

  // Nothing is held and nothing waits, without a word to the other device.
  forget() {
    this.held = null;
    this.at = null; // the last point sent
    this.hovered = false; // it has moved with no button held, as only a mouse does
    this.next = null; // the newest point, held back until its turn
    this.sentAt = -Infinity;
    this.wheelX = this.wheelY = 0;
    this.wheelMods = '';
    this.scrolls = 0;
    this.scrolledAt = -Infinity;
  }

  // What the other device takes under a new grant, or null without one.
  // Events made under the old grant are gone with it.
  allow(can) {
    this.forget();
    this.can = can;
  }

  // Where the picture is now. A button held on the old one lets go.
  place(geo) {
    if (sameGeo(geo, this.geo)) return;
    this.cancel();
    this.forget();
    this.geo = geo;
  }

  get ready() { return !!this.can && !!this.geo; }

  // mods are the modifiers of a press or a click. A drag has them until its
  // button lifts, without another word.
  event(action, at, button, move = false, mods = []) {
    const e = {kind: 'pointer', action, x: at.x, y: at.y};
    if (button) e.button = button;
    if (mods.length) e.mods = mods;
    if (this.can.size) { e.fw = this.geo.picW; e.fh = this.geo.picH; }
    this.send(e, move);
  }

  // False when it starts nothing. passes says that this is a mouse, which can
  // move with no button held, and not a finger or a pen.
  down(button, px, py, t, mods = [], passes = false) {
    if (!this.ready || this.held || !this.can.press || button !== 'left' && !this.can.right) return false;
    const at = toPicture(this.geo, px, py);
    if (!at?.inside) return false;
    this.next = null;
    // A computer takes a press for a finger's until a mouse has moved over the
    // picture, and waits to see what the finger does. The first press may come
    // before any move: one made while another window had the focus is not sent.
    if (passes && !this.hovered && this.can.press === 'live' && this.can.hover) {
      this.event('move', at);
      this.hovered = true;
    }
    this.held = {button, at, px, py, live: false, moved: false, mods: this.can.shortcuts ? mods : []};
    if (this.can.press === 'live') this.press(t);
    return true;
  }

  press(t) {
    this.held.live = true;
    this.event('down', this.held.at, this.held.button, false, this.held.mods);
    this.at = this.held.at;
    this.sentAt = t;
  }

  move(px, py, t) {
    if (!this.ready) return;
    const at = toPicture(this.geo, px, py), held = this.held;
    if (!at) return;
    if (held && !held.live) {
      if (Math.hypot(px - held.px, py - held.py) <= CLICK_PX) return;
      held.moved = true;
      // A device that takes whole clicks hears of a button only once it drags.
      if (this.can.press !== 'click') return;
      this.press(t);
    }
    if (!held && (!this.can.hover || !at.inside)) {
      this.next = null;
      return;
    }
    if (this.at && at.x === this.at.x && at.y === this.at.y) {
      this.next = null;
      return;
    }
    this.next = at;
    if (t - this.sentAt >= MOVE_MS) this.moveNow(t);
  }

  moveNow(t) {
    this.at = this.next;
    this.next = null;
    this.sentAt = t;
    this.hovered ||= !this.held;
    this.event('move', this.at, this.held?.button, true);
  }

  // The button lifts at this point, or on the picture's edge if it is off it.
  up(px, py, t) {
    const held = this.held;
    if (!held || !this.ready) return;
    const at = toPicture(this.geo, px, py) || this.next || held.at;
    this.held = this.next = null;
    this.sentAt = t;
    if (held.live) {
      this.event('up', at, held.button);
      this.at = at;
    } else if (!held.moved) {
      this.event('click', held.at, held.button, false, held.mods);
      this.at = held.at;
    }
  }

  // The button lets go where it was, without a click where the device can.
  cancel() {
    const held = this.held;
    this.held = this.next = null;
    this.scrolls = this.wheelX = this.wheelY = 0;
    if (held?.live) this.event(this.can.cancel && held.button === 'left' ? 'cancel' : 'up', this.at, held.button);
  }

  // A turn of the wheel, or two fingers on a touchpad. mode is WheelEvent's:
  // 0 pixels, 1 lines (three a notch), 2 pages.
  wheel(dx, dy, mode, px, py, t, mods = []) {
    if (!this.ready || !this.can.wheel || this.held) return;
    const at = toPicture(this.geo, px, py), by = mode === 1 ? NOTCH / 3 : mode === 2 ? NOTCH * 5 : 1;
    if (!at?.inside) return;
    if (!this.can.shortcuts) mods = [];
    // Many browsers turn the wheel sideways with Shift. The other device does
    // that itself.
    if (mods.includes('shift') && !dy) [dx, dy] = [0, dx];
    if (this.wheelMods !== mods.join()) this.wheelX = this.wheelY = 0;
    this.wheelMods = mods.join();
    // Turned round: what was left of the other way does not count.
    if (dy * this.wheelY < 0) this.wheelY = 0;
    if (dx * this.wheelX < 0) this.wheelX = 0;
    this.wheelY += dy * by;
    this.wheelX += dx * by;
    // A third of a notch away from whole counts, as 33.3 three times does.
    const y = Math.trunc(this.wheelY / NOTCH + Math.sign(this.wheelY) * 0.01), x = Math.trunc(this.wheelX / NOTCH + Math.sign(this.wheelX) * 0.01);
    this.wheelY -= y * NOTCH;
    this.wheelX -= x * NOTCH;
    if (this.can.every) {
      // A phone plays one swipe at a time, and a new one cuts it short.
      if (y * this.scrolls < 0) this.scrolls = 0;
      this.scrolls = Math.min(Math.max(this.scrolls + y, -3), 3);
      this.scrollAt = at;
      this.swipe(t);
      return;
    }
    if (this.can.steps > 1) {
      const most = v => Math.min(Math.max(v, -this.can.steps), this.can.steps);
      if (x || y) this.scroll(at, most(x), most(y), mods);
      return;
    }
    for (let n = Math.min(Math.abs(y), 5); n > 0; n--) this.scroll(at, 0, Math.sign(y));
  }

  swipe(t) {
    if (!this.scrolls || t - this.scrolledAt < this.can.every) return;
    this.scrolledAt = t;
    const way = Math.sign(this.scrolls);
    this.scrolls -= way;
    this.scroll(this.scrollAt, 0, way);
  }

  // y is above 0 for content that moves up, as the wheel turned towards the
  // person does; can.wheel is the sign the device has for that.
  scroll(at, x, y, mods = []) {
    const e = {kind: 'pointer', action: 'scroll'};
    if (this.can.wheelAt) { e.x = at.x; e.y = at.y; }
    if (this.can.size) { e.fw = this.geo.picW; e.fh = this.geo.picH; }
    if (x) e.dx = x;
    if (y) e.dy = y * this.can.wheel;
    if (mods.length) e.mods = mods;
    this.send(e, false);
  }

  // What is due by now.
  tick(t) {
    if (!this.ready) return;
    if (this.next) {
      if (t - this.sentAt >= MOVE_MS) this.moveNow(t);
    } else if (this.held?.live && t - this.sentAt >= HELD_MS) {
      this.sentAt = t;
      this.event('move', this.at, this.held.button, true);
    }
    if (this.scrolls) this.swipe(t);
  }

  // When tick is next needed, or Infinity.
  get nextAt() {
    let at = Infinity;
    if (this.next) at = this.sentAt + MOVE_MS;
    else if (this.held?.live) at = this.sentAt + HELD_MS;
    if (this.scrolls) at = Math.min(at, this.scrolledAt + this.can.every);
    return at;
  }
}

// Enter, Backspace or Tab: named keys where the device knows them, and
// characters where it does not.
const named = (can, key, char) => can.keys ? {kind: 'key', key} : {kind: 'key', text: char};

// Typed text as events: each line break is Enter, and the text between goes in
// parts the device takes at once, never splitting a character.
export function typed(text, can) {
  const events = [];
  let part = '';
  const flush = () => { if (part) events.push({kind: 'key', text: part}); part = ''; };
  for (const c of text.replace(/\r\n?/g, '\n')) {
    if (c === '\n') {
      flush();
      events.push(named(can, 'enter', '\n'));
      continue;
    }
    if (c < ' ' || c >= '\x7f' && c < '\xa0') continue;
    if (part.length + c.length > MOST_TEXT) flush();
    part += c;
  }
  flush();
  return events;
}

// 229 is a key that an input method took. Safari ends the composition before
// the Enter that accepts it, and says it in no other way.
const composing = e => e.isComposing || e.keyCode === 229 || e.key === 'Process' || e.key === 'Dead';

// What a key pressed on the picture does where the device takes no shortcuts:
// 'leave' the picture, events to send, or null to leave it to the browser,
// which turns letters into typed text and keeps its own shortcuts.
export function pressed(e, can) {
  if (composing(e)) return null;
  if (e.key === 'Escape') return 'leave';
  if (!can?.text) return null;
  // AltGr is Ctrl and Alt together on Windows, and types characters.
  if ((e.ctrlKey || e.altKey || e.metaKey) && !e.getModifierState?.('AltGraph')) return null;
  if (e.key === 'Enter') return [named(can, 'enter', '\n')];
  if (e.key === 'Backspace') return [named(can, 'backspace', '\b')];
  // Shift+Tab always moves on to the page's buttons.
  if (e.key === 'Tab' && !e.shiftKey && can.tab) return [{kind: 'key', text: '\t'}];
  return null;
}

// Keys by KeyboardEvent.key, with their names in internal/session/keys.go.
// What is missing here is in the page's Keys menu: no browser tells of it.
export const KEYS = {
  Enter: 'enter', Backspace: 'backspace', Tab: 'tab', Escape: 'escape', Insert: 'insert', Delete: 'delete',
  Home: 'home', End: 'end', PageUp: 'pageup', PageDown: 'pagedown', ArrowUp: 'up', ArrowDown: 'down', ArrowLeft: 'left', ArrowRight: 'right',
  ...Object.fromEntries(Array.from({length: 12}, (_, i) => ['F' + (i + 1), 'f' + (i + 1)])),
};

// The letter, digit or space of a shortcut, or '' for anything else.
function letter(e) {
  if (e.key === ' ') return 'space';
  if (e.key.length !== 1) return '';
  const c = e.key.toLowerCase();
  if (/^[a-z0-9]$/.test(c)) return c;
  // Shift makes another sign of a digit, and some keyboards have no Latin
  // letters. Then the place of the key says which one it is.
  const [, digit] = /^Digit(\d)$/.exec(e.code) || [], [, place] = /^Key([A-Z])$/.exec(e.code) || [];
  return digit || (place && c > '\x7f' ? place.toLowerCase() : '');
}

// Signs that go by name in a shortcut, and where a US keyboard has them: alone,
// and with Shift.
const SIGNS = {
  '+': 'plus', '-': 'minus', '=': 'equals', ',': 'comma', '.': 'period', '/': 'slash', '\\': 'backslash',
  ';': 'semicolon', '\'': 'quote', '[': 'bracketleft', ']': 'bracketright', '`': 'backquote',
};
const PLACES = {
  Minus: '-_', Equal: '=+', Comma: ',<', Period: '.>', Slash: '/?', Backslash: '\\|',
  Semicolon: ';:', Quote: '\'"', BracketLeft: '[{', BracketRight: ']}', Backquote: '`~',
};

// The sign of a shortcut, or null. The other computer finds it on its own
// keyboard, and presses Shift if it is needed there. own says that the
// modifiers held here did not make the sign, and count.
function sign(e) {
  const [alone, shifted] = PLACES[e.code] || '';
  if (Object.hasOwn(SIGNS, e.key)) return {key: SIGNS[e.key], own: e.key === alone || e.code.startsWith('Numpad')};
  return e.key === shifted ? {key: SIGNS[alone], own: true} : null;
}

const MODIFIERS = ['Control', 'Alt', 'Shift', 'Meta', 'AltGraph'];

// The keyboard on the picture, for a device that takes shortcuts: a key alone
// is held as long as the person holds it, one with modifiers goes whole, and
// letters stay typed text. For any other device it does what pressed says.
export class Keyboard {
  // send(event, late): a late event may be dropped by a line that is behind.
  // mac: this computer is a Mac, so Cmd is Ctrl for the other one.
  constructor(send, mac) {
    this.send = send;
    this.mac = mac;
    this.allow(null);
  }

  // What the other device takes under a new grant, or null without one.
  allow(can) {
    this.can = can;
    this.held = null; // {id, key}: the key that is down there
    this.forget();
  }

  forget() {
    this.last = ''; // the key pressed last on the picture; only that repeats
    this.leaving = false; // Ctrl, Alt and Shift are down, and nothing else was
  }

  lift() {
    const held = this.held;
    this.held = null;
    if (held) this.send({kind: 'key', key: held.key, action: 'up'}, false);
  }

  // The mouse was used: the modifiers were for that.
  pointed() { this.leaving = false; }

  // The person looks elsewhere: nothing stays down.
  cancel() {
    this.lift();
    this.forget();
  }

  // 'take' when the key is the other device's, 'leave' to leave the picture, or
  // null for the browser.
  down(e) {
    if (!this.can?.shortcuts) {
      const does = pressed(e, this.can);
      if (!Array.isArray(does)) return does;
      for (const event of does) this.send(event, false);
      return 'take';
    }
    if (composing(e)) return null;
    const altgr = altGr(e, this.mac);
    if (MODIFIERS.includes(e.key)) {
      this.lift();
      const down = (name, flag) => flag || e.code.startsWith(name);
      if (!e.repeat) this.leaving = !altgr && down('Control', e.ctrlKey) && down('Alt', e.altKey) && down('Shift', e.shiftKey);
      return e.key === 'Alt' ? 'take' : null; // or this browser opens its menu
    }
    this.leaving = false;
    const id = e.code || e.key, elsewhere = e.repeat && id !== this.last;
    if (!e.repeat) this.last = id;
    const ctrl = e.ctrlKey && !altgr || this.mac && e.metaKey, meta = !this.mac && e.metaKey;
    let alt = e.altKey && !altgr, shift = e.shiftKey;
    let key = Object.hasOwn(KEYS, e.key) ? KEYS[e.key] : '';
    // On a Mac, Option types characters as AltGr does.
    if (!key && (ctrl || meta || alt && !this.mac)) {
      const found = sign(e);
      // A digit's key without Shift is the digit, whatever is written on it.
      if (found && (shift || !e.code.startsWith('Digit') || alt && this.mac)) {
        key = found.key;
        if (!found.own) [shift, alt] = [false, alt && !this.mac];
      } else {
        key = letter(e);
      }
    }
    if (!key) {
      this.lift();
      return null;
    }
    if (elsewhere) return 'take'; // it may have pressed a button of this page
    const mods = [ctrl && 'ctrl', alt && 'alt', shift && 'shift', meta && 'meta'].filter(Boolean);
    if (mods.length) {
      this.lift();
      this.send({kind: 'key', key, mods, ...e.repeat && {repeat: true}}, e.repeat);
      return 'take';
    }
    const again = this.held?.id === id;
    if (!again) this.lift();
    this.held = {id, key};
    this.send({kind: 'key', key, action: 'down', ...again && {repeat: true}}, again);
    return 'take';
  }

  up(e) {
    if (MODIFIERS.includes(e.key)) {
      const leave = this.leaving;
      this.leaving = false;
      return leave ? 'leave' : null;
    }
    if (this.held?.id === (e.code || e.key)) this.lift();
    return null;
  }
}

// How the keyboard works on the picture, in words for the person.
export function hint(can, mac) {
  if (!can) return '';
  if (can.shortcuts) return 'Click the picture to type there. ' + (mac ? 'Cmd works as Ctrl. ' : '') + 'Most shortcuts go there too. This browser keeps some, such as '
    + (mac ? 'Cmd+T, Cmd+W and Cmd+Tab' : 'Ctrl+T, Ctrl+W and Alt+Tab') + ', and Esc in full screen: use Keys for those. Press '
    + (mac ? 'Control+Option+Shift' : 'Ctrl+Alt+Shift') + ' together to leave the picture.';
  return can.text
    ? 'Click the picture to type there. Esc leaves the picture. Shortcuts with Ctrl, Alt or Cmd stay on this computer.'
    : 'Only the pointer works there, not typing. Esc leaves the picture.';
}

// The codec of a keyframe, from its sequence parameter set, as WebCodecs names
// it ("avc1.64002a"), and the set itself, to notice when it changes. Null when
// the unit has none.
export function codecOf(unit) {
  for (let i = 0; i + 7 < unit.length; i++) {
    if (unit[i] !== 0 || unit[i + 1] !== 0 || unit[i + 2] !== 1 || (unit[i + 3] & 0x1f) !== 7) continue;
    let end = i + 4;
    while (end < unit.length && !(unit[end] === 0 && unit[end + 1] === 0 && unit[end + 2] <= 1)) end++;
    const hex = b => b.toString(16).padStart(2, '0');
    return {codec: 'avc1.' + hex(unit[i + 4]) + hex(unit[i + 5]) + hex(unit[i + 6]), sps: Array.from(unit.subarray(i + 3, end), hex).join('')};
  }
  return null;
}
