#!/usr/bin/env bash
set -euo pipefail
umask 022

SCRIPT_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)

for name in "${!GIT_@}"; do
    unset "$name"
done

die() {
    printf 'pica-test-host: %s\n' "$*" >&2
    exit 2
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
runner_root=$(git -C "$SCRIPT_DIR" rev-parse --show-toplevel 2>/dev/null) \
    || die "run-host.sh must be inside a clean Pica Git checkout"
runner_sha=$(git -C "$runner_root" rev-parse HEAD)
[[ "$runner_sha" == "$sha" ]] \
    || die "runner checkout is $runner_sha, but the requested test SHA is $sha"
[[ -z "$(git -C "$runner_root" status --porcelain --untracked-files=all)" ]] \
    || die "runner checkout must be clean so its code matches $sha"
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

for tool in go node bun git tee; do
    command -v "$tool" >/dev/null 2>&1 || die "missing required tool: $tool"
done

repo_url=${PICA_REPO_URL:-https://github.com/roiding/Pica.git}
[[ "$repo_url" =~ ^https://github\.com/[^[:space:]@/]+/[^[:space:]@/]+(\.git)?$ ]] \
    || die "PICA_REPO_URL must be a public GitHub HTTPS URL without credentials or whitespace"
if [[ -n "${PICA_GOPROXY:-}" ]]; then
    [[ "$PICA_GOPROXY" =~ ^[^[:space:]@]+$ ]] \
        || die "PICA_GOPROXY must not contain whitespace or credentials"
fi

state_dir=${PICA_STATE_DIR:-/data/pica-test}
mkdir -p "$state_dir"
state_dir=$(cd -- "$state_dir" && pwd -P)
log_root=${PICA_LOG_DIR:-$state_dir/runs}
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
tools_dir="$state_dir/tools"
browser_dir=${PICA_PLAYWRIGHT_BROWSERS_DIR:-$state_dir/browsers}
tmp_dir="$state_dir/tmp/r$$"
mkdir -p "$run_dir/logs" "$work_dir" "$home_dir" "$cache_dir" "$tmp_dir" "$tools_dir" "$browser_dir"
: > "$run_dir/output.log"

cleanup() {
    rm -rf "$work_dir" "$home_dir" "$tmp_dir"
}
trap cleanup EXIT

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
export GIT_TERMINAL_PROMPT=0
export GIT_CONFIG_NOSYSTEM=1
export GIT_CONFIG_GLOBAL=/dev/null
export GIT_ASKPASS=/bin/false
export GIT_SSH_COMMAND=false
export NPM_CONFIG_UPDATE_NOTIFIER=false
export LANG=C.UTF-8
export LC_ALL=C.UTF-8
unset GH_TOKEN GITHUB_TOKEN GITLAB_TOKEN SSH_AUTH_SOCK HTTP_PROXY HTTPS_PROXY ALL_PROXY \
    http_proxy https_proxy all_proxy 2>/dev/null || true
for name in "${!NPM_CONFIG_@}" "${!npm_config_@}"; do
    unset "$name"
done
export NPM_CONFIG_USERCONFIG=/dev/null
export NPM_CONFIG_REGISTRY=https://registry.npmjs.org/

printf 'pica-test-host: mode=%s sha=%s runner_sha=%s repo=%s\n' \
    "$mode" "$sha" "$runner_sha" "$repo_url" | tee -a "$run_dir/output.log"
set +e
"$SCRIPT_DIR/entrypoint.sh" "$mode" "$sha" "$@" 2>&1 | tee -a "$run_dir/output.log"
rc=${PIPESTATUS[0]}
set -e
{
    printf 'mode=%s\n' "$mode"
    printf 'sha=%s\n' "$sha"
    printf 'runner_sha=%s\n' "$runner_sha"
    printf 'repo_url=%s\n' "$repo_url"
    printf 'exit_code=%s\n' "$rc"
    printf 'started=%s\n' "$started"
    printf 'finished=%s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)"
    printf 'output_log=%s\n' "$run_dir/output.log"
} > "$run_dir/result.txt"
printf '%s\n' "$rc" > "$run_dir/exit-code"
printf 'pica-test-host: exit=%d log=%s\n' "$rc" "$run_dir/output.log" >&2
exit "$rc"
