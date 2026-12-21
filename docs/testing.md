# Testing

The local Mac is for editing and review only. **Do not run tests, builds, or
browser suites locally.** Instabox is already an isolated sandbox, so tests
run there directly. The OCI host is the user's own machine, so tests there run
inside Docker. The repository-level GitHub Actions setting remains disabled;
workflow files stay in the repo but are not the validation path. Tests follow
reviewed commits pushed to the public repository and fetched at an exact SHA.

Before a remote run, verify the repository setting rather than inferring it
from an empty run list:

```sh
gh api repos/roiding/Pica/actions/permissions --jq '.enabled'
```

The value must be `false`. Workflow files may remain present for later manual
use; this runner never enables or triggers them.

## Pica test contract

`UPSTREAM.md` records functionality intentionally removed from Pica's
Magpie base; it is not a complete feature specification. Current behavior
and compatibility contracts live in the owning subsystem references and in
the release-build paths they describe. A removed feature has no product test
contract unless another active path explicitly retains its compatibility. A
symbol or test helper left in the tree without a reachable product path is
not itself a product contract.

Keep an inherited test when it covers behavior reachable in Pica's release
build, or an explicitly retained compatibility/coexistence contract. Update
its assertions when Pica changes that behavior; remove tests that only cover a
removed or unreachable feature. Add Pica tests at the relevant API, data, or
UI boundary for new or changed behavior. Do not preserve an upstream
expectation just to keep it green, treat a passing inherited test as proof
that a Pica-specific change is covered, or duplicate an unchanged test under
a Pica name. Magpie-origin tests are useful when they still test Pica; their
origin alone is neither a reason to keep nor remove them.

## Remote runners

The runner code and tested source are both tied to the same commit. Invoke a
runner only from a clean checkout whose `HEAD` equals the requested SHA. The
runner refuses tracked changes anywhere in the checkout and ignored files in
the runner context. The tested tree is checked out from its commit object after
a shallow fetch, not read from the launcher's working directory. The OCI
launcher snapshots the verified `build/test` tree from that commit into a
private per-run build context, and the direct runner extracts `run-host.sh`
and `entrypoint.sh` from that commit into a private path, re-executes the
launcher snapshot, and invokes the entrypoint snapshot. This insulates those
files from later writes in the invoking checkout. The snapshots do not protect
the launcher process while it verifies the checkout and creates its snapshot:
the `run.sh` bootstrap precedes its build-context snapshot, and `run-host.sh`
cannot snapshot itself until it has verified `HEAD` and the clean tree. Start
either launcher from a clean, quiescent checkout and do not edit or replace it
while a launch is in progress.
The shared entrypoint sets `GIT_NO_REPLACE_OBJECTS=1` and invokes Git with
`--no-replace-objects`, so `refs/replace/*` cannot redirect its exact-SHA Git
operations. OCI results also record the
runner SHA, source repository URL, and the Docker image ID read in the same
inspection as that SHA label.
Handled interrupts stop the active build or test process group before cleanup.
Both launchers publish `result.txt` before `exit-code`; only the presence of
both files marks a complete result. SIGKILL cannot run cleanup, so an OCI run
may leave its container or build context for manual removal. OCI resource and
network isolation starts with the test container; the tested commit's
`Dockerfile` build steps run before those limits, so only trusted reviewed
commits belong on that host.

The complete usage and safety contract are in
[`build/test/README.md`](../build/test/README.md). The main pieces are:

- [`build/test/run-host.sh`](../build/test/run-host.sh) — direct Instabox
  runner. It clones the public GitHub HTTPS repository at an exact
  40-character commit SHA and its first parent, verifies the box marker, uses
  a fresh HOME, and keeps state and logs under `PICA_STATE_DIR` (default
  `/data/pica-test`), with caches at `PICA_CACHE_DIR` (default
  `/data/pica-test/cache`). It passes an allowlisted test environment, snapshots
  `entrypoint.sh` from the verified commit, and installs Playwright into a
  per-run tools directory.
- [`build/test/run.sh`](../build/test/run.sh) — OCI host launcher; builds the
  Docker image from a per-run Git snapshot of `build/test`, applies resource and
  isolation limits, and preserves logs and exit codes.
- [`build/test/Dockerfile`](../build/test/Dockerfile) and
  [`build/test/entrypoint.sh`](../build/test/entrypoint.sh) — shared Linux
  runner; both modes verify the fetched `HEAD` before running checks.
- [`build/test/package.json`](../build/test/package.json) and
  [`build/test/package-lock.json`](../build/test/package-lock.json) — lock
  Playwright `1.62.1`; the image installs Chromium and WebKit itself.

## Commands

Push the reviewed commit to the public repository first. Both runners require
a clean invocation checkout at that same SHA, then fetch and verify the exact
test source from GitHub. Run the first set inside Instabox; run the OCI
commands from the same clean checkout on the OCI host.

