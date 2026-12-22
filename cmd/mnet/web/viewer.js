// The page of `mnet session web`: it shows the units the server sends, and
// sends back what the person does. The rules for input are in input.js; the
// other end of the socket is web_bridge.go.
import {fit, Pointer, typed, pressed, codecOf} from './input.js';

const $ = id => document.getElementById(id);
const stage = $('stage'), canvas = $('picture'), keys = $('keys');
const HEADER = 6, VIDEO = 1;

// Drawing: the newest picture only, once for each time the screen is drawn.
class Picture {
  constructor(onSize) {
    this.ctx = canvas.getContext('2d', {alpha: false});
    this.onSize = onSize;
    this.next = null; // {image, width, height}, not drawn yet
    this.width = this.height = 0;
    this.gone = false;
  }

  // Takes the image over and closes it.
  show(image, width, height) {
    if (this.gone) {
      image.close();
      return;
    }
    this.next?.image.close();
    if (!this.next) requestAnimationFrame(() => this.draw());
    this.next = {image, width, height};
  }

  // Nothing of the other screen stays when the session is over.
  clear() {
    this.gone = true;
    this.next?.image.close();
    this.next = null;
    this.width = this.height = canvas.width = canvas.height = 0;
    canvas.classList.remove('shown');
  }

  draw() {
    if (!this.next) return;
    const {image, width, height} = this.next;
    this.next = null;
    const resized = width !== this.width || height !== this.height;
    if (resized) {
      canvas.width = this.width = width;
      canvas.height = this.height = height;
    }
    this.ctx.drawImage(image, 0, 0, width, height);
    image.close();
    if (resized) this.onSize();
  }
}

// Decoding. Each unit is confirmed once the decoder has taken it, so that the
// server can tell when this page falls behind and drops what would only wait.
class Screen {
  constructor(picture, say) {
    this.picture = picture;
    this.say = say;
    this.decoder = null;
    this.setup = ''; // the parameter set the decoder was made for
    this.needKey = true;
    this.fed = []; // units in the decoder's queue
    this.drawFrom = 0; // video before this unit is under a still
    this.failures = 0; // in a row, with nothing decoded in between
    this.owed = 0; // units taken since something came out
    this.owedSince = 0;
    this.still = null; // the next picture to decode
    this.busy = false;
    setInterval(() => this.watch(), 500);
  }

  video(seq, key, data) {
    if (key) {
      const found = codecOf(data);
      if (found && (!this.decoder || found.sps !== this.setup)) this.configure(found);
      this.needKey = !this.decoder;
      if (this.drawFrom === Infinity) this.drawFrom = seq;
    }
    if (this.needKey) {
      this.say({t: 'ack', seq});
      return;
    }
    try {
      // The time only has to grow; it brings the unit's number back.
      this.decoder.decode(new EncodedVideoChunk({type: key ? 'key' : 'delta', timestamp: seq * 1000, data}));
    } catch {
      this.say({t: 'ack', seq});
      this.failed();
      return;
    }
    this.fed.push(seq);
    if (!this.owed++) this.owedSince = performance.now();
    this.confirm();
  }

  configure({codec, sps}) {
    const config = {codec, optimizeForLatency: true};
    // A decoder that failed twice may be the graphics card's: try without it.
    if (this.failures >= 2) config.hardwareAcceleration = 'prefer-software';
    try {
      if (!this.decoder) {
        const decoder = new VideoDecoder({
          output: frame => this.decoded(decoder, frame),
          error: () => { if (decoder === this.decoder) this.failed(); },
        });
        decoder.addEventListener('dequeue', () => { if (decoder === this.decoder) this.confirm(); });
        this.decoder = decoder;
      }
      this.decoder.configure(config);
      this.setup = sps;
    } catch {
      this.failed();
    }
  }

