const assert = require('node:assert/strict')
const { queryDatabase } = require('./browser-compose.cjs')
const G = 'http://gitlab.localhost:8929'
async function sso(actor, url) {
  const { page, id, request } = actor
  await page.goto(url)
  if (new URL(page.url()).pathname === '/users/sign_in')
    await page.getByText('Synapse', { exact: true }).first().click()
  await page.waitForURL((u) => u.origin === G && !u.pathname.startsWith('/users/'), { timeout: 15000 })
  const r = await request.get(G + '/api/v4/user')
  assert.equal(r.status(), 200)
  const user = await r.json()
  assert.equal(user.username, 's_' + id)
  assert.equal(
    String(user.id),
    queryDatabase("SELECT remote_id FROM gitlab_users WHERE user_id='" + id + "'"),
  )
  console.log('OK GitLab SSO and verified identity')
}
module.exports = sso
