"""Regression tests for the isolated installer-update CI runner."""
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

RUNNER = Path(__file__).with_name('run-installer-update-ci.py')
MINIMUM = 34  # Independent contract, not read from the runner.


def fixture(case='pass', count=MINIMUM):
    methods = '\n'.join(f' def test_{i:03}(self): pass' for i in range(count - (case != 'pass')))
    special = {
        'skip': " @unittest.skip('probe')\n def test_special(self): pass",
        'expected_failure': ' @unittest.expectedFailure\n def test_special(self): self.fail("probe")',
        'failure': ' def test_special(self): self.fail("probe failure")',
        'error': ' def test_special(self): raise RuntimeError("probe error")',
    }
    return 'import unittest\nclass T(unittest.TestCase):\n' + methods + '\n' + special.get(case, '') + '\n'


class InstallerUpdateRunnerTest(unittest.TestCase):
    def run_fixture(self, source):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            tests = root / 'tests'
            tests.mkdir()
            shutil.copyfile(RUNNER, tests / RUNNER.name)
            (tests / 'test_installer_update.py').write_text(source)
            package = tests / 'e2e'
            package.mkdir()
            (package / '__init__.py').write_text("raise RuntimeError('unrelated package imported')\n")
            return subprocess.run([sys.executable, str(tests / RUNNER.name)], cwd=root,
                                  capture_output=True, text=True)

    def test_success_and_unrelated_packages_not_imported(self):
        for count in (MINIMUM, MINIMUM + 1):
            with self.subTest(count=count):
                result = self.run_fixture(fixture(count=count))
                self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
                self.assertIn(f'discovered={count}, run={count}, skipped=0', result.stdout)

    def test_empty_suite_fails(self):
        result = self.run_fixture('import unittest\n')
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('No installer update tests discovered', result.stderr)

    def test_shortened_suite_is_rejected(self):
        for count in (1, MINIMUM - 1):
            with self.subTest(count=count):
                result = self.run_fixture(fixture(count=count))
                self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
                self.assertIn('minimum', result.stderr)

    def test_skip_fails(self):
        result = self.run_fixture(fixture('skip'))
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('discovered=34, run=34, skipped=1', result.stdout)

    def test_expected_failure_fails(self):
        result = self.run_fixture(fixture('expected_failure'))
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('expected_failures=1', result.stdout)

    def test_failure_fails(self):
        result = self.run_fixture(fixture('failure'))
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('probe failure', result.stderr)

    def test_error_fails(self):
        result = self.run_fixture(fixture('error'))
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('probe error', result.stderr)

    def test_run_count_mismatch_fails(self):
        source = fixture() + '''\nclass Miscounted(unittest.TestSuite):
 def countTestCases(self): return 35
def load_tests(loader, tests, pattern): return Miscounted(tests)
'''
        result = self.run_fixture(source)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('discovered=35, run=34, skipped=0', result.stdout)

    def test_import_error_fails(self):
        result = self.run_fixture("raise RuntimeError('probe import failure')\n")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('probe import failure', result.stderr)


if __name__ == '__main__':
    unittest.main(verbosity=2)
