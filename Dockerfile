FROM caddy:2-alpine AS caddy
COPY Caddyfile /etc/caddy/Caddyfile
COPY frontend/assets/site.css /srv/assets/site.css
COPY frontend/assets/admin.js /srv/assets/admin.js

FROM golang:1.26-alpine AS build
WORKDIR /src

COPY backend/go.mod backend/go.sum ./backend/
WORKDIR /src/backend
RUN go mod download

COPY backend/ /src/backend/
COPY api/ /src/api/
COPY frontend/assets/ /src/frontend/assets/
COPY frontend/templates/ /src/frontend/templates/
COPY entradas/ /src/entradas/
RUN mkdir -p /src/drafts
RUN mkdir -p /src/uploads

RUN go generate ./...
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/blog .

FROM gcr.io/distroless/static-debian13:nonroot
WORKDIR /app
COPY --from=build /out/blog /app/blog
COPY --from=build --chown=65532:65532 /src/frontend/assets /app/frontend/assets
COPY --from=build --chown=65532:65532 /src/frontend/templates /app/frontend/templates
COPY --from=build --chown=65532:65532 /src/entradas /data/entradas
COPY --from=build --chown=65532:65532 /src/drafts /data/drafts
COPY --from=build --chown=65532:65532 /src/uploads /data/uploads

ENV ADDR=:8080 \
    POSTS_DIR=/data/entradas \
    DRAFTS_DIR=/data/drafts \
    UPLOADS_DIR=/data/uploads \
    ASSETS_DIR=/app/frontend/assets \
    TEMPLATE_FILE=/app/frontend/templates/pages.html
EXPOSE 8080
USER 65532:65532
ENTRYPOINT ["/app/blog"]
