# Testing

The local Mac is for editing and review only. **Do not run tests, builds, or
browser suites locally.** Instabox is already an isolated sandbox, so tests
run there directly. The OCI host is the user's own machine, so tests there run
inside Docker. The repository-level GitHub Actions setting remains disabled;
workflow files stay in the repo but are not the validation path. Tests follow
reviewed commits pushed to the public repository and fetched at an exact SHA.

## Pica test contract

`UPSTREAM.md` and the behavior reachable in Pica's release build are the
acceptance criteria, not Magpie's historical feature set. An unchecked `[ ]`
entry does not make its proposal implemented: this excludes tests for the
proposed behavior alone, not separately reachable behavior. A checked `[x]`
removal excludes tests for the removed
behavior; a checked item can justify a compatibility test only when it
explicitly says that compatibility is retained. A symbol or test helper left
in the tree without a reachable product path is not itself a product contract.

Keep an inherited test when it covers behavior reachable in Pica's release
build, or an explicitly retained compatibility/coexistence contract. Update
its assertions when Pica changes that behavior; remove tests that only cover a
removed or unreachable feature. Add Pica tests at the relevant API, data, or
UI boundary for new or changed behavior. Do not preserve an upstream
expectation just to keep it green, treat a passing inherited test as proof
that a Pica-specific change is covered, or duplicate an unchanged test under
a Pica name. Magpie-origin tests are useful when they still test Pica; their
origin alone is neither a reason to keep nor remove them.

For each inherited test, first verify that its production path is reachable in
the Pica release build. Keep reachable behavior and explicitly retained
compatibility contracts, update assertions when behavior changes, and remove
only tests whose feature or path was actually removed. An unchecked `[ ]`
item in `UPSTREAM.md` is a proposal, not permission to delete a test. Keep one
boundary test for each behavior instead of copying an unchanged Magpie test
under a second Pica name.

## Remote runners

The runner code and tested source are both tied to the same commit. Invoke a
runner only from a clean checkout whose `HEAD` equals the requested SHA. The
runner refuses tracked changes anywhere in the checkout and ignored files in
the runner context; OCI results also record the
runner SHA, source repository URL, and the Docker image ID read in the same
inspection as that SHA label.

The complete usage and safety contract are in
[`build/test/README.md`](../build/test/README.md). The main pieces are:

- [`build/test/run-host.sh`](../build/test/run-host.sh) — direct Instabox
  runner. It clones the public GitHub HTTPS repository at an exact
  40-character commit SHA, verifies the box marker, uses a fresh HOME, and
  keeps state, caches, and logs under `PICA_STATE_DIR` (default
  `/data/pica-test`). It passes an allowlisted test environment and installs
  Playwright into a per-run tools directory.
- [`build/test/run.sh`](../build/test/run.sh) — OCI host launcher; builds the
  Docker image, applies resource and isolation limits, and preserves logs and
  exit codes.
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

Instabox Free provides 4 vCPU / 8 GiB and one machine; an initial running
window is 120 minutes. Keep its persistent cache, state, and logs under
`/data`:

```sh
PICA_STATE_DIR=/data/pica-test \
PICA_LOG_DIR=/data/pica-test/runs \
PICA_CACHE_DIR=/data/pica-test/cache \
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
second engine pass. A 4c/22g OCI host is preferable for full/race runs;
`run.sh` keeps those tests inside a resource-limited Docker container. Leave
memory for the host and Docker, for example:

```sh
PICA_CPUS=4 PICA_MEMORY=18g PICA_PIDS_LIMIT=2048 \
  build/test/run.sh go "$SHA"
PICA_CPUS=4 PICA_MEMORY=18g PICA_RACE=1 \
  build/test/run.sh go-test "$SHA"
```

## OCI isolation contract

These limits apply to `run.sh` on OCI. Instabox already isolates the test
machine and uses `run-host.sh` directly.

- No `--privileged`, no host devices, no host sockets (including Docker), no
  host network or published ports, no host `HOME`, and no credentials or
  GitHub tokens.
- The container runs as non-root uid `10001` with all capabilities dropped and
  `no-new-privileges`; its `HOME`, `TMPDIR`, and cloned checkout are fresh for
  each run. The cache is a dedicated Docker volume (`pica-test-cache` by
  default), unless `PICA_CACHE_DIR` selects a host bind mount.
- Default limits are 4 CPUs, 6 GB memory with swap disabled, 2048 PIDs, and a
  1 GB `/dev/shm`; each is overridable through `PICA_*` variables.
- The combined `output.log`, per-step logs, `result.txt`, and `exit-code` are
  retained under `$PICA_LOG_DIR/<run-id>` (defaulting to
  `$PICA_STATE_DIR/runs`, where OCI's `PICA_STATE_DIR` defaults to
  `/var/tmp/pica-test`). `run.sh` exits with the container's exit code.
- A host lock keeps one full suite running at a time for each shared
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

Go checks use `-tags nogui`, so the desktop GUI (GTK/Wails) is not linked or
tested in this container. The browser regressions are headless Playwright
tests served from the repository's own assets and fixtures.
