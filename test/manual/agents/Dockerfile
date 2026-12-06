FROM node:22-bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates curl jq git ripgrep && rm -rf /var/lib/apt/lists/*
RUN npm install -g @anthropic-ai/claude-code @openai/codex @earendil-works/pi-coding-agent && npm cache clean --force
RUN useradd -m -s /bin/bash agent && mkdir -p /work && chown agent /work
USER agent
WORKDIR /work
