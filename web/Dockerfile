# CSCAN Web 前端 Dockerfile
# 支持多架构: linux/amd64, linux/arm64

FROM node:24-alpine AS builder

WORKDIR /app

COPY package*.json ./
ENV NPM_CONFIG_REPLACE_REGISTRY_HOST=always
RUN npm ci

COPY . .

# 注入根目录 VERSION（Docker 构建上下文仅包含 web/）
ARG VERSION=unknown
ENV APP_VERSION=$VERSION

# 添加构建时间戳，强制每次都重新构建
ARG BUILD_TIME
ENV BUILD_TIME=$BUILD_TIME

RUN npm run build

FROM nginx:1.27-alpine3.20

# 安装 openssl 用于生成自签证书
RUN apk add --no-cache openssl

COPY --from=builder /app/dist /usr/share/nginx/html
COPY nginx.conf /etc/nginx/conf.d/default.conf
COPY docker-entrypoint.sh /docker-entrypoint.sh
RUN chmod +x /docker-entrypoint.sh

EXPOSE 80 443

ENTRYPOINT ["/docker-entrypoint.sh"]
