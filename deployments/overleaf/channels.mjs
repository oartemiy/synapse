// One CE real-time worker, reachable only inside the container.
import { createServer } from 'node:http'
import { createHash } from 'node:crypto'

const hash = (value) => createHash('sha256').update(value).digest('hex')
const proof = hash('channels:' + process.env.OVERLEAF_SESSION_SECRET)
const sockets = new Map()

export async function closeChannels(session, project, user) {
  const response = await fetch('http://127.0.0.1:3097/disconnect', {
    method: 'POST',
    signal: AbortSignal.timeout(4000),
    headers: { authorization: proof },
    body: JSON.stringify(
      session ? { sid: hash(session) } : { project: String(project), user: String(user) },
    ),
  })
  if (response.status !== 204) throw Error('editor logout incomplete')
}

export function listen() {
  createServer(async (req, res) => {
    if (req.method !== 'POST' || req.url !== '/disconnect' || req.headers.authorization !== proof)
      return res.writeHead(403).end()
    try {
      let body = ''
      for await (const chunk of req) body += chunk
      const { sid, project, user } = JSON.parse(body)
      for (const [socket, key] of sockets) {
        const ctx = socket.ol_context
        if (
          sid
            ? key === sid
            : !ctx?.user_id || (String(ctx.project_id) === project && String(ctx.user_id) === user)
        ) {
          socket.disconnect()
        }
      }
      res.writeHead(204).end()
    } catch {
      res.writeHead(500).end()
    }
  }).listen(3097, '127.0.0.1')
}

export function track(socket, store, id) {
  sockets.set(socket, hash(id))
  socket.checkSynapse = (callback) => {
    store.get(id, (err, session) => {
      const uid = session?.user?._id || session?.passport?.user?._id
      if (
        err ||
        !uid ||
        socket.disconnected ||
        (socket.ol_context?.user_id && String(socket.ol_context.user_id) !== String(uid))
      ) {
        socket.disconnect()
        return callback(Error('expired session'))
      }
      callback(null)
    })
  }
  const timer = setInterval(() => socket.checkSynapse(() => {}), 2000)
  socket.once('disconnect', () => {
    clearInterval(timer)
    sockets.delete(socket)
  })
}
