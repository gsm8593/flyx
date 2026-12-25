#!/bin/bash
# Negative preflight regressions; run on a disposable Docker test host only.
set -euo pipefail
cd "$(dirname "$0")/.."
image=${1:?Usage: bash tests/test-installer-ci-isolation.sh IMAGE}
dir=$(mktemp -d "${TMPDIR:-/tmp}/flyx-ci-isolation.XXXXXXXX")
trap 'rm -rf -- "$dir"' EXIT
printf 'untouched\n' > "$dir/sentinel"

reject() {
  local name=$1 expected=$2; shift 2
  if docker run --rm --network none --user 0:0 "$@" \
      -v "$PWD:/workspace:ro" -w /workspace --entrypoint /bin/bash \
      "$image" tests/run-installer-ci.sh >"$dir/output" 2>&1; then
    echo "FAIL: $name unexpectedly succeeded" >&2; exit 1
  fi
  if ! grep -Fq "$expected" "$dir/output"; then
    echo "FAIL: $name rejected for an unexpected reason" >&2
    cat "$dir/output" >&2; exit 1
  fi
  [[ $(<"$dir/sentinel") == untouched ]] || { echo "Host sentinel changed" >&2; exit 1; }
  echo "PASS: $name"
}
reject 'missing opt-in' 'explicit FLYX_DISPOSABLE_INSTALLER_TEST=yes' 
reject 'host PID namespace' 'PID 1' -e FLYX_DISPOSABLE_INSTALLER_TEST=yes --pid host
for target in /root/host-fixture /tmp/host-fixture /etc/init.d; do
  reject "host mount $target" 'Refusing non-overlay root or mounts over test-managed paths' \
    -e FLYX_DISPOSABLE_INSTALLER_TEST=yes --mount "type=bind,src=$dir,dst=$target,readonly"
done
if docker run --rm --network none --user 0:0 -e FLYX_DISPOSABLE_INSTALLER_TEST=yes \
    -v "$PWD:/workspace:rw" -w /workspace --entrypoint /bin/bash "$image" \
    tests/run-installer-ci.sh >"$dir/output" 2>&1; then
  echo 'FAIL: writable workspace unexpectedly accepted' >&2; exit 1
fi
grep -Fq 'Requires a read-only /workspace mount' "$dir/output" || {
  echo 'FAIL: writable workspace rejected for an unexpected reason' >&2; cat "$dir/output" >&2; exit 1;
}
echo 'PASS: writable workspace'

# Remove acl only inside a fresh, offline test container. Exercise the real
# update entry point with normal Alpine PATH and fail if it invokes apk/curl.
docker run --rm --network none --user 0:0 -v "$PWD:/workspace:ro" \
  --entrypoint /bin/bash "$image" -euc '
    apk del --no-network acl >/dev/null
    if command -v getfacl >/dev/null; then echo "getfacl still installed" >&2; exit 1; fi
    testdir=$(mktemp -d /root/no-acl-test.XXXXXXXX)
    source <(sed "/^# 执行主函数$/,$ d" /workspace/install.sh)
    INSTALL_DIR=$testdir; AGENT_NAME=flyx-agent
    printf old > "$testdir/flyx-agent"
    printf previous > "$testdir/flyx-agent.bak"
    apk() { touch "$testdir/apk-called"; return 1; }
    curl() { touch "$testdir/curl-called"; return 1; }
    systemctl() { touch "$testdir/service-called"; return 1; }
    rc-service() { touch "$testdir/service-called"; return 1; }
    confirm_legacy_agent() { :; }
    if update_agent >"$testdir/output" 2>&1; then echo "update unexpectedly succeeded" >&2; exit 1; fi
    grep -Fq getfacl "$testdir/output"
    grep -Fq "apk add --no-cache acl" "$testdir/output"
    [[ $(<"$testdir/flyx-agent") == old && $(<"$testdir/flyx-agent.bak") == previous ]]
    [[ ! -e "$testdir/apk-called" && ! -e "$testdir/curl-called" && ! -e "$testdir/service-called" ]]
    [[ -z $(find "$testdir" -maxdepth 1 -name ".flyx-agent.*" -print) ]]
  '
echo 'PASS: Alpine without getfacl fails closed without package install or download'
