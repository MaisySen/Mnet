// Mnet for Multies: clickable design prototype.
// Draws Bidur's phone, Sam's phone and Multies on a computer from the model,
// and turns taps into model actions. Sample data only: nothing here signs in,
// joins a network, captures or controls a screen, or stores anything.
import { B, S, PHONES, COPY, CATALOG, DEFAULTS, FIXTURES, ANSWER_SECONDS, CODE_SECONDS, initial, step, phoneView, viewKey, homeGroups, multiesGroups, device, person, workspace, online, connected, canRemove, allowChoices, isMember, workspacesOf, codeState, activeSession, access, alwaysAllowedIn, alwaysOf, canBeUsed, canOffer, canView, canWiden, clockText, controlChoice, dayText, endOf, untilsFor, PERSON_DAYS, endText, grantFor, grantsOf, historyOf, isAdmin, isoDate, longDate, namedTo, needsSharingOn, noticesFor, rank, toId, toKind, validTo, visibleTo } from './model.mjs';
import { qrSvg } from './qr.mjs';

const PARAMS = new URLSearchParams(location.search);
const TIMERS_ON = PARAMS.get('timers') !== '0';
const NARROW = matchMedia('(max-width: 719.98px)');
const REDUCED = matchMedia('(prefers-reduced-motion: reduce)');
const SYSTEM_DARK = matchMedia('(prefers-color-scheme: dark)');

const ui = {
  opts: { ...DEFAULTS },
  log: [],
  world: initial(DEFAULTS),
  theme: PARAMS.get('theme') === 'dark' || (PARAMS.get('theme') !== 'light' && SYSTEM_DARK.matches) ? 'dark' : 'light',
  shown: B,
  companion: 'multies',
  answer: 'allow',
  search: { [B]: '', [S]: '' },
  lastTrigger: {},
  codeStart: new Map(),
};

// ---------- small helpers ----------

const esc = v => String(v ?? '').replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
const argAttr = arg => arg ? ` data-arg="${esc(JSON.stringify(arg))}"` : '';

function gearPath() {
  const pts = [];
  const teeth = 8, d = Math.PI * 2 / teeth;
  const at = (r, a) => `${(12 + r * Math.cos(a)).toFixed(2)} ${(12 + r * Math.sin(a)).toFixed(2)}`;
  for (let i = 0; i < teeth; i++) {
    const a = i * d - Math.PI / 2;
    pts.push(at(9.4, a - d * 0.16), at(9.4, a + d * 0.16), at(7.2, a + d * 0.3), at(7.2, a + d * 0.7));
  }
  return `<path d="M${pts.join('L')}Z"/><circle cx="12" cy="12" r="2.8"/>`;
}

const ICONS = {
  phone: '<rect x="7" y="2.75" width="10" height="18.5" rx="2.5"/><path d="M11 18.25h2"/>',
  tablet: '<rect x="4.5" y="3" width="15" height="18" rx="2.5"/><path d="M11 18h2"/>',
  laptop: '<rect x="5" y="5" width="14" height="10" rx="1.5"/><path d="M3 18.75h18"/>',
  desktop: '<rect x="3" y="4" width="18" height="12.5" rx="2"/><path d="M9 20.25h6M12 16.5v3.75"/>',
  chevronDown: '<path d="m7 10 5 5 5-5"/>',
  chevronRight: '<path d="m10 7 5 5-5 5"/>',
  back: '<path d="M19 12H5.5M11.5 18l-6-6 6-6"/>',
  close: '<path d="M6.5 6.5l11 11M17.5 6.5l-11 11"/>',
  settings: gearPath(),
  refresh: '<path d="M19.25 12.5a7.25 7.25 0 1 1-2.1-5.6"/><path d="M19.5 4.75v4.5H15"/>',
  search: '<circle cx="11" cy="11" r="6.25"/><path d="m19.5 19.5-3.9-3.9"/>',
  eye: '<path d="M2.75 12S6.2 5.75 12 5.75 21.25 12 21.25 12 17.8 18.25 12 18.25 2.75 12 2.75 12z"/><circle cx="12" cy="12" r="2.75"/>',
  copy: '<rect x="8.75" y="8.75" width="10.5" height="10.5" rx="2"/><path d="M15.25 8.75V6.5a1.75 1.75 0 0 0-1.75-1.75h-7A1.75 1.75 0 0 0 4.75 6.5v7a1.75 1.75 0 0 0 1.75 1.75h2.25"/>',
  info: '<circle cx="12" cy="12" r="8.75"/><path d="M12 11v5.25M12 7.75v.01"/>',
  cast: '<rect x="3" y="4" width="18" height="12.5" rx="2"/><path d="M12 13V7.75M9.5 10.25 12 7.75l2.5 2.5M8.5 20.25h7"/>',
  check: '<path d="m5 12.5 4.5 4.5L19 7.5"/>',
  plus: '<path d="M12 5.5v13M5.5 12h13"/>',
  wifiOff: '<path d="M3.5 3.5l17 17M12 19.25v.01M9 15.75a4.5 4.5 0 0 1 4.9-.9M5.75 12.25a9 9 0 0 1 3.4-2M18.25 12.25a9 9 0 0 0-2.6-1.75M2.5 8.75a14 14 0 0 1 3.75-2.4M21.5 8.75A14 14 0 0 0 10.75 5.3"/>',
  cloudOff: '<path d="M3.5 3.5l17 17"/><path d="M8.75 8.6A4.75 4.75 0 0 0 7 17.75h10.25M19.9 15.9A3.75 3.75 0 0 0 17 10h-.6a6.25 6.25 0 0 0-6.9-4.6"/>',
  battery: '<rect x="2.75" y="7.25" width="16" height="9.5" rx="2"/><path d="M21.25 10.75v2.5M6 10.25v3.5"/>',
  shield: '<path d="M12 3.25 5.25 6v5.5c0 4.2 2.9 7.75 6.75 9.25 3.85-1.5 6.75-5.05 6.75-9.25V6z"/><path d="m9.25 12 2 2 3.75-3.75"/>',
  key: '<circle cx="8" cy="15.5" r="3.75"/><path d="m10.75 12.75 8.5-8.5M16.25 7.25l2.25 2.25M14 9.5l1.75 1.75"/>',
  lock: '<rect x="5.25" y="10.5" width="13.5" height="9.75" rx="2"/><path d="M8.5 10.5V7.75a3.5 3.5 0 0 1 7 0v2.75"/>',
  pointer: '<path d="M6 4.5 18.5 10l-5.4 1.7-2.2 5.55z"/>',
  bell: '<path d="M6.25 16.25V11a5.75 5.75 0 0 1 11.5 0v5.25l1.5 1.75H4.75z"/><path d="M10 20.25a2.1 2.1 0 0 0 4 0"/>',
  link: '<path d="M10.25 13.75a3.75 3.75 0 0 0 5.3 0l3-3a3.75 3.75 0 0 0-5.3-5.3l-1 1"/><path d="M13.75 10.25a3.75 3.75 0 0 0-5.3 0l-3 3a3.75 3.75 0 0 0 5.3 5.3l1-1"/>',
  external: '<path d="M14 4.75h5.25V10M19.25 4.75 11 13M17.75 14v4.25a1.5 1.5 0 0 1-1.5 1.5H5.75a1.5 1.5 0 0 1-1.5-1.5V7.75a1.5 1.5 0 0 1 1.5-1.5H10"/>',
  signout: '<path d="M14.5 4.75h3.75a1.5 1.5 0 0 1 1.5 1.5v11.5a1.5 1.5 0 0 1-1.5 1.5H14.5M9.75 16.25 5.5 12l4.25-4.25M5.5 12h9.75"/>',
  pencil: '<path d="M4.75 19.25h3.5L19 8.5 15.5 5 4.75 15.75z"/>',
  sliders: '<path d="M4.5 7.5h9M18.5 7.5h1M4.5 16.5h3M12.5 16.5h7"/><circle cx="16" cy="7.5" r="2.25"/><circle cx="10" cy="16.5" r="2.25"/>',
  power: '<path d="M12 3.75v7.5"/><path d="M6.6 6.9a7.5 7.5 0 1 0 10.8 0"/>',
  qr: '<rect x="4" y="4" width="6.5" height="6.5" rx="1.25"/><rect x="13.5" y="4" width="6.5" height="6.5" rx="1.25"/><rect x="4" y="13.5" width="6.5" height="6.5" rx="1.25"/><path d="M13.5 13.5h2.5V16M20 13.5v.01M18 18h2v2M13.5 20h2.5"/>',
  trash: '<path d="M4.75 7h14.5M9.5 7V4.75h5V7M6.75 7l.9 12.25h8.7L17.25 7"/>',
  home: '<path d="M4.25 10.75 12 4.25l7.75 6.5v8.5a.75.75 0 0 1-.75.75h-4.25v-5.75h-5.5V20H5a.75.75 0 0 1-.75-.75z"/>',
  inbox: '<path d="M3.75 13.25h4.75l1.5 2.5h4l1.5-2.5h4.75"/><path d="M6 5.25h12l2.25 8v5a1.5 1.5 0 0 1-1.5 1.5H5.25a1.5 1.5 0 0 1-1.5-1.5v-5z"/>',
  tasks: '<rect x="4.25" y="4.25" width="15.5" height="15.5" rx="3"/><path d="m8.5 12.25 2.5 2.5 4.75-5.25"/>',
  docs: '<path d="M6.25 3.75h7.5l4 4v12a.5.5 0 0 1-.5.5h-11a.5.5 0 0 1-.5-.5v-15.5a.5.5 0 0 1 .5-.5z"/><path d="M13.75 3.75v4h4M9 13h6M9 16.5h4.5"/>',
  chat: '<path d="M4.75 5.5h14.5v10H11l-4.25 3.75V15.5h-2z"/>',
  people: '<circle cx="9" cy="8.5" r="3.25"/><path d="M3 19.25a6 6 0 0 1 12 0M15.75 5.4a3.25 3.25 0 0 1 0 6.2M17.75 14.25a6 6 0 0 1 3.25 5"/>',
  devices: '<rect x="2.75" y="5" width="13" height="9.5" rx="1.5"/><path d="M1.75 18h10.5"/><rect x="16.5" y="8.25" width="5" height="10.5" rx="1.25"/>',
  signal: '<path d="M5 18.5v-2.5M10 18.5v-5.5M15 18.5V10M20 18.5V6.5"/>',
  fingerprint: '<path d="M5.2 15.5c.6-1.2.8-2.4.8-3.7a6 6 0 0 1 9.2-5.1M17.2 8.8c.5.9.8 1.9.8 3 0 2.3-.2 4.4-.8 6.4M9 18.9c.8-2 1.1-4.3 1.1-7a2 2 0 0 1 4 0c0 3-.4 5.7-1.3 8.2M7 4.7a8.8 8.8 0 0 1 10.2.1M3.3 12.8c0-2.1.5-3.9 1.5-5.3"/>',
  face: '<path d="M4 8V6a2 2 0 0 1 2-2h2M16 4h2a2 2 0 0 1 2 2v2M20 16v2a2 2 0 0 1-2 2h-2M8 20H6a2 2 0 0 1-2-2v-2M9 9.25v1.25M15 9.25v1.25M12.25 9.5v3.25h-1M9 15.25a4.3 4.3 0 0 0 6 0"/>',
  pause: '<circle cx="12" cy="12" r="8.75"/><path d="M10 9v6M14 9v6"/>',
  clock: '<circle cx="12" cy="12" r="8.75"/><path d="M12 7.25V12l3.25 2"/>',
  wifi: '<path d="M2.5 9a14 14 0 0 1 19 0M5.75 12.5a9.25 9.25 0 0 1 12.5 0M9 16a4.5 4.5 0 0 1 6 0"/><path d="M12 19.5v.01"/>',
};
const ico = (name, cls = '') => `<svg class="ico${cls ? ' ' + cls : ''}" viewBox="0 0 24 24" aria-hidden="true" focusable="false">${ICONS[name]}</svg>`;
// The Multies mark, on Multies' own pages.
const MULTIES_MARK = '<svg class="mark" viewBox="0 0 100 100" aria-hidden="true" focusable="false"><g transform="translate(0 0.75)"><polyline points="20,79 20,39 50,67 80,39 80,79" fill="none" stroke="currentColor" stroke-width="21" stroke-linecap="round" stroke-linejoin="round"/><circle cx="50" cy="20" r="11" fill="#FF6A1A"/></g></svg>';
// Mnet's tile: brand/mnet/Mnet-Portal-Tile.svg, the corners in the tile's white.
const MNET_MARK = '<svg class="mark mark-mnet" viewBox="0 0 100 100" aria-hidden="true" focusable="false"><g transform="translate(50 50) scale(.72) translate(-50 -50)"><path d="M43 22 H27 Q20 22 20 29 V47" fill="none" stroke="currentColor" stroke-width="15" stroke-linecap="round" stroke-linejoin="round"/><path d="M57 78 H73 Q80 78 80 71 V53" fill="none" stroke="currentColor" stroke-width="15" stroke-linecap="round" stroke-linejoin="round"/><path d="M41 37 L59 50 L41 63" fill="none" stroke="#FF6A1A" stroke-width="13" stroke-linecap="round" stroke-linejoin="round"/></g></svg>';
const tile = (size = 'md') => `<span class="app-tile app-tile-${size}" aria-hidden="true">${MNET_MARK}</span>`;
const multiesTile = (size = 'md') => `<span class="app-tile app-tile-${size}" aria-hidden="true">${MULTIES_MARK}</span>`;

const nameOf = who => person(who).name;
const avatar = (who, size = 'md', extra = '') => `<span class="avatar avatar-${size}${extra}" data-color="${person(who).color}" aria-hidden="true">${esc(nameOf(who)[0])}</span>`;
const wsTile = (wsId, size = 'md') => `<span class="ws-tile ws-tile-${size}" data-color="${workspace(wsId).color}" aria-hidden="true">${esc(workspace(wsId).name[0])}</span>`;

// A device that may already have been removed: fall back to the fixtures for its name.
function info(w, id) {
  return device(w, id) || FIXTURES.devices.find(d => d.id === id) || { id, ...FIXTURES.phones[id], kind: 'phone' };
}
const ownerOf = (w, id) => info(w, id).owner;

function btn(label, action, o = {}) {
  const kind = o.kind || 'primary';
  return `<button type="button" class="btn btn-${kind}${o.block === false ? '' : ' block'}${o.cls ? ' ' + o.cls : ''}" data-action="${action}"${argAttr(o.arg)}${o.on ? ` data-on="${o.on}"` : ''}${o.collect ? ' data-collect' : ''}${o.disabled ? ' disabled' : ''}${o.focus ? ` data-focus-id="${o.focus}"` : ''}${o.label ? ` aria-label="${esc(o.label)}"` : ''}>${o.icon ? ico(o.icon) : ''}<span>${esc(label)}</span></button>`;
}
const iconBtn = (icon, action, label, o = {}) => `<button type="button" class="icon-btn${o.cls ? ' ' + o.cls : ''}" data-action="${action}"${argAttr(o.arg)} aria-label="${esc(label)}"${o.disabled ? ' disabled' : ''}${o.focus ? ` data-focus-id="${o.focus}"` : ''}>${ico(icon)}</button>`;
const heading = (text, cls = '') => `<h2${cls ? ` class="${cls}"` : ''} tabindex="-1" data-heading>${esc(text)}</h2>`;
const layerHeading = (text, id, cls = '') => `<h2 id="${id}" class="${cls}" tabindex="-1" data-autofocus>${esc(text)}</h2>`;

