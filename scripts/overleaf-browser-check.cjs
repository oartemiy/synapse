const assert = require('node:assert/strict')
const { randomBytes } = require('node:crypto')
const { execFileSync } = require('node:child_process')
const { chromium } = require('playwright')
const { register, login } = require('./browser-auth.cjs')
const { setTimeout: sleep } = require('node:timers/promises')
const P = 'http://portal.localhost:8080',
  O = 'http://overleaf.localhost:8081',
  H = 'http://hub.localhost:8000',
  G = 'http://gitlab.localhost:8929'
const { readFileSync, writeFileSync } = require('node:fs')
const snapshot = process.env.SYNAPSE_CHECK_STATE
if (snapshot && !/^[a-f0-9]{48}$/.test(process.env.SYNAPSE_CHECK_PASSWORD || ''))
  throw Error('Missing isolated test password')
const suffix = randomBytes(5).toString('hex'),
  password = process.env.SYNAPSE_CHECK_PASSWORD || randomBytes(24).toString('hex')
const full = process.argv.includes('--full')
let stage
function step(name) {
  console.log(name)
  stage = name
}
async function account(browser, name) {
  const context = await browser.newContext()
  const page = await context.newPage(),
    username = name + suffix
  await register(page, P, username, password)
  await login(page, P, username, password)
  const { id } = await (await page.request.get(P + '/api/me')).json()
  assert.match(id, /^[a-f0-9]{32}$/)
  const headers = { 'X-CSRF-Token': await page.locator('[name=csrf]').first().inputValue() }
  assert.equal((await context.cookies([O, H, G])).length, 0)
  return { context, page, username, id, headers, request: page.request }
}
function operator(action, ...accounts) {
  const out = execFileSync('sh', ['scripts/overleaf-demo.sh', action, ...accounts.map((x) => x.id)], {
    encoding: 'utf8',
    stdio: 'pipe',
  })
  return JSON.parse(out.split('SYNAPSE_RESULT ')[1].split('\n')[0])
}
async function manuscript(actor, url, project) {
  const page = await actor.context.newPage()
  actor.editor = page
  actor.sockets = []
  page.on('websocket', (ws) => {
    if (ws.url().includes('socket.io')) actor.sockets.push(ws)
  })
  let callback = false
  page.on('response', (r) => {
    const u = new URL(r.url())
    if (u.pathname === '/auth/synapse/callback') callback = true
    if (r.request().isNavigationRequest() && r.status() >= 400) console.log(u.hostname, r.status())
  })
  await page.goto(url)
  if (url.startsWith(P)) await page.locator('.page-content a').first().click()
  await page.waitForURL(O + '/project/' + project, { timeout: 30000 })
  assert.ok(callback)
  const me = await (await page.request.get(O + '/auth/synapse/status')).json()
  assert.equal(me.id, actor.uid)
  console.log('Overleaf', actor.id, me.id)
  await page.locator('.cm-content').first().waitFor({ timeout: 60000 })
  console.log(
    'Editor',
    await page.locator('.cm-content').first().getAttribute('contenteditable'),
    actor.sockets.length,
  )
}
const area = (actor) => actor.editor.locator('.cm-content').first()
const status = async (actor) => actor.request.get(O + '/auth/synapse/status')
async function until(check) {
  for (let n = 0; n < 120; n++) {
    if (await check()) return
    await sleep(500)
  }
  throw Error('timeout')
}
async function closeCheck(actor) {
  assert.ok(actor.sockets.length)
  await until(() => actor.sockets.every((ws) => ws.isClosed()))
}
async function signOut(actor) {
  const { csrf } = await (await status(actor)).json()
  const r = await actor.request.post(O + '/logout', {
    headers: { Accept: 'application/json', 'X-CSRF-Token': csrf },
  })
  console.log('Local logout', r.status())
  assert.equal(r.status(), 200)
  assert.equal((await status(actor)).status(), 401)
  await closeCheck(actor)
  assert.equal((await actor.request.get(P + '/api/me')).status(), 200)
}
async function edit(actor, marker) {
  await area(actor).click({ timeout: 5000 })
  await actor.editor.keyboard.press('ControlOrMeta+Home')
  await actor.editor.keyboard.insertText('% ' + marker + ' ')
}
async function setup(a, b, entry) {
  const page = a.page,
    headers = a.headers
  await page.goto(P + '/projects')
  await page.getByLabel('Project name').fill('Paper ' + suffix)
  await page.getByText('Create project', { exact: true }).click()
  await page.getByText('No pages yet.', { exact: true }).waitFor()
  const web = page.url(),
    api = web.replace('/projects/', '/api/projects/')
  async function invite() {
    const res = await a.request.post(api + '/invitations', {
      headers,
      data: { username: b.username, role: 'viewer' },
    })
    assert.equal(res.status(), 201)
    const target = P + '/api/project-invitations/' + (await res.json()).id + '/accept'
    assert.equal((await b.request.post(target, { headers: b.headers })).status(), 204)
  }
  await invite()
  await page.goto(web + '/pages/new')
  await page.getByLabel('Title', { exact: true }).fill('Manuscript')
  await page.getByLabel('Text', { exact: true }).fill('[Paper](' + entry + ')')
  await page.getByText('Save page', { exact: true }).click()
  await page.locator('.page-content a').waitFor()
  const url = page.url()
  assert.equal(await page.locator('.page-content a').getAttribute('href'), entry)
  return { web, api, url, invite }
}
async function clients(a, b, links) {
  step('Bind GitLab')
  execFileSync('python3', ['scripts/gitlab-demo.py', 'bind', a.id, b.id], { stdio: 'pipe' })
  assert.equal((await a.request.post(links.api + '/gitlab', { headers: a.headers })).status(), 202)
  await until(async () => (await (await a.request.get(links.api + '/gitlab')).json()).ready)
  for (const actor of [a, b]) {
    const hub = await actor.context.newPage()
    await hub.goto(H + '/hub/home')
    await hub.getByText('u_' + actor.id, { exact: true }).waitFor()
    console.log('Hub', actor.id, 'u_' + actor.id)
    const page = await actor.context.newPage()
    await require('./gitlab-sso.cjs')({ ...actor, page }, links.web + '/gitlab')
    actor.repo = page.url()
    const git = await (await actor.request.get(G + '/api/v4/user')).json()
    console.log('GitLab', actor.id, git.id)
  }
  assert.equal(a.repo, b.repo)
  a.lab = await a.context.newPage()
  a.kernels = []
  a.lab.on('websocket', (ws) => {
    if (ws.url().includes('/channels')) a.kernels.push(ws)
  })
  await a.lab.goto(H + '/hub/user-redirect/lab/tree/experiment-v1.ipynb')
  await until(() => a.kernels.some((ws) => !ws.isClosed()))
}
async function publicViews(browser, a, url, api, direct) {
  const guest = await browser.newPage()
  const item = { page_id: url.split('/').pop(), revision: 1, version_ids: [] }
  const link = await a.request.post(api + '/guest-links', {
    data: item,
    headers: { ...a.headers, 'Idempotency-Key': randomBytes(16).toString('hex') },
  })
  assert.equal(link.status(), 201)
  const publication = await a.request.post(api + '/publications', {
    data: { pages: [item] },
    headers: a.headers,
  })
  assert.equal(publication.status(), 201)
  const g = await link.json(),
    pub = await publication.json()
  for (const target of [g.url, P + '/publications/' + pub.id]) {
    assert.equal((await guest.goto(target)).status(), 200)
    assert.ok(!(await guest.content()).includes('Synapse manuscript'))
    assert.notEqual((await guest.request.get(direct + '/members', { maxRedirects: 0 })).status(), 200)
  }
  await guest.close()
  for (const path of ['/guest-links/' + g.id, '/publications/' + pub.id])
    assert.equal((await a.request.delete(api + path, { headers: a.headers })).status(), 204)
}
async function verify(browser) {
  const saved = JSON.parse(readFileSync(snapshot, 'utf8'))
  assert.deepEqual(await (await (await browser.newPage()).request.get(P + '/keys')).json(), saved.jwks)
  for (const prior of saved.accounts) {
    const context = await browser.newContext()
    const page = await context.newPage()
    const actor = { ...prior, context, page, request: page.request }
    await login(page, P, actor.username, password)
    assert.equal((await (await page.request.get(P + '/api/me')).json()).id, actor.id)
    await manuscript(actor, saved.url, saved.project)
    await until(async () => (await area(actor).innerText()).includes(saved.marker))
    assert.equal(await area(actor).getAttribute('contenteditable'), prior.editable)
    if (prior.repo) {
      await require('./gitlab-sso.cjs')(actor, prior.repo)
      assert.equal(page.url(), prior.repo)
      await page.goto(H + '/hub/home')
      await page.getByText('u_' + actor.id, { exact: true }).waitFor()
      if (prior.editable === 'true') {
        await page.goto(H + '/hub/user-redirect/lab/tree/experiment-v1.ipynb')
        await page.locator('.jp-Notebook .jp-CodeCell .cm-content').first().waitFor({ timeout: 90000 })
      }
    }
    await page.goto(P)
    await page.getByText('Sign out', { exact: true }).click()
    await page.waitForURL(P + '/login')
  }
  step('OK restart')
}

