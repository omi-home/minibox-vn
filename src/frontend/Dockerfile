# syntax=docker/dockerfile:1
# Dựng từ gốc repo: docker build -f src/frontend/Dockerfile .

FROM node:24-alpine@sha256:deb5d6677935319519001805859a80efb24b45a7e9e291f574809f3b938eba6f AS build
ENV CI=true
RUN corepack enable
WORKDIR /src
# Sao khai phụ thuộc trước để sửa nguồn không buộc cài lại (lớp cache của pnpm install giữ nguyên).
COPY src/frontend/package.json src/frontend/pnpm-lock.yaml src/frontend/pnpm-workspace.yaml ./
COPY src/frontend/apps/admin/package.json ./apps/admin/package.json
COPY src/frontend/packages/api-clients/package.json ./packages/api-clients/package.json
COPY src/frontend/packages/config/package.json ./packages/config/package.json
COPY src/frontend/packages/ui/package.json ./packages/ui/package.json
COPY src/frontend/e2e/package.json ./e2e/package.json
RUN --mount=type=cache,target=/root/.local/share/pnpm/store pnpm install --frozen-lockfile
COPY src/frontend/ ./
RUN pnpm --filter @minibox/admin build

FROM node:24-alpine@sha256:deb5d6677935319519001805859a80efb24b45a7e9e291f574809f3b938eba6f
ENV NODE_ENV=production NEXT_TELEMETRY_DISABLED=1 PORT=3000 HOSTNAME=0.0.0.0
WORKDIR /app
# standalone đã gồm node_modules cần chạy; outputFileTracingRoot là src/frontend.
COPY --from=build --chown=node:node /src/apps/admin/.next/standalone ./
COPY --from=build --chown=node:node /src/apps/admin/.next/static ./apps/admin/.next/static
USER node
EXPOSE 3000
CMD ["node", "apps/admin/server.js"]
