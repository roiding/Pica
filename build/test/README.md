# Pica remote test container

`build/test/` holds reusable remote Linux runners for Pica's heavy checks.
They are **remote-only**: the local Mac is for code edits/review only; do not
run tests, builds, or browser suites there. Instabox is already an isolated
sandbox and uses `run-host.sh` directly, without Docker-in-Docker. The OCI
host is the user's own machine and uses `run.sh` to isolate tests in Docker.
Both runners refuse non-Linux hosts and do not enable GitHub Actions or change
the commit/branch state.

The runner code and tested source must use the same exact commit SHA. Both
launchers require a clean checkout whose `HEAD` is the requested
40-character SHA, then fetch that SHA from a public GitHub HTTPS URL and
verify the cloned `HEAD`. Both reject tracked changes anywhere in the
checkout; ignored untracked files are rejected only under the runner context.
The tested tree is checked out from its commit object after a shallow fetch,
not read from the launcher's working directory. The OCI launcher archives the
verified `build/test` tree from that commit into a private per-run build
context, and the direct runner extracts `run-host.sh` and `entrypoint.sh` from
the same commit into a private path before re-executing the launcher snapshot.
Those snapshots isolate the runner context, launcher and invoked entrypoint
from later writes in the invoking checkout. They do not protect the launcher
process while it verifies the checkout and creates its own snapshot: the
`run.sh` bootstrap precedes its build-context snapshot, and `run-host.sh` cannot
snapshot itself until it has verified `HEAD` and the clean tree. Start either
launcher from a clean, quiescent checkout and do not edit or replace it while a
launch is in progress. In both modes the shared entrypoint
sets `GIT_NO_REPLACE_OBJECTS=1` and invokes Git with `--no-replace-objects`, so
replacement refs cannot redirect exact-SHA Git operations.
Both results record the runner SHA and source URL;
the OCI image carries the runner SHA as a label, and OCI results record the
immutable image ID read in the same inspection as that label. The direct runner
additionally
refuses to run unless `/etc/instabox/identity` exists, so it cannot silently
be used as an unisolated Linux-host runner. The OCI container receives no
credentials or tokens. The direct Instabox runner uses an allowlisted
environment, per-run HOME, Playwright CLI and browser directory; it clears Git
configuration sources, tokens and SSH agent variables. It does not invoke
`sudo`: the Instabox sandbox already trusts commands run inside it, so browser
system dependencies are expected to be present there. The sandbox itself has
no host-Mac access.

Push the reviewed commit to the public repository before testing. Each runner
fetches that exact SHA, never a moving branch or the local working tree.

## Quick start

The Instabox sandbox has the direct runner and does not need Docker. The OCI
host needs Docker Engine plus a checkout containing `build/test/`; the tested
tree is cloned inside the container.

```sh
# Exact SHA, never a branch or tag.
SHA=$(git rev-parse HEAD)

build/test/run-host.sh go-vet "$SHA"             # Instabox sandbox
build/test/run-host.sh go-build "$SHA"
build/test/run-host.sh go-test "$SHA"
build/test/run-host.sh go "$SHA"
build/test/run-host.sh guards "$SHA"
build/test/run-host.sh site "$SHA"
build/test/run-host.sh ui "$SHA"

build/test/run.sh go "$SHA"                      # OCI, isolated Docker
build/test/run.sh site "$SHA"

# Optional race detector (whole default package set, or pass packages after SHA).
PICA_RACE=1 build/test/run.sh go-test "$SHA" ./internal/gateway/

# Optional precise selection inside the selected package.
PICA_GO_TEST_RUN='^TestForeignOwnerSeesClaudeEnvMagpieEndpoint$' \
  build/test/run-host.sh go-test "$SHA" ./internal/agent/

# Everything in the Go mode, in order: vet, build, test.
build/test/run.sh go "$SHA"

# Source guards that need no browser.
build/test/run.sh guards "$SHA"

# GUI Playwright suite: Chromium then WebKit, 25 files per batch, serial.
# Defaults to the exact tested commit's first parent as the screenshot baseline.
build/test/run.sh ui "$SHA"

# One engine and a few files.
PICA_BROWSER=chromium build/test/run.sh ui "$SHA" \
  internal/gui/tests/click-scroll.test.cjs \
  internal/gui/tests/nav-timeout.test.cjs

# A repeatable Instabox shard for a large UI suite (run per engine).
PICA_UI_SHARD=1/20 PICA_BROWSER=chromium build/test/run-host.sh ui "$SHA"
```

