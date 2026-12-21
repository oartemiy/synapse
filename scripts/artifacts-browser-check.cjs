const assert = require('node:assert/strict');
const { execFileSync } = require('node:child_process');
const { randomBytes } = require('node:crypto');
const { readFile } = require('node:fs/promises');
const { chromium } = require('playwright');
const { register, login } = require('./browser-auth.cjs');

const backend = process.env.SYNAPSE_TEST_STORAGE_BACKEND || 'local';
const moveBetweenBackends = process.env.SYNAPSE_TEST_ARTIFACT_MOVE === '1';
const testPublication = process.env.SYNAPSE_TEST_PUBLICATION === '1';
const testVersions = testPublication || process.env.SYNAPSE_TEST_ARTIFACT_VERSIONS === '1';
const secondBackend = backend === 's3' ? 'local' : 's3';
const portal = process.env.SYNAPSE_TEST_PORTAL_URL || 'http://portal.localhost:8080';
const suffix = randomBytes(5).toString('hex');
const password = randomBytes(20).toString('hex');
const filename = 'данные.csv';
const data = Buffer.from('x,y\n1,2\n');
const newerData = Buffer.from('x,y\n3,4\n5,6\n');
const newestData = Buffer.from('x,y\n7,8\n');

function compose(args, stdio = 'inherit') {
  return execFileSync('docker', [
    'compose', '--env-file', process.env.SYNAPSE_DEMO_ENV_FILE || 'deployments/.env',
    '-f', 'deployments/compose.yaml',
    ...(process.env.SYNAPSE_DEMO_COMPOSE_PROJECT ? ['-p', process.env.SYNAPSE_DEMO_COMPOSE_PROJECT] : []),
    ...args,
  ], { stdio });
}

function attachStorage(projectID, storage, isDefault = false) {
  const args = ['storage', 'attach', '--project', projectID, '--backend', storage, '--class', 'hot'];
  if (isDefault) args.push('--default');
  const binary = process.env.SYNAPSE_TEST_PORTAL_BINARY;
  if (binary) {
    execFileSync(binary, args, { stdio: 'inherit' });
  } else {
    compose(['exec', '-T', 'portal', 'synapse', ...args]);
  }
}

function verifyMinIO(downloadURL, expected = data) {
  const artifactID = new URL(downloadURL).pathname.split('/').at(-2);
  assert.match(artifactID, /^[a-f0-9]{32}$/);
  const key = compose([
    'exec', '-T', 'db', 'psql', '-U', 'synapse', '-d', 'synapse', '-Atc',
    `SELECT v.object_key FROM artifact_versions v
      JOIN project_storage_connections c ON (c.project_id, c.id) = (v.project_id, v.storage_id)
      WHERE v.id = (SELECT id FROM artifact_versions WHERE artifact_id = '${artifactID}'::uuid ORDER BY version_number DESC LIMIT 1)
        AND c.backend_key = 's3'`,
  ], 'pipe').toString().trim();
  assert.match(key, /^[a-f0-9]{32}\/[a-f0-9]{32}$/);
  const bytes = compose([
    'exec', '-T', 'minio', 'sh', '-ec',
    'mc alias set proof http://127.0.0.1:9000 "$MINIO_ROOT_USER" "$MINIO_ROOT_PASSWORD" >/dev/null; mc cat "proof/synapse-artifacts/synapse/$1"',
    'verify-minio', key,
  ], 'pipe');
  assert.deepEqual(bytes, expected);
  console.log('OK PostgreSQL selected the S3 connection and MinIO held the same bytes');
}

async function restartPortal(page) {
  const restart = process.env.SYNAPSE_TEST_RESTART_PORTAL;
  if (restart) {
    execFileSync(restart, [], { stdio: 'inherit' });
  } else {
    assert.ok(!process.env.SYNAPSE_TEST_PORTAL_BINARY, 'set SYNAPSE_TEST_RESTART_PORTAL for a native stand');
    compose(['restart', 'portal']);
  }
  for (let attempt = 0; attempt < 40; attempt++) {
    const response = await page.request.get(portal + '/ready', { timeout: 1000 }).catch(() => null);
    if (response?.ok()) return;
    await new Promise(resolve => setTimeout(resolve, 250));
  }
  throw new Error('portal did not become ready after restart');
}

