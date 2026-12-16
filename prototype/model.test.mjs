import test from 'node:test';
import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import {
  B, S, PHONES, COPY, CATALOG, OPTIONS, FIXTURES, initial, step, replay, phoneView, viewKey, phoneStatus,
  homeGroups, multiesGroups, allowChoices, canRemove, device, connected, online, activeSession, codeState,
} from './model.mjs';

const here = dirname(fileURLToPath(import.meta.url));
const b = (type, extra) => ({ on: B, type, ...extra });
const s = (type, extra) => ({ on: S, type, ...extra });
const m = (type, extra) => ({ on: 'multies', type, ...extra });
const ev = (type, extra) => ({ on: 'world', type, ...extra });
const walk = (w, ...actions) => actions.reduce(step, w);
const JOINED = [b('CONTINUE'), b('ALLOW'), b('CONTINUE_VPN'), b('VPN_OK')];
const joined = (options) => replay(JOINED, options);
const watching = (options) => walk(joined(options), b('OPEN_DEVICE', { id: S }), b('VIEW'), s('ALLOW_VIEW'), s('CAPTURE_START'));
const ACTIVE = ['asking', 'consent', 'live'];

test('the catalog reaches every screen and state through ordinary actions', () => {
  const ids = new Set();
  for (const entry of CATALOG) {
    assert.ok(!ids.has(entry.id), `duplicate catalog id ${entry.id}`);
    ids.add(entry.id);
    const w = replay(entry.actions, entry.options);
    assert.equal(viewKey(w, entry.show), entry.view, entry.id);
    if (entry.banner) assert.equal(phoneView(w, entry.show).banner, entry.banner, entry.id);
    // Every step on the way did something: a jump never relies on an ignored action.
    let cur = initial(entry.options);
    for (const a of entry.actions) { const next = step(cur, a); assert.notEqual(next, cur, `${entry.id}: ${JSON.stringify(a)} was ignored`); cur = next; }
  }
  const states = new Set(CATALOG.filter(c => c.state).map(c => c.state));
  assert.deepEqual([...states].sort(), Object.keys(COPY.states).sort(), 'every row of the states table has a screen in the catalog');
});

test('the wording matches the plan word for word', () => {
  const rows = [
    ['offline', [], "You're offline. Mnet will reconnect by itself.", null],
    ['multiesDown', [], "Can't reach Multies right now.", 'Try again'],
    ['signInCancelled', [], null, 'Continue with Multies'],
    ['empty', [], 'Only this phone so far.', 'Add a device'],
    ['deviceOffline', ['2h ago'], 'Last seen 2h ago', null],
    ['declined', ['Sam'], 'Sam declined.', 'Ask again'],
    ['noAnswer', ['Sam'], 'No answer from Sam.', 'Ask again'],
    ['noAccess', ['Fintex'], 'You no longer have access to Fintex.', 'Choose another workspace'],
    ['removed', ['Fintex'], 'This phone was removed from Fintex.', 'Join again'],
    ['vpnRefused', [], 'Mnet needs the VPN permission to work.', 'Allow'],
    ['battery', [], 'Battery saver is stopping Mnet.', 'Open battery settings'],
  ];
  assert.equal(rows.length, 11);
  for (const [key, args, text, button] of rows) {
    assert.equal(COPY.states[key].text(...args), text, key);
    assert.equal(COPY.states[key].button, button, key);
  }
  assert.equal(COPY.welcome.title, "Your team's devices, one tap away");
  assert.equal(COPY.welcome.button, 'Continue with Multies');
  assert.equal(COPY.welcome.invite, 'Have an invite link?');
  assert.equal(COPY.vpn.text, "Android will ask to set up a VPN. That is how Mnet reaches your team's devices. Nothing else on your phone changes.");
  assert.equal(COPY.vpn.button, 'Continue');
  assert.equal(COPY.connected('Fintex'), 'Connected · Fintex');
  assert.deepEqual([COPY.myDevices, COPY.team, COPY.share], ['My devices', 'Team', 'Share my screen']);
  assert.deepEqual(Object.values(COPY.sheet), ['View screen', 'Copy address', 'Details']);
  assert.equal(COPY.asking('Sam'), 'Asking Sam…');
  assert.deepEqual([COPY.viewer.end, COPY.viewer.control, COPY.viewer.good, COPY.viewer.slow], ['End', 'Ask for control', 'Good', 'Slow']);
  assert.deepEqual([COPY.host.decline, COPY.host.allow, COPY.host.viewing('Bidur'), COPY.host.stop], ['Decline', 'Allow', 'Bidur is viewing', 'Stop']);
  assert.deepEqual([COPY.pathB.add, COPY.pathB.open, COPY.pathB.confirm('Fintex')], ['Add a device', 'Open in Mnet', 'Add this phone to Fintex?']);
  assert.deepEqual(Object.values(COPY.settings), ['Device name', 'Workspace', 'Notifications', 'Advanced', 'Privacy and support', 'Sign out']);
  assert.deepEqual(Object.values(COPY.advanced), ['Invite link', 'Manual setup', 'Technical details']);
});

