"""Negative and positive checks for the fresh-input CI runner."""
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

RUNNER = Path(__file__).with_name('run-installer-fresh-ci.py')
MINIMUM = 10  # Independent contract: do not derive this from the runner.


def fixture(case='pass', count=MINIMUM):
    methods = '\n'.join(f' def test_{i:03}(self): pass' for i in range(count - (case != 'pass')))
    special = {
        'skip': " @unittest.skip('probe')\n def test_special(self): pass",
        'expected_failure': ' @unittest.expectedFailure\n def test_special(self): self.fail("probe")',
        'failure': ' def test_special(self): self.fail("probe failure")',
        'error': ' def test_special(self): raise RuntimeError("probe error")',
    }
    return 'import unittest\nclass T(unittest.TestCase):\n' + methods + '\n' + special.get(case, '') + '\n'


class FreshRunnerTests(unittest.TestCase):
    def run_fixture(self, source):
        with tempfile.TemporaryDirectory() as tmp:
            tests = Path(tmp) / 'tests'
            tests.mkdir()
            shutil.copyfile(RUNNER, tests / RUNNER.name)
            (tests / 'test_installer_fresh_inputs.py').write_text(source)
            package = tests / 'e2e'
            package.mkdir()
            (package / '__init__.py').write_text("raise RuntimeError('unrelated package imported')\n")
            return subprocess.run([sys.executable, str(tests / RUNNER.name)], cwd=tmp,
                                  capture_output=True, text=True)

    def test_success(self):
        for count in (MINIMUM, MINIMUM + 1):
            with self.subTest(count=count):
                result = self.run_fixture(fixture(count=count))
                self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
                self.assertIn(f'discovered={count}, run={count}, skipped=0', result.stdout)

    def test_zero(self):
        result = self.run_fixture('import unittest\n')
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('No installer fresh-input tests discovered', result.stderr)

    def test_shortened_suite_is_rejected(self):
        for count in (1, MINIMUM - 1):
            with self.subTest(count=count):
                result = self.run_fixture(fixture(count=count))
                self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
                self.assertIn('minimum', result.stderr)

    def test_skip(self):
        result = self.run_fixture(fixture('skip'))
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('discovered=10, run=10, skipped=1', result.stdout)

    def test_expected_failure_fails(self):
        result = self.run_fixture(fixture('expected_failure'))
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('expected_failures=1', result.stdout)

    def test_failure(self):
        result = self.run_fixture(fixture('failure'))
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('probe failure', result.stderr)

    def test_error(self):
        result = self.run_fixture(fixture('error'))
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('probe error', result.stderr)

    def test_mismatch(self):
        source = fixture() + '''\nclass Miscounted(unittest.TestSuite):
 def countTestCases(self): return 11
def load_tests(loader, tests, pattern): return Miscounted(tests)
'''
        result = self.run_fixture(source)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('discovered=11, run=10, skipped=0', result.stdout)

    def test_import_error(self):
        result = self.run_fixture("raise RuntimeError('probe import failure')\n")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('probe import failure', result.stderr)


if __name__ == '__main__':
    unittest.main(verbosity=2)
