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
  team: ['usual', 'unshared', 'empty', 'large'],
  role: ['admin', 'member'],
  signedIn: ['yes', 'no'],
  quality: ['good', 'slow'],
  unlock: ['fingerprint', 'face'],
});
export const DEFAULTS = Object.freeze({ workspaces: 'one', team: 'usual', role: 'admin', signedIn: 'yes', quality: 'good', unlock: 'fingerprint' });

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
    { id: 'bidur-iphone', name: "Bidur's iPhone", owner: 'bidur', kind: 'phone', platform: 'iPhone', ws: 'fintex', online: true, address: '100.64.0.9' },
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
  // What each owner has already shared with the team. Maya's phone is not
  // shared, so Bidur's Home never shows it.
  shares: {
    [S]: { 'person:bidur': 'control' },
    'sam-laptop': { 'person:bidur': 'view' },
    'office-laptop': { 'person:bidur': 'view' },
    'sam-tablet': { 'person:bidur': 'view' },
    'reception-tablet': { everyone: 'view' },
    'meeting-pc': { everyone: 'see' },
    'maya-home-pc': { 'person:bidur': 'control' },
    'studio-imac': { 'person:bidur': 'view' },
    'maya-work-phone': { everyone: 'see' },
    'northwind-laptop': { everyone: 'view' },
  },
  // The phone that joins Bidur's account in the "new device" notice.
  newcomer: { id: 'new-phone', name: 'Pixel 7', owner: 'bidur', kind: 'phone', platform: 'Android phone', online: true, address: '100.64.0.31' },
  // Earlier use of Bidur's PC, for its history: yesterday, in minutes.
  past: [
    { id: 'p2', host: 'bidur-pc', viewer: 'bidur-iphone', who: 'bidur', name: "Bidur's iPhone", at: -348, ended: -324, controlled: true, always: true },
    { id: 'p1', host: 'bidur-pc', viewer: 'bidur-iphone', who: 'bidur', name: "Bidur's iPhone", at: -915, ended: -911, controlled: false, always: false },
  ],
});

// Every sentence and label the plan fixes. The app draws from here and the
// tests compare these with the plan word for word.
export const COPY = Object.freeze({
  welcome: { title: "Your team's devices, one tap away", button: 'Continue with Multies', invite: 'Have an invite link?' },
  vpn: { title: 'One last step', text: "Android will ask to set up a VPN. That is how Mnet reaches your team's devices. Nothing else on your phone changes.", button: 'Continue' },
  connected: ws => `Connected · ${ws}`,
  myDevices: 'My devices',
  shared: 'Shared with me',
  share: 'Show my screen now',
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
  // The permission screens. The plan fixes the rules; these are the words for them.
  levels: { see: 'See', view: 'View', control: 'Control' },
  askMe: 'Ask me',
  always: 'Always allow',
  whoCan: noun => `Who can use this ${noun}`,
  shareWith: 'Share with someone',
  atDevice: 'Turn this on at the device.',
  wasMe: 'It was me',
  notMe: "It wasn't me",
  nobody: 'Opened without asking',
  stoppedHere: 'Opened without asking',
  turnBackOn: 'Turn back on',
  noneShared: 'Nothing shared with you yet.',
});

const ACTIVE = ['asking', 'consent', 'live'];

// ---------- time ----------
// The sample clock: minutes since midnight at the start of Tuesday 15 December
// 2026. It moves only when a world event moves it.

const DAY = 1440;
export const START = 9 * 60 + 41;
const FIRST_DAY = Date.UTC(2026, 11, 15);
const MONTHS = ['January', 'February', 'March', 'April', 'May', 'June', 'July', 'August', 'September', 'October', 'November', 'December'];
const WEEKDAYS = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'];
const dayOf = min => Math.floor(min / DAY);
const dateOf = day => new Date(FIRST_DAY + day * 864e5);

export function clockText(min) {
  const m = ((min % DAY) + DAY) % DAY, h = Math.floor(m / 60);
  return `${h % 12 || 12}:${String(m % 60).padStart(2, '0')} ${h < 12 ? 'am' : 'pm'}`;
}
export function dayText(now, min) {
  const diff = dayOf(min) - dayOf(now);
  if (diff >= -1 && diff <= 1) return ['yesterday', 'today', 'tomorrow'][diff + 1];
  const d = dateOf(dayOf(min));
  return `${d.getUTCDate()} ${MONTHS[d.getUTCMonth()]}`;
}
export const longDate = min => { const d = dateOf(dayOf(min)); return `${WEEKDAYS[d.getUTCDay()]} ${d.getUTCDate()} ${MONTHS[d.getUTCMonth()]}`; };
export const isoDate = min => dateOf(dayOf(min)).toISOString().slice(0, 10);
function dayFromIso(iso) {
  if (typeof iso !== 'string' || !/^\d{4}-\d{2}-\d{2}$/.test(iso)) return null;
  const ms = Date.parse(iso + 'T00:00:00Z');
  return Number.isNaN(ms) || new Date(ms).toISOString().slice(0, 10) !== iso ? null : Math.round((ms - FIRST_DAY) / 864e5);
}

// When an Always allow ends, in minutes. null means "until I turn it off";
// undefined means the choice is not one we accept. A person always gets an
// end, at most 90 days away. Only your own devices can be open-ended.
export const UNTILS = ['hour', 'today', 'date', 'off'];
export const PERSON_DAYS = 90;
export const untilsFor = to => toKind(to) === 'device' ? UNTILS : UNTILS.filter(u => u !== 'off');
export function endOf(now, until, date, to = 'device:') {
  if (!untilsFor(to).includes(until)) return undefined;
  if (until === 'off') return null;
  if (until === 'hour') return now + 60;
  if (until === 'today') return (dayOf(now) + 1) * DAY;
  const day = dayFromIso(date);
  return day === null || day < dayOf(now) || day > dayOf(now) + (toKind(to) === 'device' ? 365 : PERSON_DAYS) ? undefined : (day + 1) * DAY;
}
export function endText(now, ends) {
  if (ends === null) return 'until you turn it off';
  if (ends % DAY === 0) return dayOf(ends) - 1 === dayOf(now) ? 'until midnight' : `until the end of ${dayText(now, ends - 1)}`;
  return `until ${clockText(ends)}${dayOf(ends) === dayOf(now) ? '' : ' ' + dayText(now, ends)}`;
}

// ---------- permissions ----------
// Every device has its own list. A grant is { device, to, level, always }:
//   to      'mine' | 'everyone' | 'person:<id>' | 'device:<id>'
//   level   'see' | 'view' | 'control'
//   always  null for Ask me, or { ends } for Always allow
// Nothing else grants access, and being an admin is never looked at here.

export const LEVELS = ['none', 'see', 'view', 'control'];
export const rank = level => LEVELS.indexOf(level);
const lower = (a, c) => rank(a) < rank(c) ? a : c;
const higher = (a, c) => rank(a) > rank(c) ? a : c;
export const toKind = to => String(to).split(':')[0];
export const toId = to => String(to).split(':')[1];
export const namedTo = to => ['person', 'device'].includes(toKind(to));

// What a device can do at all. Apple allows neither an iPhone's screen to be
// opened from outside nor an iPhone to be controlled.
export const canBeUsed = d => d.platform !== 'iPhone';
export const needsSharingOn = d => d.platform.startsWith('Android');