test('no em dash anywhere in the prototype', () => {
  for (const dir of [here, join(here, 'dist')]) {
    for (const name of readdirSync(dir)) {
      if (!/\.(mjs|html|css|md)$/.test(name)) continue;
      assert.ok(!readFileSync(join(dir, name), 'utf8').includes(String.fromCharCode(0x2014)), `${name} contains an em dash`);
    }
  }
});

test('path A: Continue with Multies, Allow, Continue, OK reaches Home connected', () => {
  let w = initial();
  assert.equal(viewKey(w, B), 'welcome');
  w = step(w, b('CONTINUE')); assert.equal(viewKey(w, B), 'browser-allow');
  w = step(w, b('ALLOW')); assert.equal(viewKey(w, B), 'vpn-explain');
  assert.notEqual(phoneStatus(w, B), 'connected', 'enrolled but not yet connected before the VPN permission');
  w = step(w, b('CONTINUE_VPN')); assert.equal(viewKey(w, B), 'system-vpn');
  w = step(w, b('VPN_OK')); assert.equal(viewKey(w, B), 'home');
  assert.equal(phoneStatus(w, B), 'connected');
  assert.equal(device(w, B).name, "Bidur's Galaxy S23");
});

test('the Allow page keeps an edited device name and refuses nonsense', () => {
  const w = walk(initial(), b('CONTINUE'), b('ALLOW', { name: '  Work phone  ' }));
  assert.equal(device(w, B).name, 'Work phone');
  const fallback = walk(initial(), b('CONTINUE'), b('ALLOW', { name: '\u0007'.repeat(3) }));
  assert.equal(device(fallback, B).name, "Bidur's Galaxy S23");
  const long = walk(initial(), b('CONTINUE'), b('ALLOW', { name: 'x'.repeat(41) }));
  assert.equal(device(long, B).name, "Bidur's Galaxy S23");
});

test('not signed in: the Multies sign-in comes first, then straight back to Allow', () => {
  let w = walk(initial({ signedIn: 'no' }), b('CONTINUE'));
  assert.equal(viewKey(w, B), 'browser-signin');
  w = step(w, b('SIGN_IN'));
  assert.equal(viewKey(w, B), 'browser-allow');
  // Signing in once is remembered for the next visit.
  w = walk(w, b('CLOSE_BROWSER'), b('CONTINUE'));
  assert.equal(viewKey(w, B), 'browser-allow');
});

test('sign-in cancelled or declined: back on Welcome and nothing changed', () => {
  for (const close of ['CLOSE_BROWSER', 'DECLINE']) {
    const w = walk(initial(), b('CONTINUE'), b(close));
    assert.equal(viewKey(w, B), 'welcome');
    assert.equal(device(w, B), undefined);
    assert.equal(w.phones[B].ws, null);
    assert.deepEqual({ ...w.phones[B] }, { ...initial().phones[B] });
  }
});

