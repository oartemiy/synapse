const assert = require('node:assert/strict');
const { createHash, randomBytes } = require('node:crypto');
const { createServer, request } = require('node:http');
const { chromium } = require('playwright');
const { register, login } = require('./browser-auth.cjs');

const issuer = process.env.SYNAPSE_TEST_PORTAL_URL || 'http://portal.localhost:8080';
const resource = issuer + '/mcp';
const redirect = 'http://127.0.0.1:8765/callback';
const clientID = 'synapse-local-mcp';
const protocolVersion = '2025-11-25';
const suffix = randomBytes(5).toString('hex');
const memberPassword = randomBytes(20).toString('hex');

async function rest(page, method, path, expected, body) {
  const cookies = await page.context().cookies(issuer);
  const headers = { Cookie: cookies.map(cookie => cookie.name + '=' + cookie.value).join('; ') };
  if (method !== 'GET') {
    headers['X-CSRF-Token'] = await page.locator('input[name=csrf]').first().inputValue();
    headers['Content-Type'] = 'application/json';
  }
  const response = await clientFetch(path, { method, headers, body: JSON.stringify(body) });
  assert.equal(response.status, expected, method + ' ' + path);
  return expected === 204 ? undefined : response.json();
}

function clientFetch(path, options = {}) {
  // Node may not resolve *.localhost. Preserve the issuer Host and dial loopback.
  const endpoint = new URL(path, issuer);
  const headers = { ...options.headers, Host: endpoint.host };
  let body = options.body;
  if (body instanceof URLSearchParams) {
    headers['Content-Type'] = 'application/x-www-form-urlencoded';
    body = body.toString();
  }
  return new Promise((resolve, reject) => {
    const req = request({
      hostname: '127.0.0.1', port: endpoint.port, path: endpoint.pathname,
      method: options.method, headers, signal: AbortSignal.timeout(10000),
    }, async reply => {
      try {
        const chunks = [];
        for await (const chunk of reply) chunks.push(chunk);
        resolve({ status: reply.statusCode, json: () => JSON.parse(Buffer.concat(chunks)) });
      } catch (error) {
        reject(error);
      }
    });
    req.on('error', reject);
    req.end(body);
  });
}

async function authorize(page, username, discovery) {
  const verifier = randomBytes(32).toString('base64url');
  const state = randomBytes(32).toString('base64url');
  const authorization = new URL(discovery.authorization_endpoint);
  authorization.search = new URLSearchParams({
    client_id: clientID, response_type: 'code', redirect_uri: redirect,
    resource, scope: 'projects:read pages:read', state, code_challenge_method: 'S256',
    code_challenge: createHash('sha256').update(verifier).digest('base64url'),
  });
  await page.goto(authorization.href);
  await page.getByRole('heading', { name: 'Authorize ' + clientID }).waitFor();
  await page.getByText('as ' + username + '?', { exact: false }).waitFor();
  await page.getByRole('button', { name: 'Allow' }).click();
  await page.waitForURL(redirect + '?*');
  const callback = new URL(page.url());
  assert.ok(callback.searchParams.get('state') === state, 'OAuth state mismatch');
  assert.ok(callback.searchParams.has('code'), 'OAuth code missing');
  const response = await clientFetch(new URL(discovery.token_endpoint).pathname, {
    method: 'POST', body: new URLSearchParams({
      client_id: clientID, grant_type: 'authorization_code', redirect_uri: redirect,
      code: callback.searchParams.get('code'), code_verifier: verifier, resource,
    }),
  });
  assert.equal(response.status, 200, 'OAuth token exchange');
  const token = response.json();
  assert.ok(typeof token.access_token === 'string' && token.access_token.length > 0, 'missing access token');
  await page.goto(issuer);
  return token.access_token;
}

async function rpc(token, method, params, expected = 200) {
  const id = method === 'notifications/initialized' ? undefined : 1;
  const response = await clientFetch(new URL(resource).pathname, {
    method: 'POST',
    headers: {
      Authorization: 'Bearer ' + token, Accept: 'application/json, text/event-stream',
      'Content-Type': 'application/json', 'MCP-Protocol-Version': protocolVersion,
    },
    body: JSON.stringify({ jsonrpc: '2.0', id, method, params }),
  });
  assert.equal(response.status, expected, 'MCP ' + method);
  if (expected !== 200) return;
  const message = response.json();
  assert.ok(!message.error && !message.result?.isError, 'MCP ' + method + ' failed');
  return message.result;
}

async function assertProjects(page, token, expectedIDs) {
  const response = await rpc(token, 'tools/call', { name: 'list_projects', arguments: {} });
  const restProjects = await rest(page, 'GET', '/api/projects', 200);
  assert.deepEqual(response.structuredContent.projects, restProjects);
  assert.deepEqual(restProjects.map(project => project.id).sort(), [...expectedIDs].sort());
}

