#!/bin/bash
# Run only in a disposable Debian VM after setup. Creates persistent accounts.
set -euo pipefail
if [[ $EUID != 0 || ${1:-} != --disposable-vm ]]; then
    echo "Usage (root, disposable VM only): $0 --disposable-vm" >&2
    exit 2
fi
expect_failure() {
    if "$@"; then
        echo "Unexpected success: $*" >&2
        exit 1
    fi
}
base=/srv/rs-smoke
test ! -e "$base"
before=$(docker rootless config get home-base)
docker rootless create rsone --home-base "$base"
docker rootless create --home "$base/two" --user rstwo
test "$before" = "$(docker rootless config get home-base)"
expect_failure docker rootless create rsone --home-base "$base"
docker rootless list | grep -F "$base/two"
for home in "$base/rsone" "$base/two"; do
    cd "$home"
    test "$(stat -c %a .)" = 700
    cat > compose.yaml <<'YAML'
services:
  app:
    image: busybox:1.37
    command: ["sleep","300"]
YAML
    docker ps
    docker rootless info
done
cd "$base/rsone"
docker compose up -d
trap 'cd "$base/rsone" && docker compose down' EXIT
test -n "$(docker compose ps -q app)"
test -z "$(docker compose -f ../two/compose.yaml ps -q app)"
expect_failure docker compose -f compose.yaml -f ../two/compose.yaml ps
expect_failure docker -H unix:///run/docker.sock ps
expect_failure env DOCKER_CONTEXT=other docker ps
expect_failure runuser -u rsone -- docker rootless list
expect_failure runuser -u rsone -- docker rootless create another
expect_failure runuser -u rstwo -- docker compose -f "$base/rsone/compose.yaml" ps
test "$(runuser -u rsone -- docker compose ps -q app)" = "$(docker compose ps -q app)"
test "$(printf hello | docker run --rm -i busybox:1.37 cat)" = hello
rc=0
docker run --rm busybox:1.37 sh -c 'exit 37' || rc=$?
test "$rc" = 37
echo "Smoke test passed"