test('one workspace has no chooser; several list the last used first', () => {
  assert.deepEqual(allowChoices(walk(initial(), b('CONTINUE')), B), ['fintex']);
  const several = walk(initial({ workspaces: 'several' }), b('CONTINUE'));
  assert.deepEqual(allowChoices(several, B), ['fintex', 'harbour', 'northwind']);
  const w = walk(several, b('ALLOW', { ws: 'harbour' }), b('CONTINUE_VPN'), b('VPN_OK'));
  assert.equal(w.phones[B].ws, 'harbour');
  assert.ok(homeGroups(w, B).team.some(g => g.devices.some(d => d.id === 'studio-imac')));
  // A workspace you are not in cannot be picked by forging the form.
  const forged = walk(initial(), b('CONTINUE'), b('ALLOW', { ws: 'harbour' }));
  assert.equal(forged.phones[B].ws, 'fintex');
});

test('Multies cannot be reached: one sentence, Try again works once it is back', () => {
  let w = walk(initial(), ev('MULTIES_DOWN'), b('CONTINUE'));
  assert.equal(viewKey(w, B), 'multies-down');
  w = step(w, b('RETRY'));
  assert.equal(viewKey(w, B), 'multies-down');
  assert.equal(w.phones[B].toast, 'stillDown');
  w = walk(w, ev('MULTIES_UP'), b('RETRY'));
  assert.equal(viewKey(w, B), 'browser-allow');
});

test('VPN permission refused: the phone is never shown as connected, Allow asks again', () => {
  let w = walk(initial(), b('CONTINUE'), b('ALLOW'), b('CONTINUE_VPN'), b('VPN_CANCEL'));
  assert.equal(viewKey(w, B), 'vpn-refused');
  assert.notEqual(phoneStatus(w, B), 'connected');
  assert.equal(connected(w, B), false);
  w = step(w, b('ALLOW_VPN'));
  assert.equal(viewKey(w, B), 'system-vpn');
  w = step(w, b('VPN_OK'));
  assert.equal(phoneStatus(w, B), 'connected');
});

test('Home: My devices first, Team grouped by person with someone online first, search above 8 devices', () => {
  const w = joined();
  const g = homeGroups(w, B);
  assert.deepEqual(g.mine.map(d => d.id), [B, 'bidur-pc']);
  assert.deepEqual(g.team.map(t => t.who), ['maya', 'sam']);
  assert.deepEqual(g.team.find(t => t.who === 'sam').devices.map(d => d.id), [S, 'sam-laptop'], 'online devices first');
  assert.ok(g.count <= 8);
  assert.ok(homeGroups(joined({ team: 'large' }), B).count > 8);
  const empty = joined({ team: 'empty' });
  assert.deepEqual(homeGroups(empty, B).team, []);
  assert.deepEqual(homeGroups(empty, B).mine.map(d => d.id), [B]);
});

test('view never implies control', () => {
  let w = watching();
  const live = activeSession(w, B);
  assert.equal(live.status, 'live');
  assert.equal(live.control, 'off');
  // Answers and stray approvals do not grant control.
  for (const a of [s('ALLOW_CONTROL'), s('ALLOW_VIEW'), ev('CONTROL_ANSWER', { session: live.id, answer: 'allow' }), b('RELEASE_CONTROL')]) {
    w = step(w, a);
    assert.equal(activeSession(w, B).control, 'off', JSON.stringify(a));
  }
  w = step(w, b('ASK_CONTROL'));
  assert.equal(activeSession(w, B).control, 'asking');
  assert.equal(viewKey(w, S), 'control', 'control is a separate request on the host');
  w = step(w, s('DECLINE_CONTROL'));
  assert.equal(activeSession(w, B).control, 'off');
  w = walk(w, b('ASK_CONTROL'), s('ALLOW_CONTROL'));
  assert.equal(activeSession(w, B).control, 'on');
  w = step(w, b('RELEASE_CONTROL'));
  assert.equal(activeSession(w, B).control, 'off');
});