`run.sh` builds the image from a private per-run snapshot of `build/test` at the
verified SHA on every invocation. Docker's layer cache avoids reinstalling
pinned dependencies when that snapshot is unchanged. The launcher clears host
`GIT_*` overrides before verifying the whole tracked checkout, checks ignored
files only in the runner context, reads the image ID and runner SHA label in
one inspection, and invokes that immutable image ID, not the mutable tag.

## Modes

| Mode | What it runs |
| --- | --- |
| `go-vet` | `go vet -tags nogui ./...`, or the package paths after `<sha>`. |
| `go-build` | `CGO_ENABLED=0 go build -trimpath -tags "nogui grpcnotrace" -ldflags "-s -w -X main.version=dev"` for the root CLI, matching `make cli`'s tags. |
| `go-test` | `go test -tags nogui -count=1 -timeout 30m ./...`, or the package paths after `<sha>`. `PICA_GO_TEST_RUN` selects tests with Go's `-run`; `PICA_RACE=1` adds `-race`. |
| `go` | `gofmt -l` on the `.go` files changed from the tested commit's first parent (or every `.go` file for a root commit), then `go-vet`, `go-build`, then `go-test`. Reports all failed checks together and exits nonzero if any failed. An empty changed-file set is recorded as such. |
| `guards` | The three no-browser GUI source guards: `nav-timeout`, `i18n-keys`, `i18n-en-no-cjk`. |
| `site` | Installs dependencies from `site/package-lock.json`, syntax-checks the installer, regenerates documentation indexes and fails if checked-in generated files drift, then runs `node --test site/*.test.mjs`. |
| `ui` | `internal/gui/tests/*.test.cjs` (or the repo-relative files/directories after `<sha>`) through `node --test`. |

### UI engine, batching and concurrency

- `PICA_BROWSER=both` (default) runs a Chromium pass and then a WebKit pass,
  sequentially. `chromium` or `webkit` runs one pass. Each pass sets `BROWSER`
  for the test files.
- `PICA_UI_BATCH_SIZE=25` (default) runs 25 test files per `node --test`
  process. Set `0` to run all selected files in one process.
- `PICA_UI_CONCURRENCY=1` (default) runs one file at a time within each batch.
  Raise it only when the host has memory to spare; the default is deliberately
  serial.
- `PICA_UI_TIMEOUT_MS=1800000` and `--test-force-exit` bound hung tests.
  `PICA_UI_REPORTER=dot` keeps full-suite logs compact; use
  `spec` for verbose output.
- All batches are attempted even when one fails, so a run reports every red
  batch. The final exit code is the last failing batch's code (or `0`).
- `PICA_UI_SHARD=I/N` selects a stable 1-based round-robin shard of the
  selected test-file list. Use the same SHA and `N` for every shard.
- A batch log is written to the run's `logs/ui-<engine>-<batch>.log`
  directory; inside the OCI container, that directory is `/logs`.
- `mobile-web.test.cjs` uses an immutable screenshot baseline: the first parent
  of the tested SHA by default, or `PICA_UI_BASE_SHA` when explicitly supplied.
  A root commit has no implicit baseline and must set `PICA_UI_BASE_SHA`; the
  runner never fetches or follows a moving `main` branch.

Example engine/width/language narrowing:

```sh
PICA_BROWSER=webkit PICA_UI_BATCH_SIZE=1 PICA_UI_CONCURRENCY=1 \
  build/test/run.sh ui "$SHA" internal/gui/tests/label-ink.test.cjs
```

## Isolation and limits

`run.sh` always invokes Docker with:

- no `--privileged`, no host devices, no host sockets (never
  `/var/run/docker.sock`), no published ports, no host network, and no host
  `HOME`;
- `--cap-drop=ALL`, `--security-opt=no-new-privileges:true`, and a non-root
  container user (`10001:10001`); its supplementary host group grants access
  to the dedicated log bind mount and, when configured, the cache bind mount.
  Docker applies that group to the whole container, so keep both bind mounts
  dedicated to test data;
