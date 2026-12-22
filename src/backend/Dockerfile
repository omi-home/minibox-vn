# syntax=docker/dockerfile:1
# Dựng từ gốc repo: docker build -f src/backend/Dockerfile --build-arg CMD=<đường dẫn cmd> .
# CMD tính từ src/backend, ví dụ services/identity/cmd/identity.

FROM golang:1.27-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build
ARG CMD
WORKDIR /src
COPY src/backend/go.mod src/backend/go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY src/backend/ ./
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    test -n "$CMD" && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/app "./$CMD"

FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
COPY --from=build /out/app /app
USER 65532:65532
ENTRYPOINT ["/app"]
