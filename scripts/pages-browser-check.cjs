const assert = require('node:assert/strict');
const { execFileSync } = require('node:child_process');
const { randomBytes } = require('node:crypto');
const { readFile } = require('node:fs/promises');
const { chromium } = require('playwright');
const { register, login } = require('./browser-auth.cjs');

const portal = process.env.SYNAPSE_TEST_PORTAL_URL || 'http://portal.localhost:8080';
const suffix = randomBytes(5).toString('hex');
const password = randomBytes(20).toString('hex');
const externalURL = 'https://gitlab.com/gitlab-org/gitlab';
const filename = 'измерения.csv';
const fileBytes = Buffer.from('sample,value\n1,2\n');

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

async function savePage(page, title) {
  await page.getByRole('button', { name: 'Save page', exact: true }).click();
  await page.getByRole('heading', { name: title, exact: true }).waitFor();
  return page.url();
}

function attachStorage(projectID) {
  const args = ['storage', 'attach', '--project', projectID, '--backend', 'local', '--class', 'hot', '--default'];
  const binary = process.env.SYNAPSE_TEST_PORTAL_BINARY;
  if (binary) {
    execFileSync(binary, args, { stdio: 'inherit' });
    return;
  }
  const composeProject = process.env.SYNAPSE_DEMO_COMPOSE_PROJECT;
  execFileSync('docker', ['compose', '--env-file', process.env.SYNAPSE_DEMO_ENV_FILE || 'deployments/.env',
    '-f', 'deployments/compose.yaml', ...(composeProject ? ['-p', composeProject] : []),
    'exec', '-T', 'portal', 'synapse', ...args], { stdio: 'inherit' });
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
    await owner.getByRole('link', { name: 'Create page', exact: true }).click();
    await fillPage(owner, 'Методика', 'Описание эксперимента.');
    const methodology = await savePage(owner, 'Методика');
    assert.equal(await owner.locator('.page-content p').textContent(), 'Описание эксперимента.');
    await owner.getByRole('link', { name: 'Back to project', exact: true }).click();
    await owner.getByRole('link', { name: 'Create page', exact: true }).click();
    await fillPage(owner, 'Результаты', 'Собранные измерения.');
    const results = await savePage(owner, 'Результаты');
    const resultsPath = new URL(results).pathname;
    console.log('OK owner created both pages and plain text still rendered');

    await owner.goto(methodology + '/edit');
    const text = owner.getByLabel('Text', { exact: true });
    const draft = [
      '## Эксперимент', '', '- **Выборка**', '- *Измерения*', '',
      '```python', 'print("trial")', '```', '',
      '[Репозиторий GitLab](' + externalURL + ')', '',
      '<script>document.body.replaceChildren()</script>', '',
      '[Небезопасная ссылка](javascript:void%280%29)', '',
    ].join('\n') + '\n';
    await text.fill(draft);
    const choices = owner.getByLabel('Project page', { exact: true });
    assert.deepEqual(await choices.locator('option').allTextContents(), ['Choose a page', 'Результаты']);
    await choices.selectOption({ label: 'Результаты' });
    await owner.getByRole('button', { name: 'Insert link', exact: true }).click();
    const markdown = draft + '[Результаты](' + resultsPath + ')';
    assert.equal(await text.inputValue(), markdown);
    await savePage(owner, 'Методика');

    attachStorage(projectID);
    await owner.goto(project + '/artifacts');
    await owner.getByLabel('File (up to 100 MiB)', { exact: true }).setInputFiles({
      name: filename, mimeType: 'text/csv', buffer: fileBytes,
    });
    await owner.getByRole('button', { name: 'Upload file', exact: true }).click();
    await owner.getByRole('link', { name: filename, exact: true }).waitFor();
    await owner.goto(methodology);
    await owner.getByLabel('Project artifact', { exact: true }).selectOption({ label: filename + ' (' + fileBytes.length + ' bytes)' });
    await owner.getByRole('button', { name: 'Attach file', exact: true }).click();
    await owner.getByRole('link', { name: filename, exact: true }).waitFor();
    console.log('OK owner inserted the project link, saved Markdown and attached a file');

    await acceptInvitation(editor, project, projectName);
    await acceptInvitation(viewer, project, projectName);
    assert.equal(await viewer.getByRole('link', { name: 'Create page', exact: true }).count(), 0);
    await viewer.getByRole('link', { name: 'Методика', exact: true }).click();
    await viewer.waitForURL(methodology);
    await viewer.getByRole('heading', { name: 'Эксперимент', exact: true }).waitFor();
    assert.equal(await viewer.locator('.page-content li strong').textContent(), 'Выборка');
    assert.equal(await viewer.locator('.page-content li em').textContent(), 'Измерения');
    assert.equal(await viewer.locator('.page-content pre code').textContent(), 'print("trial")\n');
    assert.equal(await viewer.getByRole('link', { name: 'Репозиторий GitLab' }).getAttribute('href'), externalURL);
    assert.equal(await viewer.getByRole('link', { name: 'Небезопасная ссылка' }).count(), 0);
    assert.equal(await viewer.locator('script').count(), 0);
    assert.equal(await viewer.getByRole('link', { name: 'Edit page', exact: true }).count(), 0);
    check(await viewer.request.get(methodology + '/edit'), 403);
    const restPage = await viewer.request.get(portal + '/api' + new URL(methodology).pathname);
    check(restPage, 200);
    assert.equal((await restPage.json()).content, markdown);
    const attached = viewer.getByRole('link', { name: filename, exact: true });
    const downloadURL = new URL(await attached.getAttribute('href'), portal).href;
    const [download] = await Promise.all([viewer.waitForEvent('download'), attached.click()]);
    assert.equal(download.suggestedFilename(), filename);
    assert.deepEqual(await readFile(await download.path()), fileBytes);
    const relatedPage = viewer.getByRole('link', { name: 'Результаты', exact: true });
    const savedLink = new URL(await relatedPage.getAttribute('href'), portal).href;
    await relatedPage.click();
    await viewer.waitForURL(results);
    await viewer.getByRole('heading', { name: 'Результаты', exact: true }).waitFor();
    console.log('OK viewer followed the link, read rendered Markdown and downloaded matching bytes');

    await editor.goto(results + '/edit');
    await fillPage(editor, 'Черновик', 'Несохранённая правка');
    await owner.goto(results + '/edit');
    assert.equal(await owner.getByLabel('Text', { exact: true }).inputValue(), 'Собранные измерения.');
    await owner.getByLabel('Title', { exact: true }).fill('Результаты эксперимента');
    assert.equal(await savePage(owner, 'Результаты эксперимента'), results);
    const response = editor.waitForResponse(res => res.request().method() === 'POST' && res.url() === results + '/edit');
    await editor.getByRole('button', { name: 'Save page', exact: true }).click();
    check(await response, 409);
    await editor.getByRole('heading', { name: 'Your unsaved draft', exact: true }).waitFor();
    assert.equal(await editor.getByLabel('Text', { exact: true }).inputValue(), 'Несохранённая правка');
    await viewer.goto(methodology);
    await relatedPage.click();
    await viewer.waitForURL(results);
    await viewer.getByRole('heading', { name: 'Результаты эксперимента', exact: true }).waitFor();
    console.log('OK stale edit returned 409 and the same link opened the renamed page');

    const profile = await viewer.request.get(portal + '/api/me');
    check(profile, 200);
    check(await owner.request.delete(api + '/members/' + (await profile.json()).id, {
      headers: { 'X-CSRF-Token': csrf },
    }), 204);
    check(await viewer.goto(savedLink), 404);
    check(await viewer.request.get(downloadURL), 404);
    check(await viewer.request.get(portal + '/api/me'), 200);
    console.log('OK saved page and file URLs returned 404 with the same portal session');
  } finally {
    await browser.close();
  }
}

run().catch(error => {
  console.error(error.name + ': ' + error.message.split('\n')[0].replace(/https?:\/\/\S+/g, '[URL]'));
  process.exitCode = 1;
});
