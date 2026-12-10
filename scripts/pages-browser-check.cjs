const assert = require('node:assert/strict');
const { randomBytes } = require('node:crypto');
const { chromium } = require('playwright');
const { register, login } = require('./browser-auth.cjs');

const portal = process.env.SYNAPSE_TEST_PORTAL_URL || 'http://portal.localhost:8080';
const suffix = randomBytes(5).toString('hex');
const password = randomBytes(20).toString('hex');

function check(response, status) {
  assert.equal(response.status(), status, 'unexpected HTTP status');
}

async function openAccount(browser, username) {
  const page = await browser.newPage();
  await register(page, portal, username, password);
  await login(page, portal, username, password);
  return page;
}

async function acceptInvitation(page, project, name) {
  await page.getByRole('link', { name: 'Projects', exact: true }).click();
  await page.getByRole('button', { name: 'Accept invitation to ' + name, exact: true }).click();
  await page.waitForURL(project);
}

async function fillPage(page, title, text) {
  await page.getByLabel('Title', { exact: true }).fill(title);
  await page.getByLabel('Text', { exact: true }).fill(text);
}

async function run() {
  const channel = process.env.SYNAPSE_BROWSER_CHANNEL;
  const browser = await chromium.launch(channel ? { channel } : {});
  try {
    const editorName = 'pages_editor_' + suffix;
    const viewerName = 'pages_viewer_' + suffix;
    const owner = await openAccount(browser, 'pages_owner_' + suffix);
    const editor = await openAccount(browser, editorName);
    const viewer = await openAccount(browser, viewerName);
    const projectName = 'Research ' + suffix;
    await owner.getByRole('link', { name: 'Projects', exact: true }).click();
    await owner.getByLabel('Project name', { exact: true }).fill(projectName);
    await owner.getByRole('button', { name: 'Create project', exact: true }).click();
    await owner.getByText('No pages yet.', { exact: true }).waitFor();
    const project = owner.url();
    const projectID = new URL(project).pathname.split('/').at(-1);
    const api = portal + '/api/projects/' + projectID;
    const csrf = await owner.locator('input[name="csrf"]').first().inputValue();
    for (const [username, role] of [[editorName, 'editor'], [viewerName, 'viewer']]) {
      check(await owner.request.post(api + '/invitations', {
        headers: { 'X-CSRF-Token': csrf },
        data: { username, role },
      }), 201);
    }
    await acceptInvitation(editor, project, projectName);
    await acceptInvitation(viewer, project, projectName);
    await viewer.getByText('No pages yet.', { exact: true }).waitFor();
    assert.equal(await viewer.getByRole('link', { name: 'Create page', exact: true }).count(), 0);

    await owner.getByRole('link', { name: 'Create page', exact: true }).click();
    const original = '\n<script>hello</script>\nFirst notes';
    await fillPage(owner, 'Field notes', original);
    await owner.getByRole('button', { name: 'Save page', exact: true }).click();
    await owner.getByRole('heading', { name: 'Field notes', exact: true }).waitFor();
    const detail = owner.url();
    console.log('OK owner created a page through the portal');

    await viewer.reload();
    await viewer.getByRole('link', { name: 'Field notes', exact: true }).click();
    await viewer.waitForURL(detail);
    assert.equal(await viewer.locator('pre').textContent(), original);
    assert.equal(await viewer.locator('script').count(), 0);
    assert.equal(await viewer.getByRole('link', { name: 'Edit page', exact: true }).count(), 0);
    check(await viewer.request.get(detail + '/edit'), 403);
    console.log('OK viewer navigated to the page and saw escaped text');

    await owner.getByRole('link', { name: 'Edit page', exact: true }).click();
    assert.equal(await owner.getByLabel('Text', { exact: true }).inputValue(), original);
    await fillPage(owner, 'Owner draft', 'Unsaved owner draft');
    await editor.goto(detail);
    await editor.getByRole('link', { name: 'Edit page', exact: true }).click();
    await fillPage(editor, 'Updated notes', 'Saved by editor');
    await editor.getByRole('button', { name: 'Save page', exact: true }).click();
    await editor.waitForURL(detail);
    const response = owner.waitForResponse(res => res.request().method() === 'POST' && res.url() === detail + '/edit');
    await owner.getByRole('button', { name: 'Save page', exact: true }).click();
    check(await response, 409);
    await owner.getByRole('heading', { name: 'Your unsaved draft', exact: true }).waitFor();
    assert.equal(await owner.getByLabel('Text', { exact: true }).inputValue(), 'Unsaved owner draft');
    assert.equal(await owner.locator('pre').textContent(), 'Saved by editor');
    console.log('OK editor saved and the stale form preserved the owner draft');

    await viewer.reload();
    await viewer.getByRole('heading', { name: 'Updated notes', exact: true }).waitFor();
    assert.equal(await viewer.locator('pre').textContent(), 'Saved by editor');
    const profile = await viewer.request.get(portal + '/api/me');
    check(profile, 200);
    check(await owner.request.delete(api + '/members/' + (await profile.json()).id, {
      headers: { 'X-CSRF-Token': csrf },
    }), 204);
    check(await viewer.reload(), 404);
    check(await viewer.request.get(portal + '/api/me'), 200);
    console.log('OK revoked viewer lost page access with the same portal session');
  } finally {
    await browser.close();
  }
}

run().catch(error => {
  console.error(error.name + ': ' + error.message.split('\n')[0].replace(/https?:\/\/\S+/g, '[URL]'));
  process.exitCode = 1;
});