```sh
SHA=<exact-40-character-commit-sha>

build/test/run-host.sh go-vet "$SHA"             # Instabox direct
build/test/run-host.sh go-build "$SHA"
build/test/run-host.sh go-test "$SHA"
build/test/run-host.sh go "$SHA"                 # vet, build, test
build/test/run-host.sh guards "$SHA"
build/test/run-host.sh site "$SHA"
build/test/run-host.sh ui "$SHA"                 # Chromium then WebKit

build/test/run.sh go "$SHA"                      # OCI, isolated Docker
build/test/run.sh site "$SHA"
PICA_RACE=1 build/test/run.sh go-test "$SHA"      # OCI race run
build/test/run.sh ui "$SHA"                      # OCI browser suite
```

`go-vet` and `go-test` accept package paths after the SHA. `ui` accepts
repo-relative test files or directories after the SHA. UI defaults are
sequential engine passes, serial file execution (`PICA_UI_CONCURRENCY=1`), and
25 files per `node --test` batch (`PICA_UI_BATCH_SIZE=25`). The screenshot
baseline defaults to the tested commit's first parent; set `PICA_UI_BASE_SHA`
to an exact 40-character SHA to override it. A root commit must supply that
variable. UI tests never follow a moving `main` branch.

`go-test` and `go` accept the optional `PICA_GO_TEST_RUN` environment variable
as a bounded Go `-run` regular expression, for example
`PICA_GO_TEST_RUN='^TestForeignOwnerSeesClaudeEnvMagpieEndpoint$'`. The value
is passed as one argument and is never evaluated as shell syntax. Package
paths remain the only positional arguments; arbitrary Go flags are not
accepted.

`go` first runs `gofmt -l` on the `.go` files changed from the tested commit's
first parent; a root commit checks every tracked `.go` file. It fails if any
file is listed, and records an empty changed-file set without inventing a
format failure. After setup, a failed check does not skip the remaining Go
checks. Look at the final list of failed checks and their individual logs for
the same SHA. Separate `go-test` runs do not repeat the format check.

Instabox Free provides 4 vCPU / 8 GiB and one machine; an initial running
window is 120 minutes. Keep state and logs under `/data`; put caches under
`/var/tmp/pica-test-<uid>/cache` to use the larger root disk. The host runner
puts disposable compiler temporary files under `/var/tmp/pica-test-<uid>` too:

```sh
PICA_STATE_DIR=/data/pica-test \
PICA_LOG_DIR=/data/pica-test/runs \
PICA_CACHE_DIR="/var/tmp/pica-test-$(id -u)/cache" \
build/test/run-host.sh go "$SHA"
```

`PICA_CPUS` and `PICA_MEMORY` apply only to OCI Docker runs; Instabox has fixed
resources. Use `instabox ssh` or a background job for long commands rather
than `instabox exec`, which has a 600-second limit. Split the full UI suite
across explicit shards and separate runs:

```sh
PICA_STATE_DIR=/data/pica-test PICA_LOG_DIR=/data/pica-test/runs \
PICA_CACHE_DIR=/data/pica-test/cache \
PICA_UI_SHARD=1/20 PICA_BROWSER=chromium \
build/test/run-host.sh ui "$SHA"
```

`PICA_UI_SHARD=I/N` partitions the selected test-file list in stable,
lexicographically sorted order into round-robin shards. Use the same commit
SHA and shard count for every run; change `PICA_BROWSER` to `webkit` for the
second engine pass. A 4c/22g OCI host is preferable for full/race runs. That
is the host's capacity, not the container's limit: `run.sh` defaults to 4 CPUs
and 6 GiB, and a full run can raise the container to 18 GiB while leaving
roughly 4 GiB for the OCI host and Docker. Keep those tests inside the
resource-limited container and leave memory for the host, for example:

```sh
PICA_CPUS=4 PICA_MEMORY=18g PICA_PIDS_LIMIT=2048 \
  build/test/run.sh go "$SHA"
PICA_CPUS=4 PICA_MEMORY=18g PICA_RACE=1 \
  build/test/run.sh go-test "$SHA"
```

## OCI isolation contract

These limits apply to `run.sh` on OCI. Instabox already isolates the test
machine and uses `run-host.sh` directly on the remote box, not on the local
Mac.

The OCI launcher builds the image from the reviewed `build/test/Dockerfile` at
the requested commit. Docker build steps run before the test container starts,
so the final container's CPU, memory, PID, user, and network settings do not
constrain image build steps. A malicious Dockerfile can run arbitrary commands
as root in its build containers, use the builder's network and caches, and
consume host resources. Before `docker build`, the launcher clears Docker's
standard proxy variables (`HTTP_PROXY`, `HTTPS_PROXY`, `FTP_PROXY`, `ALL_PROXY`,
`NO_PROXY`, and their lowercase forms), so host proxy credentials are not
passed into build steps as predefined build arguments. Docker build steps are
not Docker-isolated; they still run on the OCI host as a trusted build phase
before the resource-limited test container starts. Only trusted, reviewed
commits belong on the OCI host.

