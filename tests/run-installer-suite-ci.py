#!/usr/bin/env python3
"""Run one explicit installer suite and reject incomplete or skipped runs."""
import importlib.util
from pathlib import Path
import sys
import unittest

# Independent suite baselines. Keep contract tests in sync when changing them.
MINIMUMS = {
    'test_installer_reinstall.py': 20,
    'test_installer_update_runner.py': 9,
    'test_installer_fresh_runner.py': 9,
    'test_installer_suite_runner.py': 4,
}
if len(sys.argv) != 2 or sys.argv[1] not in MINIMUMS:
    sys.exit('Expected an explicitly allowed installer suite filename')
path = Path(__file__).resolve().with_name(sys.argv[1])
spec = importlib.util.spec_from_file_location(path.stem, path)
if spec is None or spec.loader is None:
    sys.exit(f'Cannot load installer suite from {path}')
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)
suite = unittest.defaultTestLoader.loadTestsFromModule(module)
expected = suite.countTestCases()
if not expected:
    sys.exit(f'No installer tests discovered in {path.name}')
if expected < MINIMUMS[path.name]:
    sys.exit(f'{path.name} below minimum: discovered={expected}, minimum={MINIMUMS[path.name]}')
result = unittest.TextTestRunner(verbosity=2).run(suite)
print(f'{path.name}: discovered={expected}, run={result.testsRun}, skipped={len(result.skipped)}, expected_failures={len(result.expectedFailures)}', flush=True)
if not result.wasSuccessful() or result.skipped or result.expectedFailures or result.testsRun != expected:
    sys.exit(1)
