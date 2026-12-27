FROM sharelatex/sharelatex@sha256:80daffc72be5e5291797556a371d68f843fd2e7c81f116c2cda52ab6dd420164
COPY . /opt/synapse/
RUN cd /opt/synapse && chmod 644 package*.json && npm ci --ignore-scripts --no-audit --no-fund && python3 patch.py
COPY --chmod=755 init.sh /etc/my_init.d/210_synapse.sh
COPY operator.mjs /overleaf/services/web/scripts/synapse.mjs
