#!/usr/bin/env python3
"""Run the update suite; reject shrinking, skips and incomplete runs."""
import importlib.util
from pathlib import Path
import sys
import unittest

# Loading this exact file avoids unittest discovery importing unrelated packages
# under tests/ (and their optional dependencies) while traversing directories.
path = Path(__file__).resolve().with_name('test_installer_update.py')
spec = importlib.util.spec_from_file_location('test_installer_update', path)
if spec is None or spec.loader is None:
    sys.exit(f'Cannot load installer update tests from {path}')
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)
suite = unittest.defaultTestLoader.loadTestsFromModule(module)
expected = suite.countTestCases()
if not expected:
    sys.exit('No installer update tests discovered')
# Explicit baseline; additions remain allowed. Update alongside contract tests.
if expected < 34:
    sys.exit(f'Installer update suite below minimum: discovered={expected}, minimum=34')
result = unittest.TextTestRunner(verbosity=2).run(suite)
print(f'Installer update CI: discovered={expected}, run={result.testsRun}, skipped={len(result.skipped)}, expected_failures={len(result.expectedFailures)}', flush=True)
if not result.wasSuccessful() or result.skipped or result.expectedFailures or result.testsRun != expected:
    sys.exit(1)