test('the host decides: Decline shows "Sam declined." with Ask again; Android capture is asked each time', () => {
  let w = walk(joined(), b('OPEN_DEVICE', { id: S }), b('VIEW'));
  assert.equal(viewKey(w, B), 'viewing');
  assert.equal(viewKey(w, S), 'incoming');
  w = step(w, s('DECLINE_VIEW'));
  assert.equal(viewKey(w, B), 'view-result');
  assert.equal(w.sessions.at(-1).status, 'declined');
  w = step(w, b('ASK_AGAIN'));
  assert.equal(viewKey(w, S), 'incoming');
  w = step(w, s('ALLOW_VIEW'));
  assert.equal(viewKey(w, S), 'capture');
  assert.equal(activeSession(w, B).status, 'consent', 'no picture before Android capture is accepted');
  w = step(w, s('CAPTURE_CANCEL'));
  assert.equal(viewKey(w, B), 'view-result', 'cancelling the capture prompt is a decline');
});

test('a cancelled or unanswered request cannot be approved late', () => {
  const asked = walk(joined(), b('OPEN_DEVICE', { id: S }), b('VIEW'));
  const sid = activeSession(asked, B).id;
  for (const stop of [b('CANCEL_ASK'), ev('NO_ANSWER', { session: sid })]) {
    let w = step(asked, stop);
    assert.equal(activeSession(w, B), null);
    assert.notEqual(viewKey(w, S), 'incoming', 'the request is gone from the host');
    w = walk(w, s('ALLOW_VIEW'), s('CAPTURE_START'), ev('HOST_ANSWER', { session: sid, answer: 'allow' }), s('ALLOW_CONTROL'));
    assert.equal(activeSession(w, B), null, `late approval after ${stop.type}`);
    assert.ok(!w.sessions.some(x => x.status === 'live'));
  }
  const noAnswer = step(asked, ev('NO_ANSWER', { session: sid }));
  assert.equal(viewKey(noAnswer, B), 'view-result');
  assert.equal(noAnswer.sessions.at(-1).status, 'no-answer');
  assert.equal(step(noAnswer, ev('NO_ANSWER', { session: sid })), noAnswer, 'a timeout fires once');
});

test('removal ends sessions and blocks requests', () => {
  // Removing the host while it is being viewed.
  let w = walk(watching(), b('ASK_CONTROL'), s('ALLOW_CONTROL'), m('REMOVE_ASK', { id: S }), m('REMOVE_CONFIRM'));
  assert.equal(activeSession(w, B), null);
  assert.equal(activeSession(w, S), null);
  assert.ok(!w.sessions.some(x => ACTIVE.includes(x.status)));
  assert.equal(viewKey(w, S), 'removed');
  assert.equal(device(w, S), undefined);
  assert.equal(walk(w, b('OPEN_DEVICE', { id: S }), b('VIEW')).sessions.length, w.sessions.length, 'cannot ask a removed device');
  assert.equal(step(w, ev('ASK', { viewer: S, host: B })), w, 'a removed phone cannot ask');
  // Removing this phone while it views: the phone says so and offers Join again.
  w = walk(watching(), m('REMOVE_ASK', { id: B }), m('REMOVE_CONFIRM'));
  assert.equal(viewKey(w, B), 'removed');
  assert.equal(activeSession(w, S), null);
  assert.notEqual(phoneStatus(w, B), 'connected');
  // Join again: the VPN permission is kept, so Allow goes straight to Home.
  w = walk(w, b('JOIN_AGAIN'), b('ALLOW'));
  assert.equal(viewKey(w, B), 'home');
  assert.equal(phoneStatus(w, B), 'connected');
  // Losing membership of the workspace.
  w = walk(watching(), ev('MEMBER_REMOVED', { person: 'bidur', ws: 'fintex' }));
  assert.equal(viewKey(w, B), 'no-access');
  assert.ok(!w.sessions.some(x => ACTIVE.includes(x.status)));
  assert.ok(!w.devices.some(d => d.owner === 'bidur' && d.ws === 'fintex'));
  assert.equal(viewKey(w, 'multies'), 'no-access');
  // Choose another workspace: none when you are only in Fintex, the others when you are in several.
  assert.deepEqual(allowChoices(step(w, b('CHOOSE_WORKSPACE')), B), []);
  assert.equal(walk(w, b('CHOOSE_WORKSPACE'), b('ALLOW')).phones[B].ws, null);
  const several = walk(joined({ workspaces: 'several' }), ev('MEMBER_REMOVED', { person: 'bidur', ws: 'fintex' }), b('CHOOSE_WORKSPACE'));
  assert.deepEqual(allowChoices(several, B), ['harbour', 'northwind']);
  assert.equal(step(several, b('ALLOW')).phones[B].ws, 'harbour');
});