async function account(browser, username) {
  const page = await browser.newPage({ acceptDownloads: true });
  await register(page, portal, username, password);
  await login(page, portal, username, password);
  return page;
}

async function invite(owner, invited, api, name, username, role, csrf) {
  const response = await owner.request.post(api + '/invitations', {
    headers: { 'X-CSRF-Token': csrf },
    data: { username, role },
  });
  assert.equal(response.status(), 201);
  await invited.getByRole('link', { name: 'Projects', exact: true }).click();
  await invited.getByRole('button', { name: 'Accept invitation to ' + name, exact: true }).click();
  await invited.getByRole('heading', { name, exact: true }).waitFor();
}

async function download(page, expected = data, label = filename) {
  const link = page.getByRole('link', { name: label, exact: true });
  const path = await link.getAttribute('href');
  const pending = page.waitForEvent('download');
  await link.click();
  const received = await pending;
  assert.equal(received.suggestedFilename(), filename);
  assert.deepEqual(await readFile(await received.path()), expected);
  return new URL(path, portal).href;
}

async function moveFile(editor, viewer, projectID, detail, directURL, destination) {
  const artifacts = portal + '/projects/' + projectID + '/artifacts';
  assert.equal((await editor.goto(artifacts)).status(), 200);
  const field = editor.getByLabel('Destination for ' + filename, { exact: true });
  await field.selectOption({ label: destination + ' (hot)' });
  const [response] = await Promise.all([
    editor.waitForResponse(res => res.request().method() === 'POST' && res.url().endsWith('/storage')),
    editor.getByRole('button', { name: 'Move file', exact: true }).click(),
  ]);
  if (response.status() !== 303) assert.fail('Move returned HTTP ' + response.status() + ': ' + await response.text());
  await editor.waitForURL(artifacts);
  await field.getByRole('option', { name: destination + ' (hot)', exact: true }).waitFor({ state: 'detached' });
  assert.equal((await viewer.goto(detail)).status(), 200);
  assert.equal(await download(viewer), directURL);
  if (destination === 's3' && !process.env.SYNAPSE_TEST_PORTAL_BINARY) verifyMinIO(directURL);
  console.log('OK moved to ' + destination + ' and preserved the attachment, link and bytes');
}

async function checkVersions(editor, viewer, detail, directURL) {
  assert.equal((await editor.goto(detail)).status(), 200);
  await editor.getByRole('link', { name: 'Versions for ' + filename, exact: true }).click();
  const history = editor.url();
  await editor.getByRole('link', { name: 'Download v1', exact: true }).waitFor();
  const destination = moveBetweenBackends ? secondBackend : backend;
  if (moveBetweenBackends) {
    await editor.getByLabel('Storage', { exact: true }).selectOption({ label: destination + ' (hot)' });
  }
  await editor.getByLabel('File (up to 100 MiB)', { exact: true }).setInputFiles({
    name: filename, mimeType: 'text/csv', buffer: newerData,
  });
  const [posted] = await Promise.all([
    editor.waitForResponse(res => res.request().method() === 'POST' && res.url() === history),
    editor.getByRole('button', { name: 'Upload new version', exact: true }).click(),
  ]);
  if (posted.status() !== 303) assert.fail('Version upload returned HTTP ' + posted.status() + ': ' + await posted.text());
  await editor.getByRole('link', { name: 'Download v2', exact: true }).waitFor();

  assert.equal((await viewer.goto(detail)).status(), 200);
  assert.equal(await download(viewer, newerData), directURL);
  await viewer.getByRole('link', { name: 'Versions for ' + filename, exact: true }).click();
  assert.equal(await viewer.getByRole('button', { name: 'Upload new version', exact: true }).count(), 0);
  const oldURL = await download(viewer, data, 'Download v1');
  await download(viewer, newerData, 'Download v2');
  if (destination === 's3' && !process.env.SYNAPSE_TEST_PORTAL_BINARY) verifyMinIO(directURL, newerData);
  console.log('OK the existing attachment serves v2 and the version history preserves v1');
  return oldURL;
}