async function attemptOldWrite(actor, observer, direct, tag) {
  // Try the existing editor even if it has put up its disconnect overlay.
  await actor.editor.keyboard.insertText(tag)
  const denied = await actor.request.post(direct + '/doc', {
    headers: { Accept: 'application/json', 'X-CSRF-Token': actor.oldCSRF },
    data: { name: tag + '.tex' },
    maxRedirects: 0,
  })
  assert.ok([401, 403, 404].includes(denied.status()))
  await observer.editor.reload()
  await until(async () => (await area(observer).innerText()).includes('syn' + suffix))
  assert.ok(!(await area(observer).innerText()).includes(tag))
  console.log('Old editor disconnected, POST', denied.status(), 'marker absent')
}
async function run() {
  assert.match(process.env.SYNAPSE_DEMO_COMPOSE_PROJECT || '', /^ft11-gl-[a-z0-9]+$/)
  const browser = await chromium.launch({ channel: process.env.SYNAPSE_BROWSER_CHANNEL })
  try {
    if (process.argv.includes('--verify')) return await verify(browser)
    step('Register')
    const a = await account(browser, 'author'),
      b = await account(browser, 'reader'),
      c = await account(browser, 'outside')
    step('Prepare CE')
    const { project, ids } = operator('prepare', a, b, c)
    assert.equal(new Set(ids).size, 3)
    ;[a.uid, b.uid, c.uid] = ids
    const entry = O + '/auth/synapse/project/' + project
    const links = await setup(a, b, entry)
    step('Two OIDC logins')
    await manuscript(a, links.url, project)
    await manuscript(b, links.url, project)
    step('Edit and reopen')
    const direct = O + '/project/' + project,
      marker = 'syn' + suffix
    assert.equal(await area(a).getAttribute('contenteditable'), 'true')
    assert.equal(await area(b).getAttribute('contenteditable'), 'false')
    await edit(a, marker)
    await until(async () => (await area(b).innerText()).includes(marker))
    await b.editor.reload()
    await area(b).getByText(marker, { exact: false }).first().waitFor()
    const csrf = async (actor) => ({
      'X-CSRF-Token': (await (await status(actor)).json()).csrf,
      Accept: 'application/json',
    })
    const denial = await b.request.post(direct + '/doc', {
      headers: await csrf(b),
      data: { name: 'forbidden.tex' },
    })
    console.log('Reader POST doc', denial.status())
    assert.equal(denial.status(), 403)
    step('Outsider and public views')
    assert.equal((await c.request.post(O + '/auth/synapse/end', { headers: { Origin: O } })).status(), 403)
    assert.equal((await c.request.get(O + '/auth/synapse/callback')).status(), 400)
    await c.page.goto(entry)
    assert.equal((await (await status(c)).json()).id, c.uid)
    const members = async (actor) =>
      (
        await actor.request.get(direct + '/members', {
          headers: { Accept: 'application/json' },
          maxRedirects: 0,
        })
      ).status()
    assert.ok([403, 404].includes(await members(c)))
    await c.page.goto(direct)
    assert.equal(await c.page.locator('.cm-content').count(), 0)
    assert.ok(!(await c.page.content()).includes(marker))
    assert.equal((await c.request.get(links.url)).status(), 404)
    await publicViews(browser, a, links.url, links.api, direct)
    step('Manual revocation')
    const permissions = direct + '/users/' + b.uid
    const promote = await a.request.put(permissions, {
      headers: await csrf(a),
      data: { privilegeLevel: 'readAndWrite' },
    })
    console.log('Promote', promote.status())
    assert.equal(promote.status(), 204)
    await b.editor.reload()
    await until(async () => (await area(b).getAttribute('contenteditable')) === 'true')
    const start = Date.now()
    assert.equal(
      (await a.request.delete(links.api + '/members/' + b.id, { headers: a.headers })).status(),
      204,
    )
    assert.equal((await b.request.get(links.url)).status(), 404)
    assert.equal(await members(b), 200)
    await edit(b, 'gap' + suffix)
    await until(async () => (await area(a).innerText()).includes('gap' + suffix))
    b.oldCSRF = (await csrf(b))['X-CSRF-Token']
    const remove = Date.now()
    assert.equal((await a.request.delete(permissions, { headers: await csrf(a) })).status(), 204)
    await closeCheck(b)
    assert.ok([403, 404].includes(await members(b)))
    console.log('Revoke ms', remove - start, Date.now() - remove)
    await attemptOldWrite(b, a, direct, 'removed' + suffix)
    await links.invite()
    operator('restore', a, b)
    await manuscript(b, links.url, project)
    if (full) await clients(a, b, links)
    step('Local logout and repeat login')
    await signOut(a)
    await manuscript(a, links.url, project)
    assert.equal((await status(b)).status(), 200)
    if (snapshot) {
      const accounts = [a, b].map(({ username, id, uid, repo }, i) => ({
        username,
        id,
        uid,
        repo,
        editable: String(i === 0),
      }))
      const jwks = await (await a.request.get(P + '/keys')).json()
      writeFileSync(snapshot, JSON.stringify({ accounts, jwks, url: links.url, project, marker }), {
        mode: 0o600,
        flag: 'wx',
      })
    }
    step('Portal logout')
    a.oldCSRF = (await csrf(a))['X-CSRF-Token']
    await area(a).focus()
    if (full) assert.ok(a.kernels.some((ws) => !ws.isClosed()))
    const cookies = async (site) => ({
      headers: {
        Cookie: (await a.context.cookies(site)).map((c) => c.name + '=' + c.value).join('; '),
      },
    })
    const old = await cookies(P),
      oldO = await cookies(O)
    assert.ok(a.sockets.some((ws) => !ws.isClosed()))
    await a.page.goto(P)
    a.page.on('response', (r) => {
      if (r.request().isNavigationRequest()) console.log(new URL(r.url()).pathname, r.status())
    })
    await a.page.getByText('Sign out', { exact: true }).click()
    await a.page.waitForURL(P + '/login')
    await closeCheck(a)
    assert.equal((await status(a)).status(), 401)
    assert.equal((await status(b)).status(), 200)
    assert.equal((await a.request.get(P + '/api/me', old)).status(), 401)
    assert.equal((await a.request.get(O + '/auth/synapse/status', oldO)).status(), 401)
    assert.equal((await b.request.get(P + '/api/me')).status(), 200)
    assert.notEqual((await a.request.get(direct, { maxRedirects: 0 })).status(), 200)
    assert.equal(await members(b), 200)
    await attemptOldWrite(a, b, direct, 'loggedout' + suffix)
    await a.page.goto(direct)
    await a.page.waitForURL(P + '/oidc/login**')
    if (full) {
      assert.equal((await a.request.get(G + '/api/v4/user')).status(), 401)
      assert.equal((await b.request.get(G + '/api/v4/user')).status(), 200)
      await a.page.goto(a.repo)
      await a.page.waitForURL(G + '/users/sign_in**')
      await a.page.goto(H + '/hub/home')
      await a.page.waitForURL(P + '/oidc/login**')
      await until(() => a.kernels.every((ws) => ws.isClosed()))
      assert.equal((await b.request.get(H + '/hub/home', { maxRedirects: 0 })).status(), 200)
    }
    step('Account switch and interrupted logout')
    await login(a.page, P, b.username, password)
    const switched = { ...a, uid: b.uid, id: b.id }
    await manuscript(switched, links.url, project)
    if (full) {
      const other = await a.context.newPage()
      await require('./gitlab-sso.cjs')({ ...switched, page: other }, b.repo)
      await other.goto(H + '/hub/home')
      await other.getByText('u_' + b.id, { exact: true }).waitFor()
    }
    const stop = await a.request.post(P + '/logout', {
      form: { csrf: await a.page.locator('[name=csrf]').first().inputValue() },
      maxRedirects: 0,
    })
    assert.equal(stop.status(), 303)
    assert.equal((await a.request.get(P + '/api/me')).status(), 401)
    assert.equal((await status(a)).status(), 200)
    await a.page.goto(H + '/hub/logout')
    await a.page.waitForURL(P + '/login')
    assert.equal((await status(a)).status(), 401)
    assert.equal((await status(b)).status(), 200)
    step('OK CE')
  } finally {
    await browser.close()
  }
}
run().catch((err) => {
  console.error(
    stage,
    err.name,
    err.code,
    err.status,
    err.stack
      ?.split('\n')
      .filter((x) => x.includes('overleaf-browser'))
      .slice(-3),
  )
  if (err.stderr)
    console.error(
      String(err.stderr)
        .split('\n')
        .filter((x) => x.includes('Operator failed') || x.includes('at '))
        .slice(-4),
    )
  process.exitCode = 1
})
