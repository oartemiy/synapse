const assert = require('node:assert/strict');
const { randomBytes } = require('node:crypto');
const { chromium } = require('playwright');

const portal = 'http://portal.localhost:8080';
const hub = 'http://hub.localhost:8000';
const admin = process.env.SYNAPSE_DEMO_ADMIN || 'admin';
const adminPassword = process.env.SYNAPSE_DEMO_ADMIN_PASSWORD;
const suffix = randomBytes(5).toString('hex');
const memberPassword = randomBytes(20).toString('hex');

function requireStatus(response, expected) {
  assert.equal(response.status(), expected, 'unexpected HTTP status');
}

async function login(page, username, password) {
  await page.goto(portal);
  await page.getByLabel('Username', { exact: true }).fill(username);
  await page.getByLabel('Password', { exact: true }).fill(password);
  await page.getByRole('button', { name: 'Sign in' }).click();
  await page.waitForURL(portal + '/');
  await page.getByRole('heading', { name: username, exact: true }).waitFor();
}

async function checkHub(page, subject) {
  await page.waitForURL(hub + '/hub/home');
  const username = 'u_' + subject;
  await page.getByText(username, { exact: true }).waitFor();
}

async function run() {
  assert.ok(adminPassword, 'set SYNAPSE_DEMO_ADMIN_PASSWORD using a silent prompt');
  const channel = process.env.SYNAPSE_BROWSER_CHANNEL;
  const browser = await chromium.launch(channel ? { channel } : {});
  try {
    const adminPage = await browser.newPage();
    await login(adminPage, admin, adminPassword);
    const members = [`member_a_${suffix}`, `member_b_${suffix}`];
    for (const username of members) {
      await adminPage.getByLabel('Member username').fill(username);
      await adminPage.getByLabel('Member password').fill(memberPassword);
      await adminPage.getByRole('button', { name: 'Create member' }).click();
      await adminPage.getByRole('status').getByText(`Member ${username} created.`).waitFor();
    }
    console.log('OK administrator created two participants');

    const pages = [];
    const profiles = [];
    for (const username of members) {
      const page = await browser.newPage(); // Each new page uses its own browser context.
      requireStatus(await page.request.get(portal + '/api/me'), 401);
      await login(page, username, memberPassword);
      const response = await page.request.get(portal + '/api/me');
      requireStatus(response, 200);
      const profile = await response.json();
      assert.equal(profile.username, username);
      assert.equal(profile.role, 'member');
      assert.match(profile.id, /^[0-9a-f]{32}$/);

      await page.getByRole('link', { name: 'Open JupyterHub' }).click();
      await checkHub(page, profile.id);
      // No portal credentials are entered after following the link.
      pages.push(page);
      profiles.push(profile);
    }
    assert.notEqual(profiles[0].id, profiles[1].id);
    console.log('OK Chrome SSO reached Hub Home as two different subjects in independent contexts');

    const [first, second] = pages;
    const saved = (await first.context().cookies(portal)).find(cookie => cookie.name === 'synapse_session');
    assert.ok(saved, 'portal session cookie missing');
    await first.goto(portal);
    await first.getByRole('button', { name: 'Sign out' }).click();
    await first.waitForURL(portal + '/login');
    await first.getByRole('button', { name: 'Sign in' }).waitFor();
    requireStatus(await first.request.get(portal + '/api/me', {
      headers: { Cookie: `${saved.name}=${saved.value}` },
    }), 401);
    console.log('OK portal rejects the previous session after logout');

    await first.goto(hub + '/hub/home');
    await first.waitForURL(url => url.origin === portal && url.pathname === '/oidc/login');
    await first.getByRole('button', { name: 'Sign in' }).waitFor();
    await second.reload();
    await checkHub(second, profiles[1].id);
    console.log('OK Hub requires a new portal login after logout, and the independent session still works');

    await second.goto(hub + '/hub/logout');
    await second.waitForURL(portal + '/login');
    requireStatus(await second.request.get(portal + '/api/me'), 200);
    await second.goto(hub + '/hub/home');
    await checkHub(second, profiles[1].id);
    console.log('OK direct Hub logout leaves the portal session active and SSO can sign in again');
  } finally {
    await browser.close();
  }
}

run().catch(error => {
  // A browser error can contain the OAuth URL, including a short-lived code.
  console.error(error.name + ': ' + error.message.split('\n')[0].replace(/https?:\/\/\S+/g, '[URL]'));
  process.exitCode = 1;
});