  decoded(decoder, frame) {
    if (decoder !== this.decoder) {
      frame.close();
      return;
    }
    this.failures = this.owed = 0;
    // A still shows until the next keyframe.
    if (frame.timestamp / 1000 < this.drawFrom) frame.close();
    else this.picture.show(frame, frame.displayWidth, frame.displayHeight);
  }

  confirm() {
    const taken = this.fed.splice(0, this.fed.length - this.decoder.decodeQueueSize);
    if (taken.length) this.say({t: 'ack', seq: taken.at(-1)});
  }

  drop() {
    try { if (this.decoder?.state !== 'closed') this.decoder?.close(); } catch { /* closed by itself */ }
    this.decoder = null;
    this.setup = '';
    this.needKey = true;
    this.owed = 0;
    if (this.fed.length) this.say({t: 'ack', seq: this.fed.at(-1)});
    this.fed = [];
  }

  // The decoder lost the picture: a new one starts at the next keyframe.
  failed() {
    this.drop();
    this.failures++;
    this.say({t: this.failures > 4 ? 'nodecode' : 'key'});
  }

  // A decoder that takes units and gives nothing back has failed too.
  watch() {
    if (this.owed >= 5 && performance.now() - this.owedSince > 2000) this.failed();
  }

  async image(seq, data) {
    if (this.still) this.say({t: 'ack', seq: this.still.seq}); // never decoded: a newer one is here
    this.still = {seq, data};
    this.drawFrom = Infinity;
    if (this.busy) return;
    this.busy = true;
    while (this.still) {
      const now = this.still;
      this.still = null;
      const bitmap = await createImageBitmap(new Blob([now.data], {type: 'image/jpeg'})).catch(() => null);
      this.say({t: 'ack', seq: now.seq});
      // Video may have gone on from a keyframe meanwhile.
      if (bitmap && this.drawFrom === Infinity) this.picture.show(bitmap, bitmap.width, bitmap.height);
      else bitmap?.close();
    }
    this.busy = false;
  }
}

let socket = null, joined = false, over = false, peer = '';
let control = {state: 'unavailable', rev: 0, can: null, reason: ''};
let asked = false; // control was asked for on this page

const say = message => { if (socket?.readyState === WebSocket.OPEN) socket.send(JSON.stringify(message)); };
const send = (event, move) => {
  // Behind already: the next move says more.
  if (move && socket.bufferedAmount > 4096) return;
  say({t: 'input', rev: control.rev, e: event});
};
const pointer = new Pointer(send);
const picture = new Picture(() => { place(); show(); });
const screen = new Screen(picture, say);

// Where the picture goes, and what the pointer is mapped through.
let box = {left: 0, top: 0};
function place() {
  box = stage.getBoundingClientRect();
  const geo = picture.width ? fit(stage.clientWidth, stage.clientHeight, picture.width, picture.height, devicePixelRatio) : null;
  if (geo) {
    canvas.style.left = geo.x + 'px';
    canvas.style.top = geo.y + 'px';
    canvas.style.width = geo.w + 'px';
    canvas.style.height = geo.h + 'px';
    canvas.classList.add('shown');
  }
  pointer.place(geo);
  wake();
}
new ResizeObserver(place).observe(stage);

// Words for the person. Over the picture there is no room for them, so they
// go in the bar then, and in the middle of the page otherwise.
function words(text, onPicture) {
  const [here, there] = onPicture ? [$('status'), $('notice')] : [$('notice'), $('status')];
  if (there.textContent) there.textContent = '';
  if (here.textContent !== text) here.textContent = text;
}

function sentence() {
  switch (control.state) {
    case 'allowed': return `You control ${peer}.`;
    case 'pending': return `Asking ${peer} for control. Someone there has to allow it.`;
    case 'paused': return `${peer} paused your control. You can still see the screen.`;
    case 'declined': return !asked ? `Viewing ${peer}.` : control.reason === 'host-setting' ? needsSetting() : `Viewing ${peer}. You do not have control.`;
    case 'revoked': return control.reason === 'host-setting' ? needsSetting() : `${peer} took control back. You can still see the screen.`;
    case 'available': return `Viewing ${peer}.`;
  }
  return `Viewing ${peer}. It offers no control.`;
}
const needsSetting = () => `Viewing ${peer}. For control, its owner has to turn on Mnet in that device's Accessibility settings.`;

