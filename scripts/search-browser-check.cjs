// The shared fixture creates a project, three file versions and a public snapshot.
const assert = require('node:assert/strict');
const { run } = require('./artifacts-browser-check.cjs');

async function checkSearch({ owner, editor, viewer, outsider, anonymous, projectURL, api, directURL,
  csrf, backend, compose }) {
  const html = projectURL + '/search';
  const rest = api + '/search';
  const headers = { 'X-CSRF-Token': csrf };
  const file = directURL.replace(/\/download$/, '');
  const fileID = file.split('/').at(-1);
  const viewerID = (await (await viewer.request.get(new URL('/api/me', api).href)).json()).id;
  const label = 'Таблица опыта';
  const title = 'Методика опыта';
  const content = 'Порог срабатывания <script>invalid()</script>';
  const created = await owner.request.post(api + '/pages', { headers, data: { title, content } });
  assert.equal(created.status(), 201);
  const pageID = (await created.json()).id;
  assert.equal((await owner.request.patch(file, { headers, data: { display_name: label } })).status(), 200);
  const cases = [['методик', pageID], ['РОГ СРАБ', pageID], ['НЫЕ.CSV', fileID], ['таблиц', fileID]];
  const url = (path, q) => path + '?' + new URLSearchParams({ q });
  const rule = async access => {
    const response = await owner.request.put(file + '/permissions/' + viewerID, { headers, data: { access } });
    assert.equal(response.status(), 204);
  };
  async function verify(denied) {
    for (const [query, id] of cases) {
      const result = await viewer.request.get(url(rest, query));
      assert.equal(result.status(), 200);
      const data = await result.json();
      await viewer.goto(projectURL);
      await viewer.getByRole('link', { name: 'Search materials', exact: true }).click();
      await viewer.getByRole('searchbox').fill(query);
      await viewer.getByRole('button', { name: 'Search', exact: true }).click();
      await viewer.getByRole('heading', { name: 'Results' }).waitFor();
      if (denied && id === fileID) {
        assert.deepEqual(data, { items: [] });
        await viewer.getByText('No matching materials.', { exact: true }).waitFor();
        for (const secret of [fileID, label, 'данные.csv']) assert.ok(!(await viewer.content()).includes(secret));
        continue;
      }
      assert.deepEqual(data.items.map(x => x.id), [id]);
      if (id === pageID) {
        assert.ok(data.items[0].snippet.includes(content));
        assert.equal(await viewer.locator('script').count(), 0);
      }
      await viewer.getByRole('link', { name: id === fileID ? label : title, exact: true }).click();
      await viewer.waitForURL(new URL(data.items[0].href, projectURL).href);
      assert.ok(viewer.url().endsWith(id === fileID ? '/artifacts/' + id + '/versions' : '/pages/' + id));
    }
  }
  assert.equal((await anonymous.request.get(url(rest, 'методик'))).status(), 401);
  assert.equal((await outsider.request.get(url(rest, 'методик'))).status(), 404);
  await verify(false);
  const first = url(html, 'опыта') + '&limit=1';
  await viewer.goto(first);
  await viewer.getByRole('link', { name: 'More results' }).click();
  await viewer.getByRole('link', { name: label }).waitFor();
  const saved = viewer.url();
  await rule('deny');
  await verify(true);
  for (const path of [first, saved]) {
    await viewer.goto(path);
    const body = await viewer.content();
    for (const secret of [fileID, label, 'данные.csv', 'More results']) assert.ok(!body.includes(secret));
  }
  assert.equal((await viewer.request.get(directURL)).status(), 404);
  // Verify the same deny and project data after a full restart, before granting access again.
  const fingerprint = () => compose(['exec', '-T', 'db', 'psql', '-X', '-U', 'synapse', '-d', 'synapse', '-Atc',
    `SELECT (SELECT md5(jsonb_agg(a ORDER BY project_id,artifact_id,user_id)::text) FROM artifact_permissions a),
            (SELECT md5(jsonb_agg(c ORDER BY id)::text) FROM comments c),
            (SELECT md5(jsonb_agg(e ORDER BY event_id)::text) FROM project_events e)`], 'pipe').toString().trim();
  const before = fingerprint();
  assert.match(before, /^[0-9a-f]{32}\|/);
  compose(['stop', 'portal']);
  compose(['restart', 'db']);
  compose(['up', '-d', '--no-build', '--wait', 'db']);
  compose(['up', '-d', '--no-build', '--wait', 'portal']);
  assert.equal(fingerprint(), before);
  assert.deepEqual(await (await viewer.request.get(url(rest, 'таблиц'))).json(), { items: [] });
  for (const user of [editor, owner]) {
    const hits = await (await user.request.get(url(rest, 'таблиц'))).json();
    assert.equal(hits.items[0].id, fileID);
  }
  await rule('view');
  await viewer.goto(saved);
  await viewer.getByRole('link', { name: label }).waitFor();
  assert.equal((await owner.request.delete(api + '/members/' + viewerID, { headers })).status(), 204);
  for (const [q] of cases) {
    for (const path of [rest, html]) {
      const res = await viewer.request.get(url(path, q));
      assert.equal(res.status(), 404);
      for (const secret of [label, title, fileID, content]) assert.ok(!(await res.text()).includes(secret));
    }
  }
  assert.equal((await viewer.goto(saved)).status(), 404);
  assert.equal((await viewer.request.get(new URL('/api/me', api).href)).status(), 200);
  console.log('OK search (' + backend + '): title, snippet, filename, label, links, pagination, deny, restart, view, revocation');
}

assert.ok(process.env.SYNAPSE_DEMO_COMPOSE_PROJECT, 'Use an isolated Compose project for the database restart');
run(checkSearch).catch(error => { console.error(error); process.exitCode = 1; });