function appBar(id, title, back = 'BACK', extra = '') {
  return `<header class="bar">${back ? iconBtn('back', back, 'Back') : ''}${heading(title, 'bar-title')}${extra}</header>`;
}

function row({ icon, title, sub, value, action, arg, chevron = true, cls = '', focus, sw, tone, wrap }) {
  const tag = action ? 'button' : 'div';
  const attrs = action ? ` type="button" data-action="${action}"${argAttr(arg)}${focus ? ` data-focus-id="${focus}"` : ''}${sw !== undefined ? ` role="switch" aria-checked="${sw}"` : ''}` : '';
  return `<${tag} class="row${cls ? ' ' + cls : ''}"${attrs}>`
    + (icon ? `<span class="row-icon${tone ? ' tone-' + tone : ''}">${ico(icon)}</span>` : '')
    + `<span class="row-text"><span class="row-title">${esc(title)}</span>${sub ? `<span class="row-sub${wrap || sw !== undefined ? ' wrap' : ''}">${sub}</span>` : ''}</span>`
    + (value ? `<span class="row-value">${esc(value)}</span>` : '')
    + (sw !== undefined ? '<span class="switch" aria-hidden="true"></span>' : chevron && action ? ico('chevronRight', 'chev') : '')
    + `</${tag}>`;
}

// ---------- phone: screens ----------

function problem(key, { icon, tone = 'neutral', text, button, action, close, sub }) {
  return `<div class="screen problem" data-key="${key}">`
    + `<header class="bar">${close ? iconBtn('close', close, 'Close') : ''}</header>`
    + `<div class="content center"><span class="badge tone-${tone}">${ico(icon)}</span>${heading(text, 'problem-title')}${sub ? `<p class="lead">${esc(sub)}</p>` : ''}</div>`
    + (button ? `<footer class="dock">${btn(button, action)}</footer>` : '')
    + '</div>';
}

function welcomeScreen() {
  const preview = [['sam', 'phone', "Sam's phone"], ['maya', 'laptop', 'Office laptop'], ['bidur', 'desktop', "Bidur's PC"]]
    .map(([who, kind, name]) => `<li>${avatar(who, 'sm')}<span class="pv-name">${esc(name)}</span><span class="pv-dot"></span></li>`).join('');
  return `<div class="screen welcome" data-key="welcome">`
    + `<div class="content">`
    + `<div class="welcome-hero">${tile('lg')}<p class="app-name">Mnet</p>${heading(COPY.welcome.title, 'display')}</div>`
    + `<ul class="preview" aria-hidden="true">${preview}</ul>`
    + `</div>`
    + `<footer class="dock stack">${btn(COPY.welcome.button, 'CONTINUE', { cls: 'btn-multies', focus: 'continue' })}${btn(COPY.welcome.invite, 'INVITE', { kind: 'text', focus: 'invite' })}</footer>`
    + `</div>`;
}

function vpnExplainScreen() {
  return `<div class="screen" data-key="vpn-explain">`
    + `<div class="content center"><span class="badge tone-accent">${ico('shield')}</span>${heading(COPY.vpn.title)}<p class="lead">${esc(COPY.vpn.text)}</p></div>`
    + `<footer class="dock">${btn(COPY.vpn.button, 'CONTINUE_VPN')}</footer></div>`;
}

function statusLine(w, id) {
  const p = w.phones[id];
  const ws = workspace(p.ws).name;
  const st = phoneView(w, id).status;
  return { st, text: st === 'connected' ? COPY.connected(ws) : st === 'offline' ? `Offline · ${ws}` : st === 'off' ? `Off · ${ws}` : ws };
}

const LEVEL_SHORT = { see: 'See only', view: 'View only', control: 'Control' };
function seenText(d) { return d.asleep ? 'Asleep' : COPY.states.deviceOffline.text(d.lastSeen || 'just now'); }

function deviceRow(w, id, d) {
  const self = d.id === id;
  const on = online(w, d.id);
  const always = self && alwaysOf(w, id).length ? ` · ${d.paused ? 'Always allow paused' : d.sharing ? 'Always allow on' : 'Sharing stopped'}` : '';
  const shared = !self && d.owner !== w.phones[id].owner ? ` · ${LEVEL_SHORT[access(w, id, d.id).level]}` : '';
  const sub = self ? (on ? 'This phone' + always : 'This phone · not connected') : on ? 'Online' + shared : seenText(d);
  return `<button type="button" class="row dev-row${on ? '' : ' is-offline'}" data-key="row-${d.id}" data-action="OPEN_DEVICE"${argAttr({ id: d.id })} data-focus-id="dev-${d.id}">`
    + `<span class="row-icon">${ico(d.kind)}</span>`
    + `<span class="row-text"><span class="row-title">${esc(d.name)}</span><span class="row-sub">${on ? '<span class="dot"></span>' : ''}${esc(sub)}</span></span>`
    + ico('chevronRight', 'chev') + '</button>';
}

function homeScreen(w, id) {
  const p = w.phones[id];
  const { st, text } = statusLine(w, id);
  const g = homeGroups(w, id);
  const query = ui.search[id].trim().toLowerCase();
  const match = d => !query || d.name.toLowerCase().includes(query) || nameOf(d.owner).toLowerCase().includes(query);
  let cards = '';
  if (st === 'offline') cards += `<div class="notice" data-key="n-offline">${ico('wifiOff')}<p>${esc(COPY.states.offline.text())}</p></div>`;
  if (st === 'off') cards += `<div class="notice" data-key="n-off">${ico('power')}<p>Mnet is off.</p>${btn('Turn on', 'TURN_ON', { kind: 'text', block: false })}</div>`;
  if (p.battery === 'shown') cards += `<div class="notice notice-warn" data-key="n-battery">${ico('battery')}<div class="notice-body"><p>${esc(COPY.states.battery.text())}</p>${btn(COPY.states.battery.button, 'BATTERY_OPEN', { kind: 'secondary', block: false })}</div>${iconBtn('close', 'BATTERY_DISMISS', 'Dismiss')}</div>`;
  cards += guardCards(w, id) + noticeCards(w, id);
  const search = g.count > 8 ? `<label class="search" data-key="search">${ico('search')}<input type="search" data-search="${id}" placeholder="Search devices" aria-label="Search devices" autocomplete="off" value="${esc(ui.search[id])}"></label>` : '';
  const mine = g.mine.filter(match);
  const sharedGroups = g.shared.map(t => ({ ...t, devices: t.devices.filter(match) })).filter(t => t.devices.length);
  let body = '';
  if (mine.length) body += `<h3 class="section">${esc(COPY.myDevices)}</h3><div class="card" data-key="mine">${mine.map(d => deviceRow(w, id, d)).join('')}</div>`;
  if (g.mine.length < 2 && !query) {
    body += `<div class="card empty-card" data-key="empty"><div class="empty-art" aria-hidden="true"><span class="ea ea-1">${ico('phone')}</span><span class="ea ea-2">${ico('plus')}</span><span class="ea ea-3">${ico('laptop')}</span></div><p>${esc(COPY.states.empty.text())}</p>${btn(COPY.states.empty.button, 'ADD_DEVICE', { kind: 'tonal', icon: 'qr', block: false })}</div>`;
  }
  if (!g.shared.length && !query) {
    body += `<h3 class="section">${esc(COPY.shared)}</h3><div class="card none-shared" data-key="none-shared"><span class="row-icon">${ico('people')}</span><div><p>${esc(COPY.noneShared)}</p><p class="row-sub wrap">When someone shares a device, it appears here.</p></div></div>`;
  } else if (sharedGroups.length) {
    body += `<h3 class="section">${esc(COPY.shared)}</h3>` + sharedGroups.map(t => `<section class="card person" data-key="p-${t.who}" aria-labelledby="${id}-p-${t.who}"><div class="person-head">${avatar(t.who, 'sm')}<h4 id="${id}-p-${t.who}">${esc(nameOf(t.who))}</h4><span class="count">${t.devices.length === 1 ? '1 device' : t.devices.length + ' devices'}</span></div>${t.devices.map(d => deviceRow(w, id, d)).join('')}</section>`).join('');
  }
  if (query && !mine.length && !sharedGroups.length) body += `<p class="no-match">No devices match “${esc(ui.search[id].trim())}”.</p>`;
  return `<div class="screen home" data-key="home">`
    + `<header class="bar home-bar"><h2 class="status-h" tabindex="-1" data-heading><button type="button" class="status-btn" data-action="OPEN_WORKSPACES" data-focus-id="status" aria-label="${esc(text)}. Switch workspace"><span class="dot dot-${st}"></span><span class="status-text">${esc(text)}</span>${ico('chevronDown')}</button></h2>`
    + `<span class="bar-actions">${iconBtn('refresh', 'REFRESH', 'Refresh', { disabled: st !== 'connected' || p.refreshing, focus: 'refresh' })}${iconBtn('settings', 'SETTINGS', 'Settings', { focus: 'settings' })}</span></header>`
    + `<div class="content" data-scroll="home"><div class="ptr${p.refreshing ? ' is-on' : ''}" aria-hidden="true"><span class="spinner"></span></div>${p.refreshing ? '<p class="sr-only" role="status">Refreshing</p>' : ''}${cards}${search}${body}</div>`
    + `<footer class="dock">${btn(COPY.share, 'SHARE', { kind: 'tonal', icon: 'cast', disabled: st !== 'connected', focus: 'share' })}</footer>`
    + `</div>`;
}

function detailsScreen(w, id) {
  const p = w.phones[id];
  const d = info(w, p.arg);
  const on = online(w, d.id);
  const status = d.id === id ? 'This phone' : on ? 'Online' : seenText(d);
  const rows = [['Owner', d.owner === p.owner ? `${nameOf(d.owner)} (you)` : nameOf(d.owner)], ['Type', d.platform], ['Status', status], ['Workspace', workspace(d.ws || p.ws).name]];
  const tech = [['Address', d.address], ['Name on the network', d.name.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '')]];
  const kv = list => list.map(([k, v]) => `<div class="kv"><span>${esc(k)}</span><span>${esc(v)}</span></div>`).join('');
  return `<div class="screen" data-key="details-${d.id}">${appBar(id, d.name)}`
    + `<div class="content"><div class="details-hero"><span class="row-icon row-icon-lg">${ico(d.kind)}</span></div>`
    + `<div class="card">${kv(rows)}</div><h3 class="section">Technical details</h3><div class="card mono">${kv(tech)}</div></div></div>`;
}

function settingsScreen(w, id) {
  const p = w.phones[id];
  const d = device(w, id);
  return `<div class="screen" data-key="settings">${appBar(id, 'Settings')}<div class="content">`
    + `<h3 class="section">This phone</h3><div class="card">`
    + row({ icon: 'phone', title: COPY.settings.name, sub: esc(d ? d.name : p.suggested), action: 'RENAME_OPEN', focus: 'rename' })
    + row({ icon: 'people', title: COPY.settings.workspace, sub: esc(workspace(p.ws).name), action: 'OPEN_WORKSPACES', focus: 'ws' })
    + `</div><h3 class="section">Mnet</h3><div class="card">`
    + row({ icon: 'power', title: 'Mnet', sub: p.on ? 'On. Reconnects by itself.' : 'Off. Nobody can reach this phone.', action: 'TOGGLE_ON', sw: p.on, focus: 'toggle-on' })
    + row({ icon: 'bell', title: COPY.settings.notifications, sub: 'Screen requests and shares', action: 'TOGGLE_NOTIF', sw: p.notif === 'allowed', focus: 'toggle-notif' })
    + `</div><div class="card gap">`
    + row({ icon: 'sliders', title: COPY.settings.advanced, sub: 'Invite link, manual setup, technical details', action: 'ADVANCED', focus: 'advanced', wrap: true })
    + row({ icon: 'shield', title: COPY.settings.support, action: 'SUPPORT', focus: 'support' })
    + `</div><div class="card gap">`
    + row({ icon: 'signout', title: COPY.settings.signOut, action: 'SIGN_OUT_ASK', chevron: false, cls: 'row-danger', focus: 'signout' })
    + `</div><p class="footnote">Mnet 0.9.0 (17)</p></div></div>`;
}

function advancedScreen(id) {
  return `<div class="screen" data-key="advanced">${appBar(id, COPY.settings.advanced)}<div class="content">`
    + `<p class="lead small">Only needed if an admin asks you to.</p><div class="card">`
    + row({ icon: 'link', title: COPY.advanced.invite, sub: 'Join with a link from an admin', wrap: true, action: 'INVITE', focus: 'adv-invite' })
    + row({ icon: 'pencil', title: COPY.advanced.manual, sub: 'Server, network and join key', wrap: true, action: 'MANUAL', focus: 'adv-manual' })
    + row({ icon: 'info', title: COPY.advanced.technical, sub: 'Address, key and connection', wrap: true, action: 'TECH', focus: 'adv-tech' })
    + `</div></div></div>`;
}

function manualScreen(id) {
  const field = (label, name, ph) => `<label class="field"><span>${esc(label)}</span><input name="${name}" type="text" placeholder="${esc(ph)}" autocomplete="off" spellcheck="false"></label>`;
  return `<div class="screen" data-key="manual">${appBar(id, COPY.advanced.manual)}<div class="content" data-form>`
    + `<p class="lead small">Use the details an admin gave you.</p>`
    + field('Server address', 'server', 'https://control.example') + field('Network', 'network', 'ws-team') + field('Join key', 'joinkey', 'Paste the key')
    + `</div><footer class="dock">${btn('Join', 'JOIN_MANUAL', { collect: true })}</footer></div>`;
}

function technicalScreen(w, id) {
  const d = info(w, id);
  const kv = list => list.map(([k, v]) => `<div class="kv"><span>${esc(k)}</span><span>${esc(v)}</span></div>`).join('');
  return `<div class="screen" data-key="technical">${appBar(id, COPY.advanced.technical)}<div class="content">`
    + `<div class="card mono">${kv([['Address', d.address], ['Network', 'ws-' + w.phones[id].ws], ['Server', 'control.example (sample)'], ['Device key', 'q3Zk…7fWg (sample)'], ['Connection', 'Direct'], ['Version', '0.9.0 (17)']])}</div>`
    + `<p class="footnote">These values are samples.</p></div></div>`;
}

function supportScreen(id) {
  return `<div class="screen" data-key="support">${appBar(id, COPY.settings.support)}<div class="content"><div class="card">`
    + ['Privacy policy', 'Get help', 'Send feedback', 'Licences'].map(t => row({ icon: 'external', title: t, action: 'SUPPORT_LINK', chevron: false, focus: 'sup-' + t })).join('')
    + `</div></div></div>`;
}

function batteryScreen(id) {
  const opt = (title, sub, on) => `<button type="button" class="row sys-radio" data-action="BATTERY_PICK" role="radio" aria-checked="${on}"><span class="radio" aria-hidden="true"></span><span class="row-text"><span class="row-title">${esc(title)}</span><span class="row-sub">${esc(sub)}</span></span></button>`;
  return `<div class="screen android" data-key="battery">${appBar(id, 'Battery')}<div class="content">`
    + `<div class="android-app">${tile('sm')}<span>Mnet</span></div><div class="card" role="radiogroup" aria-label="App battery usage">`
    + opt('Unrestricted', 'Allow battery use in the background without restrictions.', false)
    + opt('Optimised', 'Optimise battery use based on how you use the app.', true)
    + opt('Restricted', 'Restrict battery use while in the background.', false)
    + `</div></div></div>`;
}

