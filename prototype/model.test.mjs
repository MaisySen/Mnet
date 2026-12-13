import test from 'node:test';
import assert from 'node:assert/strict';
import { fixtures, initial, step, navBlock } from './model.mjs';
const walk=(s,...actions)=>actions.reduce(step,s);
const enrolled = scenario => walk(initial(scenario),'SIGN_IN','RETURN','CHOOSE','ADD','ALLOW','CHECK','VERIFY','DONE');
const active = scenario => walk(enrolled(scenario),'DETAIL','CONNECT','REQUEST','HOST_REPLY','VIEW');
// An already enrolled phone starts disconnected and must pass the checks again.
const reconnected = scenario => walk(initial(scenario),'RECONNECT','CHECK','VERIFY');

test('owner setup cannot report ready before both DNS and peer traffic',()=>{
 let s=walk(initial(),'SIGN_IN','RETURN','CHOOSE','ADD','ALLOW','CHECK');
 assert.equal(s.screen,'checks'); assert.equal(s.enrolled,false); assert.equal(s.traffic,false);
 s=step(s,'VERIFY'); assert.equal(s.screen,'ready'); assert.equal(s.dns,true); assert.equal(s.traffic,true);
});
test('identity-only login cannot enter an eligible workspace',()=>{
 const s=walk(initial('Not eligible'),'SIGN_IN','RETURN','CHOOSE','ADD','ALLOW','CHECK','VERIFY');
 assert.equal(s.screen,'blocked'); assert.equal(s.enrolled,false); assert.equal(s.session,false);
});
test('declined OS permission stays cancellable without connecting',()=>{
 let s=walk(initial('Permission declined'),'SIGN_IN','RETURN','CHOOSE','ADD','ALLOW');
 assert.equal(s.screen,'permission'); assert.equal(s.vpn,false); assert.equal(s.enrolled,false);
 s=step(s,'CANCEL'); assert.equal(s.screen,'devices'); assert.equal(s.vpn,false);
});
test('DNS failure cannot report connected or retain a VPN',()=>{
 const s=enrolled('Connection failed'); assert.equal(s.screen,'failed'); assert.equal(s.enrolled,false); assert.equal(s.vpn,false);
});
test('view consent and control consent are distinct',()=>{
 let s=active(); assert.equal(s.screen,'active'); assert.equal(s.capture,true); assert.equal(s.control,false);
 s=step(s,'HOST_ALLOW'); assert.equal(s.control,false);
 s=walk(s,'CONTROL_REQUEST','HOST_ALLOW'); assert.equal(s.control,true);
});
test('cancelled request ignores a late approval',()=>{
 const s=walk(enrolled(),'DETAIL','CONNECT','REQUEST','CANCEL','HOST_REPLY','VIEW','HOST_ALLOW');
 assert.equal(s.session,false); assert.equal(s.control,false); assert.equal(s.screen,'device');
});
test('network loss clears control and safe resume does not silently restore it',()=>{
 const s=walk(active(),'CONTROL_REQUEST','HOST_ALLOW','NETWORK_LOST','RECOVER');
 assert.equal(s.screen,'active'); assert.equal(s.control,false); assert.equal(s.session,true);
});
test('network loss during consent requires reconnect before host can allow',()=>{
 const s=walk(active(),'CONTROL_REQUEST','NETWORK_LOST','HOST_ALLOW');
 assert.equal(s.screen,'reconnecting'); assert.equal(s.control,false);
});
test('membership removal ends capture, control and session, including stale approval',()=>{
 const s=walk(active(),'CONTROL_REQUEST','HOST_ALLOW','MEMBERSHIP_REMOVED','HOST_ALLOW','RECOVER');
 assert.equal(s.screen,'blocked'); assert.equal(s.control,false); assert.equal(s.capture,false); assert.equal(s.session,false);
});
test('end and sign out stop the session',()=>{
 for(const a of ['END','SIGN_OUT']) {const s=step(active(),a); assert.equal(s.session,false);assert.equal(s.control,false);assert.equal(s.capture,false);}
});
test('offline and declined cases grant no session',()=>{
 let s=walk(reconnected('Peer offline'),'DETAIL','CONNECT','REQUEST','HOST_REPLY','VIEW');
 assert.equal(s.screen,'offline');assert.equal(s.session,false);
 s=active('Session declined'); assert.equal(s.screen,'declined'); assert.equal(s.session,false);
});
test('device removal has exact confirmation and cannot be replayed through stale detail',()=>{
 let s=walk(enrolled(),'DETAIL','REMOVE','CONFIRM_REMOVE','DETAIL','CONNECT','REQUEST','HOST_REPLY','VIEW');
 assert.equal(s.removed,true);assert.equal(s.session,false);assert.equal(s.screen,'devices');
 s=walk(enrolled(),'DETAIL','REMOVE','CANCEL');assert.equal(s.removed,false);assert.equal(s.screen,'device');
});
test('signing out and back in cannot restore a removed device',()=>{
 let s=walk(enrolled(),'DETAIL','REMOVE','CONFIRM_REMOVE'); assert.equal(s.removed,true);
 s=walk(s,'SETTINGS','SIGN_OUT','SIGN_IN','RETURN','CHOOSE');
 assert.equal(s.screen,'devices'); assert.equal(s.enrolled,true,'own enrollment is separate from sign-in');
 assert.equal(s.removed,true,'removal needs fresh authorization, not a new sign-in');
 assert.equal(walk(s,'DETAIL','CONNECT','REQUEST','HOST_REPLY','VIEW').session,false);
});
test('every review scenario differs from owner setup, and Membership removed shows revoked access',()=>{
 const events=['SIGN_IN','RETURN','CHOOSE','ADD','ALLOW','CHECK','VERIFY','DONE','DETAIL','CONNECT','REQUEST','HOST_REPLY','VIEW'];
 const trace=fixture=>{let s=initial(fixture);const seen=[s.screen];for(const e of events){s=step(s,e);seen.push(s.screen);}return seen.join('>');};
 for(const fixture of fixtures.slice(1))assert.notEqual(trace(fixture),trace('Owner setup'),fixture+' is only a second name for Owner setup');
 let s=initial('Membership removed');
 assert.equal(s.screen,'blocked'); assert.equal(s.session,false); assert.equal(s.capture,false); assert.match(s.notice,/^Workspace access was removed/);
 s=walk(s,'SIGN_OUT','SIGN_IN','RETURN');
 assert.equal(s.screen,'blocked','signing in again must not restore removed membership'); assert.match(s.notice,/does not restore/);
 assert.equal(walk(s,'CHOOSE','ADD','ALLOW','DETAIL','CONNECT','VIEW','HOST_ALLOW').screen,'blocked');
});
test('navigation cannot abandon setup or an active session',()=>{
 for(const s of [walk(initial(),'SIGN_IN'),walk(initial(),'SIGN_IN','RETURN','CHOOSE','ADD'),active()]) {
  assert.equal(step(s,'NAV_DEVICES').screen,s.screen);assert.equal(step(s,'NAV_SETTINGS').screen,s.screen);
 }
});
test('a notice describes only the transition that produced it and never follows the user to a later screen',()=>{
 let s=walk(reconnected('Existing devices'),'SETTINGS','DISCONNECT'); assert.match(s.notice,/^Disconnected in the simulation/);
 s=walk(s,'BACK','RECONNECT','CHECK','VERIFY','DETAIL','CONNECT','REQUEST','HOST_REPLY','VIEW');
 assert.equal(s.screen,'active'); assert.equal(s.notice,'','an active view must not still say remote access is stopped');
 s=walk(reconnected('Existing devices'),'DETAIL','CONNECT','REQUEST','CANCEL'); assert.match(s.notice,/^Request cancelled/);
 s=walk(s,'CONNECT','REQUEST'); assert.equal(s.screen,'waiting'); assert.equal(s.notice,'','a new pending request must not say it was cancelled');
 s=walk(active(),'NETWORK_LOST','RECOVER'); assert.match(s.notice,/Control needs fresh host approval/);
 s=walk(s,'CONTROL_REQUEST','HOST_ALLOW'); assert.equal(s.control,true); assert.equal(s.notice,'','granted control must not still say approval is needed');
 s=walk(initial(),'SIGN_IN','RETURN','CHOOSE','ADD','DECLINE'); assert.match(s.notice,/^Permission was not granted/);
 assert.match(step(s,'DECLINE').notice,/^Permission was not granted/,'a repeated decline is reported again');
 assert.equal(step(s,'CANCEL').notice,'');
 const blocked=step(active(),'MEMBERSHIP_REMOVED'); assert.match(blocked.notice,/^Workspace access was removed/);
 assert.equal(step(blocked,'HOST_ALLOW'),blocked,'an ignored event keeps the visible explanation');
 assert.equal(step(s,'FORGED_ALLOW'),s);
});
test('a disconnected phone cannot request or hold a session until its connection checks pass again',()=>{
 let s=initial('Existing devices'); assert.equal(s.enrolled,true); assert.equal(s.vpn,false,'the scenario starts with This phone shown as Disconnected');
 s=walk(s,'DETAIL','CONNECT'); assert.equal(s.screen,'device','a disconnected phone must not reach the request screen'); assert.match(s.notice,/phone is disconnected/i); assert.match(s.notice,/connect this phone/i);
 s=walk(s,'REQUEST','HOST_REPLY','VIEW','HOST_ALLOW'); assert.equal(s.session,false); assert.equal(s.capture,false); assert.equal(s.screen,'device');
 s=walk(s,'BACK','RECONNECT'); assert.equal(s.screen,'connecting'); assert.equal(s.session,false);
 s=step(s,'CHECK'); assert.equal(s.screen,'checks'); assert.equal(s.traffic,false,'a reconnect must check peer traffic again');
 s=step(s,'VERIFY'); assert.equal(s.screen,'devices'); assert.equal(s.vpn,true); assert.equal(s.traffic,true); assert.match(s.notice,/checks passed/i); assert.match(s.notice,/simulat/i);
 assert.equal(walk(s,'DETAIL','CONNECT').screen,'request');
 assert.equal(walk(s,'DETAIL','CONNECT','REQUEST','HOST_REPLY','VIEW').session,true);
 // Disconnecting takes the ability away again; so does signing out.
 let off=walk(s,'SETTINGS','DISCONNECT','BACK','DETAIL','CONNECT'); assert.equal(off.screen,'device'); assert.equal(off.vpn,false); assert.match(off.notice,/phone is disconnected/i);
 off=walk(s,'SETTINGS','SIGN_OUT','SIGN_IN','RETURN','CHOOSE','DETAIL','CONNECT'); assert.equal(off.screen,'device'); assert.equal(off.session,false);
 // Reconnecting is cancellable and is only offered to an enrolled, disconnected phone.
 assert.equal(walk(initial('Existing devices'),'RECONNECT','CANCEL').vpn,false);
 assert.equal(walk(initial('Existing devices'),'RECONNECT','CHECK','CANCEL').vpn,false);
 assert.equal(step(s,'RECONNECT'),s,'an already connected phone has nothing to reconnect');
 const fresh=walk(initial(),'SIGN_IN','RETURN','CHOOSE'); assert.equal(step(fresh,'RECONNECT'),fresh,'a phone that was never enrolled cannot skip setup by reconnecting');
});
test('disconnect reports what actually happened to this phone',()=>{
 const never=walk(initial(),'SIGN_IN','RETURN','CHOOSE','SETTINGS','DISCONNECT');
 assert.equal(never.enrolled,false); assert.doesNotMatch(never.notice,/ownership is kept/i,'a phone that was never enrolled has no ownership to keep'); assert.match(never.notice,/not enrolled/i); assert.match(never.notice,/nothing/i);
 const already=walk(initial('Existing devices'),'SETTINGS','DISCONNECT');
 assert.match(already.notice,/already disconnected/i); assert.equal(already.vpn,false);
 const connected=walk(reconnected('Existing devices'),'SETTINGS','DISCONNECT');
 assert.match(connected.notice,/^Disconnected in the simulation\. Device ownership is kept/); assert.equal(connected.vpn,false);
});
test('the reason navigation is unavailable matches the screen',()=>{
 assert.equal(navBlock(reconnected('Existing devices')),'');
 assert.equal(navBlock(walk(initial('Existing devices'),'SETTINGS')),'');
 for(const s of [initial(),walk(initial(),'SIGN_IN'),walk(initial(),'SIGN_IN','RETURN')]){
  assert.match(navBlock(s),/sign in/i,s.screen+': nothing has been started that could be finished or cancelled'); assert.doesNotMatch(navBlock(s),/finish or cancel/i);
 }
 assert.match(navBlock(walk(initial(),'SIGN_IN','RETURN','CHOOSE','ADD')),/finish or cancel/i);
 assert.match(navBlock(active()),/end the session/i);
 assert.match(navBlock(initial('Membership removed')),/blocked/i);
 assert.match(navBlock(walk(initial('Not eligible'),'SIGN_IN','RETURN')),/blocked/i);
 // The refusal a blocked navigation attempt reports is that same reason.
 for(const s of [initial(),walk(initial(),'SIGN_IN','RETURN','CHOOSE','ADD'),active()])assert.equal(step(s,'NAV_SETTINGS').notice,navBlock(s));
});
test('unknown events cannot grant permission',()=>{const s=initial();assert.deepEqual(step(s,'FORGED_ALLOW'),s);assert.throws(()=>initial('unknown'));});

