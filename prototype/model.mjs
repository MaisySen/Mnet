// Mnet for Multies: the design prototype's state model.
// Pure functions over plain data. There are no timers, storage, network calls
// or device APIs here: nothing in this file can sign in, join a network,
// capture a screen or control a device. The app replays a list of actions
// through step() to draw every screen, so the drawer, the tests and the
// browser check all reach a screen the same way a person would.

export const B = 'bidur-s23'; // the phone being reviewed
export const S = 'sam-phone'; // a second simulated phone, for the other side of a request
export const PHONES = [B, S];
export const ANSWER_SECONDS = 30;
export const CODE_SECONDS = 300;

export const OPTIONS = Object.freeze({
  workspaces: ['one', 'several'],
  team: ['usual', 'empty', 'large'],
  role: ['admin', 'member'],
  signedIn: ['yes', 'no'],
  quality: ['good', 'slow'],
});
export const DEFAULTS = Object.freeze({ workspaces: 'one', team: 'usual', role: 'admin', signedIn: 'yes', quality: 'good' });

// Sample people, workspaces and devices. Addresses are from the shared
// 100.64.0.0/10 range and belong to nobody.
export const FIXTURES = Object.freeze({
  people: {
    bidur: { name: 'Bidur', color: 'blue' },
    sam: { name: 'Sam', color: 'teal' },
    maya: { name: 'Maya', color: 'purple' },
  },
  workspaces: [
    { id: 'fintex', name: 'Fintex', color: 'green', roles: { bidur: 'admin', sam: 'member', maya: 'admin' } },
    { id: 'harbour', name: 'Harbour Studio', color: 'amber', roles: { bidur: 'member', maya: 'admin' }, extra: true },
    { id: 'northwind', name: 'Northwind', color: 'red', roles: { bidur: 'member', sam: 'admin' }, extra: true },
  ],
  phones: {
    [B]: { owner: 'bidur', name: "Bidur's Galaxy S23", platform: 'Android phone', address: '100.64.0.7' },
    [S]: { owner: 'sam', name: "Sam's phone", platform: 'Android phone', address: '100.64.0.12' },
  },
  devices: [
    { id: 'bidur-pc', name: "Bidur's PC", owner: 'bidur', kind: 'desktop', platform: 'Windows computer', ws: 'fintex', online: true, address: '100.64.0.3' },
    { id: 'sam-laptop', name: "Sam's laptop", owner: 'sam', kind: 'laptop', platform: 'Windows laptop', ws: 'fintex', online: false, lastSeen: '2h ago', address: '100.64.0.14' },
    { id: 'office-laptop', name: 'Office laptop', owner: 'maya', kind: 'laptop', platform: 'Windows laptop', ws: 'fintex', online: true, address: '100.64.0.21' },
    { id: 'maya-phone', name: "Maya's phone", owner: 'maya', kind: 'phone', platform: 'Android phone', ws: 'fintex', online: false, lastSeen: 'yesterday', address: '100.64.0.22' },
    { id: 'sam-tablet', name: "Sam's tablet", owner: 'sam', kind: 'tablet', platform: 'Android tablet', ws: 'fintex', online: false, lastSeen: '3d ago', address: '100.64.0.15', large: true },
    { id: 'reception-tablet', name: 'Reception tablet', owner: 'maya', kind: 'tablet', platform: 'Android tablet', ws: 'fintex', online: true, address: '100.64.0.23', large: true },
    { id: 'meeting-pc', name: 'Meeting room PC', owner: 'maya', kind: 'desktop', platform: 'Windows computer', ws: 'fintex', online: true, address: '100.64.0.24', large: true },
    { id: 'maya-home-pc', name: "Maya's home PC", owner: 'maya', kind: 'desktop', platform: 'Windows computer', ws: 'fintex', online: false, lastSeen: '5h ago', address: '100.64.0.25', large: true },
    { id: 'studio-imac', name: 'Studio computer', owner: 'maya', kind: 'desktop', platform: 'Windows computer', ws: 'harbour', online: true, address: '100.64.1.4' },
    { id: 'maya-work-phone', name: "Maya's work phone", owner: 'maya', kind: 'phone', platform: 'Android phone', ws: 'harbour', online: false, lastSeen: '3d ago', address: '100.64.1.5' },
    { id: 'northwind-laptop', name: "Sam's work laptop", owner: 'sam', kind: 'laptop', platform: 'Windows laptop', ws: 'northwind', online: true, address: '100.64.2.6' },
  ],
});

// Every sentence and label the plan fixes. The app draws from here and the
// tests compare these with the plan word for word.
export const COPY = Object.freeze({
  welcome: { title: "Your team's devices, one tap away", button: 'Continue with Multies', invite: 'Have an invite link?' },
  vpn: { title: 'One last step', text: "Android will ask to set up a VPN. That is how Mnet reaches your team's devices. Nothing else on your phone changes.", button: 'Continue' },
  connected: ws => `Connected · ${ws}`,
  myDevices: 'My devices',
  team: 'Team',
  share: 'Share my screen',
  sheet: { view: 'View screen', copy: 'Copy address', details: 'Details' },
  asking: name => `Asking ${name}…`,
  viewer: { end: 'End', control: 'Ask for control', good: 'Good', slow: 'Slow', cancel: 'Cancel' },
  host: { decline: 'Decline', allow: 'Allow', viewing: name => `${name} is viewing`, stop: 'Stop' },
  settings: { name: 'Device name', workspace: 'Workspace', notifications: 'Notifications', advanced: 'Advanced', support: 'Privacy and support', signOut: 'Sign out' },
  advanced: { invite: 'Invite link', manual: 'Manual setup', technical: 'Technical details' },
  pathB: { add: 'Add a device', open: 'Open in Mnet', confirm: ws => `Add this phone to ${ws}?` },
  states: {
    offline: { text: () => "You're offline. Mnet will reconnect by itself.", button: null },
    multiesDown: { text: () => "Can't reach Multies right now.", button: 'Try again' },
    signInCancelled: { text: () => null, button: 'Continue with Multies' },
    empty: { text: () => 'Only this phone so far.', button: 'Add a device' },
    deviceOffline: { text: when => `Last seen ${when}`, button: null },
    declined: { text: name => `${name} declined.`, button: 'Ask again' },
    noAnswer: { text: name => `No answer from ${name}.`, button: 'Ask again' },
    noAccess: { text: ws => `You no longer have access to ${ws}.`, button: 'Choose another workspace' },
    removed: { text: ws => `This phone was removed from ${ws}.`, button: 'Join again' },
    vpnRefused: { text: () => 'Mnet needs the VPN permission to work.', button: 'Allow' },
    battery: { text: () => 'Battery saver is stopping Mnet.', button: 'Open battery settings' },
  },
});

