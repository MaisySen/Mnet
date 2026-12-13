// Local-only browser verification. Requires Node22+ and Chrome; no user profile is loaded.
import { createServer } from 'node:http';
import { spawn, execFileSync } from 'node:child_process';
import {readFileSync,openSync,readSync,closeSync} from 'node:fs';
import {chromeWaitSnapshot,chromePressureSnapshot} from '../scripts/chrome-wait-diagnostics.mjs';
import { mkdtemp, readFile, rm, mkdir, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import assert from 'node:assert/strict';
import {chromeStartupDiagnostics} from '../scripts/chrome-startup-diagnostics.mjs';
import {chromePipeDiagnostics,chromeVersionCategory,chromeProcessState} from '../scripts/chrome-pipe-diagnostics.mjs';
const here=dirname(fileURLToPath(import.meta.url));
const files=new Map([['/','index.html'],['/index.html','index.html'],['/style.css','style.css'],['/app.mjs','app.mjs'],['/model.mjs','model.mjs']]);
const server=createServer(async(req,res)=>{const file=files.get(req.url);if(!file){res.writeHead(404);res.end();return;}try{res.setHeader('content-type',file.endsWith('.mjs')?'text/javascript':file.endsWith('.css')?'text/css':'text/html');res.end(await readFile(join(here,file)));}catch{res.writeHead(500);res.end();}});
await new Promise(r=>server.listen(0,'127.0.0.1',r));
const port=server.address().port;
const profile=await mkdtemp(join(tmpdir(),'mnet-prototype-'));
const env=Object.fromEntries(Object.entries(process.env).filter(([k])=>k!=='LD_PRELOAD'&&!k.startsWith('FAKETIME')));
const chrome=spawn(process.env.CHROME_BIN||'google-chrome',['--headless=new','--no-sandbox','--disable-gpu','--disable-dev-shm-usage','--disable-background-networking','--no-first-run','--remote-debugging-pipe',`--user-data-dir=${profile}`,'about:blank'],{stdio:['ignore','ignore','pipe','pipe','pipe'],env,detached:true});
let next=0,buf='',session,errors=[],transportFailure,responseSeen=false;const pending=new Map();
const startup=chromeStartupDiagnostics();
const pipeDiagnostics=chromePipeDiagnostics();
chrome.once('spawn',()=>pipeDiagnostics.spawned());
chrome.stdio[3].once('end',()=>pipeDiagnostics.sendEnded());
chrome.stdio[3].once('close',()=>pipeDiagnostics.sendClosed());
chrome.stdio[4].once('end',()=>pipeDiagnostics.receiveEnded());
chrome.stdio[4].once('close',()=>pipeDiagnostics.receiveClosed());
function startupContext(){
 let browserVersion='unavailable',childState='unavailable';
 try{browserVersion=chromeVersionCategory(execFileSync(process.env.CHROME_BIN||'google-chrome',['--version'],{env,timeout:2000,maxBuffer:4096,stdio:['ignore','pipe','ignore']}));}catch{}
 try{childState=chromeProcessState(readFileSync(`/proc/${chrome.pid}/stat`,'utf8'));}catch{}
 const nodeVersion=/^v[0-9]+\.[0-9]+\.[0-9]+$/.test(process.version)?process.version:'unavailable';
 const platform=['linux','darwin','win32'].includes(process.platform)?process.platform:'other';
 const architecture=['x64','arm64'].includes(process.arch)?process.arch:'other';
 let waits=chromeWaitSnapshot(chrome.pid,(path,limit)=>{const fd=openSync(path,'r');try{const b=Buffer.alloc(limit+1);return b.subarray(0,readSync(fd,b,0,limit+1,null)).toString('utf8');}finally{closeSync(fd);}});
 const pressure=chromePressureSnapshot((path,limit)=>{const fd=openSync(path,'r');try{const b=Buffer.alloc(limit+1);return b.subarray(0,readSync(fd,b,0,limit+1,null)).toString('utf8');}finally{closeSync(fd);}});
 return `browserVersion=${browserVersion} nodeVersion=${nodeVersion} platform=${platform} architecture=${architecture} childState=${childState} ${pipeDiagnostics.summary()} ${waits} ${pressure}`;
}
// Drain Chrome diagnostics so a full stderr pipe cannot freeze the process.
// Never dump environment/browser output into public logs on transport failure.
chrome.stderr.on('data',chunk=>startup.feed(chunk));
function failTransport(error){transportFailure ||= error;for(const p of pending.values()){clearTimeout(p.timer);p.reject(transportFailure);}pending.clear();}
chrome.on('error',()=>failTransport(Error('Chrome could not start')));
chrome.on('exit',()=>failTransport(Error('Chrome exited during verification')));
for(const pipe of [chrome.stdio[3],chrome.stdio[4]])pipe.on('error',()=>failTransport(Error('Chrome debugging transport failed')));
const exited=new Promise(r=>chrome.once('close',r));
chrome.stdio[4].setEncoding('utf8');chrome.stdio[4].on('data',s=>{pipeDiagnostics.received(s);responseSeen=true;buf+=s;let i;while((i=buf.indexOf('\0'))>=0){const m=JSON.parse(buf.slice(0,i));buf=buf.slice(i+1);if(m.id){const p=pending.get(m.id);if(p){pending.delete(m.id);clearTimeout(p.timer);m.error?p.reject(Error(JSON.stringify(m.error))):p.resolve(m.result);}}else if(m.method==='Runtime.exceptionThrown'){errors.push(m.params.exceptionDetails.text);}}});
function send(method,params={},sid=session){const id=++next;return new Promise((resolve,reject)=>{if(transportFailure){reject(transportFailure);return;}const timer=setTimeout(()=>{pending.delete(id);reject(Error('CDP timeout: '+method+' responseSeen='+responseSeen+' childExited='+(chrome.exitCode!==null||chrome.signalCode!==null)+' '+startup.summary()+' '+startupContext()));},15000);pending.set(id,{resolve,reject,timer});pipeDiagnostics.writing();chrome.stdio[3].write(JSON.stringify({id,method,params,...(sid?{sessionId:sid}:{})})+'\0',error=>pipeDiagnostics.wrote(error));});}
const evaluate=async expression=>{const r=await send('Runtime.evaluate',{expression,returnByValue:true,awaitPromise:true});if(r.exceptionDetails)throw Error(r.exceptionDetails.text);return r.result.value;};
const click=async a=>assert.equal(await evaluate(`(()=>{const b=document.querySelector('[data-action="${a}"]');if(!b)return false;b.scrollIntoView({block:'center'});b.click();return true;})()`),true,'missing action '+a);
const setup=['SIGN_IN','RETURN','CHOOSE','ADD','ALLOW','CHECK','VERIFY','DONE'];
const request=[...setup,'DETAIL','CONNECT','REQUEST','HOST_REPLY'];
// An already enrolled phone starts disconnected and has to pass the checks again.
const reconnect=['RECONNECT','CHECK','VERIFY'];
const cases=[
 ['welcome','Owner setup',[],'Your devices. One workspace.'],['signin','Owner setup',['SIGN_IN'],'Continue in your browser'],['workspace','Owner setup',['SIGN_IN','RETURN'],'Where do these devices belong?'],['empty','Owner setup',['SIGN_IN','RETURN','CHOOSE'],'Devices'],['permission','Owner setup',[...setup.slice(0,4)],'Allow a private connection'],['denied','Permission declined',[...setup.slice(0,5)],'Allow a private connection'],['connecting','Owner setup',setup.slice(0,5),'Connecting this device'],['checks','Owner setup',setup.slice(0,6),'Prove the connection'],['ready','Owner setup',setup.slice(0,7),'This device is ready'],['devices','Owner setup',setup,'Devices'],['another','Owner setup',[...setup,'ADD'],'Add another device'],['details','Owner setup',[...setup,'DETAIL'],'Sample laptop'],['request','Owner setup',[...setup,'DETAIL','CONNECT'],'Ask to view Sample laptop'],['waiting','Owner setup',[...setup,'DETAIL','CONNECT','REQUEST'],'Waiting for the host'],['host','Owner setup',request,'Allow this view request?'],['active','Owner setup',[...request,'VIEW'],'Viewing Sample laptop'],['control-consent','Owner setup',[...request,'VIEW','CONTROL_REQUEST'],'Allow input control?'],['control','Owner setup',[...request,'VIEW','CONTROL_REQUEST','HOST_ALLOW'],'Viewing Sample laptop'],['reconnecting','Owner setup',[...request,'VIEW','NETWORK_LOST'],'Reconnecting safely'],['offline','Peer offline',[...reconnect,'DETAIL','CONNECT'],'Sample laptop is offline'],['phone-disconnected','Existing devices',[],'Devices'],['phone-reconnecting','Existing devices',['RECONNECT'],'Connecting this device'],['phone-rechecking','Existing devices',['RECONNECT','CHECK'],'Prove the connection'],['phone-reconnected','Existing devices',reconnect,'Devices'],['details-disconnected','Existing devices',['DETAIL'],'Sample laptop'],['settings-disconnected','Existing devices',['SETTINGS'],'Connection and account'],['settings-unenrolled','Owner setup',['SIGN_IN','RETURN','CHOOSE','SETTINGS'],'Connection and account'],['declined','Session declined',request,'The host declined'],['ended','Owner setup',[...request,'VIEW','END'],'Remote access has ended'],['remove','Owner setup',[...setup,'DETAIL','REMOVE'],'Remove Sample laptop?'],['removed','Owner setup',[...setup,'DETAIL','REMOVE','CONFIRM_REMOVE'],'Devices'],['settings','Owner setup',[...setup,'SETTINGS'],'Connection and account'],['blocked','Not eligible',['SIGN_IN','RETURN'],'Remote access is blocked'],['revoked','Owner setup',[...request,'VIEW','MEMBERSHIP_REMOVED'],'Remote access is blocked'],['failed','Connection failed',setup.slice(0,7),'Not connected']
];
let checked=0,phoneChecks=0;
try{
 let target;for(let n=0;n<30;n++){const {targetInfos}=await send('Target.getTargets',{},undefined);target=targetInfos.find(t=>t.type==='page');if(target)break;await new Promise(r=>setTimeout(r,100));}assert.ok(target,'no Chrome tab');
 session=(await send('Target.attachToTarget',{targetId:target.targetId,flatten:true},undefined)).sessionId;
 await send('Page.enable');await send('Runtime.enable');
 for(const width of [320,390,1280]){
  await send('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
  await send('Page.navigate',{url:`http://127.0.0.1:${port}/`});
  for(let n=0;n<50;n++){if(await evaluate('!!document.querySelector("h1")'))break;await new Promise(r=>setTimeout(r,30));}
  for(const [name,scenario,actions,title] of cases){
   await evaluate(`(()=>{const s=document.querySelector('#scenario');s.value=${JSON.stringify(scenario)};s.dispatchEvent(new Event('change'));})()`);
   for(const a of actions)await click(a);
   assert.equal(await evaluate('document.querySelector("h1").textContent'),title,`${width}: ${name}`);
   assert.equal(await evaluate('document.documentElement.scrollWidth <= innerWidth'),true,`${width}: ${name}: horizontal overflow`);
   assert.equal(await evaluate('Array.from(document.querySelectorAll("button")).every(b=>b.getBoundingClientRect().height >=44)'),true,`${width}: ${name}: short touch target`);
   assert.equal(await evaluate('document.querySelector("#scenario").getBoundingClientRect().right + 8 <= document.querySelector("#reset").getBoundingClientRect().left'),true,`${width}: overlapping review controls`);
   assert.equal(await evaluate('document.activeElement.tagName'), 'H1',`${name}: focus not moved to heading`);
   assert.equal(await evaluate('(()=>{const r=document.querySelector("h1").getBoundingClientRect();return r.top>=0 && r.bottom<=innerHeight})()'),true,`${width}: ${name}: focused heading outside viewport`);
   if(process.env.SCREENSHOT_DIR && width===320 && ['denied','ended'].includes(name)){
    await mkdir(process.env.SCREENSHOT_DIR,{recursive:true});
    const {data}=await send('Page.captureScreenshot',{format:'png',captureBeyondViewport:false});
    await writeFile(join(process.env.SCREENSHOT_DIR,`${name}-320-viewport.png`),Buffer.from(data,'base64'));
   }
   if(process.env.SCREENSHOT_DIR){await mkdir(process.env.SCREENSHOT_DIR,{recursive:true});const {cssContentSize:size}=await send('Page.getLayoutMetrics');const {data}=await send('Page.captureScreenshot',{format:'png',captureBeyondViewport:true,clip:{x:0,y:0,width,height:size.height,scale:1}});await writeFile(join(process.env.SCREENSHOT_DIR,`${name}-${width}.png`),Buffer.from(data,'base64'));}
   checked++;
  }
 }
 // Each review scenario must show what its name says.
 await evaluate(`(()=>{const s=document.querySelector('#scenario');s.value='Membership removed';s.dispatchEvent(new Event('change'));})()`);
 assert.equal(await evaluate('document.querySelector("h1").textContent==="Remote access is blocked" && document.querySelector(".notice")?.textContent.startsWith("Workspace access was removed") && document.activeElement.tagName==="H1"'),true,'Membership removed scenario does not show removed membership');
 assert.equal(await evaluate('document.documentElement.scrollWidth <= innerWidth && Array.from(document.querySelectorAll("button")).every(b=>b.getBoundingClientRect().height >=44)'),true,'Membership removed scenario layout');
 for(const a of ['SIGN_OUT','SIGN_IN','RETURN'])await click(a);
 assert.equal(await evaluate('document.querySelector("h1").textContent'),'Remote access is blocked','signing in again restored removed membership');
 // A notice belongs to the action that produced it, not to later screens.
 await evaluate(`(()=>{const s=document.querySelector('#scenario');s.value='Existing devices';s.dispatchEvent(new Event('change'));})()`);
 for(const a of [...reconnect,'SETTINGS','DISCONNECT'])await click(a);
 assert.equal(await evaluate('document.querySelector(".notice")?.textContent.startsWith("Disconnected in the simulation")'),true,'disconnect outcome not reported');
 for(const a of ['BACK',...reconnect,'DETAIL','CONNECT','REQUEST','HOST_REPLY','VIEW'])await click(a);
 assert.equal(await evaluate('document.querySelector("h1").textContent==="Viewing Sample laptop" && !document.querySelector(".notice")'),true,'stale disconnect notice contradicts the active view');
 // What this phone can do has to match what the screen says about it, and the
 // reason a control is unavailable has to be readable without a pointer.
 const choose=scenario=>evaluate(`(()=>{const s=document.querySelector('#scenario');s.value=${JSON.stringify(scenario)};s.dispatchEvent(new Event('change'));})()`);
 const visible=selector=>evaluate(`(()=>{const e=document.querySelector(${JSON.stringify(selector)});if(!e)return false;const r=e.getBoundingClientRect(),c=getComputedStyle(e);return r.width>0&&r.height>0&&c.visibility==='visible'&&c.display!=='none'&&r.left>=0&&r.right<=innerWidth+0.5&&e.textContent.trim().length>0;})()`);
 const fits=()=>evaluate('document.documentElement.scrollWidth <= innerWidth && Array.from(document.querySelectorAll("button")).every(b=>b.getBoundingClientRect().height >=44)');
 const described=selector=>evaluate(`(()=>{const b=document.querySelector(${JSON.stringify(selector)});const id=b?.getAttribute('aria-describedby');return id?document.getElementById(id)?.textContent.trim()||'':'';})()`);
 const navReason=()=>evaluate(`(()=>{const e=document.querySelector('#navReason');return !e||e.hidden?'':e.textContent.trim();})()`);
 for(const [width,height,mobile,label] of [[360,800,true,'360x800 touch'],[412,915,true,'412x915 touch'],[320,900,false,'320'],[1280,900,false,'1280']]){
  await send('Emulation.setDeviceMetricsOverride',{width,height,deviceScaleFactor:mobile?3:1,mobile});
  await send('Emulation.setTouchEmulationEnabled',{enabled:mobile,maxTouchPoints:mobile?5:1});
  // A phone shown as Disconnected cannot ask for a session, and says why.
  await choose('Existing devices');
  assert.equal(await evaluate('document.querySelector(".panel .status")?.textContent'),'Disconnected',`${label}: enrolled phone does not start disconnected`);
  assert.equal(await evaluate('document.querySelector("[data-action=RECONNECT]")?.disabled===false'),true,`${label}: a disconnected phone has no Connect action`);
  assert.equal(await visible('[data-action=RECONNECT]'),true,`${label}: Connect action is not visible`);
  assert.equal(await fits(),true,`${label}: disconnected devices layout`);
  await click('DETAIL');
  assert.equal(await evaluate('document.querySelector("[data-action=CONNECT]")?.disabled'),true,`${label}: a disconnected phone can still request a view session`);
  assert.match(await described('[data-action=CONNECT]'),/This phone is disconnected\./,`${label}: no reason is tied to the unavailable request`);
  assert.equal(await visible('#connectReason'),true,`${label}: the reason for the unavailable request is not visible text`);
  assert.equal(await evaluate('document.querySelector("[data-action=CONNECT]").hasAttribute("title")'),false,`${label}: reason hidden in a hover title`);
  assert.equal(await fits(),true,`${label}: disconnected device details layout`);
  await evaluate('document.querySelector("[data-action=CONNECT]").click()');
  assert.equal(await evaluate('document.querySelector("h1").textContent'),'Sample laptop',`${label}: a disconnected phone reached the request screen`);
  await click('BACK');await click('RECONNECT');
  assert.equal(await evaluate('document.querySelector(".eyebrow").textContent.includes("Step 3 of 3")'),false,`${label}: reconnecting is presented as first-time setup`);
  assert.equal(await fits(),true,`${label}: reconnecting layout`);
  await click('CHECK');
  assert.equal(await evaluate('document.querySelector(".checks").textContent.includes("Not yet checked")'),true,`${label}: reconnect skips the peer traffic check`);
  await click('VERIFY');
  assert.equal(await evaluate('document.querySelector("h1").textContent==="Devices" && document.querySelector(".panel .status").textContent==="Connection checks passed" && /checks passed in the simulation/i.test(document.querySelector(".notice")?.textContent||"") && !document.querySelector("[data-action=RECONNECT]")'),true,`${label}: reconnect outcome is not reported on Devices`);
  assert.equal(await fits(),true,`${label}: reconnected devices layout`);
  await click('DETAIL');
  assert.equal(await evaluate('document.querySelector("[data-action=CONNECT]").disabled===false && !document.querySelector("#connectReason")'),true,`${label}: a connected phone cannot request a session`);
  await click('CONNECT');
  assert.equal(await evaluate('document.querySelector("h1").textContent'),'Ask to view Sample laptop',`${label}: connected phone did not reach the request`);
  // Disconnect only claims what happened to this phone.
  await choose('Owner setup');
  for(const a of ['SIGN_IN','RETURN','CHOOSE','SETTINGS'])await click(a);
  assert.equal(await evaluate('document.querySelector("[data-action=DISCONNECT]")?.disabled'),true,`${label}: a phone that was never enrolled is offered Disconnect`);
  assert.match(await described('[data-action=DISCONNECT]'),/not enrolled/i,`${label}: no reason for the unavailable Disconnect`);
  assert.equal(await visible('#disconnectReason'),true,`${label}: the Disconnect reason is not visible text`);
  assert.equal(await evaluate('/ownership is kept/i.test(document.querySelector("#app").textContent)'),false,`${label}: ownership claimed for a phone that was never enrolled`);
  assert.equal(await fits(),true,`${label}: never-enrolled settings layout`);
  await choose('Existing devices');await click('SETTINGS');
  assert.equal(await evaluate('document.querySelector("[data-action=DISCONNECT]")?.disabled'),true,`${label}: an already disconnected phone is offered Disconnect`);
  assert.match(await described('[data-action=DISCONNECT]'),/already disconnected/i,`${label}: no reason for the unavailable Disconnect`);
  assert.equal(await fits(),true,`${label}: disconnected settings layout`);
  await click('BACK');for(const a of reconnect)await click(a);await click('SETTINGS');
  assert.equal(await evaluate('document.querySelector("[data-action=DISCONNECT]").disabled===false && !document.querySelector("#disconnectReason")'),true,`${label}: a connected phone cannot disconnect`);
  await click('DISCONNECT');
  assert.equal(await evaluate('document.querySelector(".notice")?.textContent.startsWith("Disconnected in the simulation. Device ownership is kept") && document.querySelector("[data-action=DISCONNECT]").disabled'),true,`${label}: disconnect outcome`);
  // The sidebar says in visible text why its buttons are unavailable.
  await choose('Owner setup');
  const nav=()=>evaluate(`Array.from(document.querySelectorAll('[data-global]')).map(b=>[b.disabled,b.hasAttribute('title'),b.getAttribute('aria-describedby')||''])`);
  assert.deepEqual(await nav(),[[true,false,'navReason'],[true,false,'navReason']],`${label}: welcome navigation`);
  assert.match(await navReason(),/^Sign in/,`${label}: welcome navigation reason`);
  assert.doesNotMatch(await navReason(),/finish or cancel/i,`${label}: welcome has no step to finish or cancel`);
  assert.equal(await visible('#navReason'),true,`${label}: navigation reason is not visible text`);
  assert.equal(await fits(),true,`${label}: welcome layout with navigation reason`);
  for(const a of ['SIGN_IN','RETURN','CHOOSE'])await click(a);
  assert.deepEqual(await nav(),[[false,false,''],[false,false,'']],`${label}: devices navigation`);
  assert.equal(await navReason(),'',`${label}: a reason is shown for available navigation`);
  await click('ADD');
  assert.match(await navReason(),/^Finish or cancel the current step first/,`${label}: setup navigation reason`);
  assert.equal(await visible('#navReason'),true,`${label}: setup navigation reason is not visible`);
  for(const a of ['ALLOW','CHECK','VERIFY','DONE','DETAIL','CONNECT','REQUEST','HOST_REPLY','VIEW'])await click(a);
  assert.match(await navReason(),/^End the session first/,`${label}: session navigation reason`);
  assert.equal(await fits(),true,`${label}: session layout with navigation reason`);
  await click('MEMBERSHIP_REMOVED');
  assert.match(await navReason(),/blocked/i,`${label}: blocked navigation reason`);
  assert.equal(await visible('#navReason'),true,`${label}: blocked navigation reason is not visible`);
  phoneChecks++;
 }
 await send('Emulation.setTouchEmulationEnabled',{enabled:false});
 await send('Emulation.setDeviceMetricsOverride',{width:320,height:900,deviceScaleFactor:1,mobile:false});
 await evaluate(`(()=>{const s=document.querySelector('#scenario');s.value='Owner setup';s.dispatchEvent(new Event('change'));})()`);
 assert.equal(await evaluate(`getComputedStyle(document.body).backgroundColor==='rgb(245, 245, 247)' && getComputedStyle(document.querySelector('.primary')).backgroundColor==='rgb(0, 102, 204)' && getComputedStyle(document.querySelector('.secondary')||document.querySelector('nav button')).backgroundColor==='rgb(232, 232, 237)'`),true,'source brand palette missing');
 await send('Emulation.setEmulatedMedia',{features:[{name:'prefers-color-scheme',value:'dark'}]});
 assert.equal(await evaluate(`getComputedStyle(document.documentElement).colorScheme==='light' && getComputedStyle(document.body).backgroundColor==='rgb(245, 245, 247)'`),true,'unsupported dark preference recolored light prototype');
 await send('Emulation.setEmulatedMedia',{features:[{name:'forced-colors',value:'active'}]});
 assert.equal(await evaluate(`matchMedia('(forced-colors:active)').matches && getComputedStyle(document.querySelector('.primary')).borderTopStyle==='solid' && parseFloat(getComputedStyle(document.querySelector('.primary')).borderTopWidth)>=1`),true,'forced-colors action boundary absent');
 await send('Emulation.setEmulatedMedia',{features:[]});
 assert.deepEqual(errors,[],'browser exceptions');console.log('Chrome startup diagnostics: '+startupContext());console.log(`PASS: ${checked} screen/width checks, ${phoneChecks} connection and navigation-reason passes (emulated 360x800 and 412x915 touch, 320 and 1280), no horizontal overflow, minimum44px buttons, heading focus/visibility after scrolled actions and no browser exceptions.`);
}finally{try{process.kill(-chrome.pid,'SIGKILL');}catch{}server.close();await exited;await rm(profile,{recursive:true,force:true,maxRetries:5,retryDelay:100});}
