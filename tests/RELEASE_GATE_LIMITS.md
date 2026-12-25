# Release publication gate: scope and limits

## Release context

Only version-tag pushes or manual runs on main in gsm8593/flyx may publish after the regression gate. A main branch push cannot publish. This is not a signing or provenance check.

OCI tags, including `latest`, remain mutable; external writers and TOCTOU races
are not solved. Separate image pushes, tag and
release creation, and uploads are not atomic; commit/tag identity, signatures,
provenance, runner/action trust and consumer verification remain unestablished.

The tag/manual image and release workflow runs installer regressions in an
isolated, network-disabled root container; tests source and generated pinned
installers in disposable network-disabled OpenRC containers; runs project and
agent identity checks; runs the frontend operation unit tests with a minimum
case count for each required suite; runs the branch CI backend and agent Go
build, vet, and test commands; and checks release artifact wiring and the
publication DAG. Publication jobs depend on the gate and successful binary
build. Skipped or insufficient frontend operation tests and skipped or zero
discovered Python regression tests fail the gate. The build images and
setup actions may download dependencies before offline tests start.

The structural regression test pins the complete reviewed installer, Go backend,
Go agent, frontend-operation and release-workflow regression jobs, plus the workflow
shell environment, to strict allowlists. It also rejects an unknown job name, and
its runner requires an exact reviewed set of test IDs with no duplicates or skips;
local negative controls exercise a new rogue job and a renamed or deleted case.
A job-name set is not a full semantic lock on the other jobs or their commands:
new write mechanisms inserted into an existing non-publishing job may be missed.
The check is not a general YAML parser and can be bypassed by unsupported YAML
shapes, modified test code, dependencies or other workflows. Workflow artifacts
and cache writes from build-gost still occur; the block applies to the enumerated
image/Release jobs only. The two Python job contracts are tested
against ignored failures, comments, conditional execution and premature exit.
The Go contracts cover setup, working directory, step order and every reviewed
command, including the agent's two module tests. Their default GitHub Actions
shell must retain fail-fast behavior; the legitimate gofmt diagnostic `||`
handler remains explicitly allowed. Adversarial mutations cover ignored failure,
commented commands, conditional steps and jobs, shell/environment changes,
early exits and injected commands. Even benign formatting or command changes
are rejected until each affected contract is reviewed and updated. This is not
a general-purpose shell or YAML semantic verifier and does not prove that Go
test cases actually execute without internal skips, or that referenced scripts,
third-party actions, dependencies, or runner infrastructure are trustworthy.

This gate is not the complete branch CI suite. It does not run rendered-browser
integration tests, a real-systemd lifecycle, the separate PostgreSQL contract
job, or a production deployment. Go tests may contain their own skips.
OpenRC is exercised in a disposable container, not a native host. Publishing
is not transactional: if a subsequent image push or release creation fails,
earlier published images may remain. A prior tag that triggered a run already
exists; the gate cannot prevent that tag from being created externally.

The check-version step receives event values through environment variables,
validates the version as an ASCII OCI tag and Git ref, and rejects lengths over
128 bytes. Offline tests execute that extracted shell with valid, malformed and
shell-metacharacter inputs. This is not a remote tag/release/registry conflict
check, nor does it bind a pre-existing tag to the intended commit.

Release assets are uploaded without replacement and the old branch-update job is
removed. An existing release causes creation to fail; an asset collision during
upload fails without deliberately replacing that asset. The offline test runs
the workflow's upload shell against a local fake `gh` modeling these behaviors,
not the GitHub API. Individual uploads can leave a visible partial release and
a retry of creation will fail; resolve such an incident manually with a new
version rather than overwriting old assets. OCI version and `latest` tags remain
mutable, and image pushes can already have happened before release creation
fails, including on a repeated version. This change does not migrate or repair
historical panel caches, protect against other writers, or make assets immutable
against deletion/replacement outside this workflow.

Binaries, images, checksums, scripts and releases remain unsigned and untrusted:
checksums from the same origin detect corruption but do not authenticate their
publisher. Passing this gate is not authorization for production rollout.
