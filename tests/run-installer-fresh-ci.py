#!/usr/bin/env python3
"""Run the fresh-input suite; reject shrinking, skips and incomplete runs."""
import importlib.util
from pathlib import Path
import sys
import unittest

path = Path(__file__).resolve().with_name('test_installer_fresh_inputs.py')
spec = importlib.util.spec_from_file_location('test_installer_fresh_inputs', path)
if spec is None or spec.loader is None:
    sys.exit(f'Cannot load installer fresh-input tests from {path}')
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)
suite = unittest.defaultTestLoader.loadTestsFromModule(module)
expected = suite.countTestCases()
if not expected:
    sys.exit('No installer fresh-input tests discovered')
# Explicit baseline; additions remain allowed. Update alongside contract tests.
if expected < 10:
    sys.exit(f'Installer fresh-input suite below minimum: discovered={expected}, minimum=10')
result = unittest.TextTestRunner(verbosity=2).run(suite)
print(f'Installer fresh-input CI: discovered={expected}, run={result.testsRun}, skipped={len(result.skipped)}, expected_failures={len(result.expectedFailures)}', flush=True)
if not result.wasSuccessful() or result.skipped or result.expectedFailures or result.testsRun != expected:
    sys.exit(1)