function webAddScreen() {
  return `<div class="screen chrome" data-key="web-add">`
    + `<div class="chrome-bar">${iconBtn('close', 'CLOSE_WEB', 'Close tab')}<div class="omnibox">${ico('lock')}<span>Multies</span></div></div>`
    + `<div class="content center web">${tile('lg')}${heading('Add this phone')}<p class="lead">Open Mnet to add this phone to your team.</p>`
    + `${btn(COPY.pathB.open, 'OPEN_IN_MNET', { cls: 'web-btn' })}<p class="play">No Mnet yet? It's on Google Play.</p></div></div>`;
}

function addConfirmScreen(w, id) {
  const p = w.phones[id];
  const code = w.codes.find(c => c.id === p.arg);
  const ws = workspace(code ? code.ws : 'fintex');
  return `<div class="screen" data-key="add-confirm"><header class="bar">${iconBtn('close', 'CANCEL_ADD', 'Cancel')}</header>`
    + `<div class="content" data-form><div class="confirm-hero">${wsTile(ws.id, 'lg')}${heading(COPY.pathB.confirm(ws.name))}<p class="lead">Only you can use this phone until you share it with someone in ${esc(ws.name)}.</p></div>`
    + `<label class="field"><span>Device name</span><input name="deviceName" type="text" value="${esc(p.suggested)}" maxlength="40" autocomplete="off"></label>`
    + (p.vpn ? '' : `<p class="aside">${ico('shield')}<span>${esc(COPY.vpn.text)}</span></p>`)
    + `</div><footer class="dock">${btn('Add phone', 'ADD_PHONE', { collect: true })}</footer></div>`;
}

function mockScreen(w, hostId, viewerId) {
  const d = info(w, hostId);
  if (d.kind === 'phone' || d.kind === 'tablet') {
    return `<div class="mock-phone" data-color="${person(d.owner).color}"><div class="mock-status"><span>${clockText(w.now).slice(0, -3)}</span><span class="mock-bars"></span></div>`
      + `<div class="mock-banner">${esc(COPY.host.viewing(nameOf(ownerOf(w, viewerId))))}</div>`
      + `<div class="mock-clock">${clockText(w.now).slice(0, -3)}</div><div class="mock-date">${longDate(w.now)}</div>`
      + `<div class="mock-grid">${'<i></i>'.repeat(8)}</div><div class="mock-dock">${'<i></i>'.repeat(4)}</div></div>`;
  }
  return `<div class="mock-desktop" data-color="${person(d.owner).color}"><div class="mock-banner">${esc(COPY.host.viewing(nameOf(ownerOf(w, viewerId))))}</div><div class="mock-window"><div class="mock-titlebar"><i></i><i></i><i></i></div>`
    + `<div class="mock-sheet">${'<span></span>'.repeat(24)}</div></div><div class="mock-taskbar"><i></i><i></i><i></i><i></i></div></div>`;
}

function viewingScreen(w, id, s) {
  const host = info(w, s.host);
  // Your own device has nobody to name, so the question goes to the device.
  const own = host.owner === w.phones[id].owner;
  const who = own ? host.name : nameOf(host.owner);
  if (s.status !== 'live') {
    return `<div class="screen asking" data-key="asking-${s.id}"><div class="content center">`
      + `<div class="pulse">${avatar(host.owner, 'xl')}</div>${heading(COPY.asking(who))}<p class="lead">${esc(own ? 'Someone there has to tap Allow.' : host.name)}</p></div>`
      + `<footer class="dock">${btn(COPY.viewer.cancel, 'CANCEL_ASK', { kind: 'secondary' })}</footer></div>`;
  }
  const slow = ui.opts.quality === 'slow';
  const choice = controlChoice(w, s);
  const control = s.control === 'off' ? `<button type="button" class="vbtn" data-action="ASK_CONTROL"${choice === 'no' ? ` disabled aria-describedby="${id}-why"` : ''}>${esc(choice === 'free' ? 'Take control' : COPY.viewer.control)}</button>`
    : s.control === 'asking' ? '<button type="button" class="vbtn" disabled>Asking…</button>'
    : `<button type="button" class="vbtn vbtn-on" data-action="RELEASE_CONTROL">Stop control</button>`;
  return `<div class="screen viewer" data-key="live-${s.id}">`
    + `<div class="vbar" role="toolbar" aria-label="Viewing controls"><button type="button" class="vbtn vbtn-end" data-action="END">${esc(COPY.viewer.end)}</button>`
    + `<div class="vtitle"><h2 class="vname" tabindex="-1" data-heading>${esc(host.name)}</h2><span class="quality ${slow ? 'is-slow' : ''}">${ico('signal')}${slow ? COPY.viewer.slow : COPY.viewer.good}</span></div>${control}</div>`
    + `<div class="remote${slow ? ' is-slow' : ''}${s.control === 'on' ? ' has-control' : ''}" role="img" aria-label="Sample picture of ${esc(host.name)}'s screen">${mockScreen(w, s.host, id)}</div>`
    + (s.control === 'on' ? '<p class="vhint" role="status">You have control. Tap and type as if it were yours.</p>' : choice === 'no' ? `<p class="vhint" id="${id}-why">${esc(s.by === 'host' ? `${who} is showing you this screen. You can only watch.` : `You can view this ${nounOf(host)}. To control it, ask ${who}.`)}</p>` : '')
    + `</div>`;
}

// Why a request did not go ahead, or why the picture went away.
function endedText(w, s) {
  const host = info(w, s.host), own = host.owner === (info(w, s.viewer).owner);
  const who = own ? host.name : nameOf(host.owner), ws = workspace(host.ws || 'fintex').name;
  const still = 'You can still ask.';
  switch (s.reason) {
    case 'time': return { title: 'Always allow has ended', text: `It was set to end at ${clockText(s.ended)}. ${still}` };
    case 'workspace': return { title: 'Always allow was turned off', text: `${ws} no longer allows it. ${still}` };
    case 'unshared': return { title: `${who} stopped sharing this with you`, text: host.name };
    case 'left': return { title: `${who} left ${ws}`, text: `${who}'s devices are no longer shared with you.` };
    case 'off': return { title: 'Always allow was turned off', text: `Someone turned it off for ${host.name}. ${still}` };
  }
  const state = s.status === 'declined' ? COPY.states.declined : COPY.states.noAnswer;
  return { title: state.text(who), text: own ? 'Someone there has to tap Allow.' : host.name, button: state.button };
}

function resultScreen(w, id) {
  const s = w.sessions.find(x => x.id === w.phones[id].result);
  const { title, text, button } = endedText(w, s);
  const own = ownerOf(w, s.host) === w.phones[id].owner;
  const mark = own ? `<span class="badge tone-neutral">${ico(info(w, s.host).kind)}</span>` : avatar(ownerOf(w, s.host), 'xl', ' is-quiet');
  return `<div class="screen problem" data-key="result-${s.id}"><header class="bar">${iconBtn('close', 'DISMISS_RESULT', 'Close')}</header>`
    + `<div class="content center">${mark}${heading(title, 'problem-title')}<p class="lead">${esc(text)}</p></div>`
    + `<footer class="dock">${button || canView(w, id, s.host) ? btn(button || 'Ask to view', 'ASK_AGAIN', { disabled: !canView(w, id, s.host) }) : btn('Done', 'DISMISS_RESULT', { kind: 'secondary' })}</footer></div>`;
}

// ---------- phone: permissions ----------
// Who can use a device, Always allow, history and the cards that report on them.

const cap = t => t[0].toUpperCase() + t.slice(1);
const nounOf = d => d.platform === 'iPhone' ? 'iPhone' : { phone: 'phone', tablet: 'tablet', laptop: 'laptop', desktop: 'PC' }[d.kind];
const wsName = (w, d) => workspace(d.ws).name;

function toName(w, to, ws) {
  if (to === 'mine') return 'My devices';
  if (to === 'everyone') return `Everyone in ${workspace(ws).name}`;
  return toKind(to) === 'person' ? nameOf(toId(to)) : info(w, toId(to)).name;
}
function toMark(w, to, size = 'md') {
  if (toKind(to) === 'person') return avatar(toId(to), size);
  return `<span class="row-icon${size === 'lg' ? ' row-icon-lg' : ''}">${ico(to === 'mine' ? 'devices' : to === 'everyone' ? 'people' : info(w, toId(to)).kind)}</span>`;
}
// One sentence for a level, said about whoever it is given to.
function levelLine(w, to, level, d) {
  const it = `this ${nounOf(d)}`;
  const who = to === 'mine' ? 'Your devices' : toName(w, to, d.ws);
  if (level === 'see') return to === 'mine' ? `Your devices show ${it} in their list. They can't open it.` : toKind(to) === 'device' ? `${who} shows ${it} in its list. It can't open it.` : `${who} can see that ${it} is there. They can't open it.`;
  return level === 'view' ? `${who} can watch ${it}'s screen.` : `${who} can watch, ${d.kind === 'phone' || d.kind === 'tablet' ? 'tap' : 'click'} and type on ${it}.`;
}
function grantSub(w, g, d) {
  const level = COPY.levels[g.level];
  if (g.level === 'see') return 'See only';
  if (!g.always) return `${level} · ${COPY.askMe}`;
  return `${level} · ${COPY.always}, ${d.paused ? 'paused' : endText(w.now, g.always.ends)}`;
}
function levelSeg(current, action, o = {}) {
  return `<div class="seg levels" role="group" aria-label="What they can do">${(o.levels || ['see', 'view', 'control']).map(l => `<button type="button" class="seg-btn" data-action="${action}"${argAttr({ level: l, ...o.arg })} aria-pressed="${l === current}"${o.off && o.off(l) ? ' disabled' : ''}>${COPY.levels[l]}</button>`).join('')}</div>`;
}
function radioRow({ title, sub, on, action, arg, disabled, focus }) {
  return `<button type="button" class="row radio-row" role="radio" aria-checked="${on}" data-action="${action}"${argAttr(arg)}${disabled ? ' disabled' : ''}${focus ? ` data-focus-id="${focus}"` : ''}><span class="radio" aria-hidden="true"></span><span class="row-text"><span class="row-title">${esc(title)}</span>${sub ? `<span class="row-sub wrap">${esc(sub)}</span>` : ''}</span></button>`;
}
function duration(min) {
  if (min < 1) return 'less than a minute';
  if (min < 60) return min === 1 ? '1 minute' : `${min} minutes`;
  const h = Math.floor(min / 60), m = min % 60;
  return `${h} h${m ? ` ${m} min` : ''}`;
}

function alertCard(key, { icon, mark, tone = '', title, text, close, buttons = '' }) {
  return `<section class="alert${tone ? ' alert-' + tone : ''}" data-key="${key}">${mark || `<span class="alert-icon">${ico(icon)}</span>`}<div class="alert-text"><p class="alert-title">${esc(title)}</p><p>${esc(text)}</p></div>${close ? iconBtn('close', 'NOTICE_DISMISS', 'Dismiss', { arg: close }) : ''}${buttons ? `<div class="alert-acts">${buttons}</div>` : ''}</section>`;
}

// What needs doing on this phone before Always allow works again.
function guardCards(w, id) {
  const d = device(w, id);
  if (!d || !alwaysOf(w, id).length) return '';
  if (d.paused) {
    return alertCard('g-paused', { icon: 'pause', tone: 'warn', title: 'Always allow is paused', text: 'Until you turn it back on, someone here has to tap Allow.', buttons: btn(COPY.turnBackOn, 'RESUME_ALWAYS', { kind: 'primary', block: false, disabled: !canWiden(w, id) }) });
  }
  if (needsSharingOn(d) && !d.sharing) {
    return alertCard('g-sharing', { icon: 'cast', tone: 'warn', title: 'Screen sharing has stopped', text: 'This phone restarted. Always allow works again when you start sharing.', buttons: btn('Start sharing', 'START_SHARING', { kind: 'primary', block: false, disabled: !connected(w, id) }) });
  }
  return '';
}

function noticeCards(w, id) {
  return noticesFor(w, id).map(n => {
    const arg = { notice: n.id }, when = min => `${cap(dayText(w.now, min))} at ${clockText(min)}`;
    if (n.type === 'used') {
      const s = w.sessions.find(x => x.id === n.session), host = info(w, s.host);
      const who = s.who === host.owner ? s.name : nameOf(s.who);
      return alertCard('n-' + n.id, { mark: avatar(s.who), title: `${who} ${s.controlled ? 'controlled' : 'viewed'} ${s.host === id ? 'this phone' : host.name}`, text: `${when(s.at)}, for ${duration(s.ended - s.at)}. ${s.reason === 'host' ? `${COPY.stoppedHere}, then stopped here` : COPY.nobody}.`, close: arg, buttons: btn('See history', 'NOTICE_HISTORY', { kind: 'secondary', block: false, arg }) });
    }
    if (n.type === 'joined') {
      const d = info(w, n.device);
      return alertCard('n-' + n.id, { icon: d.kind, title: `${d.name} joined your account`, text: `${when(n.at)}. It can ask to use your devices. It can't open them by itself.`, buttons: btn(COPY.wasMe, 'NOTICE_DISMISS', { kind: 'secondary', arg }) + btn(COPY.notMe, 'NOTICE_NOT_ME', { kind: 'secondary', cls: 'is-danger', arg }) });
    }
    const ws = workspace(n.ws).name;
    if (n.type === 'left') return alertCard('n-' + n.id, { mark: avatar(n.who, 'md', ' is-quiet'), title: `${nameOf(n.who)} left ${ws}`, text: `${nameOf(n.who)} can no longer use your devices.`, close: arg });
    return alertCard('n-' + n.id, { icon: 'lock', title: `${ws} turned off Always allow`, text: 'Someone at the device now has to tap Allow each time.', close: arg });
  }).join('');
}

// What this kind of device can do when nobody is there, in plain words.
function unattendedText(d) {
  if (!canBeUsed(d)) return "Apple doesn't let anyone open an iPhone's screen from another device. You can still use this iPhone to open your other devices.";
  if (needsSharingOn(d)) return 'Android keeps screen sharing on for this. After a restart, start it again here. Some phones also stop it when they lock, and Mnet tells you.';
  return `Works when the ${nounOf(d)} is locked. It has to be awake.`;
}

const adminOf = (w, ws, not) => Object.entries(w.roles[ws]).find(([who, role]) => role !== 'member' && who !== not);
function forbiddenText(w, d) {
  const role = w.roles[d.ws][d.owner];
  const admin = adminOf(w, d.ws, d.owner);
  return `${wsName(w, d)} doesn't allow this. ${role !== 'member' ? 'You can change it in Multies.' : `Ask ${admin ? nameOf(admin[0]) : 'an admin'}.`}`;
}

function alwaysSummary(w, d) {
  const list = alwaysOf(w, d.id);
  if (!alwaysAllowedIn(w, d.ws)) return forbiddenText(w, d);
  if (!list.length) return 'Off. Someone here taps Allow each time.';
  const names = list.map(g => toName(w, g.to, d.ws));
  return `${d.paused ? 'Paused' : 'On'} for ${names.length > 2 ? `${names[0]} and ${names.length - 1} others` : names.join(' and ')}.`;
}