async function checkPublication(owner, editor, anonymous, projectURL, detail, name, directURL) {
  await owner.goto(projectURL + '/pages/new');
  await owner.getByLabel('Title', { exact: true }).fill('Unpublished notes');
  await owner.getByLabel('Text', { exact: true }).fill('Keep this text in the private project.');
  await owner.getByRole('button', { name: 'Save page', exact: true }).click();
  await owner.getByRole('heading', { name: 'Unpublished notes', exact: true }).waitFor();

  await editor.goto(projectURL);
  assert.equal(await editor.getByRole('link', { name: 'Publish snapshot', exact: true }).count(), 0);
  assert.equal((await editor.request.get(projectURL + '/publications/new')).status(), 403);
  await owner.goto(projectURL);
  await owner.getByRole('link', { name: 'Publish snapshot', exact: true }).click();
  const formURL = owner.url();
  await owner.getByRole('checkbox', { name: 'Include Experiment notes', exact: true }).check();
  const selectedVersion = owner.getByRole('group', { name: 'Experiment notes', exact: true })
    .getByRole('checkbox', { name: filename + ' · v2 · ' + newerData.length + ' bytes', exact: true });
  await selectedVersion.check();
  await owner.getByRole('checkbox', { name: 'Anyone can read the selected pages and download the selected versions.', exact: true }).check();
  const [response] = await Promise.all([
    owner.waitForResponse(res => res.request().method() === 'POST' && res.url() === formURL.replace(/\/new$/, '')),
    owner.getByRole('button', { name: 'Publish snapshot', exact: true }).click(),
  ]);
  if (response.status() !== 303) assert.fail('Publish returned HTTP ' + response.status() + ': ' + await response.text());
  const publicURL = new URL(response.headers().location, portal).href;
  await owner.waitForURL(publicURL);

  assert.equal((await anonymous.goto(portal + '/publications')).status(), 200);
  await anonymous.getByRole('link', { name, exact: true }).click();
  await anonymous.waitForURL(publicURL);
  await anonymous.getByText('Artifact from the instrument', { exact: true }).waitFor();
  assert.equal(await anonymous.getByRole('heading', { name: 'Unpublished notes', exact: true }).count(), 0);
  assert.equal((await anonymous.request.get(directURL)).status(), 401);
  const linkLabel = filename + ' · v2';
  const publishedFileURL = await download(anonymous, newerData, linkLabel);

  await owner.goto(detail + '/edit');
  await owner.getByLabel('Text', { exact: true }).fill('New private revision');
  await owner.getByRole('button', { name: 'Save page', exact: true }).click();
  await owner.getByText('New private revision', { exact: true }).waitFor();
  await owner.getByRole('link', { name: 'Versions for ' + filename, exact: true }).click();
  await owner.getByLabel('File (up to 100 MiB)', { exact: true }).setInputFiles({
    name: filename, mimeType: 'text/csv', buffer: newestData,
  });
  await owner.getByRole('button', { name: 'Upload new version', exact: true }).click();
  await owner.getByRole('link', { name: 'Download v3', exact: true }).waitFor();

  await anonymous.reload();
  await anonymous.getByText('Artifact from the instrument', { exact: true }).waitFor();
  assert.equal(await anonymous.getByText('New private revision', { exact: true }).count(), 0);
  assert.equal(await download(anonymous, newerData, linkLabel), publishedFileURL);
  console.log('OK anonymous catalog and download kept the selected page revision and v2 after private edits and v3');
  return { publicURL, publishedFileURL, linkLabel };
}