function show() {
  if (over) return;
  const can = control.can, viewing = joined && picture.width > 0;
  if (viewing) words(sentence(), true);
  $('control').hidden = !viewing || control.state === 'unavailable';
  $('control').textContent = {pending: 'Cancel request', allowed: 'Stop control', paused: 'Stop control'}[control.state] || 'Ask for control';
  $('control').classList.toggle('main', !['pending', 'allowed', 'paused'].includes(control.state));
  $('full').hidden = !viewing || !stage.requestFullscreen;
  $('nav').hidden = !can?.nav;
  $('hint').textContent = !can ? '' : can.text
    ? 'Click the picture to type there. Esc leaves the picture. Shortcuts with Ctrl, Alt or Cmd stay on this computer.'
    : 'Only the pointer works there, not typing. Esc leaves the picture.';
  $('foot').classList.toggle('empty', !can);
  // Read-only keeps a touch keyboard away where there is no typing.
  keys.readOnly = !can?.text;
  keys.tabIndex = can ? 0 : -1;
  if (!can && document.activeElement === keys) $('control').focus();
}

function setControl(now) {
  const had = !!control.can;
  control = now;
  pointer.allow(now.can);
  wake();
  show();
  // They asked and got it: the picture is ready to be used.
  if (now.can && !had && asked && document.hasFocus() && [document.body, $('control')].includes(document.activeElement)) keys.focus();
}

function finish(text) {
  if (over) return;
  over = true;
  pointer.allow(null);
  screen.drop();
  if (document.fullscreenElement) document.exitFullscreen();
  picture.clear();
  for (const id of ['control', 'full', 'end', 'nav']) $(id).hidden = true;
  $('foot').classList.add('empty');
  keys.hidden = true;
  words(text + '\nYou can close this page.', false);
}

// Input. The field over the picture takes the pointer, and typing from any
// keyboard or input method; what is typed is sent and never stays in it.
let timer = 0;
function wake() {
  clearTimeout(timer);
  const at = pointer.nextAt;
  if (at !== Infinity) timer = setTimeout(() => { pointer.tick(performance.now()); wake(); }, Math.max(0, at - performance.now()));
}
const buttons = ['left', 'middle', 'right'];
const at = e => [e.clientX - box.left, e.clientY - box.top];
let held = null; // the pointer that is down

keys.addEventListener('pointerdown', e => {
  if (!control.can || !e.isPrimary || !buttons[e.button]) return;
  e.preventDefault();
  keys.focus({preventScroll: true});
  if (pointer.down(buttons[e.button], ...at(e), performance.now())) {
    held = e.pointerId;
    keys.setPointerCapture(held); // so that a drag goes on past the edge
  }
  wake();
});
keys.addEventListener('pointermove', e => {
  if (!e.isPrimary || !document.hasFocus()) return;
  pointer.move(...at(e), performance.now());
  wake();
});
keys.addEventListener('pointerup', e => {
  if (e.pointerId !== held) return;
  held = null;
  pointer.up(...at(e), performance.now());
  wake();
});
const letGo = () => { held = null; pointer.cancel(); wake(); };
keys.addEventListener('pointercancel', letGo);
keys.addEventListener('lostpointercapture', () => { if (held !== null) letGo(); });
for (const kind of ['mousedown', 'contextmenu', 'dragstart', 'auxclick']) keys.addEventListener(kind, e => { if (control.can) e.preventDefault(); });
keys.addEventListener('wheel', e => {
  if (!control.can || e.ctrlKey) return; // Ctrl and the wheel is this browser's zoom
  e.preventDefault();
  pointer.wheel(e.deltaX, e.deltaY, e.deltaMode, ...at(e), performance.now());
  wake();
}, {passive: false});