function devicePage(w, id) {
  const d = info(w, w.phones[id].arg), self = d.id === id, noun = nounOf(d);
  const list = grantsOf(w, d.id);
  const more = (canBeUsed(d) ? row({ icon: 'clock', title: 'History', sub: 'Who used it, and when', action: 'HISTORY', focus: 'history' }) : '') + row({ icon: 'info', title: COPY.sheet.details, action: 'DETAILS', focus: 'details' });
  const head = `<div class="screen" data-key="device-${d.id}">${appBar(id, d.name)}<div class="content">`;
  if (!canBeUsed(d)) return `${head}${alertCard('no-iphone', { icon: 'phone', title: "An iPhone can't be opened", text: unattendedText(d) })}<div class="card gap">${more}</div></div></div>`;
  const item = g => {
    const inner = `${toMark(w, g.to)}<span class="row-text"><span class="row-title">${esc(toName(w, g.to, d.ws))}</span><span class="row-sub wrap">${esc(grantSub(w, g, d))}</span></span>`;
    return self ? `<button type="button" class="row" data-key="gr-${g.to}" data-action="GRANT_OPEN"${argAttr({ to: g.to })} data-focus-id="gr-${g.to}">${inner}${ico('chevronRight', 'chev')}</button>` : `<div class="row" data-key="gr-${g.to}">${inner}</div>`;
  };
  const alone = !list.some(g => g.to === 'everyone' || toKind(g.to) === 'person');
  const add = self ? `<button type="button" class="row row-add" data-key="gr-add" data-action="SHARE_ACCESS" data-focus-id="share-access"><span class="row-icon">${ico('plus')}</span><span class="row-text"><span class="row-title">${esc(COPY.shareWith)}</span></span></button>` : '';
  const can = alwaysAllowedIn(w, d.ws) && !d.paused;
  return head + (self ? guardCards(w, id) : '')
    + `<h3 class="section">${esc(COPY.whoCan(self ? 'phone' : noun))}</h3><div class="card">${list.map(item).join('')}${add}</div>`
    + (alone ? `<p class="footnote tight">Nobody else in ${esc(wsName(w, d))} can open ${self ? 'this phone' : 'it'}.</p>` : '')
    + `<h3 class="section">When nobody is there</h3><div class="card">${row({ icon: 'lock', title: COPY.always, sub: esc(alwaysSummary(w, d)), wrap: true, ...(self && can ? { action: 'ALWAYS_OPEN', focus: 'always' } : {}) })}</div>`
    + (self ? '' : `<p class="footnote tight">${esc(unattendedText(d))} To change any of this, use the ${noun}, or Multies on a computer.</p>`)
    + `<div class="card gap">${more}</div></div></div>`;
}

function alwaysPage(w, id) {
  const { to, level, until, date } = w.phones[id].arg;
  const d = device(w, id), name = toName(w, to, d.ws);
  const opt = (value, title, sub) => radioRow({ title, sub, on: until === value, action: 'UNTIL', arg: { until: value }, focus: 'until-' + value });
  const ok = canWiden(w, id);
  return `<div class="screen" data-key="always">${appBar(id, COPY.always)}<div class="content">`
    + `<div class="always-hero">${toMark(w, to, 'lg')}<p><strong>${esc(name)}</strong> can ${level === 'control' ? 'view and control' : 'view'} this phone without asking, even when nobody is there.</p></div>`
    + levelSeg(level, 'PICK_LEVEL', { levels: ['view', 'control'] })
    + `<h3 class="section" id="${id}-until">Until</h3><div class="card" role="radiogroup" aria-labelledby="${id}-until">`
    + opt('hour', '1 hour', cap(endText(w.now, endOf(w.now, 'hour')))) + opt('today', 'Today', cap(endText(w.now, endOf(w.now, 'today'))))
    + opt('date', 'A date', until === 'date' ? cap(endText(w.now, endOf(w.now, 'date', date, to))) : '')
    + (until === 'date' ? `<label class="field date-field"><span>Last day</span><input type="date" data-change="UNTIL_DATE" value="${esc(date)}" min="${isoDate(w.now)}" max="${isoDate(w.now + (untilsFor(to).includes('off') ? 365 : PERSON_DAYS) * 1440)}"></label>` : '')
    + (untilsFor(to).includes('off') ? opt('off', 'Until I turn it off', '') : '')
    + `</div><p class="aside">${ico('cast')}<span>${esc(unattendedText(d))}</span></p></div>`
    + `<footer class="dock stack">${ok ? '' : offlineHint(w, id, 'This has to wait until you are connected.')}${btn('Turn on', 'TURN_ON', { icon: ui.opts.unlock === 'face' ? 'face' : 'fingerprint', disabled: !ok })}</footer></div>`;
}

const offlineHint = (w, id, text = 'You can take access away now. Giving more has to wait.') => `<p class="hint cut-off" role="status">${esc(connected(w, id) ? COPY.states.multiesDown.text() : "You're offline.")} ${esc(text)}</p>`;

function historyPage(w, id) {
  const d = info(w, w.phones[id].arg), list = historyOf(w, d.id);
  const days = [...new Set(list.map(x => dayText(w.now, x.at)))];
  const item = x => {
    const own = x.who === d.owner, live = x.status === 'live';
    const did = live ? (x.controlled ? 'Controlling now' : 'Viewing now') : `${x.controlled ? 'Controlled' : 'Viewed'} · ${duration(x.ended - x.at)}${x.reason === 'host' ? ', stopped here' : ''}`;
    return `<li class="row hist" data-key="h-${x.id}">${own ? toMark(w, 'device:' + x.viewer) : avatar(x.who)}<span class="row-text"><span class="row-title">${esc(own ? x.name : nameOf(x.who))}</span><span class="row-sub wrap">${esc(did)}</span>${x.always ? `<span class="flag">${ico('lock')}${esc(x.reason === 'host' ? COPY.stoppedHere : COPY.nobody)}</span>` : ''}</span><span class="row-value">${clockText(x.at)}</span></li>`;
  };
  return `<div class="screen" data-key="history-${d.id}">${appBar(id, 'History')}<div class="content">`
    + `<p class="lead small">Who used ${esc(d.id === id ? 'this phone' : d.name)}.</p>`
    + (list.length ? days.map(day => `<h3 class="section">${esc(cap(day))}</h3><ul class="card hist-list">${list.filter(x => dayText(w.now, x.at) === day).map(item).join('')}</ul>`).join('')
      : `<div class="card empty-card"><span class="ea">${ico('clock')}</span><p>Nobody has used it yet.</p></div>`)
    + `</div></div>`;
}

function screenFor(w, id, v) {
  const p = w.phones[id];
  switch (v.screen) {
    case 'welcome': return welcomeScreen();
    case 'multies-down': return problem('multies-down', { icon: 'cloudOff', text: COPY.states.multiesDown.text(), button: COPY.states.multiesDown.button, action: 'RETRY' });
    case 'vpn-explain': return vpnExplainScreen();
    case 'vpn-refused': return problem('vpn-refused', { icon: 'shield', tone: 'warn', text: COPY.states.vpnRefused.text(), button: COPY.states.vpnRefused.button, action: 'ALLOW_VPN' });
    case 'home': return homeScreen(w, id);
    case 'details': return detailsScreen(w, id);
    case 'device': return devicePage(w, id);
    case 'always': return alwaysPage(w, id);
    case 'history': return historyPage(w, id);
    case 'settings': return settingsScreen(w, id);
    case 'advanced': return advancedScreen(id);
    case 'manual': return manualScreen(id);
    case 'technical': return technicalScreen(w, id);
    case 'support': return supportScreen(id);
    case 'battery': return batteryScreen(id);
    case 'removed': return problem('removed', { icon: 'phone', tone: 'warn', text: COPY.states.removed.text(workspace(p.arg).name), button: COPY.states.removed.button, action: 'JOIN_AGAIN' });
    case 'no-access': return problem('no-access', { icon: 'people', tone: 'warn', text: COPY.states.noAccess.text(workspace(p.arg).name), button: COPY.states.noAccess.button, action: 'CHOOSE_WORKSPACE' });
    case 'web-add': return webAddScreen();
    case 'add-confirm': return addConfirmScreen(w, id);
    case 'code-invalid': return problem('code-invalid', { icon: 'qr', tone: 'warn', text: 'This code no longer works.', sub: 'Codes work once, for 5 minutes. You can still add this phone yourself.', button: COPY.welcome.button, action: 'CONTINUE' });
    case 'viewing': return viewingScreen(w, id, v.session);
    case 'view-result': return resultScreen(w, id);
  }
  return problem('unknown', { icon: 'info', text: 'Nothing to show.' });
}

// ---------- phone: layers ----------

function sheet(key, title, body, o = {}) {
  const hid = `${o.phone}-${key}-h`;
  return `<div class="layer" data-key="${key}" data-exit><div class="scrim" data-action="${o.close || 'CLOSE_SHEET'}"></div>`
    + `<div class="sheet" role="dialog" aria-modal="true" aria-labelledby="${hid}"><span class="grabber" aria-hidden="true"></span>`
    + (o.head || layerHeading(title, hid, 'sheet-title')) + body + `</div></div>`;
}

function deviceSheet(w, id, sh) {
  const d = device(w, sh.id);
  if (!d) return '';
  const p = w.phones[id];
  const self = d.id === id;
  const on = online(w, d.id);
  const hid = `${id}-dev-h`;
  const own = d.owner === p.owner, noun = nounOf(d);
  const who = own ? `the ${noun}` : nameOf(d.owner);
  const sub = self ? 'This phone' : `${own ? 'You' : who} · ${on ? 'Online' : seenText(d)}`;
  const head = `<div class="sheet-head"><span class="row-icon row-icon-lg${on ? '' : ' is-offline'}">${ico(d.kind)}</span><div><h2 id="${hid}" class="sheet-title" tabindex="-1" data-autofocus>${esc(d.name)}</h2><p class="sheet-sub">${on && !self ? '<span class="dot"></span>' : ''}${esc(sub)}</p></div></div>`;
  const a = access(w, id, d.id);
  let view = '', hint = '';
  if (d.asleep) hint = `It has to be awake. Someone there can wake it, or turn on Keep awake in Mnet on the ${noun}.`;
  else if (own && !canBeUsed(d)) hint = "An iPhone's screen can't be opened from another device. Apple doesn't allow it.";
  else if (!self && on) {
    const may = rank(a.level) >= rank('view');
    view = btn(COPY.sheet.view, 'VIEW', { icon: 'eye', disabled: !canView(w, id, d.id) });
    if (!connected(w, id)) hint = COPY.states.offline.text();
    else if (!may) hint = own ? 'Nobody can open this device right now. Change that on the device.' : `You can see this ${noun} is there. To view it, ask ${who}.`;
    else if (a.always !== 'none') hint = "Opens without asking. You only confirm it's you.";
    else if (a.blocked) hint = a.blocked === 'paused' ? 'Always allow is paused there, so someone has to tap Allow.' : 'Screen sharing stopped there, so someone has to tap Allow.';
    else if (own) hint = `Someone at ${who} has to tap Allow. To skip that, turn on Always allow there.`;
    else hint = `${who} taps Allow each time.${a.level === 'view' ? ` To control it too, ask ${who}.` : ''}`;
  }
  if (hint) view += `<p class="hint">${esc(hint)}</p>`;
  const listRows = (own ? row({ icon: 'people', title: COPY.whoCan(noun), action: 'WHO_CAN' }) : '') + row({ icon: 'copy', title: COPY.sheet.copy, action: 'COPY_ADDRESS', chevron: false }) + (own ? '' : row({ icon: 'info', title: COPY.sheet.details, action: 'DETAILS' }));
  return sheet('sheet-device-' + d.id, d.name, `${view}<div class="card flat">${listRows}</div>`, { phone: id, head });
}

function workspacesSheet(w, id) {
  const p = w.phones[id];
  const list = workspacesOf(w, p.owner).sort((a, c) => (c === p.ws) - (a === p.ws));
  const rows = list.map(ws => `<button type="button" class="row" data-action="SWITCH_TO"${argAttr({ ws })} aria-pressed="${ws === p.ws}">${wsTile(ws)}<span class="row-text"><span class="row-title">${esc(workspace(ws).name)}</span>${ws === p.ws ? `<span class="row-sub">${esc(phoneView(w, id).status === 'connected' ? 'Connected' : 'This phone is here')}</span>` : ''}</span>${ws === p.ws ? ico('check', 'tick') : ''}</button>`).join('');
  const note = list.length === 1 ? `<p class="hint">You're only in ${esc(workspace(list[0]).name)}.</p>` : '';
  return sheet('sheet-workspaces', 'Workspace', `<div class="card flat">${rows}</div>${note}`, { phone: id });
}

function shareSheet(w, id) {
  const p = w.phones[id];
  const targets = w.devices.filter(d => d.owner !== p.owner && canOffer(w, d.id, id));
  const rows = targets.map(d => `<button type="button" class="row" data-action="SHARE_WITH"${argAttr({ target: d.id })}>${avatar(d.owner, 'md')}<span class="row-text"><span class="row-title">${esc(nameOf(d.owner))}</span><span class="row-sub">${esc(visibleTo(w, id, d.id) ? d.name : 'On their device')}</span></span>${ico('chevronRight', 'chev')}</button>`).join('');
  return sheet('sheet-share', COPY.share, `<p class="sheet-lead">Choose who can see your screen now. They can't control it, and it ends when you stop.</p>${rows ? `<div class="card flat">${rows}</div>` : '<p class="hint">Nobody you share with is online right now.</p>'}`, { phone: id });
}

// Share with someone, and choosing who Always allow is for. Always by name.
function pickSheet(w, id, sh) {
  const d = device(w, id), always = sh.mode === 'always';
  const people = Object.keys(w.roles[d.ws]).filter(who => validTo(w, id, 'person:' + who)).map(who => 'person:' + who);
  const own = homeGroups(w, id).mine.filter(x => x.id !== id).map(x => 'device:' + x.id);
  const item = to => {
    const g = grantFor(w, id, to);
    const sub = g ? grantSub(w, g, d) : to === 'everyone' ? 'Everyone, and anyone who joins later' : '';
    return `<button type="button" class="row" data-key="pk-${to}" data-action="PICK"${argAttr({ to })}>${toMark(w, to)}<span class="row-text"><span class="row-title">${esc(to === 'mine' ? 'All my devices' : toName(w, to, d.ws))}</span>${sub ? `<span class="row-sub wrap">${esc(sub)}</span>` : ''}</span>${ico('chevronRight', 'chev')}</button>`;
  };
  const group = (title, list) => list.length ? `<h3 class="section">${title}</h3><div class="card flat">${list.map(item).join('')}</div>` : '';
  const peopleBlock = group('People', [...people, ...(always ? [] : ['everyone'])]);
  const ownBlock = group('One of my devices', [...(always || grantFor(w, id, 'mine') ? [] : ['mine']), ...own]);
  return sheet('sheet-pick', always ? COPY.always : COPY.shareWith, `<p class="sheet-lead">${always ? 'Who can open this phone when nobody is there? Choose one.' : 'Who can use this phone?'}</p>${always ? ownBlock + peopleBlock : peopleBlock + ownBlock}`, { phone: id });
}

function sharingHead(w, id, to, title, sub) {
  return `<div class="sheet-head">${toMark(w, to, 'lg')}<div><h2 id="${id}-${sub.key}-h" class="sheet-title" tabindex="-1" data-autofocus>${esc(title)}</h2><p class="sheet-sub">${esc(sub.text)}</p></div></div>`;
}

function levelSheet(w, id, sh) {
  const d = device(w, id), ok = canWiden(w, id);
  const asks = sh.level === 'see' ? '' : ' You tap Allow each time.';
  const own = toKind(sh.to) === 'device' && access(w, toId(sh.to), id).level === 'control' ? '<p class="hint">My devices can already do this. To skip tapping Allow, use Always allow.</p>' : '';
  return sheet('sheet-level', '', `${levelSeg(sh.level, 'PICK_LEVEL')}<p class="level-line">${esc(levelLine(w, sh.to, sh.level, d) + asks)}</p>${own}${ok ? '' : offlineHint(w, id, 'Nothing has been shared yet. Try again when you are connected.')}${btn('Share', 'GRANT', { disabled: !ok })}`,
    { phone: id, head: sharingHead(w, id, sh.to, `Share with ${sh.to === 'mine' ? 'all my devices' : toName(w, sh.to, d.ws)}`, { key: 'sheet-level', text: 'What can they do?' }) });
}