- No `--privileged`, no host devices, no host sockets (including Docker), no
  host network or published ports, no host `HOME`, and no credentials or
  GitHub tokens.
- The container runs as non-root uid `10001` with all capabilities dropped and
  `no-new-privileges`; its `HOME`, `TMPDIR`, and cloned checkout are fresh for
  each run. The cache is a dedicated Docker volume (`pica-test-cache` by
  default), unless `PICA_CACHE_DIR` selects a host bind mount. A bind mount
  must be a dedicated path: no symlink, broad host directory, world-writable
  directory or parent, untrusted owner, or existing non-cache content, and no
  run HOME, checkout, state or logs inside it.
- Default limits are 4 CPUs, 6 GB memory with swap disabled, 2048 PIDs, and a
  1 GB `/dev/shm`; each is overridable through `PICA_*` variables.
- The combined `output.log`, per-step logs, `result.txt`, and `exit-code` are
  retained under `$PICA_LOG_DIR/<run-id>` (defaulting to
  `$PICA_STATE_DIR/runs`, where OCI's `PICA_STATE_DIR` defaults to
  `/var/tmp/pica-test`). `run.sh` exits with the container's exit code.
  Handled SIGINT, SIGHUP, SIGTERM, and EXIT paths also write `result.txt` and
  `exit-code` once, using the signal's conventional exit code when interrupted.
  Both launchers publish private temporary files in the order `result.txt`,
  then `exit-code`; only the second file marks a complete result. The direct
  runner checks that neither destination exists and sets its `result_written`
  guard only after both renames succeed.
- Both launchers' `result.txt` records applicable replay settings: race and Go
  timeout, `PICA_GO_TEST_RUN`, and cache for Go test modes, or UI browser,
  baseline, shard, batching, concurrency, timeout and reporter. OCI also records
  its resource limits and image ID. The direct runner derives an unset UI
  baseline from the tested commit's first parent, or records `none` for a root
  commit. Both also record `scope=full` for the mode's complete default target
  set, `scope=targets` when Go or UI paths are given, or `scope=shard` for a
  sharded UI run without explicit paths, plus `target_count` and shell-quoted
  `target_1`, `target_2`, ... entries for explicit positional paths. The scope
  records target selection only; `browser`, `ui_shard` and `go_test_run`
  remain separate replay fields. These are replay settings, not secrets.
- The runners do not enforce network egress isolation: OCI uses a default
  bridge network with outbound access and no allowlist. Instabox is an external
  sandbox, not one whose CPU, memory, PID or network policy these scripts
  enforce; `run-host.sh` applies its cache, HOME, temp and cleanup checks, while
  Instabox Free's 4 vCPU / 8 GiB and network policy remain external constraints.
- Both launchers require `flock` before starting and fail if it is unavailable;
  the host lock keeps one full suite running at a time for each shared
  `PICA_STATE_DIR`.
- The runner is invoked manually; it does not use or trigger a workflow or
  Makefile target. It never changes Actions settings, commits, pushes, or
  creates branches. Product workflow-file changes are separate from this
  runner.

## Toolchain notes

The image pins Go `1.27.5` with `GOTOOLCHAIN=local`; the current `go.mod`
declares `go 1.26.8`, so the pinned toolchain satisfies it. Node `24.24.0`
(Node 24 LTS) and Bun `1.4.2` (matching CI's `bun-version: 1.4.2`) supply the
browser and plugin runtimes. Playwright `1.62.1` is locked by
`build/test/package.json` and `build/test/package-lock.json`, with Chromium
and WebKit baked into the image.

Go checks use `-tags nogui`, so the desktop GUI (GTK/Wails) and non-Linux
native behavior are not built or tested here; this is an explicit acceptance
boundary of the current runner, not covered by its Go modes. The browser
regressions are headless Playwright tests served from the repository's own
assets and fixtures.

## Retrieving remote results

Treat a run as complete only when both `result.txt` and `exit-code` exist. Pull
the whole run directory, including `output.log` and step logs, so a failure can
be reproduced from the recorded SHA and settings:

```sh
# Instabox: use the run directory printed by the runner.
instabox pull pica-tests /data/pica-test/runs/<run-id> ./artifacts/pica/<run-id>

# OCI: the run directory is already on the OCI host. Copy it to this machine
# over the host's normal SSH path when an audit artifact is needed.
scp -r <oci-host>:/var/tmp/pica-test/runs/<run-id> ./artifacts/pica/<run-id>
```

Do not copy only `output.log`: `result.txt` identifies the tested and runner
SHAs, while `exit-code` is the completion marker and exact process result.
