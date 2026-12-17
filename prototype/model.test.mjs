import test from 'node:test';
import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import {
  B, S, PHONES, COPY, CATALOG, OPTIONS, FIXTURES, initial, step, replay, phoneView, viewKey, phoneStatus,
  homeGroups, multiesGroups, allowChoices, canRemove, device, connected, online, activeSession, codeState,
  START, access, canAlways, canWiden, visibleTo, controlChoice, grantFor, grantsOf, noticesFor, historyOf, endOf, endText, rank,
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
  assert.deepEqual([COPY.myDevices, COPY.shared, COPY.share], ['My devices', 'Shared with me', 'Show my screen now']);
  assert.deepEqual(Object.values(COPY.levels), ['See', 'View', 'Control']);
  assert.deepEqual([COPY.askMe, COPY.always, COPY.turnBackOn, COPY.notMe], ['Ask me', 'Always allow', 'Turn back on', "It wasn't me"]);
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
  assert.ok(homeGroups(w, B).shared.some(g => g.devices.some(d => d.id === 'studio-imac')));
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

test('Home: My devices first, then only what was shared with me, by person, search above 8 devices', () => {
  const w = joined();
  const g = homeGroups(w, B);
  assert.deepEqual(g.mine.map(d => d.id), [B, 'bidur-iphone', 'bidur-pc']);
  assert.deepEqual(g.shared.map(t => t.who), ['maya', 'sam']);
  assert.deepEqual(g.shared.find(t => t.who === 'maya').devices.map(d => d.id), ['office-laptop'], "Maya's phone is not shared, so it is not listed");
  assert.deepEqual(g.shared.find(t => t.who === 'sam').devices.map(d => d.id), [S, 'sam-laptop'], 'online devices first');
  assert.ok(g.count <= 8);
  assert.ok(homeGroups(joined({ team: 'large' }), B).count > 8);
  const empty = joined({ team: 'empty' });
  assert.deepEqual(homeGroups(empty, B).shared, []);
  assert.deepEqual(homeGroups(joined({ team: 'unshared' }), B).shared, []);
  assert.equal(homeGroups(joined({ team: 'unshared' }), B).mine.length, 3);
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
  const listed = w => multiesGroups(w).flatMap(g => g.devices.map(d => d.id));
  assert.ok(listed(admin).includes('maya-phone'), 'an admin sees that every device exists');
  assert.ok(listed(member).includes(S), 'a member sees what was shared with them');
  assert.ok(!listed(member).includes('maya-phone'), 'and nothing that was not');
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

test('Show my screen now asks for notifications the first time only, then Android capture', () => {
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
  const shared = walk(joined(), ...shareWith(SAM));
  let w = walk(shared, ev('ASK', { viewer: S, host: B }));
  assert.equal(viewKey(w, B), 'incoming', 'the request itself is never blocked by the prompt');
  w = walk(w, b('ALLOW_VIEW'), b('CAPTURE_START'));
  assert.equal(viewKey(w, B), 'system-notif');
  assert.equal(phoneView(w, B).banner, 'live', 'the banner is already up behind the prompt');
  w = walk(w, b('NOTIF_ALLOW'), b('STOP'), ev('ASK', { viewer: S, host: B }), b('DECLINE_VIEW'));
  assert.equal(viewKey(w, B), 'home', 'asked only once');
  const declined = walk(shared, ev('ASK', { viewer: S, host: B }), b('DECLINE_VIEW'));
  assert.equal(viewKey(declined, B), 'system-notif');
});

test('your own computer asks too, until Always allow is turned on there', () => {
  const asks = walk(joined(), b('OPEN_DEVICE', { id: 'bidur-pc' }), b('VIEW'));
  assert.equal(activeSession(asks, B).status, 'asking');
  const w = walk(joined(), pcAlways(), b('OPEN_DEVICE', { id: 'bidur-pc' }), b('VIEW'));
  assert.equal(activeSession(w, B), null, 'this phone first checks that it is you');
  const open = step(w, b('UNLOCK_OK'));
  assert.equal(activeSession(open, B).status, 'live');
  assert.equal(activeSession(open, B).control, 'off', 'still view only until you take control');
  assert.equal(activeSession(step(open, b('ASK_CONTROL')), B).control, 'on', 'nobody is there to ask');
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

// ---------- permissions ----------

const PC = 'bidur-pc', IPHONE = 'bidur-iphone', SAM = 'person:sam';
const myPhone = [b('OPEN_DEVICE', { id: B })];
const shareWith = (to, level) => [...myPhone, b('SHARE_ACCESS'), b('PICK', { to }), ...(level ? [b('PICK_LEVEL', { level })] : []), b('GRANT'), b('BACK')];
const always = (to, until = to === SAM ? 'date' : 'off', level) => [...myPhone, b('ALWAYS_OPEN'), b('PICK', { to }), b('UNTIL', { until }), ...(level ? [b('PICK_LEVEL', { level })] : []), b('TURN_ON'), b('UNLOCK_OK'), b('CAPTURE_START'), b('BACK')];
const samOpens = [s('OPEN_DEVICE', { id: B }), s('VIEW'), s('UNLOCK_OK')];
const pcAlways = (extra) => ev('AT_DEVICE', { id: PC, to: 'device:' + B, ...extra });
const openPc = [b('OPEN_DEVICE', { id: PC }), b('VIEW'), b('UNLOCK_OK')];
const levels = (w, id) => Object.fromEntries(grantsOf(w, id).map(g => [g.to, g.level + (g.always ? '+always' : '')]));

test('defaults: my devices can Control and must ask, teammates have nothing', () => {
  const w = joined();
  assert.deepEqual(levels(w, B), { mine: 'control' });
  assert.deepEqual(access(w, PC, B), { level: 'control', always: 'none', until: null, blocked: null });
  for (const other of [S, 'sam-laptop', 'office-laptop', 'maya-phone']) {
    assert.equal(access(w, other, B).level, 'none', other);
    assert.equal(visibleTo(w, other, B), false, other);
  }
  // Sam cannot find the phone, open its sheet, or ask to see it.
  assert.ok(!homeGroups(w, S).shared.length);
  assert.equal(step(w, s('OPEN_DEVICE', { id: B })), w);
  assert.equal(step(w, s('VIEW', { target: B })), w);
  assert.equal(step(w, ev('ASK', { viewer: S, host: B })), w);
  // And a device of Maya's that she has not shared is nowhere in Bidur's app.
  assert.equal(step(w, b('OPEN_DEVICE', { id: 'maya-phone' })), w);
  assert.equal(step(w, b('VIEW', { target: 'maya-phone' })), w);
});

test('sharing works one way only', () => {
  const given = walk(joined({ team: 'unshared' }), ...shareWith(SAM, 'control'));
  assert.equal(access(given, S, B).level, 'control');
  assert.equal(access(given, B, S).level, 'none', 'sharing my phone does not open theirs');
  assert.equal(step(given, b('VIEW', { target: S })), given);
  assert.equal(access(joined(), B, S).level, 'control');
  assert.equal(access(joined(), S, B).level, 'none', "Sam's sharing does not open mine");
});

test('share with someone: three taps, View and Ask me unless chosen otherwise', () => {
  const w = walk(joined(), ...myPhone, b('SHARE_ACCESS'), b('PICK', { to: SAM }), b('GRANT'));
  assert.deepEqual(grantFor(w, B, SAM), { device: B, to: SAM, level: 'view', always: null });
  assert.equal(viewKey(walk(w, s('OPEN_DEVICE', { id: B }), s('VIEW')), B), 'incoming', 'Sam still has to be allowed');
  assert.equal(grantFor(walk(joined(), ...shareWith('everyone', 'see')), B, 'everyone').level, 'see');
  // Picking someone already on the list opens what they have.
  assert.deepEqual(walk(w, b('SHARE_ACCESS'), b('PICK', { to: SAM })).phones[B].sheet, { type: 'grant', to: SAM });
  // Not to yourself, a stranger, another person's device, or nonsense.
  const open = walk(joined(), ...myPhone, b('SHARE_ACCESS'));
  for (const to of ['person:bidur', 'person:nobody', 'device:' + S, 'device:' + B, 'device:studio-imac', 'all', '', undefined]) assert.equal(step(open, b('PICK', { to })), open, String(to));
});

test('each level allows what it says and no more', () => {
  const at = level => walk(joined(), ...shareWith(SAM, level));
  const see = walk(at('see'), s('OPEN_DEVICE', { id: B }));
  assert.equal(viewKey(see, S), 'sheet-device', 'See: it is in the list');
  assert.equal(step(see, s('VIEW')), see, 'See: its screen cannot be asked for');
  const view = walk(at('view'), s('OPEN_DEVICE', { id: B }), s('VIEW'), b('ALLOW_VIEW'), b('CAPTURE_START'), b('NOTIF_ALLOW'));
  assert.equal(activeSession(view, S).status, 'live');
  assert.equal(controlChoice(view, activeSession(view, S)), 'no');
  assert.equal(step(view, s('ASK_CONTROL')), view, 'View: control cannot even be asked for');
  const control = walk(at('control'), s('OPEN_DEVICE', { id: B }), s('VIEW'), b('ALLOW_VIEW'), b('CAPTURE_START'), b('NOTIF_ALLOW'), s('ASK_CONTROL'));
  assert.equal(activeSession(control, S).control, 'asking', 'Control: still asked for');
});

test('Always allow is never for "all my devices" or "everyone"', () => {
  let w = walk(joined(), ...shareWith('everyone', 'control'), ...myPhone);
  for (const to of ['mine', 'everyone']) {
    assert.equal(canAlways(w, B, to, 'control'), false);
    const sheet = step(w, b('GRANT_OPEN', { to }));
    assert.equal(step(sheet, b('ALWAYS_FOR')), sheet);
    const pick = step(w, b('ALWAYS_OPEN'));
    assert.equal(step(pick, b('PICK', { to })), pick);
    assert.equal(step(w, ev('AT_DEVICE', { id: PC, to })), w);
    // Even a forged grant opens nothing by itself.
    const forged = { ...w, grants: w.grants.map(g => g.to === to ? { ...g, always: { ends: null } } : g), devices: w.devices.map(d => d.id === B ? { ...d, sharing: true } : d) };
    assert.equal(access(forged, S, B).always, 'none');
    assert.equal(access(forged, PC, B).always, 'none');
  }
});

test('Always allow needs the device itself, its fingerprint or PIN, and Android sharing', () => {
  const ready = walk(joined(), ...myPhone, b('ALWAYS_OPEN'), b('PICK', { to: SAM }));
  assert.deepEqual([ready.phones[B].arg.level, ready.phones[B].arg.until], ['view', 'today'], 'a person gets View until tonight unless you choose more');
  const on = w => !!(grantFor(w, B, SAM) || {}).always;
  const asked = step(ready, b('TURN_ON'));
  assert.equal(viewKey(asked, B), 'system-unlock');
  assert.ok(!on(asked));
  assert.ok(!on(step(asked, b('UNLOCK_CANCEL'))));
  const unlocked = step(asked, b('UNLOCK_OK'));
  assert.equal(viewKey(unlocked, B), 'system-capture');
  assert.ok(!on(unlocked));
  const refused = step(unlocked, b('CAPTURE_CANCEL'));
  assert.ok(!on(refused));
  assert.equal(refused.phones[B].toast, 'alwaysOff');
  assert.ok(on(step(unlocked, b('CAPTURE_START'))));
  // The PIN is the other way in: four keys, none of them kept.
  const pin = walk(asked, b('USE_PIN'), b('PIN_KEY'), b('PIN_KEY'), b('PIN_BACK'), b('PIN_KEY'), b('PIN_KEY'));
  assert.equal(viewKey(pin, B), 'system-pin');
  assert.equal(viewKey(step(pin, b('PIN_KEY')), B), 'system-capture');
  // Another phone, another of my devices, or Multies cannot turn it on.
  for (const a of [s('TURN_ON'), s('UNLOCK_OK'), m('TURN_ON'), m('STOP_ALWAYS', { to: SAM }), ev('AT_DEVICE', { id: B, to: SAM })]) assert.ok(!on(step(asked, a)), JSON.stringify(a));
  const pcPage = walk(joined(), b('OPEN_DEVICE', { id: PC }), b('WHO_CAN'));
  for (const type of ['ALWAYS_OPEN', 'SHARE_ACCESS', 'GRANT_OPEN']) assert.equal(step(pcPage, b(type, { to: 'mine' })), pcPage, type);
  // A device is left on until you turn it off, with Control, unless you choose less.
  const device = walk(joined(), ...myPhone, b('ALWAYS_OPEN'), b('PICK', { to: 'device:' + IPHONE }));
  assert.deepEqual([device.phones[B].arg.level, device.phones[B].arg.until], ['control', 'off']);
});

test('connecting with Always allow: prove it is you, then straight to the picture', () => {
  const w = walk(joined(), ...always(SAM));
  const asked = walk(w, s('OPEN_DEVICE', { id: B }), s('VIEW'));
  assert.equal(viewKey(asked, S), 'system-unlock');
  assert.equal(activeSession(asked, B), null, 'nothing is open before the fingerprint');
  assert.equal(activeSession(step(asked, s('UNLOCK_CANCEL')), B), null);
  const live = step(asked, s('UNLOCK_OK'));
  assert.equal(activeSession(live, B).status, 'live');
  assert.equal(activeSession(live, B).always, true);
  assert.equal(phoneView(live, B).banner, 'live', 'the phone says so the whole time');
  // It was turned off while Sam held the fingerprint prompt open: back to asking.
  const late = walk(asked, ...myPhone, b('GRANT_OPEN', { to: SAM }), b('SET_ASK'), s('UNLOCK_OK'));
  assert.equal(activeSession(late, B).status, 'asking');
});

test('Always allow for View still has to ask for control', () => {
  const view = walk(joined(), ...shareWith(SAM, 'view'), ...always(SAM, 'date', 'view'), ...samOpens);
  assert.equal(step(view, s('ASK_CONTROL')), view);
  const control = walk(joined(), ...always(SAM, 'date', 'control'), ...samOpens, s('ASK_CONTROL'));
  assert.equal(activeSession(control, B).control, 'on');
  // My devices can Control with Ask me, this iPhone-like device can View always: control asks.
  const mixed = walk(joined(), pcAlways({ level: 'view' }), ...openPc, b('ASK_CONTROL'));
  assert.equal(activeSession(mixed, B).control, 'asking');
});

test('ends: 1 hour, today, a date, until I turn it off', () => {
  const now = START;
  assert.equal(endOf(now, 'hour'), now + 60);
  assert.equal(endOf(now, 'today'), 1440);
  assert.equal(endOf(now, 'date', '2026-12-18'), 4 * 1440);
  assert.equal(endOf(now, 'off'), null);
  for (const bad of ['2026-12-14', '2028-01-01', '2026-02-30', 'soon', '', undefined]) assert.equal(endOf(now, 'date', bad), undefined, String(bad));
  assert.equal(endOf(now, 'forever'), undefined);
  // A person always gets an end, at most 90 days away.
  assert.equal(endOf(now, 'off', undefined, SAM), undefined);
  assert.ok(endOf(now, 'date', '2027-03-14', SAM) > now);
  assert.equal(endOf(now, 'date', '2027-04-30', SAM), undefined);
  assert.ok(endOf(now, 'date', '2027-04-30') > now);
  assert.equal(endText(now, now + 60), 'until 10:41 am');
  assert.equal(endText(now, 1440), 'until midnight');
  assert.equal(endText(now, 4 * 1440), 'until the end of 18 December');
  assert.equal(endText(now, null), 'until you turn it off');
});

test('expiry: it goes back to Ask me and an open session closes', () => {
  for (const [until, minutes] of [['hour', 60], ['today', 1440 - START]]) {
    const w = walk(joined(), ...always(SAM, until), ...samOpens);
    const before = step(w, ev('TIME', { minutes: minutes - 1 }));
    assert.equal(activeSession(before, B).status, 'live', until);
    const after = step(before, ev('TIME', { minutes: 1 }));
    assert.equal(activeSession(after, B), null, until);
    assert.equal(after.sessions.at(-1).reason, 'time');
    assert.equal(viewKey(after, S), 'view-result');
    assert.deepEqual([grantFor(after, B, SAM).level, grantFor(after, B, SAM).always], ['view', null]);
    const again = walk(after, s('ASK_AGAIN'));
    assert.equal(viewKey(again, B), 'incoming', 'asking still works');
  }
  // Long after the end, history still says when it really ended.
  const late = walk(joined(), ...always(SAM, 'hour'), ...samOpens, ev('TIME', { minutes: 900 }));
  assert.equal(late.sessions.at(-1).ended, START + 60);
  const kept = walk(joined(), ...always(SAM, 'date'), ...samOpens, ev('TIME', { minutes: 5 * 1440 }));
  assert.equal(activeSession(kept, B).status, 'live');
});

test('Stop pauses Always allow on that device, and only a fingerprint there turns it back on', () => {
  let w = walk(joined(), ...always(SAM), ...samOpens, b('STOP'));
  assert.equal(activeSession(w, B), null);
  assert.equal(viewKey(w, B), 'sheet-stopped');
  assert.equal(noticesFor(w, B)[0].type, 'used', 'a stopped visit is still reported: whoever pressed Stop may not be the owner');
  assert.equal(historyOf(w, B)[0].always, true, 'and history still says nobody allowed it');
  assert.deepEqual([access(w, S, B).always, access(w, S, B).blocked, access(w, S, B).level], ['none', 'paused', 'view']);
  const asks = walk(w, s('OPEN_DEVICE', { id: B }), s('VIEW'));
  assert.equal(viewKey(asks, S), 'viewing');
  assert.equal(activeSession(asks, B).status, 'asking', 'while paused Sam has to ask');
  w = step(w, b('RESUME_ALWAYS'));
  assert.equal(viewKey(w, B), 'system-unlock');
  assert.equal(access(w, S, B).always, 'none');
  assert.equal(access(step(w, b('UNLOCK_OK')), S, B).always, 'view');
  // Stopping a session that was asked for pauses it too; with none on, nothing is paused.
  const plain = walk(joined(), ...shareWith(SAM), s('OPEN_DEVICE', { id: B }), s('VIEW'), b('ALLOW_VIEW'), b('CAPTURE_START'), b('NOTIF_ALLOW'), b('STOP'));
  assert.equal(viewKey(plain, B), 'home');
  assert.ok(!device(plain, B).paused);
});

test('a restart stops Android sharing until someone starts it again', () => {
  const w = walk(joined(), ...always(SAM), ev('RESTART'));
  assert.equal(access(w, S, B).blocked, 'sharing');
  const asks = walk(w, s('OPEN_DEVICE', { id: B }), s('VIEW'));
  assert.equal(activeSession(asks, B).status, 'asking');
  const on = walk(w, b('START_SHARING'), b('CAPTURE_START'));
  assert.equal(access(on, S, B).always, 'view');
});

test('what each device can do: Windows yes, Android while sharing is on, iPhone never', () => {
  const w = walk(joined(), pcAlways());
  assert.equal(access(w, B, PC).always, 'control');
  assert.equal(canAlways(w, IPHONE, 'device:' + B), false);
  assert.equal(access(w, B, IPHONE).level, 'see');
  assert.equal(step(w, b('VIEW', { target: IPHONE })), w);
  const dialog = step(w, m('OPEN_OWN', { id: IPHONE }));
  for (const a of [m('SHARE_OPEN'), m('SET_LEVEL', { to: 'mine', level: 'control' })]) assert.equal(step(dialog, a), dialog);
  // An iPhone can still be the one that opens the others.
  assert.equal(access(walk(joined(), ...always('device:' + IPHONE)), IPHONE, B).always, 'control');
});

test('taking away ends an open session; giving less ends only what is gone', () => {
  const live = walk(joined(), ...always(SAM, 'date', 'control'), ...samOpens, s('ASK_CONTROL'));
  const sheet = walk(live, ...myPhone, b('GRANT_OPEN', { to: SAM }));
  const view = step(sheet, b('SET_LEVEL', { level: 'view' }));
  assert.deepEqual([activeSession(view, B).status, activeSession(view, B).control], ['live', 'off']);
  for (const a of [b('SET_LEVEL', { level: 'see' }), b('REMOVE_GRANT')]) {
    const w = step(sheet, a);
    assert.equal(activeSession(w, B), null, a.type);
    assert.equal(viewKey(w, S), 'view-result');
  }
  assert.equal(step(sheet, b('SET_ASK')).sessions.at(-1).reason, 'off', 'it was open only because of Always allow');
  // Raising an Always allow needs the fingerprint again.
  const raise = walk(view, b('SET_LEVEL', { level: 'control' }));
  assert.equal(viewKey(raise, B), 'system-unlock');
  assert.equal(grantFor(raise, B, SAM).level, 'view');
  assert.equal(grantFor(step(raise, b('UNLOCK_OK')), B, SAM).level, 'control');
});

test('removal and leaving end the permission for good', () => {
  // The device that was given access is removed and joins again: nothing is left.
  let w = walk(joined(), pcAlways(), ...openPc, m('REMOVE_ASK', { id: B }), m('REMOVE_CONFIRM'));
  assert.equal(activeSession(w, PC), null);
  assert.equal(grantFor(w, PC, 'device:' + B), null);
  w = walk(w, b('JOIN_AGAIN'), b('ALLOW'));
  assert.deepEqual(access(w, B, PC), { level: 'control', always: 'none', until: null, blocked: null });
  // The device that gave access is removed and joins again: back to the defaults.
  w = walk(joined(), ...always(SAM), m('REMOVE_ASK', { id: B }), m('REMOVE_CONFIRM'), b('JOIN_AGAIN'), b('ALLOW'));
  assert.deepEqual(levels(w, B), { mine: 'control' });
  // Sam leaves: the session closes, the permission is gone, Bidur is told.
  w = walk(joined(), ...always(SAM), ...samOpens, ev('MEMBER_REMOVED', { person: 'sam', ws: 'fintex' }));
  assert.equal(activeSession(w, B), null);
  assert.deepEqual(levels(w, B), { mine: 'control' });
  assert.ok(noticesFor(w, B).some(n => n.type === 'left' && n.who === 'sam'));
  // Leaving one workspace for another leaves its permissions behind too.
  w = walk(joined({ workspaces: 'several' }), ...shareWith(SAM), b('OPEN_WORKSPACES'), b('SWITCH_TO', { ws: 'harbour' }), b('ALLOW'));
  assert.equal(w.phones[B].ws, 'harbour');
  assert.deepEqual(levels(w, B), { mine: 'control' });
});

test('an admin never gains access, and can only tighten', () => {
  const w = walk(joined({ role: 'admin' }), m('OPEN_OWN', { id: B }));
  assert.ok(multiesGroups(w).some(g => g.devices.some(d => d.id === 'maya-phone')), 'an admin sees that it exists');
  assert.equal(access(w, B, 'maya-phone').level, 'none', 'and cannot use it');
  assert.ok(!homeGroups(w, B).shared.some(g => g.devices.some(d => d.id === 'maya-phone')));
  for (const id of ['maya-phone', S]) assert.equal(step(w, m('OPEN_OWN', { id })), w, 'no dialog for a device of somebody else');
  // The same person sees the same devices in the app as admin or member.
  const ids = role => { const g = homeGroups(joined({ role }), B); return [...g.mine, ...g.shared.flatMap(x => x.devices)].map(d => d.id); };
  assert.deepEqual(ids('admin'), ids('member'));
  // Forbidding ends it everywhere; permitting again brings nothing back.
  let x = walk(joined(), ...always(SAM), ...samOpens, m('POLICY_ALWAYS'));
  assert.equal(viewKey(x, 'multies'), 'dialog-forbid');
  x = step(x, m('POLICY_FORBID'));
  assert.equal(activeSession(x, B), null);
  assert.equal(x.sessions.at(-1).reason, 'workspace');
  assert.equal(grantFor(x, B, SAM).always, null);
  assert.ok(noticesFor(x, B).some(n => n.type === 'forbidden'));
  const page = walk(x, ...myPhone);
  assert.equal(step(page, b('ALWAYS_OPEN')), page, 'cannot be turned on while forbidden');
  assert.equal(step(x, ev('AT_DEVICE', { id: PC, to: 'device:' + B })), x);
  const back = step(x, m('POLICY_ALWAYS'));
  assert.deepEqual(back.grants, x.grants);
  // The default for new devices changes new devices only, and is at most See.
  const see = step(joined(), m('POLICY_FRESH', { value: 'see' }));
  assert.deepEqual(levels(see, B), { mine: 'control' });
  assert.equal(step(see, m('POLICY_FRESH', { value: 'view' })), see);
  assert.deepEqual(levels(walk(see, ev('NEW_DEVICE')), 'new-phone'), { mine: 'control', everyone: 'see' });
  // A member has none of these.
  const member = joined({ role: 'member' });
  for (const a of [m('POLICY_ALWAYS'), m('POLICY_FRESH', { value: 'see' })]) assert.equal(step(member, a), member);
});

test('Multies changes Ask me sharing, and can only stop or lower Always allow', () => {
  let w = walk(joined(), ...shareWith(SAM), m('OPEN_OWN', { id: B }));
  assert.equal(grantFor(step(w, m('SET_LEVEL', { to: SAM, level: 'control' })), B, SAM).level, 'control');
  w = step(w, m('RENAME_DEVICE', { name: '  Desk phone ' }));
  assert.equal(device(w, B).name, 'Desk phone');
  assert.equal(step(w, m('RENAME_DEVICE', { name: '' })), w);
  const on = walk(joined(), ...always(SAM), m('OPEN_OWN', { id: B }));
  assert.equal(step(on, m('SET_LEVEL', { to: SAM, level: 'control' })), on, 'more without asking is not given from here');
  assert.equal(grantFor(step(on, m('STOP_ALWAYS', { to: SAM })), B, SAM).always, null);
  for (const type of ['ALWAYS_FOR', 'TURN_ON', 'RESUME_ALWAYS']) assert.equal(step(w, m(type, { to: SAM })), w);
  const shared = walk(joined(), m('OPEN_OWN', { id: PC }), m('SHARE_OPEN'), m('SHARE_PICK', { to: 'person:maya' }), m('SHARE_DONE'));
  assert.deepEqual(grantFor(shared, PC, 'person:maya'), { device: PC, to: 'person:maya', level: 'view', always: null });
});

test('offline or without Multies, access can be taken away but never widened', () => {
  for (const cut of ['GO_OFFLINE', 'MULTIES_DOWN']) {
    const sheet = walk(joined(), ...shareWith(SAM), ...myPhone, b('GRANT_OPEN', { to: SAM }), ev(cut));
    assert.equal(canWiden(sheet, B), false);
    assert.equal(step(sheet, b('SET_LEVEL', { level: 'control' })), sheet, cut);
    assert.equal(grantFor(step(sheet, b('SET_LEVEL', { level: 'see' })), B, SAM).level, 'see', cut);
    assert.equal(grantFor(step(sheet, b('REMOVE_GRANT')), B, SAM), null, cut);
    const adding = walk(joined(), ...myPhone, b('SHARE_ACCESS'), b('PICK', { to: SAM }), ev(cut));
    assert.equal(step(adding, b('GRANT')), adding, cut);
    const turning = walk(joined(), ...myPhone, b('ALWAYS_OPEN'), b('PICK', { to: SAM }), b('TURN_ON'), ev(cut), b('UNLOCK_OK'));
    assert.ok(!(grantFor(turning, B, SAM) || {}).always, cut);
  }
});

test('notices: every visit nobody approved, and every new device on the account', () => {
  let w = walk(joined(), ...always(SAM), ...samOpens);
  assert.deepEqual(noticesFor(w, B), [], 'while it is going the banner says it');
  w = walk(w, ev('TIME', { minutes: 12 }), s('END'));
  assert.equal(noticesFor(w, B)[0].type, 'used');
  assert.equal(noticesFor(w, S).length, 0, 'only the owner is told');
  const open = step(w, b('NOTICE_HISTORY', { notice: noticesFor(w, B)[0].id }));
  assert.equal(viewKey(open, B), 'history');
  // The phone that opened the PC does not tell itself.
  assert.deepEqual(noticesFor(walk(joined(), pcAlways(), ...openPc, b('END')), B), []);
  // A visit somebody allowed is in the history without a notice.
  const asked = walk(joined(), ...shareWith(SAM), s('OPEN_DEVICE', { id: B }), s('VIEW'), b('ALLOW_VIEW'), b('CAPTURE_START'), b('NOTIF_ALLOW'), s('END'));
  assert.deepEqual(noticesFor(asked, B), []);
  // A new device can only ask, and "It wasn't me" removes it.
  let n = step(joined(), ev('NEW_DEVICE'));
  assert.deepEqual([access(n, 'new-phone', B).level, access(n, 'new-phone', B).always], ['control', 'none']);
  n = walk(n, b('NOTICE_NOT_ME', { notice: noticesFor(n, B)[0].id }), b('REMOVE_DEVICE'));
  assert.equal(device(n, 'new-phone'), undefined);
  assert.deepEqual(noticesFor(n, B), []);
});

test('history: who, when, how long, viewed or controlled, and whether nobody was there', () => {
  const w = replay(CATALOG.find(c => c.id === 'history').actions);
  const h = historyOf(w, B).map(x => [x.who, x.ended - x.at, !!x.controlled, x.always]);
  assert.deepEqual(h, [['sam', 25, true, false], ['sam', 3, false, true], ['sam', 12, false, true]]);
  assert.ok(historyOf(w, B).every((x, i, all) => i === 0 || all[i - 1].at >= x.at), 'newest first');
  // A request that was refused is not a visit.
  assert.deepEqual(historyOf(walk(joined(), ...shareWith(SAM), s('OPEN_DEVICE', { id: B }), s('VIEW'), b('DECLINE_VIEW')), B), []);
});

test('Show my screen now is a one-time offer: it gives View, and leaves no permission behind', () => {
  const w = walk(joined(), b('SHARE'), b('NOTIF_ALLOW'), b('SHARE_WITH', { target: S }), b('CAPTURE_START'), s('WATCH'));
  assert.equal(activeSession(w, S).status, 'live');
  assert.equal(step(w, s('ASK_CONTROL')), w);
  assert.deepEqual(levels(w, B), { mine: 'control' });
  const strangers = walk(joined({ team: 'unshared' }), b('SHARE'), b('NOTIF_ALLOW'));
  assert.equal(step(strangers, b('SHARE_WITH', { target: S })), strangers, 'not to someone this phone has no tie to');
});

// ---------- invariants over random walks ----------

function deepFreeze(o) { if (o && typeof o === 'object' && !Object.isFrozen(o)) { Object.freeze(o); Object.values(o).forEach(deepFreeze); } return o; }

function rng(seed) { let x = seed >>> 0; return () => { x ^= x << 13; x >>>= 0; x ^= x >>> 17; x ^= x << 5; x >>>= 0; return x / 4294967296; }; }

const PHONE_ACTIONS = ['CONTINUE', 'SIGN_IN', 'ALLOW', 'DECLINE', 'CLOSE_BROWSER', 'CONTINUE_VPN', 'VPN_OK', 'VPN_CANCEL', 'ALLOW_VPN', 'RETRY', 'INVITE', 'JOIN_INVITE',
  'OPEN_DEVICE', 'VIEW', 'COPY_ADDRESS', 'DETAILS', 'BACK', 'CLOSE_SHEET', 'REFRESH', 'REFRESH_DONE', 'OPEN_WORKSPACES', 'SWITCH_TO', 'SETTINGS', 'TOGGLE_ON', 'TURN_ON', 'TOGGLE_NOTIF',
  'SHARE', 'NOTIF_ALLOW', 'NOTIF_DENY', 'SHARE_WITH', 'CAPTURE_START', 'CAPTURE_CANCEL', 'ALLOW_VIEW', 'DECLINE_VIEW', 'WATCH', 'NOT_NOW', 'STOP', 'END', 'CANCEL_ASK',
  'ASK_CONTROL', 'ALLOW_CONTROL', 'DECLINE_CONTROL', 'RELEASE_CONTROL', 'ASK_AGAIN', 'DISMISS_RESULT', 'JOIN_AGAIN', 'CHOOSE_WORKSPACE', 'SCAN', 'OPEN_IN_MNET', 'ADD_PHONE',
  'CANCEL_ADD', 'CLOSE_WEB', 'ADD_DEVICE', 'BATTERY_OPEN', 'BATTERY_DISMISS', 'BATTERY_PICK', 'RENAME_OPEN', 'RENAME', 'ADVANCED', 'MANUAL', 'TECH', 'JOIN_MANUAL', 'SUPPORT',
  'SUPPORT_LINK', 'SIGN_OUT_ASK', 'SIGN_OUT', 'TOAST_DONE',
  'WHO_CAN', 'HISTORY', 'SHARE_ACCESS', 'GRANT_OPEN', 'REMOVE_DEVICE', 'NOTICE_DISMISS', 'NOTICE_HISTORY', 'NOTICE_NOT_ME', 'UNTIL_DATE', 'USE_PIN', 'PIN_BACK', 'UNLOCK_CANCEL',
  'RESUME_ALWAYS', 'START_SHARING', 'SET_ASK', 'REMOVE_GRANT'];
// Tried more often, so that the walks spend most of their time with sharing on.
const SHARING_ACTIONS = ['PICK', 'PICK_LEVEL', 'GRANT', 'SET_LEVEL', 'ALWAYS_OPEN', 'ALWAYS_FOR', 'UNTIL', 'TURN_ON', 'UNLOCK_OK', 'PIN_KEY', 'CAPTURE_START', 'VIEW', 'OPEN_DEVICE', 'ASK_CONTROL', 'SHARE_ACCESS', 'GRANT_OPEN', 'STOP', 'BACK'];
const WORLD_ACTIONS = ['GO_OFFLINE', 'GO_ONLINE', 'MULTIES_DOWN', 'MULTIES_UP', 'BATTERY_SAVER', 'MEMBER_REMOVED', 'CODE_EXPIRED', 'NO_ANSWER', 'HOST_ANSWER', 'VIEWER_ANSWER', 'CONTROL_ANSWER', 'ASK', 'TIME', 'RESTART', 'SLEEP', 'WAKE', 'AT_DEVICE', 'NEW_DEVICE'];
const MULTIES_ACTIONS = ['OPEN_ADD', 'NEW_CODE', 'CLOSE_DIALOG', 'REMOVE_ASK', 'REMOVE_CONFIRM', 'OPEN_OWN', 'RENAME_DEVICE', 'SHARE_OPEN', 'SHARE_BACK', 'SHARE_PICK', 'PICK_LEVEL', 'SHARE_DONE', 'SET_LEVEL', 'STOP_ALWAYS', 'REMOVE_GRANT', 'POLICY_FRESH', 'POLICY_ALWAYS', 'POLICY_FORBID'];
const DEVICE_IDS = [B, S, FIXTURES.newcomer.id, ...FIXTURES.devices.map(d => d.id)];
const TOS = ['mine', 'everyone', 'person:sam', 'person:sam', 'person:bidur', 'person:maya', ...['bidur-iphone', 'bidur-pc', 'sam-laptop', B, S].map(id => 'device:' + id)];

const SCRIPTS = [samOpens, openPc, always(SAM), always('device:' + IPHONE, 'hour', 'view'), shareWith(SAM, 'control'), [pcAlways({ until: 'today' })], [b('CLOSE_SHEET'), b('BACK'), b('BACK')], [s('CLOSE_SHEET'), s('BACK'), s('BACK')],
  [b('SHARE'), b('NOTIF_ALLOW'), b('SHARE_WITH', { target: S }), b('CAPTURE_START'), s('WATCH')]];

function randomAction(w, r) {
  const pick = list => list[Math.floor(r() * list.length)];
  const sessionId = () => (w.sessions.length && r() < 0.8 ? pick(w.sessions).id : 's' + Math.floor(r() * 9));
  const codeId = () => (w.codes.length && r() < 0.8 ? pick(w.codes).id : 'c' + Math.floor(r() * 9));
  const roll = r();
  const sharing = { to: pick(TOS), level: pick(['none', 'see', 'view', 'control', 'root']), until: pick(['hour', 'today', 'date', 'off', 'never']), value: pick(['2026-12-20', '2020-01-01', 'see', 'none', 'view']), notice: pick(w.notices.map(n => n.id).concat('n0')) };
  if (roll < 0.7) {
    const type = pick(roll < 0.4 ? SHARING_ACTIONS : PHONE_ACTIONS);
    return { on: pick(PHONES), type, ...sharing, id: pick(DEVICE_IDS), target: pick(DEVICE_IDS), ws: pick(['fintex', 'harbour', 'northwind', 'nowhere']), code: codeId(), name: pick(["Bidur's Galaxy S23", 'Work phone', '', 'x'.repeat(50)]) };
  }
  if (roll < 0.84) return { on: 'multies', type: pick(MULTIES_ACTIONS), ...sharing, id: pick(DEVICE_IDS), name: pick(['Desk phone', '']) };
  return { on: 'world', type: pick(WORLD_ACTIONS), ...sharing, minutes: pick([1, 30, 60, 1440]), id: pick(DEVICE_IDS), phone: pick(PHONES), session: sessionId(), code: codeId(), answer: pick(['allow', 'decline']), person: pick(['bidur', 'sam', 'maya']), ws: pick(['fintex', 'harbour']), viewer: pick(PHONES), host: pick(DEVICE_IDS) };
}

// A second, deliberately plain reading of the rules, so the model is not
// checked against itself: what a list gives one device, and what it gives
// with nobody there.
function given(w, viewer, host) {
  const v = device(w, viewer), h = device(w, host);
  const fits = g => g.device === host && ({ mine: v.owner === h.owner, everyone: true, ['person:' + v.owner]: true, ['device:' + viewer]: true })[g.to] === true;
  const best = list => Math.max(0, ...list.map(g => ['none', 'see', 'view', 'control'].indexOf(g.level)));
  const mine = w.grants.filter(fits);
  const open = h.paused || !w.policy[h.ws].always || (h.platform.startsWith('Android') && !h.sharing) ? [] : mine.filter(g => g.always && g.to !== 'mine' && g.to !== 'everyone' && (g.always.ends === null || g.always.ends > w.now));
  return { level: best(mine), always: best(open) };
}

// What one action may never do, whoever sent it.
function checkStep(before, a, after, where) {
  const key = g => g.device + ' ' + g.to;
  const old = new Map(before.grants.map(g => [key(g), g]));
  const ownerOf = id => (device(before, id) || device(after, id) || {}).owner;
  for (const g of after.grants) {
    const was = old.get(key(g));
    const more = !was || rank(g.level) > rank(was.level);
    const on = g.always && !(was && was.always && was.level === g.level && was.always.ends === g.always.ends);
    const lowered = g.always && was && was.always && rank(g.level) < rank(was.level);
    const joining = !before.devices.some(d => d.id === g.device && d.ws === device(after, g.device).ws);
    // Always allow is turned on or raised only on the device itself, after its unlock step.
    if (on && !lowered) assert.ok((a.on === g.device && ['UNLOCK_OK', 'PIN_KEY', 'CAPTURE_START'].includes(a.type)) || (a.type === 'AT_DEVICE' && a.id === g.device), `${where}: Always allow turned on from elsewhere`);
    if (!more || joining) continue;
    // Only the device itself, or its owner in Multies, ever gives more.
    assert.ok(a.on === g.device || (a.on === 'multies' && ownerOf(g.device) === 'bidur') || a.type === 'AT_DEVICE', `${where}: ${a.on} widened ${key(g)}`);
    if (PHONES.includes(a.on)) assert.ok(connected(before, a.on) && !before.multiesDown, `${where}: access widened while cut off`);
  }
  for (const x of after.sessions) {
    const was = before.sessions.find(y => y.id === x.id);
    if (x.status !== 'live' || (was && was.status === 'live')) continue;
    if (x.always) assert.ok(a.on === x.viewer && ['UNLOCK_OK', 'PIN_KEY'].includes(a.type), `${where}: opened without proving who it is`);
    else if (x.by === 'viewer') assert.ok((a.on === x.host && ['ALLOW_VIEW', 'CAPTURE_START'].includes(a.type)) || a.type === 'HOST_ANSWER', `${where}: opened without anyone allowing it`);
  }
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
    const may = given(w, x.viewer, x.host);
    if (x.by === 'viewer') assert.ok(may.level >= 2, `${where}: a session without permission`);
    if (x.always) assert.ok(may.always >= 2, `${where}: an unattended session without Always allow`);
    if (x.control !== 'off') assert.ok(may.level === 3, `${where}: control without permission`);
    assert.notEqual(h.platform, 'iPhone', `${where}: an iPhone was opened`);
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
  for (const g of w.grants) {
    const d = device(w, g.device);
    assert.ok(d, `${where}: a list without a device`);
    assert.ok(['see', 'view', 'control'].includes(g.level));
    if (g.always) assert.ok(/^(person|device):/.test(g.to) && g.level !== 'see' && w.policy[d.ws].always && d.platform !== 'iPhone', `${where}: Always allow where it may not be (${g.to})`);
    if (g.to.startsWith('person:')) assert.ok(w.roles[d.ws][g.to.slice(7)], `${where}: shared with somebody who left`);
    if (g.to.startsWith('device:')) assert.equal((device(w, g.to.slice(7)) || {}).owner, d.owner, `${where}: shared with a removed device`);
  }
  assert.equal(new Set(w.grants.map(g => g.device + g.to)).size, w.grants.length, `${where}: the same name is on a list twice`);
  for (const id of PHONES) for (const d of homeGroups(w, id).shared.flatMap(g => g.devices)) assert.ok(given(w, id, d.id).level >= 1, `${where}: ${d.id} is listed without being shared`);
  // A phone can only be in a workspace it belongs to.
  for (const d of w.devices) assert.ok(w.roles[d.ws] && w.roles[d.ws][d.owner], `${where}: ${d.id} in a workspace its owner left`);
  assert.equal(typeof viewKey(w, 'multies'), 'string');
}

test('random walks keep every invariant and never mutate the state they start from', () => {
  let steps = 0;
  const seen = new Set();
  const optionSets = [{}, { workspaces: 'several' }, { team: 'empty' }, { team: 'large', role: 'member' }, { signedIn: 'no', quality: 'slow' }];
  for (let seed = 1; seed <= 300; seed++) {
    const r = rng(seed * 2654435761);
    const options = optionSets[seed % optionSets.length];
    const starts = [initial(options), walk(joined(options), ...shareWith(SAM)), joined(options), walk(joined(options), ...always(SAM, 'today', 'control')), walk(joined(options), pcAlways({ until: 'hour' }))];
    let w = deepFreeze(starts[Math.floor(seed / optionSets.length) % starts.length]);
    const usedCodes = new Map();
    let queue = [];
    for (let i = 0; i < 90; i++) {
      // Now and then a short run of sensible taps, so walks get deep enough.
      if (!queue.length && r() < 0.1) queue = [...SCRIPTS[Math.floor(r() * SCRIPTS.length)]];
      const a = queue.shift() || randomAction(w, r);
      const next = step(w, a); // throws if it tried to change a frozen state
      checkInvariants(next, `seed ${seed} step ${i} ${a.on}:${a.type}`);
      checkStep(w, a, next, `seed ${seed} step ${i} ${a.on}:${a.type}`);
      for (const x of next.sessions) if (x.status === 'live') seen.add(x.always ? 'always' : x.by);
      if (next.grants.some(g => g.always)) seen.add('on');
      for (const c of next.codes) if (c.status === 'used') {
        if (usedCodes.has(c.id)) assert.equal(usedCodes.get(c.id), c.usedBy, `code ${c.id} redeemed twice`);
        usedCodes.set(c.id, c.usedBy);
      }
      w = deepFreeze(next);
      steps++;
    }
  }
  assert.ok(steps >= 27000);
  assert.deepEqual([...seen].sort(), ['always', 'host', 'on', 'viewer'], 'the walks really reached every kind of session');
});

test('every option value starts a valid world', () => {
  for (const [key, values] of Object.entries(OPTIONS)) for (const v of values) checkInvariants(initial({ [key]: v }), `${key}=${v}`);
});