test('only owners and admins can remove a device in Multies', () => {
  const admin = joined();
  assert.ok(canRemove(admin, S));
  const member = joined({ role: 'member' });
  assert.ok(canRemove(member, B));
  assert.ok(canRemove(member, 'bidur-pc'));
  assert.ok(!canRemove(member, S));
  assert.equal(step(member, m('REMOVE_ASK', { id: S })), member);
  assert.ok(multiesGroups(member).find(g => g.who === 'sam'), 'members still see the whole team');
});

test('path B: the QR code works once and for five minutes', () => {
  let w = replay([m('OPEN_ADD')]);
  const code = w.multies.dialog.code;
  assert.equal(codeState(w, code), 'live');
  w = walk(w, b('SCAN', { code }), b('OPEN_IN_MNET'));
  assert.equal(viewKey(w, B), 'add-confirm');
  w = step(w, b('ADD_PHONE', { name: "Bidur's phone" }));
  assert.equal(viewKey(w, B), 'system-vpn', 'Android asks for the VPN straight after the confirmation');
  assert.notEqual(phoneStatus(w, B), 'connected');
  w = step(w, b('VPN_OK'));
  assert.equal(viewKey(w, B), 'home');
  assert.equal(phoneStatus(w, B), 'connected');
  assert.equal(device(w, B).name, "Bidur's phone");
  assert.equal(viewKey(w, 'multies'), 'dialog-added');
  assert.equal(codeState(w, code), 'used');
  // The same code again, on this phone or another, does nothing but say so.
  const again = walk(w, b('SCAN', { code }), b('OPEN_IN_MNET'));
  assert.equal(viewKey(again, B), 'code-invalid');
  const fresh = walk(replay([m('OPEN_ADD')], { team: 'empty' }), b('SCAN', { code: 'c1' }), b('OPEN_IN_MNET'), b('ADD_PHONE'), b('VPN_OK'), s('SCAN', { code: 'c1' }), s('OPEN_IN_MNET'));
  assert.equal(viewKey(fresh, S), 'code-invalid');
  assert.equal(fresh.phones[S].ws, null);
  // A code that was open on the confirmation when it expired cannot be redeemed.
  const late = walk(replay([m('OPEN_ADD')]), b('SCAN', { code: 'c1' }), b('OPEN_IN_MNET'), ev('CODE_EXPIRED', { code: 'c1' }), b('ADD_PHONE'));
  assert.equal(viewKey(late, B), 'code-invalid');
  assert.equal(late.phones[B].ws, null);
  assert.equal(step(late, ev('CODE_EXPIRED', { code: 'c1' })), late);
  // The phone's own Add a device sheet makes a code too. A device joins as the
  // code maker's, so Sam's phone cannot redeem a code Bidur made.
  const pair = walk(joined({ team: 'empty' }), b('ADD_DEVICE'));
  const code2 = pair.phones[B].sheet.code;
  assert.equal(codeState(pair, code2), 'live');
  const wrong = walk(pair, s('SCAN', { code: code2 }), s('OPEN_IN_MNET'), s('ADD_PHONE'));
  assert.equal(viewKey(wrong, S), 'code-invalid');
  assert.equal(wrong.phones[S].ws, null);
  assert.equal(codeState(wrong, code2), 'live');
});

