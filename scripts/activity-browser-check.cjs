const assert = require('node:assert/strict');
const { run } = require('./artifacts-browser-check.cjs');

async function checkActivity({ owner, viewer, editor, anonymous, outsider, viewerName, api, projectURL,
  directURL, oldVersionURL, published, newerData, restartPortal, csrf, backend }) {
  const feed = api + '/activity';
  const html = projectURL + '/activity';
  const history = directURL.replace('/api/projects/', '/projects/').replace(/\/download$/, '/versions');
  const fileID = new URL(directURL).pathname.split('/').at(-2);
  const viewerID = (await (await viewer.request.get(new URL('/api/me', api).href)).json()).id;
  const label = 'Restricted results ' + fileID.slice(-8);

  async function read(page, query = '') {
    const response = await page.request.get(feed + query);
    assert.equal(response.status(), 200);
    assert.equal(response.headers()['cache-control'], 'no-store');
    const result = await response.json();
    for (const entry of result.items) {
      assert.ok(entry.actor.username && entry.object.id && entry.type && Date.parse(entry.recorded_at));
    }
    return result;
  }

  async function hidden(page, query = '') {
    const result = await read(page, query);
    assert.equal((await page.goto(html + query)).status(), 200);
    for (const text of [JSON.stringify(result), await page.content()]) {
      for (const secret of [fileID, label, 'данные.csv', 'permission.', viewerName]) {
        assert.ok(!text.includes(secret), 'hidden activity leaked');
      }
    }
  }

  assert.equal((await anonymous.request.get(feed)).status(), 401);
  assert.equal((await outsider.request.get(feed)).status(), 404);
  await owner.goto(projectURL);
  await owner.getByRole('link', { name: 'Activity', exact: true }).click();
  await owner.waitForURL(html);
  await owner.getByText('Activity', { exact: true }).first().waitFor();
  await viewer.goto(html + '?limit=1');
  const first = await read(viewer, '?limit=1');
  assert.match(first.next_cursor, /^[a-f0-9]{32}$/);
  assert.equal(first.items[0].version_number, 3);
  const older = '?limit=1&cursor=' + first.next_cursor;
  await viewer.getByRole('link', { name: 'Older events' }).click();
  assert.equal(new URL(viewer.url()).searchParams.get('cursor'), first.next_cursor);
  assert.equal(await viewer.locator('ol > li').count(), 1);

  await editor.goto(history);
  await editor.getByLabel('Display name').fill(label);
  await editor.getByRole('button', { name: 'Save details' }).click();
  await editor.getByRole('heading', { name: 'Versions of ' + label }).waitFor();
  await owner.goto(history);
  const field = owner.getByRole('combobox', { name: 'Access for ' + viewerName, exact: true });
  async function setAccess(rule) {
    await field.selectOption(rule);
    await Promise.all([
      owner.waitForResponse(r => r.request().method() === 'POST' && r.url().includes('/permissions/') && r.status() === 303),
      field.locator('xpath=ancestor::form').getByRole('button', { name: 'Save access' }).click(),
    ]);
    await owner.waitForLoadState();
  }
  for (const rule of ['edit', 'view', 'deny']) await setAccess(rule);
  const events = (await read(owner)).items.filter(e => e.object.id === fileID);
  assert.deepEqual(events.map(e => e.type), [
    'permission.revoked', 'permission.changed', 'permission.granted', 'artifact.details_updated',
    'artifact.version_added', 'artifact.version_added', 'artifact.added',
  ]);
  assert.equal(events[0].subject.username, viewerName);
  assert.deepEqual(events.slice(-3).map(e => e.version_number), [3, 2, 1]);
  await hidden(viewer);
  await hidden(viewer, older);
  assert.equal((await viewer.request.head(directURL)).status(), 404);
  await setAccess('view');
  const restored = (await read(viewer)).items.filter(e => e.object.id === fileID);
  assert.deepEqual(restored.map(e => e.type), events.slice(3).map(e => e.type));
  assert.equal((await viewer.request.get(oldVersionURL)).status(), 200);

  await owner.getByRole('checkbox', { name: 'Delete all versions of ' + label, exact: false }).check();
  await owner.getByRole('button', { name: 'Delete file', exact: true }).click();
  await owner.waitForURL(projectURL + '/artifacts');
  const deleted = await read(owner);
  assert.equal(deleted.items[0].type, 'artifact.deleted');
  for (const entry of deleted.items.filter(e => e.object.id === fileID)) {
    assert.equal(entry.object.deleted, true);
    assert.equal(entry.object.href, null);
  }
  await owner.goto(html);
  await owner.getByText('deleted file', { exact: false }).first().waitFor();
  await hidden(viewer);
  await hidden(editor);
  for (const url of [directURL, oldVersionURL]) {
    assert.equal((await owner.request.get(url)).status(), 404);
    assert.equal((await editor.request.head(url)).status(), 404);
  }
  await restartPortal(owner);
  assert.deepEqual(await read(owner), deleted);
  await hidden(viewer, older);
  assert.deepEqual(await (await anonymous.request.get(published.publishedFileURL)).body(), newerData);
  const headers = { 'X-CSRF-Token': csrf };
  const publicationID = new URL(published.publicURL).pathname.split('/').at(-1);
  assert.equal((await owner.request.delete(api + '/publications/' + publicationID, { headers })).status(), 204);
  assert.equal((await anonymous.request.get(published.publishedFileURL)).status(), 404);
  assert.equal((await owner.request.delete(api + '/members/' + viewerID, { headers })).status(), 204);
  assert.equal((await viewer.request.get(feed + older)).status(), 404);
  console.log('OK activity (' + backend + '): seven local events, live ACL, cursor, deletion, restart and snapshot revocation');
}

run(checkActivity).catch(error => {
  console.error(error);
  process.exitCode = 1;
});