- a default bridge network with outbound access and no egress allowlist;
- an `--init` container with a fresh `HOME`, `TMPDIR`, and checkout; `/logs` is
  a `2730` setgid host bind mount, while the run directory and `output.log`
  stay private to the launching user; `/cache` uses the default Docker named
  volume or the explicit `PICA_CACHE_DIR` host bind mount;
- resource limits: `--cpus=4`, `--memory=6g` with swap disabled,
  `--pids-limit=2048`, and `--shm-size=1g`;
- an explicit environment allowlist. Host environment variables such as
  tokens, proxies, or SSH agent variables are not forwarded.

The OCI launcher builds the image from the reviewed `build/test/Dockerfile` at
the requested commit. Docker build steps run before the test container starts,
so the final container's CPU, memory, PID, user, and network settings do not
constrain image build steps. The runtime isolation listed above does not sandbox
`Dockerfile` build steps: a malicious Dockerfile can run arbitrary commands as
root in its build containers, use the builder's network and caches, and consume
host resources. `run.sh` clears Docker's predefined proxy variables
(`HTTP_PROXY`, `HTTPS_PROXY`, `FTP_PROXY`, `ALL_PROXY`, `NO_PROXY`, and their
lowercase forms) before `docker build`, so proxy credentials in the host
environment are not passed into build steps. Docker build steps are not
Docker-isolated; they remain a trusted build phase on the OCI host before the
resource-limited test container starts. Only run commits whose runner and
Dockerfile you trust and have reviewed.

The launcher removes its stopped container explicitly. It does not combine
detached mode with `--rm`, because automatic removal can race container-ID,
log, and wait handling and lose the container's exit code. The container is
labelled with `org.pica.managed=true` and its run ID. A handled SIGINT, SIGHUP,
or SIGTERM stops the active build or container before cleaning up; SIGKILL
cannot be handled. After a SIGKILL, use `${run_dir}/container.cid` (or the two
labels) to stop and remove any remaining container. If the launcher died during
an image build, first wait for or stop the surviving `docker build` process.
Then remove `${run_dir}/.runner`; the launcher does not reclaim these on its
next run.

Both launchers require `flock` and fail before starting if it is missing; the
launcher serializes runs on the host so two full suites do not share the
machine or cache. The default cache volume is independent of the Mac and host
home; remove it with
`docker volume rm pica-test-cache` when idle to start cold. Setting
`PICA_CACHE_DIR` replaces that volume with a host bind mount, and the two
settings cannot be combined. A bind-mounted cache must be a dedicated directory:
the launcher rejects a symlink, a broad host directory, a world-writable
directory or parent, a non-root/non-launcher/non-container owner, or one that
already holds anything besides `go-build/`, `go-mod/` and `npm/`. On first use
it writes `.pica-test-cache` as the dedicated-directory marker. The cache may
contain only those cache entries; it must not contain the run's HOME, checkout,
state or logs. The world-writable rejection prevents an unrelated local user
from planting cache entries that the test process then trusts.

`run-host.sh` is only for the already-isolated Instabox sandbox. It does not
use Docker. It fetches the SHA to a temporary checkout, gives it a fresh HOME
and an allowlisted environment, keeps Go/npm caches, state, and logs under
`PICA_STATE_DIR` (default `/data/pica-test`), unless `PICA_CACHE_DIR` selects
another cache path. It keeps per-run compiler temporary files under
`$PICA_STATE_DIR/tmp` (normally `/data/pica-test/tmp`) on the persistent data
disk, beside the Instabox state and cache. It checks that the resolved run log
directory does not overlap the per-run HOME, work, or temporary directory
before removing any of them, so cleanup cannot delete the run's result. The
root disk is fixed at 16 GiB and is left for the OS and installed tools. It
removes the checkout,
temporary files, per-run Playwright CLI and browsers on normal exit and handled
interrupts, after stopping the entrypoint's process group. SIGKILL cannot be
handled, so it may leave the run's work, HOME, temporary directory, or launcher
snapshot behind. In UI mode it installs the pinned Playwright package and both
browsers anew. It does not use `sudo`; the sandbox image must already supply
their system dependencies.

