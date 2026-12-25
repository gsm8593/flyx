"""Exercise the generic installer's CI no-skip gate on disposable suites."""
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

RUNNER = Path(__file__).with_name('run-installer-suite-ci.py')
# Independent contracts for every allowed suite, including gate self-tests.
MINIMUMS = {
    'test_installer_reinstall.py': 20,
    'test_installer_update_runner.py': 9,
    'test_installer_fresh_runner.py': 9,
    'test_installer_suite_runner.py': 4,
}


def fixture(count, case='pass'):
    methods = '\n'.join(f' def test_{i:03}(self): pass' for i in range(count - (case != 'pass')))
    special = {
        'skip': " @unittest.skip('probe')\n def test_special(self): pass",
        'expected_failure': ' @unittest.expectedFailure\n def test_special(self): self.fail()',
        'error': ' def test_special(self): raise RuntimeError("probe error")',
        'failure': ' def test_special(self): self.fail("probe failure")',
    }
    return 'import unittest\nclass T(unittest.TestCase):\n' + methods + '\n' + special.get(case, '') + '\n'


class InstallerSuiteRunnerTest(unittest.TestCase):
    def run_fixture(self, source, name='test_installer_reinstall.py'):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            shutil.copyfile(RUNNER, root / RUNNER.name)
            (root / name).write_text(source)
            package = root / 'e2e'
            package.mkdir()
            (package / '__init__.py').write_text("raise RuntimeError('unrelated import')\n")
            return subprocess.run([sys.executable, str(root / RUNNER.name), name],
                                  capture_output=True, text=True)

    def test_pass(self):
        for name, minimum in MINIMUMS.items():
            for count in (minimum, minimum + 1):
                with self.subTest(name=name, count=count):
                    r = self.run_fixture(fixture(count), name)
                    self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
                    self.assertIn(f'discovered={count}, run={count}, skipped=0, expected_failures=0', r.stdout)

    def test_shortened_suites_rejected(self):
        for name, minimum in MINIMUMS.items():
            for count in (1, minimum - 1):
                with self.subTest(name=name, count=count):
                    r = self.run_fixture(fixture(count), name)
                    self.assertNotEqual(r.returncode, 0, r.stdout + r.stderr)
                    self.assertIn('minimum', r.stderr)

    def test_zero_skip_expected_failure_error_and_failure_rejected(self):
        minimum = MINIMUMS['test_installer_reinstall.py']
        cases = [
            ('import unittest\n', 'No installer tests discovered'),
            (fixture(minimum, 'skip'), 'skipped=1'),
            (fixture(minimum, 'expected_failure'), 'expected_failures=1'),
            (fixture(minimum, 'error'), 'probe error'),
            (fixture(minimum, 'failure'), 'probe failure'),
            ("raise RuntimeError('probe import')\n", 'probe import'),
            (fixture(minimum) + '''\nclass Miscounted(unittest.TestSuite):
 def countTestCases(self): return 21
def load_tests(loader, tests, pattern): return Miscounted(tests)
''', 'discovered=21, run=20'),
        ]
        for source, expected in cases:
            with self.subTest(expected=expected):
                r = self.run_fixture(source)
                self.assertNotEqual(r.returncode, 0, r.stdout + r.stderr)
                self.assertIn(expected, r.stdout + r.stderr)

    def test_unapproved_module_rejected(self):
        r = self.run_fixture('import unittest\n', name='other.py')
        self.assertNotEqual(r.returncode, 0)
        self.assertIn('explicitly allowed', r.stderr)


if __name__ == '__main__':
    unittest.main(verbosity=2)