async function run() {
  const callback = createServer((req, reply) => {
    const path = new URL(req.url, redirect).pathname;
    reply.writeHead(path === '/callback' ? 200 : 404, { 'Content-Type': 'text/plain', 'Cache-Control': 'no-store' });
    reply.end(path === '/callback' ? 'Synapse authorization received.' : 'Not found.');
  });
  await new Promise((resolve, reject) => callback.on('error', reject).listen(8765, '127.0.0.1', resolve));

  try {
    const metadataResponse = await clientFetch('/.well-known/oauth-protected-resource/mcp');
    assert.equal(metadataResponse.status, 200, 'MCP resource metadata');
    const metadata = metadataResponse.json();
    assert.equal(metadata.resource, resource);
    assert.deepEqual(metadata.authorization_servers, [issuer]);
    assert.ok(metadata.scopes_supported.includes('projects:read'));
    const discoveryResponse = await clientFetch('/.well-known/oauth-authorization-server');
    assert.equal(discoveryResponse.status, 200, 'OAuth discovery');
    const discovery = discoveryResponse.json();
    assert.equal(discovery.issuer, issuer);

    const channel = process.env.SYNAPSE_BROWSER_CHANNEL;
    const browser = await chromium.launch(channel ? { channel } : {});
    try {
      const [ownerName, readerName] = ['owner_' + suffix, 'reader_' + suffix];
      const ownerPage = await browser.newPage();
      const readerPage = await browser.newPage();
      await register(ownerPage, issuer, ownerName, memberPassword);
      await login(ownerPage, issuer, ownerName, memberPassword);
      await register(readerPage, issuer, readerName, memberPassword);
      await login(readerPage, issuer, readerName, memberPassword);
      const reader = await rest(readerPage, 'GET', '/api/me', 200);

      const shared = await rest(ownerPage, 'POST', '/api/projects', 201, { name: 'Shared ' + suffix });
      const privateProject = await rest(ownerPage, 'POST', '/api/projects', 201, { name: 'Private ' + suffix });
      const pagesPath = '/api/projects/' + shared.id + '/pages';
      const results = await rest(ownerPage, 'POST', pagesPath, 201, { title: 'Результаты', content: 'Собранные измерения.' });
      const markdown = '## Эксперимент\n\n[Результаты](/projects/' + shared.id + '/pages/' + results.id + ')';
      const methodology = await rest(ownerPage, 'POST', pagesPath, 201, { title: 'Методика', content: markdown });
      const membership = '/api/projects/' + shared.id + '/members/' + reader.id;
      const invitation = await rest(ownerPage, 'POST', '/api/projects/' + shared.id + '/invitations',
        201, { username: readerName });

      const ownerToken = await authorize(ownerPage, ownerName, discovery);
      const readerToken = await authorize(readerPage, readerName, discovery);
      for (const token of [ownerToken, readerToken]) {
        const initialized = await rpc(token, 'initialize', {
          protocolVersion, capabilities: {}, clientInfo: { name: 'synapse-local-demo', version: '1' },
        });
        assert.equal(initialized.protocolVersion, protocolVersion);
        await rpc(token, 'notifications/initialized', undefined, 202);
        const listed = await rpc(token, 'tools/list');
        assert.ok(listed.tools.some(tool => tool.name === 'list_projects'));
      }
      await assertProjects(ownerPage, ownerToken, [shared.id, privateProject.id]);
      await assertProjects(readerPage, readerToken, []);
      await rest(readerPage, 'POST', '/api/project-invitations/' + invitation.id + '/accept', 204);
      await assertProjects(readerPage, readerToken, [shared.id]);
      console.log('OK browser OAuth and independent MCP client returned the same projects as REST for both users');
      const restPage = await rest(readerPage, 'GET', pagesPath + '/' + methodology.id, 200);
      const mcpPage = await rpc(readerToken, 'tools/call', {
        name: 'get_page', arguments: { page_id: methodology.id },
      });
      assert.equal(restPage.content, markdown);
      assert.deepEqual(mcpPage.structuredContent, restPage);
      console.log('OK REST and MCP returned the same original Markdown including the stable page link');

      await rest(ownerPage, 'PUT', membership, 204, { role: 'editor' });
      await rest(ownerPage, 'DELETE', membership, 204);
      await assertProjects(readerPage, readerToken, []);
      await assertProjects(ownerPage, ownerToken, [shared.id, privateProject.id]);
      console.log('OK membership revocation took effect with the same MCP token and preserved owner access');

      // The cookie session is revoked before the browser follows the optional Hub logout redirect.
      const logout = readerPage.waitForResponse(response =>
        response.url() === issuer + '/logout' && response.request().method() === 'POST');
      await readerPage.getByRole('button', { name: 'Sign out' }).click({ noWaitAfter: true });
      assert.equal((await logout).status(), 303);
      await rpc(readerToken, 'tools/list', undefined, 401);
      console.log('OK portal logout revoked the OAuth access token');
    } finally {
      await browser.close();
    }
  } finally {
    callback.close();
  }
}

run().catch(error => {
  console.error(error.name + ': ' + error.message.split('\n')[0].replace(/https?:\/\/\S+/g, '[URL]'));
  process.exitCode = 1;
});