const ACTIVE = ['asking', 'consent', 'live'];

function freshPhone(id, enrolledIn, signedIn) {
  const f = FIXTURES.phones[id];
  return {
    id, owner: f.owner, suggested: f.name,
    ws: enrolledIn, vpn: !!enrolledIn, on: true, offline: false,
    notif: enrolledIn ? 'allowed' : 'unasked', battery: 'none', multiesSession: signedIn,
    screen: enrolledIn ? 'home' : 'welcome', arg: null, sheet: null, browser: null, system: null,
    result: null, toast: null, refreshing: false, after: null,
  };
}

export function initial(options = {}) {
  const o = { ...DEFAULTS, ...options };
  for (const [k, v] of Object.entries(o)) if (!OPTIONS[k] || !OPTIONS[k].includes(v)) throw Error(`unknown option ${k}=${v}`);
  const roles = {};
  for (const ws of FIXTURES.workspaces) {
    roles[ws.id] = { ...ws.roles };
    if (ws.extra && o.workspaces === 'one') delete roles[ws.id].bidur;
  }
  roles.fintex.bidur = o.role;
  const empty = o.team === 'empty';
  const devices = FIXTURES.devices
    .filter(d => !(empty && d.ws === 'fintex') && (!d.large || o.team === 'large'))
    .map(d => ({ ...d }));
  if (!empty) devices.push(registryEntry(S, "Sam's phone", 'fintex'));
  return {
    o, roles, devices, seq: 0, multiesDown: false,
    phones: { [B]: freshPhone(B, null, o.signedIn === 'yes'), [S]: freshPhone(S, empty ? null : 'fintex', true) },
    sessions: [], codes: [], multies: { dialog: null },
  };
}

function registryEntry(id, name, ws) {
  const f = FIXTURES.phones[id];
  return { id, name, owner: f.owner, kind: 'phone', platform: f.platform, ws, address: f.address, simulated: true };
}

// ---------- queries ----------

export const person = id => FIXTURES.people[id];
export const workspace = id => FIXTURES.workspaces.find(w => w.id === id);
export const device = (w, id) => w.devices.find(d => d.id === id);
export const isMember = (w, ws, who) => !!(w.roles[ws] && w.roles[ws][who]);
export const workspacesOf = (w, who) => FIXTURES.workspaces.filter(ws => isMember(w, ws.id, who)).map(ws => ws.id);

export function connected(w, id) {
  const p = w.phones[id];
  return !!(p && p.ws && p.vpn && p.on && !p.offline && device(w, id));
}

export function online(w, id) {
  const d = device(w, id);
  if (!d) return false;
  return d.simulated ? connected(w, id) : !!d.online;
}

// What the status line at the top of Home says. Only 'connected' is drawn as
// Connected, and it needs enrolment, the VPN permission and the switch on.
export function phoneStatus(w, id) {
  const p = w.phones[id];
  if (!p.ws || !device(w, id)) return 'none';
  if (!p.vpn) return 'waiting';
  if (!p.on) return 'off';
  if (p.offline) return 'offline';
  return 'connected';
}

export const activeSession = (w, id) => w.sessions.find(s => ACTIVE.includes(s.status) && (s.viewer === id || s.host === id)) || null;
export const sessionById = (w, sid) => w.sessions.find(s => s.id === sid) || null;

export function canRemove(w, id) {
  const d = device(w, id);
  if (!d || d.ws !== 'fintex') return false;
  const role = w.roles.fintex.bidur;
  return d.owner === 'bidur' || role === 'admin' || role === 'owner';
}

const sortDevices = (w, list, selfId) => [...list].sort((a, b) =>
  (b.id === selfId) - (a.id === selfId) || online(w, b.id) - online(w, a.id) || a.name.localeCompare(b.name));

// Home: My devices, then Team grouped by person, people with someone online first.
export function homeGroups(w, id) {
  const p = w.phones[id];
  const inWs = w.devices.filter(d => d.ws === p.ws);
  const mine = sortDevices(w, inWs.filter(d => d.owner === p.owner), id);
  const people = [...new Set(inWs.filter(d => d.owner !== p.owner).map(d => d.owner))];
  const anyOnline = g => g.devices.some(d => online(w, d.id));
  const team = people.map(who => ({ who, devices: sortDevices(w, inWs.filter(d => d.owner === who), null) }))
    .sort((a, c) => anyOnline(c) - anyOnline(a) || person(a.who).name.localeCompare(person(c.who).name));
  return { mine, team, count: inWs.length };
}

// Multies Devices page for Bidur on a computer: grouped by person, you first.
export function multiesGroups(w) {
  const inWs = w.devices.filter(d => d.ws === 'fintex');
  const people = [...new Set(inWs.map(d => d.owner))].sort((a, b) => (b === 'bidur') - (a === 'bidur') || person(a).name.localeCompare(person(b).name));
  return people.map(who => ({ who, devices: sortDevices(w, inWs.filter(d => d.owner === who), null) }));
}

// The layers a phone shows, top first: Android dialog, Mnet overlay, in-app
// browser, sheet, screen. A host's banner stays above every screen.
export function phoneView(w, id) {
  const p = w.phones[id];
  const s = activeSession(w, id);
  let screen = p.screen, overlay = null, banner = null;
  if (p.result) screen = 'view-result';
  if (s && s.viewer === id && (s.by === 'viewer' || s.status === 'live')) screen = 'viewing';
  if (s && s.host === id) {
    if (s.status === 'consent') overlay = 'capture';
    else if (s.status === 'asking' && s.by === 'viewer') overlay = 'incoming';
    else if (s.status === 'asking') banner = 'waiting';
    else { banner = 'live'; if (s.control === 'asking') overlay = 'control'; }
  }
  if (s && s.viewer === id && s.by === 'host' && s.status === 'asking') overlay = 'offer';
  return { screen, sheet: p.sheet, browser: p.browser, system: p.system, overlay, banner, session: s, toast: p.toast, status: phoneStatus(w, id) };
}

