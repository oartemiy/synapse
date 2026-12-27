const {mkdtempSync,rmSync}=require('node:fs');
const {tmpdir}=require('node:os');
const assert = require('node:assert/strict');
const {randomBytes} = require('node:crypto');
const {execFileSync} = require('node:child_process');
const {chromium} = require('playwright');
const {login,register} = require('./browser-auth.cjs');
const {queryDatabase} = require('./browser-compose.cjs');

const P='http://portal.localhost:8080', G='http://gitlab.localhost:8929', H='http://hub.localhost:8000';
const suffix=randomBytes(5).toString('hex');
const password=randomBytes(24).toString('hex');
const pause = ms=>new Promise(resolve=>setTimeout(resolve,ms));
function status(r,n){assert.equal(r.status(),n);}
async function account(browser,name){
  const page=await (await browser.newContext()).newPage();
  const username=name+suffix;
  await register(page,P,username,password);
  await login(page,P,username,password);
  const {id}=await (await page.request.get(P+'/api/me')).json();
  assert.match(id,/^[0-9a-f]{32}$/);
  const headers={'X-CSRF-Token':await page.locator('[name=csrf]').first().inputValue()};
  return {page,username,id,headers,request:page.request};
}
async function sso(actor,url){
  const {page,id,request}=actor;
  page.on('response',r=>{
    if(r.request().isNavigationRequest())console.log('Navigation',new URL(r.url()).pathname,r.status());
  });
  await page.goto(url);
  if (new URL(page.url()).pathname==='/users/sign_in') await page.getByText('Synapse',{exact:true}).first().click();
  await page.waitForURL(u=>u.origin===G && !u.pathname.startsWith('/users/'),{timeout:15000});
  const r=await request.get(G+'/api/v4/user');
  status(r,200);
  const user=await r.json();
  assert.equal(user.username,'s_'+id);
  assert.equal(String(user.id),queryDatabase("SELECT remote_id FROM gitlab_users WHERE user_id='"+id+"'"));
  console.log('OK GitLab SSO and verified identity');
}
async function run(){
  assert.match(process.env.SYNAPSE_DEMO_COMPOSE_PROJECT||'',/^ft11-gl-[a-z0-9]+$/);
  const browser=await chromium.launch({channel:process.env.SYNAPSE_BROWSER_CHANNEL});
  const dir=mkdtempSync(tmpdir()+"/synapse-check-");
  try{
    const a=await account(browser,'owner'), b=await account(browser,'member');
    console.log('Registered two accounts');
    execFileSync('python3',['scripts/gitlab-demo.py','test-bind',a.id,b.id],{stdio:'inherit',env:{...process.env,FT11_TEMP:dir}});
    await a.page.goto(P+'/projects');
    await a.page.getByLabel('Project name').fill('Test '+suffix);
    await a.page.getByText('Create project',{exact:true}).click();
    await a.page.getByText('Create private repository',{exact:true}).waitFor();
    const project=a.page.url(), api=project.replace('/projects/','/api/projects/');
    await a.page.getByText('Create private repository',{exact:true}).click();
    status(await a.request.post(api+'/gitlab',{headers:a.headers}),202);
    async function synced(){
      for(let i=0;i<60;i++){
        const state=await (await a.request.get(api+'/gitlab')).json();
        if(state.ready)return;
        if(i%10===5)console.log('Sync pending',state.problem);
        await pause(1000);
      }
      throw Error('Sync timeout');
    }
    await synced();
    console.log('OK repository ready');
    await a.page.goto(project+'/pages/new');
    await a.page.getByLabel('Title',{exact:true}).fill('Sources');
    await a.page.getByLabel('Text',{exact:true}).fill('[GitLab]('+project+'/gitlab)');
    await a.page.getByText('Save page',{exact:true}).click();
    const link=await a.page.locator('.page-content a').getAttribute('href');
    assert.equal(link,project+'/gitlab');
    await sso(a,link);
    const direct=a.page.url();
    const invite=await a.request.post(api+'/invitations',{headers:a.headers,data:{username:b.username,role:'viewer'}});
    status(invite,201);
    const invitation=(await invite.json()).id;
    status(await b.request.get(link),404);
    await sso(b,G+'/users/sign_in');
    status(await b.request.get(direct),404);
    status(await b.request.post(P+'/api/project-invitations/'+invitation+'/accept',{headers:b.headers}),204);
    await synced();
    await b.page.goto(link);
    assert.equal(b.page.url(),direct);
    status(await b.request.post(api+'/gitlab',{headers:b.headers}),403);
    status(await b.request.get(direct),200);
    const git=require('./gitlab-git.cjs')(dir,direct,suffix);
    git.push(false);
    console.log('OK clone, viewer push denied');
    const member=api+'/members/'+b.id;
    status(await a.request.put(member,{headers:a.headers,data:{role:'editor'}}),204);
    await synced();
    git.protected();
    git.push(true);
    console.log('OK protected main denied, editor push accepted');
    let push;
    for(let i=0;i<30;i++){
      const feed=await (await a.request.get(api+'/activity')).json();
      push=feed.items.find(x=>x.type==='gitlab.push'&&x.object.label.includes('ft11-'+suffix));
      if(push)break;
      await pause(1000);
    }
    assert.ok(push);
    assert.equal(push.actor.username,b.username);
    assert.ok(Date.parse(push.recorded_at));
    console.log('OK push sender, object, action, time');
    git.commit();
    status(await a.request.put(member,{headers:a.headers,data:{role:'viewer'}}),204);
    await synced();
    git.read(true);
    git.push(false);
    const start=Date.now();
    status(await a.request.delete(member,{headers:a.headers}),204);
    await synced();
    status(await b.request.get(direct),404);
    status(await b.request.get(api+'/activity'),404);
    git.read(false);
    git.push(false);
    console.log('OK direct denial after revoke, ms',Date.now()-start);
    const again=await a.request.post(api+'/invitations',{headers:a.headers,data:{username:b.username,role:'viewer'}});
    status(again,201);
    status(await b.request.post(P+'/api/project-invitations/'+(await again.json()).id+'/accept',{headers:b.headers}),204);
    await synced();
    git.read(true);
    const container=process.env.SYNAPSE_DEMO_COMPOSE_PROJECT+'-gitlab-1';
    const outage=Date.now();
    execFileSync('docker',['pause',container]);
    try{
      status(await a.request.delete(member,{headers:a.headers}),204);
      status(await b.request.get(api+'/activity'),404);
      await pause(10500);
      const state=await (await a.request.get(api+'/gitlab')).json();
      assert.equal(state.ready,false);
      assert.equal(state.revoking,b.username);
      execFileSync('docker',['restart',process.env.SYNAPSE_DEMO_COMPOSE_PROJECT+'-portal-1']);
      for(let i=0;i<30;i++){
        if(await a.request.get(P+'/ready').then(r=>r.ok()).catch(()=>false))break;
        await pause(500);
      }
      assert.equal((await (await a.request.get(api+'/gitlab')).json()).revoking,b.username);
      console.log('OK pending revocation during GitLab outage',state.problem);
    }finally{execFileSync('docker',['unpause',container]);}
    await synced();
    status(await b.request.get(direct),404);
    git.read(false);
    console.log('OK recovered after outage, ms',Date.now()-outage);
    await a.page.goto(H+'/hub/home');
    await a.page.waitForURL(H+'/hub/home');
    const lab=await a.page.context().newPage();
    const sockets=[];
    lab.on('websocket',ws=>{if(ws.url().includes('/channels'))sockets.push(ws);});
    await lab.goto(H+'/hub/user-redirect/lab/tree/experiment-v1.ipynb');
    for(let i=0;i<120&&!sockets.some(ws=>!ws.isClosed());i++)await pause(1000);
    assert.ok(sockets.some(ws=>!ws.isClosed()));
    const gitlabCookies=await a.page.context().cookies(G);
    const saved=await a.page.context().cookies(P);
    await a.page.goto(P);
    await a.page.getByText('Sign out',{exact:true}).click();
    await a.page.waitForURL(P+'/login');
    status(await a.request.get(P+'/api/me',{headers:{Cookie:saved.map(c=>c.name+'='+c.value).join('; ')}}),401);
    status(await a.request.get(G+'/api/v4/user'),401);
    status(await a.request.get(G+'/api/v4/user',{headers:{Cookie:gitlabCookies.map(c=>c.name+'='+c.value).join('; ')}}),401);
    status(await b.request.get(G+'/api/v4/user'),200);
    await a.page.goto(H+'/hub/home');
    await a.page.waitForURL(P+'/oidc/login**');
    for(let i=0;i<20&&sockets.some(ws=>!ws.isClosed());i++)await pause(500);
    assert.ok(sockets.every(ws=>ws.isClosed()));
    await a.page.goto(direct);
    await a.page.waitForURL(G+'/users/sign_in**');
    console.log('OK portal, Hub, kernel and GitLab logout, independent session preserved');
    await b.page.goto(G+'/');
    const csrf=await b.page.locator('meta[name=csrf-token]').getAttribute('content');
    await b.request.post(G+'/users/sign_out',{headers:{'X-CSRF-Token':csrf},maxRedirects:0});
    status(await b.request.get(G+'/api/v4/user'),401);
    status(await b.request.get(P+'/api/me'),200);
    await sso(b,G+'/users/sign_in');
    await login(a.page,P,b.username,password);
    await sso({...b,page:a.page,request:a.request},G+'/users/sign_in');
    console.log('OK direct sign out, fresh SSO, account switch');
  }finally{await browser.close();rmSync(dir,{recursive:true,force:true});}
}
run().catch(err=>{console.error(err.name,err.stack?.split('\n').filter(s=>s.includes('gitlab-browser-check.cjs:')).join('\n'));process.exitCode=1;});
