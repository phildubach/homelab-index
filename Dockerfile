FROM node:22-alpine AS web
WORKDIR /app/web
COPY web/package*.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM golang:1.27-alpine AS server
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY main.go ./
COPY internal/ ./internal/
COPY --from=web /app/web/dist ./web/dist
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /homelab-index .

FROM alpine:3.22
RUN apk add --no-cache ca-certificates
COPY --from=server /homelab-index /homelab-index
COPY LICENSE THIRD_PARTY_LICENSES.md /licenses/
VOLUME /config
EXPOSE 8080
ENV CONFIG_PATH=/config/index.yaml
ENTRYPOINT ["/homelab-index"]
