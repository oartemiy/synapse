const assert = require('node:assert/strict');
const { execFileSync } = require('node:child_process');
const { compose } = require('./browser-compose.cjs');

const project = process.env.SYNAPSE_DEMO_COMPOSE_PROJECT;

function requireTestStand() {
  assert.match(project || '', /^ft11-[a-z0-9]+$/);
  assert.ok(process.env.SYNAPSE_DEMO_ENV_FILE);
  assert.equal(containers().length, 0, 'Stop existing test servers before running');
}

function labCompose(args, env) {
  return compose(args, 'pipe', {overlay: 'deployments/compose.lab.yaml', env});
}

async function withMissingImage(check) {
  const restart = ['up', '--no-build', '-d', '--wait', '--no-deps', 'hub'];
  try {
    labCompose(restart, {...process.env, SYNAPSE_LAB_IMAGE: project + '-lab:missing'});
    await check();
  } finally {
    labCompose(restart);
  }
}

function recreateStand() {
  requireTestStand();
  labCompose(['down']);
  labCompose(['up', '-d', '--wait', '--no-build']);
}

function docker(...args) {
  return execFileSync('docker', args, {stdio: 'pipe', encoding: 'utf8'}).trim();
}

function containers() {
  return docker('ps', '--filter', 'label=synapse.lab.project=' + project, '--format', '{{.ID}}')
    .split('\n').filter(Boolean);
}

function checkIsolation(a, b) {
  const ids = containers();
  assert.equal(ids.length, 2);
  const homes = new Set();
  for (const id of ids) {
    const mounts = JSON.parse(docker('inspect', '-f', '{{json .Mounts}}', id));
    assert.equal(mounts.length, 1);
    assert.equal(mounts[0].Destination, '/home/lab');
    homes.add(mounts[0].Name);
    assert.equal(docker('inspect', '-f', '{{.HostConfig.NetworkMode}}', id), project + '_lab');
    docker('exec', id, 'python', '-c', `
import os, socket
assert os.getuid() == os.getgid() == 1000
assert not os.path.exists("/var/run/docker.sock")
for name in ("JUPYTERHUB_CLIENT_SECRET", "DATABASE_URL", "POSTGRES_PASSWORD",
             "CONFIGPROXY_AUTH_TOKEN", "MINIO_ROOT_PASSWORD", "SYNAPSE_MINIO_SECRET_KEY"):
    assert name not in os.environ
for service in ("db", "minio", "portal"):
    try:
        socket.gethostbyname(service)
    except socket.gaierror:
        continue
    raise AssertionError(service)
`);
  }
  assert.deepEqual(homes, new Set([a,b].map(m => project + '-lab-home-' + m.id)));
}

module.exports = { requireTestStand, withMissingImage, recreateStand, containers, checkIsolation };
