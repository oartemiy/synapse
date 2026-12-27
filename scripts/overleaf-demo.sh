#!/bin/sh
set -eu
case "${SYNAPSE_DEMO_COMPOSE_PROJECT:?}" in ft11-gl-?*) ;; *) exit 1;; esac
docker compose --env-file "${SYNAPSE_DEMO_ENV_FILE:?}" -p "$SYNAPSE_DEMO_COMPOSE_PROJECT" \
 -f deployments/compose.yaml -f deployments/compose.overleaf.yaml exec -T overleaf \
 bash -ec 'source /etc/container_environment.sh; cd /overleaf/services/web; exec /sbin/setuser www-data node scripts/synapse.mjs "$@"' synapse "$@"