export const grantsOf = (w, id) => w.grants.filter(g => g.device === id);
export const grantFor = (w, id, to) => w.grants.find(g => g.device === id && g.to === to) || null;
export const alwaysOf = (w, id) => grantsOf(w, id).filter(g => g.always);
export const alwaysAllowedIn = (w, ws) => w.policy[ws].always;

// Who a device may be shared with: its owner's devices, people in the same
// workspace, or everyone in it. Never itself and never another workspace.
export function validTo(w, id, to) {
  const d = device(w, id);
  if (!d || typeof to !== 'string') return false;
  if (to === 'mine' || to === 'everyone') return true;
  if (toKind(to) === 'person') return toId(to) !== d.owner && isMember(w, d.ws, toId(to));
  if (toKind(to) !== 'device') return false;
  const o = device(w, toId(to));
  return !!(o && o.id !== id && o.owner === d.owner && o.ws === d.ws);
}

function covers(g, v, h) {
  if (g.to === 'mine') return v.owner === h.owner;
  if (g.to === 'everyone') return true;
  return toId(g.to) === (toKind(g.to) === 'person' ? v.owner : v.id);
}

// Always allow needs a person or device chosen by name, a device that can do
// it, a workspace that permits it, and at least View.
export function canAlways(w, id, to, level = 'view') {
  const d = device(w, id);
  return !!(d && canBeUsed(d) && namedTo(to) && validTo(w, id, to) && alwaysAllowedIn(w, d.ws) && rank(level) >= rank('view'));
}

// The one rule for what one device may do with another. Every list, button and
// session asks here. `always` is the part that needs nobody's answer, `until`
// is when that part ends, and `blocked` says why Always allow is not working.
export function access(w, viewerId, hostId) {
  const out = { level: 'none', always: 'none', until: null, blocked: null };
  const v = device(w, viewerId), h = device(w, hostId);
  if (!v || !h || v.id === h.id || v.ws !== h.ws || !isMember(w, h.ws, v.owner)) return out;
  for (const g of grantsOf(w, hostId)) {
    if (!covers(g, v, h)) continue;
    out.level = higher(out.level, g.level);
    if (!g.always || !canAlways(w, hostId, g.to, g.level) || (g.always.ends !== null && g.always.ends <= w.now)) continue;
    if (h.paused) { out.blocked = 'paused'; continue; }
    if (needsSharingOn(h) && !h.sharing) { out.blocked = 'sharing'; continue; }
    if (rank(g.level) > rank(out.always)) { out.always = g.level; out.until = g.always.ends; }
  }
  if (!canBeUsed(h)) out.level = lower(out.level, 'see');
  return out;
}

// Your own devices are always in your list. Anyone else's only if shared.
export function visibleTo(w, viewerId, hostId) {
  const v = device(w, viewerId), h = device(w, hostId);
  return !!(v && h && v.ws === h.ws && (v.owner === h.owner || access(w, viewerId, hostId).level !== 'none'));
}
const visibleToPerson = (w, who, d) => d.owner === who || grantsOf(w, d.id).some(g => g.to === 'everyone' || g.to === 'person:' + who);

// Giving more needs a connection. Taking away works on the device at once.
export const canWiden = (w, id) => connected(w, id) && !w.multiesDown;

// Whether control can be taken now ('free'), must be asked for ('ask') or is
// not part of what this viewer was given ('no').
export function controlChoice(w, s) {
  const a = access(w, s.viewer, s.host);
  if (a.level !== 'control') return 'no';
  return s.always && a.always === 'control' ? 'free' : 'ask';
}

const setDevice = (w, id, patch) => ({ ...w, devices: w.devices.map(d => d.id === id ? { ...d, ...patch } : d) });
function putGrant(w, id, to, patch) {
  const old = grantFor(w, id, to);
  const g = { device: id, to, level: 'view', always: null, ...old, ...patch };
  return { ...w, grants: old ? w.grants.map(x => x === old ? g : x) : [...w.grants, g] };
}
const dropGrants = (w, gone) => w.grants.some(gone) ? { ...w, grants: w.grants.filter(g => !gone(g)) } : w;

// A new device starts with "My devices can Control, ask me first". An admin's
// default can add that the team sees it exists, and nothing more.
function startGrants(w, id) {
  const d = device(w, id);
  let next = putGrant(dropGrants(w, g => g.device === id), id, 'mine', { level: canBeUsed(d) ? 'control' : 'see' });
  if (w.policy[d.ws].fresh === 'see') next = putGrant(next, id, 'everyone', { level: 'see' });
  return next;
}

function addNotice(w, notice) {
  const [next, id] = nextId(w, 'n');
  return { ...next, notices: [...next.notices, { id, at: w.now, ...notice }] };
}
// Newest first. The device that made the connection is not told about itself,
// and a visit that is still going shows as the banner instead.
export function noticesFor(w, id) {
  const p = w.phones[id];
  const going = n => n.type === 'used' && w.sessions.find(x => x.id === n.session).status === 'live';
  return w.notices.filter(n => n.owner === p.owner && n.ws === p.ws && n.except !== id && !going(n)).reverse();
}

// Who used a device, newest first.
export const historyOf = (w, id) => [...w.sessions.filter(x => x.host === id && x.at !== undefined).reverse(), ...FIXTURES.past.filter(x => x.host === id && device(w, id))];

// Ends a session whose permission is gone, and tells the person watching why.
function endFor(w, s, reason) {
  const live = s.status === 'live';
  const ended = reason === 'time' && typeof s.until === 'number' ? Math.min(w.now, s.until) : w.now;
  let next = setSession(w, s.id, { status: live ? 'ended' : 'cancelled', control: 'off', reason, ...(live ? { ended } : {}) });
  if (next.phones[s.viewer] && next.phones[s.viewer].ws) next = setPhone(next, s.viewer, { result: s.id });
  if (live && next.phones[s.host] && !next.phones[s.host].toast) next = setPhone(next, s.host, { toast: 'shareEnded' });
  return next;
}

// Run after every action: no session outlives the permission it rests on.
// A screen someone offered themselves (Show my screen now) rests on that offer.
function enforce(w, reason = 'off') {
  let next = w;
  for (const s of w.sessions) {
    if (!ACTIVE.includes(s.status)) continue;
    const a = access(next, s.viewer, s.host);
    if (s.by === 'viewer' && rank(a.level) < rank('view')) { next = endFor(next, s, reason === 'off' ? 'unshared' : reason); continue; }
    if (s.always && rank(a.always) < rank('view')) { next = endFor(next, s, reason); continue; }
    if (s.control === 'off' || (a.level === 'control' && !(s.free && a.always !== 'control'))) continue;
    next = setSession(next, s.id, { control: 'off', free: false });
    if (next.phones[s.viewer]) next = setPhone(next, s.viewer, { toast: 'controlEnded' });
  }
  return next;
}

