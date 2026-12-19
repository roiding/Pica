#!/usr/bin/env bash
# Host-side launcher for Pica's Linux remote test container. Refuses macOS:
# heavy suites run on the Linux remote host, never on the Mac.
set -euo pipefail
umask 022

SCRIPT_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)

for name in "${!GIT_@}"; do
    unset "$name"
done
export GIT_CONFIG_NOSYSTEM=1
export GIT_CONFIG_GLOBAL=/dev/null
export GIT_CONFIG_SYSTEM=/dev/null
export GIT_TERMINAL_PROMPT=0
export GIT_ASKPASS=/bin/false
export GIT_SSH_COMMAND=false

die() {
    printf 'pica-test: %s\n' "$*" >&2
    exit 2
}

git_safe() {
    git -c core.fsmonitor=false -c core.untrackedCache=false "$@"
}

check_owned_path() {
    local path=$1
    [[ ! -e "$path" ]] && return 0
    [[ "$(stat -c '%u' -- "$path")" == "$(id -u)" ]] \
        || die "$path is owned by uid $(stat -c '%u' -- "$path"), not $(id -u); set PICA_STATE_DIR to a directory you own"
}

check_cache_writable_by_container() {
    local dir=$1 owner group mode user_bits group_bits other_bits
    read -r owner group mode < <(stat -c '%u %g %a' -- "$dir")
    user_bits=$(( (8#$mode >> 6) & 7 ))
    group_bits=$(( (8#$mode >> 3) & 7 ))
    other_bits=$(( 8#$mode & 7 ))
    if (( owner == 10001 && (user_bits & 3) == 3 )) ||
        (( (group == 10001 || group == host_gid) && (group_bits & 3) == 3 )) ||
        (( (other_bits & 3) == 3 )); then
        printf 'pica-test: cache=%s owner=%s:%s mode=%s\n' "$dir" "$owner" "$group" "$mode"
        return 0
    fi
    printf 'pica-test: cache=%s owner=%s:%s mode=%s is not writable by container uid 10001/gid %s; fix its ownership or mode (the runner does not chmod it)\n' \
        "$dir" "$owner" "$group" "$mode" "$host_gid" >&2
    return 1
}

usage() {
    cat <<'EOF'
Usage: build/test/run.sh <mode> <40-hex-sha> [paths...]

Modes:
  go-vet    go vet -tags nogui [packages...]
  go-build  CGO_ENABLED=0 go build -tags "nogui grpcnotrace" (root CLI)
  go-test   go test -tags nogui -count=1 [packages...] (PICA_GO_TEST_RUN selects tests; PICA_RACE=1 adds -race)
  go        go-vet, go-build, then go-test
  guards    GUI source guards that need no browser
  site      regenerate docs indexes and run site tests
  ui        Playwright Chromium/WebKit suite (PICA_BROWSER=both|chromium|webkit)

Environment:
  PICA_REPO_URL       HTTPS public repo to clone (default https://github.com/roiding/Pica.git)
  PICA_IMAGE          Image tag (default pica-test:local)
  PICA_CACHE_VOLUME   Dedicated Go cache volume (default pica-test-cache)
  PICA_CACHE_DIR      Absolute host directory bind-mounted at /cache
  PICA_STATE_DIR      Host state/lock root (default /var/tmp/pica-test)
  PICA_LOG_DIR        Host log root (default $PICA_STATE_DIR/runs)
  PICA_CPUS=4         Docker CPU limit
  PICA_MEMORY=6g      Docker memory limit (swap disabled)
  PICA_PIDS_LIMIT=2048
  PICA_SHM_SIZE=1g
  PICA_RACE=1         Add -race to go-test (and go's test step)
  PICA_GO_TIMEOUT     go test -timeout (default 30m)
  PICA_GO_TEST_RUN    Go -run regular expression for go-test (and go's test step)
  PICA_GOPROXY        Optional GOPROXY override (no credentials in URL)
  PICA_BROWSER        both (default), chromium, or webkit
  PICA_UI_BASE_SHA    exact screenshot baseline SHA (defaults to tested SHA's first parent)
  PICA_UI_SHARD       Stable 1-based UI shard in I/N form (ui mode only)
  PICA_UI_BATCH_SIZE  Files per node --test process (default 25; 0 = all)
  PICA_UI_CONCURRENCY Files run at once inside a batch (default 1, serial)
  PICA_UI_TIMEOUT_MS  Per-test timeout (default 1800000)
  PICA_UI_REPORTER    Node test reporter (default dot)

The tested tree is a fresh public GitHub clone of <sha> inside the container.
Logs and the exit code are kept under $PICA_LOG_DIR/<run-id>/.
EOF
}

if [[ "$(uname -s)" != Linux ]]; then
    die "build/test/run.sh is Linux remote-only; run it on the remote Linux host, not macOS"
fi
if (($# == 1)) && [[ "$1" == help || "$1" == -h || "$1" == --help ]]; then
    usage
    exit 0
fi
if (($# < 2)); then
    usage >&2
    exit 2
fi

mode=$1
sha=$2
shift 2

case "$mode" in
    go|go-vet|go-build|go-test|guards|site|ui) ;;
    *) die "unknown mode: $mode (try: build/test/run.sh help)" ;;
esac

if [[ ! "$sha" =~ ^[0-9a-fA-F]{40}$ ]]; then
    die "expected an exact 40-character commit SHA, got: $sha"
fi
sha="${sha,,}"

case "$mode" in
    go-vet|go-test|ui)
        for arg in "$@"; do
            [[ "$arg" != -* && "$arg" != /* ]] \
                || die "$mode paths must be relative and may not start with -: $arg"
            case "/$arg/" in
                *"/../"*) die "$mode paths must stay inside the checkout: $arg" ;;
            esac
        done
        ;;
    go|go-build|guards|site)
        if (($# != 0)); then
            die "$mode takes no path arguments"
        fi
        ;;
esac

command -v docker >/dev/null 2>&1 || die "docker CLI is required on the Linux host"
command -v git >/dev/null 2>&1 || die "git is required on the Linux host"

runner_root=$(git_safe -C "$SCRIPT_DIR" rev-parse --show-toplevel 2>/dev/null) \
    || die "run.sh must be inside a clean Pica Git checkout"
runner_sha=$(git_safe -C "$runner_root" rev-parse HEAD)
[[ "$runner_sha" == "$sha" ]] \
    || die "runner checkout is $runner_sha, but the requested test SHA is $sha"
runner_rel=${SCRIPT_DIR#"$runner_root"/}
[[ "$runner_rel" != "$SCRIPT_DIR" && -n "$runner_rel" ]] \
    || die "run.sh is not inside the Pica checkout"
while IFS= read -r entry; do
    [[ "${entry:0:1}" == H ]] \
        || die "runner checkout has a skip-worktree, assume-unchanged or other non-normal index entry: $entry"
done < <(git_safe -C "$runner_root" ls-files -v)
[[ -z "$(git_safe -C "$runner_root" status --porcelain --untracked-files=all)" ]] \
    || die "runner checkout must be clean so its code matches $sha"
git_safe -C "$runner_root" diff --no-ext-diff --no-textconv --quiet HEAD \
    || die "runner checkout differs from HEAD"
ignored_runner_files=$(git_safe -C "$runner_root" ls-files --others --ignored --exclude-standard -- "$runner_rel")
[[ -z "$ignored_runner_files" ]] \
    || die "runner context contains ignored untracked files: $ignored_runner_files"

image=${PICA_IMAGE:-pica-test:local}
[[ -n "$image" ]] || die "PICA_IMAGE is empty"
host_gid=$(id -g)

cpus=${PICA_CPUS:-4}
[[ "$cpus" =~ ^[0-9]+(\.[0-9]+)?$ ]] || die "PICA_CPUS must be a number"
[[ "$cpus" =~ [1-9] ]] || die "PICA_CPUS must be greater than 0"

memory=${PICA_MEMORY:-6g}
[[ "$memory" =~ ^[1-9][0-9]*([kmg])?$ ]] || die "PICA_MEMORY must look like 6g or 6144m"

pids=${PICA_PIDS_LIMIT:-2048}
[[ "$pids" =~ ^[1-9][0-9]*$ ]] || die "PICA_PIDS_LIMIT must be a positive integer"

shm=${PICA_SHM_SIZE:-1g}
[[ "$shm" =~ ^[1-9][0-9]*([kmg])?$ ]] || die "PICA_SHM_SIZE must look like 1g or 512m"

cache_dir=${PICA_CACHE_DIR:-}
if [[ -n "$cache_dir" ]]; then
    [[ "$cache_dir" == /* ]] || die "PICA_CACHE_DIR must be an absolute host path"
    [[ "$cache_dir" != *,* ]] || die "PICA_CACHE_DIR must not contain commas"
    [[ -z "${PICA_CACHE_VOLUME:-}" ]] \
        || die "set either PICA_CACHE_DIR or PICA_CACHE_VOLUME, not both"
    mkdir -p "$cache_dir"
    cache_dir=$(cd -- "$cache_dir" && pwd -P)
    cache_mount=(--mount "type=bind,source=$cache_dir,target=/cache")
    cache_desc="bind:$cache_dir"
    check_cache=1
else
    cache_volume=${PICA_CACHE_VOLUME:-pica-test-cache}
    [[ "$cache_volume" =~ ^[a-zA-Z0-9][a-zA-Z0-9_.-]*$ ]] \
        || die "PICA_CACHE_VOLUME must be a Docker volume name"
    cache_mount=(--mount "type=volume,source=$cache_volume,target=/cache")
    cache_desc="volume:$cache_volume"
    check_cache=
fi

repo_url=${PICA_REPO_URL:-https://github.com/roiding/Pica.git}
[[ "$repo_url" =~ ^https://github\.com/[^[:space:]@/]+/[^[:space:]@/]+(\.git)?$ ]] \
    || die "PICA_REPO_URL must be a public GitHub HTTPS URL without credentials or whitespace"

if [[ -n "${PICA_GOPROXY:-}" ]]; then
    [[ "$PICA_GOPROXY" =~ ^[^[:space:]@]+$ ]] \
        || die "PICA_GOPROXY must not contain whitespace or credentials"
fi

go_test_run=${PICA_GO_TEST_RUN:-}
if [[ -n "$go_test_run" ]]; then
    [[ "$mode" == go-test || "$mode" == go ]] \
        || die "PICA_GO_TEST_RUN is only valid for go-test or go mode"
    [[ ${#go_test_run} -le 512 ]] \
        || die "PICA_GO_TEST_RUN must be at most 512 characters"
    [[ "$go_test_run" != *$'\n'* && "$go_test_run" != *$'\r'* ]] \
        || die "PICA_GO_TEST_RUN must not contain newlines"
fi

race=${PICA_RACE:-0}
[[ "$race" == 0 || "$race" == 1 ]] || die "PICA_RACE must be 0 or 1"

browser=${PICA_BROWSER:-both}
case "$browser" in
    both|chromium|webkit) ;;
    *) die "PICA_BROWSER must be both, chromium, or webkit" ;;
esac

ui_base_sha=${PICA_UI_BASE_SHA:-}
if [[ -n "$ui_base_sha" ]]; then
    [[ "$ui_base_sha" =~ ^[0-9a-fA-F]{40}$ ]] \
        || die "PICA_UI_BASE_SHA must be an exact 40-character commit SHA"
    ui_base_sha="${ui_base_sha,,}"
fi

ui_shard=${PICA_UI_SHARD:-}
if [[ -n "$ui_shard" ]]; then
    [[ "$mode" == ui ]] || die "PICA_UI_SHARD is only valid for ui mode"
    [[ "$ui_shard" =~ ^[1-9][0-9]*/[1-9][0-9]*$ ]] \
        || die "PICA_UI_SHARD must be a 1-based I/N value, such as 2/10"
fi

state_dir=${PICA_STATE_DIR:-/var/tmp/pica-test}
if [[ -z "${PICA_STATE_DIR:-}" ]]; then
    check_owned_path "$state_dir"
fi
mkdir -p "$state_dir"
state_dir=$(cd "$state_dir" && pwd)

log_root=${PICA_LOG_DIR:-$state_dir/runs}
if [[ -z "${PICA_LOG_DIR:-}" ]]; then
    check_owned_path "$log_root"
fi
mkdir -p "$log_root"
log_root=$(cd "$log_root" && pwd)

if command -v flock >/dev/null 2>&1; then
    exec 9>"$state_dir/run.lock"
    if ! flock -n 9; then
        printf 'pica-test: waiting for the active run on this host...\n' >&2
        flock 9
    fi
fi

started=$(date -u +%Y-%m-%dT%H:%M:%SZ)
run_id="$(date -u +%Y%m%dT%H%M%SZ)-${mode}-${sha:0:12}-$$"
run_dir="$log_root/$run_id"
mkdir -p "$run_dir/logs"
chmod 0700 "$run_dir"
chmod 2730 "$run_dir/logs"
: > "$run_dir/output.log"
chmod 0600 "$run_dir/output.log"
image_id=

finish() {
    local rc=$1
    printf '%s\n' "$rc" > "$run_dir/exit-code"
    {
        printf 'mode=%s\n' "$mode"
        printf 'sha=%s\n' "$sha"
        printf 'runner_sha=%s\n' "$runner_sha"
        printf 'repo_url=%s\n' "$repo_url"
        printf 'cache=%s\n' "$cache_desc"
        [[ -z "$go_test_run" ]] || printf 'go_test_run=%s\n' "$go_test_run"
        [[ -z "$ui_shard" ]] || printf 'ui_shard=%s\n' "$ui_shard"
        printf 'image=%s\n' "$image"
        [[ -z "$image_id" ]] || printf 'image_id=%s\n' "$image_id"
        printf 'exit_code=%s\n' "$rc"
        printf 'started=%s\n' "$started"
        printf 'finished=%s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)"
        printf 'output_log=%s\n' "$run_dir/output.log"
    } > "$run_dir/result.txt"
    printf 'pica-test: exit=%d log=%s\n' "$rc" "$run_dir/output.log" >&2
    exit "$rc"
}

if [[ -n "$check_cache" ]]; then
    if ! check_cache_writable_by_container "$cache_dir" 2>&1 | tee -a "$run_dir/output.log"; then
        finish 2
    fi
fi

{
    printf 'pica-test: mode=%s sha=%s runner_sha=%s repo=%s image=%s\n' \
        "$mode" "$sha" "$runner_sha" "$repo_url" "$image"
    printf 'pica-test: cache=%s\n' "$cache_desc"
    printf 'pica-test: limits cpus=%s memory=%s pids=%s shm=%s\n' \
        "$cpus" "$memory" "$pids" "$shm"
} | tee -a "$run_dir/output.log"

set +e
docker build --build-arg "PICA_RUNNER_SHA=$runner_sha" \
    -f "$SCRIPT_DIR/Dockerfile" -t "$image" "$SCRIPT_DIR" 2>&1 \
    | tee -a "$run_dir/output.log"
rc=${PIPESTATUS[0]}
set -e
if (( rc != 0 )); then
    finish "$rc"
fi

image_inspect=$(docker image inspect \
    --format '{{.Id}}|{{ index .Config.Labels "org.pica.runner-sha" }}' "$image") \
    || finish 2
IFS='|' read -r inspected_image_id image_runner_sha extra <<< "$image_inspect" \
    || finish 2
[[ -z "$extra" ]] \
    || {
        printf 'pica-test: image inspect returned extra fields: %s\n' "$image_inspect" \
            | tee -a "$run_dir/output.log" >&2
        finish 2
    }
[[ "$inspected_image_id" =~ ^sha256:[0-9a-fA-F]{64}$ ]] \
    || {
        printf 'pica-test: image inspect returned an invalid ID: %s\n' "$inspected_image_id" \
            | tee -a "$run_dir/output.log" >&2
        finish 2
    }
if [[ -z "$image_runner_sha" || "$image_runner_sha" == '<no value>' ]]; then
    printf 'pica-test: image is missing the org.pica.runner-sha label\n' \
        | tee -a "$run_dir/output.log" >&2
    finish 2
fi
if [[ "$image_runner_sha" != "$runner_sha" ]]; then
    printf 'pica-test: image runner SHA %s does not match checkout %s; rebuild the image\n' \
        "$image_runner_sha" "$runner_sha" | tee -a "$run_dir/output.log" >&2
    finish 2
fi
image_id=$inspected_image_id
printf 'pica-test: image_id=%s runner_sha=%s\n' "$image_id" "$image_runner_sha" \
    | tee -a "$run_dir/output.log"

if [[ -z "$cache_dir" ]] && ! docker volume inspect "$cache_volume" >/dev/null 2>&1; then
    set +e
    docker volume create "$cache_volume" 2>&1 | tee -a "$run_dir/output.log"
    rc=${PIPESTATUS[0]}
    set -e
    if (( rc != 0 )); then
        finish "$rc"
    fi
fi

env_args=(--env "PICA_REPO_URL=$repo_url" --env "PICA_BROWSER=$browser")
if [[ -n "$ui_base_sha" ]]; then
    env_args+=(--env "PICA_UI_BASE_SHA=$ui_base_sha")
fi
if [[ -n "$ui_shard" ]]; then
    env_args+=(--env "PICA_UI_SHARD=$ui_shard")
fi
if [[ "$race" == 1 ]]; then
    env_args+=(--env "PICA_RACE=1")
fi
if [[ -n "${PICA_GOPROXY:-}" ]]; then
    env_args+=(--env "GOPROXY=$PICA_GOPROXY")
fi
if [[ -n "${PICA_GO_TIMEOUT:-}" ]]; then
    env_args+=(--env "PICA_GO_TIMEOUT=$PICA_GO_TIMEOUT")
fi
if [[ -n "$go_test_run" ]]; then
    env_args+=(--env "PICA_GO_TEST_RUN=$go_test_run")
fi
if [[ -n "${PICA_UI_BATCH_SIZE:-}" ]]; then
    env_args+=(--env "PICA_UI_BATCH_SIZE=$PICA_UI_BATCH_SIZE")
fi
if [[ -n "${PICA_UI_CONCURRENCY:-}" ]]; then
    env_args+=(--env "PICA_UI_CONCURRENCY=$PICA_UI_CONCURRENCY")
fi
if [[ -n "${PICA_UI_TIMEOUT_MS:-}" ]]; then
    env_args+=(--env "PICA_UI_TIMEOUT_MS=$PICA_UI_TIMEOUT_MS")
fi
if [[ -n "${PICA_UI_REPORTER:-}" ]]; then
    env_args+=(--env "PICA_UI_REPORTER=$PICA_UI_REPORTER")
fi

set +e
docker run --rm --init \
    --cap-drop=ALL \
    --security-opt=no-new-privileges:true \
    --user=10001:10001 \
    --group-add="$host_gid" \
    --network=bridge \
    --cpus="$cpus" \
    --memory="$memory" \
    --memory-swap="$memory" \
    --pids-limit="$pids" \
    --shm-size="$shm" \
    --mount "type=bind,source=$run_dir/logs,target=/logs" \
    "${cache_mount[@]}" \
    "${env_args[@]}" \
    "$image_id" "$mode" "$sha" "$@" 2>&1 | tee -a "$run_dir/output.log"
rc=${PIPESTATUS[0]}
set -e

finish "$rc"