function grantSheet(w, id, sh) {
  const d = device(w, id), g = grantFor(w, id, sh.to);
  if (!g) return '';
  const name = toName(w, sh.to, d.ws), ok = canWiden(w, id);
  let why = '';
  if (!namedTo(sh.to)) why = 'Only for one person or one device you choose by name.';
  else if (!alwaysAllowedIn(w, d.ws)) why = forbiddenText(w, d);
  else if (d.paused && !g.always) why = 'Paused on this phone. Turn it back on first.';
  else if (!ok && !g.always) why = 'Has to wait until you are back online.';
  const sub = g.always ? `${cap(d.paused ? 'paused' : endText(w.now, g.always.ends))}.${d.paused || !ok ? '' : ' Tap to change.'}` : why || 'Nobody needs to be there.';
  const approval = g.level === 'see' ? '' : `<h3 class="section" id="${id}-appr">When ${sh.to === 'mine' ? 'they connect' : sh.to === 'everyone' ? 'someone connects' : `${esc(name)} connects`}</h3><div class="card flat" role="radiogroup" aria-labelledby="${id}-appr">`
    + radioRow({ title: COPY.askMe, sub: 'Someone here taps Allow each time.', on: !g.always, action: 'SET_ASK', focus: 'ask-me' })
    + radioRow({ title: COPY.always, sub, on: !!g.always, action: 'ALWAYS_FOR', disabled: !!why || (!!g.always && (d.paused || !ok)), focus: 'always-for' }) + '</div>';
  return sheet('sheet-grant', '', `${levelSeg(g.level, 'SET_LEVEL', { off: l => !ok && rank(l) > rank(g.level) })}<p class="level-line">${esc(levelLine(w, sh.to, g.level, d))}</p>${ok ? '' : offlineHint(w, id)}${approval}${btn(sh.to === 'mine' ? 'Stop sharing with my devices' : `Stop sharing with ${sh.to === 'everyone' ? 'everyone' : name}`, 'REMOVE_GRANT', { kind: 'text', cls: 'is-danger' })}`,
    { phone: id, head: sharingHead(w, id, sh.to, name, { key: 'sheet-grant', text: sh.to === 'mine' ? 'Every device you add to Mnet' : 'What they can do on this phone' }) });
}

function stoppedSheet(id, sh) {
  return sheet('sheet-stopped', `${nameOf(sh.who)} was disconnected`, `<p class="sheet-lead">Always allow is now paused on this phone. Until you turn it back on, someone here has to tap Allow.</p><div class="pair">${btn(COPY.turnBackOn, 'RESUME_ALWAYS', { kind: 'secondary' })}${btn('Keep paused', 'CLOSE_SHEET')}</div>`, { phone: id });
}

function notMeSheet(w, id, sh) {
  const d = info(w, sh.id), ok = connected(w, id);
  return sheet('sheet-notme', `Remove ${d.name}?`, `<p class="sheet-lead">It leaves your account right away and can't ask to use your devices again. Then change your Multies password, in case someone else knows it.</p>${ok ? '' : '<p class="hint cut-off">You\'re offline. Connect to remove it.</p>'}<div class="pair">${btn('Cancel', 'CLOSE_SHEET', { kind: 'secondary' })}${btn('Remove', 'REMOVE_DEVICE', { kind: 'danger', disabled: !ok })}</div>`, { phone: id });
}

// The phone's own "is it you?" step. Drawn only: nothing is read or kept.
function unlockDialog(w, id, kind) {
  const { then, pin } = w.phones[id];
  const name = then.to ? toName(w, then.to, w.phones[id].ws) : '';
  const why = { connect: () => `To open ${info(w, then.host).name}`, always: () => `To turn on Always allow for ${name}`, resume: () => 'To turn Always allow back on', raise: () => `To let ${name} control this phone` }[then.type]();
  const open = `<div class="layer system" data-key="system-${kind}"><div class="sys-scrim"></div><div class="sys-dialog sys-unlock" role="alertdialog" aria-modal="true" aria-labelledby="unlock-h" aria-describedby="unlock-d">`;
  const btns = list => `<div class="sys-actions">${list.map(([label, action]) => `<button type="button" class="sys-btn" data-action="${action}">${label}</button>`).join('')}</div></div></div>`;
  if (kind === 'pin') {
    const keys = [1, 2, 3, 4, 5, 6, 7, 8, 9, null, 0].map(k => k === null ? '<span></span>' : `<button type="button" class="pin-key" data-action="PIN_KEY" data-key="k${k}">${k}</button>`).join('') + `<button type="button" class="pin-key" data-action="PIN_BACK" data-key="kb" aria-label="Delete">${ico('back')}</button>`;
    return `${open}<h2 id="unlock-h" class="sys-title" tabindex="-1" data-autofocus>Enter your PIN</h2><p class="sys-body" id="unlock-d">${esc(why)}</p><p class="pin-dots" role="status" aria-label="${pin} of 4 entered">${[0, 1, 2, 3].map(i => `<i${i < pin ? ' class="on"' : ''}></i>`).join('')}</p><div class="pin-pad">${keys}</div><p class="review-hint">Prototype: any 4 numbers work.</p>${btns([['Cancel', 'UNLOCK_CANCEL']])}`;
  }
  const face = ui.opts.unlock === 'face';
  return `${open}<h2 id="unlock-h" class="sys-title" tabindex="-1" data-autofocus>Confirm it's you</h2><p class="sys-body" id="unlock-d">${esc(why)}</p><button type="button" class="sensor" data-action="UNLOCK_OK" aria-label="${face ? 'Use your face' : 'Use your fingerprint'}">${ico(face ? 'face' : 'fingerprint')}</button><p class="sensor-text">${face ? 'Look at your phone' : 'Touch the fingerprint sensor'}</p><p class="review-hint">Prototype: tap the ${face ? 'face' : 'fingerprint'}.</p>${btns([['Cancel', 'UNLOCK_CANCEL'], ['Use PIN', 'USE_PIN']])}`;
}

function inviteSheet(id) {
  return sheet('sheet-invite', 'Join with an invite link', `<div data-form><p class="sheet-lead">Paste the link an admin sent you.</p><label class="field"><span>Invite link</span><input name="link" type="url" inputmode="url" placeholder="Paste link" autocomplete="off" spellcheck="false"></label>${btn('Join', 'JOIN_INVITE', { collect: true })}</div>`, { phone: id });
}

function renameSheet(w, id) {
  const d = device(w, id);
  return sheet('sheet-rename', COPY.settings.name, `<div data-form><label class="field"><span>Name people see</span><input name="deviceName" type="text" value="${esc(d ? d.name : '')}" maxlength="40" autocomplete="off"></label><div class="pair">${btn('Cancel', 'CLOSE_SHEET', { kind: 'secondary' })}${btn('Save', 'RENAME', { collect: true })}</div></div>`, { phone: id });
}

function signoutSheet(w, id) {
  const ws = workspace(w.phones[id].ws).name;
  return sheet('sheet-signout', 'Sign out of Mnet?', `<p class="sheet-lead">This phone will leave ${esc(ws)}. You can join again any time.</p><div class="pair">${btn('Cancel', 'CLOSE_SHEET', { kind: 'secondary' })}${btn('Sign out', 'SIGN_OUT', { kind: 'danger' })}</div>`, { phone: id });
}

function countdownText(code) {
  if (!TIMERS_ON || !ui.codeStart.has(code)) return '5:00';
  const left = Math.max(0, CODE_SECONDS - Math.floor((Date.now() - ui.codeStart.get(code)) / 1000));
  return `${Math.floor(left / 60)}:${String(left % 60).padStart(2, '0')}`;
}

function addQrSheet(w, id, sh) {
  const state = codeState(w, sh.code);
  const body = state === 'live'
    ? `<p class="sheet-lead">Scan this code with the camera on your other device.</p><div class="qr-still">${qrSvg(sh.code, 'QR code for adding a device', 'mnet')}</div><p class="countdown">Works once. Expires in <span data-countdown="${sh.code}">${countdownText(sh.code)}</span></p>`
    : '<p class="sheet-lead">This code expired.</p>';
  return sheet('sheet-add-qr', COPY.pathB.add, body, { phone: id });
}

function signinPage() {
  return `<div class="wp" data-key="signin">${multiesTile('md')}<h2 id="wp-h" tabindex="-1" data-autofocus>Sign in to Multies</h2><p class="wp-sub">to continue to Mnet</p>`
    + `<div class="wp-card"><label class="wp-field"><span>Email</span><input type="email" value="bidur@example.com" readonly autocomplete="off"></label><label class="wp-field"><span>Password</span><input type="text" value="••••••••••" readonly autocomplete="off" aria-label="Password (sample)"></label></div>`
    + `${btn('Sign in', 'SIGN_IN', { cls: 'wbtn' })}</div>`;
}

function allowPage(w, id) {
  const p = w.phones[id];
  const choices = allowChoices(w, id);
  if (!choices.length) {
    return `<div class="wp" data-key="allow-none">${multiesTile('md')}<h2 tabindex="-1" data-autofocus>No other workspaces</h2><p class="wp-sub">You're not in any other workspace yet.</p>${btn('Close', 'CLOSE_BROWSER', { kind: 'secondary', cls: 'wbtn' })}</div>`;
  }
  const name = (device(w, id) || {}).name || p.suggested;
  const wsBlock = choices.length === 1
    ? `<div class="wp-ws">${wsTile(choices[0])}<span class="wp-text"><strong>${esc(workspace(choices[0]).name)}</strong><small>Workspace</small></span></div>`
    : `<fieldset class="wp-choice"><legend>Workspace</legend>${choices.map((ws, i) => `<label class="wp-radio"><input type="radio" name="ws" value="${ws}"${i === 0 ? ' checked' : ''}>${wsTile(ws, 'sm')}<span class="wp-text">${esc(workspace(ws).name)}</span>${i === 0 && p.browser.purpose !== 'choose' ? '<small>Last used</small>' : ''}</label>`).join('')}</fieldset>`;
  return `<div class="wp" data-key="allow" data-form><div class="wp-pair" aria-hidden="true">${tile('md')}<span class="wp-link"></span><span class="wp-phone">${ico('phone')}</span></div>`
    + `<h2 tabindex="-1" data-autofocus>Allow Mnet on this phone?</h2><p class="wp-sub">Mnet adds this phone to your workspace so you can reach your team's devices.</p>`
    + `<div class="wp-card"><div class="wp-me">${avatar(p.owner, 'md')}<span class="wp-text"><strong>${esc(nameOf(p.owner))}</strong><small>Signed in to Multies</small></span></div>`
    + `<label class="wp-field"><span>Device name</span><input name="deviceName" type="text" value="${esc(name)}" maxlength="40" autocomplete="off"></label>${wsBlock}</div>`
    + `${btn('Allow', 'ALLOW', { collect: true, cls: 'wbtn' })}${btn('Decline', 'DECLINE', { kind: 'secondary', cls: 'wbtn' })}`
    + `<p class="wp-foot">Screens are only shared when their owner says yes.</p></div>`;
}

function browserLayer(w, id) {
  const b = w.phones[id].browser;
  return `<div class="layer" data-key="browser" data-exit><div class="scrim"></div>`
    + `<div class="browser" role="dialog" aria-modal="true" aria-label="Multies, in your browser"><div class="tab-bar">${iconBtn('close', 'CLOSE_BROWSER', 'Close')}<div class="tab-title"><span>Multies</span><small>${ico('lock')}Secure page</small></div></div>`
    + `<div class="tab-page">${b.page === 'signin' ? signinPage() : allowPage(w, id)}</div></div></div>`;
}

function personOverlay(key, who, title, sub, note, actions) {
  return `<div class="layer" data-key="${key}"><div class="takeover" role="alertdialog" aria-modal="true" aria-labelledby="${key}-h" aria-describedby="${key}-d">`
    + `<p class="takeover-app">${tile('xs')}<span>Mnet</span></p><div class="takeover-body">${avatar(who, 'xxl')}<h2 id="${key}-h" tabindex="-1" data-autofocus>${esc(title)}</h2><p class="lead" id="${key}-d">${esc(sub)}</p>${note ? `<p class="takeover-note">${note}</p>` : ''}</div>`
    + `<div class="dock pair">${actions}</div></div></div>`;
}

function systemDialog(key, title, body, actions, o = {}) {
  return `<div class="layer system" data-key="${key}"><div class="sys-scrim"></div><div class="sys-dialog" role="alertdialog" aria-modal="true" aria-labelledby="${key}-h">`
    + (o.icon ? `<span class="sys-icon">${ico(o.icon)}</span>` : '')
    + `<h2 id="${key}-h" class="sys-title" tabindex="-1" data-autofocus>${esc(title)}</h2>${body}<div class="sys-actions${o.stack ? ' stack' : ''}">${actions.map(([label, action]) => `<button type="button" class="sys-btn" data-action="${action}">${esc(label)}</button>`).join('')}</div></div></div>`;
}

function layers(w, id, v) {
  const out = [];
  const add = h => { if (h) out.push(h); };
  const p = w.phones[id];
  const sh = v.sheet;
  if (sh) {
    if (sh.type === 'device') add(deviceSheet(w, id, sh));
    if (sh.type === 'workspaces') add(workspacesSheet(w, id));
    if (sh.type === 'share') add(shareSheet(w, id));
    if (sh.type === 'invite') add(inviteSheet(id));
    if (sh.type === 'rename') add(renameSheet(w, id));
    if (sh.type === 'signout') add(signoutSheet(w, id));
    if (sh.type === 'add-qr') add(addQrSheet(w, id, sh));
    if (sh.type === 'pick') add(pickSheet(w, id, sh));
    if (sh.type === 'level') add(levelSheet(w, id, sh));
    if (sh.type === 'grant') add(grantSheet(w, id, sh));
    if (sh.type === 'stopped') add(stoppedSheet(id, sh));
    if (sh.type === 'notme') add(notMeSheet(w, id, sh));
  }
  if (v.browser) add(browserLayer(w, id));
  const s = v.session;
  if (v.overlay === 'incoming') {
    const viewer = info(w, s.viewer);
    add(personOverlay(`incoming-${s.id}`, viewer.owner, `${nameOf(viewer.owner)} wants to see your screen`, `${viewer.name} · ${workspace(viewer.ws || p.ws).name}`, `${esc(nameOf(viewer.owner))} can see your screen but can't control it.`,
      btn(COPY.host.decline, 'DECLINE_VIEW', { kind: 'secondary' }) + btn(COPY.host.allow, 'ALLOW_VIEW')));
  }
  if (v.overlay === 'offer') {
    const host = info(w, s.host);
    add(personOverlay(`offer-${s.id}`, host.owner, `${nameOf(host.owner)} wants to show you their screen`, `${host.name} · ${workspace(host.ws || p.ws).name}`, '',
      btn('Not now', 'NOT_NOW', { kind: 'secondary' }) + btn('Watch', 'WATCH')));
  }
  if (v.overlay === 'control') {
    const viewer = info(w, s.viewer);
    const who = nameOf(viewer.owner);
    add(`<div class="layer" data-key="control-${s.id}" data-exit><div class="scrim"></div><div class="sheet" role="alertdialog" aria-modal="true" aria-labelledby="${id}-ctl-h">`
      + `<div class="sheet-head">${avatar(viewer.owner, 'lg')}<div><h2 id="${id}-ctl-h" class="sheet-title" tabindex="-1" data-autofocus>${esc(who)} wants to control your screen</h2><p class="sheet-sub">${esc(who)} will be able to tap and type on this phone. You can stop at any time.</p></div></div>`
      + `<div class="pair">${btn(COPY.host.decline, 'DECLINE_CONTROL', { kind: 'secondary' })}${btn(COPY.host.allow, 'ALLOW_CONTROL')}</div></div></div>`);
  }
  if (v.overlay === 'capture' || v.system === 'capture') {
    add(systemDialog(v.system ? 'system-capture' : `capture-${s.id}`, 'Start recording or casting with Mnet?',
      '<p class="sys-body">Mnet will have access to all of the information that is visible on your screen while casting. This includes passwords, payment details, photos and messages.</p>',
      [['Cancel', 'CAPTURE_CANCEL'], ['Start now', 'CAPTURE_START']]));
  }
  if (v.system === 'vpn') {
    add(systemDialog('system-vpn', 'Connection request',
      `<p class="sys-body">Mnet wants to set up a VPN connection that allows it to monitor network traffic. Only accept if you trust the source.</p><p class="sys-body"><span class="sys-key">${ico('key')}</span> appears at the top of your screen when VPN is active.</p>`,
      [['Cancel', 'VPN_CANCEL'], ['OK', 'VPN_OK']]));
  }
  if (v.system === 'unlock' || v.system === 'pin') add(unlockDialog(w, id, v.system));
  if (v.system === 'notif') {
    add(systemDialog('system-notif', 'Allow Mnet to send you notifications?', '', [['Allow', 'NOTIF_ALLOW'], ["Don't allow", 'NOTIF_DENY']], { icon: 'bell', stack: true }));
  }
  return out;
}

