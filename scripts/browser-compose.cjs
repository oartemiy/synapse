const assert = require('node:assert/strict');
const { execFileSync } = require('node:child_process');

function compose(args, stdio = 'inherit', {overlay, env = process.env} = {}) {
  return execFileSync('docker', [
    'compose', '--env-file', process.env.SYNAPSE_DEMO_ENV_FILE || 'deployments/.env',
    '-f', 'deployments/compose.yaml',
    ...(overlay ? ['-f', overlay] : []),
    ...(process.env.SYNAPSE_DEMO_COMPOSE_PROJECT ? ['-p', process.env.SYNAPSE_DEMO_COMPOSE_PROJECT] : []),
    ...args,
  ], { stdio, env });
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

function queryDatabase(sql) {
  return compose(['exec', '-T', 'db', 'psql', '-X', '-U', 'synapse', '-d', 'synapse', '-Atc', sql], 'pipe')
    .toString().trim();
}

function restartDatabase() {
  assert.ok(process.env.SYNAPSE_DEMO_COMPOSE_PROJECT, 'Use an isolated Compose project for the database restart');
  compose(['stop', 'portal']);
  compose(['restart', 'db']);
  compose(['up', '-d', '--no-build', '--wait', 'db']);
  compose(['up', '-d', '--no-build', '--wait', 'portal']);
}

module.exports = { attachStorage, compose, queryDatabase, restartDatabase };
