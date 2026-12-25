#!/usr/bin/env python3
"""Run each required Node suite separately; reject missing, skipped or lost tests."""
import re
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
SUITES = {
    'src/pages/inbound/kernel-pending.test.ts': 2,
    'src/pages/node/operation-results.test.ts': 6,
    'src/pages/node/operation-scope.test.ts': 5,
    'src/pages/node/operation-store.test.ts': 9,
}


def run_suite(path, minimum, cwd):
    result = subprocess.run(['node', '--test', '--test-reporter=tap', str(path)], cwd=cwd,
                            text=True, stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
    print(result.stdout, end='', flush=True)
    summaries = {}
    for key in ('tests', 'pass', 'fail', 'cancelled', 'skipped', 'todo'):
        matches = re.findall(rf'^# {key} (\d+)$', result.stdout, re.MULTILINE)
        if len(matches) != 1:
            raise ValueError(f'{path}: missing or repeated {key} summary')
        summaries[key] = int(matches[0])
    if (result.returncode or summaries['tests'] < minimum or
            summaries['pass'] != summaries['tests'] or
            any(summaries[key] for key in ('fail', 'cancelled', 'skipped', 'todo'))):
        raise ValueError(f'{path}: failed required minimum {minimum}: {summaries}')


def main():
    for path, minimum in SUITES.items():
        run_suite(path, minimum, ROOT / 'vite-frontend')
    print(f'Frontend operation gate: {len(SUITES)} suites passed with required case counts')


if __name__ == '__main__':
    try:
        main()
    except ValueError as exc:
        sys.exit(str(exc))
