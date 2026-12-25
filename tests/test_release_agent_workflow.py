"""Offline regression checks for release agent build and artifact wiring.

Run with: python3 tests/test_release_agent_workflow.py
These checks do not establish the authenticity of build inputs or releases.
"""

import json
import os
import pathlib
import re
import shutil
import subprocess
import tempfile
import unittest
from textwrap import dedent

ROOT = pathlib.Path(__file__).resolve().parents[1]
WORKFLOW = ROOT / '.github/workflows/docker-build.yml'


def job(text, name):
    match = re.search(rf'^  {re.escape(name)}:\n(.*?)(?=^  [a-z][\w-]*:\n|\Z)', text, re.M | re.S)
    if not match:
        raise AssertionError(f'missing workflow job: {name}')
    return match.group(1)


class ReleaseAgentWorkflowTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.workflow = WORKFLOW.read_text(encoding='utf-8')
        cls.build = job(cls.workflow, 'build-gost')

    def test_version_step_treats_context_as_data_and_rejects_bad_refs(self):
        section = job(self.workflow, 'check-version')
        match = re.search(r'(?ms)^      - name: Determine version and build strategy\n.*?^        run: \|\n(.*?)(?=^      - name:|\Z)', section)
        if match is None:
            self.fail('version workflow step not found')
        script = dedent(match.group(1))
        self.assertNotIn('${{', script)
        for name, version, expected in [
            ('normal', '1.2.3-rc1', True),
            ('double-dot', '1..2', False), ('trailing-dot', '1.2.', False),
            ('lock', '1.lock', False), ('newline', '1.2\nversion=evil', False),
            ('long', '1' * 129, False), ('command', '1$(touch PWNED)', False),
        ]:
            with self.subTest(name=name), tempfile.TemporaryDirectory() as temp:
                root = pathlib.Path(temp)
                output = root / 'output'
                env = dict(os.environ, EVENT_NAME='workflow_dispatch', REF_TYPE='branch',
                           REF_NAME='main', REQUESTED_VERSION=version,
                           REPOSITORY_OWNER='example', BRANCH_DEFAULT_VERSION='2.0.7-beta',
                           GITHUB_OUTPUT=str(output))
                p = subprocess.run(['bash', '-e', '-o', 'pipefail', '-c', script], cwd=root, env=env, capture_output=True, text=True)
                self.assertEqual(p.returncode == 0, expected, p.stdout + p.stderr)
                self.assertFalse((root / 'PWNED').exists())
                if expected:
                    self.assertIn('version=' + version + '\n', output.read_text())
                elif output.exists():
                    self.assertNotIn('should_build=true', output.read_text())

    def test_no_upx_or_extra_build_commands(self):
        self.assertNotRegex(self.workflow, r'(?i)\bupx\b')
        # Restrict the shell commands in this job to the two builds, the
        # offline regression check, and the checksum commands. This catches
        # a replacement executable downloader or post-build binary mutation.
        runs = re.findall(r'^        run: (.*)$', self.build, re.M)
        self.assertEqual(len(runs), 4, runs)
        self.assertIn("python3 tests/test_release_agent_workflow.py", runs)
        for arch in ('amd64', 'arm64'):
            self.assertIn(
                f'CGO_ENABLED=0 GOOS=linux GOARCH={arch} go build '
                f'-ldflags="-s -w -X main.version=${{{{ needs.check-version.outputs.version }}}}" '
                f'-o gost-{arch}', runs)
            self.assertIn(f'          sha256sum gost-{arch} > gost-{arch}.sha256', self.build)
        self.assertEqual(runs.count('|'), 1)
        self.assertRegex(
            self.build,
            r'(?m)^      - name: Generate SHA256 checksums\n'
            r'        working-directory: ./go-gost\n'
            r'        run: \|\n'
            r'          sha256sum gost-amd64 > gost-amd64\.sha256\n'
            r'          sha256sum gost-arm64 > gost-arm64\.sha256\n\n'
            r'      - name: Upload',
        )
        self.assertLess(self.build.index('-o gost-arm64'), self.build.index('sha256sum gost-amd64'))

    def test_artifacts_are_wired_through_release_and_image(self):
        image = job(self.workflow, 'build-agent-image')
        self.assertIn('pattern: gost-binary-*', image)
        self.assertIn('path: ./go-gost/docker', image)
        self.assertIn('merge-multiple: true', image)
        self.assertIn('--platform linux/amd64,linux/arm64', image)
        for arch in ('amd64', 'arm64'):
            for kind, suffix in (('binary', ''), ('checksum', '.sha256')):
                artifact = f'gost-{kind}-{arch}'
                path = f'gost-{arch}{suffix}'
                self.assertIn(f'name: {artifact}\n          path: ./go-gost/{path}', self.build)
                section = job(self.workflow, 'create-release')
                self.assertIn(f'name: {artifact}', section)
                self.assertIn(f'gh release upload "${{VERSION}}" ./artifacts/{path}\n', section)
            self.assertIn(f'mv ./artifacts/{arch}/gost-{arch} ./artifacts/gost-{arch}', job(self.workflow, 'create-release'))
        self.assertNotIn('update-release-gost:', self.workflow)
        self.assertNotIn('--clobber', self.workflow)

    def test_generated_release_assets(self):
        section = job(self.workflow, 'create-release')
        match = re.search(r'(?ms)^      - name: Prepare release files\n\s*\n        run: \|\n(.*?)(?=^      - name:|\Z)', section)
        if match is None:
            self.fail('workflow step not found')
        script = dedent(match.group(1))
        for source, replacement in {
            '${{ needs.check-version.outputs.version }}': '9.8.7-test',
            '${{ needs.check-version.outputs.image_owner }}': 'owner',
            '${{ github.repository }}': 'owner/repo',
            '${{ env.REGISTRY }}': 'ghcr.io',
        }.items():
            script = script.replace(source, replacement)
        self.assertNotIn('${{', script)
        with tempfile.TemporaryDirectory() as temp:
            root = pathlib.Path(temp)
            for name in ('install.sh', 'panel_install.sh', 'docker-compose-v4.yml', 'docker-compose-v6.yml'):
                shutil.copyfile(ROOT / name, root / name)
            for arch in ('amd64', 'arm64'):
                path = root / 'artifacts' / arch
                path.mkdir(parents=True)
                (path / f'gost-{arch}').write_text(f'fixture-{arch}')
                (root / 'artifacts' / f'gost-{arch}.sha256').write_text(f'checksum-{arch}')
            subprocess.run(['bash', '-e', '-o', 'pipefail', '-c', script], cwd=root, check=True)
            for arch in ('amd64', 'arm64'):
                self.assertEqual((root / 'artifacts' / f'gost-{arch}').read_text(), f'fixture-{arch}')
                self.assertEqual((root / 'artifacts' / f'gost-{arch}.sha256').read_text(), f'checksum-{arch}')
            for name in ('install.sh', 'panel_install.sh'):
                content = (root / 'artifacts' / name).read_text()
                self.assertRegex(content, r'(?m)^REPO="owner/repo"$')
                self.assertRegex(content, r'(?m)^PINNED_VERSION="9\.8\.7-test"$')
                subprocess.run(['bash', '-n', str(root / 'artifacts' / name)], check=True)
            for name in ('docker-compose-v4.yml', 'docker-compose-v6.yml'):
                content = (root / 'artifacts' / name).read_text()
                for component in ('backend', 'frontend'):
                    self.assertIn(f'image: ghcr.io/owner/flyx-panel-{component}:9.8.7-test', content)

    def test_create_release_uploads_do_not_replace_existing_assets(self):
        # Run the actual workflow shell with only a local fake gh in PATH.
        # The fake models gh's create collision and no-clobber upload behavior.
        section = job(self.workflow, 'create-release')
        match = re.search(r'(?ms)^      - name: Create Release\n.*?^        run: \|\n(.*?)(?=^      - name:|\Z)', section)
        if match is None:
            self.fail('workflow step not found')
        script = dedent(match.group(1))
        substitutions = {
            '${{ needs.check-version.outputs.version }}': '9.8.7-test',
            '${{ needs.check-version.outputs.image_owner }}': 'owner',
            '${{ github.repository }}': 'owner/repo',
            '${{ env.REGISTRY }}': 'example.invalid',
            '${{ github.sha }}': 'fixture-sha',
        }
        for source, replacement in substitutions.items():
            script = script.replace(source, replacement)
        self.assertNotIn('${{', script)
        names = ['gost-amd64', 'gost-arm64', 'gost-amd64.sha256', 'gost-arm64.sha256',
                 'install.sh', 'panel_install.sh', 'docker-compose-v4.yml', 'docker-compose-v6.yml']
        fake_gh = '''#!/usr/bin/env python3
import json, os, pathlib, sys
state_path = pathlib.Path(os.environ['FIXTURE_STATE'])
state = json.loads(state_path.read_text())
args = sys.argv[1:]
with open(os.environ['FIXTURE_LOG'], 'a') as log:
    log.write(json.dumps(args) + '\\n')
if args[:2] == ['release', 'create']:
    if state['exists']:
        sys.exit(1)
    state['exists'] = True
    if state.get('race'):
        state['assets'][state['race']] = 'old:' + state['race']
elif args[:2] == ['release', 'upload']:
    name = pathlib.Path(args[3]).name
    if name in state['assets'] and '--clobber' not in args:
        sys.exit(1)
    state['assets'][name] = pathlib.Path(args[3]).read_text()
else:
    sys.exit(2)
state_path.write_text(json.dumps(state))
'''
        with tempfile.TemporaryDirectory() as temp:
            root = pathlib.Path(temp)
            (root / 'bin').mkdir()
            (root / 'artifacts').mkdir()
            (root / '.github/scripts').mkdir(parents=True)
            (root / 'bin/gh').write_text(fake_gh)
            (root / 'bin/gh').chmod(0o755)
            notes = root / '.github/scripts/release-notes.sh'
            notes.write_text('#!/bin/sh\nprintf "fixture-notes\\n"\n')
            notes.chmod(0o755)
            for name in names:
                (root / 'artifacts' / name).write_text('new:' + name)
            state_path = root / 'state.json'
            log_path = root / 'gh.log'
            env = dict(os.environ, PATH=str(root / 'bin') + os.pathsep + os.environ['PATH'],
                       FIXTURE_STATE=str(state_path), FIXTURE_LOG=str(log_path))
            def run(state):
                state_path.write_text(json.dumps(state))
                log_path.write_text('')
                result = subprocess.run(['bash', '-e', '-o', 'pipefail', '-c', script], cwd=root,
                                        env=env, capture_output=True, text=True)
                return result, json.loads(state_path.read_text()), [json.loads(line) for line in log_path.read_text().splitlines()]
            result, state, calls = run({'exists': False, 'assets': {}})
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(state['assets'], {name: 'new:' + name for name in names})
            self.assertEqual(len(calls), 9)
            for collision in names:
                with self.subTest(collision=collision):
                    original = {collision: 'old:' + collision}
                    result, state, calls = run({'exists': True, 'assets': original})
                    self.assertNotEqual(result.returncode, 0)
                    self.assertEqual(state['assets'], original)
                    self.assertEqual(len(calls), 1)
                    self.assertEqual(calls[0][:2], ['release', 'create'])
            # A concurrent uploader may race after creation; upload must fail
            # without deleting the colliding asset and without continuing.
            for collision in names:
                with self.subTest(race=collision):
                    result, state, calls = run({'exists': False, 'assets': {}, 'race': collision})
                    self.assertNotEqual(result.returncode, 0)
                    index = names.index(collision)
                    expected = {name: 'new:' + name for name in names[:index]}
                    expected[collision] = 'old:' + collision
                    self.assertEqual(state['assets'], expected)
                    self.assertEqual(len(calls), index + 2)
                    self.assertEqual(calls[-1][:2], ['release', 'upload'])
                    self.assertEqual(pathlib.Path(calls[-1][3]).name, collision)


if __name__ == '__main__':
    unittest.main()
