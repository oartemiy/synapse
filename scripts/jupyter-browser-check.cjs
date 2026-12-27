const assert = require('node:assert/strict');
const { randomBytes, randomInt } = require('node:crypto');
const { setTimeout: sleep } = require('node:timers/promises');
const { chromium } = require('playwright');
const { register, login } = require('./browser-auth.cjs');
const {
  requireTestStand, withMissingImage, recreateStand, containers, checkIsolation,
} = require('./jupyter-compose.cjs');

const portal = 'http://portal.localhost:8080';
const hubURL = 'http://hub.localhost:8000';
const file = 'experiment-v1.ipynb';
const path = '/lab/tree/' + file;
const link = hubURL + '/hub/user-redirect' + path;
const suffix = randomBytes(5).toString('hex');
const password = randomBytes(24).toString('hex');
const status = (response, code) => assert.equal(response.status(), code);
const button = (page, name) => page.getByRole('button', {name, exact: true});
const anchor = (page, name) => page.getByRole('link', {name, exact: true});
let stage;
function step(message) {
  stage = message;
  console.log(message);
}

async function until(predicate) {
  for (let i = 0; i < 120; i++) {
    if (await predicate()) return;
    await sleep(500);
  }
  throw new Error('condition timed out');
}

async function account(browser, name) {
  const context = await browser.newContext();
  const page = await context.newPage();
  const username = name + suffix;
  await register(page, portal, username, password);
  await login(page, portal, username, password);
  const profile = await page.request.get(portal + '/api/me');
  status(profile, 200);
  const {id} = await profile.json();
  assert.match(id, /^[a-f0-9]{32}$/);
  const user = 'u_' + id;
  const base = hubURL + '/user/' + user;
  const hub = await context.newPage();
  await hub.goto(hubURL + '/hub/home');
  await hub.getByText(user, {exact: true}).waitFor();
  const lab = await context.newPage();
  const sockets = [];
  lab.on('websocket', ws => {
    if (ws.url().includes('/api/kernels/') && ws.url().includes('/channels')) sockets.push(ws);
  });
  return {page, username, id, base, hub, lab, sockets};
}

async function setup(a, b) {
  const owner = a.page;
  const title = 'Lab ' + suffix;
  await anchor(owner, 'Projects').click();
  await owner.getByLabel('Project name', {exact: true}).fill(title);
  await button(owner, 'Create project').click();
  await owner.getByText('No pages yet.', {exact: true}).waitFor();
  const api = portal + '/api' + new URL(owner.url()).pathname;
  const headers = {'X-CSRF-Token': await owner.locator('input[name=csrf]').first().inputValue()};
  status(await owner.request.post(api + '/invitations', {
    headers, data: {username: b.username, role: 'viewer'},
  }), 201);
  await anchor(b.page, 'Projects').click();
  await button(b.page, 'Accept invitation to ' + title).click();
  await b.page.waitForURL(owner.url());
  await anchor(owner, 'Create page').click();
  await owner.getByLabel('Title', {exact: true}).fill('Experiment');
  await owner.getByLabel('Text', {exact: true}).fill('[Python](' + link + ')');
  await button(owner, 'Save page').click();
  await anchor(owner, 'Python').waitFor();
  const url = owner.url();
  return {url, revoke: async () => {
    status(await owner.request.delete(api + '/members/' + b.id, {headers}), 204);
    status(await b.page.request.get(url), 404);
  }};
}

function cell(member) {
  return member.lab.locator('.jp-Notebook .jp-CodeCell').first();
}

async function openNotebook(member, url) {
  const {lab, base} = member;
  // Chromium may discard the old document without reporting a close event.
  member.sockets.length = 0;
  if (url) {
    status(await lab.goto(url), 200);
    assert.equal(await anchor(lab, 'Python').getAttribute('href'), link);
    await anchor(lab, 'Python').click();
  } else {
    await lab.goto(link);
  }
  await lab.waitForURL(base + path + '**', {timeout: 120000});
  await cell(member).locator('.cm-content').waitFor({timeout: 60000});
  await until(() => member.sockets.some(ws => !ws.isClosed()));
}

async function saved(member) {
  const response = await member.lab.request.get(member.base + '/api/contents/' + file, {maxRedirects: 0});
  status(response, 200);
  const notebook = (await response.json()).content;
  const first = notebook.cells[0];
  const text = value => Array.isArray(value) ? value.join('') : value;
  return text(first.source).includes(member.marker) && first.outputs.some(output =>
    output.name === 'stdout' && text(output.text).trim() === member.result);
}

async function editCell(member, code) {
  await cell(member).locator('.cm-content').click();
  await member.lab.keyboard.press('ControlOrMeta+a');
  await member.lab.keyboard.insertText(code);
}

async function signOut(page) {
  await page.goto(portal);
  await button(page, 'Sign out').click();
  await page.waitForURL(portal + '/login');
}

async function execute(member) {
  const n = randomInt(10000000, 99999999);
  member.marker = randomBytes(12).toString('hex');
  member.result = String(n * 7);
  await editCell(member, '# ' + member.marker + '\nprint(' + n + ' * 7)');
  await member.lab.keyboard.press('Control+Enter');
  await cell(member).locator('.jp-OutputArea-output').getByText(member.result, {exact: true}).waitFor();
  await member.lab.keyboard.press('ControlOrMeta+s');
  await until(() => saved(member));
}

async function stop(member) {
  const before = containers().length;
  await member.hub.goto(hubURL + '/hub/home');
  await member.hub.locator('#stop').click();
  await member.hub.locator('#start').waitFor({state: 'visible'});
  await until(() => member.sockets.at(-1).isClosed());
  // The Hub button can reappear while Docker is still stopping the old server.
  await member.lab.goto('about:blank');
  await until(() => containers().length === before - 1);
}

