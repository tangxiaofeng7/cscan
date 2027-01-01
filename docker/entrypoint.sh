#!/bin/sh
# API 容器启动入口。
# 配置注入对齐 12-factor：JWT / Mongo / Redis 全部由 Go 配置层经环境变量读取
# （api/internal/config/config.go LoadSecretFromEnv），无需 envsubst 渲染模板，
# 也避免密码特殊字符（@:/ 等）在模板替换时破坏连接串。

set -eu

# 在同一个卷中准备私有文件，完整写入后再替换，避免留下空文件。
JWT_SECRET_FILE="/app/data/.jwt_secret"
previous_umask=$(umask)
umask 077
mkdir -p /app/data
if [ -L "$JWT_SECRET_FILE" ] || { [ -e "$JWT_SECRET_FILE" ] && [ ! -f "$JWT_SECRET_FILE" ]; }; then
    echo "[entrypoint] JWT secret path must be a regular file" >&2
    exit 1
fi
temp_secret=''
cleanup_secret() {
    if [ -n "$temp_secret" ]; then
        rm -f "$temp_secret"
    fi
}
trap cleanup_secret EXIT
prepare_secret() {
    temp_secret=$(mktemp "/app/data/.jwt_secret.XXXXXX") || return 1
    printf '%s' "$CSCAN_JWT_SECRET" > "$temp_secret" || return 1
    chmod 600 "$temp_secret" || return 1
}

if [ -n "${CSCAN_JWT_SECRET:-}" ]; then
    # 显式配置的实例也允许使用只读卷，但不能静默忽略持久化失败。
    if prepare_secret && mv -fT "$temp_secret" "$JWT_SECRET_FILE"; then
        temp_secret=''
    else
        echo "[entrypoint] Warning: cannot persist the supplied JWT secret. Keep it configured on every restart." >&2
    fi
    echo "[entrypoint] Using CSCAN_JWT_SECRET from environment variable"
else
    if [ ! -e "$JWT_SECRET_FILE" ]; then
        CSCAN_JWT_SECRET=$(head -c 48 /dev/urandom | base64 | tr -d '\n/+=')
        if [ "${#CSCAN_JWT_SECRET}" -lt 32 ]; then
            echo "[entrypoint] Unable to generate JWT secret" >&2
            exit 1
        fi
        prepare_secret
        # 首次启动时只允许一个进程创建文件，其余进程读取同一个值。
        if ! ln -T "$temp_secret" "$JWT_SECRET_FILE" 2>/dev/null && [ ! -f "$JWT_SECRET_FILE" ]; then
            echo "[entrypoint] Unable to persist JWT secret" >&2
            exit 1
        fi
    fi
    if [ ! -f "$JWT_SECRET_FILE" ] || [ -L "$JWT_SECRET_FILE" ]; then
        echo "[entrypoint] Invalid JWT secret file" >&2
        exit 1
    fi
    if [ "$(stat -c %a "$JWT_SECRET_FILE")" != "600" ]; then
        chmod 600 "$JWT_SECRET_FILE"
    fi
    CSCAN_JWT_SECRET=$(cat "$JWT_SECRET_FILE")
    if [ -z "$CSCAN_JWT_SECRET" ]; then
        echo "[entrypoint] JWT secret file is empty. Restore the original secret before restarting." >&2
        exit 1
    fi
    echo "[entrypoint] Loaded CSCAN_JWT_SECRET from persistent storage"
fi
cleanup_secret
trap - EXIT
umask "$previous_umask"
export CSCAN_JWT_SECRET
exec "$@"
