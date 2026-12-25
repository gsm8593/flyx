#!/bin/bash
# Run only inside a disposable root container; never on a host with services.
set -euo pipefail

[[ ${FLYX_DISPOSABLE_INSTALLER_TEST:-} == yes && $$ == 1 && $(id -u) == 0 && -f /.dockerenv ]] || {
  echo 'Installer regressions require explicit FLYX_DISPOSABLE_INSTALLER_TEST=yes and PID 1 as root in a disposable Docker container' >&2; exit 1;
}
# A marker and PID 1 alone are not proof of disposability. Require an
# ephemeral overlay root and no bind mounts/volumes on test-managed paths.
# Docker's own /etc/hosts, hostname and resolv.conf mounts are not modified.
if ! awk '$5 == "/" { for (i=1; i<=NF; i++) if ($i == "-" && $(i+1) == "overlay") ok=1 } END { exit !ok }' /proc/self/mountinfo || \
   awk '$5 == "/etc" || $5 ~ /^\/etc\/(init.d|conf.d|runlevels|network)(\/|$)/ || $5 ~ /^\/(run|tmp|root)(\/|$)/ { found=1 } END { exit !found }' /proc/self/mountinfo; then
  echo 'Refusing non-overlay root or mounts over test-managed paths' >&2; exit 1
fi
[[ $PWD == /workspace ]] && awk '$5 == "/workspace" && ("," $6 ",") ~ /,ro,/ { ok=1 } END { exit !ok }' /proc/self/mountinfo || {
  echo 'Requires a read-only /workspace mount and working directory /workspace' >&2; exit 1
}
for command in bash curl python3 getfacl setfacl setpriv; do
  command -v "$command" >/dev/null || { echo "Missing dependency: $command" >&2; exit 1; }
done
# BusyBox also exposes a setpriv applet, but cannot drop UID/GID. Verify the
# actual executable and privilege change, not merely that its name exists.
setpriv --reuid=65534 --regid=65534 --clear-groups python3 -c 'import os, sys; sys.exit(0 if (os.getuid(), os.getgid(), os.getgroups()) == (65534, 65534, []) else 1)' || {
  echo 'setpriv cannot drop UID, GID and supplementary groups' >&2; exit 1;
}
python3 -c 'import os, sys; names = set(os.listdir("/sys/class/net")); sys.exit(0 if names == {"lo"} else "Expected loopback-only networking: " + repr(names))'
# A private root-owned ancestor keeps fixture paths trusted by the installer.
export TMPDIR=/root/flyx-installer-ci-tmp
umask 077
mkdir "$TMPDIR"
[[ $(stat -c '%u:%g:%a' "$TMPDIR") == 0:0:700 ]] || { echo 'Untrusted TMPDIR' >&2; exit 1; }
export PYTHONDONTWRITEBYTECODE=1
bash test-install-scripts-proxy.sh
python3 tests/run-installer-suite-ci.py test_installer_suite_runner.py
python3 tests/run-installer-suite-ci.py test_installer_reinstall.py
python3 tests/run-installer-suite-ci.py test_installer_update_runner.py
python3 tests/run-installer-update-ci.py
python3 tests/run-installer-suite-ci.py test_installer_fresh_runner.py
python3 tests/run-installer-fresh-ci.py