// A single name for the top layer of a surface, used by the catalog checks.
export function viewKey(w, surface) {
  if (surface === 'multies') {
    const d = w.multies.dialog;
    if (!isMember(w, 'fintex', 'bidur')) return 'no-access';
    if (d && d.type === 'add') return codeState(w, d.code) === 'expired' ? 'dialog-expired' : 'dialog-add';
    if (d) return 'dialog-' + d.type;
    return w.devices.some(x => x.ws === 'fintex') ? 'devices' : 'empty';
  }
  const v = phoneView(w, surface);
  if (v.system) return 'system-' + v.system;
  if (v.overlay) return v.overlay;
  if (v.browser) return 'browser-' + v.browser.page;
  if (v.sheet) return 'sheet-' + v.sheet.type;
  return v.screen;
}

export const codeState = (w, code) => (w.codes.find(c => c.id === code) || { status: 'missing' }).status;

// ---------- transitions ----------

const setPhone = (w, id, patch) => ({ ...w, phones: { ...w.phones, [id]: { ...w.phones[id], ...patch } } });
const setSession = (w, sid, patch) => ({ ...w, sessions: w.sessions.map(s => s.id === sid ? { ...s, ...patch } : s) });
const nextId = (w, prefix) => [{ ...w, seq: w.seq + 1 }, `${prefix}${w.seq + 1}`];
const clean = name => {
  const t = typeof name === 'string' ? name.replace(/[\u0000-\u001f\u007f]/g, '').trim() : '';
  return t.length >= 1 && t.length <= 40 ? t : null;
};
const calm = { sheet: null, browser: null, system: null, result: null, after: null, refreshing: false };

// Ends every live or pending session touching a device. Viewers that were
// watching are told the picture ended; nothing is resumed later.
function endSessionsFor(w, id, reason) {
  let next = w;
  for (const s of w.sessions) {
    if (!ACTIVE.includes(s.status) || (s.viewer !== id && s.host !== id)) continue;
    next = setSession(next, s.id, { status: s.status === 'live' ? 'ended' : 'cancelled', control: 'off', reason });
    const other = s.viewer === id ? s.host : s.viewer;
    if (next.phones[other] && s.status === 'live') next = setPhone(next, other, { toast: s.viewer === other ? 'viewEnded' : 'shareEnded' });
  }
  return next;
}

function unregister(w, id, reason) {
  let next = endSessionsFor(w, id, reason);
  next = { ...next, devices: next.devices.filter(d => d.id !== id) };
  for (const ph of PHONES) {
    const p = next.phones[ph];
    if (p.sheet && p.sheet.id === id) next = setPhone(next, ph, { sheet: null });
    if (p.screen === 'details' && p.arg === id) next = setPhone(next, ph, { screen: 'home', arg: null });
  }
  return next;
}

function enroll(w, id, ws, name) {
  const p = w.phones[id];
  let next = w;
  if (p.ws && p.ws !== ws) next = endSessionsFor(next, id, 'switched');
  next = { ...next, devices: [...next.devices.filter(d => d.id !== id), registryEntry(id, name, ws)] };
  return setPhone(next, id, { ...calm, ws, arg: null, screen: p.vpn ? 'home' : 'vpn-explain' });
}

function openMulties(w, id, purpose, target) {
  if (w.multiesDown) return setPhone(w, id, { ...calm, screen: 'multies-down', after: purpose === 'join' ? null : purpose });
  const p = w.phones[id];
  return setPhone(w, id, { sheet: null, system: null, browser: { page: p.multiesSession ? 'allow' : 'signin', purpose, ws: target || null } });
}

// Workspaces offered on the Allow page, last used first.
export function allowChoices(w, id) {
  const p = w.phones[id];
  const b = p.browser || {};
  if (b.purpose === 'switch' && b.ws) return [b.ws];
  let list = workspacesOf(w, p.owner);
  if (b.purpose === 'choose' && p.arg) list = list.filter(x => x !== p.arg);
  return list;
}

function canView(w, viewer, host) {
  const v = w.phones[viewer];
  const d = device(w, host);
  return !!(connected(w, viewer) && d && d.ws === v.ws && host !== viewer && online(w, host) && !activeSession(w, viewer) && !activeSession(w, host));
}

// Your own computer opens without asking, and you take control of it yourself.
export const ownComputer = (w, s) => { const d = device(w, s.host); return !!(d && d.kind !== 'phone' && d.owner === (device(w, s.viewer) || {}).owner); };

function ask(w, viewer, host) {
  if (!canView(w, viewer, host)) return undefined;
  const d = device(w, host);
  const [w2, sid] = nextId(w, 's');
  // Your own computer opens without asking. Phones always ask their owner.
  const own = d.owner === w.phones[viewer].owner && d.kind !== 'phone';
  const s = { id: sid, viewer, host, by: 'viewer', status: own ? 'live' : 'asking', control: 'off', reason: null };
  return setPhone({ ...w2, sessions: [...w2.sessions, s] }, viewer, { sheet: null, result: null });
}

function hostAnswer(w, s, allow) {
  if (!s || s.status !== 'asking' || s.by !== 'viewer') return undefined;
  if (!allow) {
    const next = setSession(w, s.id, { status: 'declined' });
    return next.phones[s.viewer] ? setPhone(next, s.viewer, { result: s.id }) : next;
  }
  // A simulated phone still has to accept Android's capture prompt. Other
  // devices answer in one step.
  return setSession(w, s.id, { status: w.phones[s.host] ? 'consent' : 'live' });
}

function viewerAnswer(w, s, watch) {
  if (!s || s.status !== 'asking' || s.by !== 'host') return undefined;
  const next = setSession(w, s.id, { status: watch ? 'live' : 'declined' });
  return watch || !next.phones[s.host] ? next : setPhone(next, s.host, { toast: 'notNow' });
}

function controlAnswer(w, s, allow) {
  if (!s || s.status !== 'live' || s.control !== 'asking') return undefined;
  const next = setSession(w, s.id, { control: allow ? 'on' : 'off' });
  return allow || !next.phones[s.viewer] ? next : setPhone(next, s.viewer, { toast: 'controlDeclined' });
}

// Notifications are asked for only when first needed: the first Share my
// screen, or once the first incoming request has been answered.
function askNotifications(w, id) {
  return w.phones[id].notif === 'unasked' ? setPhone(w, id, { system: 'notif', after: null }) : w;
}

function createCode(w, ws, by) {
  const [w2, code] = nextId(w, 'c');
  return [{ ...w2, codes: [...w2.codes, { id: code, ws, by, status: 'live', usedBy: null }] }, code];
}

