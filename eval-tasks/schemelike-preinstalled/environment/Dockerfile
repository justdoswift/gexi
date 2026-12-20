FROM alexgshaw/schemelike-metacircular-eval:20251031
WORKDIR /app
COPY wheels /tmp/wheels
COPY node-v22.20.0-linux-x64.tar.gz /tmp/node.tar.gz
RUN python3 -m pip install --no-cache-dir --no-index --find-links /tmp/wheels pytest==8.4.1 pytest-json-ctrf==0.3.5 \
 && rm -rf /tmp/wheels \
 && tar -xzf /tmp/node.tar.gz -C /usr/local --strip-components=1 \
 && rm /tmp/node.tar.gz \
 && node --version && npm --version \
 && npm install -g --no-audit --no-fund @earendil-works/pi-coding-agent@1.10.0 \
 && rm -rf /root/.npm \
 && pi --version