test('offline, Mnet switched off and battery saver', () => {
  let w = walk(watching(), ev('GO_OFFLINE'));
  assert.equal(phoneStatus(w, B), 'offline');
  assert.equal(activeSession(w, B), null, 'going offline ends the session');
  assert.equal(walk(w, b('OPEN_DEVICE', { id: S }), b('VIEW')).sessions.length, w.sessions.length, 'no requests while offline');
  w = step(w, ev('GO_ONLINE'));
  assert.equal(phoneStatus(w, B), 'connected');
  w = walk(watching(), b('END'), b('SETTINGS'), b('TOGGLE_ON'));
  assert.equal(phoneStatus(w, B), 'off');
  assert.equal(online(w, B), false);
  w = walk(w, b('BACK'), b('TURN_ON'));
  assert.equal(phoneStatus(w, B), 'connected');
  w = step(joined(), ev('BATTERY_SAVER'));
  assert.equal(w.phones[B].battery, 'shown');
  w = step(w, b('BATTERY_DISMISS'));
  assert.equal(step(w, ev('BATTERY_SAVER')), w, 'the battery card is shown once');
});

test('Share my screen asks for notifications the first time only, then Android capture', () => {
  let w = step(joined(), b('SHARE'));
  assert.equal(viewKey(w, B), 'system-notif');
  w = step(w, b('NOTIF_DENY'));
  assert.equal(viewKey(w, B), 'sheet-share');
  w = walk(w, b('CLOSE_SHEET'), b('SHARE'));
  assert.equal(viewKey(w, B), 'sheet-share', 'not asked a second time');
  w = step(w, b('SHARE_WITH', { target: S }));
  assert.equal(viewKey(w, B), 'capture');
  w = step(w, b('CAPTURE_START'));
  assert.equal(phoneView(w, B).banner, 'waiting');
  assert.equal(viewKey(w, S), 'offer');
  w = step(w, s('WATCH'));
  assert.equal(phoneView(w, B).banner, 'live');
  assert.equal(viewKey(w, S), 'viewing');
  assert.equal(activeSession(w, S).control, 'off');
  w = step(w, b('STOP'));
  assert.equal(activeSession(w, B), null);
});

test('the first incoming request is followed by the notifications prompt, once', () => {
  let w = walk(joined(), ev('ASK', { viewer: S, host: B }));
  assert.equal(viewKey(w, B), 'incoming', 'the request itself is never blocked by the prompt');
  w = walk(w, b('ALLOW_VIEW'), b('CAPTURE_START'));
  assert.equal(viewKey(w, B), 'system-notif');
  assert.equal(phoneView(w, B).banner, 'live', 'the banner is already up behind the prompt');
  w = walk(w, b('NOTIF_ALLOW'), b('STOP'), ev('ASK', { viewer: S, host: B }), b('DECLINE_VIEW'));
  assert.equal(viewKey(w, B), 'home', 'asked only once');
  const declined = walk(joined(), ev('ASK', { viewer: S, host: B }), b('DECLINE_VIEW'));
  assert.equal(viewKey(declined, B), 'system-notif');
});

test('your own computer opens without asking; phones always ask', () => {
  const w = walk(joined(), b('OPEN_DEVICE', { id: 'bidur-pc' }), b('VIEW'));
  assert.equal(activeSession(w, B).status, 'live');
  assert.equal(activeSession(w, B).control, 'off', 'still view only until you take control');
  assert.equal(activeSession(step(w, b('ASK_CONTROL')), B).control, 'on', 'nobody to ask on your own computer');
  const other = walk(joined(), b('OPEN_DEVICE', { id: 'office-laptop' }), b('VIEW'));
  assert.equal(activeSession(other, B).status, 'asking');
});

test('sign out leaves the workspace but keeps the VPN permission', () => {
  let w = walk(watching(), b('END'), b('SETTINGS'), b('SIGN_OUT_ASK'), b('SIGN_OUT'));
  assert.equal(viewKey(w, B), 'welcome');
  assert.equal(device(w, B), undefined);
  assert.equal(w.phones[B].vpn, true);
  w = walk(w, b('CONTINUE'), b('ALLOW'));
  assert.equal(viewKey(w, B), 'home');
});

