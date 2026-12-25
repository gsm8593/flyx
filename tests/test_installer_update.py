#!/usr/bin/env python3
"""Offline fixture tests for the standalone installer's update path."""
import hashlib
import http.server
import os
import shutil
from pathlib import Path
import subprocess
import tempfile
import threading
import unittest

ROOT = Path(__file__).resolve().parents[1]
SCRIPT = ROOT / 'install.sh'
OLD = b'#!/bin/sh\necho old\n'
NEW = b'#!/bin/sh\necho new\n'


class Fixture(http.server.BaseHTTPRequestHandler):
    routes = {}
    seen = []

    def do_GET(self):
        self.seen.append(self.path)
        code, data, length = self.routes.get(self.path, (404, b'not found', None))
        self.send_response(code)
        if length != -1:
            self.send_header('Content-Length', str(len(data) if length is None else length))
        self.end_headers()
        try:
            self.wfile.write(data)
        except (BrokenPipeError, ConnectionResetError):
            pass

    def log_message(self, format, *args):
        pass


class InstallerUpdateTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        if os.geteuid() != 0:
            raise unittest.SkipTest('installer update fixtures require root in a disposable environment')
        if not shutil.which('getfacl'):
            raise unittest.SkipTest('installer update fixtures require getfacl')
        cls.server = http.server.ThreadingHTTPServer(('127.0.0.1', 0), Fixture)
        cls.thread = threading.Thread(target=cls.server.serve_forever, daemon=True)
        cls.thread.start()

    @classmethod
    def tearDownClass(cls):
        cls.server.shutdown()
        cls.server.server_close()
        cls.thread.join()

    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        self.binary = self.root / 'flyx-agent'
        self.binary.write_bytes(OLD)
        self.binary.chmod(0o755)
        (self.root / 'flyx-agent.bak').write_bytes(b'previous backup')
        self.log = self.root / 'service-log'
        (self.root / 'init.d').mkdir()
        self.unit = self.root / 'flyx-agent.service'
        self.unit.write_text(f'''[Unit]
Description=FLYX Agent Proxy Service
After=network.target

[Service]
WorkingDirectory={self.root}
ExecStart={self.binary}
Environment=GODEBUG=disablethp=1
Restart=on-failure
StandardOutput=null
StandardError=null

[Install]
WantedBy=multi-user.target
''')
        self.url = f'http://127.0.0.1:{self.server.server_port}/gost-amd64'
        Fixture.routes = {}
        Fixture.seen = []

    def run_update(self, fault='', manager='systemd', path=None):
        if manager == 'openrc' and not (self.root / 'init.d' / 'flyx-agent').exists():
            (self.root / 'init.d' / 'flyx-agent').write_text(f'''#!/sbin/openrc-run

name="flyx-agent"
description="FLYX Agent Proxy Service"
command="{self.binary}"
directory="{self.root}"
command_background="yes"
pidfile="/run/${{RC_SVCNAME}}.pid"
output_log="/dev/null"
error_log="/dev/null"

depend() {{
  need net
}}
''')
        source = SCRIPT.read_text().split('# 执行主函数\n')[0]
        source += '''
INSTALL_DIR="$TEST_DIR"
AGENT_NAME=flyx-agent
DOWNLOAD_URL="$TEST_URL"
PROXY_ENABLED=false
SERVICE_MANAGER="$TEST_MANAGER"
AGENT_SYSTEMD_SERVICE_FILE="$TEST_DIR/flyx-agent.service"
AGENT_OPENRC_SERVICE_FILE="$TEST_DIR/init.d/flyx-agent"
confirm_legacy_agent() { :; }
# Fail visibly if the update path tries to install the optional dependency.
check_and_install_tcpkill() { echo tcpkill >> "$TEST_DIR/package-log"; return 1; }
is_alpine_runtime() { [[ "$TEST_FAULT" == alpine-* ]]; }
alpine_ca_bundle_available() { [[ "$TEST_FAULT" != alpine-missing-ca ]]; }
# Defensive interceptors: no real package manager may run in this fixture.
apt() { echo apt >> "$TEST_DIR/package-log"; return 1; }
apk() { echo apk >> "$TEST_DIR/package-log"; return 1; }
dnf() { echo dnf >> "$TEST_DIR/package-log"; return 1; }
yum() { echo yum >> "$TEST_DIR/package-log"; return 1; }
pacman() { echo pacman >> "$TEST_DIR/package-log"; return 1; }
zypper() { echo zypper >> "$TEST_DIR/package-log"; return 1; }
emerge() { echo emerge >> "$TEST_DIR/package-log"; return 1; }
xbps-install() { echo xbps-install >> "$TEST_DIR/package-log"; return 1; }
brew() { echo brew >> "$TEST_DIR/package-log"; return 1; }
service_action() {
  local action="$1" count=0
  echo "$action" >> "$TEST_DIR/service-log"
  if [[ "$action" == start ]]; then
    "$TEST_DIR/flyx-agent" -V >> "$TEST_DIR/started-versions"
    [[ ! -f "$TEST_DIR/start-count" ]] || read -r count < "$TEST_DIR/start-count"
    count=$((count + 1)); echo "$count" > "$TEST_DIR/start-count"
    [[ "$TEST_FAULT" != start-all && "$TEST_FAULT" != replace-restart && !( "$TEST_FAULT" == start-first && "$count" == 1 ) && !( "$TEST_FAULT" == restore && "$count" == 1 ) ]]
  else
    [[ "$TEST_FAULT" != stop && "$TEST_FAULT" != stop-restart ]]
  fi
}
systemctl() {
  if [[ "$1" == show ]]; then
    [[ "$TEST_FAULT" != discovery ]] || return 1
    case "$3" in
      --property=LoadState)
        if [[ "$TEST_FAULT" == discovery-late ]]; then
          [[ ! -e "$TEST_DIR/.discovery-count" ]] || return 1
          : > "$TEST_DIR/.discovery-count"
        fi
        echo loaded ;;
      --property=FragmentPath) echo "$TEST_DIR/flyx-agent.service" ;;
      --property=DropInPaths) [[ "$TEST_FAULT" != dropin ]] || echo /tmp/override.conf ;;
      --property=Names) echo flyx-agent.service ;;
      --property=NeedDaemonReload) [[ "$TEST_FAULT" != needs-reload ]] && echo no || echo yes ;;
      *) return 1 ;;
    esac
  elif [[ "$1" == is-active ]]; then
    [[ "$*" == 'is-active --quiet flyx-agent' ]] || return 2
    service_status
  else service_action "$1"; fi
}
service_status() {
  local count=0
  [[ ! -f "$TEST_DIR/.state-count" ]] || read -r count < "$TEST_DIR/.state-count"
  count=$((count + 1)); echo "$count" > "$TEST_DIR/.state-count"
  case "$TEST_FAULT" in
    inactive) return 3 ;;
    unknown) return 1 ;;
    inactive-late) [[ "$count" -lt 2 ]] || return 3 ;;
    unknown-late) [[ "$count" -lt 2 ]] || return 1 ;;
    *) return 0 ;;
  esac
}
rc-service() {
  if [[ "$1" == --resolve ]]; then [[ "$TEST_FAULT" != discovery ]] || return 1; echo "$TEST_DIR/init.d/flyx-agent"
  elif [[ "$*" == 'flyx-agent status' ]]; then service_status
  elif [[ "$2" == status ]]; then return 2
  else service_action "$2"; fi
}
mv() {
  case "$TEST_FAULT:$*" in
    replace:*.update.*|replace-restart:*.update.*|restore:*.recovery.*) return 1 ;;
  esac
  command mv "$@"
}
cp() { [[ "$TEST_FAULT" != backup ]] || return 1; command cp "$@"; }
chown() { [[ "$TEST_FAULT" != chown ]] || return 1; command chown "$@"; }
chmod() { if [[ "$TEST_FAULT" == chmod-metadata && "$1" != 755 ]]; then return 1; fi; command chmod "$@"; }
stat() { [[ "$TEST_FAULT" != stat ]] || return 1; command stat "$@"; }
# Emulate an environment without timeout while retaining all other commands.
command() {
  if [[ "$TEST_FAULT" == no-timeout && "$*" == '-v timeout' ]] ||
     [[ "$TEST_FAULT" == alpine-missing-curl && "$*" == '-v curl' ]]; then return 1; fi
  builtin command "$@"
}
# Simulate an ambiguous stop and failed subsequent restart.
if [[ "$TEST_FAULT" == stop-restart ]]; then
  service_action() { echo "$1" >> "$TEST_DIR/service-log"; return 1; }
fi
update_agent
'''
        env = dict(os.environ, TEST_DIR=str(self.root), TEST_URL=self.url,
                   TEST_FAULT=fault, TEST_MANAGER=manager)
        if path is not None:
            env['PATH'] = str(path)
        (self.root / '.state-count').unlink(missing_ok=True)
        result = subprocess.run(['/bin/bash'], input=source, text=True, env=env, capture_output=True, timeout=15)
        (self.root / '.state-count').unlink(missing_ok=True)
        return result

    def routes(self, artifact=NEW, checksum=None, binary_code=200, checksum_code=200, binary_length=None):
        if checksum is None:
            checksum = (hashlib.sha256(artifact).hexdigest() + '  gost-amd64\n').encode()
        Fixture.routes = {'/gost-amd64': (binary_code, artifact, binary_length),
                          '/gost-amd64.sha256': (checksum_code, checksum, None)}

    def assert_rejected(self, result):
        self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertEqual(self.binary.read_bytes(), OLD)
        self.assertEqual((self.root / 'flyx-agent.bak').read_bytes(), b'previous backup')
        self.assertFalse(self.log.exists(), 'service must not be touched before verification')
        self.assertEqual(sorted(p.name for p in self.root.iterdir()), ['flyx-agent', 'flyx-agent.bak', 'flyx-agent.service', 'init.d'])

    def test_update_does_not_install_tcpkill_on_success_or_failure(self):
        self.routes()
        result = self.run_update(fault='discovery')
        self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertEqual(self.binary.read_bytes(), OLD)
        self.assertFalse(self.log.exists())
        self.assertFalse((self.root / 'package-log').exists())
        self.assertEqual(Fixture.seen, [])
        result = self.run_update()
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertEqual(self.binary.read_bytes(), NEW)
        self.assertEqual(self.log.read_text().splitlines(), ['stop', 'start'])
        self.assertFalse((self.root / 'package-log').exists())

    def test_alpine_missing_dependencies_fail_without_installing(self):
        self.routes()
        for fault, dependency in (('alpine-missing-curl', 'curl'),
                                  ('alpine-missing-ca', 'ca-certificates')):
            with self.subTest(fault=fault):
                result = self.run_update(fault=fault)
                self.assert_rejected(result)
                self.assertIn(dependency, result.stderr)
                self.assertFalse((self.root / 'package-log').exists())
                self.assertEqual(Fixture.seen, [])
        result = self.run_update(fault='alpine-ready')
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertEqual(self.binary.read_bytes(), NEW)
        self.assertFalse((self.root / 'package-log').exists())

    def test_install_still_initializes_dependencies_and_tcpkill(self):
        source = SCRIPT.read_text().split('# 执行主函数\n')[0] + '''
INSTALL_DIR="$TEST_DIR/fresh-install"
DOWNLOAD_URL=http://fixture/gost-amd64
SERVER_ADDR=panel.example:443
SECRET=fixture-secret
PROXY_ENABLED=false
is_alpine_runtime() { :; }
alpine_ca_bundle_available() { return 1; }
command() {
  if [[ "$*" == '-v curl' ]]; then return 1; fi
  builtin command "$@"
}
apk() { echo "$*" >> "$TEST_DIR/package-log"; }
check_and_install_tcpkill() { echo tcpkill >> "$TEST_DIR/package-log"; }
get_config_params() { :; }
fresh_install_preflight() { :; }  # Preflight has separate full-entry fixtures.
ensure_service_manager() { echo service-preflight >> "$TEST_DIR/package-log"; return 1; }
install_agent
'''
        result = subprocess.run(['/bin/bash'], input=source, text=True,
                                env=dict(os.environ, TEST_DIR=str(self.root)),
                                capture_output=True, timeout=15)
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual((self.root / 'package-log').read_text().splitlines(),
                         ['add --no-cache curl ca-certificates', 'tcpkill', 'service-preflight'])
        self.assertEqual(self.binary.read_bytes(), OLD)
        self.assertFalse(self.log.exists())

    def test_missing_getfacl_fails_before_mutation_or_download(self):
        self.routes()
        # An empty PATH models a minimal system with no getfacl, rather than
        # stubbing the installer's command lookup. Bash is invoked absolutely.
        with tempfile.TemporaryDirectory() as path:
            result = self.run_update(path=path)
        self.assert_rejected(result)
        self.assertIn('getfacl', result.stderr)
        self.assertIn('apk add --no-cache acl', result.stderr)
        self.assertEqual(Fixture.seen, [])

    def test_unsupported_service_and_discovery_fail_closed(self):
        self.routes()
        for fault in ('discovery', 'dropin', 'needs-reload'):
            with self.subTest(fault=fault):
                self.assert_rejected(self.run_update(fault=fault))
        self.unit.write_text(self.unit.read_text().replace(str(self.binary), '/tmp/other'))
        self.assert_rejected(self.run_update())

    def test_inactive_or_unknown_state_never_stops_or_starts(self):
        self.routes()
        for manager in ('systemd', 'openrc'):
            for fault in ('inactive', 'unknown', 'inactive-late', 'unknown-late'):
                with self.subTest(manager=manager, fault=fault):
                    result = self.run_update(fault=fault, manager=manager)
                    self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
                    self.assertEqual(self.binary.read_bytes(), OLD)
                    self.assertEqual((self.root / 'flyx-agent.bak').read_bytes(), b'previous backup')
                    self.assertFalse(self.log.exists())
                    self.assertFalse(list(self.root.glob('.flyx-agent.*')))

    def test_late_discovery_failure_prevents_stop(self):
        self.routes()
        result = self.run_update(fault='discovery-late')
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(self.binary.read_bytes(), OLD)
        self.assertFalse(self.log.exists())
        self.assertFalse(list(self.root.glob('.flyx-agent.*')))

    def test_absent_service_fails_closed(self):
        self.routes()
        self.unit.unlink()
        result = self.run_update()
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(self.binary.read_bytes(), OLD)
        self.assertFalse(self.log.exists())

    def test_mode_and_owner_preserved(self):
        self.binary.chmod(0o750)
        before = self.binary.stat()
        self.routes()
        result = self.run_update()
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        after = self.binary.stat()
        self.assertEqual((after.st_uid, after.st_gid, after.st_mode & 0o7777),
                         (before.st_uid, before.st_gid, before.st_mode & 0o7777))

    def test_metadata_faults_fail_before_stop(self):
        self.binary.chmod(0o750)
        self.routes()
        for fault in ('stat', 'chown', 'chmod-metadata'):
            with self.subTest(fault=fault):
                self.assert_rejected(self.run_update(fault=fault))
                self.assertEqual(self.binary.stat().st_mode & 0o7777, 0o750)

    def test_hardlinked_binary_is_rejected(self):
        other = self.root / 'other-link'
        os.link(self.binary, other)
        self.routes()
        result = self.run_update()
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(self.binary.read_bytes(), OLD)
        self.assertEqual(other.read_bytes(), OLD)
        self.assertFalse(self.log.exists())
        self.assertFalse(list(self.root.glob('.flyx-agent.*')))

    def test_openrc_discovery_fails_closed(self):
        self.routes()
        result = self.run_update(fault='discovery', manager='openrc')
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(self.binary.read_bytes(), OLD)
        self.assertFalse(self.log.exists())

    def test_openrc_conf_override_is_rejected(self):
        self.routes()
        confdir = self.root / 'conf.d'
        confdir.mkdir()
        (confdir / 'flyx-agent').write_text('command=/tmp/other\n')
        result = self.run_update(manager='openrc')
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(self.binary.read_bytes(), OLD)
        self.assertFalse(self.log.exists())

    def test_valid_release_openrc(self):
        self.routes()
        result = self.run_update(manager='openrc')
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertEqual(self.binary.read_bytes(), NEW)
        self.assertEqual(self.log.read_text().splitlines(), ['stop', 'start'])
        self.assertEqual((self.root / 'started-versions').read_text().splitlines(), ['new'])

    def test_valid_release(self):
        self.routes()
        old_inode = self.binary.stat().st_ino
        result = self.run_update()
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertEqual(self.binary.read_bytes(), NEW)
        self.assertTrue(os.access(self.binary, os.X_OK))
        self.assertEqual(self.log.read_text().splitlines(), ['stop', 'start'])
        self.assertIn('/gost-amd64.sha256', Fixture.seen)
        backups = list(self.root.glob('.flyx-agent.update.*/.flyx-agent.recovery.*'))
        self.assertEqual(len(backups), 1)
        self.assertEqual(backups[0].read_bytes(), OLD)
        self.assertNotEqual(backups[0].stat().st_ino, old_inode)
        self.assertIn(str(backups[0]), result.stdout)

    def test_candidate_is_not_executed_as_root_before_replacement(self):
        artifact = b'#!/bin/sh\n[ "$1" != -V ] || exit 88\necho new\n'
        self.routes(artifact=artifact)
        result = self.run_update()
        # The fake service invokes -V only after replacement; it ignores that
        # probe's exit status, demonstrating that the pre-stop probe is gone.
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertEqual(self.binary.read_bytes(), artifact)
        self.assertEqual(self.log.read_text().splitlines(), ['stop', 'start'])

    def test_shared_new_file_is_untouched(self):
        shared = self.root / 'flyx-agent.new'
        shared.write_bytes(b'unrelated')
        self.routes()
        result = self.run_update()
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertEqual(shared.read_bytes(), b'unrelated')

    def test_backup_failure_prevents_stop(self):
        self.routes()
        self.assert_rejected(self.run_update(fault='backup'))

    def test_invalid_current_binary_is_rejected_before_stop(self):
        self.binary.unlink()
        self.binary.symlink_to(self.root / 'flyx-agent.bak')
        self.routes()
        result = self.run_update()
        self.assertNotEqual(result.returncode, 0)
        self.assertTrue(self.binary.is_symlink())
        self.assertFalse(self.log.exists())

    def test_fifo_current_binary_is_rejected_before_stop(self):
        self.binary.unlink()
        os.mkfifo(self.binary)
        self.routes()
        result = self.run_update()
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(self.log.exists())

    def test_stop_failure_attempts_restart_for_both_managers(self):
        for manager in ('systemd', 'openrc'):
            with self.subTest(manager=manager):
                self.log.unlink(missing_ok=True)
                self.routes()
                result = self.run_update(fault='stop', manager=manager)
                self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
                self.assertEqual(self.binary.read_bytes(), OLD)
                self.assertEqual(self.log.read_text().splitlines(), ['stop', 'start'])

    def test_stop_and_restart_failure_is_reported(self):
        self.routes()
        result = self.run_update(fault='stop-restart')
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(self.binary.read_bytes(), OLD)
        self.assertEqual(self.log.read_text().splitlines(), ['stop', 'start'])
        self.assertIn('恢复启动失败', result.stderr)

    def test_replacement_failure_restarts_old_binary(self):
        self.routes()
        result = self.run_update(fault='replace')
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(self.binary.read_bytes(), OLD)
        self.assertEqual(self.log.read_text().splitlines(), ['stop', 'start'])
        self.assertEqual((self.root / 'started-versions').read_text().splitlines(), ['old'])

    def test_replacement_and_restart_failure_is_reported(self):
        self.routes()
        result = self.run_update(fault='replace-restart')
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(self.binary.read_bytes(), OLD)
        self.assertEqual(self.log.read_text().splitlines(), ['stop', 'start'])
        self.assertIn('恢复启动失败', result.stderr)

    def test_start_failure_restores_then_restarts_old_binary(self):
        self.routes()
        self.binary.chmod(0o750)
        result = self.run_update(fault='start-first')
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(self.binary.read_bytes(), OLD)
        self.assertEqual(self.binary.stat().st_mode & 0o7777, 0o750)
        self.assertEqual(self.log.read_text().splitlines(), ['stop', 'start', 'start'])
        self.assertEqual((self.root / 'started-versions').read_text().splitlines(), ['new', 'old'])
        self.assertIn('已恢复旧版本', result.stderr)

    def test_real_unprivileged_attacker_cannot_modify_stage_or_recovery(self):
        if os.geteuid() != 0 or not shutil.which('setpriv'):
            self.skipTest('requires root and setpriv')
        self.routes()
        # Inherit an open descriptor to the fixture root so the attacker reaches
        # it even when an outer scratch ancestor is root-only. Positive control
        # proves the descriptor works after dropping to a real unprivileged UID.
        self.root.chmod(0o755)
        (self.root / 'attacker-control').mkdir(mode=0o777)
        (self.root / 'attacker-control').chmod(0o777)
        source = SCRIPT.read_text().split('# 执行主函数\n')[0]
        source += '''
INSTALL_DIR="$TEST_DIR"
AGENT_NAME=flyx-agent
DOWNLOAD_URL="$TEST_URL"
PROXY_ENABLED=false
SERVICE_MANAGER=systemd
confirm_legacy_agent() { :; }
check_and_install_tcpkill() { :; }
update_service_supported() { :; }
agent_service_is_active() { :; }
stop_agent_service_for_update() {
  local stage=("$TEST_DIR"/.flyx-agent.update.*)
  local name
  setpriv --reuid=65534 --regid=65534 --clear-groups sh -c 'printf ok > "/proc/self/fd/$1/attacker-control/probe"' _ "$ROOT_FD" || return 1
  for name in .flyx-agent.update.binary .flyx-agent.recovery.binary; do
    if setpriv --reuid=65534 --regid=65534 --clear-groups sh -c 'printf attack > "/proc/self/fd/$1/$2/$3"' _ "$ROOT_FD" "${stage[0]##*/}" "$name"; then
      echo "attacker wrote $name" >&2; return 1
    fi
  done
  echo denied > "$TEST_DIR/attack-result"
}
start_agent_service() { :; }
update_agent
'''
        fd = os.open(self.root, os.O_RDONLY | os.O_DIRECTORY)
        try:
            env = dict(os.environ, TEST_DIR=str(self.root), TEST_URL=self.url, ROOT_FD=str(fd))
            result = subprocess.run(['bash'], input=source, text=True, env=env, capture_output=True, timeout=15, pass_fds=(fd,))
        finally:
            os.close(fd)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertEqual((self.root / 'attacker-control/probe').read_text(), 'ok')
        self.assertEqual((self.root / 'attack-result').read_text().strip(), 'denied')
        self.assertEqual(self.binary.read_bytes(), NEW)
        backups = list(self.root.glob('.flyx-agent.update.*/.flyx-agent.recovery.*'))
        self.assertEqual(len(backups), 1)
        self.assertEqual(backups[0].read_bytes(), OLD)
        self.assertEqual(backups[0].parent.stat().st_mode & 0o777, 0o700)

    def test_untrusted_owner_mode_and_acls_rejected(self):
        if os.geteuid() != 0 or not shutil.which('setfacl'):
            self.skipTest('requires root and setfacl')
        self.routes()
        for case in ('owner', 'group-writable', 'other-writable', 'named-acl', 'default-acl', 'ancestor-acl'):
            with self.subTest(case=case):
                try:
                    if case == 'owner': os.chown(self.binary, 65534, 65534)
                    elif case == 'group-writable': self.root.chmod(0o770)
                    elif case == 'other-writable': self.binary.chmod(0o757)
                    elif case == 'named-acl': subprocess.run(['setfacl', '-m', 'u:65534:rwx', str(self.binary)], check=True)
                    elif case == 'default-acl': subprocess.run(['setfacl', '-m', 'd:u:65534:rwx', str(self.root)], check=True)
                    else: subprocess.run(['setfacl', '-m', 'u:65534:rwx', str(self.root)], check=True)
                    self.assert_rejected(self.run_update())
                finally:
                    os.chown(self.binary, 0, 0)
                    subprocess.run(['setfacl', '-b', '-k', str(self.root)], check=True)
                    subprocess.run(['setfacl', '-b', str(self.binary)], check=True)
                    self.root.chmod(0o700)
                    self.binary.chmod(0o755)

    def test_restore_failure_reports_recovery_file(self):
        self.routes()
        result = self.run_update(fault='restore')
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(self.binary.read_bytes(), NEW)
        backups = list(self.root.glob('.flyx-agent.update.*/.flyx-agent.recovery.*'))
        self.assertEqual(len(backups), 1)
        self.assertEqual(backups[0].read_bytes(), OLD)
        self.assertIn(str(backups[0]), result.stderr)
        self.assertEqual(self.log.read_text().splitlines(), ['stop', 'start'])

    def test_rollback_restart_failure_is_reported(self):
        self.routes()
        result = self.run_update(fault='start-all')
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(self.binary.read_bytes(), OLD)
        self.assertEqual(self.log.read_text().splitlines(), ['stop', 'start', 'start'])
        self.assertIn('恢复启动失败', result.stderr)

    def test_rejects_missing_invalid_and_mismatched_hash(self):
        for checksum, status in [(b'not found', 404), (b'bad hash\n', 200),
                                 (b'0' * 64 + b'  gost-amd64\n', 200),
                                 (hashlib.sha256(NEW).hexdigest().encode() + b'  other\n', 200),
                                 (hashlib.sha256(NEW).hexdigest().encode() + b'  gost-amd64\nextra\n', 200),
                                 (b'a' * 5000, 200),
                                 (hashlib.sha256(NEW).hexdigest().encode() + b'\0\n', 200)]:
            with self.subTest(checksum=checksum[:80], status=status):
                self.binary.write_bytes(OLD)
                self.log.unlink(missing_ok=True)
                self.routes(checksum=checksum, checksum_code=status)
                self.assert_rejected(self.run_update())

    def test_rejects_unknown_length_oversized_checksum(self):
        self.routes()
        Fixture.routes['/gost-amd64.sha256'] = (200, b'a' * 8192, -1)
        self.assert_rejected(self.run_update())

    def test_rejects_http_error_empty_or_oversized_artifact(self):
        for data, code, size in [(b'error page', 404, None), (b'', 200, None),
                                 (NEW, 200, 134217729)]:
            with self.subTest(code=code, size=size):
                self.binary.write_bytes(OLD)
                self.log.unlink(missing_ok=True)
                self.routes(artifact=data, binary_code=code, binary_length=size)
                self.assert_rejected(self.run_update())

    def test_accepts_bare_hash_and_uppercase(self):
        self.routes(checksum=hashlib.sha256(NEW).hexdigest().upper().encode() + b'\n')
        result = self.run_update()
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertEqual(self.binary.read_bytes(), NEW)

    def test_query_is_preserved_for_sibling_asset(self):
        self.url += '?token=test'
        self.routes()
        Fixture.routes = {path + '?token=test': value for path, value in Fixture.routes.items()}
        result = self.run_update()
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn('/gost-amd64.sha256?token=test', Fixture.seen)


if __name__ == '__main__':
    unittest.main()
