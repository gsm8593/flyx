#!/bin/sh
set -eu

# Use an already-prepared disposable Alpine image with bash, curl, timeout,
# getfacl, OpenRC and their runtime dependencies installed. Do not use a shared host,
# privileged container, host PID/network namespace, host mounts, or data volume.
# Example (replace IMAGE with your locally prepared image; no network needed):
# docker run --rm --network none -e FLYX_DISPOSABLE_OPENRC_TEST=yes \
#   -e FLYX_OPENRC_NETWORK_NONE=yes -v "$PWD:/workspace:ro" \
#   --entrypoint /bin/sh IMAGE /workspace/test-install-scripts-alpine.sh
# A container marker alone does not establish disposability; require explicit
# opt-in AND PID 1 (a private PID namespace under the above invocation).
[ "${FLYX_DISPOSABLE_OPENRC_TEST:-}" = yes ] && [ "$$" = 1 ] && \
  [ -f /.dockerenv ] && [ -f /etc/alpine-release ] && [ "$(id -u)" = 0 ] || {
  echo "Requires explicit opt-in and PID 1 in a disposable Docker Alpine container." >&2
  exit 1
}
# Interface names do not prove namespace ownership. Require a separate operator
# attestation plus kernel interface data: exactly one IFF_LOOPBACK interface.
# A loopback-only shared namespace (including host networking) is indistinguishable
# here; /proc/1 is this PID namespace, not authoritative host information.
[ "${FLYX_OPENRC_NETWORK_NONE:-}" = yes ] || {
  echo "Requires explicit FLYX_OPENRC_NETWORK_NONE=yes attestation of private --network none." >&2
  exit 1
}
if ! awk '
  NR <= 2 { next }
  {
    if (split($0, fields, ":") != 2 || fields[1] !~ /^[[:space:]]*[^[:space:]]+[[:space:]]*$/ ||
        split(fields[2], counters) != 16) exit 1
    for (i=1; i<=16; i++) if (counters[i] !~ /^[0-9]+$/) exit 1
    name=fields[1]; gsub(/^[[:space:]]+|[[:space:]]+$/, "", name)
    if (name == "" || name ~ /\// || ++count != 1) exit 1
    flags_file="/sys/class/net/" name "/flags"
    if ((getline flags < flags_file) != 1 || flags !~ /^0x[0-9a-fA-F]+$/) exit 1
    close(flags_file)
    # IFF_LOOPBACK = 0x8. Last hexadecimal digit determines the bit.
    if (substr(flags, length(flags), 1) !~ /^[89a-fA-F]$/) exit 1
  }
  END { if (count != 1) exit 1 }
' /proc/net/dev; then
  echo "Refusing network: cannot establish a single loopback-only interface." >&2
  exit 1
fi
# Check every managed directory and existing ancestor without following links.
# In particular, a lexical mount check alone misses /etc/init.d -> /shared.
for path in /etc /etc/init.d /etc/conf.d /etc/runlevels /etc/runlevels/default \
            /etc/network /run /run/openrc /root /tmp; do
  if [ -L "$path" ] || { [ -e "$path" ] && [ ! -d "$path" ]; }; then
    echo "Refusing symlink or non-directory managed path: $path" >&2
    exit 1
  fi
done
for path in /etc/network/interfaces /run/openrc/softlevel; do
  if [ -L "$path" ] || { [ -e "$path" ] && [ ! -f "$path" ]; }; then
    echo "Refusing symlink or non-file managed path: $path" >&2
    exit 1
  fi
done
# Allow only a Docker overlay root, its standard runtime mounts and the one
# read-only workspace mount. Reject all other mounts, including aliases outside
# managed paths. These checks do not establish backing-store or namespace trust.
if ! awk '
  function member(list, value) { return index("," list ",", "," value ",") != 0 }
  {
    sep=0
    for (i=7; i<=NF; i++) {
      if ($i ~ /^(shared|master|propagate_from):/) bad=1
      if ($i == "-") { sep=i; break }
    }
    if (!sep || sep+3 > NF) { bad=1; next }
    p=$5; type=$(sep+1)
    if (p == "/") { if (type != "overlay" || $4 != "/" || ++root != 1) bad=1 }
    else if (p == "/workspace") {
      if (!member($6, "ro") || ++workspace != 1) bad=1
    }
    else if (p == "/proc" || p == "/proc/bus" || p == "/proc/fs" ||
             p == "/proc/irq" || p == "/proc/sys" || p == "/proc/sysrq-trigger") {
      if (type != "proc") bad=1
    }
    else if (p == "/proc/acpi" || p == "/proc/scsi" || p == "/proc/interrupts" ||
             p == "/proc/kcore" || p == "/proc/keys" || p == "/proc/latency_stats" ||
             p == "/proc/timer_list" || p == "/dev" || p == "/dev/shm" ||
             p == "/sys/firmware") { if (type != "tmpfs") bad=1 }
    else if (p == "/dev/pts") { if (type != "devpts") bad=1 }
    else if (p == "/dev/mqueue") { if (type != "mqueue") bad=1 }
    else if (p == "/sys") { if (type != "sysfs" || !member($6, "ro")) bad=1 }
    else if (p == "/sys/fs/cgroup") { if (type != "cgroup2" && type != "cgroup") bad=1 }
    else if (p == "/etc/hosts" || p == "/etc/hostname" || p == "/etc/resolv.conf") { }
    else bad=1
  }
  END { if (bad || root != 1 || workspace != 1) exit 1 }
' /proc/self/mountinfo; then
  echo "Refusing non-overlay root or non-allowlisted mounts." >&2
  exit 1
fi
for command in bash curl timeout getfacl rc-service rc-update openrc-run; do
  command -v "$command" >/dev/null 2>&1 || { echo "Missing preinstalled dependency: $command" >&2; exit 1; }
done
[ -f /etc/ssl/certs/ca-certificates.crt ] || {
  echo "Missing preinstalled CA certificates; refusing network package install." >&2
  exit 1
}

ROOT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
INSTALL_SCRIPT=${1:-"$ROOT_DIR/install.sh"}
# /tmp is normally sticky and is rejected by the updater's trusted-path check.
# Use an exclusive private directory beneath the container's root-owned /root.
TEST_DIR=$(umask 077; mktemp -d /root/flyx-openrc-test.XXXXXXXX)
export TEST_DIR
# The reservation is private to this test and supplies an unpredictable name.
TEST_NAME="flyx-test-${TEST_DIR##*.}"
export TEST_NAME
SERVICE_FILE="/etc/init.d/$TEST_NAME"
RUNLEVEL_FILE="/etc/runlevels/default/$TEST_NAME"
PID_FILE="/run/$TEST_NAME.pid"
for path in "$SERVICE_FILE" "$RUNLEVEL_FILE" "$PID_FILE" "/etc/conf.d/$TEST_NAME"; do
  if [ -e "$path" ] || [ -L "$path" ]; then
    echo "Refusing to use existing path: $path" >&2
    rm -rf -- "$TEST_DIR"
    exit 1
  fi
done

cleanup() {
  if [ -n "${fixture_pid:-}" ]; then kill "$fixture_pid" 2>/dev/null || true; fi
  # Only the unique reserved name and the private test directory are touched.
  rc-service "$TEST_NAME" stop >/dev/null 2>&1 || true
  rc-update del "$TEST_NAME" default >/dev/null 2>&1 || true
  rm -f -- "$SERVICE_FILE"
  rm -rf -- "$TEST_DIR"
}
trap cleanup EXIT

# Provide OpenRC runtime state without starting the networking service.
mkdir -p /run/openrc
touch /run/openrc/softlevel

mkdir -p "$TEST_DIR/bin"
cat > "$TEST_DIR/bin/systemctl" <<'EOF'
#!/bin/sh
touch "$TEST_DIR/systemctl-called"
exit 1
EOF
chmod +x "$TEST_DIR/bin/systemctl"
export PATH="$TEST_DIR/bin:$PATH"

# Distinct artifacts also leave distinct observable live-process command lines.
for generation in old new; do
  case "$generation" in old) duration=301 ;; new) duration=302 ;; esac
  cat > "$TEST_DIR/agent-$generation" <<EOF
