#!/bin/sh
set -eu

SSL_DIR="/etc/nginx/ssl"
CERT_FILE="$SSL_DIR/server.crt"
KEY_FILE="$SSL_DIR/server.key"

# 创建 SSL 目录
mkdir -p "$SSL_DIR"

# 只初始化空卷。已配置的证书（包括外部托管的有效链接）和私钥不能被自动覆盖。
if [ -f "$CERT_FILE" ] && [ -s "$CERT_FILE" ] && [ -f "$KEY_FILE" ] && [ -s "$KEY_FILE" ]; then
    echo "SSL certificate already exists, skipping generation."
elif [ -e "$CERT_FILE" ] || [ -L "$CERT_FILE" ] || [ -e "$KEY_FILE" ] || [ -L "$KEY_FILE" ]; then
    echo "Incomplete SSL certificate or key. Restore both files before restarting." >&2
    exit 1
else
    echo "Generating self-signed SSL certificate..."
    previous_umask=$(umask)
    umask 077
    tmpdir=$(mktemp -d "$SSL_DIR/.cert.XXXXXX")
    cleanup_cert() {
        rm -f "$tmpdir/key" "$tmpdir/cert"
        rmdir "$tmpdir"
    }
    trap cleanup_cert EXIT
    openssl req -x509 -nodes -days 3650 -newkey rsa:2048 \
        -keyout "$tmpdir/key" \
        -out "$tmpdir/cert" \
        -subj "/C=CN/ST=Beijing/L=Beijing/O=CSCAN/OU=IT/CN=localhost" \
        -addext "subjectAltName=DNS:localhost,DNS:*.localhost,IP:127.0.0.1"
    chmod 600 "$tmpdir/key"
    # 同卷硬链接采用独占创建，防止并发初始化时混用两对文件。
    ln -T "$tmpdir/key" "$KEY_FILE"
    if ! ln -T "$tmpdir/cert" "$CERT_FILE"; then
        if [ "$KEY_FILE" -ef "$tmpdir/key" ]; then
            rm -f "$KEY_FILE"
        fi
        exit 1
    fi
    cleanup_cert
    trap - EXIT
    umask "$previous_umask"
    echo "SSL certificate generated successfully."
fi

# 启动 nginx
exec nginx -g "daemon off;"