test('unknown, malformed and out-of-place actions change nothing', () => {
  const w = initial();
  for (const a of [null, {}, 'FORGED_ALLOW', b('FORGED'), b('VPN_OK'), b('ALLOW_VIEW'), m('REMOVE_CONFIRM'), ev('HOST_ANSWER', { session: 's1', answer: 'allow' }), { on: 'elsewhere', type: 'CONTINUE' }]) {
    assert.equal(step(w, a), w, JSON.stringify(a));
  }
  assert.throws(() => initial({ team: 'huge' }));
});

// ---------- invariants over random walks ----------

function deepFreeze(o) { if (o && typeof o === 'object' && !Object.isFrozen(o)) { Object.freeze(o); Object.values(o).forEach(deepFreeze); } return o; }

function rng(seed) { let x = seed >>> 0; return () => { x ^= x << 13; x >>>= 0; x ^= x >>> 17; x ^= x << 5; x >>>= 0; return x / 4294967296; }; }

const PHONE_ACTIONS = ['CONTINUE', 'SIGN_IN', 'ALLOW', 'DECLINE', 'CLOSE_BROWSER', 'CONTINUE_VPN', 'VPN_OK', 'VPN_CANCEL', 'ALLOW_VPN', 'RETRY', 'INVITE', 'JOIN_INVITE',
  'OPEN_DEVICE', 'VIEW', 'COPY_ADDRESS', 'DETAILS', 'BACK', 'CLOSE_SHEET', 'REFRESH', 'REFRESH_DONE', 'OPEN_WORKSPACES', 'SWITCH_TO', 'SETTINGS', 'TOGGLE_ON', 'TURN_ON', 'TOGGLE_NOTIF',
  'SHARE', 'NOTIF_ALLOW', 'NOTIF_DENY', 'SHARE_WITH', 'CAPTURE_START', 'CAPTURE_CANCEL', 'ALLOW_VIEW', 'DECLINE_VIEW', 'WATCH', 'NOT_NOW', 'STOP', 'END', 'CANCEL_ASK',
  'ASK_CONTROL', 'ALLOW_CONTROL', 'DECLINE_CONTROL', 'RELEASE_CONTROL', 'ASK_AGAIN', 'DISMISS_RESULT', 'JOIN_AGAIN', 'CHOOSE_WORKSPACE', 'SCAN', 'OPEN_IN_MNET', 'ADD_PHONE',
  'CANCEL_ADD', 'CLOSE_WEB', 'ADD_DEVICE', 'BATTERY_OPEN', 'BATTERY_DISMISS', 'BATTERY_PICK', 'RENAME_OPEN', 'RENAME', 'ADVANCED', 'MANUAL', 'TECH', 'JOIN_MANUAL', 'SUPPORT',
  'SUPPORT_LINK', 'SIGN_OUT_ASK', 'SIGN_OUT', 'TOAST_DONE'];
const WORLD_ACTIONS = ['GO_OFFLINE', 'GO_ONLINE', 'MULTIES_DOWN', 'MULTIES_UP', 'BATTERY_SAVER', 'MEMBER_REMOVED', 'CODE_EXPIRED', 'NO_ANSWER', 'HOST_ANSWER', 'VIEWER_ANSWER', 'CONTROL_ANSWER', 'ASK'];
const MULTIES_ACTIONS = ['OPEN_ADD', 'NEW_CODE', 'CLOSE_DIALOG', 'REMOVE_ASK', 'REMOVE_CONFIRM'];
const DEVICE_IDS = [B, S, ...FIXTURES.devices.map(d => d.id)];