#!/bin/sh
if [ "\${1:-}" = -V ]; then echo "$generation"; exit 0; fi
pwd > "$TEST_DIR/working-directory"
echo "$generation" > "$TEST_DIR/running-generation"
exec sleep $duration
EOF
done
# Exercise the production HTTP(S) restriction on the isolated loopback.
mkdir "$TEST_DIR/www"
cp "$TEST_DIR/agent-old" "$TEST_DIR/www/agent"
sha256sum "$TEST_DIR/www/agent" | cut -d' ' -f1 > "$TEST_DIR/www/agent.sha256"
httpd -f -p 127.0.0.1:18081 -h "$TEST_DIR/www" &
fixture_pid=$!
curl -q -fsS --retry 4 --retry-connrefused --retry-delay 1 --max-time 2 \
  http://127.0.0.1:18081/agent -o "$TEST_DIR/probe"
cmp "$TEST_DIR/probe" "$TEST_DIR/agent-old"

# Keep bootstrap, service detection and lifecycle operations; use a unique
# test-only name/path and replace network download and optional dependency.
sed '/^# 执行主函数$/,$d' "$INSTALL_SCRIPT" > "$TEST_DIR/install.sh"
cat >> "$TEST_DIR/install.sh" <<'EOF'
resolve_agent_installation() {
  INSTALL_DIR="$TEST_DIR/install"
  AGENT_NAME="$TEST_NAME"
  AGENT_OPENRC_SERVICE_FILE="/etc/init.d/$TEST_NAME"
  AGENT_SYSTEMD_SERVICE_FILE="$TEST_DIR/unused-systemd-service"
}
ensure_download_url_initialized() {
  ensure_alpine_runtime_dependencies || return 1
  DOWNLOAD_URL="http://127.0.0.1:18081/agent"
}
check_and_install_tcpkill() { :; }
main
EOF
chmod +x "$TEST_DIR/install.sh"
cp "$TEST_DIR/install.sh" "$TEST_DIR/manage.sh"
# The production preflight intentionally refuses OpenRC fresh installs. First
# test that actual entry point, then explicitly bypass only that check to retain
# coverage of the real OpenRC service lifecycle in this disposable container.
if PROXY_ENABLED=false "$TEST_DIR/install.sh" -a http://127.0.0.1:9 -s alpine-test > "$TEST_DIR/refusal.log" 2>&1; then
  echo "OpenRC fresh preflight unexpectedly succeeded" >&2; exit 1
