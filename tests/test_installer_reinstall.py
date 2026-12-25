#!/usr/bin/env python3
"""Offline installer-entry fixtures; never invoke the host service manager."""
import json
import os
import stat
from pathlib import Path
import subprocess
import tempfile
import time
import unittest

SCRIPT = Path(__file__).resolve().parents[1] / 'install.sh'


class InstallerReinstallTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.etc = self.root / 'etc'
        self.etc.mkdir()
        self.log = self.root / 'events'

    def put(self, name, data='sentinel'):
        path = self.etc / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(data)
        return path

    def snapshot(self):
        def describe(p):
            mode = p.lstat().st_mode
            if stat.S_ISLNK(mode): return ('link', os.readlink(p))
            if stat.S_ISDIR(mode): return ('dir', mode)
            if stat.S_ISREG(mode): return ('file', mode, p.read_bytes())
            return ('special', mode)
        return {str(p.relative_to(self.etc)): describe(p) for p in self.etc.rglob('*')}

    def run_entry(self, manager='systemd', state='not-found', menu=False, offline=False, race=None, fault='', noop=False):
        source = SCRIPT.read_text().split('# 执行主函数\n', 1)[0] + r'''
AGENT_ETC_ROOT="$TEST_ETC"
SERVICE_MANAGER="$TEST_MANAGER"
PROXY_ENABLED=false
DOWNLOAD_URL=https://offline.invalid/gost
check_and_install_tcpkill() { echo package >> "$TEST_LOG"; }
ensure_alpine_runtime_dependencies() { echo dependencies >> "$TEST_LOG"; }
delete_self() { echo delete-self >> "$TEST_LOG"; }
systemd-analyze() { echo "$TEST_ETC/systemd/system"; echo "$TEST_ETC/usr/lib/systemd/system"; }
write_agent_config_original=$(declare -f write_agent_config)
eval "${write_agent_config_original/write_agent_config ()/original_write_agent_config ()}"
write_agent_config() { echo config-write >> "$TEST_LOG"; [[ "$TEST_FAULT" != config || "$TEST_NOOP" == yes ]] || return 1; original_write_agent_config "$@"; }
chmod() {
  if [[ "$1" == 600 ]]; then echo config-chmod >> "$TEST_LOG"; [[ "$TEST_FAULT" != chmod || "$TEST_NOOP" == yes ]] || return 1; fi
  command chmod "$@"
}
cat() {
  if [[ "$TEST_FAULT" == gost && "${GOST_CONFIG:-}" == "$TEST_ETC/flyx-agent/gost.json" && $# -eq 0 && ! -e "$TEST_ETC/systemd/system/flyx-agent.service" ]]; then
    echo gost-write >> "$TEST_LOG"; [[ "$TEST_NOOP" == yes ]] || return 1
  fi
  command cat "$@"
}
curl() {
  if [[ " $* " == *" --version "* ]]; then return 0; fi
  echo curl >> "$TEST_LOG"
  [[ "$TEST_OFFLINE" != yes ]] || return 7
  if [[ "$TEST_RACE" == service || "$TEST_RACE" == fifo ]]; then
    mkdir -p "$TEST_ETC/systemd/system"
    if [[ "$TEST_RACE" == fifo ]]; then
      mkfifo "$TEST_ETC/systemd/system/flyx-agent.service"
    else
      printf sentinel > "$TEST_ETC/systemd/system/flyx-agent.service"
    fi
  fi
  while [[ $# -gt 0 ]]; do
    if [[ "$1" == -o ]]; then printf '#!/bin/sh\necho candidate-executed >> "$TEST_LOG"\n' > "$2"; return 0; fi
    shift
  done
  return 1
}
systemctl() {
  if [[ "$1" == show ]]; then
    echo systemd-query >> "$TEST_LOG"
    [[ "$TEST_STATE" != error ]] || return 1
    if [[ "$3" == --property=ActiveState ]]; then
      if [[ "$TEST_RACE" == directory ]]; then
        printf ready > "$TEST_GATE.ready"
        while [[ ! -e "$TEST_GATE.continue" ]]; do sleep 0.01; done
      fi
      case "$TEST_STATE" in
        active) echo active ;;
        active-error) return 1 ;;
        active-unknown) echo unknown ;;
        *) echo inactive ;;
      esac
    else
      case "$3" in
        --property=LoadState) if [[ -e "$AGENT_SYSTEMD_SERVICE_FILE" ]]; then echo loaded; else case "$TEST_STATE" in active*) echo not-found ;; *) printf '%s\n' "$TEST_STATE" ;; esac; fi ;;
        --property=FragmentPath) if [[ -e "$AGENT_SYSTEMD_SERVICE_FILE" ]]; then echo show-fragment >> "$TEST_LOG"; if [[ "$TEST_FAULT" == fragment && "$TEST_NOOP" != yes ]]; then echo /unexpected; else echo "$AGENT_SYSTEMD_SERVICE_FILE"; fi; elif [[ "$TEST_FAULT" == prefragment ]]; then echo /unexpected; fi ;;
        --property=DropInPaths) if [[ -e "$AGENT_SYSTEMD_SERVICE_FILE" ]]; then echo show-dropins >> "$TEST_LOG"; fi; if [[ "$TEST_FAULT" == dropins || ( "$TEST_FAULT" == postdropins && "$TEST_NOOP" != yes && -e "$AGENT_SYSTEMD_SERVICE_FILE" ) ]]; then echo /unexpected.conf; fi ;;
        --property=Names) echo show-names >> "$TEST_LOG"; if [[ "$TEST_FAULT" == names && "$TEST_NOOP" != yes ]]; then echo alias.service; else echo "$AGENT_NAME.service"; fi ;;
        --property=NeedDaemonReload) echo show-reload >> "$TEST_LOG"; if [[ "$TEST_FAULT" == reloadstate && "$TEST_NOOP" != yes ]]; then echo yes; else echo no; fi ;;
      esac
    fi
  elif [[ "$1" == is-active ]]; then echo active
  else echo "systemd-$1" >> "$TEST_LOG"; [[ "$TEST_FAULT" != "$1" || "$TEST_NOOP" == yes ]]; fi
}
rc-service() {
  if [[ "$1" == --list ]]; then
    echo openrc-query >> "$TEST_LOG"
    [[ "$TEST_STATE" != error ]] || return 1
    case "$TEST_STATE" in
      listed) echo flyx-agent ;;
      malformed) echo 'bad list' ;;
      empty) : ;;
      *) echo unrelated-service ;;
    esac
    return 0
  elif [[ "$2" == status ]]; then echo started
  else echo "openrc-$2" >> "$TEST_LOG"; fi
}
rc-update() { echo "openrc-$1" >> "$TEST_LOG"; }
main
'''
        env = dict(os.environ, TEST_ETC=str(self.etc), TEST_LOG=str(self.log),
                   TEST_MANAGER=manager, TEST_STATE=state,
                   TEST_OFFLINE='yes' if offline else 'no', TEST_RACE=race or '',
                   TEST_GATE=str(self.root / 'gate'), TEST_FAULT=fault, TEST_NOOP='yes' if noop else 'no')
        fixture = self.root / 'fixture.sh'
        fixture.write_text(source)
        args = ['/bin/bash', str(fixture)] + ([] if menu else ['-a', 'panel.example:443', '-s', 'secret'])
        if race == 'directory':
            proc = subprocess.Popen(args, stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                                    stderr=subprocess.PIPE, env=env, text=True)
            try:
                deadline = time.monotonic() + 5
                while not (self.root / 'gate.ready').exists():
                    if proc.poll() is not None or time.monotonic() > deadline:
                        self.fail('preflight barrier not reached')
                    time.sleep(.01)
                self.put('flyx-agent/config.json', 'racing owner')
                (self.root / 'gate.continue').touch()
                out, err = proc.communicate(timeout=10)
                return subprocess.CompletedProcess(args, proc.returncode, out, err)
            finally:
                if proc.poll() is None:
                    proc.kill()
                    proc.communicate()
        return subprocess.run(args, input='1\npanel.example:443\nsecret\n' if menu else '',
                              env=env, text=True, capture_output=True, timeout=10)

    def events(self):
        return self.log.read_text().splitlines() if self.log.exists() else []

    def assert_untouched(self, result, before):
        self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertEqual(self.snapshot(), before)
        self.assertFalse(set(self.events()) - {'systemd-query', 'openrc-query'}, self.events())
        self.assertNotIn('delete-self', self.events())

    def test_offline_existing_installation_direct_and_menu(self):
        for manager in ('systemd', 'openrc'):
            for menu in (False, True):
                with self.subTest(manager=manager, menu=menu):
                    self.log.unlink(missing_ok=True)
                    self.put('flyx-agent/flyx-agent', 'old binary')
                    self.put('flyx-agent/config.json', '{"addr":"old","secret":"old"}')
                    before = self.snapshot()
                    result = self.run_entry(manager=manager, menu=menu, offline=True)
                    self.assert_untouched(result, before)
                    self.assertIn('已存在', result.stderr)

    def test_matching_legacy_rejected_unrelated_legacy_untouched(self):
        self.put('flux_agent/config.json', '{"addr":"panel.example:443","secret":"old"}')
        self.put('flux_agent/flux_agent', 'old legacy binary')
        before = self.snapshot()
        self.assert_untouched(self.run_entry(offline=True), before)
        self.put('flux_agent/config.json', '{"addr":"different","secret":"old"}')
        result = self.run_entry()
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertEqual((self.etc / 'flux_agent/flux_agent').read_text(), 'old legacy binary')
        self.assertTrue((self.etc / 'flyx-agent/flyx-agent').is_file())

    def test_existing_service_or_uncertain_lookup_rejected(self):
        for manager, state in [('systemd', 'loaded'), ('systemd', 'error'),
                               ('systemd', ''), ('systemd', 'masked'),
                               ('systemd', 'active'), ('systemd', 'active-error'), ('systemd', 'active-unknown'),
                               ('openrc', 'listed'), ('openrc', 'error'), ('openrc', 'malformed'), ('openrc', 'empty'), ('openrc', 'fresh')]:
            with self.subTest(manager=manager, state=state):
                self.log.unlink(missing_ok=True)
                before = self.snapshot()
                result = self.run_entry(manager=manager, state=state, offline=True)
                self.assert_untouched(result, before)
                if manager == 'systemd':
                    self.assertIn('systemd-query', self.events())
                else:
                    self.assertIn('OpenRC', result.stderr)

    def test_service_files_and_partial_or_symlink_install_rejected(self):
        for path in ('systemd/system/flyx-agent.service', 'init.d/flyx-agent',
                     'flyx-agent/config.json', 'flyx-agent/unknown'):
            with self.subTest(path=path):
                self.log.unlink(missing_ok=True)
                with tempfile.TemporaryDirectory(dir=self.root) as tmp:
                    self.etc = Path(tmp)
                    self.put(path)
                    before = self.snapshot()
                    self.assert_untouched(self.run_entry(offline=True), before)
        self.log.unlink(missing_ok=True)
        with tempfile.TemporaryDirectory(dir=self.root) as tmp:
            self.etc = Path(tmp)
            (self.etc / 'flyx-agent').symlink_to('missing')
            before = self.snapshot()
            self.assert_untouched(self.run_entry(offline=True), before)

    def test_fresh_install_systemd(self):
        for manager in ('systemd',):
            with self.subTest(manager=manager):
                with tempfile.TemporaryDirectory(dir=self.root) as tmp:
                    self.etc = Path(tmp)
                    self.log.unlink(missing_ok=True)
                    result = self.run_entry(manager=manager)
                    self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
                    self.assertEqual(json.loads((self.etc / 'flyx-agent/config.json').read_text()),
                                     {'addr': 'panel.example:443', 'secret': 'secret'})
                    self.assertTrue(os.access(self.etc / 'flyx-agent/flyx-agent', os.X_OK))
                    self.assertIn('curl', self.events())
                    self.assertNotIn('candidate-executed', self.events())
                    self.assertIn(('systemd-start' if manager == 'systemd' else 'openrc-start'), self.events())
                    self.assertIn('delete-self', self.events())

    def test_dropin_paths_rejected_before_download(self):
        for base in ('systemd/system', 'usr/lib/systemd/system'):
            for name in ('service.d', 'flyx-.service.d', 'flyx-agent.service.d'):
                for kind in ('directory', 'dangling-symlink'):
                    with self.subTest(base=base, name=name, kind=kind), tempfile.TemporaryDirectory(dir=self.root) as tmp:
                        self.etc = Path(tmp)
                        self.log.unlink(missing_ok=True)
                        path = self.etc / base / name
                        path.parent.mkdir(parents=True)
                        if kind == 'directory': path.mkdir()
                        else: path.symlink_to('missing')
                        before = self.snapshot()
                        result = self.run_entry()
                        self.assert_untouched(result, before)
                        self.assertIn('drop-in', result.stderr)

    def test_faults_stop_at_exact_stage(self):
        cases = [('config', 'config-write', 'config-chmod'), ('gost', 'gost-write', 'config-chmod'),
                 ('chmod', 'config-chmod', 'systemd-daemon-reload'),
                 ('daemon-reload', 'systemd-daemon-reload', 'systemd-enable'),
                 ('fragment', 'show-fragment', 'systemd-enable'),
                 ('postdropins', 'show-dropins', 'systemd-enable'),
                 ('names', 'show-names', 'systemd-enable'),
                 ('reloadstate', 'show-reload', 'systemd-enable'),
                 ('enable', 'systemd-enable', 'systemd-start'),
                 ('start', 'systemd-start', 'delete-self')]
        for fault, reached, forbidden in cases:
            with self.subTest(fault=fault), tempfile.TemporaryDirectory(dir=self.root) as tmp:
                self.etc = Path(tmp)
                self.log.unlink(missing_ok=True)
                result = self.run_entry(fault=fault)
                self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
                self.assertIn('curl', self.events())
                self.assertIn(reached, self.events())
                self.assertNotIn(forbidden, self.events())
                if reached.startswith(('systemd-', 'show-')):
                    self.assertIn('人工恢复检查', result.stderr)
                self.assertNotIn('delete-self', self.events())
            with self.subTest(fault=fault, noop=True), tempfile.TemporaryDirectory(dir=self.root) as tmp:
                self.etc = Path(tmp)
                self.log.unlink(missing_ok=True)
                result = self.run_entry(fault=fault, noop=True)
                self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
                self.assertIn(reached, self.events())
                self.assertIn('systemd-start', self.events())

    def test_unknown_preflight_fragments_are_rejected(self):
        for fault in ('prefragment', 'dropins'):
            with self.subTest(fault=fault):
                self.log.unlink(missing_ok=True)
                result = self.run_entry(fault=fault)
                self.assert_untouched(result, {})
                self.assertIn('服务片段', result.stderr)

    def test_directory_created_after_preflight_is_never_touched(self):
        result = self.run_entry(race='directory')
        self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn('独占创建安装目录', result.stderr)
        self.assertEqual((self.etc / 'flyx-agent/config.json').read_text(), 'racing owner')
        # Dependency initialization follows preflight but precedes the atomic
        # mkdir; the concurrent creator wins after that preflight snapshot.
        # The stub is non-mutating, and no download or service action may run.
        self.assertEqual(set(self.events()), {'systemd-query', 'dependencies'})
        self.assertEqual(sorted(p.name for p in (self.etc / 'flyx-agent').iterdir()), ['config.json'])

    def test_service_created_after_preflight_is_not_overwritten_or_started(self):
        result = self.run_entry(race='service')
        self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn('独占创建服务文件', result.stderr)
        self.assertEqual((self.etc / 'systemd/system/flyx-agent.service').read_text(), 'sentinel')
        self.assertNotIn('systemd-start', self.events())
        self.assertNotIn('systemd-enable', self.events())
        self.assertNotIn('delete-self', self.events())

    def test_fifo_created_after_preflight_is_not_opened(self):
        import stat
        result = self.run_entry(race='fifo')
        self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn('独占创建服务文件', result.stderr)
        self.assertTrue(stat.S_ISFIFO((self.etc / 'systemd/system/flyx-agent.service').stat().st_mode))
        self.assertNotIn('systemd-start', self.events())

    def create_uninstall_fixture(self):
        self.put('flyx-agent/flyx-agent', 'binary').chmod(0o755)
        self.put('flyx-agent/config.json', '{}').chmod(0o600)
        self.put('flyx-agent/gost.json', '{}').chmod(0o600)
        self.put('systemd/system/flyx-agent.service', f'''[Unit]
Description=FLYX Agent Proxy Service
After=network.target

[Service]
WorkingDirectory={self.etc}/flyx-agent
ExecStart={self.etc}/flyx-agent/flyx-agent
Environment=GODEBUG=disablethp=1
Restart=on-failure
StandardOutput=null
StandardError=null

[Install]
WantedBy=multi-user.target
''')

    def run_uninstall(self, fault='', noop=False, manager='systemd', active=True, confirm='y'):
        source = SCRIPT.read_text().split('# 执行主函数\n', 1)[0] + r'''
AGENT_ETC_ROOT="$TEST_ETC"
SERVICE_MANAGER="$TEST_MANAGER"
PROXY_ENABLED=false
systemd-analyze() { echo "$TEST_ETC/systemd/system"; }
delete_self() { echo delete-self >> "$TEST_LOG"; }
systemctl() {
  if [[ "$1" == show ]]; then
    local prop="${3#--property=}"
    echo "show-$prop" >> "$TEST_LOG"
    if [[ "$TEST_FAULT" == "query-$prop" && "$TEST_NOOP" != yes ]]; then return 1; fi
    case "$prop" in
      LoadState) echo loaded ;;
      FragmentPath) if [[ "$TEST_FAULT" == fragment && "$TEST_NOOP" != yes ]]; then echo /other; else echo "$AGENT_SYSTEMD_SERVICE_FILE"; fi ;;
      DropInPaths) if [[ "$TEST_FAULT" == dropins && "$TEST_NOOP" != yes ]]; then echo /other; fi ;;
      Names) if [[ "$TEST_FAULT" == names && "$TEST_NOOP" != yes ]]; then echo other.service; else echo "$AGENT_NAME.service"; fi ;;
      NeedDaemonReload) if [[ "$TEST_FAULT" == reloadstate && "$TEST_NOOP" != yes ]]; then echo yes; else echo no; fi ;;
      ExecStart)
        local record="{ path=$INSTALL_DIR/$AGENT_NAME ; argv[]=$INSTALL_DIR/$AGENT_NAME ; ignore_errors=no ; start_time=[n/a] ; stop_time=[n/a] ; pid=0 ; code=(null) ; status=0/0 }"
        if [[ "$TEST_NOOP" != yes ]]; then
          case "$TEST_FAULT" in
            exec) echo bad; return ;;
            exec-extra) record+=" { path=/bin/false ; argv[]=/bin/false ; ignore_errors=no ; start_time=[n/a] ; stop_time=[n/a] ; pid=0 ; code=(null) ; status=0/0 }" ;;
            exec-unknown) record="${record% }} ; unknown=yes }" ;;
            exec-args) record="${record/ ; ignore_errors=/ extra ; ignore_errors=}" ;;
            exec-trailing) record+=" garbage" ;;
            exec-truncated) record="${record% }}" ;;
            exec-nul) printf '%s\000\n' "$record"; return ;;
            exec-newline) printf '%s\n\n' "$record"; return ;;
            exec-nonl) printf '%s' "$record"; return ;;
            exec-status0) record="${record/status=0\/0/status=0}" ;;
            exec-status-extra) record="${record/status=0\/0/status=0\/0 extra}" ;;
          esac
        fi
        printf '%s\n' "$record" ;;
      KillMode) if [[ "$TEST_FAULT" == killmode && "$TEST_NOOP" != yes ]]; then echo process; else echo control-group; fi ;;
      ActiveState) if [[ -e "$TEST_ACTIVE" ]]; then echo active; else echo inactive; fi ;;
      SubState) if [[ -e "$TEST_ACTIVE" ]]; then echo running; else echo dead; fi ;;
      MainPID) if [[ -e "$TEST_ACTIVE" ]]; then echo 123; else echo 0; fi ;;
      ControlGroup) if [[ -e "$TEST_ACTIVE" ]]; then echo "/system.slice/$AGENT_NAME.service"; fi ;;
      *) return 1 ;;
    esac
  else
    echo "systemd-$1" >> "$TEST_LOG"
    if [[ "$TEST_FAULT" == "$1" && "$TEST_NOOP" != yes ]]; then return 1; fi
    if [[ "$1" == stop && ( "$TEST_FAULT" != stillactive || "$TEST_NOOP" == yes ) ]]; then command rm -- "$TEST_ACTIVE"; fi
  fi
}
rm() {
  case "$*" in
    *systemd/system/flyx-agent.service*) echo rm-service >> "$TEST_LOG"; [[ "$TEST_FAULT" != rm-service || "$TEST_NOOP" == yes ]] || return 1 ;;
    *flyx-agent/device.id*) echo rm-device >> "$TEST_LOG"; [[ "$TEST_FAULT" != rm-device || "$TEST_NOOP" == yes ]] || return 1 ;;
    *flyx-agent/config.json*) echo rm-files >> "$TEST_LOG"; [[ "$TEST_FAULT" != rm-files || "$TEST_NOOP" == yes ]] || return 1 ;;
  esac
  command rm "$@"
}
rmdir() { echo rmdir >> "$TEST_LOG"; [[ "$TEST_FAULT" != rmdir || "$TEST_NOOP" == yes ]] || return 1; command rmdir "$@"; }
main
'''
        fixture = self.root / 'uninstall.sh'
        fixture.write_text(source)
        activefile = self.root / 'active'
        if active: activefile.touch()
        else: activefile.unlink(missing_ok=True)
        env = dict(os.environ, TEST_ETC=str(self.etc), TEST_LOG=str(self.log),
                   TEST_MANAGER=manager, TEST_FAULT=fault, TEST_NOOP='yes' if noop else 'no',
                   TEST_ACTIVE=str(activefile))
        return subprocess.run(['/bin/bash', str(fixture)], input=f'3\n{confirm}\n', env=env,
                              capture_output=True, text=True, timeout=15)

    def test_uninstall_rejects_unrelated_service_and_openrc(self):
        for kind in ('unit', 'extra', 'openrc'):
            with self.subTest(kind=kind), tempfile.TemporaryDirectory(dir=self.root) as tmp:
                self.etc = Path(tmp)
                self.log.unlink(missing_ok=True)
                self.create_uninstall_fixture()
                if kind == 'unit': self.put('systemd/system/flyx-agent.service', '[Service]\nExecStart=/other\n')
                if kind == 'extra': self.put('flyx-agent/unknown', 'other project data')
                before = self.snapshot()
                result = self.run_uninstall(manager='openrc' if kind == 'openrc' else 'systemd')
                self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
                self.assertEqual(self.snapshot(), before)
                self.assertFalse(any(x.startswith(('systemd-stop', 'systemd-disable', 'rm-', 'rmdir', 'delete-self')) for x in self.events()), self.events())
                if kind == 'unit': self.assertIn('show-FragmentPath', self.events())
                if kind == 'openrc': self.assertIn('OpenRC', result.stderr)

    def test_uninstall_preflight_queries_fail_closed(self):
        for fault, reached in [('fragment', 'show-FragmentPath'), ('dropins', 'show-DropInPaths'),
                ('names', 'show-Names'), ('reloadstate', 'show-NeedDaemonReload'),
                ('exec', 'show-ExecStart'), ('exec-extra', 'show-ExecStart'),
                ('exec-unknown', 'show-ExecStart'), ('exec-args', 'show-ExecStart'),
                ('exec-trailing', 'show-ExecStart'), ('exec-truncated', 'show-ExecStart'),
                ('exec-nul', 'show-ExecStart'), ('exec-newline', 'show-ExecStart'),
                ('exec-nonl', 'show-ExecStart'), ('exec-status-extra', 'show-ExecStart'), ('killmode', 'show-KillMode')] + [
                ('query-' + prop, 'show-' + prop) for prop in
                ('LoadState', 'FragmentPath', 'DropInPaths', 'Names', 'NeedDaemonReload', 'ExecStart', 'KillMode', 'ActiveState', 'SubState', 'MainPID', 'ControlGroup')]:
            for noop in (False, True):
                with self.subTest(fault=fault, noop=noop), tempfile.TemporaryDirectory(dir=self.root) as tmp:
                    self.etc = Path(tmp)
                    self.log.unlink(missing_ok=True)
                    self.create_uninstall_fixture()
                    before = self.snapshot()
                    result = self.run_uninstall(fault=fault, noop=noop)
                    self.assertIn(reached, self.events(), result.stdout + result.stderr)
                    if noop:
                        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
                        self.assertIn('systemd-stop', self.events())
                        self.assertFalse((self.etc / 'flyx-agent').exists())
                    else:
                        self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
                        self.assertEqual(self.snapshot(), before)
                        self.assertNotIn('systemd-stop', self.events())
                        self.assertNotIn('systemd-disable', self.events())
                        self.assertNotIn('delete-self', self.events())

    def test_uninstall_failures_and_controls(self):
        for fault, reached, forbidden in [('stop', 'systemd-stop', 'systemd-disable'),
                ('stillactive', 'systemd-stop', 'systemd-disable'),
                ('disable', 'systemd-disable', 'rm-service'),
                ('rm-service', 'rm-service', 'systemd-daemon-reload'),
                ('daemon-reload', 'systemd-daemon-reload', 'rm-files'),
                ('rm-files', 'rm-files', 'rmdir'), ('rmdir', 'rmdir', 'delete-self')]:
            for noop in (False, True):
                with self.subTest(fault=fault, noop=noop), tempfile.TemporaryDirectory(dir=self.root) as tmp:
                    self.etc = Path(tmp)
                    self.log.unlink(missing_ok=True)
                    self.create_uninstall_fixture()
                    before = self.snapshot()
                    result = self.run_uninstall(fault=fault, noop=noop)
                    self.assertIn(reached, self.events(), result.stdout + result.stderr)
                    if noop:
                        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
                        self.assertIn('delete-self', self.events())
                    else:
                        self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
                        self.assertNotIn(forbidden, self.events())
                        self.assertNotIn('delete-self', self.events())
                        self.assertNotIn('卸载完成', result.stdout)
                        if fault in ('stop', 'stillactive', 'disable', 'rm-service'):
                            self.assertEqual(self.snapshot(), before)
                        else:
                            self.assertIn('人工检查', result.stderr)

    def test_uninstall_refuses_unsafe_paths_and_dropins(self):
        cases = ('symlink-config', 'hardlink-config', 'writable-config',
                 'writable-directory', 'missing-config', 'dropin', 'dropin-link', 'other-service')
        for case in cases:
            with self.subTest(case=case), tempfile.TemporaryDirectory(dir=self.root) as tmp:
                self.etc = Path(tmp)
                self.log.unlink(missing_ok=True)
                self.create_uninstall_fixture()
                config = self.etc / 'flyx-agent/config.json'
                if case == 'symlink-config':
                    config.unlink(); config.symlink_to('gost.json')
                elif case == 'hardlink-config':
                    config.unlink(); os.link(self.etc / 'flyx-agent/gost.json', config)
                elif case == 'writable-config': config.chmod(0o666)
                elif case == 'writable-directory': (self.etc / 'flyx-agent').chmod(0o777)
                elif case == 'missing-config': config.unlink()
                elif case in ('dropin', 'dropin-link'):
                    p = self.etc / 'systemd/system/flyx-agent.service.d'
                    if case == 'dropin': p.mkdir()
                    else: p.symlink_to('missing')
                elif case == 'other-service': self.put('flyx-agent/.unrelated')
                before = self.snapshot()
                result = self.run_uninstall()
                self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
                self.assertEqual(self.snapshot(), before)
                self.assertNotIn('systemd-stop', self.events())
                self.assertNotIn('systemd-disable', self.events())
                self.assertNotIn('delete-self', self.events())

    def test_uninstall_device_id_and_unknown_files(self):
        for case in ('legitimate', 'unknown', 'symlink', 'dangling', 'fifo',
                     'hardlink', 'writable', 'directory', 'rm-device'):
            for noop in ((False, True) if case == 'rm-device' else (False,)):
                with self.subTest(case=case, noop=noop), tempfile.TemporaryDirectory(dir=self.root) as tmp:
                    self.etc = Path(tmp)
                    self.log.unlink(missing_ok=True)
                    self.create_uninstall_fixture()
                    path = self.etc / 'flyx-agent/device.id'
                    target = self.put('outside', 'unrelated data')
                    if case == 'symlink': path.symlink_to(target)
                    elif case == 'dangling': path.symlink_to(self.etc / 'absent')
                    elif case == 'fifo': os.mkfifo(path)
                    elif case == 'directory': path.mkdir()
                    elif case == 'hardlink': os.link(target, path)
                    else:
                        path.write_text('0123456789abcdef')
                        path.chmod(0o666 if case == 'writable' else 0o644)
                    if case == 'unknown': self.put('flyx-agent/unknown', 'do not delete')
                    before = self.snapshot()
                    result = self.run_uninstall(fault='rm-device' if case == 'rm-device' else '', noop=noop)
                    if case == 'legitimate' or noop:
                        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
                        self.assertIn('rm-device', self.events())
                        self.assertIn('卸载完成', result.stdout)
                        self.assertFalse((self.etc / 'flyx-agent').exists())
                        self.assertEqual(target.read_text(), 'unrelated data')
                    elif case == 'rm-device':
                        self.assertIn('rm-device', self.events(), result.stdout + result.stderr)
                        self.assertNotEqual(result.returncode, 0)
                        self.assertNotIn('卸载完成', result.stdout)
                        self.assertNotIn('delete-self', self.events())
                        self.assertTrue(path.is_file())
                        self.assertIn('人工检查', result.stderr)
                    else:
                        self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
                        self.assertEqual(self.snapshot(), before)
                        self.assertNotIn('systemd-stop', self.events())
                        self.assertNotIn('systemd-disable', self.events())
                        self.assertNotIn('delete-self', self.events())

    def test_uninstall_device_id_requires_confirmation(self):
        self.create_uninstall_fixture()
        self.put('flyx-agent/device.id', '0123456789abcdef')
        before = self.snapshot()
        result = self.run_uninstall(confirm='n')
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(self.snapshot(), before)
        self.assertNotIn('systemd-stop', self.events())
        self.assertNotIn('systemd-disable', self.events())
        self.assertNotIn('delete-self', self.events())

    def test_uninstall_real_systemd_clean_exit_record(self):
        self.create_uninstall_fixture()
        result = self.run_uninstall(fault='exec-status0', active=False)
        self.assertIn('show-ExecStart', self.events())
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertFalse((self.etc / 'flyx-agent').exists())

    def test_uninstall_inactive_service(self):
        self.create_uninstall_fixture()
        result = self.run_uninstall(active=False)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertNotIn('systemd-stop', self.events())
        self.assertIn('systemd-disable', self.events())
        self.assertFalse((self.etc / 'flyx-agent').exists())

    def test_alpine_bootstrap_refuses_existing_or_unknown_before_apk(self):
        # Execute only the actual POSIX bootstrap with fixture paths and fake
        # commands; never let it re-exec Bash or reach the host package manager.
        bootstrap = SCRIPT.read_text().split('# GitHub repo used for release downloads', 1)[0]
        bootstrap = bootstrap.replace('/etc/', str(self.etc) + '/')
        self.put('alpine-release', 'fixture')
        bindir = self.root / 'bin'
        bindir.mkdir()
        for name, body in {
            'rc-service': '#!/bin/sh\n[ "$TEST_STATE" != error ] || exit 1\n'
                          'case "$TEST_STATE" in listed) echo flyx-agent ;; empty) : ;; *) echo unrelated-service ;; esac\nexit 0\n',
            'apk': '#!/bin/sh\nprintf apk >> "$TEST_LOG"\nexit 71\n',
            'id': '#!/bin/sh\nprintf 0\n',
        }.items():
            file = bindir / name
            file.write_text(body)
            file.chmod(0o755)
        fixture = self.root / 'bootstrap.sh'
        fixture.write_text(bootstrap)
        for state in ('listed', 'error', 'empty', 'missing', 'fresh'):
            with self.subTest(state=state):
                self.log.unlink(missing_ok=True)
                if state == 'missing':
                    self.put('flyx-agent/config.json')
                if state == 'fresh':
                    (self.etc / 'flyx-agent/config.json').unlink()
                    (self.etc / 'flyx-agent').rmdir()
                before = self.snapshot()
                env = dict(os.environ, PATH=str(bindir), TEST_LOG=str(self.log), TEST_STATE=state,
                           AGENT_ETC_ROOT=str(self.root / 'custom'), SERVICE_MANAGER='invalid')
                env.pop('BASH_VERSION', None)
                result = subprocess.run(['/bin/sh', str(fixture)], env=env,
                                        capture_output=True, text=True, timeout=10)
                self.assert_untouched(result, before)
        # Positive control: when Bash is present, the POSIX entry re-execs it.
        bash = bindir / 'bash'
        bash.write_text('#!/bin/sh\nprintf bash >> "$TEST_LOG"\nexit 42\n')
        bash.chmod(0o755)
        self.log.unlink(missing_ok=True)
        result = subprocess.run(['/bin/sh', str(fixture)], env=dict(os.environ, PATH=str(bindir),
                                TEST_LOG=str(self.log)), capture_output=True, text=True, timeout=10)
        self.assertEqual(result.returncode, 42)
        self.assertEqual(self.events(), ['bash'])


if __name__ == '__main__':
    unittest.main(verbosity=2)