export function step(w, action) {
  const a = typeof action === 'string' ? { type: action } : action;
  if (!a || typeof a.type !== 'string') return w;
  let base = w;
  if (PHONES.includes(a.on) && w.phones[a.on].toast && a.type !== 'TOAST_DONE') base = setPhone(w, a.on, { toast: null });
  const next = a.on === 'world' ? worldEvent(base, a) : a.on === 'multies' ? multiesAction(base, a) : PHONES.includes(a.on) ? phoneAction(base, a.on, a) : undefined;
  return next === undefined ? w : next;
}

function worldEvent(w, a) {
  const id = a.phone || B;
  const p = w.phones[id];
  switch (a.type) {
    case 'GO_OFFLINE': return p.offline ? undefined : setPhone(endSessionsFor(w, id, 'offline'), id, { offline: true, refreshing: false });
    case 'GO_ONLINE': return p.offline ? setPhone(w, id, { offline: false }) : undefined;
    case 'MULTIES_DOWN': return w.multiesDown ? undefined : { ...w, multiesDown: true };
    case 'MULTIES_UP': return w.multiesDown ? { ...w, multiesDown: false } : undefined;
    case 'BATTERY_SAVER': return connected(w, id) && p.battery === 'none' ? setPhone(w, id, { battery: 'shown' }) : undefined;
    case 'MEMBER_REMOVED': {
      const ws = a.ws || 'fintex', who = a.person || 'bidur';
      if (!isMember(w, ws, who)) return undefined;
      const roles = { ...w.roles, [ws]: { ...w.roles[ws] } };
      delete roles[ws][who];
      let next = { ...w, roles };
      for (const d of w.devices.filter(x => x.ws === ws && x.owner === who)) next = unregister(next, d.id, 'membership');
      for (const ph of PHONES) {
        if (next.phones[ph].owner === who && next.phones[ph].ws === ws) next = setPhone(next, ph, { ...calm, ws: null, screen: 'no-access', arg: ws });
      }
      if (next.multies.dialog && next.multies.dialog.type === 'remove' && !device(next, next.multies.dialog.id)) next = { ...next, multies: { dialog: null } };
      return next;
    }
    // Someone on another phone asks to view (the drawer's "Sam asks").
    case 'ASK': return PHONES.includes(a.viewer) ? ask(w, a.viewer, a.host) : undefined;
    case 'CODE_EXPIRED': {
      const c = w.codes.find(x => x.id === a.code);
      return c && c.status === 'live' ? { ...w, codes: w.codes.map(x => x === c ? { ...x, status: 'expired' } : x) } : undefined;
    }
    case 'NO_ANSWER': {
      const s = sessionById(w, a.session);
      if (!s || s.status !== 'asking') return undefined;
      let next = setSession(w, s.id, { status: 'no-answer' });
      if (s.by === 'viewer' && next.phones[s.viewer]) next = setPhone(next, s.viewer, { result: s.id });
      if (s.by === 'host' && next.phones[s.host]) next = setPhone(next, s.host, { toast: 'noAnswerShare' });
      return next;
    }
    // Answers from devices that are not simulated phones. A simulated phone
    // answers only through its own screen.
    case 'HOST_ANSWER': { const s = sessionById(w, a.session); return s && !w.phones[s.host] ? hostAnswer(w, s, a.answer === 'allow') : undefined; }
    case 'VIEWER_ANSWER': { const s = sessionById(w, a.session); return s && !w.phones[s.viewer] ? viewerAnswer(w, s, a.answer === 'allow') : undefined; }
    case 'CONTROL_ANSWER': { const s = sessionById(w, a.session); return s && !w.phones[s.host] ? controlAnswer(w, s, a.answer === 'allow') : undefined; }
  }
  return undefined;
}

function multiesAction(w, a) {
  const dialog = w.multies.dialog;
  switch (a.type) {
    case 'OPEN_ADD': case 'NEW_CODE': {
      if (a.type === 'NEW_CODE' && !(dialog && dialog.type === 'add')) return undefined;
      const [next, code] = createCode(w, 'fintex', 'bidur');
      return { ...next, multies: { dialog: { type: 'add', code } } };
    }
    case 'CLOSE_DIALOG': return dialog ? { ...w, multies: { dialog: null } } : undefined;
    case 'REMOVE_ASK': return canRemove(w, a.id) ? { ...w, multies: { dialog: { type: 'remove', id: a.id } } } : undefined;
    case 'REMOVE_CONFIRM': {
      if (!dialog || dialog.type !== 'remove' || !canRemove(w, dialog.id)) return undefined;
      const id = dialog.id;
      const ws = device(w, id).ws;
      let next = unregister(w, id, 'removed');
      if (next.phones[id]) next = setPhone(next, id, { ...calm, ws: null, screen: 'removed', arg: ws });
      return { ...next, multies: { dialog: null } };
    }
  }
  return undefined;
}