// Closes anything open about a device, person or grant that is no longer there.
function tidy(w) {
  let next = w;
  for (const d of w.devices) if ((d.paused || d.sharing) && !alwaysOf(w, d.id).length) next = setDevice(next, d.id, { paused: false, sharing: false });
  for (const id of PHONES) {
    const p = next.phones[id], sh = p.sheet, patch = {};
    if (['device', 'history', 'details'].includes(p.screen) && p.arg !== id && !visibleTo(next, id, p.arg)) Object.assign(patch, { screen: 'home', arg: null });
    if (p.screen === 'always' && (!canAlways(next, id, p.arg.to) || device(next, id).paused)) Object.assign(patch, { screen: 'device', arg: id });
    const stale = sh && ((sh.type === 'device' && !visibleTo(next, id, sh.id)) || (sh.type === 'grant' && !grantFor(next, id, sh.to))
      || (sh.type === 'level' && !validTo(next, id, sh.to)) || (sh.type === 'notme' && !device(next, sh.id)) || (sh.type === 'stopped' && !alwaysOf(next, id).length));
    if (stale) patch.sheet = null;
    if (Object.keys(patch).length) next = setPhone(next, id, patch);
  }
  const d = next.multies.dialog;
  if (d && ['device', 'share', 'remove'].includes(d.type) && !device(next, d.id)) next = { ...next, multies: { dialog: null } };
  return next;
}

