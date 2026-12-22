const assert = require('node:assert/strict');
const { randomBytes } = require('node:crypto');
const { readFile } = require('node:fs/promises');
const { chromium } = require('playwright');
const { register, login } = require('./browser-auth.cjs');
const { attachStorage, compose, queryDatabase, restartDatabase } = require('./browser-compose.cjs');

const portal = 'http://portal.localhost:8080';
const key = () => randomBytes(16).toString('hex');
let step = 'setup';
function stage(name) {
  step = name;
  console.log('Checking ' + step);
}

async function run() {
  // Only the dedicated local test deployment may be restarted or backdated.
  assert.match(process.env.SYNAPSE_DEMO_COMPOSE_PROJECT || '', /^synapse-ft10-[a-z0-9-]+$/);
  assert.ok(process.env.SYNAPSE_DEMO_ENV_FILE && !process.env.SYNAPSE_TEST_PORTAL_BINARY);
  assert.ok(compose(['port', 'portal', '8080'], 'pipe').toString().includes('127.0.0.1:8080'));
  const browser = await chromium.launch({ channel: process.env.SYNAPSE_BROWSER_CHANNEL });
  try {
    const owner = await browser.newPage();
    const guest = await browser.newPage({ acceptDownloads: true });
    const password = key();
    const username = 'review_' + key().slice(0, 12);
    await register(owner, portal, username, password);
    await login(owner, portal, username, password);
    const headers = { 'X-CSRF-Token': await owner.locator('input[name=csrf]').first().inputValue() };
    async function write(method, url, data, expected, extra = {}) {
      const response = await owner.request.fetch(url, { method, data, headers: { ...headers, ...extra } });
      assert.equal(response.status(), expected);
      if (expected === 201 || expected === 200) return response.json();
    }
    const name = 'Review ' + key().slice(0, 10);
    const project = await write('POST', portal + '/api/projects', { name }, 201);
    const web = portal + '/projects/' + project.id;
    const api = portal + '/api/projects/' + project.id;
    attachStorage(project.id, 'local', true);
    attachStorage(project.id, 's3');
    const stores = await (await owner.request.get(api + '/storages')).json();
    const s3 = stores.find(item => item.label === 's3').id;
    const local = stores.find(item => item.label === 'local').id;
    const hidden = await write('POST', api + '/pages', { title: 'Conclusions', content: 'private-body' }, 201);
    const text = 'Temperature **20**. [Conclusions](/projects/' + project.id + '/pages/' + hidden.id +
      ') [external](https://private.invalid/path) <https://private.invalid/auto> ![image](https://private.invalid/image)\n\n<script>unsafe()</script>';
    const page = await write('POST', api + '/pages', { title: 'Method', content: text }, 201);
    const current = api + '/pages/' + page.id;
    await write('POST', current + '/comments', { text: 'private-discussion', revision: 1 }, 201, { 'Idempotency-Key': key() });
    async function upload(filename, bytes, previous) {
      const url = api + '/artifacts' + (previous ? '/' + previous.id + '/versions' : '');
      const r = await owner.request.post(url, { headers: { ...headers, 'Idempotency-Key': key() },
        multipart: { storage_id: local, file: { name: filename, mimeType: 'application/octet-stream', buffer: bytes } } });
      assert.equal(r.status(), 201);
      const file = await r.json();
      if (!previous) await write('PUT', current + '/attachments/' + file.id, undefined, 204);
      return file;
    }
    const csv = 'measurements.csv';
    const bytes2 = Buffer.from('t,value\n1,20\n');
    const bytes3 = Buffer.from('t,value\n1,22\n');
    const v1 = await upload(csv, Buffer.from('old'));
    const v2 = await upload(csv, bytes2, v1);
    const draft = await upload('draft.pdf', Buffer.from('draft'));
    async function move(file, storage) {
      const moved = await write('PUT', api + '/artifacts/' + file.id + '/storage', { storage_id: storage }, 200);
      assert.equal(moved.storage_id, storage);
      assert.equal(moved.version_id, file.version_id);
    }
    const issue = (revision, files) => write('POST', api + '/guest-links', {
      page_id: page.id, revision, version_ids: files.map(f => f.version_id),
    }, 201, { 'Idempotency-Key': key() });
    const publish = revision => write('POST', api + '/publications', { pages: [
      { page_id: page.id, revision, version_ids: [v2.version_id] },
    ] }, 201);
    const download = (link, file) => link.url + '/files/' + file.version_id + '/download';
    async function checkBytes(url, bytes) {
      const r = await guest.request.get(url);
      assert.equal(r.status(), 200);
      assert.deepEqual(await r.body(), bytes);
    }
    async function denied(url) {
      for (const method of ['GET', 'HEAD']) {
        const r = await guest.request.fetch(url, { method, maxRedirects: 0 });
        assert.equal(r.status(), 404);
        assert.equal(r.headers()['referrer-policy'], 'no-referrer');
        assert.equal(r.headers()['cache-control'], 'no-store');
        assert.ok(!r.headers()['content-disposition']);
        if (method === 'GET') assert.ok((await r.text()) === 'Not found\n');
      }
    }
    async function closed(link, file) {
      await denied(link.url);
      await denied(download(link, file));
    }

    stage('owner form, isolated guest, private Markdown and direct download');
    await owner.goto(web);
    await owner.locator('li').filter({ hasText: 'Method' }).getByRole('link', { name: 'Share a page' }).click();
    assert.equal(await owner.getByLabel('Days of access').inputValue(), '7');
    assert.equal(await owner.locator('input[type=checkbox]:checked').count(), 0);
    await owner.getByRole('checkbox', { name: /measurements.csv · v2/ }).check();
    await owner.getByRole('button', { name: 'Create guest link' }).click();
    const a = { url: await owner.getByLabel('Guest link', { exact: true }).inputValue(), id: await owner.locator('code').innerText() };
    assert.ok(a.url.startsWith(portal + '/g/'));
    const saved = download(a, v2);
    await checkBytes(saved, bytes2);
    const unexpected = [];
    guest.on('request', req => { if (!req.url().startsWith(portal + '/')) unexpected.push(true); });
    const doc = await guest.goto(a.url);
    assert.equal(doc.status(), 200);
    assert.equal(doc.headers()['referrer-policy'], 'no-referrer');
    assert.equal(await guest.locator('a').count(), 1);
    assert.equal(await guest.locator('article a, img, script, form').count(), 0);
    const html = await guest.content();
    for (const marker of ['draft.pdf', 'private.invalid', hidden.id, project.id, 'unsafe()', 'private-body', 'private-discussion', draft.version_id]) {
      assert.ok(!html.includes(marker));
    }
    assert.equal(unexpected.length, 0);
    assert.equal((await guest.context().cookies()).length, 0);
    const [received, request] = await Promise.all([
      guest.waitForEvent('download'), guest.waitForRequest(req => req.url() === saved),
      guest.getByRole('link').click(),
    ]);
    assert.ok(!(await request.allHeaders()).referer);
    assert.deepEqual(await readFile(await received.path()), bytes2);
    assert.equal(received.suggestedFilename(), csv);
    await denied(download(a, draft));
    await denied(download(a, v1));
    assert.equal((await guest.request.get(current)).status(), 401);
    assert.equal((await guest.request.get(portal + v2.version_download_url)).status(), 401);
    const catalog = portal + '/publications';
    await guest.goto(catalog);
    assert.ok(!(await guest.content()).includes(name));
    const empty = await issue(1, []);
    await guest.goto(empty.url);
    assert.equal(await guest.locator('a').count(), 0);
    await denied(download(empty, v2));

    stage('local to MinIO, public snapshot and independent re-publication');
    await move(v2, s3);
    await checkBytes(saved, bytes2);
    await move(v2, local);
    await checkBytes(saved, bytes2);
    const first = await publish(1);
    const publicURL = catalog + '/' + first.id;
    await guest.goto(catalog);
    await guest.getByRole('link', { name, exact: true }).click();
    await guest.waitForURL(publicURL);
    const publicFile = new URL(await guest.getByRole('link', { name: /measurements.csv/ }).getAttribute('href'), portal).href;
    await checkBytes(publicFile, bytes2);
    const etag = (await owner.request.get(current)).headers().etag;
    await write('PUT', current, { title: 'Revised', content: 'Temperature 22' }, 204, { 'If-Match': etag });
    const v3 = await upload(csv, bytes3, v2);
    await upload('new.txt', Buffer.from('new'));
    await move(v3, s3);
    await guest.goto(publicURL);
    assert.ok((await guest.locator('pre').innerText()).includes('20'));
    const second = await publish(2);
    await guest.goto(catalog + '/' + second.id);
    assert.equal(await guest.locator('pre').innerText(), 'Temperature 22');
    await guest.goto(a.url);
    assert.equal(await guest.locator('h1').innerText(), 'Method');
    assert.equal(await guest.locator('strong').innerText(), '20');
    assert.equal(await guest.locator('a').count(), 1);
    await checkBytes(saved, bytes2);
    await denied(download(a, v3));
    const b = await issue(2, [v3, draft]);
    await guest.goto(b.url);
    assert.equal(await guest.locator('h1').innerText(), 'Revised');
    await checkBytes(download(b, v3), bytes3);
    await checkBytes(download(b, draft), Buffer.from('draft'));
    await denied(download(b, v2));

    stage('expiry, owner revocation, restart with the same volumes');
    const expired = await issue(2, [v3]);
    assert.match(expired.id, /^[0-9a-f]{32}$/);
    await checkBytes(download(expired, v3), bytes3);
    queryDatabase("UPDATE guest_links SET created_at=created_at-interval '8 days', expires_at=expires_at-interval '8 days' WHERE id='" + expired.id + "'::uuid");
    await closed(expired, v3);
    const secrets = [a, b, empty, expired].map(g => new URL(g.url).pathname.split('/').at(-1));
    await owner.goto(web + '/guest-links');
    const list = await owner.content();
    assert.ok((await owner.locator('section').filter({ hasText: expired.id }).innerText()).includes('expired'));
    const catalogHTML = await (await guest.request.get(catalog)).text();
    assert.ok(!catalogHTML.includes('/g/') && secrets.every(secret => !catalogHTML.includes(secret)));
    assert.ok(secrets.every(secret => !list.includes(secret)));
    const grant = owner.locator('section').filter({ hasText: a.id });
    await grant.locator('summary').click();
    await grant.getByRole('button', { name: 'Confirm revocation' }).click();
    await grant.getByText(/revoked/).first().waitFor();
    async function verify() {
      await closed(a, v2);
      await closed(expired, v3);
      assert.equal((await guest.goto(b.url)).status(), 200);
      await checkBytes(download(b, v3), bytes3);
      await checkBytes(publicFile, bytes2);
      assert.equal((await owner.request.get(current)).status(), 200);
      assert.equal((await guest.goto(catalog)).status(), 200);
      assert.ok((await guest.content()).includes(first.id));
    }
    await verify();
    restartDatabase();
    await verify();
    await write('DELETE', api + '/publications/' + first.id, undefined, 204);
    assert.equal((await guest.request.get(publicURL)).status(), 404);
    assert.equal((await guest.request.get(publicFile)).status(), 404);
    await checkBytes(download(b, v3), bytes3);
    await write('DELETE', api + '/artifacts/' + v3.id, undefined, 204, { 'X-Confirm-Delete': 'yes' });
    assert.equal((await guest.goto(b.url)).status(), 200);
    assert.equal(await guest.locator('a').count(), 1);
    await denied(download(b, v3));
    await checkBytes(download(b, draft), Buffer.from('draft'));
    await write('DELETE', api + '/guest-links/' + b.id, undefined, 204);
    await closed(b, draft);
    await write('DELETE', api + '/guest-links/' + empty.id, undefined, 204);
    await denied(empty.url);
    const logs = compose(['logs', '--no-color', 'portal', 'db'], 'pipe').toString();
    assert.ok(secrets.every(secret => !logs.includes(secret)));
    console.log('PASS FT-10 and all five scenarios of section 8.8');
  } finally {
    await browser.close();
  }
}

// Playwright errors may contain the full bearer URL, response or DOM.
run().catch(error => {
  console.error('FAIL at ' + step + ' (' + error.name + ')');
  const location = error.stack?.match(/guest-links-browser-check\.cjs:(\d+):/);
  if (location) console.error('Check line ' + location[1]);
  process.exitCode = 1;
});