fi
grep -Fq 'OpenRC 无法可靠确认' "$TEST_DIR/refusal.log"
test ! -e "$TEST_DIR/install" && test ! -e "$SERVICE_FILE"
sed '/^main$/i fresh_install_preflight() { :; } # test-only lifecycle bypass' "$TEST_DIR/manage.sh" > "$TEST_DIR/lifecycle.sh"
chmod +x "$TEST_DIR/lifecycle.sh"
PROXY_ENABLED=false "$TEST_DIR/lifecycle.sh" -a http://127.0.0.1:9 -s alpine-test

assert_process() {
  expected=$1
  duration=$2
  rc-service "$TEST_NAME" status
  pid=$(cat "$PID_FILE")
  case "$pid" in ''|*[!0-9]*) echo "Invalid test pid" >&2; exit 1 ;; esac
  test "$("$TEST_DIR/install/$TEST_NAME" -V)" = "$expected"
  test "$(cat "$TEST_DIR/running-generation")" = "$expected"
  test "$(tr '\000' ' ' < "/proc/$pid/cmdline")" = "sleep $duration "
}
assert_process old 301
old_pid=$pid
test -L "$RUNLEVEL_FILE"
test "$(cat "$TEST_DIR/working-directory")" = "$TEST_DIR/install"
test -s "$TEST_DIR/install/config.json"
rc-service "$TEST_NAME" restart
assert_process old 301
old_pid=$pid

# Update must install different bytes, retain config and run the new process.
cp "$TEST_DIR/install/config.json" "$TEST_DIR/config-before-update.json"
cp "$TEST_DIR/agent-new" "$TEST_DIR/www/agent"
sha256sum "$TEST_DIR/www/agent" | cut -d' ' -f1 > "$TEST_DIR/www/agent.sha256"
cp "$TEST_DIR/manage.sh" "$TEST_DIR/update.sh"
printf '2\n' | PROXY_ENABLED=false "$TEST_DIR/update.sh"
cmp "$TEST_DIR/config-before-update.json" "$TEST_DIR/install/config.json"
cmp "$TEST_DIR/agent-new" "$TEST_DIR/install/$TEST_NAME"
if cmp -s "$TEST_DIR/agent-old" "$TEST_DIR/install/$TEST_NAME"; then
  echo "Update did not change artifact" >&2; exit 1
fi
assert_process new 302
test "$old_pid" != "$pid"
printf 'Verified live updated process: pid=%s generation=new command="sleep 302"\n' "$pid"
# The updater retains a private recovery copy in its root-owned staging directory.
set -- "$TEST_DIR/install/.$TEST_NAME.update."*
[ "$#" = 1 ] && [ -d "$1" ]
test "$(stat -c '%u:%a' "$1")" = '0:700'
cmp "$TEST_DIR/agent-old" "$1/.$TEST_NAME.recovery.binary"