function phoneAction(w, id, a) {
  const p = w.phones[id];
  const v = phoneView(w, id);
  const s = v.session;
  const t = a.type;

  if (t === 'TOAST_DONE') return p.toast ? setPhone(w, id, { toast: null }) : undefined;
  if (t === 'REFRESH_DONE') return p.refreshing ? setPhone(w, id, { refreshing: false }) : undefined;

  // Android dialogs come first: nothing underneath can be pressed.
  if (v.system === 'vpn') {
    if (t === 'VPN_OK') return setPhone(w, id, { system: null, vpn: true, screen: 'home', arg: null });
    if (t === 'VPN_CANCEL') return setPhone(w, id, { system: null, screen: 'vpn-refused', arg: null });
    return undefined;
  }
  if (v.system === 'notif') {
    if (t !== 'NOTIF_ALLOW' && t !== 'NOTIF_DENY') return undefined;
    const patch = { system: null, notif: t === 'NOTIF_ALLOW' ? 'allowed' : 'denied', after: null };
    return setPhone(w, id, p.after === 'share' ? { ...patch, sheet: { type: 'share' } } : patch);
  }

  // A camera scan opens the Multies page in the phone's browser, over whatever
  // Mnet was showing.
  if (t === 'SCAN') return w.codes.some(c => c.id === a.code) ? setPhone(w, id, { ...calm, screen: 'web-add', arg: a.code }) : undefined;

  // Host side of a session.
  if (s && s.host === id) {
    if (v.overlay === 'capture') {
      if (t === 'CAPTURE_START') return s.by === 'viewer' ? askNotifications(setSession(w, s.id, { status: 'live' }), id) : setSession(w, s.id, { status: 'asking' });
      if (t === 'CAPTURE_CANCEL') {
        if (s.by === 'host') return setSession(w, s.id, { status: 'cancelled' });
        const next = setSession(w, s.id, { status: 'declined' });
        return askNotifications(next.phones[s.viewer] ? setPhone(next, s.viewer, { result: s.id }) : next, id);
      }
      return undefined;
    }
    if (v.overlay === 'incoming') {
      if (t === 'ALLOW_VIEW') return hostAnswer(w, s, true);
      if (t === 'DECLINE_VIEW') return askNotifications(hostAnswer(w, s, false), id);
      return undefined;
    }
    if (v.overlay === 'control') {
      if (t === 'ALLOW_CONTROL') return controlAnswer(w, s, true);
      if (t === 'DECLINE_CONTROL') return controlAnswer(w, s, false);
      if (t !== 'STOP') return undefined;
    }
    if (t === 'STOP') {
      const next = setSession(w, s.id, { status: s.status === 'live' ? 'ended' : 'cancelled', control: 'off', reason: 'host' });
      return s.status === 'live' && next.phones[s.viewer] ? setPhone(next, s.viewer, { toast: 'shareStopped' }) : next;
    }
  }

  // Viewer side of a session.
  if (s && s.viewer === id) {
    if (v.overlay === 'offer') {
      if (t === 'WATCH') return viewerAnswer(w, s, true);
      if (t === 'NOT_NOW') return viewerAnswer(w, s, false);
      return undefined;
    }
    if (v.screen === 'viewing') {
      if (t === 'CANCEL_ASK' && s.status !== 'live') return setSession(w, s.id, { status: 'cancelled', reason: 'viewer' });
      if (t === 'END' && s.status === 'live') {
        const next = setSession(w, s.id, { status: 'ended', control: 'off', reason: 'viewer' });
        return next.phones[s.host] ? setPhone(next, s.host, { toast: 'viewerLeft' }) : next;
      }
      if (t === 'ASK_CONTROL' && s.status === 'live' && s.control === 'off') return setSession(w, s.id, { control: ownComputer(w, s) ? 'on' : 'asking' });
      if (t === 'RELEASE_CONTROL' && s.status === 'live' && s.control !== 'off') return setSession(w, s.id, { control: 'off' });
      return undefined;
    }
  }

  // In-app browser showing the Multies page.
  if (p.browser) {
    const b = p.browser;
    if (t === 'CLOSE_BROWSER') return setPhone(w, id, { browser: null });
    if (b.page === 'signin' && t === 'SIGN_IN') return setPhone(w, id, { browser: { ...b, page: 'allow' }, multiesSession: true });
    if (b.page === 'allow') {
      const choices = allowChoices(w, id);
      if (t === 'DECLINE') return setPhone(w, id, { browser: null });
      if (t === 'ALLOW') {
        const ws = a.ws && choices.includes(a.ws) ? a.ws : choices[0];
        if (!ws || !isMember(w, ws, p.owner)) return undefined;
        return enroll(w, id, ws, clean(a.name) || (device(w, id) || {}).name || p.suggested);
      }
    }
    return undefined;
  }

  // Sheets over the current screen.
  if (p.sheet) {
    const sh = p.sheet;
    if (t === 'CLOSE_SHEET') return setPhone(w, id, { sheet: null });
    switch (sh.type) {
      case 'device':
        if (t === 'VIEW') return ask(w, id, sh.id);
        if (t === 'COPY_ADDRESS') return setPhone(w, id, { sheet: null, toast: 'copied' });
        if (t === 'DETAILS') return setPhone(w, id, { sheet: null, screen: 'details', arg: sh.id });
        return undefined;
      case 'workspaces':
        if (t === 'SWITCH_TO') {
          if (a.ws === p.ws) return setPhone(w, id, { sheet: null });
          return isMember(w, a.ws, p.owner) ? openMulties(w, id, 'switch', a.ws) : undefined;
        }
        return undefined;
      case 'share':
        if (t === 'SHARE_WITH') {
          if (!canView(w, a.target, id) && !(device(w, a.target) && !w.phones[a.target] && canViewFrom(w, a.target, id))) return undefined;
          const [w2, sid] = nextId(w, 's');
          const ses = { id: sid, viewer: a.target, host: id, by: 'host', status: 'consent', control: 'off', reason: null };
          return setPhone({ ...w2, sessions: [...w2.sessions, ses] }, id, { sheet: null });
        }
        return undefined;
      case 'invite':
        if (t === 'JOIN_INVITE') return joinByInvite(w, id);
        return undefined;
      case 'rename':
        if (t === 'RENAME') {
          const name = clean(a.name);
          if (!name || !device(w, id)) return undefined;
          return setPhone({ ...w, devices: w.devices.map(d => d.id === id ? { ...d, name } : d) }, id, { sheet: null });
        }
        return undefined;
      case 'signout':
        if (t === 'SIGN_OUT') return setPhone(unregister(w, id, 'signout'), id, { ...calm, ws: null, screen: 'welcome', arg: null, battery: 'none' });
        return undefined;
      case 'add-qr':
        return undefined;
    }
    return undefined;
  }

  // Result of a view request that did not go ahead.
  if (v.screen === 'view-result') {
    const old = sessionById(w, p.result);
    if (t === 'ASK_AGAIN') return ask(setPhone(w, id, { result: null }), id, old.host);
    if (t === 'DISMISS_RESULT') return setPhone(w, id, { result: null });
    return undefined;
  }

  switch (p.screen) {
    case 'welcome':
      if (t === 'CONTINUE') return openMulties(w, id, 'join');
      if (t === 'INVITE') return setPhone(w, id, { sheet: { type: 'invite' } });
      return undefined;
    case 'multies-down':
      if (t === 'RETRY') return w.multiesDown ? setPhone(w, id, { toast: 'stillDown' }) : openMulties(setPhone(w, id, { screen: p.ws ? 'home' : p.after === 'choose' ? 'no-access' : p.after === 'rejoin' ? 'removed' : 'welcome' }), id, p.after || 'join');
      return undefined;
    case 'vpn-explain':
      if (t === 'CONTINUE_VPN') return setPhone(w, id, { system: 'vpn' });
      return undefined;
    case 'vpn-refused':
      if (t === 'ALLOW_VPN') return setPhone(w, id, { system: 'vpn' });
      return undefined;
    case 'removed':
      if (t === 'JOIN_AGAIN') return openMulties(w, id, 'rejoin');
      return undefined;
    case 'no-access':
      if (t === 'CHOOSE_WORKSPACE') return openMulties(w, id, 'choose');
      return undefined;
    case 'web-add':
      if (t === 'OPEN_IN_MNET') return setPhone(w, id, { screen: redeemable(w, id, p.arg) ? 'add-confirm' : 'code-invalid' });
      if (t === 'CLOSE_WEB') return setPhone(w, id, { screen: p.ws && p.vpn ? 'home' : 'welcome', arg: null });
      return undefined;
    case 'add-confirm': {
      if (t === 'CANCEL_ADD') return setPhone(w, id, { screen: p.ws && p.vpn ? 'home' : 'welcome', arg: null });
      if (t !== 'ADD_PHONE') return undefined;
      const code = w.codes.find(c => c.id === p.arg);
      if (!redeemable(w, id, p.arg)) return setPhone(w, id, { screen: 'code-invalid' });
      let next = { ...w, codes: w.codes.map(c => c === code ? { ...c, status: 'used', usedBy: id } : c) };
      next = enroll(next, id, code.ws, clean(a.name) || p.suggested);
      const d = next.multies.dialog;
      if (d && d.type === 'add' && d.code === code.id) next = { ...next, multies: { dialog: { type: 'added', id } } };
      // The confirmation already said why Android asks; go straight to its dialog.
      return p.vpn ? next : setPhone(next, id, { screen: 'add-confirm', system: 'vpn' });
    }
    case 'code-invalid':
      if (t === 'CONTINUE') return openMulties(setPhone(w, id, { screen: p.ws && p.vpn ? 'home' : 'welcome', arg: null }), id, 'join');
      return undefined;
    case 'home': {
      if (!p.ws || !device(w, id)) return undefined;
      switch (t) {
        case 'OPEN_DEVICE': return device(w, a.id) && device(w, a.id).ws === p.ws ? setPhone(w, id, { sheet: { type: 'device', id: a.id } }) : undefined;
        case 'VIEW': return ask(w, id, a.target);
        case 'REFRESH': return connected(w, id) && !p.refreshing ? setPhone(w, id, { refreshing: true }) : undefined;
        case 'OPEN_WORKSPACES': return setPhone(w, id, { sheet: { type: 'workspaces' } });
        case 'SETTINGS': return setPhone(w, id, { screen: 'settings' });
        case 'TURN_ON': return p.on ? undefined : setPhone(w, id, { on: true });
        case 'ADD_DEVICE': { const [next, code] = createCode(w, p.ws, p.owner); return setPhone(next, id, { sheet: { type: 'add-qr', code } }); }
        case 'BATTERY_OPEN': return p.battery === 'shown' ? setPhone(w, id, { battery: 'done', screen: 'battery' }) : undefined;
        case 'BATTERY_DISMISS': return p.battery === 'shown' ? setPhone(w, id, { battery: 'done' }) : undefined;
        case 'SHARE':
          if (!connected(w, id) || activeSession(w, id)) return undefined;
          return p.notif === 'unasked' ? setPhone(w, id, { system: 'notif', after: 'share' }) : setPhone(w, id, { sheet: { type: 'share' } });
      }
      return undefined;
    }
    case 'details':
      if (t === 'BACK') return setPhone(w, id, { screen: 'home', arg: null });
      return undefined;
    case 'battery':
      if (t === 'BACK' || t === 'BATTERY_PICK') return setPhone(w, id, { screen: 'home' });
      return undefined;
    case 'settings':
      switch (t) {
        case 'BACK': return setPhone(w, id, { screen: 'home' });
        case 'RENAME_OPEN': return device(w, id) ? setPhone(w, id, { sheet: { type: 'rename' } }) : undefined;
        case 'OPEN_WORKSPACES': return setPhone(w, id, { sheet: { type: 'workspaces' } });
        case 'TOGGLE_ON': return setPhone(p.on ? endSessionsFor(w, id, 'off') : w, id, { on: !p.on });
        case 'TOGGLE_NOTIF': return p.notif === 'unasked' ? setPhone(w, id, { system: 'notif' }) : setPhone(w, id, { notif: p.notif === 'allowed' ? 'denied' : 'allowed' });
        case 'ADVANCED': return setPhone(w, id, { screen: 'advanced' });
        case 'SUPPORT': return setPhone(w, id, { screen: 'support' });
        case 'SIGN_OUT_ASK': return setPhone(w, id, { sheet: { type: 'signout' } });
      }
      return undefined;
    case 'advanced':
      if (t === 'BACK') return setPhone(w, id, { screen: 'settings' });
      if (t === 'INVITE') return setPhone(w, id, { sheet: { type: 'invite' } });
      if (t === 'MANUAL') return setPhone(w, id, { screen: 'manual' });
      if (t === 'TECH') return setPhone(w, id, { screen: 'technical' });
      return undefined;
    case 'manual':
      if (t === 'BACK') return setPhone(w, id, { screen: 'advanced' });
      if (t === 'JOIN_MANUAL') return joinByInvite(w, id);
      return undefined;
    case 'technical':
      if (t === 'BACK') return setPhone(w, id, { screen: 'advanced' });
      return undefined;
    case 'support':
      if (t === 'BACK') return setPhone(w, id, { screen: 'settings' });
      if (t === 'SUPPORT_LINK') return setPhone(w, id, { toast: 'browser' });
      return undefined;
  }
  return undefined;
}

