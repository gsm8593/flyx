#!/usr/bin/env python3
"""Fresh-install fault tests with disposable paths and intercepted service calls."""
import http.server
import json
import os
import platform
import pty
import select
from pathlib import Path
import subprocess
import tempfile
import termios
import threading
import time
import unittest

SCRIPT = Path(__file__).resolve().parents[1] / 'install.sh'

class Server(http.server.ThreadingHTTPServer):
    daemon_threads = True
    reached: list[str]

class Handler(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self.server.reached.append(self.path)
        if self.path == '/redirect':
            self.send_response(302); self.send_header('Location', '/redirect'); self.end_headers(); return
        if self.path == '/redirect-file':
            self.send_response(302); self.send_header('Location', 'file:///etc/passwd'); self.end_headers(); return
        self.send_response(200); self.end_headers()
        try:
            if self.path == '/slow':
                self.wfile.write(b'x'); self.wfile.flush(); time.sleep(3)
            elif self.path == '/oversized':
                block = b'x' * 65536
                for _ in range(2049): self.wfile.write(block)
            elif self.path.startswith(('/ok', '/proxy/')):
                self.wfile.write(b'candidate')
        except (BrokenPipeError, ConnectionResetError):
            pass
    def log_message(self, *args): pass

class FreshInputs(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory(); self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name); self.etc = self.root / 'etc'; self.etc.mkdir()
        self.events = self.root / 'events'
        self.server = Server(('127.0.0.1', 0), Handler); self.server.reached = []
        thread = threading.Thread(target=self.server.serve_forever, daemon=True); thread.start()
        self.addCleanup(self.server.server_close); self.addCleanup(self.server.shutdown)

    def run_install(self, addr=b'panel', secret=b'secret-unique', path='/ok', missing_iconv=False, fake='', short_time=False, menu=False, url=None, version=None, proxy=None, home=None, menu_input=None):
        source = SCRIPT.read_text().split('# 执行主函数\n', 1)[0]
        # Reduce only the total timeout for the slow fault; the regular test runs exact script.
        if short_time: source = source.replace('--max-time 120', '--max-time 1')
        source += r'''
AGENT_ETC_ROOT="$TEST_ETC"; SERVICE_MANAGER=systemd; PROXY_ENABLED="$TEST_PROXY_ENABLED"; PROXY_URL="$TEST_PROXY"
DOWNLOAD_URL="$TEST_URL"; VERSION="$TEST_VERSION"
command() { if [[ "$1" == -v && "$2" == iconv && "$TEST_MISSING" == yes ]]; then return 1; fi; builtin command "$@"; }
check_and_install_tcpkill() { echo package >> "$TEST_EVENTS"; }
ensure_alpine_runtime_dependencies() { echo dependencies >> "$TEST_EVENTS"; }
delete_self() { echo delete >> "$TEST_EVENTS"; }
systemd-analyze() { echo "$TEST_ETC/systemd/system"; }
systemctl() {
  echo "systemctl-$1" >> "$TEST_EVENTS"
  if [[ "$1" == show ]]; then
    case "$3" in
      --property=LoadState) [[ -e "$AGENT_SYSTEMD_SERVICE_FILE" ]] && echo loaded || echo not-found ;;
      --property=ActiveState) echo inactive ;;
      --property=FragmentPath) [[ ! -e "$AGENT_SYSTEMD_SERVICE_FILE" ]] || echo "$AGENT_SYSTEMD_SERVICE_FILE" ;;
      --property=Names) echo "$AGENT_NAME.service" ;;
      --property=NeedDaemonReload) echo no ;;
    esac
  elif [[ "$1" == is-active ]]; then echo active; fi
  return 0
}
curl() {
  if [[ " $* " == *' --version '* ]]; then
    echo curl-probe >> "$TEST_EVENTS.probe"
    [[ "$TEST_FAKE" != unsupported ]] || return 2
    builtin command curl "$@"
    return $?
  fi
  echo curl >> "$TEST_EVENTS"
  if [[ "$TEST_FAKE" == oversized || "$TEST_FAKE" == empty || "$TEST_FAKE" == link ]]; then
    local output
    while [[ $# -gt 0 ]]; do if [[ "$1" == -o ]]; then output="$2"; break; fi; shift; done
    case "$TEST_FAKE" in
      oversized) truncate -s 134217729 "$output" ;;
      empty) : > "$output" ;;
      link) ln -s "$TEST_ETC" "$output" ;;
    esac
  else builtin command curl "$@"; fi
}
main
'''
        fixture = self.root / 'fixture.sh'; fixture.write_text(source)
        env = dict(os.environ, TEST_ETC=str(self.etc), TEST_EVENTS=str(self.events),
                   TEST_URL=(f'http://127.0.0.1:{self.server.server_port}{path}' if url is None else url),
                   TEST_VERSION=version or '', TEST_PROXY_ENABLED='false' if proxy is None else 'true',
                   TEST_PROXY=proxy or '', HOME=str(home or self.root),
                   TEST_MISSING='yes' if missing_iconv else 'no', TEST_FAKE=fake,
                   NO_PROXY='127.0.0.1', no_proxy='127.0.0.1')
        args = [b'/bin/bash', os.fsencode(fixture)]
        if not menu: args += [b'-a', addr, b'-s', secret]
        stdin = (b'1\n' + addr + b'\n' + secret + b'\n') if menu_input is None else menu_input
        return subprocess.run(args, input=stdin if menu else b'',
                              env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=20)

    def event_list(self): return self.events.read_text().splitlines() if self.events.exists() else []
    def reset_fixture(self):
        import shutil
        shutil.rmtree(self.etc); self.etc.mkdir(); self.events.unlink(missing_ok=True)
        Path(str(self.events) + '.probe').unlink(missing_ok=True)
        self.server.reached.clear()

    def test_every_representable_ascii_control_in_both_fields(self):
        for byte in list(range(1, 32)) + [127]:
            for field in (0, 1):
                self.reset_fixture(); values = [b'valid-panel', b'valid-secret-unique']
                values[field] = b'prefix' + bytes([byte]) + b'suffix'
                result = self.run_install(*values)
                self.assertNotEqual(result.returncode, 0, (byte, field))
                self.assertIn('地址或密钥无效'.encode(), result.stderr)
                self.assertEqual(self.event_list(), [], (byte, field))
                self.assertEqual(list(self.etc.iterdir()), [])
                self.assertNotIn(values[1], result.stdout + result.stderr)

    def test_invalid_utf8_c1_and_missing_iconv_fail_closed(self):
        invalid = [bytes([x]) for x in range(128, 256)]
        invalid += [b'\xc2' + bytes([x]) for x in range(128, 160)]
        invalid += [b'\xc0\xaf', b'\xe2\x82', b'\xed\xa0\x80', b'\xf4\x90\x80\x80']
        for bad in invalid:
            for field in (0, 1):
                self.reset_fixture(); args = [b'panel', b'secret-unique']; args[field] += bad
                result = self.run_install(*args)
                self.assertNotEqual(result.returncode, 0, (bad, field))
                self.assertIn('地址或密钥无效'.encode(), result.stderr)
                self.assertEqual(self.event_list(), []); self.assertEqual(list(self.etc.iterdir()), [])
        self.reset_fixture(); result = self.run_install(missing_iconv=True)
        self.assertNotEqual(result.returncode, 0); self.assertIn(b'iconv', result.stderr)
        self.assertEqual(self.event_list(), []); self.assertEqual(list(self.etc.iterdir()), [])

    def test_json_success_and_health_warning(self):
        addr = 'https://面板/"\\'.encode(); secret = '密钥"\\ 🌍'.encode()
        result = self.run_install(addr, secret)
        self.assertEqual(result.returncode, 0, result.stderr)
        config = json.loads((self.etc / 'flyx-agent/config.json').read_text())
        self.assertEqual(config, {'addr': addr.decode(), 'secret': secret.decode()})
        self.assertNotIn(secret, result.stdout + result.stderr)
        self.assertIn('尚未验证面板连接或服务健康'.encode(), result.stdout)
        self.assertIn('systemctl-start', self.event_list()); self.assertEqual(self.server.reached, ['/ok'])

    def test_interactive_validation_and_success(self):
        result = self.run_install(secret=b'bad\x01secret', menu=True)
        self.assertNotEqual(result.returncode, 0); self.assertEqual(self.event_list(), [])
        self.assertEqual(list(self.etc.iterdir()), []); self.assertNotIn(b'bad\x01secret', result.stdout + result.stderr)
        self.reset_fixture(); result = self.run_install(addr=b'panel\\address', secret=b'valid\\secret', menu=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(json.loads((self.etc / 'flyx-agent/config.json').read_text()),
                         {'addr': 'panel\\address', 'secret': 'valid\\secret'})
        self.assertNotIn(b'valid\\secret', result.stdout + result.stderr)

    def test_menu_preserves_credentials_like_cli(self):
        cases = [(b'  panel\\path" ', '  密钥\\" 🌍  '.encode()),
                 (b' ', b'  '), (b'panel ', b' leading'), (b' panel', b'trailing ')]
        for addr, secret in cases:
            configs = []
            for menu in (False, True):
                self.reset_fixture()
                result = self.run_install(addr=addr, secret=secret, menu=menu)
                self.assertEqual(result.returncode, 0, result.stderr)
                configs.append(json.loads((self.etc / 'flyx-agent/config.json').read_text()))
                # Avoid trivial whitespace-only matches against normal log formatting.
                if len(secret.strip()) >= 4:
                    self.assertNotIn(secret, result.stdout + result.stderr)
                self.assertEqual(self.server.reached, ['/ok'])
            self.assertEqual(configs, [{'addr': addr.decode(), 'secret': secret.decode()}] * 2)

    def test_menu_rejects_controls_at_credential_edges(self):
        for addr, secret in ((b'\tpanel', b'secret-edge-unique'),
                             (b'panel', b'\tsecret-edge-unique '),
                             (b'panel', b' secret-edge-unique\t')):
            self.reset_fixture()
            result = self.run_install(addr=addr, secret=secret, menu=True)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn('地址或密钥无效'.encode(), result.stderr)
            self.assertEqual(self.event_list(), [])
            self.assertEqual(list(self.etc.iterdir()), [])
            self.assertNotIn(secret, result.stdout + result.stderr)

    def test_tty_secret_is_not_echoed(self):
        source = SCRIPT.read_text().split('# 执行主函数\n', 1)[0]
        source += '\nSERVER_ADDR=panel; SECRET=; get_config_params || exit 1; validate_config_params\n'
        fixture = self.root / 'tty.sh'; fixture.write_text(source)
        master, slave = pty.openpty()
        self.addCleanup(os.close, master)
        process = subprocess.Popen(['/bin/bash', str(fixture)], stdin=slave, stdout=slave, stderr=slave)
        os.close(slave)
        self.addCleanup(lambda: process.kill() if process.poll() is None else None)
        output = bytearray(); deadline = time.monotonic() + 10
        prompt = '密钥: '.encode()
        while prompt not in output and time.monotonic() < deadline:
            if select.select([master], [], [], 0.2)[0]:
                output.extend(os.read(master, 4096))
        self.assertIn(prompt, output)
        while termios.tcgetattr(master)[3] & termios.ECHO and time.monotonic() < deadline:
            time.sleep(0.01)
        self.assertFalse(termios.tcgetattr(master)[3] & termios.ECHO)
        secret = b' tty-secret-unique\\" '
        os.write(master, secret + b'\n')
        self.assertEqual(process.wait(timeout=10), 0)
        while select.select([master], [], [], 0)[0]:
            try: output.extend(os.read(master, 4096))
            except OSError: break
        self.assertNotIn(secret.strip(), output)

    def test_incomplete_interactive_input_fails_without_mutations(self):
        for data in (b'1\npanel', b'1\npanel\npartial-secret-unique'):
            self.reset_fixture()
            result = self.run_install(menu=True, menu_input=data)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn('无法读取完整'.encode(), result.stderr)
            self.assertNotIn(b'partial-secret-unique', result.stdout + result.stderr)
            self.assertEqual(self.event_list(), [])
            self.assertEqual(list(self.etc.iterdir()), [])
            self.assertEqual(self.server.reached, [])

    def test_curl_capability_preflight_precedes_mutations(self):
        result = self.run_install(fake='unsupported')
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('curl 缺失或不支持所需选项'.encode(), result.stderr)
        self.assertEqual(Path(str(self.events) + '.probe').read_text().splitlines(), ['curl-probe'])
        self.assertEqual(self.event_list(), [])
        self.assertEqual(list(self.etc.iterdir()), [])
        self.assertEqual(self.server.reached, [])
        self.assertNotIn(b'secret-unique', result.stdout + result.stderr)
        self.reset_fixture()
        result = self.run_install()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(Path(str(self.events) + '.probe').read_text().splitlines(), ['curl-probe'])
        self.assertIn('dependencies', self.event_list())
        self.assertEqual(self.server.reached, ['/ok'])

    def test_post_download_validation(self):
        for fault in ('empty', 'oversized', 'link'):
            self.reset_fixture(); result = self.run_install(fake=fault)
            self.assertNotEqual(result.returncode, 0, fault); self.assertIn('curl', self.event_list())
            self.assertIn('下载失败'.encode(), result.stdout)
            self.assertNotIn('systemctl-start', self.event_list())
            self.assertFalse((self.etc / 'flyx-agent/config.json').exists())
        self.reset_fixture(); result = self.run_install()
        self.assertEqual(result.returncode, 0, result.stderr); self.assertIn('systemctl-start', self.event_list())

    def test_release_lookup_fallback_requires_successful_bounded_curl(self):
        source = SCRIPT.read_text().split('# 执行主函数\n', 1)[0]
        source += r'''
PROXY_ENABLED=false
curl() {
  echo "$*" >> "$TEST_EVENTS"
  if [[ "$*" == *api.github.com* ]]; then
    printf '{\n "tag_name": "v1.2.3",\n "other": true\n}\n'
    [[ "$TEST_FAKE" != error ]]
  else
    printf 'https://github.com/example/releases/latest'
    return 7
  fi
}
resolve_latest_release_tag
'''
        fixture = self.root / 'release-lookup.sh'; fixture.write_text(source)
        env = dict(os.environ, TEST_EVENTS=str(self.events), TEST_FAKE='')
        good = subprocess.run(['/bin/bash', str(fixture)], env=env, capture_output=True, text=True)
        self.assertEqual((good.returncode, good.stdout.strip()), (0, 'v1.2.3'))
        for call in self.event_list():
            for option in ('--connect-timeout 15', '--max-time 120', '--max-redirs 10', '--max-filesize 1048576'):
                self.assertIn(option, call)
        self.events.unlink(); env['TEST_FAKE'] = 'error'
        bad = subprocess.run(['/bin/bash', str(fixture)], env=env, capture_output=True, text=True)
        self.assertNotEqual(bad.returncode, 0); self.assertEqual(bad.stdout, '')
        self.assertEqual(len(self.event_list()), 2)

    def test_invalid_download_urls_versions_and_proxies_precede_mutations(self):
        invalid_urls = ('file:///etc/passwd', 'ftp://example.org/a', 'https://',
                        'https://user:secret@example.org/x', 'https://bad host/x',
                        'http://example.org:0/x', 'http://example.org:65536/x',
                        'http://example.org:/x', 'https://example.org/%zz',
                        'https://example.org/x#secret', 'https://example.org\\@evil/x')
        for url in invalid_urls:
            self.reset_fixture(); result = self.run_install(url=url)
            self.assertNotEqual(result.returncode, 0, url)
            self.assertIn('下载地址无效'.encode(), result.stderr)
            self.assertEqual(self.event_list(), []); self.assertEqual(list(self.etc.iterdir()), [])
            self.assertEqual(self.server.reached, []); self.assertNotIn(url.encode(), result.stdout + result.stderr)
        for version in ('../secret', '.', '..', 'v1/x', 'v1?token=secret', 'v1#secret', 'v1%2fsecret', '-option', 'v1\n', 'a' * 129):
            self.reset_fixture(); result = self.run_install(url='', version=version)
            self.assertNotEqual(result.returncode, 0, version)
            self.assertIn('版本号不是安全'.encode(), result.stderr)
            self.assertEqual(self.event_list(), []); self.assertEqual(list(self.etc.iterdir()), [])
            self.assertEqual(self.server.reached, []); self.assertNotIn(b'token=secret', result.stdout + result.stderr)
        for proxy in ('file:///etc/passwd', 'ftp://example.org', 'https://user:secret@example.org', 'https://example.org/?token=secret'):
            self.reset_fixture(); result = self.run_install(url='', version='v1.2.3', proxy=proxy)
            self.assertNotEqual(result.returncode, 0, proxy)
            self.assertIn('加速地址无效'.encode(), result.stderr)
            self.assertEqual(self.event_list(), []); self.assertEqual(list(self.etc.iterdir()), [])
            self.assertEqual(self.server.reached, []); self.assertNotIn(proxy.encode(), result.stdout + result.stderr)

    def test_nested_proxy_loopback_query_and_curl_config_disabled(self):
        config_output = self.root / 'injected-output'
        (self.root / '.curlrc').write_text('output = "{}"\n'.format(config_output))
        control = subprocess.run(['curl', '-s', f'http://127.0.0.1:{self.server.server_port}/ok'],
                                 env=dict(os.environ, HOME=str(self.root), NO_PROXY='127.0.0.1', no_proxy='127.0.0.1'),
                                 capture_output=True, timeout=10)
        self.assertEqual(control.returncode, 0); self.assertEqual(config_output.read_bytes(), b'candidate')
        config_output.unlink(); self.server.reached.clear()
        proxy = f'http://127.0.0.1:{self.server.server_port}/proxy'
        result = self.run_install(url='', version='v1.2.3-rc.1+build', proxy=proxy)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertFalse(config_output.exists())
        arch = 'arm64' if platform.machine() in ('aarch64', 'arm64') else 'amd64'
        self.assertEqual(self.server.reached, [f'/proxy/https://github.com/gsm8593/flyx/releases/download/v1.2.3-rc.1+build/gost-{arch}'])
        self.assertIn('systemctl-start', self.event_list())
        self.reset_fixture()
        result = self.run_install(path='/ok?token=private-secret')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotIn(b'private-secret', result.stdout + result.stderr)
        self.assertEqual(self.server.reached, ['/ok?token=private-secret'])

    def test_real_file_redirect_is_blocked(self):
        result = self.run_install(path='/redirect-file')
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(self.server.reached, ['/redirect-file'])
        self.assertIn('curl', self.event_list()); self.assertNotIn('systemctl-start', self.event_list())
        self.assertFalse((self.etc / 'flyx-agent/config.json').exists())

    def test_real_chunked_oversize_slow_and_redirect(self):
        for path, short in (('/oversized', False), ('/slow', True), ('/redirect', False)):
            self.reset_fixture(); started = time.monotonic(); result = self.run_install(path=path, short_time=short)
            self.assertNotEqual(result.returncode, 0, path); self.assertIn(path, self.server.reached)
            self.assertIn('curl', self.event_list()); self.assertNotIn('systemctl-start', self.event_list())
            self.assertLess(time.monotonic() - started, 15)
            if path == '/oversized': self.assertLessEqual((self.etc / 'flyx-agent/flyx-agent.new').stat().st_size, 134217728)
            if path == '/redirect': self.assertEqual(len(self.server.reached), 11)
        self.reset_fixture(); result = self.run_install()
        self.assertEqual(result.returncode, 0, result.stderr); self.assertEqual(self.server.reached, ['/ok'])

if __name__ == '__main__': unittest.main()
