# Pinned patch tag: stdlib CVE fixes (govulncheck) land per patch release.
FROM golang:1.26.10-alpine AS builder
WORKDIR /app
COPY go.mod ./
# If there's no go.sum, that's fine.
RUN go mod download || true
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -o /agent ./cmd/agent

FROM alpine:3.22
# pg_dump, psql and createdb for POSTGRES jobs. pg_dump refuses servers newer
# than itself, so keep this at the newest PostgreSQL version you back up.
RUN apk --no-cache add ca-certificates tzdata postgresql17-client \
    && pg_dump --version && psql --version && createdb --version
WORKDIR /app
COPY --from=builder /agent .
CMD ["./agent"]
