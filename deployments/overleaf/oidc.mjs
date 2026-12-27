// Synapse demo, AGPL-3.0. Mounted by CE's web router before the local login routes.
import * as oidc from 'openid-client'
import Redis from 'ioredis'
import { readFileSync } from 'node:fs'
import { createHash } from 'node:crypto'
import { promisify } from 'node:util'

const issuer = process.env.SYNAPSE_ISSUER
const origin = process.env.OVERLEAF_SITE_URL
const callback = origin + '/auth/synapse/callback'
const client = new oidc.Configuration(
  {
    issuer,
    authorization_endpoint: issuer + '/authorize',
    token_endpoint: issuer + '/oauth/token',
    jwks_uri: issuer + '/keys',
    userinfo_endpoint: issuer + '/userinfo',
  },
  'overleaf',
  { id_token_signed_response_alg: 'RS256' },
  oidc.ClientSecretPost(process.env.OVERLEAF_CLIENT_SECRET),
)
if (issuer === 'http://portal.localhost:8080') oidc.allowInsecureRequests(client)
oidc.enableNonRepudiationChecks(client)
const redis = new Redis({ host: 'olredis', maxRetriesPerRequest: 1 })
process.once('SIGTERM', () => redis.disconnect())
const digest = (value) => createHash('sha256').update(value).digest('hex')
const key = (req, state) => 'synapse:auth:' + digest(req.sessionID + ':' + state)

function resolveUser(sub) {
  const data = JSON.parse(readFileSync('/var/lib/overleaf/synapse/users.json', 'utf8'))
  const ids = Object.values(data.users)
  if (
    issuer !== data.issuer ||
    new Set(ids).size !== ids.length ||
    !Object.keys(data.users).every((s) => /^[a-f0-9]{32}$/.test(s)) ||
    !ids.every((id) => /^[a-f0-9]{24}$/.test(id))
  )
    throw Error('invalid bindings')
  return data.users[sub]
}

function safe(fn) {
  return (req, res) => {
    res.set({ 'Cache-Control': 'no-store', 'Referrer-Policy': 'no-referrer' })
    fn(req, res).catch((err) => {
      console.warn('Synapse request refused', err.name, err.code)
      if (!res.headersSent) res.status(403).send('Synapse authentication unavailable')
    })
  }
}

export default function mount(router, auth, sessions, users, logout) {
  const current = (req) => String(sessions.getLoggedInUserId(req.session) || '')
  router.get(
    '/auth/synapse/status',
    safe(async (req, res) => {
      const id = current(req)
      res.status(id ? 200 : 401).json({ id, csrf: res.locals.csrfToken })
    }),
  )
  router.get(
    '/auth/synapse/project/:id',
    safe(async (req, res) => {
      const id = req.params.id
      if (!/^[a-f0-9]{24}$/.test(id)) return res.sendStatus(400)
      const state = oidc.randomState()
      const nonce = oidc.randomNonce()
      const verifier = oidc.randomPKCECodeVerifier()
      req.session.synapsePending = true
      await redis.set(key(req, state), JSON.stringify({ id, nonce, verifier }), 'EX', 300)
      res.redirect(
        oidc.buildAuthorizationUrl(client, {
          response_type: 'code',
          scope: 'openid profile',
          redirect_uri: callback,
          state,
          nonce,
          code_challenge_method: 'S256',
          code_challenge: await oidc.calculatePKCECodeChallenge(verifier),
        }).href,
      )
    }),
  )
  router.get(
    '/auth/synapse/callback',
    safe(async (req, res) => {
      const url = new URL(req.originalUrl, origin)
      const state = url.searchParams.get('state')
      if (!state || !req.session.synapsePending) return res.sendStatus(400)
      const transaction = await redis.getdel(key(req, state))
      if (!transaction) return res.sendStatus(400)
      const { id, nonce, verifier } = JSON.parse(transaction)
      const tokens = await oidc.authorizationCodeGrant(client, url, {
        expectedState: state,
        expectedNonce: nonce,
        pkceCodeVerifier: verifier,
        idTokenExpected: true,
      })
      const claims = tokens.claims()
      const aud = Array.isArray(claims.aud) ? claims.aud : [claims.aud]
      if (
        aud.length !== 1 ||
        aud[0] !== 'overleaf' ||
        (claims.azp && claims.azp !== 'overleaf') ||
        !/^[a-f0-9]{32}$/.test(claims.sub) ||
        claims.iat > Date.now() / 1000 + 30
      )
        return res.sendStatus(403)
      await oidc.fetchUserInfo(client, tokens.access_token, claims.sub)
      const uid = resolveUser(claims.sub)
      if (!uid) return res.sendStatus(403)
      const user = await users.promises.getUser(uid)
      if (!user || user.suspended || user.holdingAccount || user.isAdmin) return res.sendStatus(403)
      const target = '/project/' + id
      if (current(req) === uid) return res.redirect(target)
      if (current(req)) {
        await logout(req)
        await promisify(req.sessionStore.regenerate.bind(req.sessionStore))(req)
      }
      req.session.postLoginRedirect = target
      await auth.promises.finishLogin(user, req, res)
    }),
  )
  router.all(
    ['/login', '/login/*', '/user/password/*', '/register', '/register/*', '/admin/register'],
    (req, res) => {
      if (req.method !== 'GET') return res.sendStatus(403)
      const path = req.session?.postLoginRedirect || ''
      if (/^\/project\/[a-f0-9]{24}$/.test(path)) return res.redirect('/auth/synapse' + path)
      res
        .type('html')
        .send(
          '<a href="' +
            issuer +
            '/projects">Sign in via Synapse projects</a> · <a href="/synapse-source.tar.gz">Modified CE source (AGPLv3)</a>',
        )
    },
  )
}
