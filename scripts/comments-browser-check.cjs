// Use an isolated Compose project. This test restarts its database and portal.
const assert = require('node:assert/strict');
const { run } = require('./artifacts-browser-check.cjs');

const pageText = 'Repeat three times <script>throw 1</script>';
const fileText = 'Second row needs units';
let savedLink;

function historyURL(url) {
  return url.replace('/api/projects/', '/projects/').replace(/\/download$/, '/versions');
}

async function post(page, path, text) {
  assert.equal((await page.goto(path)).status(), 200);
  await page.locator('#comment-text').fill(text);
  const [response] = await Promise.all([
    page.waitForResponse(r => r.request().method() === 'POST' && r.url().endsWith('/comments')),
    page.getByRole('button', { name: 'Post comment', exact: true }).click(),
  ]);
  assert.equal(response.status(), 303);
  await page.waitForURL(/\?comment_at=[a-f0-9]{32}#comment-/);
  await page.locator('article').getByText(text, { exact: true }).first().waitFor();
  assert.equal(await page.locator('article script').count(), 0);
  return page.url();
}

async function beforePublication({ editor, owner, detail, directURL, api, csrf }) {
  const feed = async () => (await owner.request.get(api + '/activity')).json();
  const earlier = await feed();
  await post(editor, detail, pageText);
  savedLink = await post(editor, historyURL(directURL), fileText);
  await editor.reload();
  assert.equal(await editor.locator('article').count(), 1);
  await post(owner, historyURL(directURL), 'Another comment');
  assert.deepEqual(await feed(), earlier);
  // A second attachment must not expose the file discussion on either page.
  const headers = { 'X-CSRF-Token': csrf };
  const created = await owner.request.post(api + '/pages', { headers, data: { title: 'Second page', content: '' } });
  assert.equal(created.status(), 201);
  const second = api + '/pages/' + (await created.json()).id;
  const fileID = new URL(directURL).pathname.split('/').at(-2);
  assert.equal((await owner.request.put(second + '/attachments/' + fileID, { headers })).status(), 204);
  for (const path of [detail, second.replace('/api/projects/', '/projects/')]) {
    await owner.goto(path);
    assert.ok(!(await owner.content()).includes(fileText));
    await owner.getByRole('link', { name: 'Versions for данные.csv', exact: true }).click();
    await owner.getByText(fileText, { exact: true }).waitFor();
  }
}

async function check({ viewer, owner, editor, anonymous, outsider, api, directURL, detail, published,
  csrf, backend, compose, loginViewer }) {
  const file = directURL.replace(/\/download$/, '');
  const comments = file + '/comments';
  const viewerID = (await (await viewer.request.get(new URL('/api/me', api).href)).json()).id;
  const headers = { 'X-CSRF-Token': csrf };
  const rule = async access => assert.equal((await owner.request.put(file + '/permissions/' + viewerID, { headers, data: { access } })).status(), 204);
  const first = await (await viewer.request.get(comments + '?limit=1')).json();
  assert.equal(first.version_number, 3);
  assert.match(first.next_before, /^[a-f0-9]{32}$/);
  const cursor = comments + '?before=' + first.next_before;
  assert.equal((await anonymous.request.get(comments)).status(), 401);
  assert.equal((await outsider.request.get(comments)).status(), 404);
  const snapshot = await (await anonymous.request.get(published.publicURL)).text();
  assert.ok(!snapshot.includes('Repeat three times') && !snapshot.includes(fileText));
  await rule('edit');
  assert.equal((await viewer.goto(savedLink)).status(), 200);
  await viewer.getByText(fileText, { exact: true }).waitFor();
  assert.match(await viewer.locator('article').first().innerText(), /v2/);
  assert.equal(await viewer.locator('#comment-text').count(), 0);
  await rule('deny');
  assert.equal((await viewer.reload()).status(), 404);
  assert.equal((await viewer.request.get(cursor)).status(), 404);
  await viewer.goto(detail);
  await viewer.getByText(pageText, { exact: true }).waitFor();
  assert.ok(!(await viewer.content()).includes('данные.csv'));
  await rule('view');
  assert.equal((await viewer.request.get(cursor)).status(), 200);
  const digest = () => compose(['exec', '-T', 'db', 'psql', '-U', 'synapse', '-d', 'synapse', '-Atc',
    'SELECT md5(jsonb_agg(c ORDER BY seq)::text) FROM comments c'], 'pipe').toString().trim();
  const keys = async () => (await viewer.request.get(new URL('/keys', api).href)).json();
  const before = digest();
  const jwks = await keys();
  compose(['stop', 'portal']);
  compose(['restart', 'db']);
  compose(['up', '-d', '--no-build', '--wait', 'db']);
  compose(['up', '-d', '--no-build', '--wait', 'portal']);
  assert.equal(digest(), before);
  assert.deepEqual(await keys(), jwks);
  await viewer.context().clearCookies();
  await loginViewer();
  assert.equal((await viewer.goto(savedLink)).status(), 200);
  await viewer.getByText(fileText, { exact: true }).waitFor();
  assert.equal((await owner.request.delete(file, { headers: { ...headers, 'X-Confirm-Delete': 'yes' } })).status(), 204);
  for (const user of [viewer, editor, owner]) {
    assert.equal((await user.request.get(savedLink)).status(), 404);
    assert.equal((await user.request.get(cursor)).status(), 404);
  }
  assert.equal(digest(), before);
  assert.equal((await owner.request.delete(api + '/members/' + viewerID, { headers })).status(), 204);
  assert.equal((await viewer.goto(detail)).status(), 404);
  console.log('OK comments, permissions, two attachments, private snapshot boundary, restart and deletion on ' + backend);
}

assert.ok(process.env.SYNAPSE_DEMO_COMPOSE_PROJECT, "Set a dedicated test Compose project before restarting its database");
run(check, beforePublication).catch(error => { console.error(error); process.exitCode = 1; });
