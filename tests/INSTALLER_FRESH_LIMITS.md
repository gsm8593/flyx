# Fresh installer safety limits

Fresh install reserves the installation directory with an exclusive `mkdir` after
preflight; any existing file, directory, or symlink causes failure. Partial
installations are deliberately retained on failure for manual inspection; the
script does not automatically remove a directory it reserved. The selected
service file is published with an exclusive hard link, without opening an
existing destination (including a FIFO or dangling symlink), so a target
appearing after preflight is not intentionally overwritten and the service is not started if
creation fails. Package installation and other actions may already have occurred
before a service-file collision. A failed start is not proof that no process ran.
The systemd lookup path reported by `systemd-analyze unit-paths` must be
available; existing unit-specific, dash-prefix or type-wide service drop-in
directories (including empty directories and dangling links) cause refusal.
After daemon-reload, the loaded unit's fragment, names, drop-ins and reload
status are checked again before enable/start. This is deliberately conservative:
even a harmless type-wide drop-in causes refusal.

OpenRC automatic fresh install is refused: listing service scripts cannot prove
that an orphaned service is not running. Bash must already be installed; the
POSIX bootstrap does not use apk, sudo or doas. A manually prepared Bash does
not override the OpenRC refusal. These are intentional compatibility limits.

Systemd queries are snapshots, not a lock: another process may load/start or
modify a service after preflight. Exclusive directory creation only arbitrates
writers that respect the directory reservation. This script does not protect
against privileged concurrent writers, a replaced path or parent, unsafe
ancestors/ACLs, malicious mounts, or other tools that ignore the reservation.
Use only trusted paths, mounts and administrators, and avoid concurrent service
or installer operations. It is not a crash-safe transaction or a production
rollout approval. Fresh install directly downloads an unauthenticated binary and
does not run it for a version probe, but will run it when starting the service;
the operator must independently authenticate it. This change provides no
signature verification or authenticated installation mechanism.

Address and secret must be nonempty valid UTF-8 without C0, DEL or C1 control
characters. `iconv` must support UTF-8 to UTF-32BE; absence or conversion
failure rejects even ASCII, before directory creation, downloads, package changes
or service operations. Quotes, backslashes and other valid Unicode are JSON
escaped/preserved. Bash arguments cannot represent NUL, and Bash `read` skips
NUL bytes; the script cannot detect or preserve them. Do not pass secrets via
command-line arguments on multi-user systems: process listings may expose them.
Interactive secret input suppresses terminal echo. Validation does not check that
the address is reachable or that credentials are accepted.

Fresh binary downloads are limited to 128 MiB, a 15-second connection timeout,
120-second total timeout and 10 redirects. A file-size resource limit also caps
writes when Content-Length is absent or curl is older; the final result must be
a nonempty regular, non-symlink file no larger than the limit. Partial files
remain for manual inspection. Latest-release discovery is separately bounded by
time, redirects and limited output, but metadata is not publisher-authenticated.
These resource limits and HTTPS do not authenticate the publisher. A service
manager reporting active is not a test of panel connection, sustained health,
or traffic; operators must verify those independently.

## Interactive uninstall safety limits

The menu uninstall accepts only an exact current installer-generated systemd
unit and its expected fragment, effective ExecStart, sole unit name, no drop-in
paths, no pending reload and `KillMode=control-group`. Paths must be root-owned,
non-symlinked, safe-mode local paths with minimal ACLs (`getfacl` required).
Only the binary, config.json, gost.json and an optional device.id may exist in
the install directory; any other data, missing required file, mountpoint,
old/custom layout or lookup error causes refusal. The two TLS implementations
write `device.id` relative to the working directory, normally as a 16-character
identifier with mode 0644; a pre-existing nonempty value can be reused. It is
accepted only when a root-owned, single-link regular file with safe mode and
minimal ACLs, checked independently at preflight, after stop and disable, and
again immediately before deletion. Explicit confirmation warns that the ID and
configuration will be deleted; if uninstall reaches that deletion, the ID is
removed. A later installation may generate a new ID if one is not retained or
restored. Its value influences generated TLS disguise attributes, so save it securely
beforehand if continuity matters; the script does not back it up. File name,
metadata and mode are not proof of provenance, and content is not validated.
OpenRC automatic uninstall is refused. These conservative rules can reject
ordinary installations with downloaded kernels, traffic spool data or update
backups. In particular, `traffic-*.json` in the agent working directory can
contain pending, buffered or retry traffic, and `*.rejected-*.json` can preserve
quarantined batches. Their presence in the installation directory blocks menu
uninstall. Reconcile usage with
the original panel and preserve the files and relevant context consistently
before deciding how to handle unresolved reports; protect configuration and
secrets. Do not casually delete or move them to bypass the check, or blindly
replay them and risk double billing. Neither a receipt nor a file's presence
alone proves all data was safely accounted for. If the status is uncertain,
defer uninstall. Exact unit content and root ownership are
evidence of the supported layout, not provenance or proof that a privileged
administrator did not copy or alter it.

The script accepts only a complete known `ExecStart` record, including systemd's observed clean-exit
`status=0` form. Unsupported or ambiguous output still causes refusal. The
manager must report a running service with the expected cgroup or a clean
inactive/dead service with zero MainPID and no ControlGroup. After a successful
stop these conditions and the layout are checked again; an uncertain stop leaves
files and the service definition intact. Disable, service deletion, reload and
individual file deletion failures return nonzero and may leave a partial state;
there is no transaction or rollback. Checks are snapshots, not locks, and do not
control privileged concurrent writers, external services, independently started
or escaped processes, mutable trusted backing mounts, or crash/power loss. Avoid
concurrent service operations and inspect partial failures manually. This is not
proof of safe production use, or protection for panel-initiated uninstall.

The menu's allowlist does not protect panel-initiated uninstall, which is a
separate path: a native agent may recursively remove its installation directory,
while a container agent may recursively clear its data directory. Either can
remove the spool, quarantined batches, device ID and other state. Older agents
cannot be assumed to have these protections. Reconcile and preserve data before
requesting remote uninstall or deleting the panel's server record; an
acknowledgement is not proof cleanup finished.

`test_installer_reinstall.py` uses mock service managers for deterministic
collision tests, not evidence of real service state. The isolated Alpine fixture
verifies the fresh-install refusal, then bypasses only that fresh preflight to
exercise a test-owned OpenRC service's install, restart and update. It invokes
the unmodified uninstall logic on the running service and checks the explicit
refusal, no OpenRC calls, unchanged service/resources and the same live process.
Teardown then directly stops and removes only the unique test-owned service and
files inside the disposable container; it is not an installer uninstall. Neither
the fresh-preflight bypass nor fixture teardown demonstrates product support for
OpenRC automatic fresh installation or uninstall.