function randomAction(w, r) {
  const pick = list => list[Math.floor(r() * list.length)];
  const sessionId = () => (w.sessions.length && r() < 0.8 ? pick(w.sessions).id : 's' + Math.floor(r() * 9));
  const codeId = () => (w.codes.length && r() < 0.8 ? pick(w.codes).id : 'c' + Math.floor(r() * 9));
  const roll = r();
  if (roll < 0.62) {
    const type = pick(PHONE_ACTIONS);
    return { on: pick(PHONES), type, id: pick(DEVICE_IDS), target: pick(DEVICE_IDS), ws: pick(['fintex', 'harbour', 'northwind', 'nowhere']), code: codeId(), name: pick(["Bidur's Galaxy S23", 'Work phone', '', 'x'.repeat(50)]) };
  }
  if (roll < 0.82) return { on: 'multies', type: pick(MULTIES_ACTIONS), id: pick(DEVICE_IDS) };
  return { on: 'world', type: pick(WORLD_ACTIONS), phone: pick(PHONES), session: sessionId(), code: codeId(), answer: pick(['allow', 'decline']), person: pick(['bidur', 'sam', 'maya']), ws: pick(['fintex', 'harbour']), viewer: pick(PHONES), host: pick(DEVICE_IDS) };
}

function checkInvariants(w, where) {
  const active = w.sessions.filter(x => ACTIVE.includes(x.status));
  for (const x of w.sessions) {
    assert.ok(x.control === 'off' || x.status === 'live', `${where}: control without a live view (${x.status}/${x.control})`);
    if (x.control === 'on') assert.ok(x.status === 'live', `${where}: control on outside a live session`);
  }
  for (const id of DEVICE_IDS) assert.ok(active.filter(x => x.viewer === id || x.host === id).length <= 1, `${where}: ${id} is in two sessions`);
  for (const x of active) {
    const v = device(w, x.viewer), h = device(w, x.host);
    assert.ok(v && h, `${where}: a session involves a removed device`);
    assert.equal(v.ws, h.ws, `${where}: a session crosses workspaces`);
    for (const id of [x.viewer, x.host]) if (w.phones[id]) assert.ok(connected(w, id), `${where}: ${id} is in a session while not connected`);
  }
  for (const id of PHONES) {
    const p = w.phones[id];
    const st = phoneStatus(w, id);
    if (st === 'connected') assert.ok(p.ws && p.vpn && device(w, id), `${where}: ${id} shown Connected without enrolment and VPN`);
    if (p.screen === 'home') assert.ok(p.ws && p.vpn, `${where}: ${id} on Home without enrolment and VPN`);
    if (phoneView(w, id).screen === 'home') assert.ok(device(w, id), `${where}: ${id} on Home but not in the workspace`);
    assert.equal(typeof viewKey(w, id), 'string');
  }
  for (const c of w.codes) {
    assert.ok(['live', 'used', 'expired'].includes(c.status));
    assert.equal(c.usedBy !== null, c.status === 'used', `${where}: code ${c.id} usedBy and status disagree`);
  }
  // A phone can only be in a workspace it belongs to.
  for (const d of w.devices) assert.ok(w.roles[d.ws] && w.roles[d.ws][d.owner], `${where}: ${d.id} in a workspace its owner left`);
  assert.equal(typeof viewKey(w, 'multies'), 'string');
}

test('random walks keep every invariant and never mutate the state they start from', () => {
  let steps = 0;
  const optionSets = [{}, { workspaces: 'several' }, { team: 'empty' }, { team: 'large', role: 'member' }, { signedIn: 'no', quality: 'slow' }];
  for (let seed = 1; seed <= 300; seed++) {
    const r = rng(seed * 2654435761);
    const options = optionSets[seed % optionSets.length];
    let w = deepFreeze(seed % 3 === 0 ? joined(options) : initial(options));
    const usedCodes = new Map();
    for (let i = 0; i < 90; i++) {
      const a = randomAction(w, r);
      const next = step(w, a); // throws if it tried to change a frozen state
      checkInvariants(next, `seed ${seed} step ${i} ${a.on}:${a.type}`);
      for (const c of next.codes) if (c.status === 'used') {
        if (usedCodes.has(c.id)) assert.equal(usedCodes.get(c.id), c.usedBy, `code ${c.id} redeemed twice`);
        usedCodes.set(c.id, c.usedBy);
      }
      w = deepFreeze(next);
      steps++;
    }
  }
  assert.ok(steps >= 27000);
});

test('every option value starts a valid world', () => {
  for (const [key, values] of Object.entries(OPTIONS)) for (const v of values) checkInvariants(initial({ [key]: v }), `${key}=${v}`);
});