async function logout(a, b) {
  const probe = randomInt(100000000, 999999999);
  await editCell(a, 'print(' + probe + ' * 3)');
  const sockets = a.sockets.filter(ws => !ws.isClosed());
  assert.ok(sockets.length);
  const old = (await a.page.context().cookies(portal)).find(c => c.name === 'synapse_session');
  await signOut(a.page);
  status(await a.page.request.get(portal + '/api/me', {headers: {Cookie: old.name + '=' + old.value}}), 401);
  await until(() => sockets.every(ws => ws.isClosed()));
  for (const target of [hubURL + '/hub/home', a.base + path, a.base + '/api/kernels']) {
    const response = await a.page.request.get(target, {maxRedirects: 0});
    console.log('After logout', new URL(target).pathname.split('/').at(-1), response.status());
    assert.ok([302, 303, 401, 403, 424].includes(response.status()));
    if (!target.endsWith('/kernels')) {
      await a.hub.goto(target);
      await a.hub.waitForURL(portal + '/oidc/login**');
      await button(a.hub, 'Sign in').waitFor();
    }
  }
  // Lab may clear the old output locally. Only the fresh result would prove execution.
  // Try to execute in the still-open tab. A reconnect dialog may block input.
  assert.equal(containers().length, 1);
  await a.lab.keyboard.press('Control+Enter');
  await sleep(2000);
  assert.ok(!(await cell(a).locator('.jp-OutputArea').textContent()).includes(String(probe * 3)));
  await until(() => a.sockets.every(ws => ws.isClosed()));
  await a.lab.goto('about:blank');
  assert.equal(containers().length, 1);
  await execute(b);
}

async function checkDirectLogout(b) {
  step('Direct logout followed by a fresh authorization');
  await b.hub.goto(hubURL + '/hub/logout');
  await b.hub.waitForURL(portal + '/login');
  status(await b.page.request.get(portal + '/api/me'), 200);
  const callback = b.hub.waitForRequest(r => r.url().startsWith(hubURL + '/hub/oauth_callback?'));
  await Promise.all([callback, b.hub.goto(hubURL + '/hub/home')]);
  await b.hub.getByText('u_' + b.id, {exact: true}).waitFor();
}

async function checkAccountSwitch(a, b) {
  step('Change account in the first context');
  await login(a.page, portal, b.username, password);
  await a.hub.goto(hubURL + '/hub/home');
  await a.hub.getByText('u_' + b.id, {exact: true}).waitFor();
  const switched = {...b, page: a.page, hub: a.hub, lab: a.lab, sockets: a.sockets};
  await openNotebook(switched);
  assert.ok(await saved(switched));
  await stop(switched);
  return switched;
}

async function checkPendingLogout(a) {
  step('Logout while the default server is starting');
  const pending = a.lab.waitForResponse(r =>
    r.url().includes('/hub/spawn-pending/') && r.status() === 200);
  await a.lab.goto(link);
  await pending;
  await signOut(a.page);
  status(await a.page.request.get(portal + '/api/me'), 401);
  await a.hub.goto(hubURL + '/hub/home');
  await a.hub.waitForURL(portal + '/oidc/login**');
  assert.equal(containers().length, 0);
}

async function run() {
  requireTestStand();
  const browser = await chromium.launch({channel: process.env.SYNAPSE_BROWSER_CHANNEL || undefined});
  try {
    step('Independent accounts, Hub identities and shared page');
    const a = await account(browser, 'lab_a_');
    const b = await account(browser, 'lab_b_');
    assert.notEqual(a.id, b.id);
    const {url, revoke} = await setup(a, b);
    step('Recover from a missing image');
    await withMissingImage(async () => {
      await a.lab.goto(url);
      await Promise.all([
        a.lab.waitForResponse(r => r.url().startsWith(hubURL + '/hub/spawn/') && r.status() === 500),
        anchor(a.lab, 'Python').click(),
      ]);
    });
    for (const member of [a, b]) {
      step('Cold launch ' + member.username);
      await openNotebook(member, url);
      step('Execute and save ' + member.username);
      await execute(member);
    }
    step('Warm launch and isolation');
    checkIsolation(a, b);
    await openNotebook(a, url);
    assert.ok(await saved(a) && await saved(b));
    assert.notEqual(a.marker, b.marker);
    status(await b.page.request.get(a.base + path), 403);
    assert.ok([403, 404].includes((await b.page.request.get(a.base + '/api/kernels')).status()));
    await revoke();
    await openNotebook(b);
    assert.ok(await saved(b));
    step('Stop, restart and preserve home');
    await stop(a);
    await openNotebook(a, url);
    assert.ok(await saved(a));
    await stop(a);
    await stop(b);
    step('Recreate Compose without removing volumes');
    recreateStand();
    await openNotebook(a, url);
    await openNotebook(b);
    assert.ok(await saved(a) && await saved(b));
    step('Logout with live kernels');
    await logout(a, b);
    await checkDirectLogout(b);
    const switched = await checkAccountSwitch(a, b);
    await checkPendingLogout(switched);
    console.log('OK JupyterLab');
  } finally {
    await browser.close();
  }
}

run().catch(error => {
  // Keep OAuth URLs and request details out of test logs.
  const frames = error.stack.split('\n').filter(line =>
    line.trim().startsWith('at ') && /jupyter-(browser-check|compose)\.cjs:/.test(line));
  console.error(stage, error.name, frames.join(' '));
  process.exitCode = 1;
});