// The legacy invite link and manual setup join the sample workspace, Fintex,
// and only for someone who is still a member of it.
function joinByInvite(w, id) {
  const p = w.phones[id];
  if (!isMember(w, 'fintex', p.owner)) return setPhone(w, id, { sheet: null, toast: 'inviteInvalid' });
  return enroll(w, id, 'fintex', (device(w, id) || {}).name || p.suggested);
}

// A device added with a code joins as the device of the person who made the
// code. Each simulated phone has a fixed owner, so it can only redeem a live
// code its own owner made, in a workspace that owner still belongs to.
function redeemable(w, id, codeId) {
  const c = w.codes.find(x => x.id === codeId);
  const owner = w.phones[id].owner;
  return !!(c && c.status === 'live' && c.by === owner && isMember(w, c.ws, owner));
}

// A viewer that is not a simulated phone (a laptop, say) can be offered a share.
function canViewFrom(w, viewer, host) {
  const d = device(w, viewer);
  const h = w.phones[host];
  return !!(d && connected(w, host) && d.ws === h.ws && d.online && !activeSession(w, host) && !activeSession(w, viewer));
}

// ---------- catalog ----------
// Every screen and state the drawer can jump to. Each is reached by actions
// from initial(), never built by hand, so a jump obeys the same rules as a tap.

