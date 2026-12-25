"""Offline regression and adversarial checks for the release publication gate."""
import importlib.util
import os
import pathlib
import re
import subprocess
import tempfile
import unittest
from textwrap import dedent

ROOT = pathlib.Path(__file__).resolve().parents[1]
TEXT = (ROOT / '.github/workflows/docker-build.yml').read_text(encoding='utf-8')
spec = importlib.util.spec_from_file_location('frontend_gate', ROOT / 'tests/run-frontend-operation-ci.py')
if spec is None or spec.loader is None:
    raise RuntimeError('Cannot load frontend gate')
frontend_gate = importlib.util.module_from_spec(spec)
spec.loader.exec_module(frontend_gate)


def jobs(text):
    assert text.count('\njobs:\n') == 1, 'workflow jobs section'
    text = text.split('\njobs:\n', 1)[1]
    matches = list(re.finditer(r'^  ([a-z][\w-]*):\n', text, re.M))
    assert len({m.group(1) for m in matches}) == len(matches), 'duplicate job name'
    return {m.group(1): text[m.end():matches[i + 1].start() if i + 1 < len(matches) else len(text)]
            for i, m in enumerate(matches)}


def dependencies(section):
    match = re.search(r'^    needs: (.+)$', section, re.M)
    if not match:
        return set()
    return {part.strip() for part in match.group(1).strip().strip('[]').split(',')}


REQUIRED = {'installer-regressions', 'frontend-operation-regressions', 'backend-regressions',
            'agent-regressions', 'release-workflow-regressions'}
PUBLISH = {
    'build-agent-image': "needs.check-version.outputs.is_tag == 'true'",
    'build-vite': "needs.check-version.outputs.should_build == 'true'",
    'build-go-backend': "needs.check-version.outputs.should_build == 'true'",
    'create-release': "needs.check-version.outputs.is_tag == 'true'",
}


# Intentionally allowlist the complete installer job, not just substrings of its
# shell. Arbitrary shell/YAML control flow cannot be proven safe by regex: even a
# later command or an earlier step can change failure handling or execution.
# Review this contract whenever the job is changed. The explicit set -eu and the
# bare isolation and docker commands ensure a failure aborts the step.
INSTALLER_JOB = r'''    name: Offline installer and OpenRC regressions
    runs-on: ubuntu-latest
    needs: check-version
    steps:
      - uses: actions/checkout@v5
      - name: Run isolated installer regressions (zero tests or skips fail)
        run: |
          docker build -t flyx-installer-ci - < tests/Dockerfile.installer-ci
          bash tests/test-installer-ci-isolation.sh flyx-installer-ci
          docker run --rm --network none --user 0:0 -e FLYX_DISPOSABLE_INSTALLER_TEST=yes \
            -v "$PWD:/workspace:ro" -w /workspace \
            --entrypoint /bin/bash flyx-installer-ci tests/run-installer-ci.sh
      - name: Check project and agent container identity
        run: |
          bash test-project-identity.sh
          bash test-agent-container-identity.sh
      - name: Test source and release installer on isolated OpenRC
        env:
          RELEASE_VERSION: ${{ needs.check-version.outputs.version }}
          RELEASE_REPO: ${{ github.repository }}
        run: |
          set -eu
          mkdir -p "$RUNNER_TEMP/openrc-workspace"
          cp test-install-scripts-alpine.sh "$RUNNER_TEMP/openrc-workspace/test-install-scripts-alpine.sh"
          cp install.sh "$RUNNER_TEMP/openrc-workspace/release-install.sh"
          sed -i -E "s|^REPO=\"[^\"]*\"|REPO=\"${RELEASE_REPO}\"|" "$RUNNER_TEMP/openrc-workspace/release-install.sh"
          grep -Fx "REPO=\"${RELEASE_REPO}\"" "$RUNNER_TEMP/openrc-workspace/release-install.sh"
          sed -i "s|2.0.7-beta|${RELEASE_VERSION}|g; s|^PINNED_VERSION=\"\"|PINNED_VERSION=\"${RELEASE_VERSION}\"|" "$RUNNER_TEMP/openrc-workspace/release-install.sh"
          grep -Fx "PINNED_VERSION=\"${RELEASE_VERSION}\"" "$RUNNER_TEMP/openrc-workspace/release-install.sh"
          docker build -t flyx-openrc-ci - < tests/Dockerfile.openrc
          bash tests/test-openrc-isolation.sh flyx-openrc-ci
          docker run --rm --network none -e FLYX_DISPOSABLE_OPENRC_TEST=yes \
            -e FLYX_OPENRC_NETWORK_NONE=yes \
            -v "$RUNNER_TEMP/openrc-workspace:/workspace:ro" \
            --entrypoint /bin/sh flyx-openrc-ci \
            /workspace/test-install-scripts-alpine.sh /workspace/release-install.sh'''