// Nothing stays pressed when the person looks elsewhere.
keys.addEventListener('blur', () => { letGo(); keys.value = ''; });
addEventListener('blur', letGo);
document.addEventListener('visibilitychange', () => { if (document.hidden) letGo(); });
addEventListener('pagehide', () => { letGo(); socket?.close(1000); });

keys.addEventListener('keydown', e => {
  const does = pressed(e, control.can);
  if (!does) return;
  e.preventDefault();
  if (does === 'leave') $('control').focus();
  else for (const event of does) send(event, false);
});
let composing = false;
function takeText() {
  if (composing) return;
  const text = keys.value;
  keys.value = '';
  if (text && control.can?.text) for (const event of typed(text, control.can)) send(event, false);
}
keys.addEventListener('compositionstart', () => { composing = true; });
keys.addEventListener('compositionend', () => { composing = false; takeText(); });
keys.addEventListener('input', takeText);
// Sharing the clipboard is not part of this.
keys.addEventListener('beforeinput', e => { if (['insertFromPaste', 'insertFromDrop'].includes(e.inputType)) e.preventDefault(); });

$('control').addEventListener('click', () => {
  const on = !['pending', 'allowed', 'paused'].includes(control.state);
  if (on) asked = true;
  else letGo();
  say({t: 'control', on});
});
$('nav').addEventListener('click', e => { if (e.target.dataset.nav) send({kind: 'nav', key: e.target.dataset.nav}, false); });
$('full').addEventListener('click', () => { stage.requestFullscreen().then(() => { if (control.can) keys.focus(); }, () => {}); });
$('end').addEventListener('click', () => { letGo(); say({t: 'end'}); finish('You ended the session.'); });

// Whether this browser decodes H.264 at full size. Only a page it trusts has
// VideoDecoder; one served on 127.0.0.1 is that.
async function decodes() {
  if (typeof VideoDecoder === 'undefined') return false;
  try {
    const config = {codec: 'avc1.640028', codedWidth: 1920, codedHeight: 1080, optimizeForLatency: true};
    return (await VideoDecoder.isConfigSupported(config)).supported === true;
  } catch {
    return false;
  }
}

function heard(data) {
  if (over) return;
  if (typeof data !== 'string') {
    const head = new DataView(data), seq = head.getUint32(2), body = new Uint8Array(data, HEADER);
    if (head.getUint8(0) === VIDEO) screen.video(seq, head.getUint8(1) === 1, body);
    else screen.image(seq, body);
    return;
  }
  const m = JSON.parse(data);
  switch (m.t) {
    case 'asking':
      peer = m.peer;
      $('who').textContent = peer;
      document.title = peer + ' - Mnet';
      keys.setAttribute('aria-label', 'Screen of ' + peer);
      $('end').hidden = false;
      words(`Asking ${peer}.\nSomeone there may have to allow it.`, false);
      break;
    case 'joined':
      joined = true;
      words(`Connected to ${peer}. Waiting for its screen.`, false);
      break;
    case 'control':
      setControl(m);
      break;
    case 'end':
      finish(m.text);
      break;
  }
}

async function start() {
  const token = location.hash.slice(1);
  // Out of the address bar, the history and any screenshot.
  history.replaceState(null, '', location.pathname);
  if (!/^[0-9a-f]{64}$/.test(token)) {
    finish('This page needs the address that mnet session web printed. Each address works once: run the command again for a new one.');
    return;
  }
  words('Connecting.', false);
  const video = await decodes();
  let opened = false;
  socket = new WebSocket(`ws://${location.host}/ws`, ['mnet-web-v1', token]);
  socket.binaryType = 'arraybuffer';
  socket.onopen = () => { opened = true; say({t: 'hello', video}); };
  socket.onmessage = e => heard(e.data);
  socket.onclose = () => finish(opened
    ? 'Mnet stopped on this computer, so the session is over.'
    : 'This address was used already, or is too old. Run mnet session web again for a new one.');
}
start();
