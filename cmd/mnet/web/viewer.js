// The page of `mnet session web`: it shows the units the server sends, and
// sends back what the person does. The rules for input are in input.js, the
// decoder is in screen.js; the other end of the socket is web_bridge.go.
import {fit, mouse, Pointer, Keyboard, hint, typed} from './input.js';
import {Screen, WATCH_MS} from './screen.js';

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

let socket = null, joined = false, over = false, peer = '';
let control = {state: 'unavailable', rev: 0, can: null, reason: ''};
let asked = false; // control was asked for on this page

const say = message => { if (socket?.readyState === WebSocket.OPEN) socket.send(JSON.stringify(message)); };
const send = (event, late) => {
  // Behind already: the next move says more, and a repeat says nothing new.
  if (late && socket.bufferedAmount > 4096) return;
  say({t: 'input', rev: control.rev, e: event});
};
const mac = /Mac|iPhone|iPad/.test(navigator.platform);
const pointer = new Pointer(send), keyboard = new Keyboard(send, mac);
const picture = new Picture(() => { place(); show(); });
const screen = new Screen(picture, say);
setInterval(() => screen.watch(), WATCH_MS);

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
  $('full').hidden = !viewing || !document.documentElement.requestFullscreen;
  $('nav').hidden = !can?.nav;
  $('menu').hidden = !can?.shortcuts;
  $('hint').textContent = hint(can, mac);
  $('foot').classList.toggle('empty', !can);
  // Read-only keeps a touch keyboard away where there is no typing.
  keys.readOnly = !can?.text;
  keys.tabIndex = can ? 0 : -1;
  const focused = document.activeElement;
  if (!can && focused === keys || !can?.shortcuts && focused?.closest('#menu, #more')) $('control').focus();
  if (!can?.shortcuts) menu(false);
}

function setControl(now) {
  const had = !!control.can;
  control = now;
  pointer.allow(now.can);
  keyboard.allow(now.can);
  wake();
  show();
  // They asked and got it: the picture is ready to be used.
  if (now.can && !had && asked && document.hasFocus() && [document.body, $('control')].includes(document.activeElement)) keys.focus();
}

function finish(text) {
  if (over) return;
  over = true;
  pointer.allow(null);
  keyboard.allow(null);
  menu(false);
  screen.drop();
  if (document.fullscreenElement) document.exitFullscreen();
  picture.clear();
  for (const id of ['control', 'menu', 'full', 'end', 'nav']) $(id).hidden = true;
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
const at = e => [e.clientX - box.left, e.clientY - box.top];
let held = null; // the pointer that is down

keys.addEventListener('pointerdown', e => {
  const {button, mods} = mouse(e, control.can, mac);
  if (!control.can || !e.isPrimary || !button) return;
  e.preventDefault();
  keyboard.pointed();
  keys.focus({preventScroll: true});
  if (pointer.down(button, ...at(e), performance.now(), mods, e.pointerType === 'mouse')) {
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
  // Ctrl and the wheel is this browser's zoom, unless the other computer takes it.
  if (!control.can || e.ctrlKey && !control.can.shortcuts) return;
  e.preventDefault();
  keyboard.pointed();
  pointer.wheel(e.deltaX, e.deltaY, e.deltaMode, ...at(e), performance.now(), mouse(e, control.can, mac).mods);
  wake();
}, {passive: false});

// Nothing stays pressed when the person looks elsewhere.
const letAllGo = () => { letGo(); keyboard.cancel(); };
keys.addEventListener('blur', () => { letAllGo(); keys.value = ''; });
addEventListener('blur', letAllGo);
document.addEventListener('visibilitychange', () => { if (document.hidden) letAllGo(); });
addEventListener('pagehide', () => { letAllGo(); socket?.close(1000); });

keys.addEventListener('keydown', e => {
  const does = keyboard.down(e);
  if (does) e.preventDefault();
  if (does === 'leave') $('control').focus();
});
keys.addEventListener('keyup', e => { if (keyboard.up(e) === 'leave') $('control').focus(); });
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
  else letAllGo();
  say({t: 'control', on});
});
// The keys that a browser keeps for itself.
function menu(open) {
  $('more').hidden = !open;
  $('menu').setAttribute('aria-expanded', open);
}
$('menu').addEventListener('click', () => {
  menu($('more').hidden);
  if (!$('more').hidden) $('more').querySelector('button').focus();
});
$('more').addEventListener('click', e => {
  const {key, mods} = e.target.dataset;
  if (!key) return;
  send({kind: 'key', key, ...mods && {mods: mods.split(' ')}}, false);
  menu(false);
  keys.focus(); // what they do next is on the other screen
});
$('actions').addEventListener('keydown', e => {
  if (e.key !== 'Escape' || $('more').hidden) return;
  e.preventDefault();
  menu(false);
  $('menu').focus();
});
for (const kind of ['focusin', 'pointerdown']) document.addEventListener(kind, e => { if (!e.target.closest('#menu, #more')) menu(false); });
$('nav').addEventListener('click', e => { if (e.target.dataset.nav) send({kind: 'nav', key: e.target.dataset.nav}, false); });
// The whole page, not the picture alone: who is viewed, whether control is on
// and the way to stop it stay in sight.
$('full').addEventListener('click', () => {
  if (document.fullscreenElement) document.exitFullscreen();
  else document.documentElement.requestFullscreen().then(() => { if (control.can) keys.focus(); }, () => {});
});
document.addEventListener('fullscreenchange', () => { $('full').textContent = document.fullscreenElement ? 'Leave full screen' : 'Full screen'; });
$('end').addEventListener('click', () => { letAllGo(); say({t: 'end'}); finish('You ended the session.'); });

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