# Pin complete Go jobs, including setup, working directory and step order.
# This is a reviewed contract, not a general YAML or shell parser. The agent's
# multiline step relies on GitHub Actions' default fail-fast bash invocation.
GO_JOBS = {
    'backend-regressions': r'''    name: Go backend build, vet and tests
    runs-on: ubuntu-latest
    defaults:
      run:
        working-directory: go-backend
    steps:
      - uses: actions/checkout@v5
      - uses: actions/setup-go@v6
        with:
          go-version: '1.25'
          cache-dependency-path: go-backend/go.sum
      - run: go mod download
      - run: test -z "$(gofmt -l .)" || { gofmt -l .; echo "run gofmt -w on the files above"; exit 1; }
      - run: go build -v ./...
      - run: go vet ./...
      - run: go test -count=1 ./...''',
    'agent-regressions': r'''    name: Go agent build, vet and tests
    runs-on: ubuntu-latest
    defaults:
      run:
        working-directory: go-gost
    steps:
      - uses: actions/checkout@v5
      - uses: actions/setup-go@v6
        with:
          go-version: '1.25'
          cache-dependency-path: go-gost/go.sum
      - run: go mod download
      - run: go build -v .
      - run: go vet ./...
      - run: |
          go test ./...
          cd x && go test ./...''',
}


# Complete reviewed Python gate jobs; these contracts are not YAML parsers.
PYTHON_JOBS = {
    'frontend-operation-regressions': r'''    name: Frontend operation regressions
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v5
      - uses: actions/setup-node@v5
        with:
          node-version: '24'
      - name: Run operation tests (zero tests or skips fail)
        run: python3 tests/run-frontend-operation-ci.py''',
    'release-workflow-regressions': r'''    name: Offline release workflow regressions
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v5
      - uses: actions/setup-node@v5
        with:
          node-version: '24'
      - name: Check release artifact wiring and publication gate
        run: |
          python3 tests/run-release-gate-ci.py''',
}


PREFLIGHT_JOB = '    name: Verify release source and trigger\n    runs-on: ubuntu-latest\n    steps:\n      - name: Check release context\n        run: |\n          set -eu\n          if [[ "$GITHUB_REPOSITORY" == gsm8593/flyx ]]; then\n            case "$GITHUB_EVENT_NAME:$GITHUB_REF" in\n              push:refs/tags/[0-9]*|workflow_dispatch:refs/heads/main) exit 0 ;;\n            esac\n          fi\n          echo "::error::Invalid release source or trigger"\n          exit 1'