The Instabox sandbox is treated as already isolated, not as a network or
resource-isolation boundary enforced by these scripts. The direct runner
applies the environment, cache, HOME, temporary-root and cleanup checks above,
but it does not add a network egress allowlist, CPU, memory or PID limit:
Instabox Free's fixed 4 vCPU / 8 GiB and the sandbox's own network policy are
external constraints. The OCI container's bridge network also has outbound
access without an egress allowlist; these runners do not claim one.

The default state roots (`/var/tmp/pica-test` on OCI and `/data/pica-test` on
Instabox) must belong to the invoking user. Both launchers reject an existing
root with another owner instead of using a predictable path someone else made.

The runner keeps `TMPDIR` and `GOTMPDIR` on the same short per-run directory
under its state root.
Tests that start their own binary validate that its temporary HOME is within
the package's temp root, and Unix sockets have a platform path-length limit;
separating or lengthening Go's temp root breaks those checks.

## Logs and exit codes

Every accepted invocation creates a run directory. Instabox defaults to
`/data/pica-test/runs`; OCI defaults to `/var/tmp/pica-test/runs`:

```text
${PICA_LOG_DIR:-<runner-state-dir>/runs}/<timestamp>-<mode>-<sha12>-<pid>/
  output.log      # combined runner output; OCI also includes image build output
  result.txt      # source SHA, runner SHA, repo URL, cache, scope/targets, resource and mode settings, exit and timestamps; OCI adds the image ID read with its runner SHA
  exit-code       # exact exit code returned by the launcher
  logs/           # clone.log, step logs, ui-<engine>-<batch>.log
```

`run.sh` exits with the container's exit code (or the image build's code if
the build fails) and prints the log path. A handled SIGINT, SIGHUP or SIGTERM
also records `exit-code` and `result.txt`, with the conventional signal exit
code, before the launcher exits. Both launchers write the result files under
private temporary names and publish `result.txt` first, then `exit-code`.
`exit-code` is the completion marker: treat a run as complete only when both
files exist. A `result.txt` without `exit-code` means publication was
interrupted and is not a completed result. The result is written once,
including when the shell's EXIT trap records an unexpected failure. Both
launchers record in `result.txt` the cache, the race and Go timeout and any
`PICA_GO_TEST_RUN` for Go test modes, and the browser, screenshot baseline,
shard, batch size,
concurrency, timeout and reporter for UI mode. They also record `scope=full`
for the default complete target set, `scope=targets` for explicit Go/UI paths,
or `scope=shard` for an unqualified UI shard, with `target_count` and
shell-quoted `target_1`, `target_2`, ... entries; `run.sh` also records the
container's CPU, memory, PID and `/dev/shm` limits.
Both launchers validate every replay setting they will record before installing
their EXIT and signal traps: Go duration and race in Go test modes; browser,
exact baseline, shard bounds, batch size, concurrency, timeout and reporter in
UI mode. Irrelevant settings are not recorded and are not validated by a mode
that does not use them. A later signal or EXIT path therefore cannot persist a
malformed or newline-bearing recorded field.
The direct runner's `ui_baseline` is the explicitly supplied
`PICA_UI_BASE_SHA`, else the tested commit's first parent, or `none` for a root
commit. `run-host.sh` exits with the runner's code. Neither launcher deletes
logs, caches or images. Step logs are written inside the OCI container to
`/logs`, the host run's `logs/` directory; `output.log` stays in the host run
directory.

## Toolchain and dependency pins

The image pins:

- Go `1.27.5` (`GOTOOLCHAIN=local`; current `go.mod` declares `go 1.26.8`).
  If `go.mod` later requires a newer Go than the image, update the
  `golang:` stage in `Dockerfile` before running.
- Node.js `24.24.0` (`node:24.24.0-trixie-slim`; Node 24 LTS; CI's site and
  guard steps currently use Node 22).
- Bun `1.4.2`, matching CI's `bun-version: 1.4.2`.
- Playwright `1.62.1`, locked by `package.json` and `package-lock.json`;
  `.github/ui-preview` pins `1.61.1` separately for its screenshot workflow.
  The image runs `npm ci --ignore-scripts` and installs its own Chromium and
  WebKit under `/opt/pw-browsers`; it does not use a host browser or a global
  npm package.

