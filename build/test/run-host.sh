#!/usr/bin/env bash
set -euo pipefail
umask 022

SCRIPT_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)

for name in "${!GIT_@}"; do
    unset "$name"
done
export GIT_TERMINAL_PROMPT=0
export GIT_CONFIG_NOSYSTEM=1
export GIT_CONFIG_GLOBAL=/dev/null
export GIT_CONFIG_SYSTEM=/dev/null
export GIT_ASKPASS=/bin/false
export GIT_SSH_COMMAND=false

die() {
    printf 'pica-test-host: %s\n' "$*" >&2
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

check_cache_writable_by_host() {
    local dir=$1 owner group mode probe
    [[ -w "$dir" && -x "$dir" ]] \
        || {
            printf 'pica-test-host: cache %s is not writable by uid %s; fix its ownership or mode (the runner does not chmod it)\n' \
                "$dir" "$(id -u)" | tee -a "$run_dir/output.log" >&2
            return 1
        }
    read -r owner group mode < <(stat -c '%u %g %a' -- "$dir")
    probe="$dir/.pica-write-test.$$"
    if ! mkdir -- "$probe" 2>/dev/null; then
        printf 'pica-test-host: cache %s (owner=%s:%s mode=%s) cannot create a directory as uid %s; fix its ownership or mode (the runner does not chmod it)\n' \
            "$dir" "$owner" "$group" "$mode" "$(id -u)" | tee -a "$run_dir/output.log" >&2
        return 1
    fi
    rmdir -- "$probe" || {
        printf 'pica-test-host: cache %s left probe %s behind\n' "$dir" "$probe" \
            | tee -a "$run_dir/output.log" >&2
        return 1
    }
    printf 'pica-test-host: cache=%s owner=%s:%s mode=%s\n' \
        "$dir" "$owner" "$group" "$mode" | tee -a "$run_dir/output.log"
}

if [[ "$(uname -s)" != Linux ]]; then
    die "direct sandbox runner is Linux-only"
fi
if [[ "$(id -u)" == 0 ]]; then
    die "run as the sandbox user, not root"
fi
if [[ ! -r /etc/instabox/identity ]]; then
    die "direct runner must run inside an Instabox sandbox; use run.sh on an OCI host"
fi
if (($# == 1)) && [[ "$1" == help || "$1" == -h || "$1" == --help ]]; then
    printf 'Usage: build/test/run-host.sh <mode> <40-hex-sha> [paths...]\n'
    printf 'Runs directly inside an already-isolated Linux sandbox; see build/test/README.md.\n'
    exit 0
fi
if (($# < 2)); then
    die "expected a mode and an exact commit SHA"
fi

mode=$1
sha=$2
shift 2
case "$mode" in
    go|go-vet|go-build|go-test|guards|site|ui) ;;
    *) die "unknown mode: $mode" ;;
esac
[[ "$sha" =~ ^[0-9a-fA-F]{40}$ ]] || die "expected an exact 40-character commit SHA"
sha=${sha,,}
runner_root=$(git_safe -C "$SCRIPT_DIR" rev-parse --show-toplevel 2>/dev/null) \
    || die "run-host.sh must be inside a clean Pica Git checkout"
runner_sha=$(git_safe -C "$runner_root" rev-parse HEAD)
[[ "$runner_sha" == "$sha" ]] \
    || die "runner checkout is $runner_sha, but the requested test SHA is $sha"
runner_rel=${SCRIPT_DIR#"$runner_root"/}
[[ "$runner_rel" != "$SCRIPT_DIR" && -n "$runner_rel" ]] \
    || die "run-host.sh is not inside the Pica checkout"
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
        (($# == 0)) || die "$mode takes no path arguments"
        ;;
esac

for tool in go node bun git tee env; do
    command -v "$tool" >/dev/null 2>&1 || die "missing required tool: $tool"
done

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

state_dir=${PICA_STATE_DIR:-/data/pica-test}
if [[ -z "${PICA_STATE_DIR:-}" ]]; then
    check_owned_path "$state_dir"
fi
mkdir -p "$state_dir"
state_dir=$(cd -- "$state_dir" && pwd -P)
log_root=${PICA_LOG_DIR:-$state_dir/runs}
if [[ -z "${PICA_LOG_DIR:-}" ]]; then
    check_owned_path "$log_root"
fi
mkdir -p "$log_root"
log_root=$(cd -- "$log_root" && pwd -P)
if command -v flock >/dev/null 2>&1; then
    exec 9>"$state_dir/run.lock"
    if ! flock -n 9; then
        printf 'pica-test-host: waiting for the active run in this sandbox...\n' >&2
        flock 9
    fi
fi

started=$(date -u +%Y-%m-%dT%H:%M:%SZ)
run_id="$(date -u +%Y%m%dT%H%M%SZ)-${mode}-${sha:0:12}-$$"
run_dir="$log_root/$run_id"
work_dir="$state_dir/work/$run_id"
home_dir="$state_dir/home/$run_id"
cache_dir=${PICA_CACHE_DIR:-$state_dir/cache}
if [[ -n "${PICA_CACHE_DIR:-}" ]]; then
    [[ "$PICA_CACHE_DIR" == /* ]] || die "PICA_CACHE_DIR must be an absolute path"
    [[ "$PICA_CACHE_DIR" != *,* ]] || die "PICA_CACHE_DIR must not contain commas"
    mkdir -p -- "$PICA_CACHE_DIR" || die "PICA_CACHE_DIR must be creatable"
    cache_dir=$(cd -- "$PICA_CACHE_DIR" && pwd -P)
fi
tools_dir="$work_dir/tools"
browser_dir="$work_dir/browsers"
tmp_root="/var/tmp/pica-test-$(id -u)"
[[ ! -L "$tmp_root" ]] || die "temporary root must not be a symlink: $tmp_root"
check_owned_path "$tmp_root"
mkdir -p "$tmp_root"
tmp_root=$(cd -- "$tmp_root" && pwd -P)
chmod 0700 "$tmp_root"
tmp_dir="$tmp_root/r$$"
[[ ! -e "$tmp_dir" && ! -L "$tmp_dir" ]] || die "temporary directory already exists: $tmp_dir"
mkdir -m 0700 "$tmp_dir"
mkdir -p "$run_dir/logs" "$work_dir" "$home_dir" "$cache_dir" "$tools_dir" "$browser_dir"
chmod 0700 "$run_dir" "$run_dir/logs"
: > "$run_dir/output.log"
chmod 0600 "$run_dir/output.log"

cleanup() {
    if ! rm -rf "$work_dir" "$home_dir" "$tmp_dir"; then
        printf 'pica-test-host: warning: temporary files could not all be removed\n' \
            | tee -a "$run_dir/output.log" >&2 || true
    fi
}

write_result() {
    local rc=$1
    [[ -z "$result_written" ]] || return 0
    result_written=1
    {
        printf 'mode=%s\n' "$mode"
        printf 'sha=%s\n' "$sha"
        printf 'runner_sha=%s\n' "$runner_sha"
        printf 'repo_url=%s\n' "$repo_url"
        printf 'cache=%s\n' "$cache_dir"
        printf 'exit_code=%s\n' "$rc"
        printf 'started=%s\n' "$started"
        printf 'finished=%s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)"
        printf 'output_log=%s\n' "$run_dir/output.log"
    } > "$run_dir/result.txt"
    printf '%s\n' "$rc" > "$run_dir/exit-code"
    printf 'pica-test-host: exit=%d log=%s\n' "$rc" "$run_dir/output.log" >&2
}

on_exit() {
    local rc=$?
    trap - EXIT INT HUP TERM
    write_result "$rc"
    cleanup
}

on_signal() {
    local signal=$1 rc=$2
    trap - INT HUP TERM
    printf 'pica-test-host: interrupted by SIG%s\n' "$signal" \
        | tee -a "$run_dir/output.log" >&2
    exit "$rc"
}

result_written=
trap on_exit EXIT
trap 'on_signal INT 130' INT
trap 'on_signal HUP 129' HUP
trap 'on_signal TERM 143' TERM

export HOME="$home_dir"
export PICA_REPO_URL="$repo_url"
export PICA_WORK_DIR="$work_dir"
export PICA_SRC_DIR="$work_dir/src"
export PICA_TEST_CACHE_ROOT="$cache_dir"
export PICA_TEST_HOME="$home_dir"
export PICA_TEST_TMP_DIR="$tmp_dir"
export PICA_TEST_LOG_DIR="$run_dir/logs"
export PICA_TEST_TOOLS_DIR="$tools_dir"
export PICA_SETUP_PLAYWRIGHT=1
export PLAYWRIGHT_BROWSERS_PATH="$browser_dir"
export NODE_PATH="$tools_dir/node_modules"
export GOTOOLCHAIN=local
export GOPROXY=${PICA_GOPROXY:-https://proxy.golang.org,direct}
export LANG=C.UTF-8
export LC_ALL=C.UTF-8
unset GH_TOKEN GITHUB_TOKEN GITLAB_TOKEN SSH_AUTH_SOCK HTTP_PROXY HTTPS_PROXY ALL_PROXY \
    http_proxy https_proxy all_proxy 2>/dev/null || true
for name in "${!NPM_CONFIG_@}" "${!npm_config_@}"; do
    unset "$name"
done
export NPM_CONFIG_UPDATE_NOTIFIER=false
export NPM_CONFIG_USERCONFIG=/dev/null
export NPM_CONFIG_REGISTRY=https://registry.npmjs.org/

check_cache_writable_by_host "$cache_dir" || exit 2
printf 'pica-test-host: mode=%s sha=%s runner_sha=%s repo=%s\n' \
    "$mode" "$sha" "$runner_sha" "$repo_url" | tee -a "$run_dir/output.log"
runner_env=(
    "PATH=$PATH"
    "HOME=$HOME"
    "PICA_REPO_URL=$PICA_REPO_URL"
    "PICA_WORK_DIR=$PICA_WORK_DIR"
    "PICA_SRC_DIR=$PICA_SRC_DIR"
    "PICA_TEST_CACHE_ROOT=$PICA_TEST_CACHE_ROOT"
    "PICA_TEST_HOME=$PICA_TEST_HOME"
    "PICA_TEST_TMP_DIR=$PICA_TEST_TMP_DIR"
    "PICA_TEST_LOG_DIR=$PICA_TEST_LOG_DIR"
    "PICA_TEST_TOOLS_DIR=$PICA_TEST_TOOLS_DIR"
    "PICA_SETUP_PLAYWRIGHT=$PICA_SETUP_PLAYWRIGHT"
    "PLAYWRIGHT_BROWSERS_PATH=$PLAYWRIGHT_BROWSERS_PATH"
    "NODE_PATH=$NODE_PATH"
    "GOTOOLCHAIN=$GOTOOLCHAIN"
    "GOPROXY=$GOPROXY"
    "GIT_TERMINAL_PROMPT=$GIT_TERMINAL_PROMPT"
    "GIT_CONFIG_NOSYSTEM=$GIT_CONFIG_NOSYSTEM"
    "GIT_CONFIG_GLOBAL=$GIT_CONFIG_GLOBAL"
    "GIT_CONFIG_SYSTEM=$GIT_CONFIG_SYSTEM"
    "GIT_ASKPASS=$GIT_ASKPASS"
    "GIT_SSH_COMMAND=$GIT_SSH_COMMAND"
    "NPM_CONFIG_UPDATE_NOTIFIER=$NPM_CONFIG_UPDATE_NOTIFIER"
    "NPM_CONFIG_USERCONFIG=$NPM_CONFIG_USERCONFIG"
    "NPM_CONFIG_REGISTRY=$NPM_CONFIG_REGISTRY"
    "LANG=$LANG"
    "LC_ALL=$LC_ALL"
)
for name in CI PICA_RACE PICA_GO_TIMEOUT PICA_GO_TEST_RUN PICA_BROWSER PICA_UI_BASE_SHA \
    PICA_UI_SHARD PICA_UI_BATCH_SIZE PICA_UI_CONCURRENCY PICA_UI_TIMEOUT_MS PICA_UI_REPORTER; do
    if [[ -n "${!name:-}" ]]; then
        runner_env+=("$name=${!name}")
    fi
done
set +e
env -i "${runner_env[@]}" \
    "$SCRIPT_DIR/entrypoint.sh" "$mode" "$sha" "$@" 2>&1 | tee -a "$run_dir/output.log"
rc=${PIPESTATUS[0]}
set -e
exit "$rc"
