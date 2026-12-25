#!/usr/bin/env python3
"""Fail closed when reviewed release cases are missing, repeated or skipped."""
import importlib.util
import sys
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
EXPECTED = {
    'test_release_agent_workflow.ReleaseAgentWorkflowTest.test_artifacts_are_wired_through_release_and_image',
    'test_release_agent_workflow.ReleaseAgentWorkflowTest.test_create_release_uploads_do_not_replace_existing_assets',
    'test_release_agent_workflow.ReleaseAgentWorkflowTest.test_generated_release_assets',
    'test_release_agent_workflow.ReleaseAgentWorkflowTest.test_no_upx_or_extra_build_commands',
    'test_release_agent_workflow.ReleaseAgentWorkflowTest.test_version_step_treats_context_as_data_and_rejects_bad_refs',
    'test_release_gate.ReleaseGateTest.test_frontend_runner_rejects_empty_skips_and_lost_cases',
    'test_release_gate.ReleaseGateTest.test_gate_graph_and_publication_paths',
    'test_release_gate.ReleaseGateTest.test_gated_suites_and_isolation',
    'test_release_gate.ReleaseGateTest.test_go_gate_rejects_command_and_control_flow_mutations',
    'test_release_gate.ReleaseGateTest.test_graph_rejects_bypasses',
    'test_release_gate.ReleaseGateTest.test_openrc_gate_rejects_shell_bypasses',
    'test_release_gate.ReleaseGateTest.test_preflight_and_every_publisher_reject_bypasses',
    'test_release_gate.ReleaseGateTest.test_preflight_script_release_context',
    'test_release_gate.ReleaseGateTest.test_python_gates_reject_command_and_control_flow_mutations',
    'test_release_gate.ReleaseGateTest.test_unknown_publisher_job_rejected',
    'test_release_gate.ReleaseGateTest.test_release_runner_rejects_missing_or_duplicate_cases',
}


def flatten(suite):
    for item in suite:
        if isinstance(item, unittest.TestSuite):
            yield from flatten(item)
        else:
            yield item.id()


def validate_cases(suite):
    actual = list(flatten(suite))
    if len(actual) != len(EXPECTED) or set(actual) != EXPECTED:
        raise ValueError('release test case manifest mismatch')


def main():
    loader = unittest.TestLoader()
    suite = unittest.TestSuite()
    for name in ('test_release_agent_workflow', 'test_release_gate'):
        spec = importlib.util.spec_from_file_location(name, ROOT / 'tests' / f'{name}.py')
        if spec is None or spec.loader is None:
            sys.exit(f'Cannot load {name}')
        module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)
        suite.addTests(loader.loadTestsFromModule(module))
    try:
        validate_cases(suite)
    except ValueError as exc:
        sys.exit(str(exc))
    expected = len(EXPECTED)
    result = unittest.TextTestRunner(verbosity=2).run(suite)
    print(f'Release workflow CI: discovered={expected}, run={result.testsRun}, skipped={len(result.skipped)}', flush=True)
    if not result.wasSuccessful() or result.skipped or result.testsRun != expected:
        sys.exit(1)


if __name__ == '__main__':
    main()
