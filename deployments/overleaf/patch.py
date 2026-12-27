"""Apply the Synapse demo changes to the pinned CE image. Fail on upstream drift."""
from pathlib import Path
import tarfile

base = Path('/overleaf/services')
web = base / 'web/app/src'
rt = base / 'real-time/app/js'

def change(path, before, after):
    source = path.read_text()
    if source.count(before) != 1:
        raise ValueError(f'unexpected CE source in {path}: {before}')
    path.write_text(source.replace(before, after))

change(web / 'router.mjs', '  webRouter.use(unsupportedBrowserMiddleware)', '''
  const {default: mount} = await import('/opt/synapse/oidc.mjs')
  const {default: users} = await import('./Features/User/UserGetter.mjs')
  const {doLogout} = await import('./Features/User/UserController.mjs')
  mount(webRouter,AuthenticationController,SessionManager,users,doLogout)
  webRouter.use(unsupportedBrowserMiddleware)''')
user = web / 'Features/User/UserController.mjs'
change(user, 'async function doLogout(req) {', 'export async function doLogout(req) {')
change(user, 'await destroySession()\n\n  if (user != null)', '''await destroySession()
  const {closeChannels} = await import('/opt/synapse/channels.mjs')
  await closeChannels(sessionId)

  if (user != null)''')
collab = web / 'Features/Collaborators/CollaboratorsHandler.mjs'
for stmt in ('  try {\n    await Project.updateOne({ _id: projectId }, update)',
             'const mongoResponse = await Project.updateOne(query, update).exec()'):
    change(collab, stmt, stmt + """
    const {closeChannels} = await import('/opt/synapse/channels.mjs')
    await closeChannels(null,projectId,userId)""")
change(rt / 'SessionSockets.js', 'const { MissingSessionError }', """import {listen,track} from '/opt/synapse/channels.mjs'
listen()
const { MissingSessionError }""")
change(rt / 'SessionSockets.js', 'next(null, socket, session)', '''track(socket,sessionStore,sessionId)
        next(null, socket, session)''')
change(rt / 'SessionSockets.js', '            sessionId,', "            source: 'sessionStore',")
change(rt / 'WebsocketController.js', '  applyOtUpdate(client, docId, update, callback) {', '''
  applyOtUpdate(client, docId, update, callback) {
    if (!client.checkSynapse) return callback(new NotJoinedError())
    client.checkSynapse(err => {
      if (err) return callback(err)
      WebsocketController.applyCheckedUpdate(client, docId, update, callback)
    })
  },
  applyCheckedUpdate(client, docId, update, callback) {''')
change(rt / 'WebsocketController.js', '  applyHistoryOt(client, change, baseVersion, callback) {', '''
  applyHistoryOt(client, change, baseVersion, callback) {
    if (!client.checkSynapse) return callback(new NotJoinedError())
    client.checkSynapse(err => {
      if (err) return callback(err)
      WebsocketController.applyCheckedHistory(client, change, baseVersion, callback)
    })
  },
  applyCheckedHistory(client, change, baseVersion, callback) {''')
nginx = Path('/etc/nginx/sites-enabled/overleaf.conf')
change(nginx,'server {','''server {
    access_log off;
    location ~* ^/project/[^/]+/compile/?$ { return 403; }
    location = /auth/synapse/callback {
        access_log off;
        error_log /dev/null;
        proxy_set_header Host $http_host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_pass http://127.0.0.1:4000;
    }
    location = /auth/synapse/end {
        if ($request_method != POST) { return 405; }
        if ($http_origin != "http://portal.localhost:8080") { return 403; }
        error_page 418 = /synapse-end.html;
        return 418;
    }
    location = /synapse-end.html {
        internal;
        root /opt/synapse;
        add_header Cache-Control no-store;
        add_header Content-Security-Policy "default-src 'none'; connect-src 'self'; script-src 'self'; frame-ancestors 'none'; base-uri 'none'";
    }
    location = /end.js { root /opt/synapse; }
    location = /synapse-source.tar.gz { root /opt; }
''')
change(nginx,'location /socket.io {','''location /socket.io {
        if ($http_origin !~ "^($|http://overleaf[.]localhost:8081$)") { return 403; }''')
nginx.write_text(nginx.read_text().replace(' $host;', ' $http_host;'))
# Bundle CE application sources from the actual image plus all local build inputs.
with tarfile.open('/opt/synapse-source.tar.gz','w:gz',compresslevel=1) as out:
    def include(info):
        return None if Path(info.name).name in ('node_modules','.git','node_modules_cache','public') else info
    for folder in ('services','libraries','tools','package.json','yarn.lock'):
        out.add(base.parent / folder, arcname='overleaf/'+folder, filter=include)
    out.add('/opt/synapse', arcname='synapse', filter=include)
