#!/usr/bin/env bash
# Runs Pica's checks on Linux. The Docker image uses this as its entrypoint;
# Instabox's isolated sandbox can invoke it directly through run-host.sh.
set -euo pipefail

WORK_DIR=${PICA_WORK_DIR:-/work}
SRC_DIR=${PICA_SRC_DIR:-$WORK_DIR/src}
CACHE_ROOT=${PICA_TEST_CACHE_ROOT:-/cache}
TEST_HOME=${PICA_TEST_HOME:-/home/pica}
TEST_TMP=${PICA_TEST_TMP_DIR:-/tmp}
TEST_TOOLS=${PICA_TEST_TOOLS_DIR:-/opt/pica-test}

export HOME="$TEST_HOME"
export XDG_CONFIG_HOME="$HOME/.config"
export XDG_CACHE_HOME="$HOME/.cache"
export XDG_DATA_HOME="$HOME/.local/share"
export XDG_STATE_HOME="$HOME/.local/state"
export TMPDIR="$TEST_TMP"
export GOCACHE="$CACHE_ROOT/go-build"
export GOMODCACHE="$CACHE_ROOT/go-mod"
export GOTMPDIR="$TMPDIR"
export LOG_DIR=${PICA_TEST_LOG_DIR:-/logs}
export GOTOOLCHAIN=local
export GIT_TERMINAL_PROMPT=0
export GIT_NO_REPLACE_OBJECTS=1
export GIT_CONFIG_NOSYSTEM=1
export GIT_CONFIG_GLOBAL=/dev/null
export GIT_CONFIG_SYSTEM=/dev/null
export GIT_ASKPASS=/bin/false
export GIT_SSH_COMMAND=false
export PLAYWRIGHT_BROWSERS_PATH=${PLAYWRIGHT_BROWSERS_PATH:-/opt/pw-browsers}
export NODE_PATH=${NODE_PATH:-$TEST_TOOLS/node_modules}
export NPM_CONFIG_UPDATE_NOTIFIER=false
export LANG=C.UTF-8
export LC_ALL=C.UTF-8

unset GH_TOKEN GITHUB_TOKEN GITLAB_TOKEN SSH_AUTH_SOCK 2>/dev/null || true

die() {
    printf 'pica-test: %s\n' "$*" >&2
    exit 2
}

git_safe() {
    git --no-replace-objects \
        -c core.fsmonitor=false -c core.untrackedCache=false "$@"
}

first_parent() {
    local repo=$1 commit=$2 object line
    object=$(git_safe -C "$repo" cat-file -p "$commit" 2>/dev/null) || return 1
    while IFS= read -r line; do
        case "$line" in
            'parent '*) printf '%s\n' "${line#parent }"; return 0 ;;
            '') return 0 ;;
        esac
    done <<< "$object"
}

usage() {
    cat <<'EOF'
Usage: pica-test <mode> <40-hex-sha> [paths...]

Modes:
  go-vet    go vet -tags nogui [packages...]
  go-build  CGO_ENABLED=0 go build -tags "nogui grpcnotrace" (root CLI)
  go-test   go test -tags nogui -count=1 [packages...] (PICA_GO_TEST_RUN selects tests; PICA_RACE=1 adds -race)
  go        gofmt -l changed Go files, then go-vet, go-build, go-test
  guards    GUI source guards that need no browser
  site      regenerate docs indexes and run site tests
  ui        Playwright Chromium/WebKit suite (PICA_BROWSER=both|chromium|webkit)
EOF
}