If Docker Hub no longer publishes a pinned Go, Node, or Bun stage tag, bump
that `FROM` tag in `Dockerfile` to a published release of the same line.
Playwright updates go through `package.json` and `package-lock.json`.

The image also carries `git`, `curl`, `python3`, `ffmpeg`, `zsh`, Debian
browser/GTK runtime libraries, and CJK/Latin fonts so Go tests are not
silently skipped for missing common tools and GUI tests render CJK text.

## Environment overrides

| Variable | Default | Purpose |
| --- | --- | --- |
| `PICA_REPO_URL` | `https://github.com/roiding/Pica.git` | Public GitHub HTTPS clone URL; it must be exactly `https://github.com/<owner>/<repo>` (optionally ending `.git`) with no credentials, whitespace, query string, fragment or non-GitHub host. The exact URL is recorded in the run result. |
| `PICA_IMAGE` | `pica-test:local` | Local image tag. |
| `PICA_CACHE_VOLUME` | `pica-test-cache` | OCI Docker volume for `GOCACHE` and `GOMODCACHE`; mutually exclusive with `PICA_CACHE_DIR`. |
| `PICA_CACHE_DIR` | Instabox `$PICA_STATE_DIR/cache`; OCI unset | Cache path for both modes. OCI bind-mounts it at `/cache`; its ownership or mode must let uid `10001` and group gid `$(id -g)` write it. Instabox stores caches directly there and probes that it can create a directory. OCI requires the dedicated-directory checks described under Isolation and limits. Neither launcher runs `chmod`. |
| `PICA_STATE_DIR` | Instabox `/data/pica-test`; OCI `/var/tmp/pica-test` | Runner lock/state root. |
| `PICA_LOG_DIR` | `$PICA_STATE_DIR/runs` | Host run/log root; on OCI it must be traversable by container uid `10001`. |
| `PICA_CPUS` | `4` | OCI Docker CPU limit; ignored by Instabox. |
| `PICA_MEMORY` | `6g` | OCI Docker memory limit; swap is disabled by setting the swap limit equal to memory. Ignored by Instabox. |
| `PICA_PIDS_LIMIT` | `2048` | Docker PID limit. |
| `PICA_SHM_SIZE` | `1g` | `/dev/shm` size for browsers. |
| `PICA_RACE` | `0` | `1` adds `-race` to `go-test` (and `go`'s test step). |
| `PICA_GO_TIMEOUT` | `30m` | `go test -timeout` value. |
| `PICA_GO_TEST_RUN` | unset | Bounded Go `-run` regular expression for `go-test` and `go`; newlines and values over 512 characters are rejected. |
| `PICA_GOPROXY` | image default | Optional Go proxy list; whitespace, credentials, query strings and fragments are rejected, as is the same in the launcher-selected `GOPROXY`. |
| `PICA_BROWSER` | `both` | `both`, `chromium`, or `webkit`. |
| `PICA_UI_BASE_SHA` | First parent of tested SHA | Exact 40-character commit used for UI screenshot baselines; required when the tested SHA has no parent. |
| `PICA_UI_SHARD` | unset | Stable 1-based shard `I/N` of UI test files; only valid for `ui`. |
| `PICA_UI_BATCH_SIZE` | `25` | Files per `node --test` process; `0` means all. |
| `PICA_UI_CONCURRENCY` | `1` | Concurrent files inside a batch. |
| `PICA_UI_TIMEOUT_MS` | `1800000` | Node per-test timeout in milliseconds. |
| `PICA_UI_REPORTER` | `dot` | Node test reporter (`dot`, `spec`, etc.). |

## Notes

- The image does not build or run the desktop GUI. Go checks use the `nogui`
  tags, so the GTK/Wails desktop and non-Linux native paths remain outside this
  runner's acceptance boundary; browser regressions use Playwright's own
  Chromium and WebKit without X11 or a desktop session.
- `PICA_UI_BATCH_SIZE` and serial concurrency are intentionally conservative
  for a 4-core/8 GB host. On a larger host, raise them only after checking
  memory use; keep the suite serialized per machine as required by Pica's
  testing rules.
- This runner only clones and tests the given commit. It never commits,
  pushes, creates branches, or enables workflows.
