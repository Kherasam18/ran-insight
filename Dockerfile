# One image for every service; the command picks the role (all, simulate, ingest, api).

# --- dashboard ---
FROM node:24-alpine AS web
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

# --- Go binary ---
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/ran-insight ./cmd/ran-insight

# --- runtime ---
FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /app
COPY --from=build /out/ran-insight /app/ran-insight
COPY --from=web /web/dist /app/web
COPY docs/kb /app/kb
ENV WEB_DIR=/app/web KB_DIR=/app/kb
EXPOSE 8080 9091
USER nonroot:nonroot
ENTRYPOINT ["/app/ran-insight"]
CMD ["all"]
