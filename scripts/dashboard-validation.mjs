// Isolated real-Chrome operator dashboard regression. No user profiles or live
// control service. Node 22+ and Chrome are required. Screenshots stay local.
import {spawn, spawnSync} from 'node:child_process';
import {stopChild} from './fixture-process.mjs';
import {mkdtempSync, writeFileSync, rmSync, existsSync, mkdirSync, rmdirSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {createServer} from 'node:net';
import {setTimeout as delay} from 'node:timers/promises';
const dir=mkdtempSync(join(tmpdir(),'mnet-dashboard-'));
let control,second,third,chrome,ws;let sequence=0;const pending=new Map(),requests=[],sent=new Map();
async function port(){const s=createServer();await new Promise(r=>s.listen(0,'127.0.0.1',r));const p=s.address().port;await new Promise(r=>s.close(r));return p;}
async function until(fn,description,budget=15000){const end=Date.now()+budget;let last;while(Date.now()<end){try{const value=await fn();if(value)return value;}catch(e){last=e;}await delay(50);}throw new Error('Timed out: '+description+(last?' '+last.message:''));}
async function cdp(method,params={}){const id=++sequence;const p=new Promise((resolve,reject)=>pending.set(id,{resolve,reject}));ws.send(JSON.stringify({id,method,params}));return p;}
async function js(expression){const r=await cdp('Runtime.evaluate',{expression,awaitPromise:true,returnByValue:true});if(r.exceptionDetails)throw new Error(JSON.stringify(r.exceptionDetails));return r.result.value;}
async function shot(name,viewport=false){if(!process.env.MNET_DASHBOARD_SHOTS)return;const r=await cdp('Page.captureScreenshot',{format:'png',captureBeyondViewport:!viewport});writeFileSync(join(process.env.MNET_DASHBOARD_SHOTS,name+'.png'),Buffer.from(r.data,'base64'));}
try{
 const binary=join(dir,'mnet-control');
 const build=spawnSync('go',['build','-o',binary,'./cmd/mnet-control'],{stdio:'inherit'});if(build.status!==0)throw new Error('control build failed');
 const controlPort=await port(),debugPort=await port();const base='http://127.0.0.1:'+controlPort;
 control=spawn(binary,['-listen','127.0.0.1:'+controlPort,'-base-url',base,'-data',join(dir,'state.json'),'-default-network','fixture','-admin-password','local-browser-fixture'],{stdio:'ignore'});
 await until(async()=> (await fetch(base+'/healthz')).ok,'local control ready');
 const executable=process.env.CHROME_BIN||['/usr/bin/google-chrome','/usr/bin/chromium','/usr/bin/chromium-browser'].find(existsSync);if(!executable)throw new Error('Chrome missing');
 chrome=spawn(executable,['--headless','--no-sandbox','--disable-gpu','--disable-dev-shm-usage','--remote-debugging-port='+debugPort,'--user-data-dir='+join(dir,'chrome'),'--window-size=1280,1000','about:blank'],{stdio:['ignore','ignore','pipe']});
 let chromeErrors='';chrome.stderr.on('data',chunk=>{chromeErrors=(chromeErrors+chunk.toString()).slice(-4096);});
 let target;
 try{target=await until(async()=>{if(chrome.exitCode!==null)throw new Error('Chrome exited '+chrome.exitCode);const tabs=await(await fetch('http://127.0.0.1:'+debugPort+'/json')).json();return tabs.find(t=>t.type==='page');},'Chrome target',30000);}
 catch(error){throw new Error(error.message+'; Chrome startup diagnostics: '+chromeErrors);}
 ws=new WebSocket(target.webSocketDebuggerUrl);await new Promise((r,j)=>{ws.onopen=r;ws.onerror=j;});ws.onmessage=e=>{const m=JSON.parse(e.data);if(m.id&&pending.has(m.id)){const p=pending.get(m.id);pending.delete(m.id);m.error?p.reject(new Error(m.error.message)):p.resolve(m.result);}else if(m.method==='Network.requestWillBeSent')requests.push({...m.params.request,requestId:m.params.requestId});else if(m.method==='Network.requestWillBeSentExtraInfo')sent.set(m.params.requestId,m.params.headers);};
 await cdp('Page.enable');await cdp('Runtime.enable');await cdp('Network.enable');
 await cdp('Browser.grantPermissions',{origin:base,permissions:['clipboardReadWrite','clipboardSanitizedWrite']});
 await cdp('Emulation.setFocusEmulationEnabled',{enabled:true});
 // A click Chrome treats as the person's own: real pointer input at the control.
 // A resized viewport is laid out a moment after Chrome is told about it, so
 // the point is taken only once the control has held still for two frames
 // and is the topmost thing there.
 const realClick=async selector=>{const p=await until(()=>js(`(async()=>{const e=document.querySelector(${JSON.stringify(selector)});e.scrollIntoView({block:'center'});const at=()=>{const r=e.getBoundingClientRect();return [r.left+r.width/2,r.top+r.height/2,innerWidth,innerHeight];};const frame=()=>new Promise(r=>requestAnimationFrame(()=>r()));await frame();const a=at();await frame();await frame();const b=at();return a.join()===b.join() && document.elementFromPoint(b[0],b[1])===e?{x:b[0],y:b[1]}:null;})()`),'a steady place to click '+selector);for(const type of ['mousePressed','mouseReleased'])await cdp('Input.dispatchMouseEvent',{type,x:p.x,y:p.y,button:'left',clickCount:1});};
 const desktop=async()=>{await cdp('Emulation.clearDeviceMetricsOverride');await until(()=>js(`innerWidth>600`),'desktop viewport restored');};
 // An invite link read the way internal/invite reads it: this server, one network, one key.
 const inviteParts=link=>{const u=new URL(link),v=new URLSearchParams(u.hash.slice(1));if(u.pathname!=='/invite' || u.search || v.getAll('n').length!==1 || v.getAll('k').length!==1 || !/^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$/.test(v.get('n')) || !/^mnet_[A-Za-z0-9_-]{16,128}$/.test(v.get('k')) || link.length>512)throw new Error('not an invite link: '+link.replace(/k=.*/,'k=...'));return {server:u.origin,network:v.get('n'),key:v.get('k')};};
 // The modules the page drew, read back from the SVG, with the light border removed.
 const drawnQR=()=>js(`(()=>{const svg=document.querySelector('#inviteQR svg');if(!svg)return null;const box=svg.getAttribute('viewBox').split(' ').map(Number),path=svg.querySelector('path'),bg=svg.querySelector('rect');const size=box[2]-8,cells=Array.from({length:size},()=>Array(size).fill('0'));for(const m of path.getAttribute('d').matchAll(/M(\\d+) (\\d+)h1v1h-1z/g))cells[m[2]-4][m[1]-4]='1';return {ns:svg.namespaceURI,square:box[0]===0&&box[1]===0&&box[2]===box[3],role:svg.getAttribute('role'),label:svg.getAttribute('aria-label'),rows:cells.map(r=>r.join('')),fill:getComputedStyle(path).fill,back:getComputedStyle(bg).fill,width:Math.round(svg.getBoundingClientRect().width),height:Math.round(svg.getBoundingClientRect().height),left:Math.round(svg.getBoundingClientRect().left),right:Math.round(svg.getBoundingClientRect().right)};})()`);
 const finders=rows=>{const n=rows.length,at=(l,t)=>{for(let y=0;y<7;y++)for(let x=0;x<7;x++){const ring=Math.max(Math.abs(x-3),Math.abs(y-3));if((rows[t+y][l+x]==='1')!==(ring===3||ring<=1))return false;}return true;};return n>=21 && (n-21)%4===0 && rows.every(r=>r.length===n) && at(0,0) && at(n-7,0) && at(0,n-7) && !at(n-7,n-7);};
 const initialFault=await cdp('Page.addScriptToEvaluateOnNewDocument',{source:`window.initialStateFetch=fetch;window.fetch=(input,options)=>input==='/admin/api/state'?Promise.resolve(new Response('{}',{status:503})):initialStateFetch(input,options);`});
 await cdp('Page.navigate',{url:base+'/admin'});
 await until(()=>js(`document.querySelector('#stateReadMsg')?.textContent.includes('does not confirm sign-out')`),'first-read service recovery');
 if(!await js(`state===null && !stateFresh && document.querySelector('#dashboardControls').disabled && !document.querySelector('#refresh').classList.contains('hidden') && !document.querySelector('#logout').classList.contains('hidden')`))throw new Error('first-read failure stranded session with no retry/logout');
 await cdp('Emulation.setDeviceMetricsOverride',{width:390,height:844,deviceScaleFactor:1,mobile:true});
 await shot('operator-initial-read-recovery',true);
 await cdp('Emulation.clearDeviceMetricsOverride');
 await cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:initialFault.identifier});
 await js(`window.fetch=initialStateFetch;document.querySelector('#stateReadRetry').click()`);

 await until(()=>js(`document.querySelector('#login') && getComputedStyle(document.querySelector('#login')).display!=='none'`),'initial login visible');await shot('dashboard-login');
 if(!await js(`document.activeElement.id==='pw'`))throw new Error('initial login lost keyboard focus');
 await js(`document.querySelector('#loginBtn').click()`);
 if(!await js(`document.activeElement.id==='pw' && document.querySelector('#pw').getAttribute('aria-invalid')==='true' && document.querySelector('#loginMsg').textContent.includes('Enter')`))throw new Error('empty login lost field recovery');
 await js(`document.querySelector('#pw').value='incorrect-fixture';document.querySelector('#loginBtn').click()`);
 await until(()=>js(`!document.querySelector('#loginBtn').disabled && document.querySelector('#loginMsg').textContent.includes('not accepted')`),'bad password recovery');
 if(!await js(`document.activeElement.id==='pw' && !document.querySelector('#pw').value`))throw new Error('bad password was retained or lost focus');
 await cdp('Emulation.setDeviceMetricsOverride',{width:320,height:720,deviceScaleFactor:1,mobile:true});
 await js(`document.documentElement.style.fontSize='200%'`);
 if(!await js(`document.documentElement.scrollWidth<=320`))throw new Error('rejected login overflows enlarged text');
 await js(`document.querySelector('#pw').scrollIntoView({block:'center'})`);
 await cdp('Input.dispatchKeyEvent',{type:'keyDown',key:'Tab',code:'Tab',windowsVirtualKeyCode:9});
 await cdp('Input.dispatchKeyEvent',{type:'keyUp',key:'Tab',code:'Tab',windowsVirtualKeyCode:9});
 if(!await js(`document.activeElement.id==='loginBtn'`))throw new Error('keyboard retry button unreachable');
 await shot('dashboard-login-rejected-320',true);
 await cdp('Emulation.clearDeviceMetricsOverride');
 await js(`document.documentElement.style.fontSize='100%'`);
 await shot('dashboard-login-rejected');
 await js(`window.loginFetch=window.fetch;window.loginCalls=0;window.fetch=(input,options)=>input==='/admin/api/login'?(window.loginCalls++,new Promise(resolve=>window.releaseLogin=()=>resolve(new Response('{}',{status:503})))):loginFetch(input,options);document.querySelector('#pw').value='local-browser-fixture';document.querySelector('#loginBtn').click();document.querySelector('#pw').dispatchEvent(new KeyboardEvent('keydown',{key:'Enter'}));`);
 if(!await js(`loginCalls===1 && document.querySelector('#loginBtn').disabled`))throw new Error('login submitted twice while pending');
 await js(`releaseLogin()`);
 await until(()=>js(`!document.querySelector('#loginBtn').disabled && document.querySelector('#loginMsg').textContent.includes('connection')`),'network failure recovery');
 if(!await js(`document.activeElement.id==='pw' && document.querySelector('#pw').getAttribute('aria-invalid')!=='true'`))throw new Error('network failure mislabelled as rejected password');
 // The login limiter answers 429. That is not a connection fault and must say to wait.
 await js(`window.fetch=(input,options)=>input==='/admin/api/login'?Promise.resolve(new Response(JSON.stringify({error:'rate limited; retry later'}),{status:429,headers:{'Retry-After':'60'}})):loginFetch(input,options);document.querySelector('#loginBtn').click()`);
 await until(()=>js(`!document.querySelector('#loginBtn').disabled && document.querySelector('#loginMsg').textContent && !document.querySelector('#loginMsg').textContent.startsWith('Signing in')`),'rate-limited login settled');
 if(!await js(`(()=>{const text=document.querySelector('#loginMsg').textContent;return /too many/i.test(text) && /wait/i.test(text) && !/connection|not accepted/i.test(text) && document.activeElement.id==='pw' && document.querySelector('#pw').value==='local-browser-fixture' && document.querySelector('#pw').getAttribute('aria-invalid')!=='true';})()`))throw new Error('rate-limited login mislabelled: '+await js(`document.querySelector('#loginMsg').textContent`));
 await js(`window.fetch=loginFetch;document.querySelector('#pw').dispatchEvent(new Event('input'));document.querySelector('#loginBtn').click()`);
 await until(()=>js(`getComputedStyle(document.querySelector('#app')).display!=='none' && getComputedStyle(document.querySelector('#login')).display==='none'`),'signed-in app only');
 if(!await js(`document.activeElement.id==='overviewHeading'`))throw new Error('signed-in focus remained in hidden login');
 await until(()=>js(`document.querySelector('#nets tbody').textContent.includes('fixture')`),'real network rendered');if(!await js(`document.querySelector('#app').textContent.includes('Exit-node selection and internet routing are unsupported') && !document.querySelector('#app').textContent.includes('0.0.0.0/0 for exit-node internet access')`))throw new Error('ACL help implies unsupported exit routing');await shot('dashboard-signed-in');

 // What an owner sees first: Add a device and Devices, in plain words, with
 // one primary button. Networks, auth keys, account access and the access
 // rules are all still there, folded into Advanced settings.
 const jargon=/\b(nodes?|auth keys?|ACL|relay|endpoints?|pubkey|IP|control service|mesh|membership|issuer|JSON)\b/i;
 const moved=['networkSection','keySection','membershipSection','policySection'];
 const plainView=()=>js(`(()=>{const shown=e=>!!e && e.checkVisibility() && e.getBoundingClientRect().height>0;const adv=document.querySelector('#advancedSettings');return {tag:adv?.tagName,open:adv?.open,summary:adv?.querySelector(':scope>summary')?.textContent,summaryHeight:Math.round(adv?.querySelector(':scope>summary')?.getBoundingClientRect().height||0),inside:${JSON.stringify(moved)}.every(id=>adv?.contains(document.getElementById(id))),sections:Array.from(document.querySelectorAll('#dashboardControls section')).filter(shown).map(e=>e.id),primary:Array.from(document.querySelectorAll('#app button')).filter(b=>shown(b) && getComputedStyle(b).backgroundColor==='rgb(0, 102, 204)').map(b=>b.textContent),chips:Array.from(document.querySelectorAll('.admin-nav a')).filter(shown).map(a=>a.textContent+' '+a.getAttribute('href')),nested:document.querySelectorAll('section section').length,flat:adv?getComputedStyle(adv).backgroundColor+' '+getComputedStyle(adv).borderTopWidth:'',text:document.querySelector('#app').innerText};})()`);
 const plainStart=await plainView();
 if(!(plainStart.tag==='DETAILS' && plainStart.open===false && plainStart.summary==='Advanced settings' && plainStart.summaryHeight>=44 && plainStart.inside && plainStart.sections.join()==='addDeviceSection,deviceSection' && plainStart.primary.join()==='Add a device' && plainStart.chips.join()==='Add a device #addDeviceSection,Devices #deviceSection,Advanced settings #advancedSettings' && plainStart.nested===0 && plainStart.flat==='rgba(0, 0, 0, 0) 0px' && !jargon.test(plainStart.text)))throw new Error('default view is not the plain two-card dashboard: '+JSON.stringify(plainStart));
 for(const [width,height] of [[320,720],[360,800],[412,915]]){
  await cdp('Emulation.setDeviceMetricsOverride',{width,height,deviceScaleFactor:1,mobile:true});
  await js(`window.scrollTo(0,0)`);
  const fit=await js(`({page:document.documentElement.scrollWidth,targets:Array.from(document.querySelectorAll('.admin-nav a,#advancedSettings>summary,#addDeviceBtn')).map(e=>{const r=e.getBoundingClientRect();return {text:e.textContent,left:Math.round(r.left),right:Math.round(r.right),height:Math.round(r.height)};})})`);
  if(!(fit.page<=width && fit.targets.length===5 && fit.targets.every(t=>t.left>=0 && t.right<=width && t.height>=44)))throw new Error('plain dashboard does not fit '+width+'px: '+JSON.stringify(fit));
  await shot('dashboard-simple-default-'+width);
 }
 await desktop();
 await cdp('Emulation.setEmulatedMedia',{features:[{name:'forced-colors',value:'active'}]});
 if(!await js(`getComputedStyle(document.querySelector('#advancedSettings>summary')).borderTopStyle==='solid'`))throw new Error('Advanced settings loses its outline in forced colors');
 await cdp('Emulation.setEmulatedMedia',{features:[]});
 // The chip opens the folded part and puts the keyboard on it; the summary
 // itself folds it again, by pointer or by keyboard.
 await realClick('.admin-nav a[href="#advancedSettings"]');
 await until(()=>js(`document.querySelector('#advancedSettings').open`),'Advanced settings opened from its chip');
 const unfolded=await plainView();
 if(!(unfolded.sections.join()==='addDeviceSection,deviceSection,'+moved.join() && unfolded.nested===0 && await js(`document.activeElement===document.querySelector('#advancedSettings>summary') && document.querySelector('#advancedSettings>summary').getBoundingClientRect().top>=0 && document.querySelector('#advancedSettings>summary').getBoundingClientRect().top<innerHeight`)))throw new Error('Advanced settings chip did not open and focus the folded sections: '+JSON.stringify(unfolded.sections));
 // This server has no sign-in, so the list of who can sign in to a network
 // is not offered and never read. A server with sign-in is driven in
 // scripts/account-validation.mjs.
 const noSignIn=await js(`({state:state.sso_enabled,inside:document.querySelector('#advancedSettings').contains(document.querySelector('#signInSection')),shown:document.querySelector('#signInSection').checkVisibility(),message:document.querySelector('#signInMsg').textContent})`);
 if(!(noSignIn.state===false && noSignIn.inside && !noSignIn.shown && noSignIn.message==='' && !requests.some(r=>r.url.startsWith(base+'/admin/api/networks/sso'))))throw new Error('the sign-in list is offered or read on a server without sign-in: '+JSON.stringify(noSignIn));
 await cdp('Emulation.setDeviceMetricsOverride',{width:360,height:800,deviceScaleFactor:1,mobile:true});
 await js(`document.querySelector('#advancedSettings').scrollIntoView({block:'start'})`);
 if(!await js(`document.documentElement.scrollWidth<=360`))throw new Error('open Advanced settings overflows 360px');
 await shot('dashboard-simple-advanced-open-360',true);
 await desktop();
 for(const key of ['Enter',' ']){
  const was=await js(`document.querySelector('#advancedSettings>summary').focus();document.querySelector('#advancedSettings').open`);
  await cdp('Input.dispatchKeyEvent',{type:'keyDown',key,code:key===' '?'Space':'Enter',windowsVirtualKeyCode:key===' '?32:13,text:key===' '?' ':'\r'});
  await cdp('Input.dispatchKeyEvent',{type:'keyUp',key,code:key===' '?'Space':'Enter',windowsVirtualKeyCode:key===' '?32:13});
  await until(async()=>(await js(`document.querySelector('#advancedSettings').open`))===!was,'Advanced settings toggled from the keyboard');
 }

 // Devices is one card in plain words. With nothing in it, it says what
 // will be here and where to start, without an empty table.
 const noDevices=await js(`(()=>{const shown=e=>!!e && e.getBoundingClientRect().height>0;const empty=document.querySelector('#noDevices');return {card:shown(document.querySelector('#deviceSection')),heading:document.querySelector('#devicesHeading')?.textContent,empty:shown(empty)?empty.textContent:'',weight:empty?getComputedStyle(empty).fontWeight:'',size:empty?getComputedStyle(empty).fontSize:'',table:shown(document.querySelector('#nodes')),waiting:shown(document.querySelector('#approvalSection')),text:document.querySelector('#deviceSection')?.innerText||''};})()`);
 if(!(noDevices.card && noDevices.heading==='Devices' && /No devices/.test(noDevices.empty) && /Add a device/.test(noDevices.empty) && Number(noDevices.weight)<=400 && noDevices.size==='14px' && !noDevices.table && !noDevices.waiting && !jargon.test(noDevices.text)))throw new Error('empty device list is not a plain next step: '+JSON.stringify(noDevices));

 await js(`document.querySelector('#advancedSettings').open=false`);
 // Add a device is the first thing on the page: one button, no questions
 // while there is one network. It answers with a link, the QR code for that
 // link and how long it works. The POST is sent by the real page, so this
 // also proves the server's same-origin rule accepts what Chrome sends.
 const addStart=await js(`(()=>{const visible=e=>!!e && e.getBoundingClientRect().height>0;const b=document.querySelector('#addDeviceBtn');return {first:Array.from(document.querySelectorAll('#dashboardControls section')).find(visible)?.id,heading:document.querySelector('#addDeviceSection h2')?.textContent,label:b?.textContent,height:Math.round(b?.getBoundingClientRect().height||0),primary:b?getComputedStyle(b).backgroundColor:'',picker:visible(document.querySelector('#inviteNetRow')),result:visible(document.querySelector('#inviteResult')),above:Math.round(b?.getBoundingClientRect().bottom||9999)<=innerHeight};})()`);
 if(!(addStart.first==='addDeviceSection' && addStart.heading==='Add a device' && addStart.label==='Add a device' && addStart.height>=44 && addStart.primary==='rgb(0, 102, 204)' && !addStart.picker && !addStart.result && addStart.above))throw new Error('Add a device is not the first, single-button step: '+JSON.stringify(addStart));
 // This server was not told where the app is, so the card offers no app link.
 if(!await js(`state.app_url===undefined && document.querySelector('#appLinkRow').getBoundingClientRect().height===0 && !document.querySelector('#appLink').hasAttribute('href')`))throw new Error('Add a device offers an app address nobody gave the server');
 requests.length=0;
 await realClick('#addDeviceBtn');
 await until(()=>js(`document.querySelector('#inviteResult').getBoundingClientRect().height>0 && !!document.querySelector('#inviteQR svg')`),'invite link and QR code shown');
 const inviteCall=requests.filter(r=>r.url===base+'/admin/api/invites');
 if(inviteCall.length!==1 || inviteCall[0].method!=='POST')throw new Error('Add a device did not send exactly one invite request: '+JSON.stringify(inviteCall.map(r=>r.method)));
 const inviteWire=await until(()=>sent.get(inviteCall[0].requestId),'invite request headers');
 const wire=name=>Object.entries(inviteWire).find(([key])=>key.toLowerCase()===name)?.[1];
 if(wire('origin')!==base || wire('sec-fetch-site')!=='same-origin' || !/^application\/json/.test(wire('content-type')) || wire('referer'))throw new Error('invite request is not the same-origin JSON request the server requires: '+JSON.stringify({origin:wire('origin'),site:wire('sec-fetch-site'),type:wire('content-type'),referer:wire('referer')}));
 const inviteAnswer=JSON.parse((await cdp('Network.getResponseBody',{requestId:inviteCall[0].requestId})).body);
 const made=await js(`({link:document.querySelector('#inviteLink').value,readOnly:document.querySelector('#inviteLink').readOnly,labelled:document.querySelector('label[for=inviteLink]')?.textContent,text:document.querySelector('#inviteResult').innerText,button:document.querySelector('#addDeviceBtn').textContent,status:document.querySelector('#addDeviceMsg').textContent,live:document.querySelector('#addDeviceMsg').getAttribute('aria-live'),disabled:document.querySelector('#addDeviceBtn').disabled})`);
 const madeParts=inviteParts(made.link);
 if(made.link!==inviteAnswer.link || madeParts.server!==base || madeParts.network!=='fixture')throw new Error('shown invite is not for this server and the fixture network');
 if(!made.readOnly || !/invite link/i.test(made.labelled||'') || !made.text.includes('Works once, for 24 hours.') || made.live!=='polite' || !made.status || made.disabled || made.button!=='Add another device')throw new Error('invite result is incomplete: '+JSON.stringify({...made,link:'...'}));
 const lasts=new Date(inviteAnswer.expires_at)-Date.now();
 if(!(lasts>23.9*3600e3 && lasts<=24*3600e3))throw new Error('invite does not last 24 hours: '+lasts);
 const drawn=await drawnQR();
 if(!(drawn && drawn.ns==='http://www.w3.org/2000/svg' && drawn.square && drawn.role==='img' && /QR code/.test(drawn.label) && finders(drawn.rows) && drawn.rows.join()===inviteAnswer.qr.join() && drawn.fill==='rgb(0, 0, 0)' && drawn.back==='rgb(255, 255, 255)' && drawn.width>=200 && drawn.width===drawn.height))throw new Error('QR code is not the server matrix drawn square, dark on light: '+JSON.stringify({...drawn,rows:drawn?.rows.length}));
 if(await js(`!!document.querySelector('#inviteQR').querySelector('img,script,foreignObject,a') || document.querySelector('#inviteQR').children.length!==1`))throw new Error('QR code holds something other than one drawing');
 // The key behind the link is an ordinary one-time key and is listed as an invite.
 await js(`(async()=>{await load();})()`);
 if(!await js(`(()=>{const k=state.auth_keys.filter(k=>k.note==='invite');return k.length===1 && !k[0].reusable && k[0].uses===0 && k[0].key===new URLSearchParams(document.querySelector('#inviteLink').value.split('#')[1]).get('k') && !!document.querySelector('#inviteQR svg');})()`))throw new Error('background refresh cleared the invite, or its key is not a one-time invite key');
 await realClick('#inviteCopy');
 await until(()=>js(`/copied/i.test(document.querySelector('#inviteCopyMsg').textContent)`),'invite link copy confirmed');
 if(await js(`navigator.clipboard.readText()`)!==made.link || !await js(`document.querySelector('#inviteCopyMsg').getAttribute('role')==='status'`))throw new Error('Copy did not put the invite link on the clipboard');
 for(const [width,height,scale] of [[320,720,''],[360,800,''],[412,915,''],[320,720,'200%']]){
  await cdp('Emulation.setDeviceMetricsOverride',{width,height,deviceScaleFactor:1,mobile:true});
  await js(`document.documentElement.style.fontSize=${JSON.stringify(scale)};document.querySelector('#addDeviceSection').scrollIntoView({block:'start'})`);
  const fit=await js(`({page:document.documentElement.scrollWidth,targets:['addDeviceBtn','inviteLink','inviteCopy'].map(id=>{const r=document.getElementById(id).getBoundingClientRect();return {id,left:Math.round(r.left),right:Math.round(r.right),height:Math.round(r.height)};})})`),code=await drawnQR();
  if(!(fit.page<=width && fit.targets.every(t=>t.left>=0 && t.right<=width && t.height>=44) && code.left>=0 && code.right<=width && code.width===code.height && code.width>=200))throw new Error('Add a device does not fit '+width+'px'+(scale?' at '+scale+' text':'')+': '+JSON.stringify({...fit,code:{...code,rows:0}}));
  await shot('add-device-invite-'+width+(scale?'-large':''),true);
  await js(`document.querySelector('#inviteQR').scrollIntoView({block:'center'})`);
  await shot('add-device-qr-'+width+(scale?'-large':''),true);
 }
 await js(`document.documentElement.style.fontSize=''`);
 await cdp('Emulation.setEmulatedMedia',{features:[{name:'forced-colors',value:'active'}]});
 const forcedQR=await drawnQR();
 if(!(forcedQR.fill==='rgb(0, 0, 0)' && forcedQR.back==='rgb(255, 255, 255)' && await js(`getComputedStyle(document.querySelector('#addDeviceBtn')).borderTopStyle==='solid' && getComputedStyle(document.querySelector('#inviteCopy')).borderTopStyle==='solid'`)))throw new Error('forced colors change the QR code or drop button outlines: '+JSON.stringify({fill:forcedQR.fill,back:forcedQR.back}));
 await js(`document.querySelector('#inviteQR').scrollIntoView({block:'center'})`);
 await shot('add-device-invite-forced-colors-320',true);
 await cdp('Emulation.setEmulatedMedia',{features:[]});
 await desktop();
 await js(`window.scrollTo(0,0)`);
 await shot('add-device-invite-desktop');
 await js(`window.addClipboard=navigator.clipboard.writeText.bind(navigator.clipboard);navigator.clipboard.writeText=()=>Promise.reject(new Error('fixture refusal'));void 0`);
 await realClick('#inviteCopy');
 await until(()=>js(`/select/i.test(document.querySelector('#inviteCopyMsg').textContent)`),'refused invite copy explained');
 if(!await js(`document.activeElement.id==='inviteLink' && document.activeElement.selectionStart===0 && document.activeElement.selectionEnd===document.activeElement.value.length`))throw new Error('refused copy did not leave the link selected');
 await js(`navigator.clipboard.writeText=addClipboard`);
 await realClick('#inviteCopy');
 await until(()=>js(`/copied/i.test(document.querySelector('#inviteCopyMsg').textContent)`),'copy works again after a refusal');
 await js(`getSelection().removeAllRanges();document.activeElement.blur()`);
 // The invite joins one real device without approval, then never again, and
 // the device shows up in the list.
 const inviteJoin=name=>fetch(base+'/api/join',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({network:madeParts.network,name,auth_key:madeParts.key,pubkey:Buffer.from(name.padEnd(32,'.')).toString('base64')})});
 const joined=await inviteJoin('invited-phone');
 if(!joined.ok || !(await joined.json()).approved)throw new Error('invite key did not join a device: '+joined.status);
 if((await inviteJoin('second-phone')).status!==403)throw new Error('invite key worked twice');
 await js(`document.querySelector('#refresh').click()`);
 await until(()=>js(`document.querySelector('#nodes tbody').textContent.includes('invited-phone') && !document.querySelector('#pending tbody').textContent.includes('invited-phone')`),'invited device listed as approved');
 // The device list leads with what an owner reads: name, status, last seen.
 // Addresses and keys stay one press away, per device.
 const deviceRow=await js(`(()=>{const shown=e=>!!e && e.checkVisibility() && e.getBoundingClientRect().height>0;const row=document.querySelector('#nodes tbody tr'),more=row.querySelector('details');return {headers:Array.from(document.querySelectorAll('#nodes thead th'),h=>h.textContent),cells:Array.from(row.cells,c=>c.innerText.trim()),closed:!more.open,summary:more.querySelector('summary').textContent,summaryHeight:Math.round(more.querySelector('summary').getBoundingClientRect().height),buttons:Array.from(row.querySelectorAll('button')).filter(shown).map(b=>b.textContent),empty:shown(document.querySelector('#noDevices')),waiting:shown(document.querySelector('#approvalSection')),text:document.querySelector('#deviceSection').innerText};})()`);
 if(!(deviceRow.headers.join()==='Name,Status,Last seen,More,Actions' && deviceRow.cells[0]==='invited-phone' && deviceRow.cells[1]==='Not connected to server' && /ago|Not recorded/.test(deviceRow.cells[2]) && deviceRow.closed && deviceRow.summary==='Details' && deviceRow.summaryHeight>=44 && deviceRow.buttons.join()==='Remove' && !deviceRow.empty && !deviceRow.waiting && !jargon.test(deviceRow.text) && !/100\.\d+\.\d+\.\d+/.test(deviceRow.text)))throw new Error('device list is not plain by default: '+JSON.stringify(deviceRow));
 await realClick('#nodes tbody tr summary');
 await until(()=>js(`document.querySelector('#nodes tbody tr details').open`),'device details opened');
 const deviceMore=await js(`(()=>{const d=document.querySelector('#nodes tbody tr details');return {text:d.innerText,name:d.querySelector('summary').getAttribute('aria-label'),expire:Array.from(d.querySelectorAll('button')).filter(b=>b.checkVisibility() && b.getBoundingClientRect().height>=44).map(b=>b.textContent).join()};})()`);
 if(!(/Network\s+fixture/.test(deviceMore.text) && /Address\s+100\.\d+\.\d+\.\d+/.test(deviceMore.text) && /Key expiry/.test(deviceMore.text) && /Relay connection/.test(deviceMore.text) && deviceMore.name==='Details for invited-phone' && deviceMore.expire==='Expire key'))throw new Error('device details do not hold the technical fields: '+JSON.stringify(deviceMore));
 // The 10-second refresh rebuilds the rows. It must not fold the details or move the keyboard.
 await js(`(async()=>{document.querySelector('#nodes tbody tr summary').focus();await load();})()`);
 if(!await js(`document.querySelector('#nodes tbody tr details').open && document.activeElement===document.querySelector('#nodes tbody tr summary')`))throw new Error('background refresh closed the device details or dropped focus');
 // A device that asks to join without an invite waits, and is listed first.
 const waitingJoin=await fetch(base+'/api/join',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({network:'fixture',name:'waiting-tablet',pubkey:Buffer.from('waiting-tablet'.padEnd(32,'.')).toString('base64')})});
 const waitingNode=await waitingJoin.json();
 if(!waitingJoin.ok || waitingNode.approved)throw new Error('keyless join fixture did not wait for approval');
 await js(`document.querySelector('#refresh').click()`);
 await until(()=>js(`document.querySelector('#approvalSection').getBoundingClientRect().height>0 && document.querySelector('#pending tbody').textContent.includes('waiting-tablet')`),'waiting device listed');
 const grouped=await js(`(()=>{const shown=e=>!!e && e.checkVisibility() && e.getBoundingClientRect().height>0;const top=s=>Math.round(document.querySelector(s).getBoundingClientRect().top+scrollY),row=document.querySelector('#pending tbody tr');return {order:top('#devicesHeading')<top('#pendingHeading') && top('#pendingHeading')<top('#pending') && top('#pending')<top('#approvedHeading') && top('#approvedHeading')<top('#nodes'),waitingHeading:document.querySelector('#pendingHeading').textContent,approvedHeading:shown(document.querySelector('#approvedHeading'))?document.querySelector('#approvedHeading').textContent:'',headers:Array.from(document.querySelectorAll('#pending thead th'),h=>h.textContent),buttons:Array.from(row.querySelectorAll('button')).filter(shown).map(b=>b.textContent),closed:!row.querySelector('details').open,cards:document.querySelector('#deviceSection').querySelectorAll('section').length,text:document.querySelector('#deviceSection').innerText};})()`);
 if(!(grouped.order && /waiting/i.test(grouped.waitingHeading) && grouped.approvedHeading && grouped.headers.join()==='Name,Asked,More,Actions' && grouped.buttons.join()==='Approve,Deny' && grouped.closed && grouped.cards===0 && !jargon.test(grouped.text.replace(/Relay connection[^]*?Key expiry/,''))))throw new Error('waiting devices are not listed first in plain words: '+JSON.stringify(grouped));
 await js(`document.querySelector('#pending tbody tr details').open=true`);
 if(!await js(`(()=>{const t=document.querySelector('#pending tbody tr details').innerText;return /Network\\s+fixture/.test(t) && /Address\\s+100\\./.test(t) && /Key\\s+\\S+\\.\\.\\./.test(t);})()`))throw new Error('waiting device details do not hold its address and key');
 await js(`document.querySelector('#pending tbody tr details').open=false;window.scrollTo(0,0)`);
 await shot('dashboard-simple-desktop');
 for(const [width,height,scale] of [[320,720,''],[360,800,''],[412,915,''],[320,720,'200%']]){
  await cdp('Emulation.setDeviceMetricsOverride',{width,height,deviceScaleFactor:1,mobile:true});
  await js(`document.documentElement.style.fontSize=${JSON.stringify(scale)};document.querySelector('#deviceSection').scrollIntoView({block:'start'})`);
  const fit=await js(`({page:document.documentElement.scrollWidth,tables:Array.from(document.querySelectorAll('#pending,#nodes')).every(t=>t.scrollWidth<=t.clientWidth),targets:Array.from(document.querySelectorAll('#deviceSection summary,#deviceSection button')).filter(e=>e.checkVisibility() && e.getBoundingClientRect().height>0).map(e=>{const r=e.getBoundingClientRect();return {text:e.textContent,left:Math.round(r.left),right:Math.round(r.right),height:Math.round(r.height)};})})`);
  if(!(fit.page<=width && fit.tables && fit.targets.length>=5 && fit.targets.every(t=>t.left>=0 && t.right<=width && t.height>=44)))throw new Error('device list does not fit '+width+'px'+(scale?' at '+scale+' text':'')+': '+JSON.stringify(fit));
  await shot('dashboard-simple-devices-'+width+(scale?'-large':''),true);
 }
 await js(`document.documentElement.style.fontSize=''`);
 await desktop();
 // Denied through the page's own request so later fixtures start clean.
 await js(`(async()=>{await api('/admin/api/nodes/deny',{node_id:state.nodes.find(n=>n.name==='waiting-tablet').id});await load();})()`);
 if(!await js(`document.querySelector('#approvalSection').getBoundingClientRect().height===0 && document.querySelector('#approvedHeading').getBoundingClientRect().height===0 && !state.nodes.some(n=>!n.approved)`))throw new Error('waiting group stayed after its only request was denied');
 await js(`document.querySelector('#nodes tbody tr details').open=false;document.activeElement.blur();window.scrollTo(0,0)`);

 // A device can offer to carry a home or office range for the others. The
 // offer is listed in the device's own row, and nothing is shared until the
 // owner approves it there. A default route is never offered at all.
 const shareJoin=async(name,extra)=>{const r=await fetch(base+'/api/join',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({network:'fixture',name,pubkey:Buffer.from(name.padEnd(32,'.')).toString('base64'),...extra})});const body=await r.json();if(!r.ok || body.approved)throw new Error('share fixture '+name+' did not wait for approval: '+r.status);return body;};
 const shareGateway=await shareJoin('share-gateway',{exit_node:true,routes:['192.168.50.0/24','0.0.0.0/0','::/0','fd00:50::/64']});
 const shareViewer=await shareJoin('share-viewer',{});
 const gatewaySeenBy=async()=>{const r=await fetch(base+'/api/map',{headers:{'X-Node-ID':shareViewer.node_id,'X-Node-Token':shareViewer.node_token}});if(!r.ok)throw new Error('share viewer map: '+r.status);const peer=(await r.json()).peers.find(p=>p.name==='share-gateway');return peer?(peer.exit_node?'exit ':'')+(peer.routes||[]).join():'absent';};
 await js(`document.querySelector('#refresh').click()`);
 await until(()=>js(`document.querySelector('#pending tbody').textContent.includes('share-gateway')`),'sharing device listed as waiting');
 const shareAsked=await js(`(()=>{const row=Array.from(document.querySelectorAll('#pending tbody tr')).find(r=>r.cells[0].textContent.includes('share-gateway'));row.querySelector('details').open=true;const out={details:row.querySelector('details').innerText,buttons:Array.from(row.querySelectorAll('button'),b=>b.textContent).join()};row.querySelector('details').open=false;return out;})()`);
 if(!(/Wants to share\s+192\.168\.50\.0\/24, fd00:50::\/64/.test(shareAsked.details) && shareAsked.buttons==='Approve,Deny' && !/0\.0\.0\.0\/0|::\/0/.test(shareAsked.details)))throw new Error('a waiting device does not say what it wants to share: '+JSON.stringify(shareAsked));
 await js(`(async()=>{for(const name of ['share-gateway','share-viewer'])await api('/admin/api/nodes/approve',{node_id:state.nodes.find(n=>n.name===name).id});await load();})()`);
 const shareRow=`Array.from(document.querySelectorAll('#nodes tbody tr')).find(r=>r.cells[0].textContent.includes('share-gateway'))`;
 const shareView=()=>js(`(()=>{const shown=e=>!!e && e.checkVisibility() && e.getBoundingClientRect().height>0;const row=${shareRow};return {lines:Array.from(row.querySelectorAll('ul.shares li'),li=>li.querySelector('span').innerText+' ['+li.querySelector('button').textContent+']'),labels:Array.from(row.querySelectorAll('ul.shares button'),b=>b.getAttribute('aria-label')),heights:Array.from(row.querySelectorAll('ul.shares button'),b=>Math.round(b.getBoundingClientRect().height)),blue:Array.from(row.querySelectorAll('ul.shares button')).filter(b=>getComputedStyle(b).backgroundColor==='rgb(0, 102, 204)').map(b=>b.textContent).join(),buttons:Array.from(row.querySelectorAll('button')).filter(shown).map(b=>b.textContent).join(),state:JSON.stringify(state.approved_routes),offered:state.nodes.find(n=>n.name==='share-gateway').routes.join(),text:row.innerText};})()`);
 const shareOffered=await shareView();
 if(!(shareOffered.lines.join('|')==='Wants to share 192.168.50.0/24 [Approve]|Wants to share fd00:50::/64 [Approve]' && shareOffered.labels.join('|')==='Approve sharing 192.168.50.0/24 from share-gateway|Approve sharing fd00:50::/64 from share-gateway' && shareOffered.heights.every(h=>h>=44) && shareOffered.buttons==='Approve,Approve,Remove' && shareOffered.state==='{}' && shareOffered.offered==='192.168.50.0/24,fd00:50::/64' && !jargon.test(shareOffered.text)))throw new Error('an offered range is not listed with Approve in plain words: '+JSON.stringify(shareOffered));
 if(await gatewaySeenBy()!=='')throw new Error('another device was told about a range nobody approved: '+await gatewaySeenBy());
 // Backing out of the question sends nothing.
 const shareApprove='button[aria-label="Approve sharing 192.168.50.0/24 from share-gateway"]',shareStop='button[aria-label="Stop sharing 192.168.50.0/24 from share-gateway"]';
 requests.length=0;
 await js(`window.shareConfirm=window.confirm;window.shareAsked=[];window.confirm=text=>{shareAsked.push(text);return false;}`);
 await realClick(shareApprove);
 await until(()=>js(`shareAsked.length===1`),'approval question asked');
 await js(`window.confirm=text=>{shareAsked.push(text);return true;}`);
 if(requests.some(r=>r.url===base+'/admin/api/nodes/routes'))throw new Error('a cancelled approval was sent');
 await realClick(shareApprove);
 await until(()=>js(`!!document.querySelector(${JSON.stringify(shareStop)}) && /completed/.test(document.querySelector('#rowActionMsg').textContent)`),'range shown as shared');
 const shareCalls=requests.filter(r=>r.url===base+'/admin/api/nodes/routes');
 if(!(shareCalls.length===1 && shareCalls[0].method==='POST' && shareCalls[0].postData===JSON.stringify({node_id:shareGateway.node_id,route:'192.168.50.0/24',approve:true})))throw new Error('Approve did not send exactly one request for that range: '+JSON.stringify(shareCalls.map(r=>[r.method,r.postData])));
 const shareQuestion=await js(`shareAsked[1]`);
 if(!(/^Share 192\.168\.50\.0\/24\?\n/.test(shareQuestion) && shareQuestion.includes('share-gateway') && /will be able to reach these addresses through this device/.test(shareQuestion)))throw new Error('the approval question does not say what will happen: '+JSON.stringify(shareQuestion));
 const shareOn=await shareView();
 if(!(shareOn.lines.join('|')==='Sharing 192.168.50.0/24 [Stop]|Wants to share fd00:50::/64 [Approve]' && shareOn.blue==='Approve' && shareOn.state===JSON.stringify({[shareGateway.node_id]:['192.168.50.0/24']}) && shareOn.heights.every(h=>h>=44) && !jargon.test(shareOn.text)))throw new Error('an approved range is not listed as shared with Stop: '+JSON.stringify(shareOn));
 if(!await js(`document.activeElement===document.querySelector('#rowActionMsg') && /^Share 192\\.168\\.50\\.0\\/24 request completed/.test(document.activeElement.textContent)`))throw new Error('the result of the approval is not announced where the reader is');
 if(await gatewaySeenBy()!=='192.168.50.0/24')throw new Error('the approved range did not reach the other device, or more did: '+await gatewaySeenBy());
 await js(`window.scrollTo(0,0)`);
 await shot('dashboard-shared-range-desktop');
 for(const [width,height,scale] of [[320,720,''],[360,800,''],[320,720,'200%']]){
  await cdp('Emulation.setDeviceMetricsOverride',{width,height,deviceScaleFactor:1,mobile:true});
  await js(`document.documentElement.style.fontSize=${JSON.stringify(scale)};${shareRow}.scrollIntoView({block:'start'})`);
  const fit=await js(`(()=>{const row=${shareRow};return {page:document.documentElement.scrollWidth,table:document.querySelector('#nodes').scrollWidth<=document.querySelector('#nodes').clientWidth,targets:Array.from(row.querySelectorAll('button,summary,ul.shares span')).filter(e=>e.checkVisibility()).map(e=>{const r=e.getBoundingClientRect();return {text:e.textContent,left:Math.round(r.left),right:Math.round(r.right),height:Math.round(r.height),control:e.tagName!=='SPAN'};})};})()`);
  if(!(fit.page<=width && fit.table && fit.targets.length===6 && fit.targets.every(t=>t.left>=0 && t.right<=width && (!t.control || t.height>=44))))throw new Error('shared ranges do not fit '+width+'px'+(scale?' at '+scale+' text':'')+': '+JSON.stringify(fit));
  await shot('dashboard-shared-range-'+width+(scale?'-large':''),true);
 }
 await js(`document.documentElement.style.fontSize=''`);
 await desktop();
 // Stop takes the range away from the other devices again.
 requests.length=0;
 await realClick(shareStop);
 await until(()=>js(`!document.querySelector(${JSON.stringify(shareStop)}) && !!document.querySelector(${JSON.stringify(shareApprove)}) && /completed/.test(document.querySelector('#rowActionMsg').textContent)`),'range no longer shared');
 const stopCalls=requests.filter(r=>r.url===base+'/admin/api/nodes/routes');
 if(!(stopCalls.length===1 && stopCalls[0].postData===JSON.stringify({node_id:shareGateway.node_id,route:'192.168.50.0/24',approve:false}) && /^Stop sharing 192\.168\.50\.0\/24\?\n[^]*will no longer reach these addresses through this device/.test(await js(`shareAsked[2]`))))throw new Error('Stop did not ask and send exactly one request: '+JSON.stringify(stopCalls.map(r=>[r.method,r.postData])));
 if(await gatewaySeenBy()!=='' || (await shareView()).state!=='{}')throw new Error('a stopped range is still handed out');
 // What a device says about its ranges is text from outside. It is shown as text.
 await js(`(()=>{window.shareState=state;window.shareProbe=0;state={...state,nodes:state.nodes.map(n=>n.name==='share-gateway'?{...n,routes:['<img src=x onerror=shareProbe++>','"><b id=shareBold>x</b>']}:n),approved_routes:{[${JSON.stringify(shareGateway.node_id)}]:['"><b id=shareBold>x</b>']}};render();})()`);
 await delay(100);
 const shareHostile=await js(`(()=>{const row=${shareRow};const out={probe:shareProbe,injected:!!row.querySelector('img,b'),lines:Array.from(row.querySelectorAll('ul.shares li'),li=>li.querySelector('span').innerText+' ['+li.querySelector('button').textContent+'] '+li.querySelector('button').dataset.route)};state=shareState;render();return out;})()`);
 if(!(shareHostile.probe===0 && !shareHostile.injected && shareHostile.lines.join('|')==='Wants to share <img src=x onerror=shareProbe++> [Approve] <img src=x onerror=shareProbe++>|Sharing "><b id=shareBold>x</b> [Stop] "><b id=shareBold>x</b>'))throw new Error('a range from a device was read as markup: '+JSON.stringify(shareHostile));
 // Removed through the page's own requests so later fixtures start clean.
 await js(`(async()=>{window.confirm=shareConfirm;clearRowAction();for(const name of ['share-gateway','share-viewer'])await api('/admin/api/nodes/delete',{node_id:state.nodes.find(n=>n.name===name).id});await load();})()`);
 if(!await js(`state.nodes.length===1 && state.nodes[0].name==='invited-phone' && JSON.stringify(state.approved_routes)==='{}' && !document.querySelector('ul.shares')`))throw new Error('share fixtures were not removed');
 await js(`document.activeElement.blur();window.scrollTo(0,0)`);

 // Each press makes a new invite. A second press while one is on its way is ignored.
 await js(`window.addFetch=window.fetch;window.addCalls=0;window.fetch=(input,options)=>input==='/admin/api/invites'?(addCalls++,new Promise(resolve=>window.releaseAdd=async()=>resolve(await addFetch(input,options)))):addFetch(input,options);document.querySelector('#addDeviceBtn').click();document.querySelector('#addDeviceBtn').click()`);
 if(!await js(`addCalls===1 && document.querySelector('#addDeviceBtn').disabled && /getting/i.test(document.querySelector('#addDeviceMsg').textContent)`))throw new Error('pending invite request duplicated or not shown as pending');
 await js(`releaseAdd()`);
 await until(()=>js(`!document.querySelector('#addDeviceBtn').disabled`),'second invite answered');
 const another=await js(`document.querySelector('#inviteLink').value`);
 if(another===made.link || inviteParts(another).network!=='fixture' || !finders((await drawnQR()).rows))throw new Error('Add another device did not make a fresh invite');
 // A refusal says so and shows no stale link; a lost answer offers a plain retry.
 await js(`window.fetch=(input,options)=>input==='/admin/api/invites'?Promise.resolve(new Response(JSON.stringify({error:'fixture refusal'}),{status:409})):addFetch(input,options);document.querySelector('#addDeviceBtn').click()`);
 await until(()=>js(`/not created/i.test(document.querySelector('#addDeviceMsg').textContent)`),'refused invite explained');
 if(!await js(`document.querySelector('#addDeviceMsg').textContent.includes('fixture refusal') && document.querySelector('#inviteResult').getBoundingClientRect().height===0 && !document.querySelector('#inviteLink').value && !document.querySelector('#inviteQR svg') && !document.querySelector('#addDeviceBtn').disabled`))throw new Error('refused invite left a stale link or a locked button');
 for(const lost of [`Promise.reject(new TypeError('fixture offline'))`,`Promise.resolve(new Response('{}',{status:503}))`,`Promise.resolve(new Response(JSON.stringify({link:'javascript:alert(1)',expires_at:'never',qr:['<svg onload=alert(1)>']}),{status:200}))`]){
  await js(`document.querySelector('#addDeviceMsg').textContent='';window.fetch=(input,options)=>input==='/admin/api/invites'?${lost}:addFetch(input,options);document.querySelector('#addDeviceBtn').click()`);
  await until(()=>js(`/try again/i.test(document.querySelector('#addDeviceMsg').textContent)`),'unanswered invite offers a retry');
  if(!await js(`document.querySelector('#inviteResult').getBoundingClientRect().height===0 && !document.querySelector('#inviteLink').value && !document.querySelector('#inviteQR').children.length && !document.querySelector('#addDeviceBtn').disabled && !/not created/i.test(document.querySelector('#addDeviceMsg').textContent)`))throw new Error('lost or malformed invite answer shown as a link or as a refusal');
 }
 await cdp('Emulation.setDeviceMetricsOverride',{width:360,height:800,deviceScaleFactor:1,mobile:true});
 await js(`document.querySelector('#addDeviceSection').scrollIntoView({block:'start'})`);
 if(!await js(`document.documentElement.scrollWidth<=360`))throw new Error('invite error overflows 360px');
 await shot('add-device-error-360',true);
 await cdp('Emulation.clearDeviceMetricsOverride');
 await js(`window.fetch=addFetch;window.scrollTo(0,0)`);
 // Everything below works in the folded sections, so they are opened the way a person opens them.
 await realClick('#advancedSettings>summary');
 await until(()=>js(`document.querySelector('#advancedSettings').open`),'Advanced settings opened from its summary');
 await cdp('Emulation.setDeviceMetricsOverride',{width:320,height:720,deviceScaleFactor:1,mobile:true});
 if(!await js(`document.documentElement.scrollWidth<=320`))throw new Error('operator page overflows compact viewport');
 await js(`(async()=>{document.querySelector('#keyNote').focus();await load();})()`);
 if(!await js(`document.activeElement.id==='keyNote'`))throw new Error('background refresh stole keyboard focus');
 await shot('dashboard-320');
 await js(`document.querySelector('#nets').scrollIntoView();document.querySelector('#nets').focus()`);
 await cdp('Input.dispatchKeyEvent',{type:'keyDown',key:'ArrowRight',code:'ArrowRight',windowsVirtualKeyCode:39});
 await cdp('Input.dispatchKeyEvent',{type:'keyUp',key:'ArrowRight',code:'ArrowRight',windowsVirtualKeyCode:39});
 await until(()=>js(`document.querySelector('#nets').scrollLeft>0`),'keyboard table scrolling');
 await js(`(()=>{const t=document.querySelector('#nets');t.scrollLeft=t.scrollWidth})()`);
 if(!await js(`(()=>{const t=document.querySelector('#nets');return t.scrollLeft+t.clientWidth>=t.scrollWidth-2})()`))throw new Error('network table end unreachable');
 await shot('dashboard-320-network-table-end',true);

 await js(`document.documentElement.style.fontSize='200%'`);
 if(!await js(`document.documentElement.scrollWidth<=320`))throw new Error('operator page overflows enlarged text');
 await js(`document.querySelector('#membershipSection').scrollIntoView()`);
 await shot('dashboard-320-large',true);
 await js(`document.querySelector('#policySection').scrollIntoView()`);
 if(!await js(`document.querySelector('#aclSave').getBoundingClientRect().right<=innerWidth && document.querySelector('#aclSave').getBoundingClientRect().height>=44`))throw new Error('operator policy action clipped');
 await shot('dashboard-320-large-policy',true);
 await js(`document.querySelector('#aclSave').scrollIntoView({block:'center'})`);
 if(!await js(`document.querySelector('#aclText').getBoundingClientRect().bottom<=document.querySelector('#aclSave').getBoundingClientRect().top`))throw new Error('policy save does not follow edited rules');
 await shot('dashboard-320-large-policy-action',true);
 await js(`document.documentElement.style.fontSize='';window.scrollTo(0,0)`);
 await cdp('Emulation.clearDeviceMetricsOverride');

 // ACL editor: only disposable fixture networks, never a live policy.
 await until(()=>js(`!document.querySelector('#aclText').disabled && aclTarget`),'initial policy loaded');
 await js(`window.policyFetch=window.fetch;window.policyNet=document.querySelector('#aclNet').value;document.querySelector('#aclText').value='invalid-json';document.querySelector('#aclText').dispatchEvent(new Event('input'));document.querySelector('#aclSave').click()`);
 if(!await js(`document.querySelector('#aclText').getAttribute('aria-invalid')==='true' && document.activeElement.id==='aclText' && document.querySelector('#aclMsg').textContent.includes('Invalid JSON')`))throw new Error('policy JSON recovery lost field');
 await js(`document.querySelector('#aclText').value='[]';document.querySelector('#aclText').dispatchEvent(new Event('input'));`);
 await js(`(async()=>{await load();})()`);
 if(!await js(`document.querySelector('#aclText').value==='[]' && aclDirty && document.querySelector('#aclNet').value===policyNet`))throw new Error('dashboard refresh overwrote unsaved policy');
 await js(`window.policyConfirm=window.confirm;window.confirm=()=>false;document.querySelector('#aclReload').click()`);
 if(!await js(`aclDirty && document.querySelector('#aclText').value==='[]'`))throw new Error('cancelled policy reload discarded draft');
 await js(`window.confirm=()=>true;document.querySelector('#aclReload').click();window.confirm=policyConfirm`);
 await until(()=>js(`!document.querySelector('#aclText').disabled && !aclDirty`),'explicit policy reload');
 await js(`window.fetch=(input,options)=>String(input).startsWith('/admin/api/acl?')?Promise.resolve(new Response('{}',{status:503})):policyFetch(input,options);document.querySelector('#aclReload').click()`);
 await until(()=>js(`document.querySelector('#aclMsg').textContent.includes('Could not read')`),'failed policy read');
 if(!await js(`!document.querySelector('#aclText').value && document.querySelector('#aclText').disabled && document.querySelector('#aclSave').disabled`))throw new Error('unread policy was editable or stale');
 await js(`window.fetch=(input,options)=>String(input).startsWith('/admin/api/acl?')?Promise.resolve(new Response('{"rules":[{}]}',{status:200})):policyFetch(input,options);document.querySelector('#aclReload').click()`);
 await until(()=>js(`document.querySelector('#aclMsg').textContent.includes('Could not read')`),'malformed policy read rejected');
 if(!await js(`document.querySelector('#aclSave').disabled && !document.querySelector('#aclText').value`))throw new Error('malformed policy enabled save');
 await cdp('Emulation.setDeviceMetricsOverride',{width:320,height:720,deviceScaleFactor:1,mobile:true});
 await js(`document.documentElement.style.fontSize='200%';document.querySelector('#aclReload').scrollIntoView({block:'center'})`);
 if(!await js(`document.documentElement.scrollWidth<=320`))throw new Error('policy reload recovery overflows');
 await shot('policy-read-failed-320',true);
 await cdp('Emulation.setEmulatedMedia',{features:[{name:'forced-colors',value:'active'}]});
 if(!await js(`getComputedStyle(document.querySelector('#aclSave')).borderTopStyle==='solid' && getComputedStyle(document.querySelector('#aclReload')).borderTopStyle==='solid' && document.querySelector('#aclSave').disabled && !document.querySelector('#aclReload').disabled`))throw new Error('forced colors policy recovery loses control states');
 await shot('policy-read-failed-forced-320',true);
 await cdp('Emulation.setEmulatedMedia',{features:[]});

 await cdp('Emulation.clearDeviceMetricsOverride');await js(`document.documentElement.style.fontSize='100%';window.fetch=policyFetch;document.querySelector('#aclReload').click()`);
 await until(()=>js(`!document.querySelector('#aclText').disabled`),'policy retry restored editor');
 // An unknown rule key must be rejected by the real control endpoint, with
 // the rejected draft retained and the prior restrictive stored policy intact.
 await js(`(async()=>{const r=await policyFetch('/admin/api/acl',{method:'PUT',headers:{'Content-Type':'application/json'},body:JSON.stringify({network_id:policyNet,rules:[{src:'*',dst:'10.9.0.0/24'}]})});if(!r.ok)throw new Error('restrictive policy fixture failed');await loadACL();})()`);
 await until(()=>js(`!document.querySelector('#aclText').disabled && document.querySelector('#aclText').value.includes('10.9.0.0/24')`),'restrictive stored policy loaded');
 await js(`window.rejectedRuleDraft=JSON.stringify([{src:'*',dst:'*',deny:true}],null,2);document.querySelector('#aclText').value=rejectedRuleDraft;document.querySelector('#aclText').dispatchEvent(new Event('input'));document.querySelector('#aclSave').click()`);
 await until(()=>js(`!aclSaving`),'real malformed policy response');
 if(!await js(`document.querySelector('#aclMsg').textContent.includes('was not saved') && document.querySelector('#aclText').value===rejectedRuleDraft && aclDirty && !document.querySelector('#aclText').disabled && !document.querySelector('#aclSave').disabled`))throw new Error('unknown policy rule field was accepted or rejected draft lost');
 if(!await js(`(async()=>{const r=await policyFetch('/admin/api/acl?network_id='+encodeURIComponent(policyNet));const j=await r.json();return r.ok && j.rules.length===1 && j.rules[0].src==='*' && j.rules[0].dst==='10.9.0.0/24';})()`))throw new Error('rejected rule replaced stored restrictive policy');
 await shot('policy-malformed-rule-rejected',true);
 await cdp('Emulation.setDeviceMetricsOverride',{width:320,height:720,deviceScaleFactor:1,mobile:true});
 await js(`document.documentElement.style.fontSize='200%';document.querySelector('#aclMsg').scrollIntoView({block:'center'})`);
 if(!await js(`document.documentElement.scrollWidth<=320`))throw new Error('real policy rejection overflows enlarged layout');
 await shot('policy-malformed-rule-rejected-320',true);
 await cdp('Emulation.clearDeviceMetricsOverride');
 await js(`document.documentElement.style.fontSize='100%';window.confirm=()=>true;document.querySelector('#aclReload').click();window.confirm=policyConfirm`);
 await until(()=>js(`!document.querySelector('#aclText').disabled && !aclDirty`),'explicit inspection after rejected malformed draft');
 await js(`document.querySelector('#aclText').value='[]';document.querySelector('#aclText').dispatchEvent(new Event('input'));document.querySelector('#aclSave').click()`);
 await until(()=>js(`!aclSaving && !aclDirty && document.querySelector('#aclMsg').textContent.includes('Saved policy')`),'explicit empty-array clear after inspection');
 await js(`window.policyWrites=0;window.fetch=(input,options)=>input==='/admin/api/acl' && options?.method==='PUT'?(policyWrites++,new Promise(resolve=>window.releasePolicySave=()=>resolve(new Response(JSON.stringify({error:'fixture rejection'}),{status:400})))):policyFetch(input,options);document.querySelector('#aclSave').click();document.querySelector('#aclSave').click()`);
 if(!await js(`policyWrites===1 && document.querySelector('#aclNet').disabled && document.querySelector('#aclText').disabled`))throw new Error('policy pending save target mutable or duplicated');
 await js(`releasePolicySave()`);
 await until(()=>js(`document.querySelector('#aclMsg').textContent.includes('was not saved')`),'server policy rejection');
 if(!await js(`!document.querySelector('#aclSave').disabled && !document.querySelector('#aclNet').disabled`))throw new Error('rejected policy cannot recover');
 await js(`window.fetch=async(input,options)=>{if(input==='/admin/api/acl' && options?.method==='PUT'){const r=await policyFetch(input,options);if(!r.ok)throw new Error('fixture policy did not save');throw new Error('fixture lost save response');}return policyFetch(input,options);};document.querySelector('#aclSave').click()`);
 await until(()=>js(`document.querySelector('#aclMsg').textContent.includes('Could not confirm policy save')`),'lost policy save response honest');
 if(!await js(`document.querySelector('#aclSave').disabled && !document.querySelector('#aclReload').disabled && !document.querySelector('#aclNet').disabled`))throw new Error('uncertain policy save encourages blind retry');
 await js(`window.fetch=policyFetch`);
 await js(`(async()=>{await load();})()`);
 if(!await js(`document.querySelector('#aclSave').disabled && document.querySelector('#aclMsg').textContent.includes('Could not confirm policy save')`))throw new Error('background refresh bypassed uncertain policy inspection');
 await js(`document.querySelector('#aclReload').click()`);
 await until(()=>js(`!document.querySelector('#aclText').disabled && aclTarget===policyNet`),'stored policy inspected after lost response');
 await js(`(async()=>{const other=await api('/admin/api/networks',{name:'policy-other-fixture'});window.policyOther=other.id;await load();})()`);
 if(!await js(`document.querySelector('#aclNet').value===policyNet`))throw new Error('refresh switched policy network');
 // With a second network the card asks which one, and only then.
 if(!await js(`(()=>{const row=document.querySelector('#inviteNetRow'),pick=document.querySelector('#inviteNet');return row.getBoundingClientRect().height>0 && pick.options.length===2 && pick.value===policyNet && pick.labels[0]?.textContent.includes('Network') && pick.getBoundingClientRect().height>=44;})()`))throw new Error('network picker missing with two networks');
 await js(`document.querySelector('#inviteNet').value=policyOther;document.querySelector('#inviteNet').dispatchEvent(new Event('change'));document.querySelector('#addDeviceBtn').click()`);
 await until(()=>js(`!!document.querySelector('#inviteLink').value && !document.querySelector('#addDeviceBtn').disabled`),'invite for the chosen network');
 if(inviteParts(await js(`document.querySelector('#inviteLink').value`)).network!=='policy-other-fixture')throw new Error('invite is not for the chosen network');
 await js(`(async()=>{await load();})()`);
 if(!await js(`document.querySelector('#inviteNet').value===policyOther && !!document.querySelector('#inviteLink').value`))throw new Error('refresh changed the chosen network or cleared its invite');
 await js(`document.querySelector('#inviteNet').value=policyNet;document.querySelector('#inviteNet').dispatchEvent(new Event('change'))`);
 if(!await js(`!document.querySelector('#inviteLink').value && !document.querySelector('#inviteQR svg') && document.querySelector('#inviteResult').getBoundingClientRect().height===0`))throw new Error('changing the network left the other network\'s invite on screen');
 await js(`document.querySelector('#addDeviceBtn').click()`);
 await until(()=>js(`!!document.querySelector('#inviteLink').value`),'invite shown before sign-out checks');
 await js(`document.querySelector('#keyNet').value=policyOther;document.querySelector('#keyNote').value='unsaved-key-note';`);
 await js(`(async()=>{await load();})()`);
 if(!await js(`document.querySelector('#keyNet').value===policyOther && document.querySelector('#keyNote').value==='unsaved-key-note'`))throw new Error('refresh changed draft key network or note');
 await js(`document.querySelector('#keyNote').value='';document.querySelector('#keyNet').value=policyNet`);

 // Same-network out-of-order reads cannot repaint newer state.
 await js(`window.policyReads=0;window.fetch=(input,options)=>String(input).startsWith('/admin/api/acl?')?new Promise(resolve=>{window['releasePolicyRead'+(++policyReads)]=text=>resolve(new Response(JSON.stringify({rules:JSON.parse(text)}),{status:200}));}):policyFetch(input,options);window.oldPolicyLoad=loadACL();window.newPolicyLoad=loadACL();void 0;`);
 await js(`(async()=>{releasePolicyRead2('[]');await newPolicyLoad;releasePolicyRead1('[{"src":"old-fixture","dst":"*"}]');await oldPolicyLoad;})()`);
 if(!await js(`document.querySelector('#aclText').value==='[]'`))throw new Error('old policy read overwrote newer state');
 await js(`window.fetch=(input,options)=>String(input).startsWith('/admin/api/acl?')?new Promise(resolve=>window.releaseSwitchPolicy=async()=>resolve(await policyFetch(input,options))):policyFetch(input,options);document.querySelector('#aclNet').value=policyOther;document.querySelector('#aclNet').dispatchEvent(new Event('change'))`);
 if(!await js(`!document.querySelector('#aclText').value && document.querySelector('#aclSave').disabled`))throw new Error('network switch retained prior policy');
 await js(`window.fetch=policyFetch;releaseSwitchPolicy()`);
 await until(()=>js(`aclTarget===policyOther && !document.querySelector('#aclText').disabled`),'other policy loaded');
 await js(`document.querySelector('#aclNet').value=policyNet;document.querySelector('#aclNet').dispatchEvent(new Event('change'))`);
 await until(()=>js(`aclTarget===policyNet && !document.querySelector('#aclText').disabled`),'original policy reselected');
 await js(`document.querySelector('#aclText').value='[]';document.querySelector('#aclText').dispatchEvent(new Event('input'));window.confirm=()=>false;document.querySelector('#aclNet').value=policyOther;document.querySelector('#aclNet').dispatchEvent(new Event('change'));window.confirm=policyConfirm`);
 if(!await js(`aclDirty && document.querySelector('#aclNet').value===policyNet`))throw new Error('cancelled policy switch discarded draft');
 await js(`window.confirm=()=>true;document.querySelector('#aclReload').click();window.confirm=policyConfirm`);
 await until(()=>js(`!document.querySelector('#aclText').disabled && !aclDirty`),'policy clean after cancel fixture');

 await js(`window.priorRenderState=state;state={...state,nodes:[{id:'a11y-approved',name:'Example laptop',ipv4:'100.64.0.11',network_id:policyNet,approved:true},{id:'a11y-pending',name:'<img src=x onerror=alert(1)>',ipv4:'100.64.0.12',pubkey:'fixture-public-key',network_id:policyNet,approved:false}],auth_keys:[{id:'a11y-key',key:'synthetic-fixture-only',network_id:policyNet,note:'test note',uses:0}]};render()`);
 await js(`document.querySelectorAll('#nodes details,#pending details').forEach(d=>d.open=true)`);
 const rowAX=await cdp('Accessibility.getFullAXTree');
 await js(`document.querySelectorAll('#nodes details,#pending details').forEach(d=>d.open=false)`);
 for(const name of ['Remove Example laptop, 100.64.0.11','Expire key Example laptop, 100.64.0.11','Approve <img src=x onerror=alert(1)>, 100.64.0.12','Delete test note, network fixture']){
  if(!rowAX.nodes.some(n=>n.role?.value==='button' && n.name?.value===name))throw new Error('contextual action name missing: '+name);
 }
 if(!await js(`!document.querySelector('#pending tbody img')`))throw new Error('context label parsed markup');
 await js(`document.querySelector('#nodes tbody button.danger').focus();window.rowScroll=scrollY;render()`);
 if(!await js(`document.activeElement.getAttribute('aria-label')==='Remove Example laptop, 100.64.0.11' && scrollY===rowScroll`))throw new Error('table refresh lost action focus or moved viewport');
 await js(`document.querySelector('#nodeSection').scrollIntoView({block:'start'})`);
 await shot('operator-records-desktop',true);
 await cdp('Emulation.setDeviceMetricsOverride',{width:390,height:844,deviceScaleFactor:1,mobile:true});
 await js(`document.activeElement.scrollIntoView({block:'center',inline:'end'})`);
 if(!await js(`Array.from(document.querySelectorAll('#nodes .row-actions button')).every(button=>button.getBoundingClientRect().width<=document.querySelector('#nodes').clientWidth && button.getBoundingClientRect().height>=44)`))throw new Error('table actions fragment words on narrow screens');
 await shot('operator-device-action-focus',true);
 if(!await js(`document.querySelector('#nodes').scrollWidth<=document.querySelector('#nodes').clientWidth && Array.from(document.querySelectorAll('#nodes tbody td')).every(cell=>cell.classList.contains('row-actions')||cell.classList.contains('row-more')||getComputedStyle(cell.querySelector('.record-label')).display==='block')`))throw new Error('mobile records retain hidden side columns or lose field labels');
 for(const table of ['pending','keys']){
  if(process.env.MNET_DASHBOARD_SHOTS){const clip=await js(`(()=>{const r=document.querySelector('#${table} tbody tr').getBoundingClientRect();return {x:r.x+scrollX,y:r.y+scrollY,width:r.width,height:r.height,scale:1};})()`);const image=await cdp('Page.captureScreenshot',{format:'png',captureBeyondViewport:true,clip});writeFileSync(join(process.env.MNET_DASHBOARD_SHOTS,'operator-'+table+'-record-390.png'),Buffer.from(image.data,'base64'));}
 }
 const mobileRecordAX=await cdp('Accessibility.getFullAXTree');
 for(const tableName of ['Devices','Auth keys','Pending device approvals'])if(!mobileRecordAX.nodes.some(node=>node.role?.value==='table'&&node.name?.value===tableName))throw new Error('responsive record lost table accessibility role');
 for(const [width,size,name] of [[390,'100%','operator-device-record-390'],[320,'200%','operator-device-record-320-large']]){
  await cdp('Emulation.setDeviceMetricsOverride',{width,height:844,deviceScaleFactor:1,mobile:true});
  await js(`document.documentElement.style.fontSize='${size}';document.querySelector('#nodes tbody tr').scrollIntoView({block:'start'})`);
  if(!await js(`document.documentElement.scrollWidth<=innerWidth && Array.from(document.querySelectorAll('#nodes,#pending,#keys')).every(table=>table.scrollWidth<=table.clientWidth)`))throw new Error('mobile records overflow');
  if(process.env.MNET_DASHBOARD_SHOTS){const clip=await js(`(()=>{const r=document.querySelector('#nodes tbody tr').getBoundingClientRect();return {x:r.x+scrollX,y:r.y+scrollY,width:r.width,height:r.height,scale:1};})()`);const image=await cdp('Page.captureScreenshot',{format:'png',captureBeyondViewport:true,clip});writeFileSync(join(process.env.MNET_DASHBOARD_SHOTS,name+'.png'),Buffer.from(image.data,'base64'));}
 }
 await js(`document.documentElement.style.fontSize='100%'`);

 await cdp('Emulation.clearDeviceMetricsOverride');
 await until(()=>js(`innerWidth>600 && getComputedStyle(document.querySelector('#nodes tbody tr')).display==='table-row' && getComputedStyle(document.querySelector('#nodes .record-label')).display==='none'`),'desktop records restored after viewport resize');
 await js(`window.twoDevices=state;state={...state,nodes:[...state.nodes,{id:'a11y-second',name:'Example desktop',ipv4:'100.64.0.13',network_id:policyNet,approved:true}]};render();document.querySelector('#nodes tbody button.danger').focus();state={...state,nodes:state.nodes.filter(node=>node.id!=='a11y-approved')};render()`);
 if(!await js(`document.activeElement.id==='nodes'`))throw new Error('removed row left keyboard focus in detached action');
 // With no device left the table is gone too, so focus goes to the card heading.
 await js(`state=twoDevices;render();document.querySelector('#nodes tbody button.danger').focus();state={...state,nodes:state.nodes.filter(node=>!node.approved)};render()`);
 if(!await js(`document.activeElement.id==='devicesHeading' && document.querySelector('#nodes').getBoundingClientRect().height===0 && document.querySelector('#noDevices').getBoundingClientRect().height>0`))throw new Error('last removed device left keyboard focus in a hidden table');

 // IDs remain data in row IDs, option values and action listeners, including quote/markup-like strings.
 await js(`window.idRenderState=state;window.idAction=runRowAction;window.idInjected=false;window.idCalls=[];window.oddID="fixture');window.idInjected=true;//\\\" data-id-break=\\\"1";runRowAction=(kind,id)=>{idCalls.push({kind,id});};state={...state,networks:[...state.networks,{id:oddID,name:'Literal option'}],nodes:[{id:oddID,name:'Literal device',ipv4:'100.64.0.19',pubkey:'fixture-public-key',network_id:policyNet,approved:false},{id:oddID+'-approved',name:'Literal laptop',ipv4:'100.64.0.20',network_id:policyNet,approved:true}],auth_keys:[{id:oddID+'-key',key:'synthetic-fixture-only',note:'Literal key',network_id:policyNet,uses:0}]};render();document.querySelectorAll('#pending button,#nodes button,#keys button').forEach(button=>button.click());`);
 if(!await js(`!idInjected && !document.querySelector('[data-id-break]') && !document.querySelector('#pending [onclick],#nodes [onclick],#keys [onclick]') && document.querySelector('#pending tbody tr').id==='pending-'+oddID && Array.from(document.querySelector('#keyNet').options).some(option=>option.value===oddID) && idCalls.length===5 && idCalls.every(call=>[oddID,oddID+'-approved',oddID+'-key'].includes(call.id))`))throw new Error('returned ID became markup/script or changed action target');
 await js(`runRowAction=idAction;state=idRenderState;render();`);
 // Device actions review the actual current target, lock duplicates and expose rejected/uncertain outcomes.
 await js(`window.rowFetch=fetch;window.rowConfirm=confirm;window.rowFixture={...state,nodes:[{id:'row-approved',name:'Example laptop',ipv4:'100.64.0.11',network_id:policyNet,approved:true},{id:'row-pending',name:'Example tablet',ipv4:'100.64.0.12',pubkey:'fixture-public-key',network_id:policyNet,approved:false}],auth_keys:[{id:'row-key',key:'synthetic-fixture-only',network_id:policyNet,note:'Example join key',uses:0}]};state=rowFixture;render();window.rowWrites=0;window.fetch=(input,options)=>options?.method==='POST'?(rowWrites++,new Promise(resolve=>window.releaseRow=()=>resolve(new Response('{}',{status:400})))):rowFetch(input,options);window.confirm=()=>false;void 0;`);
 for(const [fn,id] of [['approve','row-pending'],['delNode','row-approved'],['expireNode','row-approved'],['delKey','row-key']]){
  await js(`(async()=>{await ${fn}('${id}');})()`);
 }
 if(!await js(`rowWrites===0 && !rowAction`))throw new Error('cancelled device/key action submitted');
 await js(`window.confirm=()=>{state={...state,nodes:[]};return true;};void delNode('row-approved');state=rowFixture;render();`);
 if(!await js(`rowWrites===0`))throw new Error('stale confirmation sent a device action');
 for(const [fn,id] of [['approve','row-pending'],['delNode','row-approved'],['expireNode','row-approved'],['delKey','row-key']]){
  const before=await js(`rowWrites`);
  await js(`window.confirm=text=>{window.rowReview=text;return true;};window.pendingRow=${fn}('${id}');void ${fn}('${id}');render();`);
  if(!await js(`rowWrites===${before+1} && rowAction && Array.from(document.querySelectorAll('#nodes button,#pending button,#keys button')).every(button=>button.disabled) && rowReview.includes('network fixture')`))throw new Error('pending row action duplicated, lost target context or unlocked after render');
  await js(`(async()=>{releaseRow();await pendingRow;})()`);
  if(!await js(`!rowAction && document.querySelector('#rowActionMsg').textContent.includes('was rejected') && document.activeElement.id==='rowActionMsg'`))throw new Error('row action rejection has no focusable recovery');
 }
 // Failed sign-out must not leave an unresolved row operation permanently pending after it settles.
 await js(`window.rowAlert=alert;window.alert=()=>{};window.fetch=(input,options)=>input==='/admin/api/nodes/expire'?new Promise(resolve=>window.releaseFailedLogoutRow=()=>resolve(new Response('{}',{status:400}))):input==='/admin/api/logout'?Promise.resolve(new Response('{}',{status:503})):rowFetch(input,options);window.failedLogoutRow=expireNode('row-approved');document.querySelector('#logout').click();void 0;`);
 await until(()=>js(`!signingOut && rowAction`),'failed sign-out retained unresolved row operation');
 if(!await js(`!document.querySelector('#logoutFeedback').classList.contains('hidden') && document.querySelector('#logoutMsg').textContent.includes('Sign-out was not confirmed') && !document.querySelector('#logoutRetry').disabled`))throw new Error('failed operator sign-out has no persistent retry route');

 await cdp('Emulation.setDeviceMetricsOverride',{width:320,height:720,deviceScaleFactor:1,mobile:true});
 await js(`document.documentElement.style.fontSize='200%';document.querySelector('#logoutRetry').scrollIntoView({block:'end'})`);await shot('operator-signout-unconfirmed-320',true);
 await js(`document.querySelector('#logoutMsg').focus()`);
 await cdp('Input.dispatchKeyEvent',{type:'keyDown',key:'Tab',code:'Tab',windowsVirtualKeyCode:9});await cdp('Input.dispatchKeyEvent',{type:'keyUp',key:'Tab',code:'Tab',windowsVirtualKeyCode:9});
 if(!await js(`document.activeElement.id==='logoutRetry' && !document.activeElement.disabled && document.activeElement.getBoundingClientRect().height>=44`))throw new Error('operator sign-out retry not keyboard reachable from outcome');

 await js(`document.documentElement.style.fontSize=''`);await cdp('Emulation.clearDeviceMetricsOverride');
 await js(`window.pendingLogoutCount=0;window.fetch=(input,options)=>input==='/admin/api/logout'?(pendingLogoutCount++,new Promise(resolve=>window.releaseLogoutRetry=()=>resolve(new Response('private backend details',{status:503})))):rowFetch(input,options);document.querySelector('#logoutRetry').click();void signOut();`);
 if(!await js(`signingOut && pendingLogoutCount===1 && document.querySelector('#logoutRetry').disabled && document.querySelector('#logout').disabled && document.querySelector('#dashboardControls').disabled`))throw new Error('operator retry duplicated or left changes enabled while signing out');
 await js(`releaseLogoutRetry()`);await until(()=>js(`!signingOut && document.querySelector('#logoutMsg').textContent.includes('not confirmed')`),'operator direct retry service recovery');
 if(!await js(`!document.querySelector('#logoutMsg').textContent.includes('private backend') && !document.querySelector('#logoutRetry').disabled`))throw new Error('operator sign-out leaked backend details or stranded retry');
 await js(`(async()=>{releaseFailedLogoutRow();await failedLogoutRow;})()`);
 if(!await js(`rowAction && !document.querySelector('#rowActionInspect').classList.contains('hidden') && document.querySelector('#rowActionMsg').textContent.includes('sign-out attempt')`))throw new Error('failed sign-out left row operation without inspection route');
 await js(`window.alert=rowAlert;window.fetch=rowFetch;document.querySelector('#rowActionInspect').click()`);
 await until(()=>js(`!rowAction`),'failed-sign-out row inspected');
 await js(`state=rowFixture;render();`);
 await js(`window.fetch=()=>Promise.reject(new TypeError('fixture offline'));window.pendingRow=expireNode('row-approved');`);
 await js(`pendingRow`);
 if(!await js(`rowAction && document.querySelector('#rowActionMsg').textContent.includes('Could not confirm') && !document.querySelector('#rowActionInspect').classList.contains('hidden')`))throw new Error('uncertain row action falsely confirmed or allows repeat');
 await cdp('Emulation.setDeviceMetricsOverride',{width:390,height:844,deviceScaleFactor:1,mobile:true});
 await js(`document.querySelector('#rowActionPanel').scrollIntoView({block:'center'})`);
 await shot('operator-device-action-uncertain',true);
 await cdp('Emulation.setDeviceMetricsOverride',{width:320,height:720,deviceScaleFactor:1,mobile:true});
 await js(`document.documentElement.style.fontSize='200%';document.querySelector('#rowActionInspect').scrollIntoView({block:'center'})`);
 if(!await js(`document.documentElement.scrollWidth<=320`))throw new Error('row action recovery overflows enlarged text');
 await shot('operator-device-action-uncertain-320',true);
 await js(`document.documentElement.style.fontSize='100%'`);
 await cdp('Emulation.clearDeviceMetricsOverride');
 await js(`window.fetch=(input,options)=>input==='/admin/api/state'?Promise.resolve(new Response('{}',{status:503})):rowFetch(input,options);document.querySelector('#rowActionInspect').click()`);
 await until(()=>js(`document.querySelector('#rowActionMsg').textContent.includes('still unconfirmed')`),'failed row inspection');
 if(!await js(`rowAction && !document.querySelector('#rowActionInspect').disabled`))throw new Error('failed inspection unlocked uncertain row action');
 await js(`window.fetch=rowFetch;`);
 await js(`(async()=>{await load();})()`);
 if(!await js(`rowAction`))throw new Error('background refresh bypassed uncertain row action inspection');
 await js(`document.querySelector('#rowActionInspect').click()`);
 await until(()=>js(`!rowAction && document.querySelector('#rowActionMsg').textContent.includes('List refreshed for inspection')`),'explicit row inspection');
 await js(`window.confirm=rowConfirm;clearRowAction();`);
 await js(`state=priorRenderState;render()`);

 // Two state refreshes finish in reverse order. Older data cannot replace newer UI.
 await js(`window.stateReviewFetch=fetch;window.stateReviewBase=state;window.stateReviewReleases=[];window.fetch=(input,options)=>input==='/admin/api/state'?new Promise(resolve=>stateReviewReleases.push(data=>resolve(new Response(JSON.stringify(data),{status:200})))):stateReviewFetch(input,options);window.oldStateReview=load();window.newStateReview=load();void 0;`);
 await js(`(async()=>{stateReviewReleases[1]({...stateReviewBase,reviewMarker:'latest'});await newStateReview;stateReviewReleases[0]({...stateReviewBase,reviewMarker:'stale'});await oldStateReview;window.fetch=stateReviewFetch;})()`);
 if(!await js(`state.reviewMarker==='latest'`))throw new Error('older state refresh replaced latest dashboard');

 // An older failed read cannot mark a newer successful refresh stale.
 await js(`window.reverseFailureFetch=fetch;window.fetch=(input,options)=>input==='/admin/api/state'?new Promise((resolve,reject)=>window.rejectOlderState=reject):reverseFailureFetch(input,options);window.olderFailedState=load();void 0;`);
 await js(`(async()=>{window.fetch=reverseFailureFetch;await load();rejectOlderState(new TypeError('fixture delayed failure'));await olderFailedState;})()`);
 if(!await js(`stateFresh && !document.querySelector('#dashboardControls').disabled && document.querySelector('#stateReadFeedback').classList.contains('hidden')`))throw new Error('older failed read marked new dashboard stale');
 // A failed or malformed latest dashboard read visibly marks old data and pauses changes without losing drafts.
 await js(`window.staleFetch=fetch;window.staleState=state;window.stalePolicy=document.querySelector('#aclText').value;window.staleDirty=aclDirty;document.querySelector('#netName').value='retained refresh draft';document.querySelector('#aclText').value='[]';document.querySelector('#aclText').dispatchEvent(new Event('input'));`);
 for(const bad of ['null','{}','{"networks":{},"nodes":[],"auth_keys":[],"online_by_node":{}}','{"networks":[null],"nodes":[],"auth_keys":[],"online_by_node":{}}','{"networks":[],"nodes":[{}],"auth_keys":[],"online_by_node":{}}','{"networks":[],"nodes":[],"auth_keys":[{}],"online_by_node":{}}','{"networks":[],"nodes":[],"auth_keys":[],"online_by_node":{"example":"connected"}}']){
  await js(`(async()=>{window.fetch=(input,options)=>input==='/admin/api/state'?Promise.resolve(new Response(${JSON.stringify(bad)},{status:200})):staleFetch(input,options);await load();})()`);
  if(!await js(`state===staleState && !stateFresh && document.querySelector('#dashboardControls').disabled && !document.querySelector('#stateReadFeedback').classList.contains('hidden') && document.querySelector('#netName').value==='retained refresh draft' && document.querySelector('#aclText').value==='[]' && aclDirty`))throw new Error('malformed dashboard replaced state or discarded drafts or allowed stale changes');
 }
 await js(`(async()=>{window.fetch=(input,options)=>input==='/admin/api/state'?Promise.reject(new TypeError('fixture offline')):staleFetch(input,options);await load();})()`);
 if(!await js(`document.querySelector('#stateReadMsg').textContent.includes('out of date') && document.querySelector('#newNet button').matches(':disabled')`))throw new Error('connection failure silently retained actionable stale state');
 await js(`window.staleWrites=0;window.fetch=(input,options)=>options?.method==='POST'?(staleWrites++,Promise.resolve(new Response('{}',{status:200}))):staleFetch(input,options);`);
 await js(`(async()=>{await createFromForm('newNet','/admin/api/networks',{name:'must-not-send'});})()`);
 if(!await js(`staleWrites===0`))throw new Error('stale create state guard bypassed');
 await cdp('Emulation.setDeviceMetricsOverride',{width:320,height:720,deviceScaleFactor:1,mobile:true});
 await js(`document.documentElement.style.fontSize='200%';document.querySelector('#stateReadFeedback').scrollIntoView({block:'start'})`);
 if(!await js(`document.documentElement.scrollWidth<=320`))throw new Error('stale-read recovery overflows enlarged text');
 await shot('operator-refresh-unavailable-320',true);
 await js(`document.documentElement.style.fontSize='100%';window.fetch=staleFetch;document.querySelector('#stateReadRetry').focus();document.querySelector('#stateReadRetry').click()`);
 await until(()=>js(`stateFresh && !document.querySelector('#dashboardControls').disabled && document.querySelector('#stateReadFeedback').classList.contains('hidden') && document.activeElement.id==='overviewHeading'`),'explicit dashboard retry restores current controls/focus');
 if(!await js(`document.querySelector('#netName').value==='retained refresh draft' && document.querySelector('#aclText').value==='[]' && aclDirty`))throw new Error('successful state retry lost unsaved drafts');
 await js(`document.querySelector('#netName').value='';document.querySelector('#aclText').value=stalePolicy;aclDirty=staleDirty;`);
 await cdp('Emulation.clearDeviceMetricsOverride');
 // Create forms: explicit actions on this disposable service only.
 await js(`document.querySelector('#netName').value='   ';document.querySelector('#newNet').dispatchEvent(new Event('submit',{cancelable:true}))`);
 if(!await js(`document.querySelector('#newNetMsg').textContent==='Enter a network name.' && document.activeElement.id==='netName'`))throw new Error('blank network recovery failed');
 await js(`window.createFormFetch=fetch;window.createNetCalls=0;window.fetch=(input,options)=>input==='/admin/api/networks' && options?.method==='POST'?(createNetCalls++,new Promise(resolve=>window.rejectCreateNet=()=>resolve(new Response(JSON.stringify({error:'fixture rejected network'}),{status:400})))):createFormFetch(input,options);document.querySelector('#netName').value='fixture-create-network';document.querySelector('#newNet').requestSubmit();document.querySelector('#newNet').dispatchEvent(new Event('submit',{cancelable:true}))`);
 if(!await js(`createNetCalls===1 && document.querySelector('#netName').disabled`))throw new Error('network create repeated or editable while pending');
 await js(`rejectCreateNet()`);
 await until(()=>js(`!document.querySelector('#netName').disabled && document.querySelector('#newNetMsg').textContent.includes('Not created')`),'network rejection preserves retry');
 if(!await js(`document.querySelector('#netName').value==='fixture-create-network'`))throw new Error('network rejection lost draft');
 await js(`window.fetch=async(input,options)=>{if(input==='/admin/api/networks' && options?.method==='POST'){const response=await createFormFetch(input,options);if(!response.ok)throw new Error('fixture failed');throw new Error('fixture lost network response');}return createFormFetch(input,options);};document.querySelector('#newNet').requestSubmit()`);
 await until(()=>js(`document.querySelector('#newNetMsg').textContent.includes('Could not confirm')`),'network lost response uncertain');
 await js(`window.fetch=createFormFetch`);
 await js(`(async()=>{await load();})()`);
 if(!await js(`document.querySelector('#nets tbody').textContent.includes('fixture-create-network') && document.querySelector('#netName').disabled && document.querySelector('#newNetMsg').textContent.includes('Could not confirm')`))throw new Error('network outcome inspection or duplicate guard failed');
 await cdp('Emulation.setDeviceMetricsOverride',{width:320,height:720,deviceScaleFactor:1,mobile:true});
 await js(`document.documentElement.style.fontSize='200%';document.querySelector('#newNetMsg').scrollIntoView({block:'start'})`);
 if(!await js(`document.documentElement.scrollWidth<=320`))throw new Error('network outcome overflows enlarged text');
 await shot('network-create-uncertain-320',true);
 await js(`document.querySelector('#newNetInspect').click()`);
 await until(()=>js(`document.activeElement.id==='nets'`),'direct creation result inspection');
 if(!await js(`createStates.newNet.uncertain && document.querySelector('#netName').disabled`))throw new Error('inspection re-enabled uncertain creation');

 await cdp('Emulation.clearDeviceMetricsOverride');await js(`document.documentElement.style.fontSize='100%'`);
 await js(`document.querySelector('#keyTTL').value='1.5';document.querySelector('#newKey').dispatchEvent(new Event('submit',{cancelable:true}))`);
 if(!await js(`document.querySelector('#newKeyMsg').textContent.includes('whole number') && document.activeElement.id==='keyTTL'`))throw new Error('fractional key lifetime silently truncated');
 await js(`window.createKeyCalls=0;window.fetch=(input,options)=>input==='/admin/api/authkeys' && options?.method==='POST'?(createKeyCalls++,new Promise(resolve=>window.rejectCreateKey=()=>resolve(new Response(JSON.stringify({error:'fixture rejected key'}),{status:400})))):createFormFetch(input,options);document.querySelector('#keyTTL').value='1';document.querySelector('#keyNote').value='fixture key draft';document.querySelector('#newKey').requestSubmit();document.querySelector('#newKey').dispatchEvent(new Event('submit',{cancelable:true}))`);
 if(!await js(`createKeyCalls===1 && document.querySelector('#keyNet').disabled && document.querySelector('#keyNote').disabled`))throw new Error('key creation duplicated or target editable');
 await js(`rejectCreateKey()`);
 await until(()=>js(`!document.querySelector('#keyNet').disabled && document.querySelector('#newKeyMsg').textContent.includes('Not created')`),'key rejection retry');
 if(!await js(`document.querySelector('#keyNote').value==='fixture key draft' && document.querySelector('#keyTTL').value==='1'`))throw new Error('key rejection lost draft');
 await js(`window.fetch=createFormFetch;document.querySelector('#newKey').requestSubmit()`);
 await until(()=>js(`!document.querySelector('#keyNet').disabled && document.querySelector('#newKeyMsg').textContent.includes('Auth key created') && document.querySelector('#keys tbody').textContent.includes('fixture key draft')`),'actual key creation table outcome');
 if(!await js(`!document.querySelector('#keyNote').value && !document.querySelector('#keyTTL').value`))throw new Error('confirmed key creation did not clear submitted draft');

 // Commit a disposable key deletion, then drop its response. Inspection reads, never repeats the write.
 await js(`window.actionKey=state.auth_keys.find(key=>key.note==='fixture key draft');window.actionKeyWrites=0;window.confirm=()=>true;window.fetch=async(input,options)=>{if(input==='/admin/api/authkeys/delete'){actionKeyWrites++;const response=await createFormFetch(input,options);if(!response.ok)throw Error('fixture key delete failed');throw Error('fixture lost delete response');}return createFormFetch(input,options);};void delKey(actionKey.id);`);
 await until(()=>js(`rowAction && document.querySelector('#rowActionMsg').textContent.includes('Could not confirm')`),'committed key deletion uncertain');
 await js(`window.fetch=createFormFetch;document.querySelector('#rowActionInspect').click()`);
 await until(()=>js(`!rowAction && !(state.auth_keys||[]).some(key=>key.id===actionKey.id)`),'committed key deletion inspected');
 if(!await js(`actionKeyWrites===1`))throw new Error('inspection repeated key deletion');
 await js(`window.confirm=rowConfirm;clearRowAction();`);
 // Explicit manual grant setup: no email/approval inference, review before write.
 await js(`window.grantNet=document.querySelector('#memberNet').value;document.querySelector('#grantDetails').open=true;document.querySelector('#grantIssuer').value='https://grant-ui.example';document.querySelector('#grantSubject').value='manual-subject';document.querySelector('#grantVerified').checked=true;window.grantConfirm=window.confirm;window.confirm=()=>false;document.querySelector('#memberGrant').requestSubmit()`);
 if(!await js(`(async()=>{const list=await api('/admin/api/memberships?network_id='+encodeURIComponent(grantNet));return list.memberships.length===0;})()`))throw new Error('cancelled grant mutated membership');
 await shot('dashboard-grant-review');
 await js(`document.querySelector('#grantVerified').checked=false;document.querySelector('#memberGrant').dispatchEvent(new Event('submit',{cancelable:true}));`);
 if(!await js(`(async()=>{const list=await api('/admin/api/memberships?network_id='+encodeURIComponent(grantNet));return list.memberships.length===0;})()`))throw new Error('unchecked principal proof created a grant');
 await js(`document.querySelector('#grantVerified').checked=true;window.confirm=text=>{window.grantReview=text;return true;};document.querySelector('#memberGrant').requestSubmit()`);
 await until(()=>js(`document.querySelector('#members tbody').textContent.includes('manual-subject')`),'actual UI explicit grant');
 if(!await js(`grantReview.includes(grantNet) && grantReview.includes('https://grant-ui.example') && grantReview.includes('manual-subject') && !document.querySelector('#grantIssuer').value && !document.querySelector('#grantSubject').value && !document.querySelector('#grantVerified').checked`))throw new Error('grant review target/private cleanup wrong');
 await js(`(async()=>{window.confirm=grantConfirm;await api('/admin/api/memberships',{network_id:grantNet,issuer:'https://grant-ui.example',subject:'manual-subject',allow:false});await loadMembers();})()`);
 // A confirmation invalidated by a network change cannot create a grant.
 await js(`(async()=>{document.querySelector('#grantIssuer').value='https://grant-ui.example';document.querySelector('#grantSubject').value='stale-confirmation';document.querySelector('#grantVerified').checked=true;window.confirm=()=>{document.querySelector('#memberNet').dispatchEvent(new Event('change'));return true;};document.querySelector('#memberGrant').dispatchEvent(new Event('submit',{cancelable:true}));window.confirm=grantConfirm;const list=await api('/admin/api/memberships?network_id='+encodeURIComponent(grantNet));if(list.memberships.length || document.querySelector('#grantIssuer').value || document.querySelector('#grantSubject').value || document.querySelector('#grantVerified').checked)throw new Error('invalidated grant confirmation wrote or kept private input');})()`);
 // Pending grant cannot be duplicated or invalidated by reads/refresh; rejection preserves its draft.
 await js(`window.memberPendingFetch=fetch;window.memberWriteCount=0;window.confirm=()=>true;window.fetch=(input,options)=>input==='/admin/api/memberships' && options?.method==='POST'?(memberWriteCount++,new Promise(resolve=>window.rejectMemberWrite=()=>resolve(new Response('{}',{status:403})))):memberPendingFetch(input,options);document.querySelector('#grantIssuer').value='https://grant-ui.example';document.querySelector('#grantSubject').value='rejected-draft';document.querySelector('#grantVerified').checked=true;document.querySelector('#memberGrant').dispatchEvent(new Event('submit',{cancelable:true}));`);
 if(!await js(`document.querySelector('#memberNet').disabled && document.querySelector('#memberRead').disabled && document.querySelector('#grantIssuer').disabled && document.querySelector('#grantSubject').value==='rejected-draft'`))throw new Error('pending membership grant did not lock/preserve its target draft');
 await js(`(async()=>{document.querySelector('#memberGrant').dispatchEvent(new Event('submit',{cancelable:true}));await loadMembers();await load();})()`);
 if(!await js(`memberWriteCount===1 && document.querySelector('#memberMsg').textContent==='Adding membership...' && document.querySelector('#grantIssuer').disabled`))throw new Error('pending membership bypassed through duplicate/read/refresh');
 await js(`rejectMemberWrite()`);
 await until(()=>js(`document.querySelector('#memberMsg').textContent.includes('not accepted')`),'membership rejection recovery');
 if(!await js(`!document.querySelector('#grantIssuer').disabled && document.querySelector('#grantSubject').value==='rejected-draft' && !document.querySelector('#grantVerified').checked`))throw new Error('rejected membership lost draft or retained verification');
 await js(`window.fetch=memberPendingFetch;window.confirm=grantConfirm`);
 // Commit the real grant but drop its response. Inspect, never blindly retry.
 await js(`window.grantFetch=window.fetch;window.memberCommittedWrites=0;window.confirm=()=>true;window.fetch=async(input,options)=>{if(input==='/admin/api/memberships' && options?.method==='POST'){memberCommittedWrites++;const response=await grantFetch(input,options);if(!response.ok)throw new Error('fixture grant failed');throw new Error('fixture lost committed grant response');}return grantFetch(input,options);};document.querySelector('#grantIssuer').value='https://grant-ui.example';document.querySelector('#grantSubject').value='lost-grant-response';document.querySelector('#grantVerified').checked=true;document.querySelector('#memberGrant').dispatchEvent(new Event('submit',{cancelable:true}))`);
 await until(()=>js(`document.querySelector('#memberMsg').textContent==='Could not confirm grant. Inspect grants again before retrying.'`),'lost committed grant response kept uncertain');
 if(!await js(`document.querySelector('#memberNet').disabled && document.querySelector('#grantSubject').disabled && document.querySelector('#grantSubject').value==='lost-grant-response' && !document.querySelector('#memberRead').disabled`))throw new Error('unknown grant did not retain locked draft/read recovery');
 await js(`(async()=>{await load();window.failedInspectFetch=fetch;window.fetch=(input,options)=>String(input).startsWith('/admin/api/memberships?')?Promise.reject(new Error('fixture failed inspection')):failedInspectFetch(input,options);await loadMembers();window.fetch=failedInspectFetch;document.querySelector('#memberGrant').dispatchEvent(new Event('submit',{cancelable:true}));})()`);
 if(!await js(`memberCommittedWrites===1 && document.querySelector('#memberMsg').textContent.includes('remains unconfirmed') && document.querySelector('#grantIssuer').disabled`))throw new Error('failed inspection/background refresh unlocked unknown grant');
 await cdp('Emulation.setDeviceMetricsOverride',{width:320,height:720,deviceScaleFactor:1,mobile:true});
 await js(`document.documentElement.style.fontSize='200%';document.querySelector('#memberRead').scrollIntoView({block:'end'})`);
 await shot('membership-unconfirmed-320',true);
 await js(`document.querySelector('#memberMsg').focus()`);
 await cdp('Input.dispatchKeyEvent',{type:'keyDown',key:'Tab',code:'Tab',windowsVirtualKeyCode:9});await cdp('Input.dispatchKeyEvent',{type:'keyUp',key:'Tab',code:'Tab',windowsVirtualKeyCode:9});
 if(!await js(`document.activeElement.id==='memberRead' && !document.activeElement.disabled && document.activeElement.getBoundingClientRect().height>=44`))throw new Error('membership recovery not keyboard reachable from outcome');

 await js(`document.documentElement.style.fontSize=''`);await cdp('Emulation.clearDeviceMetricsOverride');
 await js(`window.fetch=grantFetch;window.confirm=grantConfirm;document.querySelector('#memberRead').click()`);
 await until(()=>js(`document.querySelector('#members tbody').textContent.includes('lost-grant-response')`),'actual inspection settled committed grant');
 if(!await js(`memberCommittedWrites===1 && !document.querySelector('#grantIssuer').disabled && !document.querySelector('#grantSubject').value`))throw new Error('inspection resent committed grant or retained locked draft');
 await js(`(async()=>{await api('/admin/api/memberships',{network_id:grantNet,issuer:'https://grant-ui.example',subject:'lost-grant-response',allow:false});await loadMembers();})()`);
 // A failed sign-out invalidates the pending write result but cannot remove its inspection guard.
 await js(`window.memberExitFetch=fetch;window.memberExitAlert=alert;window.alert=()=>{};window.confirm=()=>true;window.fetch=(input,options)=>input==='/admin/api/memberships' && options?.method==='POST'?new Promise(resolve=>window.releaseMemberExit=()=>resolve(new Response('{}',{status:200}))):input==='/admin/api/logout'?Promise.reject(new Error('fixture failed logout')):memberExitFetch(input,options);document.querySelector('#grantIssuer').value='https://grant-ui.example';document.querySelector('#grantSubject').value='logout-pending';document.querySelector('#grantVerified').checked=true;window.memberExitPending=document.querySelector('#memberGrant').onsubmit({preventDefault(){}});document.querySelector('#logout').click()`);
 await until(()=>js(`!signingOut && document.querySelector('#memberMsg').textContent.includes('Sign-out was not confirmed')`),'membership failed logout recovery');
 await js(`(async()=>{releaseMemberExit();await memberExitPending;window.fetch=memberExitFetch;window.alert=memberExitAlert;window.confirm=grantConfirm;})()`);
 if(!await js(`document.querySelector('#grantIssuer').disabled && !document.querySelector('#grantIssuer').value && !document.querySelector('#grantSubject').value && !document.querySelector('#memberRead').disabled`))throw new Error('failed logout lost mutation guard or restored private draft');
 await js(`document.querySelector('#memberRead').click()`);
 await until(()=>js(`!document.querySelector('#grantIssuer').disabled`),'read-only inspection after failed logout');
 // Create an explicit private grant through the actual guarded operator API.
 await js(`(async()=>{window.memberNetwork=document.querySelector('#memberNet').value;await api('/admin/api/memberships',{network_id:memberNetwork,issuer:'https://issuer.example',subject:'<img src=x onerror=alert(1)>',allow:true});document.querySelector('#memberRead').click();})()`);
 await until(()=>js(`document.querySelector('#members tbody').textContent.includes('<img src=x onerror=alert(1)>')`),'actual explicit grant rendered');
 if(!await js(`document.querySelectorAll('#members tbody tr').length===1 && !document.querySelector('#members tbody img')`))throw new Error('private grant did not render as text');
 const memberAX=await cdp('Accessibility.getFullAXTree');
 if(!memberAX.nodes.some(n=>n.role?.value==='button' && n.name?.value==='Remove grant for <img src=x onerror=alert(1)>, issuer https://issuer.example. Account membership.'))throw new Error('membership action lacks contextual accessible name');
 await shot('dashboard-memberships');
 await cdp('Emulation.setDeviceMetricsOverride',{width:390,height:844,deviceScaleFactor:1,mobile:true});
 await js(`document.querySelector('#members').scrollIntoView({block:'start'})`);
 if(!await js(`getComputedStyle(document.querySelector('#members tbody tr')).display==='block' && document.querySelectorAll('#members .record-label').length===2 && document.querySelector('#members').scrollWidth<=document.querySelector('#members').clientWidth+1`))throw new Error('membership mobile record labels/layout overflow');
 await shot('membership-record-390',true);
 await cdp('Emulation.setDeviceMetricsOverride',{width:320,height:720,deviceScaleFactor:1,mobile:true});
 await js(`document.documentElement.style.fontSize='200%';document.querySelector('#members').scrollIntoView({block:'start'})`);
 if(!await js(`document.documentElement.scrollWidth<=innerWidth && document.querySelector('#members button').getBoundingClientRect().right<=innerWidth`))throw new Error('enlarged membership action overflows');
 await shot('membership-record-320',true);
 const mobileMemberAX=await cdp('Accessibility.getFullAXTree');
 if(!mobileMemberAX.nodes.some(n=>n.role?.value==='table' && n.name?.value==='Account membership grants') || !mobileMemberAX.nodes.some(n=>n.role?.value==='columnheader' && n.name?.value==='Verified issuer'))throw new Error('membership responsive table semantics missing');
 await js(`document.documentElement.style.fontSize=''`);await cdp('Emulation.clearDeviceMetricsOverride');
 await until(()=>js(`getComputedStyle(document.querySelector('#members tbody tr')).display==='table-row'`),'membership desktop table restored');

 // Cancellation is not a write; a confirmed removal targets the listed tuple
 // through the real guarded API, and refreshing proves it disappeared.
 await js(`window.realConfirm=window.confirm;window.confirm=()=>false;document.querySelector('#members tbody button').click()`);
 if(!await js(`document.querySelectorAll('#members tbody tr').length===1`))throw new Error('cancelled revoke cleared grants');
 if(!await js(`(async()=>{const result=await api('/admin/api/memberships?network_id='+encodeURIComponent(memberNetwork));return result.memberships.length===1;})()`))throw new Error('cancelled revoke changed server membership');
 await js(`window.pendingRevokeFetch=fetch;window.pendingRevokeCount=0;window.confirm=()=>true;window.fetch=(input,options)=>input==='/admin/api/memberships' && options?.method==='POST'?(pendingRevokeCount++,new Promise(resolve=>window.rejectRevoke=()=>resolve(new Response('{}',{status:403})))):pendingRevokeFetch(input,options);window.pendingRemoveCallback=document.querySelector('#members tbody button').onclick;document.querySelector('#members tbody button').click();`);
 await js(`(async()=>{await pendingRemoveCallback();await loadMembers();await load();})()`);
 if(!await js(`pendingRevokeCount===1 && document.querySelector('#memberRead').disabled && document.querySelector('#memberMsg').textContent==='Removing membership...'`))throw new Error('pending revoke duplicated or lost feedback');
 await js(`rejectRevoke()`);await until(()=>js(`document.querySelector('#memberMsg').textContent.includes('not accepted')`),'revoke rejection recovery');
 await js(`(async()=>{window.fetch=pendingRevokeFetch;window.confirm=realConfirm;await loadMembers();})()`);
 // An unconfirmed network outcome must not claim removal succeeded. Inspect
 // again reads the actual unchanged service before the real removal below.
 await js(`(async()=>{window.revokeFetch=window.fetch;window.confirm=()=>true;window.fetch=(input,options)=>input==='/admin/api/memberships' && options?.method==='POST'?Promise.reject(new Error('fixture interrupted response')):revokeFetch(input,options);document.querySelector('#members tbody button').click();})()`);
 await until(()=>js(`document.querySelector('#memberMsg').textContent.startsWith('Could not confirm removal.') && !document.querySelector('#members tbody').textContent`),'honest unconfirmed removal state');
 await js(`window.fetch=revokeFetch;document.querySelector('#memberRead').click()`);
 await until(()=>js(`document.querySelector('#members tbody').textContent.includes('<img')`),'actual inspection retry after unconfirmed removal');
 await js(`window.confirm=text=>{window.memberConfirmation=text;return true;};document.querySelector('#members tbody button').click()`);
 await until(()=>js(`document.querySelector('#memberMsg').textContent==='No explicit grants for this network.'`),'actual confirmed membership removal');
 if(!await js(`memberConfirmation.includes('https://issuer.example') && memberConfirmation.includes('<img src=x onerror=alert(1)>') && memberConfirmation.includes('NOT disconnect VPN devices')`))throw new Error('removal confirmation omitted target/scope');
 await js(`(async()=>{window.confirm=realConfirm;await api('/admin/api/memberships',{network_id:memberNetwork,issuer:'https://issuer.example',subject:'<img src=x onerror=alert(1)>',allow:true});await loadMembers();})()`);
 // The POST can commit before its response is lost. Preserve uncertainty,
 // then let a fresh actual GET settle the result without resending the write.
 await js(`(async()=>{window.appliedFetch=window.fetch;window.confirm=()=>true;window.fetch=async(input,options)=>{if(input==='/admin/api/memberships' && options?.method==='POST'){const response=await appliedFetch(input,options);if(!response.ok)throw new Error('fixture write failed');throw new Error('fixture lost committed response');}return appliedFetch(input,options);};document.querySelector('#members tbody button').click();})()`);
 await until(()=>js(`document.querySelector('#memberMsg').textContent.startsWith('Could not confirm removal.')`),'lost committed response kept uncertain');
 await js(`window.fetch=appliedFetch;window.confirm=realConfirm;document.querySelector('#memberRead').click()`);
 await until(()=>js(`document.querySelector('#memberMsg').textContent==='No explicit grants for this network.'`),'actual GET settled committed removal');
 await js(`(async()=>{await api('/admin/api/memberships',{network_id:memberNetwork,issuer:'https://issuer.example',subject:'<img src=x onerror=alert(1)>',allow:true});await loadMembers();window.oldRemove=document.querySelector('#members tbody button').onclick;window.confirm=()=>{throw new Error('stale row reached confirmation');};clearMembers();await oldRemove();window.confirm=realConfirm;await loadMembers();})()`);
 if(!await js(`document.querySelectorAll('#members tbody tr').length===1`))throw new Error('stale row callback changed membership');
 // Changing the selection while confirmation is open invalidates the action.
 await js(`(async()=>{window.confirm=()=>{clearMembers();return true;};document.querySelector('#members tbody button').click();window.confirm=realConfirm;await loadMembers();})()`);
 if(!await js(`document.querySelectorAll('#members tbody tr').length===1`))throw new Error('confirmation scope change still removed membership');
 // Browser-local edge responses test safe failure/retry presentation; initial
 // login, grant creation and the successful inspection above use the server.
 await js(`(async()=>{window.edgeFetch=window.fetch;window.fetch=(input,options)=>String(input).startsWith('/admin/api/memberships?')?Promise.reject(new Error('private transport details')):edgeFetch(input,options);await loadMembers();window.fetch=edgeFetch;})()`);
 if(!await js(`!document.querySelector('#members tbody').textContent && document.querySelector('#memberMsg').textContent==='Could not read grants. Try again.'`))throw new Error('failed membership read retained private rows or transport text');
 await js(`document.querySelector('#memberRead').click()`);
 await until(()=>js(`document.querySelector('#members tbody').textContent.includes('<img')`),'actual retry after failed membership read');
 // Two reads of the same selection complete in reverse order. Only the most
 // recent can render, even if the earlier response was valid on arrival.
 await js(`(async()=>{window.reverseFetch=window.fetch;window.memberReleases=[];window.fetch=(input,options)=>String(input).startsWith('/admin/api/memberships?')?new Promise(resolve=>memberReleases.push(body=>resolve(new Response(JSON.stringify(body),{status:200,headers:{'Content-Type':'application/json'}})))):reverseFetch(input,options);window.firstMember=loadMembers();window.secondMember=loadMembers();memberReleases[1]({memberships:[{network_id:memberNetwork,issuer:'https://issuer.example',subject:'latest-request'}]});await secondMember;memberReleases[0]({memberships:[{network_id:memberNetwork,issuer:'https://issuer.example',subject:'stale-request'}]});await firstMember;window.fetch=reverseFetch;})()`);
 if(!await js(`document.querySelectorAll('#members tbody tr').length===1 && document.querySelector('#members tbody').textContent.includes('latest-request') && !document.querySelector('#members tbody').textContent.includes('stale-request')`))throw new Error('old same-network read replaced a newer result');
 for(const body of ['{invalid JSON','{}','null',JSON.stringify({memberships:[null]}),JSON.stringify({memberships:[{}]}),JSON.stringify({memberships:[{network_id:'wrong-network',issuer:'https://issuer.example',subject:'private-outsider'}]})]){
  await js(`(async()=>{window.badFetch=window.fetch;window.fetch=(input,options)=>String(input).startsWith('/admin/api/memberships?')?Promise.resolve(new Response(${JSON.stringify(body)},{status:200,headers:{'Content-Type':'application/json'}})):badFetch(input,options);await loadMembers();window.fetch=badFetch;})()`);
  if(!await js(`!document.querySelector('#members tbody').textContent && document.querySelector('#memberMsg').textContent==='Could not read grants. Try again.'`))throw new Error('invalid successful membership response was treated as grants');
 }
 // A second network has no grants. Switching clears old private rows immediately.
 await js(`(async()=>{window.otherNetwork=await api('/admin/api/networks',{name:'empty-membership-network'});await load();document.querySelector('#memberNet').value=otherNetwork.id;document.querySelector('#memberNet').dispatchEvent(new Event('change'));})()`);
 if(!await js(`!document.querySelector('#members tbody').textContent`))throw new Error('network switch retained previous grants');
 await js(`document.querySelector('#memberRead').click()`);
 await until(()=>js(`document.querySelector('#memberMsg').textContent==='No explicit grants for this network.'`),'actual empty network grants');
 // Hold a valid result across a network switch. It must not repaint the old network.
 await js(`(async()=>{document.querySelector('#memberNet').value=memberNetwork;document.querySelector('#memberNet').dispatchEvent(new Event('change'));window.memberSavedFetch=window.fetch;window.memberBody=await (await fetch('/admin/api/memberships?network_id='+encodeURIComponent(memberNetwork))).text();window.fetch=(input,options)=>String(input).startsWith('/admin/api/memberships?')?new Promise(resolve=>{window.releaseMember=()=>resolve(new Response(memberBody,{status:200,headers:{'Content-Type':'application/json'}}));}):memberSavedFetch(input,options);window.memberPending=loadMembers();document.querySelector('#memberNet').value=otherNetwork.id;document.querySelector('#memberNet').dispatchEvent(new Event('change'));window.releaseMember();await memberPending;window.fetch=memberSavedFetch;})()`);
 if(!await js(`!document.querySelector('#members tbody').textContent && !document.querySelector('#memberMsg').textContent && !document.querySelector('#grantIssuer').value && !document.querySelector('#grantSubject').value && !document.querySelector('#grantVerified').checked && !document.querySelector('#grantDetails').open`))throw new Error('late result crossed network selection');
 await js(`document.querySelector('#memberNet').value=memberNetwork;document.querySelector('#memberNet').dispatchEvent(new Event('change'));document.querySelector('#memberRead').click()`);
 await until(()=>js(`document.querySelector('#members tbody').textContent.includes('<img')`),'membership restored before logout');
 // Exercise actual key creation without recording or printing its credential.
 await js(`window.prompt=()=>null;document.querySelector('#keyNote').value='cleanup-fixture';document.querySelector('#keyTTL').value='1';document.querySelector('#newKey').requestSubmit()`);
 await until(()=>js(`document.querySelector('#keys tbody').textContent.includes('cleanup-fixture') && /[0-9]+[ms] left/.test(document.querySelector('#keys tbody').textContent)`),'populated unexpired key row');
 if(process.env.MNET_DASHBOARD_SHOTS){
  await js(`document.querySelectorAll('#keys .key code').forEach(cell=>cell.textContent='[fixture credential hidden]')`);
  await shot('dashboard-expiry');
 }

 if(!await js(`(()=>{const now=Date.now();return expires('',now)==='never' && expires('invalid',now)==='unknown' && expires(new Date(now).toISOString(),now)==='expired' && expires(new Date(now-1000).toISOString(),now)==='expired' && expires(new Date(now+30000).toISOString(),now)==='30s left' && expires(new Date(now+120000).toISOString(),now)==='2m left' && expires(new Date(now+7200000).toISOString(),now)==='2h left' && expires(new Date(now+172800000).toISOString(),now)==='2d left';})()`))throw new Error('expiry formatting boundary failed');
 // The status says what the device is connected to. It is this server's relay,
 // never a claim that the device or its links to other devices are healthy.
 if(!await js(`(()=>{const prior=state,net=state.networks[0].id;state={...state,nodes:[{id:'presence-a',name:'presence-a',ipv4:'100.64.0.21',network_id:net,pubkey:'fixture-public-key',approved:true,endpoints:null},{id:'presence-b',name:'presence-b',ipv4:'100.64.0.22',network_id:net,pubkey:'fixture-public-key',approved:true,endpoints:null}],online_by_node:{'presence-a':true}};render();const badges=Array.from(document.querySelectorAll('#nodes tbody .badge'),b=>b.textContent),facts=document.querySelector('#nodes tbody').textContent;state=prior;render();return badges.join()==='Connected to server,Not connected to server' && facts.includes('Relay connection') && !/online|offline|healthy/i.test(facts);})()`))throw new Error('presence label implies whole-device health');
 const cookies=(await cdp('Network.getCookies',{urls:[base]})).cookies;const token=cookies.find(c=>c.name==='mnet_admin')?.value;if(!token)throw new Error('session cookie missing');
 // Key creation can commit even if only its response is lost.
 await js(`window.keyLostFetch=fetch;window.fetch=async(input,options)=>{if(input==='/admin/api/authkeys' && options?.method==='POST'){const response=await keyLostFetch(input,options);if(!response.ok)throw new Error('fixture key creation failed');throw new Error('fixture dropped key response');}return keyLostFetch(input,options);};document.querySelector('#keyNote').value='lost-key-fixture';document.querySelector('#keyTTL').value='1';document.querySelector('#newKey').requestSubmit()`);
 await until(()=>js(`document.querySelector('#newKeyMsg').textContent.includes('Could not confirm')`),'lost key creation response honest');
 await js(`window.fetch=keyLostFetch`);await js(`(async()=>{await load();})()`);
 if(!await js(`document.querySelector('#keys tbody').textContent.includes('lost-key-fixture') && document.querySelector('#keyNet').disabled && document.querySelector('#newKeyMsg').textContent.includes('Could not confirm')`))throw new Error('key create inspection bypassed uncertain duplicate guard');
 // A device/key action completion must not restore private feedback after logout.
 await js(`window.rowLogoutFetch=window.fetch;window.rowLogoutKey=state.auth_keys.find(key=>key.note==='lost-key-fixture');window.confirm=()=>true;window.fetch=(input,options)=>input==='/admin/api/authkeys/delete'?new Promise(resolve=>window.releaseRowLogout=()=>resolve(new Response('{}',{status:200}))):rowLogoutFetch(input,options);window.rowLogoutPending=delKey(rowLogoutKey.id);void 0;`);
 if(!await js(`rowAction && document.querySelector('#keys button').disabled`))throw new Error('row logout fixture not pending');
 // A late policy save result cannot restore editor state after logout.
 await js(`window.policyLogoutFetch=window.fetch;window.fetch=(input,options)=>input==='/admin/api/acl' && options?.method==='PUT'?new Promise(resolve=>window.releaseLogoutPolicy=()=>resolve(new Response('{"status":"saved"}',{status:200}))):policyLogoutFetch(input,options);document.querySelector('#aclSave').click()`);
 if(!await js(`aclSaving && document.querySelector('#aclSave').disabled`))throw new Error('policy logout fixture not pending');
 // Hold a valid membership response across logout as well as the state refresh.
 await js(`(async()=>{window.memberLogoutFetch=window.fetch;window.fetch=(input,options)=>String(input).startsWith('/admin/api/memberships?')?new Promise(resolve=>{window.releaseMemberLogout=()=>resolve(new Response(memberBody,{status:200,headers:{'Content-Type':'application/json'}}));}):memberLogoutFetch(input,options);window.memberLogoutPending=loadMembers();})()`);
 // Capture a valid old state response and hold a refresh after logout starts.
 await js(`(async()=>{window.savedFetch=window.fetch;window.heldResponse=await (await savedFetch('/admin/api/state')).text();window.releaseHeld=null;window.fetch=(input,options)=>input==='/admin/api/state'?new Promise(resolve=>{window.releaseHeld=()=>resolve(new Response(heldResponse,{status:200,headers:{'Content-Type':'application/json'}}));}):savedFetch(input,options);window.pendingRefresh=load();})()`);
 await js(`window.finalLogoutFetch=fetch;window.finalLogoutDropped=false;window.fetch=async(input,options)=>{if(input==='/admin/api/logout' && !finalLogoutDropped){finalLogoutDropped=true;const response=await finalLogoutFetch(input,options);if(!response.ok)throw new Error('fixture logout commit failed');throw new Error('fixture lost committed signout response');}return finalLogoutFetch(input,options);}`);
 await js(`document.querySelector('#grantIssuer').value='https://private-draft.example';document.querySelector('#grantSubject').value='private-draft-subject';document.querySelector('#grantVerified').checked=true;document.querySelector('#grantDetails').open=true;document.querySelector('#logout').click()`);
 await until(()=>js(`!signingOut && document.querySelector('#logoutMsg').textContent.includes('not confirmed')`),'lost committed logout remains unconfirmed');
 await js(`document.querySelector('#logoutRetry').click()`);
 await until(()=>js(`document.querySelector('#loginMsg').textContent==='This session is no longer active.'`),'logout retry confirms inactive session');
 if(!await js(`document.querySelector('#logoutFeedback').classList.contains('hidden') && !document.querySelector('#logoutMsg').textContent`))throw new Error('confirmed retry retained stale sign-out warning');

 await js(`(async()=>{window.releaseHeld();await window.pendingRefresh;window.fetch=window.savedFetch;window.releaseMemberLogout();await window.memberLogoutPending;window.fetch=memberLogoutFetch;})()`);
 if(!await js(`state===null && getComputedStyle(document.querySelector('#app')).display==='none' && getComputedStyle(document.querySelector('#logout')).display==='none' && !document.querySelector('#nets tbody').textContent && !document.querySelector('#keys tbody').textContent && !document.querySelector('#keyNet').textContent && !document.querySelector('#memberNet').textContent && !document.querySelector('#members tbody').textContent && !document.querySelector('#memberMsg').textContent && !document.querySelector('#grantIssuer').value && !document.querySelector('#grantSubject').value && !document.querySelector('#grantVerified').checked && !document.querySelector('#grantDetails').open`))throw new Error('late refresh restored private dashboard state');
 await js(`(async()=>{releaseRowLogout();await rowLogoutPending;})()`);
 if(!await js(`!rowAction && document.querySelector('#rowActionPanel').classList.contains('hidden') && !document.querySelector('#rowActionMsg').textContent`))throw new Error('late row action restored private feedback after logout');
 await js(`releaseLogoutPolicy()`);
 await until(()=>js(`!aclSaving`),'policy state invalidated at logout');
 if(!await js(`!document.querySelector('#aclText').value && !document.querySelector('#aclMsg').textContent && document.querySelector('#aclText').disabled && document.querySelector('#aclSave').disabled`))throw new Error('late policy save repainted signed-out UI');
 if(!await js(`!document.querySelector('#newNetMsg').textContent && !document.querySelector('#newKeyMsg').textContent && !document.querySelector('#netName').value && !document.querySelector('#keyNote').value && !document.querySelector('#keyTTL').value && !createStates.newNet.uncertain && !createStates.newKey.uncertain`))throw new Error('create drafts/outcome leaked across sign-out');
 const replay=await fetch(base+'/admin/api/state',{headers:{Cookie:'mnet_admin='+token}});if(replay.status!==401)throw new Error('logged-out cookie replay accepted');
 const remaining=(await cdp('Network.getCookies',{urls:[base]})).cookies;if(remaining.some(c=>c.name==='mnet_admin'))throw new Error('logout cookie not cleared');
 if(!await js(`document.activeElement.id==='pw'`))throw new Error('sign-out did not restore login keyboard focus');
 await shot('dashboard-signed-out');
 await js(`window.fetch=initialStateFetch;document.querySelector('#pw').value='local-browser-fixture';document.querySelector('#loginBtn').click()`);
 await until(()=>js(`!document.querySelector('#app').classList.contains('hidden')`),'fresh login after logout retry');
 await js(`document.querySelector('#logout').click()`);await until(()=>js(`document.querySelector('#loginMsg').textContent==='Signed out.'`),'normal confirmed signout');
 if(!await js(`document.querySelector('#logoutFeedback').classList.contains('hidden') && document.activeElement.id==='pw'`))throw new Error('normal operator sign-out kept warning or lost focus');

 await cdp('Emulation.setEmulatedMedia',{features:[{name:'prefers-color-scheme',value:'dark'}]});
 if(!await js(`matchMedia('(prefers-color-scheme: dark)').matches && getComputedStyle(document.documentElement).colorScheme==='light' && getComputedStyle(document.body).color==='rgb(29, 29, 31)' && getComputedStyle(document.querySelector('#pw')).backgroundColor==='rgb(255, 255, 255)'`))throw new Error('supported light palette changed under dark system preference');
 await cdp('Emulation.setDeviceMetricsOverride',{width:390,height:844,deviceScaleFactor:1,mobile:true});
 await js(`document.querySelector('#pw').scrollIntoView({block:'center'})`);
 await shot('operator-system-dark-light-ui',true);
 await cdp('Emulation.setEmulatedMedia',{features:[{name:'forced-colors',value:'active'}]});
 if(!await js(`matchMedia('(forced-colors: active)').matches`))throw new Error('forced colors emulation not active');
 if(!await js(`getComputedStyle(document.querySelector('#loginBtn')).borderTopStyle==='solid' && parseFloat(getComputedStyle(document.querySelector('#loginBtn')).borderTopWidth)>=1`))throw new Error('forced-colors action boundary missing');
 await shot('operator-forced-colors',true);

 await cdp('Emulation.setEmulatedMedia',{features:[]});
 await cdp('Emulation.clearDeviceMetricsOverride');

 // The public request page guides operators, but does not assert unverified live state.
 await cdp('Page.navigate',{url:base+'/join/approve?node_id=fixture-device-request'});
 await until(()=>js(`document.querySelector('h1')?.textContent==='Review a device request'`),'device request guidance');
 if(!await js(`document.querySelector('code').textContent==='fixture-device-request' && document.querySelector('a.button').getAttribute('href')==='/admin#pending-fixture-device-request' && document.body.textContent.includes('does not check')`))throw new Error('device request changed scope or target');
 await shot('approval-request');
 await cdp('Emulation.setDeviceMetricsOverride',{width:320,height:720,deviceScaleFactor:1,mobile:true});
 await js(`document.documentElement.style.fontSize='200%'`);
 if(!await js(`document.documentElement.scrollWidth<=320`))throw new Error('device request overflows enlarged text');
 await shot('approval-request-320-large');
 await js(`document.querySelector('a.button').scrollIntoView({block:'center'})`);
 await shot('approval-request-320-action',true);
 await cdp('Emulation.clearDeviceMetricsOverride');
 await js(`document.querySelector('a.button').click()`);
 await until(()=>js(`document.querySelector('#loginBtn') && getComputedStyle(document.querySelector('#app')).display==='none'`),'request link still requires operator sign-in');
 const literalID='<img src=x onerror="window.injected=true"> & # ? /';
 await cdp('Page.navigate',{url:base+'/join/approve?node_id='+encodeURIComponent(literalID)});
 await until(()=>js(`document.querySelector('code')`),'literal request ID');
 if(!await js(`!document.querySelector('img') && !window.injected && document.querySelector('code').textContent===${JSON.stringify(literalID)} && decodeURIComponent(new URL(document.querySelector('a.button').href).hash.slice(1))===${JSON.stringify('pending-'+literalID)}`))throw new Error('device request parsed ID as markup or changed fragment');
 await cdp('Page.navigate',{url:base+'/join/approve'});
 await until(()=>js(`document.querySelector('code')?.textContent==='Not supplied'`),'missing device ID');
 if(!await js(`document.querySelector('a.button').getAttribute('href')==='/admin'`))throw new Error('missing device ID fabricated target');

 // The approval link printed by a waiting client must land on that request.
 // The row is rendered after the page loads, so the browser's own fragment
 // scroll cannot find it. Several earlier requests push it below the fold.
 const requested=[];
 for(const name of ['fixture-earlier-a','fixture-earlier-b','fixture-earlier-c','fixture-requested']){
  const joined=await fetch(base+'/api/join',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({network:'fixture',name,pubkey:Buffer.from(name.padEnd(32,'.')).toString('base64')})});
  if(!joined.ok)throw new Error('fixture join failed');
  requested.push((await joined.json()).node_id);
 }
 const requestedID=requested.at(-1);
 await cdp('Emulation.setDeviceMetricsOverride',{width:360,height:640,deviceScaleFactor:1,mobile:true});
 await cdp('Page.navigate',{url:base+'/join/approve?node_id='+encodeURIComponent(requestedID)});
 await until(()=>js(`document.querySelector('a.button')?.getAttribute('href')===${JSON.stringify('/admin#pending-'+requestedID)}`),'real request link');
 await js(`document.querySelector('a.button').click()`);
 await until(()=>js(`document.querySelector('#loginBtn') && getComputedStyle(document.querySelector('#login')).display!=='none'`),'request link sign-in');
 await js(`document.querySelector('#pw').value='local-browser-fixture';document.querySelector('#loginBtn').click()`);
 await until(()=>js(`!document.querySelector('#app').classList.contains('hidden') && !!document.getElementById(${JSON.stringify('pending-'+requestedID)})`),'requested device listed after sign-in');
 const revealed=await js(`(()=>{const row=document.getElementById(${JSON.stringify('pending-'+requestedID)}),r=row.getBoundingClientRect();return {top:Math.round(r.top),bottom:Math.round(r.bottom),height:innerHeight,focus:document.activeElement.getAttribute('aria-label')||document.activeElement.id||document.activeElement.tagName,inRow:row.contains(document.activeElement)};})()`);
 if(!(revealed.top>=0 && revealed.top<revealed.height && revealed.inRow && revealed.focus.startsWith('Approve fixture-requested')))throw new Error('approval link did not reveal the requested device: '+JSON.stringify(revealed));
 // Rows show no node ID, so the linked request must be visibly marked.
 const marked=`(()=>{const rows=Array.from(document.querySelectorAll('#pending tbody tr')).filter(row=>getComputedStyle(row).outlineStyle==='solid' && parseFloat(getComputedStyle(row).outlineWidth)>=2);return rows.length===1 && rows[0].id===${JSON.stringify('pending-'+requestedID)};})()`;
 if(!await js(marked))throw new Error('linked request is not distinguishable from other pending devices');
 await shot('approval-link-revealed-360',true);
 await js(`(async()=>{await load();})()`);
 if(!await js(`document.getElementById(${JSON.stringify('pending-'+requestedID)}).contains(document.activeElement)`))throw new Error('refresh dropped focus from the requested device');
 if(!await js(marked))throw new Error('refresh dropped the linked request marker');
 if(await js(`document.querySelector('#advancedSettings').open`))throw new Error('approval link opened Advanced settings');
 await js(`document.querySelector('#advancedSettings').open=true;window.scrollTo(0,0);document.querySelector('#netName').focus({preventScroll:true});window.requestScroll=scrollY;`);
 if(!await js(`(async()=>{await load();return scrollY===requestScroll && document.activeElement.id==='netName';})()`))throw new Error('later refresh scrolled back to the requested device');
 await cdp('Emulation.clearDeviceMetricsOverride');

 // "Deny" must be confirmed and reported as a denial, in the words of its button.
 await js(`window.denyConfirm=confirm;window.denyPrompts=[];confirm=message=>{denyPrompts.push(message);return false;};document.querySelector('#pending tbody tr button.danger').click()`);
 if(!await js(`denyPrompts.length===1 && denyPrompts[0].startsWith('Deny device?') && denyPrompts[0].includes('fixture-earlier-a') && denyPrompts[0].includes('pending request') && !denyPrompts[0].includes('Remove device')`))throw new Error('Deny is confirmed in other words than its button: '+await js(`JSON.stringify(denyPrompts)`));
 if(!await js(`state.nodes.some(node=>node.name==='fixture-earlier-a')`))throw new Error('cancelled deny changed the request');
 await js(`window.denyFetch=fetch;window.denyPaths=[];fetch=(input,options)=>{if(options?.method==='POST')denyPaths.push(input);return denyFetch(input,options);};confirm=()=>true;document.querySelector('#pending tbody tr button.danger').click()`);
 await until(()=>js(`document.querySelector('#rowActionMsg').textContent.startsWith('Deny device request completed.')`),'deny outcome reported as a denial');
 if(!await js(`denyPaths.length===1 && denyPaths[0]==='/admin/api/nodes/deny' && !state.nodes.some(node=>node.name==='fixture-earlier-a') && state.nodes.some(node=>node.name==='fixture-requested')`))throw new Error('deny did not remove exactly the reviewed request');
 await js(`fetch=denyFetch;confirm=denyConfirm`);

 // Phone-width tap targets: section links, the grant disclosure and checkbox labels.
 await cdp('Emulation.setDeviceMetricsOverride',{width:360,height:800,deviceScaleFactor:1,mobile:true});
 await js(`document.querySelector('#advancedSettings').open=true;document.querySelector('#grantDetails').open=true`);
 const shortTargets=await js(`JSON.stringify(Array.from(document.querySelectorAll('.admin-nav a,#advancedSettings>summary,#grantDetails summary,#keyReusable,#grantVerified')).map(el=>el.matches('input')?el.closest('label'):el).map(el=>({target:el.textContent.trim().slice(0,28),height:Math.round(el.getBoundingClientRect().height)})).filter(target=>target.height<44))`);
 if(shortTargets!=='[]')throw new Error('phone tap targets under 44px: '+shortTargets);
 if(!await js(`document.documentElement.scrollWidth<=360 && Array.from(document.querySelectorAll('.admin-nav a')).every(a=>a.getBoundingClientRect().right<=360)`))throw new Error('section links overflow the phone viewport');
 await js(`document.querySelector('.admin-nav').scrollIntoView({block:'start'})`);
 await shot('operator-tap-targets-360',true);
 await js(`document.querySelector('#grantDetails').scrollIntoView({block:'center'})`);
 await shot('operator-grant-tap-targets-360',true);
 await js(`document.querySelector('#grantDetails').open=false;window.scrollTo(0,0)`);
 await cdp('Emulation.clearDeviceMetricsOverride');

 // A real server rejection of a network name must say what a valid name is.
 await js(`document.querySelector('#netName').value='My Home Network';document.querySelector('#newNet').requestSubmit()`);
 await until(()=>js(`!document.querySelector('#netName').disabled && document.querySelector('#newNetMsg').textContent.startsWith('Not created')`),'real invalid network name rejected');
 if(!await js(`(()=>{const text=document.querySelector('#newNetMsg').textContent;return /letters, digits/i.test(text) && /hyphens/i.test(text) && /32/.test(text) && /no spaces/i.test(text) && document.querySelector('#netName').value==='My Home Network' && !state.networks.some(network=>network.name.includes('home'));})()`))throw new Error('rejected network name gives no guidance: '+await js(`document.querySelector('#newNetMsg').textContent`));
 await js(`document.querySelector('#netName').value='';document.querySelector('#newNetMsg').textContent=''`);

 // The sticky stale-data notice must not bury the dashboard at enlarged text
 // on a short phone screen; its retry action must stay reachable.
 await js(`window.stickyFetch=fetch;fetch=(input,options)=>input==='/admin/api/state'?Promise.resolve(new Response('{}',{status:503})):stickyFetch(input,options);document.querySelector('#refresh').click()`);
 await until(()=>js(`!document.querySelector('#stateReadFeedback').classList.contains('hidden') && document.querySelector('#stateReadMsg').textContent.includes('out of date')`),'stale notice shown');
 await cdp('Emulation.setDeviceMetricsOverride',{width:320,height:658,deviceScaleFactor:1,mobile:true});
 await js(`document.documentElement.style.fontSize='200%';document.querySelector('#deviceSection').scrollIntoView({block:'start'})`);
 const sticky=await js(`(()=>{const r=document.querySelector('#stateReadFeedback').getBoundingClientRect();return {top:Math.round(r.top),height:Math.round(r.height),viewport:innerHeight};})()`);
 if(!(sticky.top<=1 && sticky.height>0 && sticky.height<=sticky.viewport/2))throw new Error('sticky stale notice covers the enlarged phone view: '+JSON.stringify(sticky));
 await shot('operator-stale-notice-320-large',true);
 await js(`document.querySelector('#stateReadRetry').focus()`);
 if(!await js(`(()=>{const b=document.querySelector('#stateReadRetry').getBoundingClientRect(),n=document.querySelector('#stateReadFeedback').getBoundingClientRect();return document.activeElement.id==='stateReadRetry' && b.top>=n.top && b.bottom<=n.bottom+1 && b.bottom<=innerHeight;})()`))throw new Error('retry action is clipped inside the stale notice');
 await js(`document.documentElement.style.fontSize='';fetch=stickyFetch;document.querySelector('#stateReadRetry').click()`);
 await until(()=>js(`stateFresh && document.querySelector('#stateReadFeedback').classList.contains('hidden')`),'stale notice cleared by retry');
 await cdp('Emulation.clearDeviceMetricsOverride');
 await js(`window.scrollTo(0,0)`);

 // A session that ends while the dashboard is open (expiry, restart, sign-out
 // elsewhere) must say why the sign-in form replaced the operator's work.
 if(!await js(`!!state && !document.querySelector('#app').classList.contains('hidden')`))throw new Error('session-end fixture is not signed in');
 await js(`document.querySelector('#addDeviceBtn').click()`);
 await until(()=>js(`!!document.querySelector('#inviteLink').value && !!document.querySelector('#inviteQR svg')`),'invite on screen before the session ends');
 await cdp('Network.deleteCookies',{name:'mnet_admin',url:base});
 await js(`document.querySelector('#loginMsg').textContent='';document.querySelector('#refresh').click()`);
 await until(()=>js(`getComputedStyle(document.querySelector('#login')).display!=='none' && document.querySelector('#app').classList.contains('hidden')`),'ended session returns to sign-in');
 if(!await js(`/session ended/i.test(document.querySelector('#loginMsg').textContent) && /sign in again/i.test(document.querySelector('#loginMsg').textContent) && document.activeElement.id==='pw' && state===null`))throw new Error('ended session returned to sign-in without explanation: '+JSON.stringify(await js(`document.querySelector('#loginMsg').textContent`)));
 if(!await js(`!document.querySelector('#inviteLink').value && !document.querySelector('#inviteQR').children.length && !document.querySelector('#inviteCopyMsg').textContent`))throw new Error('ended session left an invite link or QR code in the page');
 await cdp('Emulation.setDeviceMetricsOverride',{width:360,height:640,deviceScaleFactor:1,mobile:true});
 await shot('operator-session-ended-360',true);
 await cdp('Emulation.clearDeviceMetricsOverride');
 // Synthetic 401: the real limiter budget is left for the sign-ins above.
 await js(`window.endedFetch=fetch;fetch=(input,options)=>input==='/admin/api/login'?Promise.resolve(new Response(JSON.stringify({error:'wrong password'}),{status:401})):endedFetch(input,options);document.querySelector('#pw').value='incorrect-fixture';document.querySelector('#loginBtn').click()`);
 await until(()=>js(`!document.querySelector('#loginBtn').disabled && document.querySelector('#loginMsg').textContent==='Password was not accepted. Try again.'`),'rejected password replaces the session-ended notice');
 await js(`fetch=endedFetch`);

 // Second disposable control service with a two-request approval queue and
 // no network at start. The first one above keeps the default limits.
 const secondPort=await port(),secondBase='http://127.0.0.1:'+secondPort;
 second=spawn(binary,['-listen','127.0.0.1:'+secondPort,'-base-url',secondBase,'-data',join(dir,'second','state.json'),'-admin-password','local-browser-fixture','-max-pending-per-network','2','-pending-max-age','48h'],{stdio:'ignore'});
 await until(async()=> (await fetch(secondBase+'/healthz')).ok,'second control ready');
 // A mistyped address must be a readable page with a working way back at
 // phone sizes, and the dashboard address with a trailing slash must reach
 // the dashboard instead of a bare "404 page not found".
 await cdp('Page.navigate',{url:secondBase+'/admin/devices'});
 await until(()=>js(`document.querySelector('h1')?.textContent==='Page not found'`),'readable not-found page');
 if(await js(`document.body.textContent.includes('devices') && !document.body.textContent.includes('approved devices')`)||await js(`/404 page not found/.test(document.body.textContent)`))throw new Error('not-found page repeats the address or is the bare default');
 for(const [width,height,scale] of [[360,800,''],[412,915,''],[320,720,'200%']]){
  await cdp('Emulation.setDeviceMetricsOverride',{width,height,deviceScaleFactor:1,mobile:true});
  await js(`document.documentElement.style.fontSize=${JSON.stringify(scale)};window.scrollTo(0,0)`);
  const lost=await js(`(()=>{const links=Array.from(document.querySelectorAll('main a')).map(a=>{const r=a.getBoundingClientRect();return {href:a.getAttribute('href'),left:Math.round(r.left),right:Math.round(r.right),height:Math.round(r.height)};});return {page:document.documentElement.scrollWidth,links};})()`);
  if(!(lost.page<=width && lost.links.length===3 && lost.links.every(link=>link.left>=0 && link.right<=width && link.height>=44)))throw new Error('not-found page does not fit '+width+'px'+(scale?' at '+scale+' text':'')+': '+JSON.stringify(lost));
  await shot('not-found-'+width+(scale?'-large':''),true);
 }
 await cdp('Emulation.clearDeviceMetricsOverride');
 await js(`document.documentElement.style.fontSize='';document.querySelector('a.button').click()`);
 await until(()=>js(`location.pathname==='/' && document.querySelector('.brand')?.textContent.includes('Mnet')`),'not-found page leads back to the landing page');
 await cdp('Page.navigate',{url:secondBase+'/admin/'});
 await until(()=>js(`location.pathname==='/admin' && document.querySelector('#login') && getComputedStyle(document.querySelector('#login')).display!=='none'`),'second fixture sign-in from /admin/');
 await js(`document.querySelector('#pw').value='local-browser-fixture';document.querySelector('#loginBtn').click()`);
 await until(()=>js(`!document.querySelector('#app').classList.contains('hidden') && stateFresh`),'second fixture signed in');

 // First run without a default network: the page starts with one step, a
 // name already filled in and one button, and Add a device follows at once.
 // Every other control that depends on a network is disabled with its
 // reason in visible text, and no select is an empty box.
 const emptyState=`(()=>{
  const visible=node=>!!node && getComputedStyle(node).display!=='none' && node.getBoundingClientRect().height>0;
  const start=document.querySelector('#noNetworks'),problems=[];
  if(!visible(start) || !/no network/i.test(start.textContent) || !/create/i.test(start.textContent))problems.push('no empty-state explanation');
  if(Array.from(document.querySelectorAll('#dashboardControls section')).find(visible)!==start)problems.push('first-run step is not the first thing on the page');
  const name=document.querySelector('#firstNetName'),actions=Array.from(start.querySelectorAll('button,a')).filter(visible);
  if(!name || name.value!=='home' || !/name/i.test(name.labels[0]?.textContent||'') || name.disabled)problems.push('network name is not a labelled field prefilled with home');
  if(actions.length!==1 || actions[0].id!=='noNetworksGo' || actions[0].textContent!=='Create network' || actions[0].disabled || getComputedStyle(actions[0]).backgroundColor!=='rgb(0, 102, 204)')problems.push('first run does not offer exactly one primary button: '+actions.map(a=>a.textContent).join('/'));
  if(visible(document.querySelector('#addDeviceSection')))problems.push('Add a device is offered with no network to add to');
  for(const id of ['keyNet','aclNet','memberNet']){const select=document.getElementById(id);if(!select.disabled || select.options.length!==1 || select.selectedOptions[0].textContent!=='No networks yet')problems.push(id+' is an empty or enabled box');}
  for(const [control,message] of [['#newKey button','#newKeyMsg'],['#aclReload','#aclMsg'],['#aclSave','#aclMsg'],['#aclText','#aclMsg'],['#memberRead','#memberMsg'],['#memberGrant button','#memberMsg']]){
   if(!document.querySelector(control).disabled)problems.push(control+' is enabled with no network');
   const reason=document.querySelector(message);if(!visible(reason) || !/Create a network first/.test(reason.textContent))problems.push(control+' gives no visible reason');
  }
  if(document.querySelector('#netName').disabled || document.querySelector('#newNet button').disabled)problems.push('network creation is disabled');
  return problems;
 })()`;
 if(await js(`document.querySelector('#advancedSettings').open`))throw new Error('Advanced settings is open on a fresh first run');
 // With no network yet, Add a device and Devices have nothing to show. Their
 // chips must not be dead: both lead to the one step that comes first.
 for(const chip of ['#addDeviceSection','#deviceSection']){
  await js(`document.querySelector('#refresh').focus()`);
  await realClick('.admin-nav a[href="'+chip+'"]');
  await until(()=>js(`document.activeElement===document.querySelector('#firstNetName') && document.querySelector('#noNetworks').getBoundingClientRect().top<innerHeight`),'first-run chip '+chip+' leads to naming the network');
  if(await js(`document.querySelector('#advancedSettings').open`))throw new Error('first-run chip '+chip+' opened Advanced settings');
 }
 await js(`document.querySelector('#advancedSettings').open=true`);
 const emptyProblems=await js(emptyState);
 if(emptyProblems.length)throw new Error('zero-network dashboard is unexplained: '+emptyProblems.join('; '));
 for(const [width,height,scale] of [[360,800,''],[412,915,''],[320,720,'200%']]){
  await cdp('Emulation.setDeviceMetricsOverride',{width,height,deviceScaleFactor:1,mobile:true});
  await js(`document.documentElement.style.fontSize=${JSON.stringify(scale)};document.querySelector('#noNetworks').scrollIntoView({block:'start'})`);
  const fit=await js(`(()=>{const b=document.querySelector('#noNetworksGo').getBoundingClientRect(),f=document.querySelector('#firstNetName').getBoundingClientRect();return {page:document.documentElement.scrollWidth,left:Math.round(b.left),right:Math.round(b.right),height:Math.round(b.height),field:{left:Math.round(f.left),right:Math.round(f.right),height:Math.round(f.height)},selects:['keyNet','aclNet','memberNet'].map(id=>Math.round(document.getElementById(id).getBoundingClientRect().right))};})()`);
  if(!(fit.page<=width && fit.left>=0 && fit.right<=width && fit.height>=44 && fit.field.left>=0 && fit.field.right<=width && fit.field.height>=44 && fit.selects.every(right=>right<=width)))throw new Error('zero-network dashboard does not fit '+width+'px'+(scale?' at '+scale+' text':'')+': '+JSON.stringify(fit));
  // The first-run picture is the view an owner gets: Advanced settings folded.
  await js(`document.querySelector('#advancedSettings').open=false;window.scrollTo(0,0)`);
  const folded=await js(`({page:document.documentElement.scrollWidth,buttons:Array.from(document.querySelectorAll('#dashboardControls button')).filter(b=>b.checkVisibility()).map(b=>b.textContent)})`);
  if(!(folded.page<=width && folded.buttons.join()==='Create network'))throw new Error('first run at '+width+'px'+(scale?' at '+scale+' text':'')+' is not one step: '+JSON.stringify(folded));
  await shot('dashboard-simple-first-run-'+width+(scale?'-large':''));
  await js(`document.querySelector('#advancedSettings').open=true;document.querySelector('#policySection').scrollIntoView({block:'start'})`);
  await shot('dashboard-no-networks-policy-'+width+(scale?'-large':''),true);
  // With no network there are no devices to list, so the card is not shown.
  if(!scale && await js(`document.querySelector('#deviceSection').getBoundingClientRect().height>0`))throw new Error('device list shown with no network at '+width+'px');
 }
 await cdp('Emulation.clearDeviceMetricsOverride');
 await js(`document.documentElement.style.fontSize='';window.scrollTo(0,0)`);

 // Refresh with unchanged data must still confirm that it happened, in text
 // a screen reader announces. The 10-second background refresh stays silent.
 if(await js(`document.querySelector('#refreshMsg').textContent`))throw new Error('refresh confirmation shown before any refresh');
 await js(`window.beforeRefresh=JSON.stringify(state.networks);document.querySelector('#refresh').click()`);
 await until(()=>js(`/^Dashboard refreshed at \\d/.test(document.querySelector('#refreshMsg').textContent)`),'manual refresh confirmed');
 if(!await js(`(()=>{const m=document.querySelector('#refreshMsg'),r=m.getBoundingClientRect();return m.getAttribute('aria-live')==='polite' && m.getAttribute('role')==='status' && r.height>0 && r.width>0 && getComputedStyle(m).visibility==='visible' && JSON.stringify(state.networks)===beforeRefresh;})()`))throw new Error('refresh confirmation is not a visible polite live region');
 await js(`window.refreshNote=document.querySelector('#refreshMsg').firstChild;(async()=>{await load();})()`);
 await until(()=>js(`stateFresh`),'background refresh');
 if(!await js(`document.querySelector('#refreshMsg').firstChild===refreshNote`))throw new Error('background refresh rewrote the refresh confirmation');
 await cdp('Emulation.setDeviceMetricsOverride',{width:320,height:720,deviceScaleFactor:1,mobile:true});
 await js(`document.documentElement.style.fontSize='200%';window.scrollTo(0,0)`);
 if(!await js(`document.documentElement.scrollWidth<=320 && document.querySelector('#refreshMsg').getBoundingClientRect().right<=320`))throw new Error('refresh confirmation overflows enlarged phone text');
 await shot('dashboard-refresh-confirmed-320-large',true);
 await cdp('Emulation.clearDeviceMetricsOverride');
 await js(`document.documentElement.style.fontSize=''`);
 // A failed refresh must not leave a stale "refreshed" claim on screen.
 await js(`window.refreshFetch=fetch;fetch=(input,options)=>input==='/admin/api/state'?Promise.resolve(new Response('{}',{status:503})):refreshFetch(input,options);document.querySelector('#refresh').click()`);
 await until(()=>js(`!document.querySelector('#stateReadFeedback').classList.contains('hidden')`),'failed manual refresh reported');
 if(await js(`document.querySelector('#refreshMsg').textContent`))throw new Error('failed refresh left a refreshed confirmation');
 await js(`fetch=refreshFetch;document.querySelector('#stateReadRetry').click()`);
 await until(()=>js(`stateFresh && document.querySelector('#stateReadFeedback').classList.contains('hidden')`),'refresh recovered');

 // A name the server refuses says what a valid name is and keeps what was typed.
 await js(`window.scrollTo(0,0);document.querySelector('#firstNetName').value='   ';document.querySelector('#firstNet').requestSubmit()`);
 if(!await js(`document.querySelector('#firstNetMsg').textContent==='Enter a network name.' && document.activeElement.id==='firstNetName'`))throw new Error('blank first network name not recovered');
 await js(`document.querySelector('#firstNetName').value='My Home Network';document.querySelector('#firstNet').requestSubmit()`);
 await until(()=>js(`!document.querySelector('#firstNetName').disabled && document.querySelector('#firstNetMsg').textContent.startsWith('Not created')`),'real invalid first network name rejected');
 if(!await js(`(()=>{const text=document.querySelector('#firstNetMsg').textContent;return /letters, digits/i.test(text) && /no spaces/i.test(text) && document.querySelector('#firstNetName').value==='My Home Network' && !(state.networks||[]).length && document.querySelector('#firstNetMsg').getAttribute('aria-live')==='polite';})()`))throw new Error('rejected first network name gives no guidance: '+await js(`document.querySelector('#firstNetMsg').textContent`));
 // An answer that never arrives is not a refusal: the page checks before it lets the name be sent again.
 await js(`window.firstFetch=window.fetch;window.firstCalls=0;window.fetch=(input,options)=>input==='/admin/api/networks'?(firstCalls++,Promise.resolve(new Response('{}',{status:503}))):firstFetch(input,options);document.querySelector('#firstNetName').value='home';document.querySelector('#firstNet').requestSubmit();document.querySelector('#firstNet').requestSubmit()`);
 await until(()=>js(`document.querySelector('#firstNetInspect').getBoundingClientRect().height>0`),'unanswered first network offers a check');
 if(!await js(`firstCalls===1 && document.querySelector('#firstNetName').disabled && document.querySelector('#noNetworksGo').disabled && /could not confirm/i.test(document.querySelector('#firstNetMsg').textContent) && !/not created/i.test(document.querySelector('#firstNetMsg').textContent) && document.querySelector('#firstNetInspect').getBoundingClientRect().height>=44`))throw new Error('unanswered first network was repeated or reported as refused: '+await js(`document.querySelector('#firstNetMsg').textContent`));
 await cdp('Emulation.setDeviceMetricsOverride',{width:320,height:720,deviceScaleFactor:1,mobile:true});
 await js(`document.documentElement.style.fontSize='200%';document.querySelector('#noNetworks').scrollIntoView({block:'start'})`);
 if(!await js(`document.documentElement.scrollWidth<=320 && document.querySelector('#firstNetInspect').getBoundingClientRect().right<=320`))throw new Error('first-run check overflows enlarged text');
 await shot('dashboard-simple-first-run-unconfirmed-320-large',true);
 await js(`document.documentElement.style.fontSize=''`);
 await desktop();
 await js(`window.fetch=firstFetch;window.scrollTo(0,0);document.querySelector('#firstNetInspect').click()`);
 await until(()=>js(`!document.querySelector('#firstNetName').disabled && /no network was created/i.test(document.querySelector('#firstNetMsg').textContent)`),'first network check found nothing and allows a retry');
 if(!await js(`document.querySelector('#firstNetInspect').getBoundingClientRect().height===0 && document.querySelector('#firstNetName').value==='home' && document.activeElement.id==='firstNetName' && !(state.networks||[]).length`))throw new Error('first network retry is not ready after the check');
 // One real press with the name as offered: the network exists and Add a
 // device is ready with the keyboard already on it.
 requests.length=0;
 await realClick('#noNetworksGo');
 await until(()=>js(`state.networks.length===1 && document.querySelector('#addDeviceSection').getBoundingClientRect().height>0`),'first network created from the first-run step');
 const firstRun=await js(`({devices:/No devices/.test(document.querySelector('#noDevices').innerText) && document.querySelector('#noDevices').getBoundingClientRect().height>0,name:state.networks[0].name,gone:document.querySelector('#noNetworks').getBoundingClientRect().height===0,focus:document.activeElement.id,said:document.querySelector('#addDeviceMsg').textContent,picker:document.querySelector('#inviteNetRow').getBoundingClientRect().height>0,first:Array.from(document.querySelectorAll('#dashboardControls section')).find(e=>e.getBoundingClientRect().height>0)?.id,table:document.querySelector('#nets tbody').textContent.includes('home')})`);
 if(!(firstRun.devices && firstRun.name==='home' && firstRun.gone && firstRun.focus==='addDeviceBtn' && /home/.test(firstRun.said) && /created/i.test(firstRun.said) && !firstRun.picker && firstRun.first==='addDeviceSection' && firstRun.table))throw new Error('first network did not lead straight to Add a device: '+JSON.stringify(firstRun));
 if(requests.filter(r=>r.url===secondBase+'/admin/api/networks' && r.method==='POST').length!==1)throw new Error('first network was not created by exactly one request');
 await cdp('Emulation.setDeviceMetricsOverride',{width:360,height:800,deviceScaleFactor:1,mobile:true});
 await shot('dashboard-simple-network-created-360',true);
 await desktop();
 await realClick('#addDeviceBtn');
 await until(()=>js(`!!document.querySelector('#inviteLink').value && !!document.querySelector('#inviteQR svg')`),'first invite after first run');
 const firstInvite=inviteParts(await js(`document.querySelector('#inviteLink').value`));
 if(firstInvite.server!==secondBase || firstInvite.network!=='home' || !finders((await drawnQR()).rows))throw new Error('first-run invite is not for this server and the new network');
 await cdp('Emulation.setDeviceMetricsOverride',{width:360,height:800,deviceScaleFactor:1,mobile:true});
 await js(`document.querySelector('#addDeviceSection').scrollIntoView({block:'start'})`);
 await shot('add-device-first-invite-360',true);
 await cdp('Emulation.clearDeviceMetricsOverride');
 await js(`window.scrollTo(0,0)`);
 // The first network turns the dependent sections on and removes the reasons.
 await until(()=>js(`!document.querySelector('#aclText').disabled && aclTarget`),'policy editor enabled by the first network');
 const filled=await js(`(()=>{
  const problems=[];
  if(getComputedStyle(document.querySelector('#noNetworks')).display!=='none')problems.push('empty-state explanation still shown');
  for(const id of ['keyNet','aclNet','memberNet']){const select=document.getElementById(id);if(select.disabled || select.options.length!==1 || select.selectedOptions[0].textContent!=='home' || !select.value)problems.push(id+' not usable');}
  for(const control of ['#newKey button','#aclReload','#aclSave','#memberRead','#memberGrant button'])if(document.querySelector(control).disabled)problems.push(control+' still disabled');
  for(const message of ['#newKeyMsg','#aclMsg','#memberMsg'])if(/Create a network first/.test(document.querySelector(message).textContent))problems.push(message+' still says to create a network');
  return problems;
 })()`);
 if(filled.length)throw new Error('first network did not enable the dashboard: '+filled.join('; '));

 // A full approval queue refuses the next keyless join. The operator must be
 // able to read why on the page, and when unanswered requests go away.
 const queueJoin=name=>fetch(secondBase+'/api/join',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({network:'home',name,pubkey:Buffer.from(name.padEnd(32,'.')).toString('base64')})});
 if(!await js(`document.querySelector('#pendingFull').classList.contains('hidden') && !document.querySelector('#pendingFull').textContent && /removed after 2 days/.test(document.querySelector('#pendingPolicy').textContent)`))throw new Error('approval queue note wrong before the queue is full: '+await js(`document.querySelector('#approvalSection').textContent`));
 for(const name of ['queue-a','queue-b'])if(!(await queueJoin(name)).ok)throw new Error('queue fixture join failed');
 const refused=await queueJoin('queue-c');
 if(refused.status!==429 || !refused.headers.get('retry-after') || !/waiting for approval/.test((await refused.json()).error))throw new Error('full approval queue did not refuse the join with a retryable reason: '+refused.status);
 await js(`document.querySelector('#refresh').click()`);
 await until(()=>js(`!document.querySelector('#pendingFull').classList.contains('hidden')`),'full approval queue explained');
 const fullNote=await js(`document.querySelector('#pendingFull').textContent`);
 if(!(/network home\b/.test(fullNote) && /at most 2 requests/.test(fullNote) && /without an invite/.test(fullNote) && !/auth key/.test(fullNote) && /approve or deny/.test(fullNote)))throw new Error('full approval queue note is unclear: '+fullNote);
 if(!await js(`document.querySelector('#pendingFull').getAttribute('aria-live')==='polite' && document.querySelectorAll('#pending tbody tr').length===2`))throw new Error('full approval queue note is not announced or the queue is not listed');
 for(const [width,height,scale] of [[360,800,''],[412,915,''],[320,720,'200%']]){
  await cdp('Emulation.setDeviceMetricsOverride',{width,height,deviceScaleFactor:1,mobile:true});
  await js(`document.documentElement.style.fontSize=${JSON.stringify(scale)};document.querySelector('#pendingFull').scrollIntoView({block:'center'})`);
  const fit=await js(`(()=>{const r=document.querySelector('#pendingFull').getBoundingClientRect();return {page:document.documentElement.scrollWidth,left:Math.round(r.left),right:Math.round(r.right),height:Math.round(r.height)};})()`);
  if(!(fit.page<=width && fit.left>=0 && fit.right<=width && fit.height>0))throw new Error('full approval queue note does not fit '+width+'px'+(scale?' at '+scale+' text':'')+': '+JSON.stringify(fit));
  await shot('pending-queue-full-'+width+(scale?'-large':''),true);
 }
 await cdp('Emulation.clearDeviceMetricsOverride');
 await js(`document.documentElement.style.fontSize='';window.scrollTo(0,0)`);
 // Text that has not changed is not rewritten, so a refresh does not make a
 // screen reader repeat it.
 await js(`window.queueNote=document.querySelector('#pendingFull').firstChild;document.querySelector('#refresh').click()`);
 await until(()=>js(`stateFresh`),'refresh with a full queue');
 await js(`(async()=>{await load();})()`);
 if(!await js(`document.querySelector('#pendingFull').firstChild===queueNote`))throw new Error('unchanged approval queue note was rewritten on refresh');
 // Denying one request reopens the queue and removes the note.
 await js(`window.queueConfirm=window.confirm;window.confirm=()=>true;document.querySelector('#pending tbody tr button.danger').click();window.confirm=queueConfirm`);
 await until(()=>js(`!rowAction && document.querySelectorAll('#pending tbody tr').length===1`),'queued request denied');
 if(!await js(`document.querySelector('#pendingFull').classList.contains('hidden') && !document.querySelector('#pendingFull').textContent`))throw new Error('approval queue note stayed after a slot was freed');
 if(!(await queueJoin('queue-c')).ok)throw new Error('freed approval queue slot still refused a join');

 // A change the server could not write to disk is a server fault: the page
 // must treat the outcome as unknown, never as "rejected", must not show the
 // state path, and inspection must then show that nothing changed. A
 // directory where the state file belongs makes every real save fail.
 const secondState=join(dir,'second','state.json');
 rmSync(secondState);mkdirSync(secondState);
 await js(`window.faultFetch=window.fetch;window.faultReplies=[];window.fetch=async(input,options)=>{const r=await faultFetch(input,options);if(options&&options.method&&options.method!=='GET')faultReplies.push({path:String(input),status:r.status,body:await r.clone().text()});return r;};`);
 await until(()=>js(`!document.querySelector('#aclText').disabled && aclTarget`),'second fixture policy loaded');
 await js(`document.querySelector('#aclText').value='[{"src":"*","dst":"*"}]';document.querySelector('#aclText').dispatchEvent(new Event('input'));document.querySelector('#aclSave').click()`);
 await until(()=>js(`!aclSaving && faultReplies.length===1`),'policy save answered');
 if(!await js(`document.querySelector('#aclMsg').textContent.startsWith('Policy was not saved') && aclDirty && !document.querySelector('#aclText').disabled && document.querySelector('#aclText').value.includes('"dst"')`))throw new Error('unsaved policy was reported as saved or the draft was lost: '+await js(`document.querySelector('#aclMsg').textContent`));
 const waitingRow=await js(`document.querySelector('#pending tbody tr').id`);
 await js(`window.confirm=()=>true;document.querySelector('#pending tbody tr button').click();window.confirm=queueConfirm`);
 await until(()=>js(`faultReplies.length===2 && !document.querySelector('#rowActionInspect').classList.contains('hidden')`),'unsaved approval reported as unconfirmed');
 if(!await js(`/Could not confirm approve device/.test(document.querySelector('#rowActionMsg').textContent) && !/rejected/i.test(document.querySelector('#rowActionMsg').textContent) && Array.from(document.querySelectorAll('#pending button,#nodes button,#keys button')).every(button=>button.disabled)`))throw new Error('unsaved approval was not held for inspection: '+await js(`document.querySelector('#rowActionMsg').textContent`));
 await cdp('Emulation.setDeviceMetricsOverride',{width:360,height:800,deviceScaleFactor:1,mobile:true});
 await js(`document.querySelector('#rowActionPanel').scrollIntoView({block:'center'})`);
 if(!await js(`document.documentElement.scrollWidth<=360 && document.querySelector('#rowActionInspect').getBoundingClientRect().height>=44 && document.querySelector('#rowActionInspect').getBoundingClientRect().right<=360`))throw new Error('unconfirmed approval inspection does not fit 360px');
 await shot('unsaved-approval-inspect-360',true);
 await cdp('Emulation.clearDeviceMetricsOverride');
 await js(`document.querySelector('#rowActionInspect').click()`);
 await until(()=>js(`!rowAction && /List refreshed for inspection/.test(document.querySelector('#rowActionMsg').textContent)`),'unconfirmed approval inspected');
 if(!await js(`!!document.getElementById(${JSON.stringify(waitingRow)}) && state.nodes.every(node=>!node.approved) && document.querySelectorAll('#nodes tbody button').length===0 && Array.from(document.querySelectorAll('#pending button')).every(button=>!button.disabled)`))throw new Error('inspection after an unsaved approval does not show the device still waiting');
 await js(`document.querySelector('#netName').value='unsaved';document.querySelector('#newNet').requestSubmit()`);
 await until(()=>js(`faultReplies.length===3 && !document.querySelector('#newNetInspect').classList.contains('hidden')`),'unsaved network reported as unconfirmed');
 if(!await js(`/Could not confirm creation/.test(document.querySelector('#newNetMsg').textContent) && !/Not created/.test(document.querySelector('#newNetMsg').textContent)`))throw new Error('unsaved network creation was reported as rejected: '+await js(`document.querySelector('#newNetMsg').textContent`));
 await js(`document.querySelector('#newNetInspect').click()`);
 await until(()=>js(`document.activeElement.id==='nets'`),'unconfirmed network inspected');
 if(!await js(`!state.networks.some(network=>network.name==='unsaved') && !document.querySelector('#nets tbody').textContent.includes('unsaved')`))throw new Error('inspection shows a network that was never saved');
 const faults=await js(`faultReplies`);
 for(const reply of faults)if(reply.status!==500 || reply.body.includes(dir) || /state\.json|lstat|mkdir|regular file/.test(reply.body) || !JSON.parse(reply.body).error)throw new Error('failed save not reported as a generic server fault: '+JSON.stringify(reply));
 if(await js(`document.body.textContent.includes(${JSON.stringify(dir)}) || /regular file|state\.json/.test(document.body.textContent)`))throw new Error('dashboard shows the state path or the storage error');
 // With storage working again the same approval goes through.
 rmdirSync(secondState);
 await js(`window.fetch=faultFetch`);
 await cdp('Page.navigate',{url:secondBase+'/admin'});
 await until(()=>js(`typeof stateFresh!=='undefined' && stateFresh && !!document.getElementById(${JSON.stringify(waitingRow)})`),'second fixture reloaded');
 await js(`window.queueConfirm=window.confirm;window.confirm=()=>true;document.getElementById(${JSON.stringify(waitingRow)}).querySelector('button').click();window.confirm=queueConfirm`);
 await until(()=>js(`!rowAction && /request completed/.test(document.querySelector('#rowActionMsg').textContent) && document.querySelectorAll('#nodes tbody button').length===2`),'approval after storage recovered');
 if(!existsSync(secondState))throw new Error('recovered approval was not written to the state file');


 // First run again on a third disposable service, this time losing the
 // answer after the server has created the network. Checking finds it and
 // goes on to Add a device without creating a second one.
 const thirdPort=await port(),thirdBase='http://127.0.0.1:'+thirdPort;
 // This one is also the server whose operator said where the app is installed from.
 const appURL='https://get.example.test/mnet?from=invite&lang=en';
 third=spawn(binary,['-listen','127.0.0.1:'+thirdPort,'-base-url',thirdBase,'-data',join(dir,'third','state.json'),'-admin-password','local-browser-fixture','-app-url',appURL],{stdio:'ignore'});
 await until(async()=> (await fetch(thirdBase+'/healthz')).ok,'third control ready');
 // The address is one saved before Auth keys was folded into Advanced
 // settings: it must still land on that section once signed in.
 await cdp('Page.navigate',{url:thirdBase+'/admin#keySection'});
 await until(()=>js(`location.origin===${JSON.stringify(thirdBase)} && document.querySelector('#login') && getComputedStyle(document.querySelector('#login')).display!=='none'`),'third fixture sign-in');
 await js(`document.querySelector('#pw').value='local-browser-fixture';document.querySelector('#loginBtn').click()`);
 await until(()=>js(`!document.querySelector('#app').classList.contains('hidden') && stateFresh && document.querySelector('#noNetworks').getBoundingClientRect().height>0`),'third fixture first run');
 await until(()=>js(`(()=>{const r=document.querySelector('#keySection').getBoundingClientRect();return document.querySelector('#advancedSettings').open && document.querySelector('#keySection').checkVisibility() && r.top>-1 && r.top<innerHeight;})()`),'old section address opens Advanced settings at its section');
 await js(`window.lostFetch=window.fetch;window.lostCalls=0;window.fetch=async(input,options)=>{if(input==='/admin/api/networks'){lostCalls++;const r=await lostFetch(input,options);if(!r.ok)throw new Error('fixture network was refused');throw new TypeError('fixture lost answer');}return lostFetch(input,options);};document.querySelector('#firstNet').requestSubmit()`);
 await until(()=>js(`document.querySelector('#firstNetInspect').getBoundingClientRect().height>0`),'lost first network answer offers a check');
 await js(`window.fetch=lostFetch;document.querySelector('#firstNetInspect').click()`);
 await until(()=>js(`document.querySelector('#addDeviceSection').getBoundingClientRect().height>0 && document.activeElement.id==='addDeviceBtn'`),'check after a lost answer finds the network');
 if(!await js(`lostCalls===1 && state.networks.length===1 && state.networks[0].name==='home' && document.querySelector('#noNetworks').getBoundingClientRect().height===0 && /created/i.test(document.querySelector('#addDeviceMsg').textContent) && !createStates.firstNet.uncertain`))throw new Error('lost first network answer was not settled by checking');
 // This server was told where the app is, so the Add a device card says so
 // with one link: that address, opened in a new tab that learns nothing of
 // this page. The first server above was told nothing and showed no such line.
 const appLine=await js(`(()=>{const a=document.querySelector('#appLink'),row=document.querySelector('#appLinkRow'),r=a.getBoundingClientRect();return {inside:document.querySelector('#addDeviceSection').contains(row),shown:row.checkVisibility() && r.height>0,href:a.getAttribute('href'),text:a.textContent,rel:a.getAttribute('rel'),target:a.getAttribute('target'),height:Math.round(r.height),row:row.innerText,state:state.app_url,links:Array.from(document.querySelectorAll('#addDeviceSection a')).length};})()`);
 if(!(appLine.inside && appLine.shown && appLine.href===appURL && appLine.state===appURL && appLine.text==='Get the app' && appLine.rel==='noopener noreferrer' && appLine.target==='_blank' && appLine.height>=44 && appLine.links===1 && /needs the Mnet app/.test(appLine.row) && !jargon.test(appLine.row)))throw new Error('Add a device does not offer the app address the operator gave: '+JSON.stringify(appLine));
 await cdp('Emulation.setDeviceMetricsOverride',{width:320,height:720,deviceScaleFactor:1,mobile:true});
 await js(`document.querySelector('#appLinkRow').scrollIntoView({block:'center'})`);
 const appLineFit=await js(`(()=>{const r=document.querySelector('#appLink').getBoundingClientRect();return {page:document.documentElement.scrollWidth,left:Math.round(r.left),right:Math.round(r.right),height:Math.round(r.height)};})()`);
 if(!(appLineFit.page<=320 && appLineFit.left>=0 && appLineFit.right<=320 && appLineFit.height>=44))throw new Error('app link does not fit 320px: '+JSON.stringify(appLineFit));
 await shot('dashboard-app-link-320',true);
 await desktop();
 // An address that is not https is never made into a link, whatever a response says.
 if(!await js(`(()=>{const kept=state.app_url;let hidden=true;for(const bad of ['http://get.example.test/','javascript:alert(1)','//get.example.test/',7,null]){state.app_url=bad;showAppLink();hidden=hidden && document.querySelector('#appLinkRow').getBoundingClientRect().height===0 && !document.querySelector('#appLink').hasAttribute('href');}state.app_url=kept;showAppLink();return hidden && document.querySelector('#appLink').getAttribute('href')===kept;})()`))throw new Error('dashboard made a link from an address that is not https');

 // The invite page is what the other person opens. The network and key sit
 // after '#', so the server never receives them: the page is static and
 // decides in the browser. It must build the app link and the one command
 // from its own address, refuse a damaged link without offering a button,
 // and send nothing anywhere. The key here only has the right shape.
 const inviteKey='mnet_'+'Ab3_-'.repeat(7),inviteLink=base+'/invite#n=fixture&k='+inviteKey;
 const inviteState=()=>js(`(()=>{const shown=id=>{const e=document.getElementById(id);return !!e && !e.hidden && e.getBoundingClientRect().height>0;};const open=document.getElementById('open');return {ready:shown('ready'),broken:shown('broken'),heading:document.querySelector('h1').textContent,href:open?open.getAttribute('href'):null,command:document.getElementById('command')?.textContent||'',actions:Array.from(document.querySelectorAll('main a,main button')).filter(e=>e.getBoundingClientRect().height>0).map(e=>e.textContent.trim()),text:document.querySelector('main').innerText};})()`);
 requests.length=0;
 await cdp('Page.navigate',{url:inviteLink});
 await until(async()=>(await inviteState()).ready,'invite page shows a usable invite');
 const invited=await inviteState();
 if(invited.broken || !/invited to a private network named fixture/.test(invited.heading))throw new Error('invite page does not name the network: '+JSON.stringify(invited.heading));
 if(invited.href!=='mnet://invite?s=http%3A%2F%2F127.0.0.1%3A'+controlPort+'&n=fixture&k='+inviteKey)throw new Error('Open in Mnet does not carry this server, network and key: '+invited.href);
 if(invited.command!=='mnet up "'+inviteLink+'"')throw new Error('computer command is not mnet up with this page address: '+invited.command);
 if(JSON.stringify(invited.actions)!==JSON.stringify(['Open in Mnet','Copy command','Copy invite link']))throw new Error('invite page actions are not the three expected, primary first: '+JSON.stringify(invited.actions));
 if(!/Install Mnet/.test(invited.text) || !/On a computer/.test(invited.text) || /incomplete/i.test(invited.text))throw new Error('invite page steps are wrong: '+invited.text);
 // This server was not told where the app is: the page names no address and sends the reader to ask.
 if(!/can tell you where to get it/.test(invited.text) || /Get the app/.test(invited.text) || await js(`!!document.getElementById('getApp') || Array.from(document.querySelectorAll('a')).some(a=>/^https?:/.test(a.getAttribute('href')||''))`))throw new Error('invite page offers an app address nobody gave it: '+invited.text);
 if(!await js(`(()=>{const open=document.getElementById('open');return getComputedStyle(open).backgroundColor==='rgb(0, 102, 204)' && Array.from(document.querySelectorAll('main button')).every(b=>getComputedStyle(b).backgroundColor!=='rgb(0, 102, 204)');})()`))throw new Error('invite page has more than one primary action');
 for(const [width,height,scale] of [[320,720,''],[360,800,''],[412,915,''],[320,720,'200%']]){
  await cdp('Emulation.setDeviceMetricsOverride',{width,height,deviceScaleFactor:1,mobile:true});
  await js(`document.documentElement.style.fontSize=${JSON.stringify(scale)};window.scrollTo(0,0)`);
  const fit=await js(`({page:document.documentElement.scrollWidth,targets:['open','copyCommand','copyLink'].map(id=>{const r=document.getElementById(id).getBoundingClientRect();return {id,left:Math.round(r.left),right:Math.round(r.right),height:Math.round(r.height)};})})`);
  if(!(fit.page<=width && fit.targets.every(t=>t.left>=0 && t.right<=width && t.height>=44)))throw new Error('invite page does not fit '+width+'px'+(scale?' at '+scale+' text':'')+': '+JSON.stringify(fit));
  await shot('invite-page-valid-'+width+(scale?'-large':''));
 }
 await js(`document.documentElement.style.fontSize=''`);
 await cdp('Emulation.setEmulatedMedia',{features:[{name:'forced-colors',value:'active'}]});
 if(!await js(`['open','copyCommand','copyLink'].every(id=>getComputedStyle(document.getElementById(id)).borderTopStyle==='solid')`))throw new Error('invite page actions lose their outline in forced colors');
 await shot('invite-page-valid-forced-colors-320');
 await cdp('Emulation.setEmulatedMedia',{features:[]});
 await desktop();
 await shot('invite-page-valid-desktop');
 await realClick('#copyCommand');
 await until(()=>js(`/copied/i.test(document.getElementById('copied').textContent)`),'command copy confirmed');
 if(await js(`navigator.clipboard.readText()`)!==invited.command)throw new Error('Copy command put something else on the clipboard');
 await realClick('#copyLink');
 await until(()=>js(`/link copied/i.test(document.getElementById('copied').textContent)`),'link copy confirmed');
 if(await js(`navigator.clipboard.readText()`)!==inviteLink)throw new Error('Copy invite link put something else on the clipboard');
 if(!await js(`document.getElementById('copied').getAttribute('role')==='status' && document.getElementById('copied').getAttribute('aria-live')==='polite'`))throw new Error('copy result is not announced');
 // A browser that refuses clipboard access must leave the text selected and say so.
 await js(`window.inviteClipboard=navigator.clipboard.writeText;navigator.clipboard.writeText=()=>Promise.reject(new Error('fixture refusal'));void 0`);
 await realClick('#copyCommand');
 await until(()=>js(`/select/i.test(document.getElementById('copied').textContent)`),'refused copy explained');
 if(await js(`getSelection().toString()`)!==invited.command)throw new Error('refused copy did not leave the command selected');
 // Keyboard order follows reading order: the app button, then the two copies.
 // A fresh load, so Tab starts from the top of the page and not from the last click.
 await cdp('Page.reload');
 await until(async()=>(await inviteState()).ready,'invite page reloaded');
 const inviteTabs=[];
 for(let i=0;i<3;i++){await cdp('Input.dispatchKeyEvent',{type:'keyDown',key:'Tab',code:'Tab',windowsVirtualKeyCode:9});await cdp('Input.dispatchKeyEvent',{type:'keyUp',key:'Tab',code:'Tab',windowsVirtualKeyCode:9});inviteTabs.push(await js(`document.activeElement.id`));}
 if(inviteTabs.join()!=='open,copyCommand,copyLink')throw new Error('invite page keyboard order is '+inviteTabs.join());
 if(!await js(`getComputedStyle(document.activeElement).outlineStyle==='solid' && parseFloat(getComputedStyle(document.activeElement).outlineWidth)>=2`))throw new Error('invite page focus is not visible');
 // A changed address is read again without a reload, and every damaged
 // form gets the same plain refusal with nothing to press.
 const damaged=['','#','#n=fixture','#k='+inviteKey,'#n=Fixture&k='+inviteKey,'#n=home%20network&k='+inviteKey,'#n=-fixture&k='+inviteKey,'#n='+'a'.repeat(33)+'&k='+inviteKey,'#n=fixture&k=not-a-key','#n=fixture&k=mnet_short','#n=fixture&k='+inviteKey+'!','#n=fixture&k='+inviteKey+'&n=other','#n=fixture&k='+inviteKey+'&k='+inviteKey,'#n=fixture&k='+inviteKey+'A'.repeat(600),'#n=%3Cimg%20src%3Dx%20onerror%3Dalert(1)%3E&k='+inviteKey];
 for(const fragment of damaged){
  await cdp('Page.navigate',{url:base+'/invite'+fragment});
  await until(async()=>(await js(`location.hash`))===(fragment==='#'?'':fragment) && (await inviteState()).broken,'damaged invite refused: '+fragment.slice(0,40));
  const refused=await inviteState();
  if(refused.ready || refused.href!==null || refused.command || refused.actions.length || !/incomplete/i.test(refused.heading) || !/ask/i.test(refused.text) || !/new one/i.test(refused.text) || refused.text.includes(inviteKey) || /img|onerror|Fixture/.test(refused.text))throw new Error('damaged invite '+fragment.slice(0,40)+' is not a plain refusal: '+JSON.stringify(refused));
  if(await js(`!!document.querySelector('main img')`))throw new Error('invite page parsed address text as markup');
 }
 await cdp('Emulation.setDeviceMetricsOverride',{width:360,height:800,deviceScaleFactor:1,mobile:true});
 if(!await js(`document.documentElement.scrollWidth<=360`))throw new Error('incomplete invite overflows 360px');
 await shot('invite-page-incomplete-360');
 await cdp('Emulation.clearDeviceMetricsOverride');
 // Repairing the address in place brings the invite back.
 await js(`location.hash='n=fixture&k=${inviteKey}'`);
 await until(async()=>{const s=await inviteState();return s.ready && !s.broken && s.command==='mnet up "'+inviteLink+'"';},'repaired address accepted without reload');
 // With scripts off the page still says what to do with its address.
 await cdp('Emulation.setScriptExecutionDisabled',{value:true});
 await cdp('Page.navigate',{url:base+'/invite?noscript=1#n=fixture&k='+inviteKey});
 const plain=await until(async()=>{const root=await cdp('DOM.getDocument',{depth:-1});const text=JSON.stringify(root);return text.includes('under Join with an invite')?text:null;},'invite page without scripts');
 const plainAX=(await cdp('Accessibility.getFullAXTree')).nodes.filter(n=>!n.ignored).map(n=>n.name?.value||'').join(' | ');
 if(!plainAX.includes("Copy this page's address and paste it into Mnet under Join with an invite.") || /Open in Mnet|Copy command|incomplete/.test(plainAX))throw new Error('invite page without scripts shows the wrong state: '+plainAX);
 await cdp('Emulation.setDeviceMetricsOverride',{width:360,height:800,deviceScaleFactor:1,mobile:true});
 await shot('invite-page-noscript-360');
 await cdp('Emulation.clearDeviceMetricsOverride');
 await cdp('Emulation.setScriptExecutionDisabled',{value:false});
 // Every request these pages caused was the page itself, and none carried
 // the network or the key. Chrome reports the fragment beside the URL; the
 // URL it sends has none.
 const inviteRequests=requests.filter(r=>r.url.startsWith(base));
 if(!inviteRequests.length || inviteRequests.some(r=>r.method!=='GET' || new URL(r.url).pathname!=='/invite' || r.url.includes('#') || r.url.includes(inviteKey) || r.url.includes('fixture') || r.postData || (r.headers.Referer||'').includes(inviteKey)))throw new Error('invite page sent something other than its own address: '+JSON.stringify(inviteRequests.map(r=>[r.method,r.url])));
 if(requests.some(r=>!r.url.startsWith(base)))throw new Error('invite page loaded something from elsewhere: '+JSON.stringify(requests.filter(r=>!r.url.startsWith(base)).map(r=>r.url)));
 const inviteHead=await fetch(base+'/invite');
 if(inviteHead.headers.get('content-security-policy')!=="default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'" || inviteHead.headers.get('cache-control')!=='no-store' || inviteHead.headers.get('referrer-policy')!=='no-referrer')throw new Error('invite page headers are wrong');

 // The same page from the server that was started with -app-url. Step 1 now
 // has a link to that address and nothing else changes: one primary action,
 // reading order for the keyboard, a damaged link still offers nothing, and
 // the page still asks only for itself. The link is read, never followed.
 const appInvite=thirdBase+'/invite#n=home&k='+inviteKey;
 requests.length=0;
 await cdp('Page.navigate',{url:appInvite});
 await until(async()=>(await js(`location.origin`))===thirdBase && (await inviteState()).ready,'invite page with an app address shows a usable invite');
 const withApp=await inviteState();
 if(JSON.stringify(withApp.actions)!==JSON.stringify(['Get the app','Open in Mnet','Copy command','Copy invite link']))throw new Error('invite page with an app address does not list Get the app first, then the three others: '+JSON.stringify(withApp.actions));
 if(withApp.broken || !/named home/.test(withApp.heading) || /can tell you where to get it/.test(withApp.text) || !/If you already have it, go to step 2/.test(withApp.text) || withApp.command!=='mnet up "'+appInvite+'"')throw new Error('invite page with an app address changed more than step 1: '+JSON.stringify(withApp));
 const getApp=await js(`(()=>{const a=document.getElementById('getApp'),open=document.getElementById('open'),top=e=>e.getBoundingClientRect().top;return {tag:a.tagName,href:a.getAttribute('href'),resolved:a.href,rel:a.getAttribute('rel'),target:a.getAttribute('target'),back:getComputedStyle(a).backgroundColor,openBack:getComputedStyle(open).backgroundColor,buttons:Array.from(document.querySelectorAll('main button')).every(b=>getComputedStyle(b).backgroundColor!=='rgb(0, 102, 204)'),before:top(a)<top(open),underStep:top(a)>top(Array.from(document.querySelectorAll('h2')).find(h=>/Install Mnet/.test(h.textContent))),offOrigin:Array.from(document.querySelectorAll('[href],[src],[action]')).filter(e=>e!==a && /^(https?:)?\\/\\//.test(e.getAttribute('href')||e.getAttribute('src')||e.getAttribute('action')||'')).length};})()`);
 if(!(getApp.tag==='A' && getApp.href===appURL && getApp.resolved===appURL && getApp.rel==='noopener noreferrer' && getApp.target==='_blank' && getApp.back!=='rgb(0, 102, 204)' && getApp.openBack==='rgb(0, 102, 204)' && getApp.buttons && getApp.before && getApp.underStep && getApp.offOrigin===0))throw new Error('Get the app is not one plain link to the address the operator gave: '+JSON.stringify(getApp));
 for(const [width,height,scale] of [[320,720,''],[360,800,''],[412,915,''],[320,720,'200%']]){
  await cdp('Emulation.setDeviceMetricsOverride',{width,height,deviceScaleFactor:1,mobile:true});
  await js(`document.documentElement.style.fontSize=${JSON.stringify(scale)};window.scrollTo(0,0)`);
  const fit=await js(`({page:document.documentElement.scrollWidth,targets:['getApp','open','copyCommand','copyLink'].map(id=>{const r=document.getElementById(id).getBoundingClientRect();return {id,left:Math.round(r.left),right:Math.round(r.right),height:Math.round(r.height)};})})`);
  if(!(fit.page<=width && fit.targets.every(t=>t.left>=0 && t.right<=width && t.height>=44)))throw new Error('invite page with an app address does not fit '+width+'px'+(scale?' at '+scale+' text':'')+': '+JSON.stringify(fit));
  await shot('invite-page-app-link-'+width+(scale?'-large':''));
 }
 await js(`document.documentElement.style.fontSize=''`);
 await cdp('Emulation.setEmulatedMedia',{features:[{name:'forced-colors',value:'active'}]});
 if(!await js(`['getApp','open','copyCommand','copyLink'].every(id=>getComputedStyle(document.getElementById(id)).borderTopStyle==='solid')`))throw new Error('invite page actions with an app address lose their outline in forced colors');
 await cdp('Emulation.setEmulatedMedia',{features:[]});
 await desktop();
 await shot('invite-page-app-link-desktop');
 await cdp('Page.reload');
 await until(async()=>(await inviteState()).ready,'invite page with an app address reloaded');
 const appTabs=[];
 for(let i=0;i<4;i++){await cdp('Input.dispatchKeyEvent',{type:'keyDown',key:'Tab',code:'Tab',windowsVirtualKeyCode:9});await cdp('Input.dispatchKeyEvent',{type:'keyUp',key:'Tab',code:'Tab',windowsVirtualKeyCode:9});appTabs.push(await js(`document.activeElement.id`));}
 if(appTabs.join()!=='getApp,open,copyCommand,copyLink')throw new Error('invite page keyboard order with an app address is '+appTabs.join());
 // A damaged link still offers nothing to press, the app link included.
 await cdp('Page.navigate',{url:thirdBase+'/invite#n=home'});
 await until(async()=>(await inviteState()).broken,'damaged invite refused on the server with an app address');
 const appRefused=await inviteState();
 if(appRefused.ready || appRefused.actions.length || !/incomplete/i.test(appRefused.heading))throw new Error('damaged invite on the server with an app address is not a plain refusal: '+JSON.stringify(appRefused));
 const appRequests=requests.filter(r=>r.url.startsWith(thirdBase));
 if(!appRequests.length || appRequests.some(r=>r.method!=='GET' || new URL(r.url).pathname!=='/invite' || r.url.includes('#') || r.url.includes(inviteKey) || r.postData))throw new Error('invite page with an app address sent something other than its own address: '+JSON.stringify(appRequests.map(r=>[r.method,r.url])));
 if(requests.some(r=>!r.url.startsWith(thirdBase)))throw new Error('invite page with an app address loaded something from elsewhere: '+JSON.stringify(requests.filter(r=>!r.url.startsWith(thirdBase)).map(r=>r.url)));
 const appHead=await fetch(thirdBase+'/invite'),appBody=await appHead.text();
 if(appHead.headers.get('content-security-policy')!==inviteHead.headers.get('content-security-policy') || appHead.headers.get('cache-control')!=='no-store' || appHead.headers.get('referrer-policy')!=='no-referrer')throw new Error('invite page headers changed with an app address');
 if(appBody.split('https://').length!==2 || !appBody.includes('href="'+appURL.replaceAll('&','&amp;')+'"') || (await (await fetch(base+'/invite')).text()).includes('https://'))throw new Error('the app address is not the one address on the page, or the page without one names an address');

 console.log('PASS real Chrome dashboard: persistent operator sign-out/retry, pending duplicate guard, no backend-detail feedback and actual committed-logout/lost-response inactive-session recovery, membership pending duplicate/read/refresh locks, rejected-draft recovery, failed inspection and failed-sign-out/late-write guard, mobile labeled device/pending/key records and desktop table/AX-role preservation, literal ID listeners, failed-sign-out action recovery, initial read recovery, stale/malformed latest-state locking with draft retention and explicit retry, older-failure suppression, reviewed/cancelled/stale device-key actions, pending/rerender/duplicate guards, rejected and uncertain states, failed and explicit inspection, real committed-key-deletion lost-response inspection without repeat, guarded creation/rejection/uncertain-outcome inspection and draft cleanup, key draft-target retention, contextual accessibility-tree action names, row refresh/removal focus retention, actual malformed-rule refusal with prior-policy and rejected-draft retention, policy read/edit/refresh/target/reload/save-uncertainty/logout guards, keyboard/focus transitions, pending-submit guard, rejected-password versus unavailable-service recovery, enlarged retry button, refresh focus retention, login visibility, same-origin sign-in, network/key render, actual scoped membership reads, reviewed manual grant/cancel/unchecked rejection, cancel/confirmed removal and refresh, lost-committed-response inspection, stale row/confirmation guard, HTML-as-text, empty grants, failed-read clear/retry, invalid-response handling, same-network out-of-order reads, network-switch/logout late-result suppression, expiry boundaries, sign-out, cleared populated private UI, delayed-refresh suppression and logged-out token replay and non-authorizing device-request guidance, one-step first run, Add a device invite link and drawn QR with a real one-time join, plain device list, folded Advanced settings, shared ranges that wait for Approve and end with Stop, no sign-in list where sign-in is off, the sealed /invite page with and without script, and the Get the app link on the invite page and the Add a device card of a server started with -app-url');
}finally{ws?.close();await Promise.all([stopChild(chrome),stopChild(control),stopChild(second),stopChild(third)]);rmSync(dir,{recursive:true,force:true,maxRetries:5,retryDelay:100});}
