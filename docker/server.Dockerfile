# Development stage - run with go run, source can be volume-mounted for live reload
FROM golang:1.26.12-alpine3.24 AS development

RUN apk add --no-cache git ca-certificates tzdata curl nodejs npm

WORKDIR /app

# Copy agent binaries (run `make build-all-for-docker` in agent-source-code if agents-prebuilt is missing).
# Scripts are not copied: they are go:embed'ed into the server binary.
COPY --chmod=755 agents-prebuilt/patchmon-agent-* agents-prebuilt/PatchMonAgent.pk[g] agents-prebuilt/keys.bundl[e] ./agents/

# Build frontend for embed
COPY LICENSE LICENSE-ENTERPRIS[E] THIRD-PARTY-NOTICES ./

WORKDIR /app/frontend
COPY frontend/package*.json ./
RUN npm install --ignore-scripts --legacy-peer-deps 2>/dev/null || true
COPY frontend/ ./
RUN npm run build

WORKDIR /app/server
COPY server-source-code/ ./
RUN mkdir -p cmd/server/static/frontend && cp -r /app/frontend/dist cmd/server/static/frontend/

RUN go mod download

EXPOSE 3000

HEALTHCHECK --interval=10s --timeout=5s --start-period=60s --retries=5 \
  CMD curl -f http://localhost:${PORT:-3000}/health || exit 1

# Default: run server. Override CMD or use volume mount for live reload
ENV AGENTS_DIR=/app/agents
ENV PORT=3000
CMD ["go", "run", "./cmd/server"]

# SSG content stage — download ComplianceAsCode datastream files at build time.
# Pass --build-arg SSG_VERSION=0.1.80 to pin a specific version; otherwise
# the latest GitHub release is resolved automatically.
#
# Pinned to $BUILDPLATFORM for the same reason as frontend-builder: the payload
# is ssg-*-ds.xml datastream files, which are architecture-independent. Left
# unpinned, this stage downloaded and unpacked the same ~30s archive once per
# target platform, and did the unpacking under QEMU for the non-native one.
FROM --platform=$BUILDPLATFORM alpine:3.24 AS ssg-content
ARG SSG_VERSION=""
# ssg-prebuilt/ holds signed datastreams staged by docker/build.sh or CI; with only
# .gitkeep in it the stage downloads unsigned content itself.
COPY docker/ssg-fetch.sh /ssg-fetch.sh
COPY ssg-prebuilt/ /ssg-prebuilt/
RUN if [ -f /ssg-prebuilt/.ssg-version ]; then \
      VER="$(cat /ssg-prebuilt/.ssg-version)"; \
      if [ -n "${SSG_VERSION}" ] && [ "${SSG_VERSION}" != "${VER}" ]; then \
        echo "ERROR: ssg-prebuilt holds ${VER}, SSG_VERSION is ${SSG_VERSION}" >&2; exit 1; \
      fi; \
      mkdir -p /ssg-content \
      && cp /ssg-prebuilt/ssg-*-ds.xml /ssg-prebuilt/.ssg-version /ssg-content/ \
      && for sig in /ssg-prebuilt/ssg-*-ds.xml.sig; do [ -f "$sig" ] && cp "$sig" /ssg-content/ || true; done; \
    else \
      apk add --no-cache wget unzip && sh /ssg-fetch.sh /ssg-content "${SSG_VERSION}"; \
    fi

# Production stage — hardened Alpine runtime (no -dev; no shell/apk). Use 3.24 for production.
FROM dhi.io/alpine-base:3.24

# Runtime image has no apk; ca-certificates/tzdata are in the base. No RUN needed.

WORKDIR /app

# Prebuilt by CI or by docker/build.sh, the same way agents-prebuilt/ is. The
# version, community counts, frontend and release notes are all baked in at
# compile time, so this image and the release assets are the same binary.
ARG TARGETARCH
COPY --chmod=755 server-prebuilt/patchmon-server-linux-${TARGETARCH} ./patchmon-server

# Copy SSG content (SCAP datastream files for compliance scanning)
COPY --from=ssg-content /ssg-content ./ssg-content/

# Copy agent binaries to /app/agents (in-image, read-only; no volume).
# Scripts are not copied: they are go:embed'ed into the server binary.
COPY --chmod=755 agents-prebuilt/patchmon-agent-* agents-prebuilt/PatchMonAgent.pk[g] agents-prebuilt/keys.bundl[e] ./agents/

COPY LICENSE LICENSE-ENTERPRIS[E] THIRD-PARTY-NOTICES ./licences/

# Entrypoint starts server (no volume copy; agents served from image)
COPY --chmod=755 docker/backend.docker-entrypoint.sh ./entrypoint.sh

ENV PORT=3000
ENV AGENTS_DIR=/app/agents
ENV SSG_CONTENT_DIR=/app/ssg-content
# Cap Go heap to reduce RAM (override at runtime if needed, e.g. GOMEMLIMIT=128MiB)
ENV GOMEMLIMIT=256MiB

EXPOSE 3000

HEALTHCHECK --interval=10s --timeout=5s --start-period=30s --retries=5 \
  CMD wget -q -O /dev/null http://localhost:${PORT:-3000}/health || exit 1

ENTRYPOINT ["./entrypoint.sh"]