function freshPhone(id, enrolledIn, signedIn) {
  const f = FIXTURES.phones[id];
  return {
    id, owner: f.owner, suggested: f.name,
    ws: enrolledIn, vpn: !!enrolledIn, on: true, offline: false,
    notif: enrolledIn ? 'allowed' : 'unasked', battery: 'none', multiesSession: signedIn,
    screen: enrolledIn ? 'home' : 'welcome', arg: null, sheet: null, browser: null, system: null,
    result: null, toast: null, refreshing: false, after: null, then: null, pin: 0,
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
  const empty = o.team === 'empty', shared = o.team !== 'unshared';
  const devices = FIXTURES.devices
    .filter(d => !(empty && d.ws === 'fintex') && (!d.large || o.team === 'large'))
    .map(d => ({ ...d }));
  if (!empty) devices.push(registryEntry(S, "Sam's phone", 'fintex'));
  const grants = [];
  for (const d of devices) {
    grants.push({ device: d.id, to: 'mine', level: canBeUsed(d) ? 'control' : 'see', always: null });
    if (shared) for (const [to, level] of Object.entries(FIXTURES.shares[d.id] || {})) if (to === 'everyone' || roles[d.ws][toId(to)]) grants.push({ device: d.id, to, level, always: null });
  }
  return {
    o, roles, devices, grants, seq: 0, multiesDown: false, now: START,
    policy: Object.fromEntries(FIXTURES.workspaces.map(ws => [ws.id, { always: true, fresh: 'none' }])),
    phones: { [B]: freshPhone(B, null, o.signedIn === 'yes'), [S]: freshPhone(S, empty ? null : 'fintex', true) },
    sessions: [], codes: [], notices: [], multies: { dialog: null },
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

export const isAdmin = w => ['admin', 'owner'].includes(w.roles.fintex.bidur);

export function canRemove(w, id) {
  const d = device(w, id);
  return !!(d && d.ws === 'fintex' && isMember(w, 'fintex', 'bidur') && (d.owner === 'bidur' || isAdmin(w)));
}

const sortDevices = (w, list, selfId) => [...list].sort((a, b) =>
  (b.id === selfId) - (a.id === selfId) || online(w, b.id) - online(w, a.id) || a.name.localeCompare(b.name));

// Home: My devices, then what others shared with me, grouped by person, people
// with someone online first. A teammate's unshared device is not here at all.
export function homeGroups(w, id) {
  const p = w.phones[id];
  const inWs = w.devices.filter(d => d.ws === p.ws && visibleTo(w, id, d.id));
  const mine = sortDevices(w, inWs.filter(d => d.owner === p.owner), id);
  const people = [...new Set(inWs.filter(d => d.owner !== p.owner).map(d => d.owner))];
  const anyOnline = g => g.devices.some(d => online(w, d.id));
  const shared = people.map(who => ({ who, devices: sortDevices(w, inWs.filter(d => d.owner === who), null) }))
    .sort((a, c) => anyOnline(c) - anyOnline(a) || person(a.who).name.localeCompare(person(c.who).name));
  return { mine, shared, count: inWs.length };
}

// Multies Devices page for Bidur on a computer: grouped by person, you first.
// An admin sees that every device exists and whose it is. Anyone else sees
// their own and what was shared with them.
export function multiesGroups(w) {
  const inWs = w.devices.filter(d => d.ws === 'fintex' && (isAdmin(w) || visibleToPerson(w, 'bidur', d)));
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
// A session also keeps what history shows: when it ran and whether it controlled.
const setSession = (w, sid, patch) => ({ ...w, sessions: w.sessions.map(s => {
  if (s.id !== sid) return s;
  const next = { ...s, ...patch };
  if (patch.status === 'live') next.at = w.now;
  if (patch.status === 'ended' && patch.ended === undefined) next.ended = w.now;
  if (patch.control === 'on') next.controlled = true;
  return next;
}) });
const nextId = (w, prefix) => [{ ...w, seq: w.seq + 1 }, `${prefix}${w.seq + 1}`];
const clean = name => {
  const t = typeof name === 'string' ? name.replace(/[\u0000-\u001f\u007f]/g, '').trim() : '';
  return t.length >= 1 && t.length <= 40 ? t : null;
};
const calm = { sheet: null, browser: null, system: null, result: null, after: null, then: null, pin: 0, refreshing: false };

// Ends every live or pending session touching a device. Viewers that were
// watching are told the picture ended; nothing is resumed later.
function endSessionsFor(w, id, reason) {
  let next = w;
  for (const s of w.sessions) {
    if (!ACTIVE.includes(s.status) || (s.viewer !== id && s.host !== id)) continue;
    next = setSession(next, s.id, { status: s.status === 'live' ? 'ended' : 'cancelled', control: 'off', reason });
    const other = s.viewer === id ? s.host : s.viewer;
    // Someone who was watching a person who left is told exactly that.
    if (next.phones[other] && s.viewer === other && reason === 'left') next = setPhone(next, other, { result: s.id });
    else if (next.phones[other] && s.status === 'live') next = setPhone(next, other, { toast: s.viewer === other ? 'viewEnded' : 'shareEnded' });
  }
  return next;
}

function unregister(w, id, reason) {
  let next = endSessionsFor(w, id, reason);
  // Its own list goes, and so does anything given to it by name elsewhere, so
  // a device that joins again starts from the defaults.
  next = dropGrants(next, g => g.device === id || g.to === 'device:' + id);
  next = { ...next, devices: next.devices.filter(d => d.id !== id), notices: next.notices.filter(n => n.device !== id) };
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
  const old = device(next, id);
  const stays = old && old.ws === ws;
  if (!stays) next = dropGrants(next, g => g.to === 'device:' + id);
  next = { ...next, devices: [...next.devices.filter(d => d.id !== id), stays ? { ...old, name } : registryEntry(id, name, ws)] };
  if (!stays) next = startGrants(next, id);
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

// Two devices that could be connected right now, before asking who may.
function canPair(w, viewer, host) {
  const v = device(w, viewer), h = device(w, host);
  return !!(v && h && v.ws === h.ws && viewer !== host && online(w, viewer) && online(w, host) && !activeSession(w, viewer) && !activeSession(w, host));
}
export const canView = (w, viewer, host) => canPair(w, viewer, host) && rank(access(w, viewer, host).level) >= rank('view');
// Show my screen now offers this screen once, to someone this phone already
// knows: their device is in your list, or yours is in theirs.
export const canOffer = (w, target, host) => canPair(w, target, host) && (visibleTo(w, host, target) || visibleTo(w, target, host));

function startSession(w, viewer, host, extra) {
  const v = device(w, viewer);
  const [w2, sid] = nextId(w, 's');
  const s = { id: sid, viewer, host, by: 'viewer', status: 'asking', control: 'off', reason: null, always: false, who: v.owner, name: v.name, ...extra };
  return [{ ...w2, sessions: [...w2.sessions, s] }, sid];
}

// With Always allow the viewer proves it is them and goes straight in.
// Otherwise someone at the device is asked, every time.
function ask(w, viewer, host) {
  if (!canView(w, viewer, host) || w.phones[viewer].system) return undefined;
  if (rank(access(w, viewer, host).always) >= rank('view')) return prove(setPhone(w, viewer, { sheet: null, result: null }), viewer, { type: 'connect', host });
  return setPhone(startSession(w, viewer, host)[0], viewer, { sheet: null, result: null });
}

function connectAlways(w, viewer, host) {
  if (!canView(w, viewer, host)) return w;
  const a = access(w, viewer, host);
  if (rank(a.always) < rank('view')) return ask(w, viewer, host) || w;
  const [w2, sid] = startSession(w, viewer, host, { always: true, until: a.until });
  const h = device(w, host);
  return addNotice(setSession(w2, sid, { status: 'live' }), { type: 'used', owner: h.owner, ws: h.ws, session: sid, except: viewer });
}

// Fingerprint, face or PIN first, then carry on with what was being done.
const prove = (w, id, then) => setPhone(w, id, { system: 'unlock', then, pin: 0 });
const PIN_LENGTH = 4;

function proved(w, id) {
  const { then } = w.phones[id];
  const next = setPhone(w, id, { system: null, then: null, pin: 0 });
  if (then.type === 'connect') return connectAlways(next, id, then.host);
  if (!canWiden(next, id)) return next;
  if (then.type === 'resume') return alwaysOf(next, id).length ? setPhone(setDevice(next, id, { paused: false }), id, { toast: 'alwaysBack' }) : next;
  if (then.type === 'raise') return grantFor(next, id, then.to) ? putGrant(next, id, then.to, { level: then.level }) : next;
  if (then.type !== 'always' || !canAlways(next, id, then.to, then.level)) return next;
  const d = device(next, id);
  return needsSharingOn(d) && !d.sharing ? setPhone(next, id, { system: 'capture', then }) : turnOnAlways(next, id, then);
}

function turnOnAlways(w, id, { to, level, until, date }) {
  const ends = endOf(w.now, until, date, to);
  if (ends === undefined) return w;
  return setPhone(putGrant(w, id, to, { level, always: { ends } }), id, { screen: 'device', arg: id, sheet: null, toast: 'alwaysOn' });
}

// The first guess on the Always allow page: what they already have, and an end
// that suits who it is. A person gets today; your own device stays on.
function alwaysDraft(w, id, to) {
  const g = grantFor(w, id, to);
  const own = toKind(to) === 'device';
  return { to, level: g && g.level !== 'see' ? g.level : own ? 'control' : 'view', until: own ? 'off' : 'today', date: isoDate(w.now + 7 * DAY) };
}

function hostAnswer(w, s, allow) {
  if (!s || s.status !== 'asking' || s.by !== 'viewer') return undefined;
  if (!allow) {
    const next = setSession(w, s.id, { status: 'declined' });
    return next.phones[s.viewer] ? setPhone(next, s.viewer, { result: s.id }) : next;
  }
  // A simulated phone still has to accept Android's capture prompt, unless
  // screen sharing was left on. Other devices answer in one step.
  return setSession(w, s.id, { status: w.phones[s.host] && !device(w, s.host).sharing ? 'consent' : 'live' });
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
  return next === undefined ? w : tidy(enforce(next));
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
      // Whatever was shared with this person ends, and those owners are told.
      const given = w.grants.filter(g => g.to === 'person:' + who && device(w, g.device).ws === ws);
      next = dropGrants(next, g => given.includes(g));
      for (const owner of new Set(given.map(g => device(w, g.device).owner))) next = addNotice(next, { type: 'left', owner, ws, who });
      next = enforce(next, 'left');
      for (const d of w.devices.filter(x => x.ws === ws && x.owner === who)) next = unregister(next, d.id, 'left');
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
    // Time passes: whatever had an end and reached it goes back to Ask me.
    case 'TIME': {
      if (!Number.isInteger(a.minutes) || a.minutes < 1 || a.minutes > 400 * DAY) return undefined;
      const now = w.now + a.minutes;
      const over = g => g.always && g.always.ends !== null && g.always.ends <= now;
      return enforce({ ...w, now, grants: w.grants.map(g => over(g) ? { ...g, always: null } : g) }, 'time');
    }
    // A restart stops Android's screen sharing until someone starts it again.
    case 'RESTART': {
      const d = device(w, id);
      return d && d.sharing && connected(w, id) ? setPhone(setDevice(endSessionsFor(w, id, 'offline'), id, { sharing: false }), id, { ...calm, screen: 'home', arg: null }) : undefined;
    }
    case 'SLEEP': {
      const d = device(w, a.id);
      return d && !d.simulated && d.online ? setDevice(endSessionsFor(w, a.id, 'offline'), a.id, { online: false, asleep: true, lastSeen: 'just now' }) : undefined;
    }
    case 'WAKE': {
      const d = device(w, a.id);
      return d && d.asleep ? setDevice(w, a.id, { online: true, asleep: false }) : undefined;
    }
    // Someone turns on Always allow at a device that is not one of the two
    // simulated phones, with that device's own PIN or password.
    case 'AT_DEVICE': {
      const d = device(w, a.id), level = a.level || 'control', ends = endOf(w.now, a.until || 'off', a.date, a.to);
      if (!d || d.simulated || !d.online || ends === undefined || !canAlways(w, a.id, a.to, level)) return undefined;
      const old = grantFor(w, a.id, a.to);
      return old && old.always ? undefined : setDevice(putGrant(w, a.id, a.to, { level, always: { ends } }), a.id, { sharing: needsSharingOn(d) });
    }
    case 'NEW_DEVICE': {
      const n = FIXTURES.newcomer, ws = w.phones[B].ws;
      if (!ws || device(w, n.id) || !isMember(w, ws, n.owner)) return undefined;
      return addNotice(startGrants({ ...w, devices: [...w.devices, { ...n, ws }] }, n.id), { type: 'joined', owner: n.owner, ws, device: n.id });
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
  if (!isMember(w, 'fintex', 'bidur')) return undefined;
  return String(a.type).startsWith('POLICY_') ? policyAction(w, a, dialog) : deviceAction(w, a, dialog);
}

// Multies on a computer can see and change Ask me sharing on your own devices.
// Always allow can be stopped or lowered here, never turned on or raised.
function deviceAction(w, a, dialog) {
  const open = d => ({ ...w, multies: { dialog: d } });
  const own = id => { const d = device(w, id); return !!(d && d.ws === 'fintex' && d.owner === 'bidur'); };
  if (a.type === 'OPEN_OWN') return own(a.id) ? open({ type: 'device', id: a.id }) : undefined;
  if (!dialog || !own(dialog.id)) return undefined;
  const { id } = dialog;
  const usable = canBeUsed(device(w, id));
  if (dialog.type === 'device') {
    if (a.type === 'RENAME_DEVICE') {
      const name = clean(a.name);
      return name && name !== device(w, id).name ? setDevice(open({ ...dialog, renamed: true }), id, { name }) : undefined;
    }
    if (a.type === 'SHARE_OPEN') return usable ? open({ type: 'share', id, to: null, level: 'view' }) : undefined;
    const g = grantFor(w, id, a.to);
    if (!g || !usable) return undefined;
    if (a.type === 'STOP_ALWAYS') return g.always ? putGrant(w, id, a.to, { always: null }) : undefined;
    if (a.type === 'REMOVE_GRANT') return dropGrants(w, x => x === g);
    if (a.type !== 'SET_LEVEL' || rank(a.level) < 1 || a.level === g.level || (g.always && rank(a.level) > rank(g.level))) return undefined;
    return putGrant(w, id, a.to, { level: a.level, always: a.level === 'see' ? null : g.always });
  }
  if (dialog.type !== 'share') return undefined;
  const free = to => validTo(w, id, to) && !grantFor(w, id, to);
  switch (a.type) {
    case 'SHARE_BACK': return open({ type: 'device', id });
    case 'SHARE_PICK': return free(a.to) && a.to !== dialog.to ? open({ ...dialog, to: a.to }) : undefined;
    case 'PICK_LEVEL': return rank(a.level) > 0 && a.level !== dialog.level ? open({ ...dialog, level: a.level }) : undefined;
    case 'SHARE_DONE': return free(dialog.to) ? putGrant(open({ type: 'device', id }), id, dialog.to, { level: dialog.level }) : undefined;
  }
  return undefined;
}

// Workspace settings only ever tighten. Turning Always allow off ends it on
// every device; turning it back on brings none of it back.
function policyAction(w, a, dialog) {
  if (!isAdmin(w)) return undefined;
  const policy = w.policy.fintex;
  const set = patch => ({ ...w, policy: { ...w.policy, fintex: { ...policy, ...patch } }, multies: { dialog: null } });
  const affected = w.grants.filter(g => g.always && device(w, g.device).ws === 'fintex');
  if (a.type === 'POLICY_FRESH') return ['none', 'see'].includes(a.value) && a.value !== policy.fresh ? set({ fresh: a.value }) : undefined;
  if (a.type === 'POLICY_ALWAYS') {
    if (policy.always && affected.length) return { ...w, multies: { dialog: { type: 'forbid', count: new Set(affected.map(g => g.device)).size } } };
    return set({ always: !policy.always });
  }
  if (a.type !== 'POLICY_FORBID' || !dialog || dialog.type !== 'forbid') return undefined;
  let next = set({ always: false });
  next = { ...next, grants: next.grants.map(g => affected.includes(g) ? { ...g, always: null } : g) };
  for (const owner of new Set(affected.map(g => device(w, g.device).owner))) next = addNotice(next, { type: 'forbidden', owner, ws: 'fintex' });
  return enforce(next, 'workspace');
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

  // The drawn fingerprint, face or PIN step. No digits are kept, only a count.
  if (v.system === 'unlock' || v.system === 'pin') {
    if (t === 'UNLOCK_CANCEL') return setPhone(w, id, { system: null, then: null, pin: 0 });
    if (v.system === 'unlock') return t === 'UNLOCK_OK' ? proved(w, id) : t === 'USE_PIN' ? setPhone(w, id, { system: 'pin', pin: 0 }) : undefined;
    if (t === 'PIN_BACK') return p.pin ? setPhone(w, id, { pin: p.pin - 1 }) : undefined;
    if (t === 'PIN_KEY') return p.pin + 1 < PIN_LENGTH ? setPhone(w, id, { pin: p.pin + 1 }) : proved(w, id);
    return undefined;
  }
  // Android's own prompt, when screen sharing is to be left on.
  if (v.system === 'capture') {
    if (t !== 'CAPTURE_START' && t !== 'CAPTURE_CANCEL') return undefined;
    const { then } = p;
    const next = setPhone(w, id, { system: null, then: null });
    if (t === 'CAPTURE_CANCEL') return setPhone(next, id, { toast: then.type === 'always' ? 'alwaysOff' : 'sharingOff' });
    if (then.type === 'sharing') return alwaysOf(next, id).length ? setPhone(setDevice(next, id, { sharing: true }), id, { toast: 'sharingOn' }) : next;
    return canWiden(next, id) && canAlways(next, id, then.to, then.level) ? turnOnAlways(setDevice(next, id, { sharing: true }), id, then) : next;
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
      let next = setSession(w, s.id, { status: s.status === 'live' ? 'ended' : 'cancelled', control: 'off', reason: 'host' });
      // Stop also pauses Always allow on this device, and says so.
      if (s.status === 'live' && alwaysOf(w, id).length) next = setPhone(setDevice(next, id, { paused: true }), id, { browser: null, sheet: { type: 'stopped', who: s.who } });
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
      if (t === 'ASK_CONTROL' && s.status === 'live' && s.control === 'off') {
        const choice = controlChoice(w, s);
        return choice === 'no' ? undefined : setSession(w, s.id, choice === 'free' ? { control: 'on', free: true } : { control: 'asking' });
      }
      if (t === 'RELEASE_CONTROL' && s.status === 'live' && s.control !== 'off') return setSession(w, s.id, { control: 'off', free: false });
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
        if (t === 'WHO_CAN') return device(w, sh.id).owner === p.owner ? setPhone(w, id, { sheet: null, screen: 'device', arg: sh.id }) : undefined;
        return undefined;
      // Share with someone: pick who, pick what they can do, done.
      case 'pick':
        if (t !== 'PICK' || !validTo(w, id, a.to)) return undefined;
        if (sh.mode === 'always') return canAlways(w, id, a.to) && !device(w, id).paused ? setPhone(w, id, { sheet: null, screen: 'always', arg: alwaysDraft(w, id, a.to) }) : undefined;
        return setPhone(w, id, { sheet: grantFor(w, id, a.to) ? { type: 'grant', to: a.to } : { type: 'level', to: a.to, level: ['mine', 'device'].includes(toKind(a.to)) ? 'control' : 'view' } });
      case 'level':
        if (t === 'PICK_LEVEL') return rank(a.level) > 0 && a.level !== sh.level ? setPhone(w, id, { sheet: { ...sh, level: a.level } }) : undefined;
        if (t === 'GRANT') return canWiden(w, id) && validTo(w, id, sh.to) && !grantFor(w, id, sh.to) ? setPhone(putGrant(w, id, sh.to, { level: sh.level }), id, { sheet: null, toast: 'shared' }) : undefined;
        return undefined;
      case 'grant': return grantAction(w, id, a, sh.to);
      case 'stopped': return t === 'RESUME_ALWAYS' ? guardAction(setPhone(w, id, { sheet: null }), id, t) : undefined;
      case 'notme': {
        const d = device(w, sh.id);
        return t === 'REMOVE_DEVICE' && connected(w, id) && d.owner === p.owner && d.id !== id ? setPhone(unregister(w, d.id, 'removed'), id, { sheet: null, toast: 'deviceRemoved' }) : undefined;
      }
      case 'workspaces':
        if (t === 'SWITCH_TO') {
          if (a.ws === p.ws) return setPhone(w, id, { sheet: null });
          return isMember(w, a.ws, p.owner) ? openMulties(w, id, 'switch', a.ws) : undefined;
        }
        return undefined;
      case 'share':
        if (t === 'SHARE_WITH') {
          if (!canOffer(w, a.target, id)) return undefined;
          return setPhone(startSession(w, a.target, id, { by: 'host', status: device(w, id).sharing ? 'asking' : 'consent' })[0], id, { sheet: null });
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
        // This phone has a page of its own; every other device opens a sheet.
        case 'OPEN_DEVICE':
          if (a.id === id) return setPhone(w, id, { screen: 'device', arg: id });
          return visibleTo(w, id, a.id) ? setPhone(w, id, { sheet: { type: 'device', id: a.id } }) : undefined;
        case 'RESUME_ALWAYS': case 'START_SHARING': return guardAction(w, id, t);
        case 'NOTICE_DISMISS': case 'NOTICE_HISTORY': case 'NOTICE_NOT_ME': return noticeAction(w, id, a);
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
      if (t === 'BACK') return setPhone(w, id, (device(w, p.arg) || {}).owner === p.owner ? { screen: 'device' } : { screen: 'home', arg: null });
      return undefined;
    case 'history':
      if (t === 'BACK') return setPhone(w, id, { screen: 'device' });
      return undefined;
    // One of my devices. Its list is changed on the device itself or in Multies.
    case 'device':
      if (t === 'BACK') return setPhone(w, id, { screen: 'home', arg: null });
      if (t === 'DETAILS') return setPhone(w, id, { screen: 'details' });
      if (t === 'HISTORY') return setPhone(w, id, { screen: 'history' });
      if (p.arg !== id || !device(w, id)) return undefined;
      if (t === 'SHARE_ACCESS') return setPhone(w, id, { sheet: { type: 'pick', mode: 'share' } });
      if (t === 'ALWAYS_OPEN') return alwaysAllowedIn(w, p.ws) && !device(w, id).paused ? setPhone(w, id, { sheet: { type: 'pick', mode: 'always' } }) : undefined;
      if (t === 'GRANT_OPEN') return grantFor(w, id, a.to) ? setPhone(w, id, { sheet: { type: 'grant', to: a.to } }) : undefined;
      return guardAction(w, id, t);
    case 'always': {
      const set = patch => setPhone(w, id, { arg: { ...p.arg, ...patch } });
      if (t === 'BACK') return setPhone(w, id, { screen: 'device', arg: id });
      if (t === 'PICK_LEVEL') return rank(a.level) >= rank('view') && a.level !== p.arg.level ? set({ level: a.level }) : undefined;
      if (t === 'UNTIL') return untilsFor(p.arg.to).includes(a.until) && a.until !== p.arg.until ? set({ until: a.until }) : undefined;
      if (t === 'UNTIL_DATE') return a.value !== p.arg.date && endOf(w.now, 'date', a.value, p.arg.to) !== undefined ? set({ until: 'date', date: a.value }) : undefined;
      if (t === 'TURN_ON') return canWiden(w, id) && canAlways(w, id, p.arg.to, p.arg.level) && endOf(w.now, p.arg.until, p.arg.date, p.arg.to) !== undefined ? prove(w, id, { type: 'always', ...p.arg }) : undefined;
      return undefined;
    }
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

// Changing what one person or device can do, on the device itself. Less takes
// effect at once, even offline. More needs a connection, and raising an Always
// allow needs the fingerprint again.
function grantAction(w, id, a, to) {
  const g = grantFor(w, id, to);
  switch (a.type) {
    case 'SET_LEVEL': {
      if (rank(a.level) < 1 || a.level === g.level) return undefined;
      if (rank(a.level) < rank(g.level)) return putGrant(w, id, to, { level: a.level, always: a.level === 'see' ? null : g.always });
      if (!canWiden(w, id)) return undefined;
      return g.always ? prove(w, id, { type: 'raise', to, level: a.level }) : putGrant(w, id, to, { level: a.level });
    }
    case 'SET_ASK': return g.always ? putGrant(w, id, to, { always: null }) : undefined;
    case 'ALWAYS_FOR': return canAlways(w, id, to) && !device(w, id).paused ? setPhone(w, id, { sheet: null, screen: 'always', arg: alwaysDraft(w, id, to) }) : undefined;
    case 'REMOVE_GRANT': return setPhone(dropGrants(w, x => x === g), id, { sheet: null, toast: 'unshared' });
  }
  return undefined;
}

// Turn back on after Stop, and start sharing again after a restart.
function guardAction(w, id, t) {
  const d = device(w, id);
  if (!d || !connected(w, id) || !alwaysOf(w, id).length) return undefined;
  if (t === 'RESUME_ALWAYS') return d.paused && canWiden(w, id) ? prove(w, id, { type: 'resume' }) : undefined;
  if (t === 'START_SHARING') return needsSharingOn(d) && !d.sharing ? setPhone(w, id, { system: 'capture', then: { type: 'sharing' } }) : undefined;
  return undefined;
}

// The cards at the top of Home.
function noticeAction(w, id, a) {
  const n = noticesFor(w, id).find(x => x.id === a.notice);
  if (!n) return undefined;
  if (a.type === 'NOTICE_NOT_ME') return n.type === 'joined' ? setPhone(w, id, { sheet: { type: 'notme', id: n.device } }) : undefined;
  const next = { ...w, notices: w.notices.filter(x => x !== n) };
  if (a.type === 'NOTICE_DISMISS') return next;
  const s = n.type === 'used' && sessionById(w, n.session);
  return s && device(w, s.host) ? setPhone(next, id, { screen: 'history', arg: s.host }) : undefined;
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
const MY_PHONE = [...JOINED, b('OPEN_DEVICE', { id: B })];
const PICK_SAM = [...MY_PHONE, b('SHARE_ACCESS'), b('PICK', { to: 'person:sam' })];
const SHARED_SAM = [...PICK_SAM, b('GRANT'), b('TOAST_DONE')];
const SAM_ASKS = [...PICK_SAM, b('PICK_LEVEL', { level: 'control' }), b('GRANT'), b('BACK'), s('OPEN_DEVICE', { id: B }), s('VIEW')];
const ALWAYS_SAM = [...SHARED_SAM, b('GRANT_OPEN', { to: 'person:sam' }), b('ALWAYS_FOR')];
const TURNED_ON = [b('TURN_ON'), b('UNLOCK_OK'), b('CAPTURE_START'), b('TOAST_DONE')];
const LEFT_HOME = [...ALWAYS_SAM, ...TURNED_ON, b('BACK')];
const SAM_OPENS = [s('OPEN_DEVICE', { id: B }), s('VIEW'), s('UNLOCK_OK')];
const SAM_IN = [...LEFT_HOME, ...SAM_OPENS];
const SAM_WAS_IN = [...SAM_IN, world('TIME', { minutes: 12 }), s('END'), b('TOAST_DONE')];
const PC_ALWAYS = world('AT_DEVICE', { id: 'bidur-pc', to: 'device:' + B });
const OPEN_PC = [...JOINED, PC_ALWAYS, b('OPEN_DEVICE', { id: 'bidur-pc' }), b('VIEW')];
// Two visits with Always allow on the first day, then one that was asked for.
const FULL_HISTORY = [...SAM_WAS_IN, world('TIME', { minutes: 200 }), ...SAM_OPENS, world('TIME', { minutes: 3 }), s('END'), world('TIME', { minutes: 1200 }),
  b('OPEN_DEVICE', { id: B }), b('GRANT_OPEN', { to: 'person:sam' }), b('SET_LEVEL', { level: 'control' }), b('CLOSE_SHEET'),
  s('OPEN_DEVICE', { id: B }), s('VIEW'), b('ALLOW_VIEW'), b('CAPTURE_START'), b('NOTIF_ALLOW'), s('ASK_CONTROL'), b('ALLOW_CONTROL'), world('TIME', { minutes: 25 }), b('STOP'), b('HISTORY')];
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
  { id: 'share-pick', group: 'Home', label: 'Show my screen now', show: B, view: 'sheet-share', actions: [...JOINED, b('SHARE'), b('NOTIF_ALLOW')] },
  { id: 'share-capture', group: 'Home', label: "Android's capture prompt", show: B, view: 'capture', actions: [...JOINED, b('SHARE'), b('NOTIF_ALLOW'), b('SHARE_WITH', { target: S })] },
  { id: 'share-offer', group: 'Home', label: 'Share offer on Sam\'s phone', show: S, view: 'offer', actions: SHARING },
  { id: 'share-live', group: 'Home', label: 'Sharing with Sam', show: B, view: 'home', banner: 'live', actions: [...SHARING, s('WATCH')] },
  { id: 'home-unshared', group: 'Home', label: 'Nothing shared with me', show: B, view: 'home', options: { team: 'unshared' }, actions: JOINED },

  { id: 'who-can', group: 'Who can use this phone', label: 'This phone, at first', show: B, view: 'device', actions: MY_PHONE },
  { id: 'share-who', group: 'Who can use this phone', label: 'Share with someone', show: B, view: 'sheet-pick', actions: [...MY_PHONE, b('SHARE_ACCESS')] },
  { id: 'share-level', group: 'Who can use this phone', label: 'What Sam can do', show: B, view: 'sheet-level', actions: PICK_SAM },
  { id: 'who-shared', group: 'Who can use this phone', label: 'Shared with Sam', show: B, view: 'device', actions: SHARED_SAM },
  { id: 'grant-person', group: 'Who can use this phone', label: 'Change what Sam can do', show: B, view: 'sheet-grant', actions: [...SHARED_SAM, b('GRANT_OPEN', { to: 'person:sam' })] },
  { id: 'grant-mine', group: 'Who can use this phone', label: 'Change My devices', show: B, view: 'sheet-grant', actions: [...MY_PHONE, b('GRANT_OPEN', { to: 'mine' })] },
  { id: 'who-pc', group: 'Who can use this phone', label: "Bidur's PC, from the phone", show: B, view: 'device', actions: [...JOINED, PC_ALWAYS, b('OPEN_DEVICE', { id: 'bidur-pc' }), b('WHO_CAN')] },
  { id: 'who-iphone', group: 'Who can use this phone', label: 'An iPhone', show: B, view: 'device', actions: [...JOINED, b('OPEN_DEVICE', { id: 'bidur-iphone' }), b('WHO_CAN')] },

  { id: 'always-who', group: 'Always allow', label: 'Choose who, by name', show: B, view: 'sheet-pick', actions: [...MY_PHONE, b('ALWAYS_OPEN')] },
  { id: 'always-person', group: 'Always allow', label: 'For Sam', show: B, view: 'always', actions: ALWAYS_SAM },
  { id: 'always-device', group: 'Always allow', label: "For Bidur's iPhone", show: B, view: 'always', actions: [...MY_PHONE, b('ALWAYS_OPEN'), b('PICK', { to: 'device:bidur-iphone' })] },
  { id: 'always-date', group: 'Always allow', label: 'Until a date', show: B, view: 'always', actions: [...ALWAYS_SAM, b('UNTIL', { until: 'date' })] },
  { id: 'always-unlock', group: 'Always allow', label: 'Confirm with fingerprint', show: B, view: 'system-unlock', actions: [...ALWAYS_SAM, b('TURN_ON')] },
  { id: 'always-pin', group: 'Always allow', label: 'Confirm with PIN', show: B, view: 'system-pin', actions: [...ALWAYS_SAM, b('TURN_ON'), b('USE_PIN'), b('PIN_KEY'), b('PIN_KEY')] },
  { id: 'always-capture', group: 'Always allow', label: "Android's sharing prompt", show: B, view: 'system-capture', actions: [...ALWAYS_SAM, b('TURN_ON'), b('UNLOCK_OK')] },
  { id: 'always-on', group: 'Always allow', label: 'Always allow is on', show: B, view: 'device', actions: [...ALWAYS_SAM, ...TURNED_ON] },
  { id: 'always-edit', group: 'Always allow', label: 'Change it or turn it off', show: B, view: 'sheet-grant', actions: [...ALWAYS_SAM, ...TURNED_ON, b('GRANT_OPEN', { to: 'person:sam' })] },
  { id: 'connect-sheet', group: 'Always allow', label: 'Open my PC', show: B, view: 'sheet-device', actions: OPEN_PC.slice(0, -1) },
  { id: 'connect-unlock', group: 'Always allow', label: 'Open my PC, fingerprint', show: B, view: 'system-unlock', actions: OPEN_PC },
  { id: 'connect-face', group: 'Always allow', label: 'Open my PC, face', show: B, view: 'system-unlock', options: { unlock: 'face' }, actions: OPEN_PC },
  { id: 'always-viewed', group: 'Always allow', label: 'Sam opened this phone', show: B, view: 'home', banner: 'live', actions: SAM_IN },
  { id: 'always-stopped', group: 'Always allow', label: 'After Stop', show: B, view: 'sheet-stopped', actions: [...SAM_IN, b('STOP')] },
  { id: 'always-resume', group: 'Always allow', label: 'Turn back on, fingerprint', show: B, view: 'system-unlock', actions: [...SAM_IN, b('STOP'), b('RESUME_ALWAYS')] },
  { id: 'always-raise', group: 'Always allow', label: 'Give Sam more, fingerprint', show: B, view: 'system-unlock', actions: [...ALWAYS_SAM, ...TURNED_ON, b('GRANT_OPEN', { to: 'person:sam' }), b('SET_LEVEL', { level: 'control' })] },
  { id: 'always-paused', group: 'Always allow', label: 'Paused', show: B, view: 'home', actions: [...SAM_IN, b('STOP'), b('CLOSE_SHEET')] },
  { id: 'always-restart', group: 'Always allow', label: 'After a restart', show: B, view: 'home', actions: [...LEFT_HOME, world('RESTART')] },

  { id: 'notice-used', group: 'Notices and history', label: 'Opened without asking', show: B, view: 'home', actions: SAM_WAS_IN },
  { id: 'notice-joined', group: 'Notices and history', label: 'A new device joined', show: B, view: 'home', actions: [...JOINED, world('NEW_DEVICE')] },
  { id: 'notice-not-me', group: 'Notices and history', label: "It wasn't me", show: B, view: 'sheet-notme', actions: [...JOINED, world('NEW_DEVICE'), b('NOTICE_NOT_ME', { notice: 'n1' })] },
  { id: 'history', group: 'Notices and history', label: 'History', show: B, view: 'history', actions: FULL_HISTORY },
  { id: 'history-stopped', group: 'Notices and history', label: 'History after Stop', show: B, view: 'history', actions: [...SAM_IN, world('TIME', { minutes: 2 }), b('STOP'), b('CLOSE_SHEET'), b('OPEN_DEVICE', { id: B }), b('HISTORY')] },
  { id: 'history-pc', group: 'Notices and history', label: "History of Bidur's PC", show: B, view: 'history', actions: [...JOINED, b('OPEN_DEVICE', { id: 'bidur-pc' }), b('WHO_CAN'), b('HISTORY')] },
  { id: 'history-empty', group: 'Notices and history', label: 'Nothing yet', show: B, view: 'history', actions: [...MY_PHONE, b('HISTORY')] },

  { id: 'end-time', group: 'Refused and ended', label: 'Always allow ran out', show: B, view: 'view-result', actions: [...JOINED, world('AT_DEVICE', { id: 'bidur-pc', to: 'device:' + B, until: 'hour' }), b('OPEN_DEVICE', { id: 'bidur-pc' }), b('VIEW'), b('UNLOCK_OK'), world('TIME', { minutes: 60 })] },
  { id: 'end-unshared', group: 'Refused and ended', label: 'Sam stopped sharing', show: B, view: 'view-result', actions: [...WATCHING_SAM, s('OPEN_DEVICE', { id: S }), s('GRANT_OPEN', { to: 'person:bidur' }), s('REMOVE_GRANT')] },
  { id: 'end-workspace', group: 'Refused and ended', label: 'Fintex turned it off', show: B, view: 'view-result', actions: [...OPEN_PC, b('UNLOCK_OK'), m('POLICY_ALWAYS'), m('POLICY_FORBID')] },
  { id: 'end-left', group: 'Refused and ended', label: 'Sam left Fintex', show: B, view: 'view-result', actions: [...WATCHING_SAM, world('MEMBER_REMOVED', { person: 'sam', ws: 'fintex' })] },
  { id: 'left-notice', group: 'Refused and ended', label: 'Sam left, notice', show: B, view: 'home', actions: [...SHARED_SAM, b('BACK'), world('MEMBER_REMOVED', { person: 'sam', ws: 'fintex' })] },
  { id: 'no-control', group: 'Refused and ended', label: 'View only, no control', show: B, view: 'viewing', actions: [...JOINED, b('OPEN_DEVICE', { id: 'office-laptop' }), b('VIEW'), world('HOST_ANSWER', { session: 's1', answer: 'allow' })] },
  { id: 'see-only', group: 'Refused and ended', label: 'See only, no viewing', show: B, view: 'sheet-device', options: { team: 'large' }, actions: [...JOINED, b('OPEN_DEVICE', { id: 'meeting-pc' })] },
  { id: 'forbidden', group: 'Refused and ended', label: "Fintex doesn't allow it", show: B, view: 'sheet-grant', actions: [...SHARED_SAM, m('POLICY_ALWAYS'), b('GRANT_OPEN', { to: 'person:sam' })] },
  { id: 'forbidden-notice', group: 'Refused and ended', label: 'It was on, then forbidden', show: B, view: 'home', actions: [...LEFT_HOME, m('POLICY_ALWAYS'), m('POLICY_FORBID')] },
  { id: 'pc-asleep', group: 'Refused and ended', label: 'The PC is asleep', show: B, view: 'sheet-device', actions: [...JOINED, PC_ALWAYS, world('SLEEP', { id: 'bidur-pc' }), b('OPEN_DEVICE', { id: 'bidur-pc' })] },
  { id: 'sharing-off', group: 'Refused and ended', label: 'Sharing stopped, seen by Sam', show: S, view: 'sheet-device', actions: [...LEFT_HOME, world('RESTART'), s('OPEN_DEVICE', { id: B })] },
  { id: 'paused-seen', group: 'Refused and ended', label: 'Paused, seen by Sam', show: S, view: 'sheet-device', actions: [...SAM_IN, b('STOP'), s('OPEN_DEVICE', { id: B })] },
  { id: 'offline-share', group: 'Refused and ended', label: 'Offline while sharing', show: B, view: 'sheet-level', actions: [...PICK_SAM, world('GO_OFFLINE')] },
  { id: 'offline-change', group: 'Refused and ended', label: 'Offline while changing', show: B, view: 'sheet-grant', actions: [...SHARED_SAM, b('GRANT_OPEN', { to: 'person:sam' }), world('GO_OFFLINE')] },

  { id: 'asking', group: 'Viewing', label: 'Asking Sam', show: B, view: 'viewing', actions: ASK_SAM },
  { id: 'sam-request', group: 'Viewing', label: "Request on Sam's phone", show: S, view: 'incoming', actions: ASK_SAM },
  { id: 'sam-capture', group: 'Viewing', label: "Sam's capture prompt", show: S, view: 'capture', actions: [...ASK_SAM, s('ALLOW_VIEW')] },
  { id: 'viewing', group: 'Viewing', label: 'Viewing', show: B, view: 'viewing', actions: WATCHING_SAM },
  { id: 'viewing-slow', group: 'Viewing', label: 'Viewing, slow', show: B, view: 'viewing', options: { quality: 'slow' }, actions: WATCHING_SAM },
  { id: 'sam-banner', group: 'Viewing', label: 'Bidur is viewing (Sam)', show: S, view: 'home', banner: 'live', actions: WATCHING_SAM },
  { id: 'control-request', group: 'Viewing', label: 'Control request', show: S, view: 'control', actions: [...WATCHING_SAM, b('ASK_CONTROL')] },
  { id: 'control-on', group: 'Viewing', label: 'In control', show: B, view: 'viewing', actions: [...WATCHING_SAM, b('ASK_CONTROL'), s('ALLOW_CONTROL')] },
  { id: 'view-own-pc', group: 'Viewing', label: 'Your own PC, Always allow', show: B, view: 'viewing', actions: [...OPEN_PC, b('UNLOCK_OK')] },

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
  { id: 'multies-settings', group: 'Multies', label: 'Workspace settings', show: 'multies', view: 'devices', scroll: 'mx-settings', actions: JOINED },
  { id: 'multies-settings-off', group: 'Multies', label: 'Workspace settings, changed', show: 'multies', view: 'devices', scroll: 'mx-settings', actions: [...JOINED, m('POLICY_ALWAYS'), m('POLICY_FRESH', { value: 'see' })] },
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
  { id: 'multies-device', group: 'Multies', label: 'Who can use my phone', show: 'multies', view: 'dialog-device', actions: [...SHARED_SAM, m('OPEN_OWN', { id: B })] },
  { id: 'multies-always', group: 'Multies', label: 'Always allow, stop only', show: 'multies', view: 'dialog-device', actions: [...ALWAYS_SAM, ...TURNED_ON, m('OPEN_OWN', { id: B })] },
  { id: 'multies-share', group: 'Multies', label: 'Share from the computer', show: 'multies', view: 'dialog-share', actions: [...MY_PHONE, m('OPEN_OWN', { id: B }), m('SHARE_OPEN'), m('SHARE_PICK', { to: 'person:sam' })] },
  { id: 'multies-forbidden', group: 'Multies', label: 'Always allow not allowed', show: 'multies', view: 'dialog-device', actions: [...SHARED_SAM, m('POLICY_ALWAYS'), m('OPEN_OWN', { id: B })] },
  { id: 'multies-iphone', group: 'Multies', label: 'An iPhone', show: 'multies', view: 'dialog-device', actions: [...JOINED, m('OPEN_OWN', { id: 'bidur-iphone' })] },
  { id: 'multies-forbid', group: 'Multies', label: 'Turn Always allow off', show: 'multies', view: 'dialog-forbid', actions: [...LEFT_HOME, m('POLICY_ALWAYS')] },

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