async function checkPublicationRevocation(owner, editor, anonymous, projectURL, detail, directURL, published) {
  const managementURL = projectURL + '/publications';
  const catalogURL = portal + '/publications';
  const snapshotPath = new URL(published.publicURL).pathname;

  await editor.goto(projectURL);
  assert.equal(await editor.getByRole('link', { name: 'Manage publications', exact: true }).count(), 0);
  assert.equal((await editor.request.get(managementURL)).status(), 403);
  const editorCSRF = (await editor.context().cookies()).find(cookie => cookie.name === 'synapse_browser' || cookie.name === '__Host-synapse_browser');
  assert.ok(editorCSRF);
  const revokeAPI = portal + '/api' + new URL(projectURL).pathname + '/publications/' + snapshotPath.split('/').at(-1);
  assert.equal((await editor.request.delete(revokeAPI, { headers: { 'X-CSRF-Token': editorCSRF.value } })).status(), 403);

  await owner.goto(projectURL);
  await owner.getByRole('link', { name: 'Manage publications', exact: true }).click();
  await owner.waitForURL(managementURL);
  const entry = owner.getByRole('listitem').filter({ has: owner.locator('a[href="' + snapshotPath + '"]') });
  await entry.getByText('Revoke publication', { exact: true }).click();
  await entry.getByRole('button', { name: 'Revoke snapshot', exact: true }).click();
  await owner.getByRole('status').getByText('Publication revoked.', { exact: true }).waitFor();
  assert.equal(await owner.locator('a[href="' + snapshotPath + '"]').count(), 0);

  const checkPublicDenial = async () => {
    assert.equal((await anonymous.goto(catalogURL)).status(), 200);
    assert.equal(await anonymous.locator('a[href="' + snapshotPath + '"]').count(), 0);
    assert.equal((await anonymous.goto(published.publicURL)).status(), 404);
    assert.equal((await anonymous.request.get(published.publishedFileURL)).status(), 404);
  };
  await checkPublicDenial();
  assert.equal((await owner.goto(detail)).status(), 200);
  assert.equal(await download(owner, newestData), directURL);
  await restartPortal(owner);
  await checkPublicDenial();
  console.log('OK owner revoked the public snapshot and pinned file, private access remained and revocation survived restart');
}

async function checkFilePermissions(owner, editor, viewer, editorName, viewerName, detail, directURL) {
  const history = directURL.replace('/api/projects/', '/projects/').replace(/\/download$/, '/versions');
  const title = 'Результаты ' + suffix;
  const setAccess = async (user, rule) => {
    const field = owner.getByRole('combobox', { name: 'Access for ' + user, exact: true });
    await field.selectOption(rule);
    await Promise.all([
      owner.waitForResponse(r => r.request().method() === 'POST' && r.url().includes('/permissions/') && r.status() === 303),
      field.locator('xpath=ancestor::form').getByRole('button', { name: 'Save access' }).click(),
    ]);
    await owner.waitForLoadState();
    assert.equal(await field.inputValue(), rule);
  };
  assert.equal((await owner.goto(history)).status(), 200);
  assert.equal(await owner.locator('select[name=access]').count(), 2);
  await setAccess(viewerName, 'edit');
  await setAccess(editorName, 'view');
  await editor.goto(history);
  assert.equal(await editor.getByRole('button', { name: 'Upload new version' }).count(), 0);
  await viewer.goto(history);
  assert.equal(await viewer.locator('select[name=storage_id]').count(), 0);
  await viewer.getByLabel('Display name').fill(title);
  await viewer.getByLabel('Description').fill('Series 1');
  await viewer.getByRole('button', { name: 'Save details' }).click();
  await viewer.getByRole('heading', { name: 'Versions of ' + title }).waitFor();
  await viewer.getByLabel('File (up to 100 MiB)').setInputFiles({
    name: filename, mimeType: 'text/csv', buffer: newerData,
  });
  await viewer.getByRole('button', { name: 'Upload new version' }).click();
  await viewer.getByRole('link', { name: 'Download v2' }).waitFor();
  const old = await download(viewer, data, 'Download v1');
  await setAccess(editorName, 'deny');
  await restartPortal(owner);
  assert.equal((await editor.goto(detail)).status(), 200);
  assert.equal(await editor.getByText(title).count(), 0);
  assert.equal((await editor.request.head(directURL)).status(), 404);
  assert.equal((await editor.request.get(old)).status(), 404);
  assert.equal((await editor.goto(history)).status(), 404);
  await viewer.goto(detail);
  assert.equal(await download(viewer, newerData, title), directURL);
  if (backend === 's3' && !process.env.SYNAPSE_TEST_PORTAL_BINARY) verifyMinIO(directURL, newerData);
  await owner.reload();
  assert.equal(await owner.getByRole('combobox', { name: 'Access for ' + editorName }).inputValue(), 'deny');
  await setAccess(editorName, 'inherit');
  await setAccess(viewerName, 'inherit');
  assert.equal((await editor.goto(history)).status(), 200);
  await editor.getByRole('button', { name: 'Upload new version' }).waitFor();
  assert.equal((await viewer.goto(history)).status(), 200);
  assert.equal(await viewer.getByRole('button', { name: 'Save details' }).count(), 0);
  console.log('OK file permissions, metadata, default storage, old versions and inheritance after restart');
}

