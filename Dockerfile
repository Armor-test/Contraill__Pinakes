FROM --platform=$BUILDPLATFORM node:24-alpine AS web
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS api
ARG TARGETOS TARGETARCH
WORKDIR /src
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
COPY VERSION /VERSION
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w -X main.version=$(cat /VERSION)" -o /pinakes ./cmd/pinakes && mkdir -p /out/data

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=api /pinakes /pinakes
COPY --from=web /web/dist /web
# /data holds the master key; owned by the nonroot user so a fresh volume is writable.
COPY --from=api --chown=65532:65532 /out/data /data
ENV PINAKES_WEB_DIR=/web
EXPOSE 8080
ENTRYPOINT ["/pinakes"]