def validate_graph(text):
    sections = jobs(text)
    expected_jobs = REQUIRED | set(PUBLISH) | {'release-preflight', 'release-gate', 'check-version', 'build-gost'}
    assert set(sections) == expected_jobs, 'workflow job set differs from reviewed contract'
    assert 'release-preflight' in sections and sections['release-preflight'].rstrip('\n') == PREFLIGHT_JOB, 'release-preflight differs from fail-closed contract'
    for name, expected in PYTHON_JOBS.items():
        assert name in sections and sections[name].rstrip('\n') == expected, (
            f'{name} differs from reviewed Python job contract')
    for name, expected in GO_JOBS.items():
        assert name in sections and sections[name].rstrip('\n') == expected, (
            f'{name} differs from reviewed Go job contract')
    # Job-level defaults may not override workflow shell or working directory.
    preamble = text.split('\njobs:\n', 1)
    assert len(preamble) == 2 and not re.search(r'(?m)^defaults\s*:', preamble[0]), 'workflow defaults'
    # Unreviewed workflow environment variables (for example BASH_ENV) can
    # alter the shell before the apparently safe step starts.
    assert re.match(r'\Aname: Build and Push Images\n\nenv:\n'
                    r'  VERSION: "[0-9A-Za-z.-]+"  #[^\n]*\n'
                    r'  REGISTRY: ghcr\.io\n\non:\n', preamble[0]), 'workflow environment'
    assert len(re.findall(r'(?m)^env\s*:', preamble[0])) == 1, 'duplicate workflow env'
    assert sections['installer-regressions'].rstrip('\n') == INSTALLER_JOB, 'installer job differs from reviewed contract'
    assert dependencies(sections['release-gate']) == REQUIRED
    assert dependencies(sections['create-release']) == {
        'check-version', 'build-gost', 'build-agent-image', 'build-vite',
        'build-go-backend', 'release-gate', 'release-preflight'}, 'create-release dependencies'
    assert 'update-release-gost' not in sections
    assert '--clobber' not in text
    detected = {name for name, body in sections.items()
                if re.search(r'(?:--push\b|\bgh release (?:create|upload)\b)', body)}
    assert detected == set(PUBLISH), detected
    for name, expected_condition in PUBLISH.items():
        body = sections[name]
        assert {'release-gate', 'build-gost', 'release-preflight'} <= dependencies(body), name
        # Explicit allowlist excludes status-function overrides, OR bypasses and
        # unexpected expressions; GitHub then applies implicit success().
        assert re.findall(r'^    if: (.*)$', body, re.M) == [expected_condition], name
        # Before publication no step may be conditional or tolerate failure.
        before_publish = re.split(r'--push\b|\bgh release (?:create|upload)\b', body, maxsplit=1)[0]
        before_publish = re.sub(r'^    if: .*\n', '', before_publish, flags=re.M)
        assert not re.search(r'(?m)^\s+(?:- )?(?:if|continue-on-error):', before_publish), name
    assert re.findall(r'^    if: (.*)$', sections['build-gost'], re.M) == [
        "needs.check-version.outputs.should_build_gost == 'true'"]
    for name in REQUIRED | {'release-gate', 'build-gost'}:
        body = sections[name]
        if name != 'build-gost':
            assert not re.search(r'(?m)^    if:', body), name
        assert not re.search(r'(?m)^\s+(?:- )?(?:if|continue-on-error):',
                             re.sub(r'^    if: .*\n', '', body, flags=re.M)), name
    for name, body in sections.items():
        assert dependencies(body) <= sections.keys(), name
    visited, active = set(), set()
    def visit(name):
        assert name not in active, 'cyclic workflow dependency'
        if name in visited:
            return
        active.add(name)
        for dependency in dependencies(sections[name]):
            visit(dependency)
        active.remove(name)
        visited.add(name)
    for name in sections:
        visit(name)