const b = (type, extra) => ({ on: B, type, ...extra });
const s = (type, extra) => ({ on: S, type, ...extra });
const m = (type, extra) => ({ on: 'multies', type, ...extra });
const world = (type, extra) => ({ on: 'world', type, ...extra });
const JOINED = [b('CONTINUE'), b('ALLOW'), b('CONTINUE_VPN'), b('VPN_OK')];
const ASK_SAM = [...JOINED, b('OPEN_DEVICE', { id: S }), b('VIEW')];
const WATCHING_SAM = [...ASK_SAM, s('ALLOW_VIEW'), s('CAPTURE_START')];
const SAM_ASKS = [...JOINED, s('OPEN_DEVICE', { id: B }), s('VIEW')];
const SHARING = [...JOINED, b('SHARE'), b('NOTIF_ALLOW'), b('SHARE_WITH', { target: S }), b('CAPTURE_START')];
const PATH_B = [m('OPEN_ADD'), b('SCAN', { code: 'c1' })];

export const CATALOG = Object.freeze([
  { id: 'welcome', group: 'Getting started', label: 'Welcome', show: B, view: 'welcome', actions: [] },
  { id: 'signin', group: 'Getting started', label: 'Multies sign-in', show: B, view: 'browser-signin', options: { signedIn: 'no' }, actions: [b('CONTINUE')] },
  { id: 'allow', group: 'Getting started', label: 'Allow', show: B, view: 'browser-allow', actions: [b('CONTINUE')] },
  { id: 'allow-several', group: 'Getting started', label: 'Allow, several workspaces', show: B, view: 'browser-allow', options: { workspaces: 'several' }, actions: [b('CONTINUE')] },
  { id: 'vpn-explain', group: 'Getting started', label: 'Before the VPN prompt', show: B, view: 'vpn-explain', actions: [b('CONTINUE'), b('ALLOW')] },
  { id: 'vpn-dialog', group: 'Getting started', label: "Android's VPN prompt", show: B, view: 'system-vpn', actions: [b('CONTINUE'), b('ALLOW'), b('CONTINUE_VPN')] },
  { id: 'invite', group: 'Getting started', label: 'Invite link', show: B, view: 'sheet-invite', actions: [b('INVITE')] },

  { id: 'home', group: 'Home', label: 'Home', show: B, view: 'home', actions: JOINED },
  { id: 'home-search', group: 'Home', label: 'Home with search', show: B, view: 'home', options: { team: 'large' }, actions: JOINED },
  { id: 'device-sheet', group: 'Home', label: 'Device sheet', show: B, view: 'sheet-device', actions: [...JOINED, b('OPEN_DEVICE', { id: S })] },
  { id: 'details', group: 'Home', label: 'Details', show: B, view: 'details', actions: [...JOINED, b('OPEN_DEVICE', { id: S }), b('DETAILS')] },
  { id: 'workspaces', group: 'Home', label: 'Switch workspace', show: B, view: 'sheet-workspaces', options: { workspaces: 'several' }, actions: [...JOINED, b('OPEN_WORKSPACES')] },
  { id: 'share-notif', group: 'Home', label: 'Notifications prompt', show: B, view: 'system-notif', actions: [...JOINED, b('SHARE')] },
  { id: 'share-pick', group: 'Home', label: 'Share my screen', show: B, view: 'sheet-share', actions: [...JOINED, b('SHARE'), b('NOTIF_ALLOW')] },
  { id: 'share-capture', group: 'Home', label: "Android's capture prompt", show: B, view: 'capture', actions: [...JOINED, b('SHARE'), b('NOTIF_ALLOW'), b('SHARE_WITH', { target: S })] },
  { id: 'share-offer', group: 'Home', label: 'Share offer on Sam\'s phone', show: S, view: 'offer', actions: SHARING },
  { id: 'share-live', group: 'Home', label: 'Sharing with Sam', show: B, view: 'home', banner: 'live', actions: [...SHARING, s('WATCH')] },

  { id: 'asking', group: 'Viewing', label: 'Asking Sam', show: B, view: 'viewing', actions: ASK_SAM },
  { id: 'sam-request', group: 'Viewing', label: "Request on Sam's phone", show: S, view: 'incoming', actions: ASK_SAM },
  { id: 'sam-capture', group: 'Viewing', label: "Sam's capture prompt", show: S, view: 'capture', actions: [...ASK_SAM, s('ALLOW_VIEW')] },
  { id: 'viewing', group: 'Viewing', label: 'Viewing', show: B, view: 'viewing', actions: WATCHING_SAM },
  { id: 'viewing-slow', group: 'Viewing', label: 'Viewing, slow', show: B, view: 'viewing', options: { quality: 'slow' }, actions: WATCHING_SAM },
  { id: 'sam-banner', group: 'Viewing', label: 'Bidur is viewing (Sam)', show: S, view: 'home', banner: 'live', actions: WATCHING_SAM },
  { id: 'control-request', group: 'Viewing', label: 'Control request', show: S, view: 'control', actions: [...WATCHING_SAM, b('ASK_CONTROL')] },
  { id: 'control-on', group: 'Viewing', label: 'In control', show: B, view: 'viewing', actions: [...WATCHING_SAM, b('ASK_CONTROL'), s('ALLOW_CONTROL')] },
  { id: 'view-own-pc', group: 'Viewing', label: 'Your own PC', show: B, view: 'viewing', actions: [...JOINED, b('OPEN_DEVICE', { id: 'bidur-pc' }), b('VIEW')] },

  { id: 'being-asked', group: 'Being viewed', label: 'Sam asks', show: B, view: 'incoming', actions: SAM_ASKS },
  { id: 'being-capture', group: 'Being viewed', label: "Android's capture prompt", show: B, view: 'capture', actions: [...SAM_ASKS, b('ALLOW_VIEW')] },
  { id: 'being-notif', group: 'Being viewed', label: 'Notifications prompt', show: B, view: 'system-notif', actions: [...SAM_ASKS, b('ALLOW_VIEW'), b('CAPTURE_START')] },
  { id: 'being-viewed', group: 'Being viewed', label: 'Sam is viewing', show: B, view: 'home', banner: 'live', actions: [...SAM_ASKS, b('ALLOW_VIEW'), b('CAPTURE_START'), b('NOTIF_ALLOW')] },
  { id: 'being-controlled', group: 'Being viewed', label: 'Sam asks for control', show: B, view: 'control', actions: [...SAM_ASKS, b('ALLOW_VIEW'), b('CAPTURE_START'), b('NOTIF_ALLOW'), s('ASK_CONTROL')] },

  { id: 'settings', group: 'Settings', label: 'Settings', show: B, view: 'settings', actions: [...JOINED, b('SETTINGS')] },
  { id: 'rename', group: 'Settings', label: 'Device name', show: B, view: 'sheet-rename', actions: [...JOINED, b('SETTINGS'), b('RENAME_OPEN')] },
  { id: 'advanced', group: 'Settings', label: 'Advanced', show: B, view: 'advanced', actions: [...JOINED, b('SETTINGS'), b('ADVANCED')] },
  { id: 'manual', group: 'Settings', label: 'Manual setup', show: B, view: 'manual', actions: [...JOINED, b('SETTINGS'), b('ADVANCED'), b('MANUAL')] },
  { id: 'technical', group: 'Settings', label: 'Technical details', show: B, view: 'technical', actions: [...JOINED, b('SETTINGS'), b('ADVANCED'), b('TECH')] },
  { id: 'support', group: 'Settings', label: 'Privacy and support', show: B, view: 'support', actions: [...JOINED, b('SETTINGS'), b('SUPPORT')] },
  { id: 'signout', group: 'Settings', label: 'Sign out', show: B, view: 'sheet-signout', actions: [...JOINED, b('SETTINGS'), b('SIGN_OUT_ASK')] },

  { id: 'multies-devices', group: 'Multies', label: 'Devices, admin', show: 'multies', view: 'devices', actions: JOINED },
  { id: 'multies-member', group: 'Multies', label: 'Devices, member', show: 'multies', view: 'devices', options: { role: 'member' }, actions: JOINED },
  { id: 'multies-empty', group: 'Multies', label: 'No devices yet', show: 'multies', view: 'empty', options: { team: 'empty' }, actions: [] },
  { id: 'multies-add', group: 'Multies', label: 'Add a device (QR)', show: 'multies', view: 'dialog-add', actions: [m('OPEN_ADD')] },
  { id: 'multies-expired', group: 'Multies', label: 'Code expired', show: 'multies', view: 'dialog-expired', actions: [m('OPEN_ADD'), world('CODE_EXPIRED', { code: 'c1' })] },
  { id: 'multies-remove', group: 'Multies', label: 'Remove a device', show: 'multies', view: 'dialog-remove', actions: [...JOINED, m('REMOVE_ASK', { id: B })] },
  { id: 'web-add', group: 'Multies', label: 'Open in Mnet page', show: B, view: 'web-add', actions: PATH_B },
  { id: 'add-confirm', group: 'Multies', label: 'Add this phone to Fintex?', show: B, view: 'add-confirm', actions: [...PATH_B, b('OPEN_IN_MNET')] },
  { id: 'add-vpn', group: 'Multies', label: "Android's VPN prompt (QR)", show: B, view: 'system-vpn', actions: [...PATH_B, b('OPEN_IN_MNET'), b('ADD_PHONE')] },
  { id: 'multies-added', group: 'Multies', label: 'Phone added', show: 'multies', view: 'dialog-added', actions: [...PATH_B, b('OPEN_IN_MNET'), b('ADD_PHONE'), b('VPN_OK')] },
  { id: 'code-used', group: 'Multies', label: 'Code already used', show: B, view: 'code-invalid', actions: [...PATH_B, b('OPEN_IN_MNET'), b('ADD_PHONE'), b('VPN_OK'), b('SCAN', { code: 'c1' }), b('OPEN_IN_MNET')] },
  { id: 'phone-add-qr', group: 'Multies', label: 'Add a device from the phone', show: B, view: 'sheet-add-qr', options: { team: 'empty' }, actions: [...JOINED, b('ADD_DEVICE')] },

  { id: 'state-offline', group: 'States', state: 'offline', label: 'No internet', show: B, view: 'home', actions: [...JOINED, world('GO_OFFLINE')] },
  { id: 'state-multies-down', group: 'States', state: 'multiesDown', label: "Multies can't be reached", show: B, view: 'multies-down', actions: [world('MULTIES_DOWN'), b('CONTINUE')] },
  { id: 'state-signin-cancelled', group: 'States', state: 'signInCancelled', label: 'Sign-in cancelled', show: B, view: 'welcome', actions: [b('CONTINUE'), b('CLOSE_BROWSER')] },
  { id: 'state-empty', group: 'States', state: 'empty', label: 'No other devices yet', show: B, view: 'home', options: { team: 'empty' }, actions: JOINED },
  { id: 'state-device-offline', group: 'States', state: 'deviceOffline', label: 'Device is offline', show: B, view: 'sheet-device', actions: [...JOINED, b('OPEN_DEVICE', { id: 'sam-laptop' })] },
  { id: 'state-declined', group: 'States', state: 'declined', label: 'Owner declined', show: B, view: 'view-result', actions: [...ASK_SAM, s('DECLINE_VIEW')] },
  { id: 'state-no-answer', group: 'States', state: 'noAnswer', label: 'No answer in 30 s', show: B, view: 'view-result', actions: [...ASK_SAM, world('NO_ANSWER', { session: 's1' })] },
  { id: 'state-no-access', group: 'States', state: 'noAccess', label: 'Removed from the workspace', show: B, view: 'no-access', actions: [...JOINED, world('MEMBER_REMOVED', { person: 'bidur', ws: 'fintex' })] },
  { id: 'state-removed', group: 'States', state: 'removed', label: 'Phone removed by an admin', show: B, view: 'removed', actions: [...JOINED, m('REMOVE_ASK', { id: B }), m('REMOVE_CONFIRM')] },
  { id: 'state-vpn-refused', group: 'States', state: 'vpnRefused', label: 'VPN permission refused', show: B, view: 'vpn-refused', actions: [b('CONTINUE'), b('ALLOW'), b('CONTINUE_VPN'), b('VPN_CANCEL')] },
  { id: 'state-battery', group: 'States', state: 'battery', label: 'Battery saver', show: B, view: 'home', actions: [...JOINED, world('BATTERY_SAVER')] },
  { id: 'battery-settings', group: 'States', label: 'Battery settings', show: B, view: 'battery', actions: [...JOINED, world('BATTERY_SAVER'), b('BATTERY_OPEN')] },
]);

export function replay(actions, options = {}) {
  return actions.reduce(step, initial(options));
}
