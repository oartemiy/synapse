#!/bin/sh
set -eu
target=login
if [ "${SYNAPSE_GITLAB_LOGOUT:-}" = 1 ]; then target=logout/gitlab; fi
echo "<!doctype html><title>Overleaf logout</title><main data-return='http://portal.localhost:8080/$target'>Signing out</main><script src='/end.js'></script>" > /opt/synapse/synapse-end.html