function toastText(w, id, key) {
  const last = [...w.sessions].reverse().find(x => x.viewer === id || x.host === id);
  const other = last ? nameOf(ownerOf(w, last.viewer === id ? last.host : last.viewer)) : 'They';
  return {
    copied: 'Copied', viewEnded: 'Viewing ended', shareEnded: 'Sharing ended',
    shareStopped: `${other} stopped sharing`, viewerLeft: `${other} stopped viewing`,
    controlDeclined: `${other} kept control`, notNow: `${other} said not now`,
    noAnswerShare: COPY.states.noAnswer.text(other), stillDown: "Still can't reach Multies", browser: 'Opens in your browser',
    inviteInvalid: 'This invite link no longer works.',
    shared: 'Shared', unshared: 'No longer shared', deviceRemoved: 'Removed from your account', controlEnded: 'You no longer have control',
    alwaysOn: 'Always allow is on', alwaysOff: 'Always allow is still off', alwaysBack: 'Always allow is back on',
    sharingOn: 'Screen sharing is on', sharingOff: 'Screen sharing is still off',
  }[key] || '';
}

function bannerFor(w, id, v) {
  const s = v.session;
  if (v.banner === 'live') {
    const who = nameOf(ownerOf(w, s.viewer));
    const text = s.control === 'on' ? `${who} has control` : COPY.host.viewing(who);
    return `<div class="banner" data-key="banner-live" role="status">${ico(s.control === 'on' ? 'pointer' : 'eye')}<span>${esc(text)}</span><button type="button" class="banner-btn" data-action="STOP">${esc(COPY.host.stop)}</button></div>`;
  }
  if (v.banner === 'waiting') {
    return `<div class="banner is-waiting" data-key="banner-wait" role="status">${ico('cast')}<span>Waiting for ${esc(nameOf(ownerOf(w, s.viewer)))}…</span><button type="button" class="banner-btn" data-action="STOP">Cancel</button></div>`;
  }
  return '';
}

// Only the top layer of a phone can be reached; everything under it is inert.
const inertAll = (html, from) => html.replace(from, m => m.replace('<div ', '<div inert '));