class ReleaseGateTest(unittest.TestCase):
    def test_preflight_script_release_context(self):
        script = dedent(jobs(TEXT)['release-preflight'].split('        run: |', 1)[1])
        for event, ref, repo, code in [
            ('push','refs/tags/1.2.3','gsm8593/flyx',0),
            ('workflow_dispatch','refs/heads/main','gsm8593/flyx',0),
            ('push','refs/heads/main','gsm8593/flyx',1),
            ('workflow_dispatch','refs/heads/dev','gsm8593/flyx',1),
            ('push','refs/tags/1.2.3','other/flyx',1),
            ('pull_request','refs/heads/main','gsm8593/flyx',1)]:
            with self.subTest(event=event,ref=ref,repo=repo):
                result = subprocess.run(['bash','-ec',script],env=dict(os.environ,GITHUB_EVENT_NAME=event,GITHUB_REF=ref,GITHUB_REPOSITORY=repo),capture_output=True,text=True)
                self.assertEqual(result.returncode,code,result.stderr)

    def test_preflight_and_every_publisher_reject_bypasses(self):
        sections = jobs(TEXT)
        preflight = sections['release-preflight']
        for old, new in [('exit 1', 'exit 0'), ('exit 1', '# exit 1'),
                         ('      - name: Check release context', '      - if: false\n        name: Check release context'),
                         ('    steps:', '    continue-on-error: true\n    steps:'),
                         ('    steps:', '    if: false\n    steps:')]:
            with self.subTest(old=old, new=new):
                self.assertEqual(preflight.count(old), 1)
                mutated = TEXT.replace(preflight, preflight.replace(old, new, 1), 1)
                with self.assertRaisesRegex(AssertionError, 'release-preflight differs'):
                    validate_graph(mutated)
        for name in PUBLISH:
            with self.subTest(publisher=name):
                body = sections[name]
                self.assertIn(', release-preflight]', body)
                changed = body.replace(', release-preflight]', ']', 1)
                with self.assertRaisesRegex(AssertionError, name):
                    validate_graph(TEXT.replace(body, changed, 1))
                condition = f"    if: {PUBLISH[name]}"
                self.assertEqual(body.count(condition), 1)
                changed = body.replace(condition, condition + ' || always()', 1)
                with self.assertRaisesRegex(AssertionError, name):
                    validate_graph(TEXT.replace(body, changed, 1))

    def test_gate_graph_and_publication_paths(self):
        validate_graph(TEXT)

    def test_graph_rejects_bypasses(self):
        mutations = [
            TEXT.replace('      - run: go test -count=1 ./...', '      - if: false\n        run: go test -count=1 ./...'),
            TEXT.replace('      - run: go test -count=1 ./...', '      - name: Test\n        if: false\n        run: go test -count=1 ./...'),
            TEXT.replace('      - run: go test -count=1 ./...', '      - continue-on-error: true\n        run: go test -count=1 ./...'),
            TEXT.replace("if: needs.check-version.outputs.should_build == 'true'", "if: success() || true", 1),
            TEXT.replace("if: needs.check-version.outputs.should_build == 'true'", "if: needs.check-version.outputs.should_build == 'true' || true", 1),
            TEXT.replace('      - name: Build and push Vite Docker images', '      - if: false\n        name: Build and push Vite Docker images', 1),
            TEXT.replace('needs: [check-version, build-gost, release-gate, release-preflight]', 'needs: [check-version, release-gate, release-preflight]', 1),
            TEXT.replace('backend-regressions, agent-regressions, ', '', 1),
            TEXT.replace('build-agent-image, build-vite, build-go-backend, release-gate, release-preflight]', 'release-gate, release-preflight]', 1),
            TEXT.replace('gh release upload "${VERSION}" ./artifacts/gost-amd64\n', 'gh release upload "${VERSION}" ./artifacts/gost-amd64 --clobber\n', 1),
            TEXT + '\n  update-release-gost:\n    runs-on: ubuntu-latest\n    steps:\n      - run: gh release upload foo bar\n',
        ]
        for index, mutated in enumerate(mutations):
            with self.subTest(index=index):
                self.assertNotEqual(mutated, TEXT)
                with self.assertRaises(AssertionError):
                    validate_graph(mutated)

    def test_go_gate_rejects_command_and_control_flow_mutations(self):
        # Mutate one reviewed job at a time and require its specific contract
        # failure, so an unrelated graph error cannot make a mutation pass.
        originals = jobs(TEXT)
        targets = {
            'backend-regressions': [
                '      - run: go mod download',
                '      - run: test -z "$(gofmt -l .)" || { gofmt -l .; echo "run gofmt -w on the files above"; exit 1; }',
                '      - run: go build -v ./...',
                '      - run: go vet ./...',
                '      - run: go test -count=1 ./...',
            ],
            'agent-regressions': [
                '      - run: go mod download',
                '      - run: go build -v .',
                '      - run: go vet ./...',
                '          go test ./...',
                '          cd x && go test ./...',
            ],
        }
        for name, commands in targets.items():
            body = originals[name]
            changes = []
            for command in commands:
                # Comment form keeps the original command as a substring.
                changes.extend([
                    ('ignore failure', command, command + ' || true'),
                    ('comment out', command, '          # ' + command.strip()),
                    ('early success', command, command + '; exit 0'),
                ])
            changes.extend([
                ('job condition', '    runs-on: ubuntu-latest',
                 '    if: false\n    runs-on: ubuntu-latest'),
                ('job error tolerance', '    runs-on: ubuntu-latest',
                 '    continue-on-error: true\n    runs-on: ubuntu-latest'),
                ('step condition', '      - run: go mod download',
                 '      - if: false\n        run: go mod download'),
                ('step error tolerance', '      - run: go mod download',
                 '      - continue-on-error: true\n        run: go mod download'),
                ('working directory', '        working-directory: ' + ('go-backend' if name == 'backend-regressions' else 'go-gost'),
                 '        working-directory: .'),
                ('shell override', '      run:\n        working-directory:',
                 '      run:\n        shell: bash {0} || true\n        working-directory:'),
                ('injected earlier step', '    steps:\n',
                 '    steps:\n      - run: exit 0\n'),
                ('injected environment', '    steps:\n',
                 '    env:\n      BASH_ENV: /tmp/override\n    steps:\n'),
                ('extra command', '      - run: go mod download',
                 '      - run: go mod download; true'),
            ])
            if name == 'agent-regressions':
                changes.extend([
                    ('disabled errexit', '          go test ./...',
                     '          set +e\n          go test ./...'),
                    ('short circuit', '          go test ./...',
                     '          false && go test ./...'),
                    ('conditional', '          go test ./...',
                     '          if false; then go test ./...; fi'),
                    ('exit before tests', '          go test ./...',
                     '          exit 0\n          go test ./...'),
                ])
            for label, old, new in changes:
                with self.subTest(job=name, mutation=label, target=old):
                    self.assertEqual(body.count(old), 1)
                    altered = body.replace(old, new, 1)
                    mutated = TEXT.replace(body, altered, 1)
                    self.assertNotEqual(mutated, TEXT)
                    with self.assertRaisesRegex(AssertionError, f'{name} differs from reviewed Go job contract'):
                        validate_graph(mutated)

    def test_release_runner_rejects_missing_or_duplicate_cases(self):
        spec = importlib.util.spec_from_file_location('release_runner', ROOT / 'tests/run-release-gate-ci.py')
        if spec is None or spec.loader is None:
            self.fail('Cannot load release gate runner')
        runner = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(runner)

        class NamedCase(unittest.TestCase):
            def __init__(self, identifier):
                super().__init__('runTest')
                self.identifier = identifier
            def id(self):
                return self.identifier
            def runTest(self):
                pass

        names = sorted(runner.EXPECTED)
        make_suite = lambda ids: unittest.TestSuite(NamedCase(name) for name in ids)
        runner.validate_cases(make_suite(names))
        for ids in (names[:-1], names + [names[0]], names[:-1] + [names[0]], names + ['unreviewed']):
            with self.subTest(ids=ids):
                with self.assertRaisesRegex(ValueError, 'manifest mismatch'):
                    runner.validate_cases(make_suite(ids))

    def test_unknown_publisher_job_rejected(self):
        mutation = '''
  rogue-publisher:
    runs-on: ubuntu-latest
    permissions:
      contents: write
    steps:
      - env:
          GH_TOKEN: ${{ github.token }}
        run: gh api --method POST repos/${{ github.repository }}/releases -f tag_name=1.2.3
'''
        mutated = TEXT + mutation
        self.assertIn('rogue-publisher', jobs(mutated))
        with self.assertRaisesRegex(AssertionError, 'workflow job set differs'):
            validate_graph(mutated)

    def test_python_gates_reject_command_and_control_flow_mutations(self):
        sections = jobs(TEXT)
        targets = {
            'frontend-operation-regressions': '        run: python3 tests/run-frontend-operation-ci.py',
            'release-workflow-regressions': '          python3 tests/run-release-gate-ci.py',
        }
        for name, command in targets.items():
            body = sections[name]
            self.assertEqual(body.count(command), 1)
            changes = [
                command + ' || true',
                command[:len(command) - len(command.lstrip())] + '# ' + command.strip(),
                command[:len(command) - len(command.lstrip())] + 'if false; then ' + command.strip().removeprefix('run: ') + '; fi',
                command[:len(command) - len(command.lstrip())] + 'exit 0\n' + command,
            ]
            for changed in changes:
                with self.subTest(job=name, change=changed):
                    mutated = TEXT.replace(body, body.replace(command, changed, 1), 1)
                    self.assertNotEqual(mutated, TEXT)
                    with self.assertRaisesRegex(AssertionError, f'{name} differs from reviewed Python job contract'):
                        validate_graph(mutated)

    def test_openrc_gate_rejects_shell_bypasses(self):
        isolation = '          bash tests/test-openrc-isolation.sh flyx-openrc-ci'
        alpine = '            /workspace/test-install-scripts-alpine.sh /workspace/release-install.sh'
        mutations = {
            'isolation ignores failure': TEXT.replace(isolation, isolation + ' || true', 1),
            'isolation commented': TEXT.replace(isolation, '          # ' + isolation.strip(), 1),
            'isolation conditional': TEXT.replace(isolation, '          if false; then\n' + isolation + '\n          fi', 1),
            'isolation short circuit': TEXT.replace(isolation, '          false && ' + isolation.strip(), 1),
            'isolation failure disabled': TEXT.replace(isolation, '          set +e\n' + isolation, 1),
            'alpine ignores failure': TEXT.replace(alpine, alpine + ' || true', 1),
            'alpine commented': TEXT.replace(alpine, '            # ' + alpine.strip(), 1),
            'alpine conditional': TEXT.replace('          docker run --rm --network none -e FLYX_DISPOSABLE_OPENRC_TEST=yes \\\n',
                                               '          if false; then\n          docker run --rm --network none -e FLYX_DISPOSABLE_OPENRC_TEST=yes \\\n', 1).replace(alpine, alpine + '\n          fi', 1),
            'alpine trailing command': TEXT.replace(alpine, alpine + '; true', 1),
            'extra release mount': TEXT.replace('-v "$RUNNER_TEMP/openrc-workspace:/workspace:ro"',
                                                '-v "$RUNNER_TEMP/openrc-workspace:/workspace:ro" -v "$RUNNER_TEMP:/release:ro"', 1),
            'writable release workspace': TEXT.replace('-v "$RUNNER_TEMP/openrc-workspace:/workspace:ro"',
                                                       '-v "$RUNNER_TEMP/openrc-workspace:/workspace:rw"', 1),
            'wrong installer': TEXT.replace(alpine, '            /workspace/test-install-scripts-alpine.sh /workspace/install.sh', 1),
            'step conditional': TEXT.replace('      - name: Test source and release installer on isolated OpenRC',
                                             '      - if: false\n        name: Test source and release installer on isolated OpenRC', 1),
            'step early exit': TEXT.replace('          set -eu\n          mkdir -p',
                                            '          exit 0\n          set -eu\n          mkdir -p', 1),
            'workflow shell override': TEXT.replace('\njobs:\n', '\ndefaults:\n  run:\n    shell: bash {0} || true\n\njobs:\n', 1),
            'workflow bash env': TEXT.replace('  REGISTRY: ghcr.io\n',
                                              '  REGISTRY: ghcr.io\n  BASH_ENV: /tmp/override\n', 1),
            'duplicate installer job': TEXT.replace('  frontend-operation-regressions:\n',
                                                   '  installer-regressions:\n    runs-on: ubuntu-latest\n    steps:\n      - run: true\n\n  frontend-operation-regressions:\n', 1),
        }
        for label, mutated in mutations.items():
            with self.subTest(label=label):
                self.assertNotEqual(mutated, TEXT)
                with self.assertRaises(AssertionError):
                    validate_graph(mutated)

    def test_gated_suites_and_isolation(self):
        sections = jobs(TEXT)
        installer = sections['installer-regressions']
        for required in ('tests/run-installer-ci.sh', 'test-project-identity.sh',
                         'test-agent-container-identity.sh', 'tests/Dockerfile.openrc',
                         'tests/test-openrc-isolation.sh',
                         '/workspace/test-install-scripts-alpine.sh /workspace/release-install.sh'):
            self.assertIn(required, installer)
        self.assertEqual(installer.count('docker run --rm --network none'), 2)
        self.assertEqual(installer.count('-v "$PWD:/workspace:ro"'), 1)
        self.assertEqual(installer.count('-v "$RUNNER_TEMP/openrc-workspace:/workspace:ro"'), 1)
        self.assertIn('FLYX_DISPOSABLE_INSTALLER_TEST=yes', installer)
        self.assertIn('FLYX_DISPOSABLE_OPENRC_TEST=yes', installer)
        self.assertIn('FLYX_OPENRC_NETWORK_NONE=yes', installer)
        self.assertIn('python3 tests/run-frontend-operation-ci.py', sections['frontend-operation-regressions'])
        self.assertEqual(frontend_gate.SUITES, {
            'src/pages/inbound/kernel-pending.test.ts': 2,
            'src/pages/node/operation-results.test.ts': 6,
            'src/pages/node/operation-scope.test.ts': 5,
            'src/pages/node/operation-store.test.ts': 9,
        })
        backend = sections['backend-regressions']
        for command in ('go mod download', 'gofmt -l .', 'go build -v ./...', 'go vet ./...', 'go test -count=1 ./...'):
            self.assertIn(command, backend)
        agent = sections['agent-regressions']
        for command in ('go mod download', 'go build -v .', 'go vet ./...', 'go test ./...', 'cd x && go test ./...'):
            self.assertIn(command, agent)
        self.assertIn('python3 tests/run-release-gate-ci.py', sections['release-workflow-regressions'])

    def test_frontend_runner_rejects_empty_skips_and_lost_cases(self):
        with tempfile.TemporaryDirectory() as temp:
            path = pathlib.Path(temp) / 'sample.test.mjs'
            cases = [
                ('', 2),
                ("import {test} from 'node:test'; test('one',()=>{});", 2),
                ("import {test} from 'node:test'; test.skip('skip',()=>{}); test('one',()=>{});", 2),
                ("import {test} from 'node:test'; test.todo('todo'); test('one',()=>{});", 2),
                ("import {test} from 'node:test'; test('fail',()=>{throw Error('bad')}); test('one',()=>{});", 2),
            ]
            for source, minimum in cases:
                with self.subTest(source=source):
                    path.write_text(source)
                    with self.assertRaises(ValueError):
                        frontend_gate.run_suite(path, minimum, temp)
            path.write_text("import {test} from 'node:test'; test('one',()=>{}); test('two',()=>{});")
            frontend_gate.run_suite(path, 2, temp)


if __name__ == '__main__':
    unittest.main()