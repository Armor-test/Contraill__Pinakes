FROM node:24-alpine AS web
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM golang:1.27-alpine AS api
WORKDIR /src
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /pinakes ./cmd/pinakes

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=api /pinakes /pinakes
COPY --from=web /web/dist /web
ENV PINAKES_WEB_DIR=/web
EXPOSE 8080
ENTRYPOINT ["/pinakes"]