function renderPhone(id) {
  const w = ui.world;
  const v = phoneView(w, id);
  const parts = layers(w, id, v);
  const screen = parts.length ? inertAll(screenFor(w, id, v), /^<div class="screen/) : screenFor(w, id, v);
  const stacked = parts.map((h, i) => i < parts.length - 1 ? inertAll(h, /^<div class="layer/) : h).join('');
  return bannerFor(w, id, v)
    + `<div class="viewport" data-key="viewport">${screen}${stacked}</div>`
    + (v.toast ? `<div class="toast" data-key="toast-${v.toast}" role="status">${esc(toastText(w, id, v.toast))}</div>` : '');
}

function renderStatusbar(id) {
  const w = ui.world;
  const p = w.phones[id];
  const vpnOn = connected(w, id);
  const v = phoneView(w, id);
  const dark = v.screen === 'viewing' && v.session && v.session.status === 'live';
  return `<span class="sb-time">${clockText(w.now).slice(0, -3)}</span><span class="sb-cam"></span><span class="sb-icons${dark ? ' on-dark' : ''}">${vpnOn ? ico('key', 'sb-key') : ''}${p.offline ? '' : ico('wifi')}<span class="sb-battery"><i></i></span></span>`;
}

// ---------- Multies on a computer ----------

// An admin sees a teammate's device as a name and its owner. Remove is all
// they can do with it.
function multiesRow(w, d) {
  const own = d.owner === 'bidur';
  const on = online(w, d.id);
  const remove = canRemove(w, d.id) ? `<button type="button" class="wbtn wbtn-quiet is-remove" data-action="REMOVE_ASK"${argAttr({ id: d.id })} data-focus-id="rm-${d.id}" aria-label="Remove ${esc(d.name)}">Remove</button>` : '';
  if (!own) {
    const sub = isAdmin(w) ? `Owner: ${nameOf(d.owner)}` : `Shared with you: ${COPY.levels[sharedLevel(w, d)]}`;
    return `<li class="mx-row is-team" data-key="mx-${d.id}"><span class="mx-icon">${ico(d.kind)}</span><span class="mx-name"><strong>${esc(d.name)}</strong><span>${esc(sub)}</span></span><span class="mx-acts">${remove}</span></li>`;
  }
  const others = grantsOf(w, d.id).filter(g => g.to === 'everyone' || toKind(g.to) === 'person').map(g => g.to === 'everyone' ? 'everyone' : nameOf(toId(g.to)));
  const shared = !canBeUsed(d) ? 'Can open your devices' : others.length ? `Shared with ${others.join(', ')}` : 'Only you';
  const status = `${on ? '<span class="dot"></span>Online' : esc(seenText(d))} · ${esc(shared)}`;
  return `<li class="mx-row is-own${on ? '' : ' is-offline'}" data-key="mx-${d.id}"><span class="mx-icon">${ico(d.kind)}</span><span class="mx-name"><strong>${esc(d.name)}</strong><span class="mx-status">${status}</span></span>`
    + `<span class="mx-acts"><button type="button" class="wbtn wbtn-quiet" data-action="OPEN_OWN"${argAttr({ id: d.id })} data-focus-id="own-${d.id}" aria-label="Manage ${esc(d.name)}">Manage</button>${remove}</span></li>`;
}
const sharedLevel = (w, d) => grantsOf(w, d.id).filter(g => g.to === 'everyone' || g.to === 'person:bidur').map(g => g.level).sort((x, y) => rank(y) - rank(x))[0] || 'see';

// Your own device: rename it, see who can use it and change Ask me sharing.
function mxDeviceBody(w, d) {
  const dev = info(w, d.id), noun = nounOf(dev);
  const rename = `<div class="mx-rename" data-form><label class="field"><span>Name</span><input name="deviceName" type="text" value="${esc(dev.name)}" maxlength="40" autocomplete="off"></label>${btn('Save name', 'RENAME_DEVICE', { kind: 'secondary', cls: 'wbtn', block: false, collect: true })}</div>${w.multies.dialog.renamed ? '<p class="mx-saved" role="status">Name saved.</p>' : ''}`;
  if (!canBeUsed(dev)) return `${rename}<h3 class="mx-h3">${esc(COPY.whoCan(noun))}</h3><p class="mx-text">${esc(unattendedText(dev).replace('this iPhone', 'it'))}</p>`;
  const item = g => {
    const name = toName(w, g.to, dev.ws);
    const always = g.always ? `<div class="mx-always">${ico('lock')}<span><strong>${esc(COPY.always)}, ${esc(dev.paused ? 'paused' : endText(w.now, g.always.ends))}.</strong> To give more, use the ${noun} itself.</span><button type="button" class="wbtn-stop" data-action="STOP_ALWAYS"${argAttr({ to: g.to })} aria-label="Stop Always allow for ${esc(name)}">Stop</button></div>` : '';
    return `<li class="mx-grant" data-key="mg-${g.to}"><div class="mx-grant-top">${toMark(w, g.to)}<span class="mx-name"><strong>${esc(name)}</strong><span>${esc(g.level === 'see' ? "Can't open it" : g.always ? 'No need to ask' : 'Asks each time')}</span></span>${levelSeg(g.level, 'SET_LEVEL', { arg: { to: g.to }, off: l => !!g.always && rank(l) > rank(g.level) })}${iconBtn('trash', 'REMOVE_GRANT', `Stop sharing with ${name}`, { arg: { to: g.to } })}</div>${always}</li>`;
  };
  const list = grantsOf(w, d.id);
  return rename + `<h3 class="mx-h3">${esc(COPY.whoCan(noun))}</h3>`
    + (list.length ? `<ul class="mx-grants">${list.map(item).join('')}</ul>` : '<p class="mx-text">Nobody. It is shared with no one.</p>')
    + btn(COPY.shareWith, 'SHARE_OPEN', { kind: 'secondary', icon: 'plus', cls: 'wbtn', block: false })
    + `<p class="mx-why">${ico('lock')}<span><strong>${esc(COPY.always)}:</strong> ${alwaysAllowedIn(w, dev.ws) ? `${esc(COPY.atDevice)} Here you can only stop it.` : esc(forbiddenText(w, dev).replace('in Multies', 'in Workspace settings'))}</span></p>`;
}

function mxShareBody(w, d) {
  const dev = info(w, d.id);
  const people = Object.keys(w.roles[dev.ws]).filter(who => who !== dev.owner).map(who => 'person:' + who);
  const own = w.devices.filter(x => x.ws === dev.ws && x.owner === dev.owner && x.id !== dev.id).map(x => 'device:' + x.id);
  const list = [...people, 'everyone', 'mine', ...own].filter(to => !grantFor(w, d.id, to));
  const item = to => `<button type="button" class="row radio-row" role="radio" aria-checked="${d.to === to}" data-key="sp-${to}" data-action="SHARE_PICK"${argAttr({ to })}><span class="radio" aria-hidden="true"></span>${toMark(w, to, 'sm')}<span class="row-text"><span class="row-title">${esc(to === 'mine' ? 'All my devices' : toName(w, to, dev.ws))}</span></span></button>`;
  return `<div class="mx-pick" role="radiogroup" aria-label="Who">${list.map(item).join('')}</div>${levelSeg(d.level, 'PICK_LEVEL')}<p class="mx-text">${esc(d.to ? levelLine(w, d.to, d.level, dev) + (d.level === 'see' ? '' : ' Someone there taps Allow each time.') : 'Choose who, then what they can do.')}</p>`
    + `<div class="mx-actions">${btn('Back', 'SHARE_BACK', { kind: 'secondary', cls: 'wbtn', block: false })}${btn('Share', 'SHARE_DONE', { cls: 'wbtn', block: false, disabled: !d.to })}</div>`;
}

// Workspace settings, for admins. Both only ever make things stricter.
function mxSettings(w) {
  const { always, fresh } = w.policy.fintex;
  const choice = (value, label) => `<button type="button" class="seg-btn" data-action="POLICY_FRESH"${argAttr({ value })} aria-pressed="${fresh === value}">${label}</button>`;
  return `<section class="mx-group" data-key="mx-settings" aria-labelledby="mx-set-h"><div class="mx-group-head">${ico('settings')}<h3 id="mx-set-h">Workspace settings</h3></div>`
    + `<button type="button" class="row mx-set" role="switch" aria-checked="${always}" data-action="POLICY_ALWAYS" data-focus-id="policy-always"><span class="row-text"><span class="row-title">Allow 'Always allow' in this workspace</span><span class="row-sub wrap">${always ? 'Owners can let someone connect when nobody is there.' : 'Off. Someone at the device taps Allow each time.'}</span></span><span class="switch" aria-hidden="true"></span></button>`
    + `<div class="row mx-set"><span class="row-text"><span class="row-title">New devices</span><span class="row-sub wrap">${fresh === 'see' ? "The team sees a new device in their list. They can't open it." : 'The team sees nothing until the owner shares it.'}</span></span><div class="seg" role="group" aria-label="New devices">${choice('none', 'Nothing')}${choice('see', 'See')}</div></div></section>`;
}

function multiesDialog(w) {
  const d = w.multies.dialog;
  if (!d) return '';
  const shell = (key, title, body) => `<div class="mx-layer" data-key="${key}" data-exit><div class="mx-scrim" data-action="CLOSE_DIALOG"></div><div class="mx-dialog" role="dialog" aria-modal="true" aria-labelledby="${key}-h"><div class="mx-dialog-head"><h2 id="${key}-h" tabindex="-1" data-autofocus>${esc(title)}</h2>${iconBtn('close', 'CLOSE_DIALOG', 'Close')}</div>${body}</div></div>`;
  if (d.type === 'add') {
    const state = codeState(w, d.code);
    if (state === 'expired') {
      return shell('mx-add', COPY.pathB.add, `<div class="mx-qr-row"><div class="mx-qr is-expired">${qrSvg(d.code, 'Expired QR code')}</div><div class="mx-steps is-expired"><p class="mx-strong">This code expired.</p><p>Codes work once, for 5 minutes.</p>${btn('Make a new code', 'NEW_CODE', { cls: 'wbtn', block: false })}</div></div>`);
    }
    const qr = `<button type="button" class="qr-btn" data-on="${B}" data-action="SCAN"${argAttr({ code: d.code })} aria-label="QR code. Select to scan it with Bidur's phone">${qrSvg(d.code, 'QR code for adding a device')}</button>`;
    return shell('mx-add', COPY.pathB.add, `<div class="mx-qr-row"><div class="mx-qr">${qr}<p class="review-hint">Prototype: click the code to scan it with Bidur's phone.</p></div>`
      + `<div class="mx-steps"><ol><li>Open the camera on your phone.</li><li>Point it at this code.</li><li>Tap <strong>${esc(COPY.pathB.open)}</strong>.</li></ol>`
      + `<p class="mx-timer">The code works once and expires in <span data-countdown="${d.code}">${countdownText(d.code)}</span>.</p><p class="mx-play">No Mnet yet? It's on Google Play.</p></div></div>`);
  }
  if (d.type === 'added') {
    const dev = info(w, d.id);
    return shell('mx-added', 'Phone added', `<div class="mx-done"><span class="badge tone-ok">${ico('check')}</span><p class="mx-strong">${esc(dev.name)} was added to Fintex.</p>${btn('Done', 'CLOSE_DIALOG', { cls: 'wbtn', block: false })}</div>`);
  }
  if (d.type === 'remove') {
    const dev = info(w, d.id);
    const owner = dev.owner === 'bidur' ? 'You' : nameOf(dev.owner);
    return shell('mx-remove', `Remove ${dev.name}?`, `<p class="mx-text">It loses access to Fintex right away. ${esc(owner)} can add it again later.</p><div class="mx-actions">${btn('Cancel', 'CLOSE_DIALOG', { kind: 'secondary', cls: 'wbtn', block: false })}${btn('Remove', 'REMOVE_CONFIRM', { kind: 'danger', cls: 'wbtn', block: false })}</div>`);
  }
  if (d.type === 'device') return shell('mx-device', info(w, d.id).name, mxDeviceBody(w, d));
  if (d.type === 'share') return shell('mx-share', `Share ${info(w, d.id).name}`, mxShareBody(w, d));
  if (d.type === 'forbid') {
    return shell('mx-forbid', "Turn off 'Always allow' in Fintex?", `<p class="mx-text">It stops now on ${d.count === 1 ? '1 device' : d.count + ' devices'}, and anyone connected that way is disconnected. After this, someone at the device taps Allow each time.</p><p class="mx-text gap">If you allow it again later, each owner has to turn it on again at their device.</p><div class="mx-actions">${btn('Cancel', 'CLOSE_DIALOG', { kind: 'secondary', cls: 'wbtn', block: false })}${btn('Turn off', 'POLICY_FORBID', { kind: 'danger', cls: 'wbtn', block: false })}</div>`);
  }
  return '';
}

function renderMulties() {
  const w = ui.world;
  const nav = [['home', 'Home'], ['inbox', 'Inbox'], ['tasks', 'Tasks'], ['docs', 'Docs'], ['chat', 'Chat'], ['people', 'People'], ['devices', 'Devices']]
    .map(([icon, label]) => `<span class="mx-nav-item${label === 'Devices' ? ' is-active' : ''}"${label === 'Devices' ? ' aria-current="page"' : ''}>${ico(icon)}<span>${label}</span></span>`).join('');
  const side = `<aside class="mx-side"><div class="mx-ws">${wsTile('fintex', 'sm')}<span>Fintex</span></div><nav class="mx-nav" aria-label="Multies">${nav}</nav><div class="mx-me">${avatar('bidur', 'sm')}<span>Bidur</span></div></aside>`;
  const top = `<div class="mx-top">${wsTile('fintex', 'sm')}<span class="mx-top-ws">Fintex</span>${avatar('bidur', 'sm')}</div>`;
  let main;
  if (!isMember(w, 'fintex', 'bidur')) {
    main = `<div class="mx-empty">${heading(COPY.states.noAccess.text('Fintex'))}</div>`;
  } else {
    const groups = multiesGroups(w);
    const role = w.roles.fintex.bidur;
    const head = `<header class="mx-head"><div>${heading('Devices')}<p>Nobody can use a device until its owner shares it.</p></div>${groups.length ? btn(COPY.pathB.add, 'OPEN_ADD', { icon: 'plus', cls: 'wbtn', block: false, focus: 'mx-add' }) : ''}</header>`;
    const group = g => `<section class="mx-group" data-key="g-${g.who}" aria-labelledby="mx-g-${g.who}"><div class="mx-group-head">${avatar(g.who, 'sm')}<h3 id="mx-g-${g.who}">${esc(nameOf(g.who))}</h3>${g.who === 'bidur' ? `<span class="pill">You${role === 'member' ? '' : ' · Admin'}</span>` : ''}</div><ul class="mx-rows">${g.devices.map(d => multiesRow(w, d)).join('')}</ul></section>`;
    const mine = groups.filter(g => g.who === 'bidur'), team = groups.filter(g => g.who !== 'bidur');
    const note = team.length && isAdmin(w) ? "<p class=\"mx-note\">Your team's devices. As an admin you can remove them, but only their owner decides who can use them.</p>" : '';
    const body = groups.length
      ? mine.map(group).join('') + note + team.map(group).join('') + (isAdmin(w) ? mxSettings(w) : '')
      : `<div class="mx-empty-state"><div class="mx-art" aria-hidden="true"><span>${ico('phone')}</span><i></i><span>${ico('laptop')}</span></div><h3>Reach your devices from anywhere</h3><p>Add a phone or computer to Fintex. Only you can use it, until you share it with someone.</p>${btn(COPY.pathB.add, 'OPEN_ADD', { icon: 'plus', cls: 'wbtn', block: false, focus: 'mx-add' })}</div>`;
    main = head + body;
  }
  const dialog = multiesDialog(w);
  const under = dialog ? ' inert' : '';
  return `<div class="mx">${side.replace('<aside ', `<aside${under} `)}<div${under} class="mx-main">${top}${main}</div>${dialog}</div>`;
}

// ---------- review drawer ----------

const EVENTS = [
  { id: 'net', label: w => w.phones[B].offline ? 'Back online' : 'Go offline', action: w => ({ on: 'world', type: w.phones[B].offline ? 'GO_ONLINE' : 'GO_OFFLINE' }) },
  { id: 'multies', label: w => w.multiesDown ? 'Multies is back' : "Multies can't be reached", action: w => ({ on: 'world', type: w.multiesDown ? 'MULTIES_UP' : 'MULTIES_DOWN' }) },
  { id: 'battery', label: () => 'Battery saver stops Mnet', action: () => ({ on: 'world', type: 'BATTERY_SAVER' }) },
  { id: 'sam-asks', label: w => access(w, S, B).always !== 'none' ? 'Sam opens this phone' : access(w, S, B).level === 'none' ? 'Sam asks to see this phone (share it with Sam first)' : 'Sam asks to see this phone', action: () => ({ on: 'world', type: 'ASK', viewer: S, host: B }) },
  { id: 'sam-ends', label: () => 'Sam stops viewing', action: () => ({ on: S, type: 'END' }) },
  { id: 'pc-always', label: () => "At Bidur's PC: always allow this phone", action: () => ({ on: 'world', type: 'AT_DEVICE', id: 'bidur-pc', to: 'device:' + B }) },
  { id: 'pc-sleep', label: w => (device(w, 'bidur-pc') || {}).asleep ? "Bidur's PC wakes up" : "Bidur's PC goes to sleep", action: w => ({ on: 'world', type: (device(w, 'bidur-pc') || {}).asleep ? 'WAKE' : 'SLEEP', id: 'bidur-pc' }) },
  { id: 'restart', label: () => 'This phone restarts (with Always allow on)', action: () => ({ on: 'world', type: 'RESTART' }) },
  { id: 'hour', label: () => 'An hour passes', action: () => ({ on: 'world', type: 'TIME', minutes: 60 }) },
  { id: 'day', label: () => 'A day passes', action: () => ({ on: 'world', type: 'TIME', minutes: 1440 }) },
  { id: 'joined', label: () => 'A new device joins your account', action: () => ({ on: 'world', type: 'NEW_DEVICE' }) },
  { id: 'sam-leaves', label: () => 'Sam leaves Fintex', action: () => ({ on: 'world', type: 'MEMBER_REMOVED', person: 'sam', ws: 'fintex' }) },
  { id: 'access', label: () => 'Bidur loses access to Fintex', action: () => ({ on: 'world', type: 'MEMBER_REMOVED', person: 'bidur', ws: 'fintex' }) },
];

// The permission prototype in eight steps, for someone opening it cold.
const START_HERE = [
  ['who-can', '1. Who can use this phone'], ['share-who', '2. Share it with someone'], ['always-who', '3. Leave it at home: Always allow'], ['connect-sheet', '4. Open my PC from away'],
  ['always-viewed', '5. Sam is in, nobody is here'], ['notice-used', '6. What I am told after'], ['notice-joined', '7. A device I may not know'], ['multies-devices', '8. Multies on a computer'],
];

const SEGMENTS = [
  { key: 'shown', title: 'Show', narrowOnly: true, values: [[B, 'This phone'], [S, "Sam's phone"], ['multies', 'Multies']] },
  { key: 'theme', title: 'Appearance', values: [['light', 'Light'], ['dark', 'Dark']] },
  { key: 'workspaces', title: 'Workspaces', opt: true, values: [['one', 'One'], ['several', 'Several']] },
  { key: 'team', title: 'Team', opt: true, values: [['usual', 'Usual'], ['unshared', 'Nothing shared'], ['empty', 'No devices'], ['large', '10 devices']] },
  { key: 'role', title: 'Bidur in Multies', opt: true, values: [['admin', 'Admin'], ['member', 'Member']] },
  { key: 'signedIn', title: 'Signed in to Multies on the phone', opt: true, values: [['yes', 'Yes'], ['no', 'No']] },
  { key: 'unlock', title: "Confirm it's you with", opt: true, values: [['fingerprint', 'Fingerprint'], ['face', 'Face']] },
  { key: 'quality', title: 'Connection', opt: true, values: [['good', 'Good'], ['slow', 'Slow']] },
  { key: 'answer', title: 'Someone not on screen is asked', values: [['allow', 'They allow'], ['decline', 'They decline'], ['none', 'No answer']] },
];

function segValue(key) {
  if (key === 'shown') return ui.shown;
  if (key === 'theme') return ui.theme;
  if (key === 'answer') return ui.answer;
  return ui.opts[key];
}

function renderDrawer() {
  const w = ui.world;
  const segs = SEGMENTS.map(sg => `<section class="dsec${sg.narrowOnly ? ' narrow-only' : ''}"><h3>${esc(sg.title)}</h3><div class="seg" role="group" aria-label="${esc(sg.title)}">${sg.values.map(([v, label]) => `<button type="button" class="seg-btn" data-seg="${sg.key}" data-value="${v}" aria-pressed="${segValue(sg.key) === v}">${esc(label)}</button>`).join('')}</div></section>`).join('');
  const events = `<section class="dsec"><h3>Things that happen</h3><div class="dlist">${EVENTS.map(e => { const a = e.action(w); const off = step(w, a) === w; return `<button type="button" class="dbtn" data-event="${e.id}"${off ? ' disabled' : ''}>${esc(e.label(w))}</button>`; }).join('')}</div></section>`;
  const groups = [...new Set(CATALOG.map(c => c.group))];
  const jumps = `<section class="dsec"><h3>Jump to a screen</h3>${groups.map(g => `<h4>${esc(g)}</h4><div class="dlist jumps">${CATALOG.filter(c => c.group === g).map(c => `<button type="button" class="dbtn" data-scene="${c.id}">${esc(c.label)}</button>`).join('')}</div>`).join('')}</section>`;
  const start = `<section class="dsec"><h3>Permissions: start here</h3><div class="dlist jumps">${START_HERE.map(([scene, label]) => `<button type="button" class="dbtn dbtn-start" data-scene="${scene}">${esc(label)}</button>`).join('')}</div></section>`;
  return start + segs + events + jumps + `<section class="dsec"><button type="button" class="dbtn dbtn-reset" data-reset>Start again</button></section>`;
}

// ---------- DOM patching ----------
// Re-rendering patches the existing DOM so focus, typed text, scroll
// positions and running animations survive a model update.

const keyOf = n => n.nodeType === 1 ? n.getAttribute('data-key') : null;
const isLeaving = n => n.nodeType === 1 && n.classList.contains('is-leaving');
const firstLive = n => { while (n && isLeaving(n)) n = n.nextSibling; return n; };

function morph(el, html) {
  const tpl = document.createElement('template');
  tpl.innerHTML = html;
  patchChildren(el, tpl.content);
}

function patchChildren(parent, next) {
  const wanted = [...next.childNodes];
  let cursor = firstLive(parent.firstChild);
  for (const n of wanted) {
    if (cursor && cursor.nodeType === n.nodeType && cursor.nodeName === n.nodeName && keyOf(cursor) === keyOf(n)) {
      patchNode(cursor, n);
      cursor = firstLive(cursor.nextSibling);
      continue;
    }
    const k = keyOf(n);
    let found = null;
    if (k) for (let c = cursor; c; c = c.nextSibling) if (!isLeaving(c) && keyOf(c) === k && c.nodeName === n.nodeName) { found = c; break; }
    if (found) { parent.insertBefore(found, cursor); patchNode(found, n); } else parent.insertBefore(n, cursor);
  }
  while (cursor) { const nx = firstLive(cursor.nextSibling); removeNode(cursor); cursor = nx; }
}

function patchNode(a, b) {
  if (a.nodeType !== 1) { if (a.nodeValue !== b.nodeValue) a.nodeValue = b.nodeValue; return; }
  for (const { name } of [...a.attributes]) if (!b.hasAttribute(name)) a.removeAttribute(name);
  for (const { name, value } of [...b.attributes]) {
    if (a.getAttribute(name) === value) continue;
    a.setAttribute(name, value);
    if (name === 'value' && a.tagName === 'INPUT' && a !== document.activeElement) a.value = value;
    if (name === 'checked') a.checked = true;
  }
  patchChildren(a, b);
}

function removeNode(n) {
  if (n.nodeType === 1 && n.hasAttribute('data-exit') && !REDUCED.matches && document.visibilityState === 'visible' && n.isConnected) {
    n.classList.add('is-leaving');
    n.setAttribute('inert', '');
    n.querySelectorAll('[id]').forEach(e => e.removeAttribute('id'));
    const done = () => n.remove();
    n.addEventListener('animationend', e => { if (e.target === n || e.target.parentNode === n) done(); });
    setTimeout(done, 360);
  } else n.remove();
}

// ---------- rendering and focus ----------

const surfaceEl = id => document.querySelector(`[data-surface="${id}"]`);
const phoneEl = id => document.getElementById(`phone-${id}`);
const statusEl = id => document.getElementById(`status-${id}`);
const multiesEl = () => document.getElementById('multies');

function shownSurfaces() {
  if (NARROW.matches) return [ui.shown];
  return [B, ui.companion === 'sam' ? S : 'multies'];
}
const isShown = id => shownSurfaces().includes(id);

function signature(id) {
  const w = ui.world;
  if (id === 'multies') return viewKey(w, 'multies') + ':' + JSON.stringify(w.multies.dialog);
  const p = w.phones[id];
  const v = phoneView(w, id);
  return [viewKey(w, id), v.screen, typeof p.arg === 'string' ? p.arg : '', v.session && v.session.status, v.session && v.session.control].join(':');
}

function render(ctx = {}) {
  const w = ui.world;
  const root = document.documentElement;
  root.dataset.theme = ui.theme;
  document.querySelector('meta[name="theme-color"]').setAttribute('content', ui.theme === 'dark' ? '#0c0c0d' : '#f2f2f7');
  const before = Object.fromEntries([...PHONES, 'multies'].map(id => [id, ui.sig ? ui.sig[id] : null]));
  for (const id of PHONES) {
    morph(phoneEl(id), renderPhone(id));
    morph(statusEl(id), renderStatusbar(id));
    phoneEl(id).dataset.view = viewKey(w, id);
    phoneEl(id).dataset.banner = phoneView(w, id).banner || '';
  }
  morph(multiesEl(), renderMulties());
  multiesEl().dataset.view = viewKey(w, 'multies');
  for (const id of [...PHONES, 'multies']) surfaceEl(id).hidden = !isShown(id);
  document.body.dataset.shown = ui.shown;
  document.body.dataset.companion = ui.companion;
  document.querySelectorAll('[data-companion]').forEach(b => b.setAttribute('aria-pressed', String(b.dataset.companion === ui.companion)));
  morph(document.getElementById('review-body'), renderDrawer());
  ui.sig = Object.fromEntries([...PHONES, 'multies'].map(id => [id, signature(id)]));
  for (const id of [...PHONES, 'multies']) {
    if (before[id] === ui.sig[id] || !isShown(id)) continue;
    if (ctx.focus === id) moveFocus(id);
  }
  updateCountdowns();
}

function moveFocus(id) {
  const el = surfaceEl(id);
  const active = document.activeElement;
  if (document.getElementById('review').open) return;
  // Never pull focus out of another surface the person is using.
  if (active && active !== document.body && active.closest('[data-surface]') && !el.contains(active)) return;
  const usable = n => !n.closest('.is-leaving') && !n.closest('[inert]');
  const layers = [...el.querySelectorAll('[data-autofocus]')].filter(usable);
  let target = layers[layers.length - 1];
  if (!target && ui.lastTrigger[id]) target = el.querySelector(`[data-focus-id="${ui.lastTrigger[id]}"]`);
  if (!target) target = [...el.querySelectorAll('[data-heading]')].find(usable);
  if (target) target.focus({ preventScroll: true });
}

// ---------- actions ----------

function recompute() {
  ui.world = ui.log.reduce(step, initial(ui.opts));
}

function autoCompanion(before, after, action) {
  const sv = phoneView(after, S);
  const needsSam = sv.overlay || sv.system === 'unlock' || (sv.session && sv.session.status === 'live') || (sv.screen === 'viewing');
  if (after.multies.dialog && after.multies.dialog !== before.multies.dialog) ui.companion = 'multies';
  else if (needsSam && !phoneView(before, S).overlay && JSON.stringify(sv) !== JSON.stringify(phoneView(before, S))) ui.companion = 'sam';
  if (action.type === 'SCAN' && NARROW.matches) ui.shown = action.on;
  if (action.type === 'REMOVE_CONFIRM' && NARROW.matches && before.multies.dialog && PHONES.includes(before.multies.dialog.id)) ui.shown = before.multies.dialog.id;
}

function dispatch(action, from) {
  const before = ui.world;
  const after = step(before, action);
  if (after === before) return false;
  ui.world = after;
  ui.log.push(action);
  const shownBefore = ui.shown;
  autoCompanion(before, after, action);
  const focus = ui.shown !== shownBefore ? ui.shown : from;
  if (ui.shown !== shownBefore) ui.sig = { ...ui.sig, [ui.shown]: null };
  render({ focus });
  schedule();
  return true;
}

function collect(button, action) {
  const form = button.closest('[data-form]');
  if (!form) return action;
  const name = form.querySelector('input[name="deviceName"]');
  const ws = form.querySelector('input[name="ws"]:checked');
  const out = { ...action };
  if (name) out.name = name.value;
  if (ws) out.ws = ws.value;
  if (action.type === 'JOIN_INVITE' || action.type === 'JOIN_MANUAL') {
    const empty = [...form.querySelectorAll('input')].find(i => !i.value.trim());
    if (empty) { empty.focus(); empty.setAttribute('aria-invalid', 'true'); return null; }
  }
  return out;
}

document.addEventListener('click', e => {
  const el = e.target.closest('[data-action]');
  if (!el || el.disabled || el.closest('.is-leaving')) return;
  const surface = el.closest('[data-surface]');
  if (!surface) return;
  const on = el.dataset.on || surface.dataset.surface;
  let action = { on, type: el.dataset.action, ...(el.dataset.arg ? JSON.parse(el.dataset.arg) : {}) };
  if (el.hasAttribute('data-collect')) action = collect(el, action);
  if (!action) return;
  if (el.dataset.focusId) ui.lastTrigger[surface.dataset.surface] = el.dataset.focusId;
  dispatch(action, surface.dataset.surface);
});

document.addEventListener('input', e => {
  const input = e.target.closest('input[data-search]');
  if (input) { ui.search[input.dataset.search] = input.value; render(); }
  if (e.target.getAttribute('aria-invalid') === 'true' && e.target.value.trim()) e.target.removeAttribute('aria-invalid');
});

// A date changes the model as soon as it is picked.
document.addEventListener('change', e => {
  const el = e.target.closest('[data-change]'), surface = el && el.closest('[data-surface]');
  if (surface) dispatch({ on: surface.dataset.surface, type: el.dataset.change, value: el.value }, surface.dataset.surface);
});

const ESCAPES = {
  'system-unlock': 'UNLOCK_CANCEL', 'system-pin': 'UNLOCK_CANCEL', 'system-capture': 'CAPTURE_CANCEL', device: 'BACK', always: 'BACK', history: 'BACK',
  'system-vpn': 'VPN_CANCEL', 'system-notif': 'NOTIF_DENY', capture: 'CAPTURE_CANCEL', 'browser-signin': 'CLOSE_BROWSER', 'browser-allow': 'CLOSE_BROWSER',
  details: 'BACK', settings: 'BACK', advanced: 'BACK', manual: 'BACK', technical: 'BACK', support: 'BACK', battery: 'BACK',
  'web-add': 'CLOSE_WEB', 'add-confirm': 'CANCEL_ADD', 'view-result': 'DISMISS_RESULT',
};
document.addEventListener('keydown', e => {
  if (e.key !== 'Escape' || document.getElementById('review').open) return;
  const surface = (document.activeElement && document.activeElement.closest('[data-surface]')) || surfaceEl(NARROW.matches ? ui.shown : B);
  const id = surface.dataset.surface;
  const key = viewKey(ui.world, id);
  const type = id === 'multies' ? (ui.world.multies.dialog ? 'CLOSE_DIALOG' : null) : key.startsWith('sheet-') ? 'CLOSE_SHEET' : ESCAPES[key];
  if (type && dispatch({ on: id, type }, id)) e.preventDefault();
});

// Pull to refresh on Home: touch drags and mouse drags both work.
let pull = null;
function pullStart(target, y, surface) {
  const sc = target.closest && target.closest('[data-scroll="home"]');
  if (!sc || sc.scrollTop > 0) return;
  pull = { sc, y, dy: 0, surface };
}
function pullMove(y, e) {
  if (!pull) return;
  pull.dy = Math.max(0, y - pull.y);
  if (pull.dy > 6) {
    pull.sc.classList.add('is-pulling');
    pull.sc.style.setProperty('--pull', `${Math.min(pull.dy * 0.5, 80)}px`);
    if (e && e.cancelable) e.preventDefault();
  }
}
function pullEnd() {
  if (!pull) return;
  const go = pull.dy * 0.5 > 56;
  pull.sc.classList.remove('is-pulling');
  pull.sc.style.removeProperty('--pull');
  const surface = pull.surface;
  pull = null;
  if (go) dispatch({ on: surface, type: 'REFRESH' }, surface);
}
document.addEventListener('touchstart', e => { const s = e.target.closest('[data-surface]'); if (s) pullStart(e.target, e.touches[0].clientY, s.dataset.surface); }, { passive: true });
document.addEventListener('touchmove', e => pullMove(e.touches[0].clientY, e), { passive: false });
document.addEventListener('touchend', pullEnd);
document.addEventListener('touchcancel', pullEnd);
document.addEventListener('mousedown', e => { const s = e.target.closest('[data-surface]'); if (s && e.button === 0 && !e.target.closest('button,input,label')) pullStart(e.target, e.clientY, s.dataset.surface); });
document.addEventListener('mousemove', e => pullMove(e.clientY));
document.addEventListener('mouseup', pullEnd);

// ---------- simulated time ----------
// Answers from people who are not on screen, toasts and code expiry. The
// browser check opens the page with ?timers=0 so nothing moves under it.

const timers = new Map();
function later(key, ms, fn) {
  if (timers.has(key)) return;
  timers.set(key, setTimeout(() => { timers.delete(key); fn(); }, ms));
}
function clearTimers() { for (const t of timers.values()) clearTimeout(t); timers.clear(); }

function answerFor(s, kind) {
  const hostSim = PHONES.includes(s.host), viewerSim = PHONES.includes(s.viewer);
  if (kind === 'host') {
    if (ui.answer === 'none') return { on: 'world', type: 'NO_ANSWER', session: s.id };
    const allow = ui.answer === 'allow';
    return hostSim ? { on: s.host, type: allow ? 'ALLOW_VIEW' : 'DECLINE_VIEW' } : { on: 'world', type: 'HOST_ANSWER', session: s.id, answer: allow ? 'allow' : 'decline' };
  }
  if (kind === 'viewer') {
    if (ui.answer === 'none') return { on: 'world', type: 'NO_ANSWER', session: s.id };
    const allow = ui.answer === 'allow';
    return viewerSim ? { on: s.viewer, type: allow ? 'WATCH' : 'NOT_NOW' } : { on: 'world', type: 'VIEWER_ANSWER', session: s.id, answer: allow ? 'allow' : 'decline' };
  }
  const allow = ui.answer !== 'decline';
  return hostSim ? { on: s.host, type: allow ? 'ALLOW_CONTROL' : 'DECLINE_CONTROL' } : { on: 'world', type: 'CONTROL_ANSWER', session: s.id, answer: allow ? 'allow' : 'decline' };
}

function schedule() {
  if (!TIMERS_ON) return;
  const w = ui.world;
  for (const s of w.sessions) {
    const hostAway = !PHONES.includes(s.host) || !isShown(s.host);
    const viewerAway = !PHONES.includes(s.viewer) || !isShown(s.viewer);
    if (s.status === 'asking' && s.by === 'viewer') {
      if (hostAway) later(`answer-${s.id}`, ui.answer === 'none' ? 3500 : 2200, () => dispatch(answerFor(s, 'host'), null));
      else later(`timeout-${s.id}`, ANSWER_SECONDS * 1000, () => dispatch({ on: 'world', type: 'NO_ANSWER', session: s.id }, null));
    }
    if (s.status === 'consent' && s.by === 'viewer' && hostAway) later(`capture-${s.id}`, 900, () => dispatch({ on: s.host, type: 'CAPTURE_START' }, null));
    if (s.status === 'asking' && s.by === 'host') {
      if (viewerAway) later(`watch-${s.id}`, ui.answer === 'none' ? 3500 : 1800, () => dispatch(answerFor(s, 'viewer'), null));
      else later(`timeout-${s.id}`, ANSWER_SECONDS * 1000, () => dispatch({ on: 'world', type: 'NO_ANSWER', session: s.id }, null));
    }
    if (s.status === 'live' && s.control === 'asking' && hostAway) later(`control-${s.id}`, 1800, () => dispatch(answerFor(s, 'control'), null));
  }
  for (const id of PHONES) {
    const p = w.phones[id];
    // Sam's phone unlocks by itself when it is not on screen.
    if (p.system === 'unlock' && id === S && !isShown(S)) later('unlock-sam', 900, () => dispatch({ on: S, type: 'UNLOCK_OK' }, null));
    if (p.refreshing) later(`refresh-${id}`, 900, () => dispatch({ on: id, type: 'REFRESH_DONE' }, null));
    if (p.toast) later(`toast-${id}-${p.toast}-${ui.log.length}`, 2800, () => dispatch({ on: id, type: 'TOAST_DONE' }, null));
  }
}

function updateCountdowns() {
  document.querySelectorAll('[data-countdown]').forEach(el => {
    const code = el.dataset.countdown;
    if (TIMERS_ON && !ui.codeStart.has(code)) ui.codeStart.set(code, Date.now());
    const text = countdownText(code);
    if (el.textContent !== text) el.textContent = text;
    if (TIMERS_ON && text === '0:00') dispatch({ on: 'world', type: 'CODE_EXPIRED', code }, null);
  });
}
if (TIMERS_ON) setInterval(updateCountdowns, 1000);

// ---------- review controls ----------

const drawer = document.getElementById('review');

function jump(id) {
  const scene = CATALOG.find(c => c.id === id);
  if (!scene) return;
  clearTimers();
  ui.codeStart.clear();
  ui.opts = { ...DEFAULTS, ...(scene.options || {}) };
  ui.log = [...scene.actions];
  ui.search = { [B]: '', [S]: '' };
  ui.lastTrigger = {};
  recompute();
  ui.shown = scene.show;
  const sv = phoneView(ui.world, S);
  ui.companion = scene.show === 'multies' ? 'multies' : scene.show === S || sv.session || sv.overlay ? 'sam' : 'multies';
  ui.sig = null;
  render();
  schedule();
  const main = document.querySelector('.mx-main');
  if (main) main.scrollTop = scene.scroll ? main.scrollHeight : 0;
  if (!NARROW.matches) surfaceEl(scene.show === 'multies' ? 'multies' : scene.show).scrollIntoView({ block: 'nearest' });
}

function reset() {
  clearTimers();
  ui.codeStart.clear();
  ui.opts = { ...DEFAULTS };
  ui.log = [];
  ui.shown = B;
  ui.companion = 'multies';
  ui.search = { [B]: '', [S]: '' };
  ui.lastTrigger = {};
  recompute();
  ui.sig = null;
  render();
}

document.getElementById('review-body').addEventListener('click', e => {
  const seg = e.target.closest('[data-seg]');
  if (seg) {
    const { seg: key, value } = seg.dataset;
    if (key === 'shown') ui.shown = value;
    else if (key === 'theme') ui.theme = value;
    else if (key === 'answer') ui.answer = value;
    else { ui.opts = { ...ui.opts, [key]: value }; clearTimers(); recompute(); }
    render();
    schedule();
    return;
  }
  const ev = e.target.closest('[data-event]');
  if (ev && !ev.disabled) {
    const def = EVENTS.find(x => x.id === ev.dataset.event);
    dispatch(def.action(ui.world), null);
    return;
  }
  const scene = e.target.closest('[data-scene]');
  if (scene) {
    jump(scene.dataset.scene);
    drawer.close();
    moveFocus(NARROW.matches ? ui.shown : (ui.shown === 'multies' ? 'multies' : ui.shown === S ? S : B));
    return;
  }
  if (e.target.closest('[data-reset]')) { reset(); drawer.close(); moveFocus(B); }
});

// On a phone the review button floats at the edge; drag it up or down if it
// covers something.
const fab = document.getElementById('review-open');
let fabDrag = null;
fab.addEventListener('pointerdown', e => {
  delete fab.dataset.dragged;
  if (!NARROW.matches) return;
  fabDrag = { id: e.pointerId, y: e.clientY, top: fab.getBoundingClientRect().top, moved: false };
  fab.setPointerCapture(e.pointerId);
});
fab.addEventListener('pointermove', e => {
  if (!fabDrag || e.pointerId !== fabDrag.id) return;
  const dy = e.clientY - fabDrag.y;
  if (Math.abs(dy) > 10) { fabDrag.moved = true; fab.classList.add('is-dragging'); }
  if (fabDrag.moved) fab.style.setProperty('--fab-y', `${Math.min(innerHeight - 56, Math.max(8, fabDrag.top + dy))}px`);
});
const fabUp = () => { if (!fabDrag) return; if (fabDrag.moved) fab.dataset.dragged = '1'; fabDrag = null; fab.classList.remove('is-dragging'); };
fab.addEventListener('pointerup', fabUp);
fab.addEventListener('pointercancel', fabUp);
fab.addEventListener('click', () => {
  if (fab.dataset.dragged) { delete fab.dataset.dragged; return; }
  drawer.showModal();
});
document.getElementById('review-close').addEventListener('click', () => drawer.close());
drawer.addEventListener('click', e => { if (e.target === drawer) drawer.close(); });

document.querySelectorAll('[data-companion]').forEach(b => b.addEventListener('click', () => { ui.companion = b.dataset.companion; render(); schedule(); }));

const tag = document.getElementById('sample-tag');
const note = document.getElementById('sample-note');
tag.addEventListener('click', () => { const open = note.hidden; note.hidden = !open; tag.setAttribute('aria-expanded', String(open)); });

NARROW.addEventListener('change', () => { render(); schedule(); });

// The browser check drives the same entry points a reviewer uses.
window.mnetPrototype = Object.freeze({ catalog: CATALOG.map(c => ({ id: c.id, show: c.show, view: c.view, banner: c.banner || '' })), jump, reset });

if (PARAMS.get('scene')) jump(PARAMS.get('scene')); else render();
schedule();
