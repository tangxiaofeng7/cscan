FROM nginx:alpine
RUN command -v curl >/dev/null || apk add --no-cache curl
COPY --chmod=0755 cscan-api artex /app/
COPY --chmod=0755 mcp.test /checks
COPY cscan.yaml /app/
COPY nginx.conf /etc/nginx/conf.d/default.conf
COPY dist/ /usr/share/nginx/html/
