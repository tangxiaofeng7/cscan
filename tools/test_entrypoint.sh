#!/usr/bin/env bash
# Feed the entry script over stdin. The container has no host mounts.
set -euo pipefail

image=$(awk 'toupper($1) == "FROM" { image = $2 } END { print image }' docker/Dockerfile.api)
[[ "$image" == alpine:* ]] || { echo "Review the API runtime image for entrypoint tests" >&2; exit 1; }
checks=$(cat <<'SH'
cd /app/data
cat > entrypoint.sh
file=/app/data/.jwt_secret
unset CSCAN_JWT_SECRET
sh ./entrypoint.sh sh -ec 'test -n "$CSCAN_JWT_SECRET"'
test -s "$file"
test "$(stat -c %a "$file")" = 600
EXPECTED="$(cat "$file")"
export EXPECTED
sh ./entrypoint.sh sh -ec 'test "$CSCAN_JWT_SECRET" = "$EXPECTED"'

# Exercise literal backslashes, leading hyphens and whitespace with a fixture.
EXPECTED='-n fixture\n\c $dollar % @'
export EXPECTED
CSCAN_JWT_SECRET=$EXPECTED sh ./entrypoint.sh sh -ec 'test "$CSCAN_JWT_SECRET" = "$EXPECTED"'
test "$(cat "$file")" = "$EXPECTED"
test "$(stat -c %a "$file")" = 600
sh ./entrypoint.sh sh -ec 'test "$CSCAN_JWT_SECRET" = "$EXPECTED"'

# Simulate an interrupted replacement. An explicit secret still works but
# the previous persistent file must remain intact for a later restart.
CSCAN_JWT_SECRET=temporary sh -c 'mv() { return 1; }; set -- true; . ./entrypoint.sh'
test "$(cat "$file")" = "$EXPECTED"
set -- "$file".*
test ! -e "$1"
if sh -c 'cat() { return 1; }; set -- true; . ./entrypoint.sh'; then
    echo "Accepted a failed JWT secret read" >&2
    exit 1
fi
test "$(cat "$file")" = "$EXPECTED"
: > "$file"
if sh ./entrypoint.sh true; then
    echo "Accepted an empty persisted secret" >&2
    exit 1
fi
rm "$file"
if sh -c 'mktemp() { return 1; }; set -- true; . ./entrypoint.sh'; then
    echo "Accepted an unpersisted generated secret" >&2
    exit 1
fi
test ! -e "$file"
mkdir "$file"
if sh ./entrypoint.sh true; then
    echo "Accepted a directory instead of a JWT secret file" >&2
    exit 1
fi
test -z "$(ls -A "$file")"
SH
)
docker run --rm -i --network none --read-only --cap-drop=ALL --security-opt=no-new-privileges \
    --tmpfs /app/data:rw,noexec,nosuid,nodev,mode=0700 \
    --entrypoint /bin/sh "$image" -euc "$checks" < docker/entrypoint.sh