test('all reachable prototype states preserve capability and eligibility invariants',()=>{
 const events=['SIGN_IN','RETURN','CHOOSE','ADD','ALLOW','DECLINE','CANCEL','CHECK','VERIFY','DONE','RETRY','DETAIL','CONNECT','REQUEST','HOST_REPLY','VIEW','CONTROL_REQUEST','HOST_ALLOW','NETWORK_LOST','RECOVER','TIMEOUT','END','REMOVE','CONFIRM_REMOVE','SETTINGS','DISCONNECT','RECONNECT','BACK','SIGN_OUT','MEMBERSHIP_REMOVED','NAV_DEVICES','NAV_SETTINGS'];
 let count=0;
 for(const fixture of fixtures){
  const q=[initial(fixture)],seen=new Set();
  while(q.length){const s=q.shift();const key=JSON.stringify({...s,notice:''});if(seen.has(key))continue;seen.add(key);count++;
   assert.ok(!s.control || s.session && s.capture,fixture+': control requires capture and session');
   assert.ok(!s.capture || s.session,fixture+': capture requires session');
   assert.ok(!s.session || s.vpn,fixture+': a session requires this phone to be connected');
   assert.ok(!['request','waiting','host-consent','active','control-consent','reconnecting'].includes(s.screen) || s.vpn,fixture+': '+s.screen+' reached from a disconnected phone');
   // The blocked screen shows no connection state; every other screen outside the checks themselves does.
   assert.ok(!s.vpn || ['connecting','checks','blocked'].includes(s.screen) || s.dns && s.traffic,fixture+': shown as connected without passed checks on '+s.screen);
   assert.ok(s.screen!=='blocked' || !s.session && !s.control && !s.capture);
   assert.ok(s.screen!=='ready' || s.dns && s.traffic && s.enrolled);
   for(const e of events)q.push(step(s,e));
  }
 }
 assert.ok(count>100); console.log('Checked reachable model states:',count);
});
