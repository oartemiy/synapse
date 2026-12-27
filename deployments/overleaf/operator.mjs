// Run only inside the isolated CE container, from services/web/scripts.
import { randomBytes, randomUUID } from 'node:crypto'
import { mkdirSync, existsSync, readFileSync, writeFileSync, renameSync } from 'node:fs'
import Registration from '../app/src/Features/User/UserRegistrationHandler.mjs'
import Users from '../app/src/Features/User/UserGetter.mjs'
import Projects from '../app/src/Features/Project/ProjectCreationHandler.mjs'
import Collaborators from '../app/src/Features/Collaborators/CollaboratorsHandler.mjs'

const dir = '/var/lib/overleaf/synapse'
const file = dir + '/users.json'
const issuer = process.env.SYNAPSE_ISSUER
async function main() {
  const [action, ...args] = process.argv.slice(2)
  mkdirSync(dir, { recursive: true, mode: 0o700 })
  const data = existsSync(file)
    ? JSON.parse(readFileSync(file, 'utf8'))
    : { issuer, users: {}, projects: {} }
  if (
    data.issuer !== issuer ||
    new Set(Object.values(data.users)).size !== Object.keys(data.users).length ||
    !args.every((v) => /^[a-f0-9]{32}$/.test(v))
  )
    throw Error('invalid mapping')
  function save() {
    writeFileSync(file + '.tmp', JSON.stringify(data), { mode: 0o600 })
    renameSync(file + '.tmp', file)
  }
  const [a, b] = args
  const users = data.users
  const acl = Collaborators.promises
  if (action === 'prepare' && args.length === 3 && new Set(args).size === 3) {
    for (const sub of args) {
      if (users[sub]) {
        if (!(await Users.promises.getUser(users[sub]))) throw Error('missing user')
        continue
      }
      const email = 's-' + sub + '@synapse.invalid'
      if (await Users.promises.getUserByAnyEmail(email)) throw Error('address conflict')
      const user = await Registration.promises.registerNewUser({
        email,
        analyticsId: randomUUID(),
        password: randomBytes(36).toString('base64url'),
        first_name: 'Demo',
        last_name: sub.slice(0, 8),
      })
      users[sub] = String(user._id)
      save()
    }
    if (!data.projects[a]) {
      const project = await Projects.promises.createProjectFromSnippet(
        users[a],
        'Synapse ' + a.slice(0, 8),
        ['\\documentclass{article}', '\\begin{document}', 'Synapse manuscript', '\\end{document}'],
      )
      const id = String(project._id)
      await acl.addUserIdToProject(id, users[a], users[b], 'readOnly')
      data.projects[a] = { id, reader: b }
      save()
    }
  } else if (args.length === 2 && data.projects[a]?.reader === b) {
    const { id } = data.projects[a]
    if (action === 'remove') await acl.removeUserFromProject(id, users[b])
    else if (action === 'restore') await acl.addUserIdToProject(id, users[a], users[b], 'readOnly')
    else if (['readOnly', 'readAndWrite'].includes(action))
      await acl.setCollaboratorPrivilegeLevel(id, users[b], action)
    else throw Error('unknown action')
  } else throw Error('expected prepare OWNER READER OUTSIDER or action OWNER READER')
  console.log(
    'SYNAPSE_RESULT ' +
      JSON.stringify({ project: data.projects[a].id, ids: args.map((s) => users[s]) }),
  )
}
main()
  .then(() => process.exit(0))
  .catch((err) => {
    console.error('Operator failed', err.name, err.code, err.stack?.split('\n').slice(1, 4).join('\n'))
    process.exit(1)
  })
