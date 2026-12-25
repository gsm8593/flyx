#!/bin/bash
# Run only on a Docker test host; all lifecycle operations stay inside containers.
set -euo pipefail
cd "$(dirname "$0")/.."
image=${1:?Usage: bash tests/test-openrc-isolation.sh IMAGE}
dir=$(mktemp -d "${TMPDIR:-/tmp}/flyx-openrc-isolation.XXXXXXXX")
prefix="flyx-openrc-isolation-${dir##*.}"
cleanup() {
  for cidfile in "$dir"/*.cid; do
    if [[ -s $cidfile ]]; then
      id=$(<"$cidfile")
      [[ $id =~ ^[0-9a-f]{64}$ ]] && docker rm -f "$id" >/dev/null 2>&1 || true
    fi
  done
  rm -rf -- "$dir"
}
trap cleanup EXIT
mkdir -p "$dir/shared" "$dir/direct"

# The bootstrap runs inside each negative container, installs explicit
# interceptors before the script, then execs it as PID 1 (except the PID case).
# A marker in container logs makes a service call observable even after --rm.
bootstrap='
set -eu
# Intercept absolute command paths too. FD 3 bypasses any
# redirection of service stdout/stderr by the tested script.
exec 3>&2
for cmd in rc-service rc-update; do
  command_path=$(command -v "$cmd")
  case "$command_path" in /*) ;; *) echo "Missing $cmd" >&2; exit 98 ;; esac
  printf "#!/bin/sh\necho SERVICE_OPERATION_SENTINEL:%s >&3\nexit 97\n" "$cmd" > "$command_path"
  chmod +x "$command_path"
done
case "${CASE:-}" in
  probe) rc-service sentinel >/dev/null 2>&1 || :; rc-update sentinel >/dev/null 2>&1 || :; exit 99 ;;
  alias-init) rm -rf /etc/init.d; ln -s /alias /etc/init.d ;;
  alias-network) rm -rf /etc/network; ln -s /alias /etc/network ;;
  symlink-init) rm -rf /etc/init.d; ln -s /root /etc/init.d ;;
  symlink-interfaces) rm -f /etc/network/interfaces; ln -s /root/target /etc/network/interfaces ;;
esac
if [ "${CASE:-}" = child ]; then
  /bin/sh /workspace/test-install-scripts-alpine.sh
else
  exec /bin/sh /workspace/test-install-scripts-alpine.sh
fi
'

# Check that the sentinel really records a service invocation, rather than
# treating an absent log marker alone as sufficient evidence.
if docker run --rm --name "$prefix-probe" --cidfile "$dir/probe.cid" \
    --network none -e CASE=probe --entrypoint /bin/sh "$image" -c "$bootstrap" \
    >"$dir/probe.log" 2>&1; then
  echo 'FAIL: sentinel probe unexpectedly succeeded' >&2; exit 1
fi
if ! grep -Fq 'SERVICE_OPERATION_SENTINEL:rc-service' "$dir/probe.log" || \
   ! grep -Fq 'SERVICE_OPERATION_SENTINEL:rc-update' "$dir/probe.log"; then
  echo 'FAIL: sentinel probe did not record a service call' >&2
  cat "$dir/probe.log" >&2; exit 1
fi

audit_log() {
  local name=$1 expected=$2
  if ! grep -Fq "$expected" "$dir/$name.log"; then
    echo "FAIL: $name rejected for an unexpected reason" >&2
    cat "$dir/$name.log" >&2; exit 1
  fi
  if grep -Fq 'SERVICE_OPERATION_SENTINEL:' "$dir/$name.log"; then
    echo "FAIL: $name invoked a service operation before rejection" >&2
    cat "$dir/$name.log" >&2; exit 1
  fi
  echo "PASS: $name rejected without rc-service or rc-update"
}
reject() {
  local name=$1 network=$2 expected=$3; shift 3
  if docker run --rm --name "$prefix-$name" --cidfile "$dir/$name.cid" \
      --network "$network" --user 0:0 "$@" --entrypoint /bin/sh "$image" \
      -c "$bootstrap" >"$dir/$name.log" 2>&1; then
    echo "FAIL: $name unexpectedly succeeded" >&2; exit 1
  fi
  audit_log "$name" "$expected"
}
common=(-e FLYX_DISPOSABLE_OPENRC_TEST=yes -e FLYX_OPENRC_NETWORK_NONE=yes)
workspace=(-v "$PWD:/workspace:ro")
reject missing-opt-in none 'Requires explicit opt-in and PID 1' \
  -e FLYX_OPENRC_NETWORK_NONE=yes "${workspace[@]}"
reject non-pid-one none 'Requires explicit opt-in and PID 1' \
  "${common[@]}" -e CASE=child "${workspace[@]}"
reject missing-network-attestation none 'Requires explicit FLYX_OPENRC_NETWORK_NONE=yes' \
  -e FLYX_DISPOSABLE_OPENRC_TEST=yes "${workspace[@]}"
reject bridge bridge 'Refusing network: cannot establish a single loopback-only interface' \
  "${common[@]}" "${workspace[@]}"
reject alias-init none 'Refusing symlink or non-directory managed path: /etc/init.d' \
  "${common[@]}" -e CASE=alias-init "${workspace[@]}" -v "$dir/shared:/alias"
reject alias-network none 'Refusing symlink or non-directory managed path: /etc/network' \
  "${common[@]}" -e CASE=alias-network "${workspace[@]}" -v "$dir/shared:/alias"
reject symlink-init none 'Refusing symlink or non-directory managed path: /etc/init.d' \
  "${common[@]}" -e CASE=symlink-init "${workspace[@]}"
reject symlink-interfaces none 'Refusing symlink or non-file managed path: /etc/network/interfaces' \
  "${common[@]}" -e CASE=symlink-interfaces "${workspace[@]}"
reject direct-mount none 'Refusing non-overlay root or non-allowlisted mounts' \
  "${common[@]}" "${workspace[@]}" -v "$dir/direct:/etc/init.d"
reject other-mount none 'Refusing non-overlay root or non-allowlisted mounts' \
  "${common[@]}" "${workspace[@]}" -v "$dir/shared:/alias"
reject writable-workspace none 'Refusing non-overlay root or non-allowlisted mounts' \
  "${common[@]}" -v "$PWD:/workspace:rw"

docker run --rm --name "$prefix-none" --cidfile "$dir/none.cid" \
  --network none --user 0:0 "${common[@]}" "${workspace[@]}" \
  --entrypoint /bin/sh "$image" /workspace/test-install-scripts-alpine.sh
echo 'PASS: network none lifecycle'