check_repo_path() {
    local path=$1
    [[ "$path" != -* && "$path" != /* ]] || return 1
    case "/$path/" in
        *"/../"*) return 1 ;;
    esac
}

run_logged() {
    local name=$1
    shift
    local log="$LOG_DIR/${name}.log"
    local rc=0
    printf '==> %s: %s\n' "$name" "$*"
    set +e
    "$@" 2>&1 | tee "$log"
    rc=${PIPESTATUS[0]}
    set -e
    if (( rc != 0 )); then
        printf '==> %s failed (exit %d)\n' "$name" "$rc" >&2
    fi
    return "$rc"
}

clone_repo() {
    local sha=$1
    local repo=${PICA_REPO_URL:-https://github.com/roiding/Pica.git}
    [[ "$repo" =~ ^https://github\.com/[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9._-]+(\.git)?$ ]] \
        || die "PICA_REPO_URL must be a plain public GitHub HTTPS URL without credentials, query strings or fragments"

    mkdir -p "$SRC_DIR"
    git_safe init -q "$SRC_DIR"
    git_safe -C "$SRC_DIR" remote add origin "$repo"

    printf '==> clone %s at %s\n' "$repo" "$sha"
    if ! git_safe -C "$SRC_DIR" -c core.askPass= fetch --depth=2 --no-tags \
        --no-recurse-submodules origin "$sha" 2>&1 | tee "$LOG_DIR/clone.log"; then
        die "could not fetch $sha from $repo (public HTTPS clone only; no token is used)"
    fi

    git_safe -C "$SRC_DIR" -c advice.detachedHead=false checkout --detach --quiet FETCH_HEAD
    local actual
    actual=$(git_safe -C "$SRC_DIR" rev-parse HEAD)
    if [[ "$actual" != "$sha" ]]; then
        die "checkout mismatch: got $actual, expected $sha"
    fi
    if [[ -n "$(git_safe -C "$SRC_DIR" status --porcelain --untracked-files=all)" ]]; then
        die "checkout is not clean: $actual"
    fi
    printf '==> HEAD %s (%s)\n' "$actual" "$(git_safe -C "$SRC_DIR" log -1 --format=%s)"
    printf '==> toolchain: %s; node %s; bun %s\n' \
        "$(go version)" "$(node --version)" "$(bun --version)"
}

run_go_vet() {
    local packages=("$@")
    if ((${#packages[@]} == 0)); then
        packages=(./...)
    fi
    run_logged go-vet go vet -tags nogui "${packages[@]}"
}

run_go_format() {
    local parent files=() output rc args=()
    parent=$(first_parent "$SRC_DIR" "$sha") \
        || die "could not read the commit object for $sha"
    if [[ -n "$parent" ]]; then
        git_safe -C "$SRC_DIR" cat-file -e "${parent}^{commit}" 2>/dev/null \
            || die "first parent $parent is not available for gofmt comparison"
        args=(diff --name-only -z --diff-filter=ACMR "$parent" "$sha" -- '*.go')
    else
        args=(ls-tree -r -z --name-only "$sha" -- '*.go')
    fi

    go_format_list=$(mktemp -- "$TMPDIR/pica-go-format.XXXXXXXX") \
        || die "could not create a temporary gofmt file list"
    trap 'rm -f -- "$go_format_list"' EXIT
    git_safe -C "$SRC_DIR" "${args[@]}" > "$go_format_list" || {
        rc=$?
        printf '==> go-format: could not list changed .go files (git exit %d)\n' \
            "$rc" >&2
        if rm -f -- "$go_format_list"; then
            go_format_list=
            trap - EXIT
        fi
        return "$rc"
    }
    set +e
    mapfile -d '' files < "$go_format_list"
    rc=$?
    set -e
    if (( rc != 0 )); then
        die "could not read the temporary gofmt file list (exit $rc)"
    fi
    rm -f -- "$go_format_list" || die "could not remove temporary gofmt file list"
    go_format_list=
    trap - EXIT

    if ((${#files[@]} == 0)); then
        printf '==> go-format: no changed .go files\n' | tee "$LOG_DIR/go-format.log"
        return 0
    fi

    printf '==> go-format: %d changed .go file(s)\n' "${#files[@]}" \
        | tee "$LOG_DIR/go-format.log"
    set +e
    output=$(gofmt -l -- "${files[@]}" 2>&1)
    rc=$?
    set -e
    if (( rc != 0 )); then
        printf '%s\n' "$output" | tee -a "$LOG_DIR/go-format.log" >&2
        printf '==> go-format failed (exit %d)\n' "$rc" >&2
        return "$rc"
    fi
    if [[ -n "$output" ]]; then
        printf '%s\n' "$output" | tee -a "$LOG_DIR/go-format.log" >&2
        printf '==> go-format: files are not gofmt-ed; run gofmt -w on them\n' >&2
        return 1
    fi
    printf '==> go-format: ok\n' | tee -a "$LOG_DIR/go-format.log"
}

run_go_build() {
    mkdir -p "$WORK_DIR/out"
    run_logged go-build env CGO_ENABLED=0 go build -trimpath \
        -tags "nogui grpcnotrace" \
        -ldflags "-s -w -X main.version=dev" \
        -o "$WORK_DIR/out/pica" .
}

run_go_test() {
    local timeout=${PICA_GO_TIMEOUT:-30m}
    [[ "$timeout" =~ ^[0-9]+(ns|us|ms|s|m|h)$ ]] \
        || die "PICA_GO_TIMEOUT must be a Go duration such as 30m"

    local args=(-tags nogui -count=1 -timeout "$timeout")
    if [[ -n "${PICA_GO_TEST_RUN:-}" ]]; then
        [[ ${#PICA_GO_TEST_RUN} -le 512 ]] \
            || die "PICA_GO_TEST_RUN must be at most 512 characters"
        [[ "$PICA_GO_TEST_RUN" != *$'\n'* && "$PICA_GO_TEST_RUN" != *$'\r'* ]] \
            || die "PICA_GO_TEST_RUN must not contain newlines"
        args+=(-run "$PICA_GO_TEST_RUN")
    fi
    case "${PICA_RACE:-0}" in
        0) ;;
        1) args+=(-race) ;;
        *) die "PICA_RACE must be 0 or 1" ;;
    esac

    local packages=("$@")
    if ((${#packages[@]} == 0)); then
        packages=(./...)
    fi
    run_logged go-test go test "${args[@]}" "${packages[@]}"
}

run_guards() {
    local files=(
        internal/gui/tests/nav-timeout.test.cjs
        internal/gui/tests/i18n-keys.test.cjs
        internal/gui/tests/i18n-en-no-cjk.test.cjs
    )
    local file
    for file in "${files[@]}"; do
        [[ -f "$file" ]] || die "missing GUI source guard: $file"
    done
    run_logged source-guards node --test "${files[@]}"
}

run_site() {
    run_logged site-dependencies env NPM_CONFIG_CACHE="$CACHE_ROOT/npm" \
        npm ci --prefix site --ignore-scripts --no-audit --no-fund
    run_logged site-installer-shell-check sh -n site/public/install.sh
    run_logged site-index node site/search-index.mjs
    if ! git_safe diff --quiet -- site/docs-index.sums site/public/llms-full.txt \
        site/public/search site/public/sitemap.xml site/sitemap-dates.tsv; then
        git_safe --no-pager \
            diff --stat -- site/docs-index.sums site/public/llms-full.txt \
            site/public/search site/public/sitemap.xml site/sitemap-dates.tsv >&2
        die "generated site files are out of date; update the checked-in artifacts"
    fi
    run_logged site-tests node --test site/*.test.mjs
}

prepare_host_ui() {
    [[ "${PICA_SETUP_PLAYWRIGHT:-0}" == 1 ]] || return 0
    local tools=${PICA_TEST_TOOLS_DIR:-}
    [[ -n "$tools" ]] || die "PICA_TEST_TOOLS_DIR is required for direct-host UI tests"
    local package_dir="$SRC_DIR/build/test"
    local package_lock="$package_dir/package-lock.json"
    local cli="$tools/node_modules/.bin/playwright"
    mkdir -p "$tools"
    cp "$package_dir/package.json" "$package_lock" "$tools/"
    NPM_CONFIG_USERCONFIG=/dev/null NPM_CONFIG_CACHE="$CACHE_ROOT/npm" \
        npm ci --prefix "$tools" --omit=dev --ignore-scripts --no-audit --no-fund
    PLAYWRIGHT_BROWSERS_PATH="$PLAYWRIGHT_BROWSERS_PATH" "$cli" install chromium webkit
}

run_ui() {
    local browser=${PICA_BROWSER:-both}
    local engines=()
    case "$browser" in
        both) engines=(chromium webkit) ;;
        chromium|webkit) engines=("$browser") ;;
        *) die "PICA_BROWSER must be both, chromium, or webkit" ;;
    esac

    local batch_size=${PICA_UI_BATCH_SIZE:-25}
    [[ "$batch_size" =~ ^[0-9]+$ ]] \
        || die "PICA_UI_BATCH_SIZE must be a non-negative integer"
    local concurrency=${PICA_UI_CONCURRENCY:-1}
    [[ "$concurrency" =~ ^[1-9][0-9]*$ ]] \
        || die "PICA_UI_CONCURRENCY must be a positive integer"
    local timeout_ms=${PICA_UI_TIMEOUT_MS:-1800000}
    [[ "$timeout_ms" =~ ^[1-9][0-9]*$ ]] \
        || die "PICA_UI_TIMEOUT_MS must be a positive integer"
    local reporter=${PICA_UI_REPORTER:-dot}
    [[ "$reporter" =~ ^[a-z][a-z0-9-]*$ ]] \
        || die "PICA_UI_REPORTER must be a reporter name such as dot or spec"

    local files=()
    if (($# > 0)); then
        local path
        for path in "$@"; do
            [[ "$path" != -* ]] || die "UI test paths may not start with -: $path"
            [[ "$path" != /* ]] || die "UI test paths must be repo-relative: $path"
            if [[ -f "$path" ]]; then
                files+=("$path")
            elif [[ -d "$path" ]]; then
                local found
                while IFS= read -r found; do
                    files+=("$found")
                done < <(find "$path" -maxdepth 1 -type f -name '*.test.cjs' -print | LC_ALL=C sort)
            else
                die "UI test path not found: $path"
            fi
        done
    else
        local found
        while IFS= read -r found; do
            files+=("$found")
        done < <(find internal/gui/tests -maxdepth 1 -type f -name '*.test.cjs' -print | LC_ALL=C sort)
    fi
    if ((${#files[@]} == 0)); then
        die "no GUI test files selected"
    fi

    local shard=${PICA_UI_SHARD:-}
    if [[ -n "$shard" ]]; then
        [[ "$shard" =~ ^([1-9][0-9]*)/([1-9][0-9]*)$ ]] \
            || die "PICA_UI_SHARD must be a 1-based I/N value, such as 2/10"
        local shard_index=${BASH_REMATCH[1]}
        local shard_count=${BASH_REMATCH[2]}
        (( shard_index <= shard_count )) || die "PICA_UI_SHARD index must not exceed its shard count"
        local unsharded=${#files[@]}
        local selected=()
        local file_index
        mapfile -t files < <(printf '%s\n' "${files[@]}" | LC_ALL=C sort)
        for file_index in "${!files[@]}"; do
            if (( file_index % shard_count + 1 == shard_index )); then
                selected+=("${files[file_index]}")
            fi
        done
        files=("${selected[@]}")
        ((${#files[@]} > 0)) || die "PICA_UI_SHARD $shard selects no files from $unsharded tests"
        printf '==> ui: shard=%s selected=%d total=%d\n' "$shard" "${#files[@]}" "$unsharded"
    fi

    local total=${#files[@]}
    if (( batch_size == 0 )); then
        batch_size=$total
    fi

    local base_ref=${PICA_UI_BASE_SHA:-}
    if [[ -z "$base_ref" ]]; then
        base_ref=$(first_parent "$SRC_DIR" "$sha") \
            || die "could not read the commit object for $sha"
    fi
    if [[ -n "$base_ref" ]]; then
        [[ "$base_ref" =~ ^[0-9a-fA-F]{40}$ ]] \
            || die "PICA_UI_BASE_SHA must be an exact 40-character commit SHA"
        base_ref="${base_ref,,}"
        if ! git_safe -C "$SRC_DIR" cat-file -e "${base_ref}^{commit}" 2>/dev/null; then
            printf '==> fetching pinned screenshot baseline %s (depth 1)\n' "$base_ref"
            if ! git_safe -C "$SRC_DIR" fetch --depth=1 --no-tags origin "$base_ref" 2>&1 \
                | tee "$LOG_DIR/baseline.log"; then
                die "could not fetch pinned UI baseline $base_ref"
            fi
        fi
        git_safe -C "$SRC_DIR" cat-file -e "${base_ref}^{commit}" 2>/dev/null \
            || die "UI baseline $base_ref is not available in the checkout"
    fi

    if [[ -z "$base_ref" ]]; then
        die "no pinned UI baseline found; set PICA_UI_BASE_SHA for a root commit"
    fi
    export BASE_REF="$base_ref"
    printf '==> UI screenshot baseline %s\n' "$BASE_REF"

    local failures=0
    local last_rc=0
    local engine idx batch end rc
    local chunk label log
    for engine in "${engines[@]}"; do
        printf '==> ui: engine=%s files=%d batch_size=%d concurrency=%d\n' \
            "$engine" "$total" "$batch_size" "$concurrency"
        idx=0
        batch=0
        while (( idx < total )); do
            batch=$((batch + 1))
            end=$((idx + batch_size))
            if (( end > total )); then
                end=$total
            fi
            chunk=("${files[@]:idx:end-idx}")
            label=$(printf 'ui-%s-%03d' "$engine" "$batch")
            log="$LOG_DIR/${label}.log"
            printf '==> %s: %d file(s) -> %s\n' "$label" "${#chunk[@]}" "$log"
            set +e
            BROWSER="$engine" node --test \
                --test-concurrency="$concurrency" \
                --test-timeout="$timeout_ms" \
                --test-force-exit \
                --test-reporter="$reporter" \
                "${chunk[@]}" 2>&1 | tee "$log"
            rc=${PIPESTATUS[0]}
            set -e
            if (( rc != 0 )); then
                printf '==> %s failed (exit %d)\n' "$label" "$rc" >&2
                failures=$((failures + 1))
                last_rc=$rc
            fi
            idx=$end
        done
    done

    if (( failures != 0 )); then
        printf '==> ui: %d batch(es) failed\n' "$failures" >&2
        return "$last_rc"
    fi
}

if [[ "$(uname -s)" != Linux ]]; then
    die "the container entrypoint is Linux-only"
fi
if [[ "$(id -u)" == 0 ]]; then
    die "the test runner must run as a non-root user"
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
    go-vet|go-build|go-test|go|guards|site|ui) ;;
    *) die "unknown mode: $mode" ;;
esac

[[ "$sha" =~ ^[0-9a-fA-F]{40}$ ]] \
    || die "expected an exact 40-character commit SHA, got: $sha"
sha="${sha,,}"

case "$mode" in
    go-vet|go-test|ui)
        for arg in "$@"; do
            check_repo_path "$arg" \
                || die "$mode paths must be relative and stay inside the checkout: $arg"
        done
        ;;
    go|go-build|guards|site)
        if (($# != 0)); then
            die "$mode takes no path arguments"
        fi
        ;;
esac

for tool in go gofmt node bun git; do
    command -v "$tool" >/dev/null 2>&1 || die "missing required tool: $tool"
done

[[ "${GOPROXY:-}" =~ ^[^[:space:]@?#]*$ ]] \
    || die "GOPROXY must not contain whitespace, credentials, query strings or fragments"

mkdir -p "$CACHE_ROOT" 2>/dev/null \
    || die "cannot create cache root $CACHE_ROOT (check volume ownership)"
touch "$CACHE_ROOT/.write-test" 2>/dev/null \
    || die "cache root $CACHE_ROOT is not writable by uid $(id -u); fix its ownership or mode (the runner does not chmod it)"
rm -f "$CACHE_ROOT/.write-test"

for dir in "$HOME" "$XDG_CONFIG_HOME" "$XDG_CACHE_HOME" "$XDG_DATA_HOME" \
    "$XDG_STATE_HOME" "$TMPDIR" "$GOCACHE" "$GOMODCACHE" "$GOTMPDIR" "$LOG_DIR" \
    "$CACHE_ROOT/npm"; do
    mkdir -p "$dir" 2>/dev/null || die "cannot create $dir (check volume ownership)"
done
for dir in "$GOCACHE" "$GOMODCACHE" "$CACHE_ROOT/npm"; do
    touch "$dir/.write-test" 2>/dev/null \
        || die "cache directory $dir is not writable by uid $(id -u); fix its ownership or mode (the runner does not chmod it)"
    rm -f "$dir/.write-test"
done
touch "$LOG_DIR/.write-test" 2>/dev/null || die "log directory $LOG_DIR is not writable"
rm -f "$LOG_DIR/.write-test"

clone_repo "$sha"
cd "$SRC_DIR"
if [[ "$mode" == ui ]]; then
    prepare_host_ui
fi

case "$mode" in
    go-vet)
        run_go_vet "$@"
        ;;
    go-build)
        run_go_build
        ;;
    go-test)
        run_go_test "$@"
        ;;
    go)
        failed=()
        run_go_format || failed+=(go-format)
        run_go_vet || failed+=(go-vet)
        run_go_build || failed+=(go-build)
        run_go_test || failed+=(go-test)
        if ((${#failed[@]})); then
            printf '==> go: failed checks: %s\n' "${failed[*]}" >&2
            exit 1
        fi
        ;;
    guards)
        run_guards
        ;;
    site)
        run_site
        ;;
    ui)
        run_ui "$@"
        ;;
esac