# Automatic OpenRC uninstall must reject while the new process is running.
# Interceptors are proved live first and cover all rc-service/rc-update calls,
# not merely mutations; they delegate in non-probe cases to preserve semantics.
real_rc_service=$(command -v rc-service)
real_rc_update=$(command -v rc-update)
for command in rc-service rc-update; do
  case "$command" in rc-service) real=$real_rc_service ;; rc-update) real=$real_rc_update ;; esac
  cat > "$TEST_DIR/bin/$command" <<EOF
#!/bin/sh
printf '%s\n' '$command' >> "\$TEST_DIR/service-calls"
[ "\${1:-}" != __interceptor_probe__ ] || exit 99
exec '$real' "\$@"
EOF
  chmod +x "$TEST_DIR/bin/$command"
done
# Clear shell command caches after introducing the interceptors.
hash -r
rc-service __interceptor_probe__ >/dev/null 2>&1 || :
rc-update __interceptor_probe__ >/dev/null 2>&1 || :
grep -Fxq rc-service "$TEST_DIR/service-calls"
grep -Fxq rc-update "$TEST_DIR/service-calls"
: > "$TEST_DIR/service-calls"
cp -a "$TEST_DIR/install" "$TEST_DIR/install-before-uninstall"
cp "$SERVICE_FILE" "$TEST_DIR/service-before-uninstall"
runlevel_target=$(readlink "$RUNLEVEL_FILE")
running_pid=$pid
if printf '3\ny\n' | "$TEST_DIR/manage.sh" > "$TEST_DIR/uninstall-refusal.log" 2>&1; then
  echo "OpenRC uninstall unexpectedly succeeded" >&2; exit 1
fi
grep -Fq '无法可靠确认 OpenRC 服务及进程；拒绝自动卸载' "$TEST_DIR/uninstall-refusal.log" || {
  cat "$TEST_DIR/uninstall-refusal.log" >&2; exit 1
}
[ ! -s "$TEST_DIR/service-calls" ] || { echo "Uninstall called OpenRC" >&2; exit 1; }
rm -f "$TEST_DIR/bin/rc-service" "$TEST_DIR/bin/rc-update"
hash -r
cmp "$SERVICE_FILE" "$TEST_DIR/service-before-uninstall"
test -L "$RUNLEVEL_FILE" && test "$(readlink "$RUNLEVEL_FILE")" = "$runlevel_target"
diff -r "$TEST_DIR/install-before-uninstall" "$TEST_DIR/install"
assert_process new 302
test "$pid" = "$running_pid"
echo 'Verified OpenRC uninstall refusal left running service and resources unchanged'

rc-service "$TEST_NAME" stop
cp "$TEST_DIR/manage.sh" "$TEST_DIR/update.sh"
cp "$TEST_DIR/install/$TEST_NAME" "$TEST_DIR/binary-before-stopped-update"
if printf '2\n' | PROXY_ENABLED=false "$TEST_DIR/update.sh" > "$TEST_DIR/stopped-update.log" 2>&1; then
  echo "Stopped service update unexpectedly succeeded" >&2; exit 1
fi
if ! grep -Fq '服务未运行或状态无法确认' "$TEST_DIR/stopped-update.log"; then
  cat "$TEST_DIR/stopped-update.log" >&2
  echo "Stopped update failed for an unexpected reason" >&2; exit 1
fi
if rc-service "$TEST_NAME" status >/dev/null 2>&1; then
  echo "Stopped service was unexpectedly started" >&2; exit 1
fi
cmp "$TEST_DIR/binary-before-stopped-update" "$TEST_DIR/install/$TEST_NAME"
cmp "$TEST_DIR/config-before-update.json" "$TEST_DIR/install/config.json"
# This is fixture teardown, not installer uninstall support: operate only on
# the unique service and directory created by this test in the container.
rc-update del "$TEST_NAME" default
rm -f -- "$SERVICE_FILE"
rm -rf -- "$TEST_DIR/install"
test ! -e "$SERVICE_FILE" && test ! -L "$SERVICE_FILE"
test ! -e "$RUNLEVEL_FILE" && test ! -L "$RUNLEVEL_FILE"
test ! -e "$TEST_DIR/install"
test ! -e "$TEST_DIR/systemctl-called"
echo "Alpine OpenRC lifecycle and refusal tests passed (fixture teardown only)"
