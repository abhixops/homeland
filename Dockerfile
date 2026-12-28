FROM node:20-alpine AS css-builder
WORKDIR /build
COPY package.json tailwind.config.js ./
RUN npm install
COPY web/static/css/app.css web/static/css/
COPY web/templates/ web/templates/
RUN npx tailwindcss -i web/static/css/app.css -o web/static/css/tailwind.css --minify

FROM golang:1.26-alpine AS go-builder
RUN apk add --no-cache git
WORKDIR /build
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
ARG COMMIT=unknown
ARG BUILD_DATE=unknown
RUN CGO_ENABLED=0 GOOS=linux go build \
    -ldflags="-s -w -X main.version=${VERSION} -X main.commit=${COMMIT} -X main.buildDate=${BUILD_DATE}" \
    -o homeland ./cmd/homeland/

FROM alpine:3.19
RUN apk add --no-cache ca-certificates tzdata curl wget
RUN adduser -D -h /app homeland
WORKDIR /app

# Copy Go binary
COPY --from=go-builder /build/homeland .

# Copy frontend assets
COPY --from=css-builder /build/web/static/css/tailwind.css web/static/css/
COPY web/templates/ web/templates/
COPY web/static/js/ web/static/js/
COPY web/static/css/app.css web/static/css/
COPY web/static/assets/ web/static/assets/

# Copy default config
COPY configs/ configs/

# Create icon cache and saved state directories
RUN mkdir -p web/static/icons data && chown -R homeland:homeland /app

USER homeland

# The app writes its port here so the health check follows settings.port
ENV HOMELAND_PORT_FILE=/tmp/homeland.port

EXPOSE 3000

HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 \
    CMD wget -q --spider "http://127.0.0.1:$(cat "$HOMELAND_PORT_FILE" 2>/dev/null || echo 3000)/healthz" || exit 1

ENTRYPOINT ["./homeland"]