async function run(checkMaterial, beforePublication) {
  const channel = process.env.SYNAPSE_BROWSER_CHANNEL;
  const browser = await chromium.launch(channel ? { channel } : {});
  try {
    const editorName = 'files_ed_' + suffix;
    const viewerName = 'files_vw_' + suffix;
    const owner = await account(browser, 'files_own_' + suffix);
    const editor = await account(browser, editorName);
    const viewer = await account(browser, viewerName);

    const name = 'Artifact research ' + suffix;
    await owner.getByRole('link', { name: 'Projects', exact: true }).click();
    await owner.getByLabel('Project name', { exact: true }).fill(name);
    await owner.getByRole('button', { name: 'Create project', exact: true }).click();
    await owner.getByRole('heading', { name, exact: true }).waitFor();
    const projectID = new URL(owner.url()).pathname.split('/').at(-1);
    const api = portal + '/api/projects/' + projectID;
    const csrf = await owner.locator('input[name="csrf"]').first().inputValue();

    await invite(owner, editor, api, name, editorName, 'editor', csrf);
    await invite(owner, viewer, api, name, viewerName, 'viewer', csrf);
    await editor.getByRole('link', { name: 'Artifacts', exact: true }).click();
    await editor.getByText('No storage is configured for this project.', { exact: true }).waitFor();
    attachStorage(projectID, backend, true);
    if (moveBetweenBackends) attachStorage(projectID, secondBackend);
    await editor.reload();

    await owner.getByRole('link', { name: 'Create page', exact: true }).click();
    await owner.getByLabel('Title', { exact: true }).fill('Experiment notes');
    await owner.getByLabel('Text', { exact: true }).fill('Artifact from the instrument');
    await owner.getByRole('button', { name: 'Save page', exact: true }).click();
    await owner.getByRole('heading', { name: 'Experiment notes', exact: true }).waitFor();
    const detail = owner.url();

    await editor.getByLabel('File (up to 100 MiB)', { exact: true }).setInputFiles({
      name: filename, mimeType: 'text/csv', buffer: data,
    });
    const uploadURL = editor.url();
    const [posted] = await Promise.all([
      editor.waitForResponse(response => response.request().method() === 'POST' && response.url() === uploadURL),
      editor.getByRole('button', { name: 'Upload file', exact: true }).click(),
    ]);
    if (posted.status() !== 303) assert.fail('Upload returned HTTP ' + posted.status() + ': ' + await posted.text());
    await editor.getByRole('link', { name: filename, exact: true }).waitFor();
    assert.equal((await editor.goto(detail)).status(), 200);
    await editor.getByRole('button', { name: 'Attach file', exact: true }).waitFor();
    await editor.getByLabel('Project artifact', { exact: true }).selectOption({ label: filename + ' (' + data.length + ' bytes)' });
    await editor.getByRole('button', { name: 'Attach file', exact: true }).click();
    await editor.getByRole('link', { name: filename, exact: true }).waitFor();
    console.log('OK editor uploaded and attached through server forms');

    await viewer.goto(detail);
    await viewer.getByText(filename + ' (' + data.length + ' bytes)', { exact: true }).waitFor();
    assert.equal(await viewer.getByRole('button', { name: 'Attach file', exact: true }).count(), 0);
    const directURL = await download(viewer);
    console.log('OK viewer saw filename and size and downloaded matching bytes');
    if (backend === 's3' && !process.env.SYNAPSE_TEST_PORTAL_BINARY) verifyMinIO(directURL);
    if (moveBetweenBackends) {
      await moveFile(editor, viewer, projectID, detail, directURL, secondBackend);
      await moveFile(editor, viewer, projectID, detail, directURL, backend);
    }
    if (checkMaterial) {
      const oldVersionURL = await checkVersions(editor, viewer, detail, directURL);
      const anonymous = await browser.newPage({ acceptDownloads: true });
      const outsider = await account(browser, 'files_out_' + suffix);
      const projectURL = portal + '/projects/' + projectID;
      if (beforePublication) await beforePublication({ editor, owner, detail, directURL, api, csrf });
      const published = await checkPublication(owner, editor, anonymous, projectURL, detail, name, directURL);
      await checkMaterial({ owner, viewer, editor, anonymous, outsider, viewerName, api, projectURL, detail, compose,
        loginViewer: () => login(viewer, portal, viewerName, password),
        directURL, oldVersionURL, published, newerData, restartPortal, csrf, backend });
      return;
    }
    if (process.env.SYNAPSE_TEST_FILE_PERMISSIONS === '1') {
      await checkFilePermissions(owner, editor, viewer, editorName, viewerName, detail, directURL);
      return;
    }
    const oldVersionURL = testVersions ? await checkVersions(editor, viewer, detail, directURL) : '';
    const anonymous = testPublication ? await browser.newPage({ acceptDownloads: true }) : null;
    const published = anonymous ? await checkPublication(owner, editor, anonymous, portal + '/projects/' + projectID, detail, name, directURL) : null;

    const profile = await viewer.request.get(portal + '/api/me');
    assert.equal(profile.status(), 200);
    const revoked = await owner.request.delete(api + '/members/' + (await profile.json()).id, {
      headers: { 'X-CSRF-Token': csrf },
    });
    assert.equal(revoked.status(), 204);
    assert.equal((await viewer.goto(directURL)).status(), 404);
    if (oldVersionURL) assert.equal((await viewer.goto(oldVersionURL)).status(), 404);
    assert.equal((await viewer.request.get(portal + '/api/me')).status(), 200);
    console.log('OK fresh browser navigation to the saved URL returned 404 with the same session');

    await restartPortal(owner);
    assert.equal((await owner.goto(detail)).status(), 200);
    assert.equal(await download(owner, published ? newestData : testVersions ? newerData : data), directURL);
    assert.equal((await viewer.goto(directURL)).status(), 404);
    console.log('OK portal restart preserved the attachment, download bytes and revocation');
    if (published) {
      assert.equal((await anonymous.goto(published.publicURL)).status(), 200);
      assert.equal(await download(anonymous, newerData, published.linkLabel), published.publishedFileURL);
      console.log('OK portal restart preserved the public snapshot URL and pinned bytes');
      await checkPublicationRevocation(owner, editor, anonymous, portal + '/projects/' + projectID, detail, directURL, published);
    }
  } finally {
    await browser.close();
  }
}

module.exports = { run };
if (require.main === module) {
  run().catch(error => {
    console.error(error);
    process.exitCode = 1;
  });
}
