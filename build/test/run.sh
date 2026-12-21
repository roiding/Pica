#!/usr/bin/env bash
# Host-side launcher for Pica's Linux remote test container. Refuses macOS:
# heavy suites run on the Linux remote host, never on the Mac.
set -euo pipefail
umask 022

SCRIPT_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)
script_path="$SCRIPT_DIR/${BASH_SOURCE[0]##*/}"
requested_snapshot_root=${PICA_RUNNER_SNAPSHOT_ROOT:-}
requested_runner_source=${PICA_RUNNER_SOURCE:-}
requested_runner_blob=${PICA_RUNNER_BLOB:-}
launcher_snapshot_root=
launcher_source=
launcher_blob=
snapshot_invocation=
runner_root=
launcher_cleanup_root=

cleanup_launcher_snapshot() {
    local root=${launcher_cleanup_root:-} parent base snapshot_tmp owner mode resolved
    [[ -n "$root" ]] || return 0
    [[ -d "$root" && ! -L "$root" ]] || return 0
    snapshot_tmp=${TMPDIR:-/var/tmp}
    snapshot_tmp=$(cd -- "$snapshot_tmp" 2>/dev/null && pwd -P) || return 0
    parent=${root%/*}
    base=${root##*/}
    [[ "$parent" == "$snapshot_tmp" && "$base" == pica-runner-launcher.* ]] \
        || return 0
    [[ -d "$parent" && ! -L "$parent" ]] || return 0
    resolved=$(cd -P -- "$parent" 2>/dev/null && pwd -P) || return 0
    [[ "$resolved" == "$parent" ]] || return 0
    owner=$(stat -c '%u' -- "$root" 2>/dev/null) || return 0
    [[ "$owner" == "$(id -u)" ]] || return 0
    mode=$(stat -c '%a' -- "$root" 2>/dev/null) || return 0
    [[ "$mode" == 700 ]] || return 0
    resolved=$(cd -P -- "$root" 2>/dev/null && pwd -P) || return 0
    [[ "$resolved" == "$root" ]] || return 0
    rm -rf -- "$root" || true
    launcher_cleanup_root=
}

trap cleanup_launcher_snapshot EXIT

for name in "${!GIT_@}"; do
    unset "$name"
done
export GIT_CONFIG_NOSYSTEM=1
export GIT_CONFIG_GLOBAL=/dev/null
export GIT_CONFIG_SYSTEM=/dev/null
export GIT_TERMINAL_PROMPT=0
export GIT_NO_REPLACE_OBJECTS=1
export GIT_ASKPASS=/bin/false
export GIT_SSH_COMMAND=false

die() {
    printf 'pica-test: %s\n' "$*" >&2
    exit 2
}

git_safe() {
    git --no-replace-objects -c core.fsmonitor=false -c core.untrackedCache=false "$@"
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

check_clean_absolute_path() {
    local name=$1 path=$2
    [[ "$path" == /* ]] || die "$name must be an absolute path"
    [[ "$path" == / || ( "$path" != */ && "$path" != *//* ) ]] \
        || die "$name must not have a trailing slash or repeated separators: $path"
    [[ "$path" != *"/../"* && "$path" != *"/./"* \
        && "$path" != */.. && "$path" != */. ]] \
        || die "$name must not contain . or .. components: $path"
    [[ "$path" != *[[:cntrl:]]* ]] \
        || die "$name must not contain control characters: $path"
}

check_real_directory() {
    local path=$1 name=${2:-path}
    [[ -d "$path" && ! -L "$path" ]] \
        || die "$name must be a real directory, not a symlink or file: $path"
}

check_owned_real_directory() {
    local path=$1 name=${2:-path}
    check_real_directory "$path" "$name"
    [[ "$(stat -c '%u' -- "$path")" == "$(id -u)" ]] \
        || die "$name is owned by uid $(stat -c '%u' -- "$path"), not $(id -u): $path"
}

check_managed_directory() {
    local path=$1 name=$2 parent=${3:-} resolved mode broad
    check_owned_real_directory "$path" "$name"
    resolved=$(cd -- "$path" && pwd -P)
    [[ "$resolved" == "$path" ]] \
        || die "$name contains a symlink component: $path resolves to $resolved"
    read -r mode < <(stat -c '%a' -- "$path")
    if (( (8#$mode & 8#22) != 0 )); then
        die "$name must not be group- or world-writable (mode $mode): $path"
    fi
    for broad in / /tmp /var/tmp /home /root /usr /etc /opt "${HOME:-}"; do
        [[ -z "$broad" || "$path" != "$broad" ]] \
            || die "$name must be a dedicated directory, not $broad"
    done
    [[ -z "$parent" ]] || check_managed_parent "$parent" "$name"
}

ensure_managed_directory() {
    local path=$1 name=$2 parent=${1%/*}
    check_clean_absolute_path "$name" "$path"
    [[ -n "$parent" ]] || parent=/
    if [[ ! -e "$path" && ! -L "$path" ]]; then
        check_managed_parent "$parent" "$name"
        mkdir -m 0700 -- "$path" \
            || die "cannot create $name at $path; create its parent with appropriate ownership first"
    fi
    check_managed_directory "$path" "$name" "$parent"
}

check_private_directory() {
    local path=$1 name=$2 mode
    check_owned_real_directory "$path" "$name"
    check_clean_absolute_path "$name" "$path"
    read -r mode < <(stat -c '%a' -- "$path")
    if (( (8#$mode & 8#77) != 0 )); then
        die "$name must be private to uid $(id -u), but has mode $mode: $path"
    fi
}

check_cache_parent() {
    local ancestor=$1 resolved owner mode
    check_real_directory "$ancestor" "existing ancestor of PICA_CACHE_DIR"
    resolved=$(cd -- "$ancestor" && pwd -P)
    [[ "$resolved" == "$ancestor" ]] \
        || die "existing ancestor of PICA_CACHE_DIR contains a symlink: $ancestor resolves to $resolved"
    read -r owner mode < <(stat -c '%u %a' -- "$ancestor")
    [[ "$owner" == 0 || "$owner" == "$(id -u)" || "$owner" == 10001 ]] \
        || die "existing ancestor of PICA_CACHE_DIR is owned by uid $owner; use a dedicated cache under a directory you control"
    if (( (8#$mode & 2) != 0 )); then
        die "existing ancestor of PICA_CACHE_DIR has world-writable mode $mode; use a dedicated cache under a directory you control"
    fi
}

check_managed_parent() {
    local parent=$1 name=$2 resolved mode owner
    check_real_directory "$parent" "parent of $name"
    resolved=$(cd -- "$parent" && pwd -P)
    [[ "$resolved" == "$parent" ]] \
        || die "parent of $name contains a symlink component: $parent resolves to $resolved"
    read -r mode owner < <(stat -c '%a %u' -- "$parent")
    [[ "$owner" == 0 || "$owner" == "$(id -u)" ]] \
        || die "parent of $name is owned by uid $owner, not root or $(id -u): $parent"
    if (( (8#$mode & 2) != 0 && (8#$mode & 8#1000) == 0 )); then
        die "parent of $name is world-writable without a sticky bit (mode $mode): $parent"
    fi
}

path_is_within() {
    local child=$1 parent=$2
    if [[ "$parent" == / ]]; then
        [[ "$child" == /* ]]
    else
        [[ "$child" == "$parent" || "$child" == "$parent"/* ]]
    fi
}

canonical_candidate() {
    local path=$1 name=$2 ancestor=$1 suffix= resolved
    while [[ ! -e "$ancestor" && ! -L "$ancestor" ]]; do
        suffix="/${ancestor##*/}$suffix"
        ancestor=$(dirname -- "$ancestor")
    done
    [[ -d "$ancestor" && ! -L "$ancestor" ]] \
        || die "$name has a non-directory or symlink path component: $ancestor"
    resolved=$(cd -- "$ancestor" && pwd -P) \
        || die "cannot resolve $name ancestor: $ancestor"
    [[ "$resolved" == "$ancestor" ]] \
        || die "$name contains a symlink component: $ancestor resolves to $resolved"
    if [[ -z "$suffix" ]]; then
        printf '%s\n' "$resolved"
    else
        printf '%s%s\n' "${resolved%/}" "$suffix"
    fi
}

existing_ancestor() {
    local ancestor=$1
    while [[ ! -e "$ancestor" && ! -L "$ancestor" ]]; do
        ancestor=$(dirname -- "$ancestor")
    done
    printf '%s\n' "$ancestor"
}

check_no_replace_refs() {
    local repo=$1 refs
    refs=$(git_safe -C "$repo" for-each-ref --format='%(refname)' refs/replace/) \
        || die "cannot read Git replace refs"
    [[ -z "$refs" ]] \
        || die "runner checkout has Git replace refs; remove them before testing: $refs"
}

runner_blob_at() {
    local repo=$1 commit=$2 path=$3 line mode type blob parsed_path
    line=$(git_safe -C "$repo" ls-tree -r --full-tree "$commit" -- "$path") \
        || return 1
    [[ -n "$line" && "$line" != *$'\n'* ]] || return 1
    IFS=$' \t' read -r mode type blob parsed_path <<< "$line" || return 1
    [[ "$mode" =~ ^[0-7]+$ && "$type" == blob \
        && "$blob" =~ ^[0-9a-f]{40}$ && "$parsed_path" == "$path" ]] \
        || return 1
    printf '%s\n' "$blob"
}

verify_runner_checkout() {
    local checkout=$1 top
    check_real_directory "$checkout" "verified runner checkout"
    top=$(git_safe -C "$checkout" rev-parse --show-toplevel 2>/dev/null) \
        || die "verified runner checkout is not a Git worktree"
    top=$(cd -- "$top" && pwd -P) \
        || die "cannot resolve the verified runner checkout"
    [[ "$top" == "$checkout" ]] \
        || die "verified runner checkout must be the Git top level"
    check_no_replace_refs "$checkout"
    [[ "$(git_safe -C "$checkout" rev-parse HEAD 2>/dev/null)" == "$sha" ]] \
        || die "verified runner checkout HEAD changed during startup"
}

detect_launcher_invocation() {
    local candidate resolved snapshot_parent snapshot_base snapshot_tmp
    [[ ! -L "$script_path" && -f "$script_path" ]] \
        || die "run.sh must be a regular file, not a symlink: $script_path"
    if [[ -z "$requested_snapshot_root" && -z "$requested_runner_source" \
        && -z "$requested_runner_blob" ]]; then
        return 0
    fi
    [[ -n "$requested_snapshot_root" && -n "$requested_runner_source" \
        && -n "$requested_runner_blob" ]] \
        || die "private launcher snapshot metadata is incomplete"
    candidate=$requested_snapshot_root
    resolved=$(cd -- "$candidate" 2>/dev/null && pwd -P) \
        || return 0
    if [[ "$script_path" == "$resolved/run.sh" ]]; then
        snapshot_tmp=${TMPDIR:-/var/tmp}
        snapshot_tmp=$(cd -- "$snapshot_tmp" 2>/dev/null && pwd -P) \
            || return 0
        snapshot_parent=${resolved%/*}
        snapshot_base=${resolved##*/}
        [[ "$snapshot_parent" == "$snapshot_tmp" &&
            "$snapshot_base" == pica-runner-launcher.* &&
            -d "$resolved" && ! -L "$resolved" &&
            "$(stat -c '%u' -- "$resolved" 2>/dev/null)" == "$(id -u)" &&
            "$(stat -c '%a' -- "$resolved" 2>/dev/null)" == 700 ]] || return 0
        launcher_snapshot_root=$resolved
        launcher_cleanup_root=$resolved
        launcher_source=$requested_runner_source
        launcher_blob=$requested_runner_blob
        snapshot_invocation=1
    fi
}

materialize_launcher() {
    local checkout=$1 rel=$2 root blob committed snapshot bash_bin unexpected snapshot_base
    shift 2
    verify_runner_checkout "$checkout"
    committed=$(runner_blob_at "$checkout" "$sha" "$rel/run.sh") \
        || die "cannot read $rel/run.sh from commit $sha"
    if [[ -n "$snapshot_invocation" ]]; then
        [[ "$launcher_blob" =~ ^[0-9a-f]{40}$ ]] \
            || die "private launcher snapshot has an invalid blob"
        [[ "$script_path" == "$launcher_snapshot_root/run.sh" ]] \
            || die "snapshot launcher must run from its private snapshot path"
        check_private_directory "$launcher_snapshot_root" "PICA_RUNNER_SNAPSHOT_ROOT"
        [[ -f "$script_path" && ! -L "$script_path" ]] \
            || die "private launcher snapshot must be a regular file"
        [[ "$committed" == "$launcher_blob" ]] \
            || die "snapshot blob does not match $rel/run.sh at $sha"
        blob=$(git_safe -C "$checkout" hash-object --no-filters -- "$script_path") \
            || die "cannot hash the private launcher snapshot"
        [[ "$blob" == "$launcher_blob" ]] \
            || die "private launcher snapshot content changed after verification"
        unexpected=$(find "$launcher_snapshot_root" -mindepth 1 -maxdepth 1 \
            ! -name run.sh -print -quit)
        [[ -z "$unexpected" ]] \
            || die "private launcher snapshot contains an unexpected entry: $unexpected"
        return 0
    fi
    [[ "$script_path" == "$checkout/$rel/run.sh" ]] \
        || die "run.sh must execute from $checkout/$rel/run.sh"
    [[ -f "$script_path" && ! -L "$script_path" ]] \
        || die "run.sh must be a regular file inside the verified checkout"
    blob=$(git_safe -C "$checkout" hash-object --no-filters -- "$script_path") \
        || die "cannot hash $script_path"
    [[ "$blob" == "$committed" ]] \
        || die "run.sh does not match the blob committed at $sha"
    snapshot_base=${TMPDIR:-/var/tmp}
    check_clean_absolute_path "snapshot temporary directory" "$snapshot_base"
    check_managed_parent "$snapshot_base" "launcher snapshot root"
    root=$(mktemp -d "$snapshot_base/pica-runner-launcher.XXXXXXXX") \
        || die "cannot create private launcher snapshot root"
    launcher_cleanup_root=$root
    chmod 0700 "$root"
    check_private_directory "$root" "launcher snapshot root"
    snapshot="$root/run.sh"
    git_safe -C "$checkout" cat-file blob "$committed" > "$root/.run.sh.tmp" \
        || die "cannot write private launcher snapshot"
    chmod 0500 "$root/.run.sh.tmp"
    mv -T -- "$root/.run.sh.tmp" "$snapshot" \
        || die "cannot publish private launcher snapshot"
    blob=$(git_safe -C "$checkout" hash-object --no-filters -- "$snapshot") \
        || die "cannot verify private launcher snapshot"
    [[ "$blob" == "$committed" ]] \
        || die "private launcher snapshot does not match $committed"
    bash_bin=$(command -v bash) \
        || die "bash is required to execute the private launcher snapshot"
    [[ "$bash_bin" == /* ]] || die "bash must resolve to an absolute path"
    export PICA_RUNNER_SNAPSHOT_ROOT="$root"
    export PICA_RUNNER_SOURCE="$checkout"
    export PICA_RUNNER_BLOB="$committed"
    exec "$bash_bin" "$snapshot" "$mode" "$sha" "$@"
}

check_cache_bind_source() {
    local dir=$1 marker=$1/.pica-test-cache owner group mode resolved unexpected
    local broad
    local marker_content marker_owner marker_mode name
    check_real_directory "$dir" "PICA_CACHE_DIR"
    resolved=$(cd -- "$dir" && pwd -P)
    [[ "$resolved" == "$dir" ]] \
        || die "PICA_CACHE_DIR contains a symlink component: $dir resolves to $resolved"
    for broad in / /home /root /tmp /var /var/tmp /usr /etc /opt "${HOME:-}"; do
        [[ -z "$broad" || "$dir" != "$broad" ]] \
            || die "PICA_CACHE_DIR must not be the broad host directory $dir"
    done
    read -r owner group mode < <(stat -c '%u %g %a' -- "$dir")
    [[ "$owner" == 0 || "$owner" == "$(id -u)" || "$owner" == 10001 ]] \
        || die "PICA_CACHE_DIR $dir is owned by uid $owner; it must be owned by root, $(id -u), or container uid 10001"
    if (( (8#$mode & 2) != 0 )); then
        die "PICA_CACHE_DIR $dir has world-writable mode $mode; use a dedicated cache directory"
    fi
    [[ ! -L "$marker" ]] \
        || die "PICA_CACHE_DIR marker $marker must not be a symlink"
    [[ ! -e "$marker" || -f "$marker" ]] \
        || die "PICA_CACHE_DIR marker $marker must be a regular file"
    if [[ -e "$marker" ]]; then
        read -r marker_owner marker_mode < <(stat -c '%u %a' -- "$marker")
        [[ "$marker_owner" == "$(id -u)" ]] \
            || die "PICA_CACHE_DIR marker $marker must be owned by uid $(id -u)"
        if (( (8#$marker_mode & 8#22) != 0 )); then
            die "PICA_CACHE_DIR marker $marker must not be group- or world-writable (mode $marker_mode)"
        fi
        marker_content=$(<"$marker")
        [[ "$marker_content" == "Pica dedicated remote-test cache." ]] \
            || die "PICA_CACHE_DIR marker $marker does not contain the dedicated-cache marker text"
    fi
    unexpected=$(find "$dir" -xdev -mindepth 1 -maxdepth 1 \
        ! -name .pica-test-cache \
        ! \( -type d \( -name go-build -o -name go-mod -o -name npm \) \) \
        -print -quit)
    [[ -z "$unexpected" ]] \
        || die "PICA_CACHE_DIR $dir contains $unexpected; use a dedicated cache directory (marker: .pica-test-cache)"
    for name in go-build go-mod npm; do
        if [[ -e "$dir/$name" || -L "$dir/$name" ]]; then
            [[ -d "$dir/$name" && ! -L "$dir/$name" ]] \
                || die "cache entry $dir/$name must be a real directory, not a symlink or file"
            read -r owner group mode < <(stat -c '%u %g %a' -- "$dir/$name")
            [[ "$owner" == 0 || "$owner" == "$(id -u)" || "$owner" == 10001 ]] \
                || die "cache entry $dir/$name is owned by uid $owner"
            if (( (8#$mode & 2) != 0 )); then
                die "cache entry $dir/$name is world-writable (mode $mode)"
            fi
        fi
    done
    if [[ -e "$marker" ]]; then
        return 0
    fi
    (set -o noclobber; printf 'Pica dedicated remote-test cache.\n' > "$marker") \
        || die "cannot create the dedicated-cache marker $marker"
    [[ -f "$marker" && ! -L "$marker" ]] \
        || die "PICA_CACHE_DIR marker $marker is not a regular file"
    read -r marker_owner marker_mode < <(stat -c '%u %a' -- "$marker")
    [[ "$marker_owner" == "$(id -u)" ]] \
        || die "PICA_CACHE_DIR marker $marker must be owned by uid $(id -u)"
    if (( (8#$marker_mode & 8#22) != 0 )); then
        die "PICA_CACHE_DIR marker $marker must not be group- or world-writable (mode $marker_mode)"
    fi
    marker_content=$(<"$marker")
    [[ "$marker_content" == "Pica dedicated remote-test cache." ]] \
        || die "PICA_CACHE_DIR marker $marker was not created with the expected content"
}

check_cache_writable_by_container() {
    local dir=$1 owner group mode user_bits group_bits other_bits
    read -r owner group mode < <(stat -c '%u %g %a' -- "$dir")
    user_bits=$(( (8#$mode >> 6) & 7 ))
    group_bits=$(( (8#$mode >> 3) & 7 ))
    other_bits=$(( 8#$mode & 7 ))
    if (( (other_bits & 2) != 0 )); then
        printf 'pica-test: cache=%s owner=%s:%s mode=%s is world-writable; use a dedicated cache directory\n' \
            "$dir" "$owner" "$group" "$mode" >&2
        return 1
    fi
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
  go        gofmt -l changed Go files, then go-vet, go-build, go-test
  guards    GUI source guards that need no browser
  site      regenerate docs indexes and run site tests
  ui        Playwright Chromium/WebKit suite (PICA_BROWSER=both|chromium|webkit)

Environment:
  PICA_REPO_URL       HTTPS public repo to clone (default https://github.com/roiding/Pica.git)
  PICA_IMAGE          Image tag (default pica-test:local)
  PICA_CACHE_VOLUME   Dedicated Go cache volume (default pica-test-cache)
  PICA_CACHE_DIR      Dedicated absolute host directory bind-mounted at /cache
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

detect_launcher_invocation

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
target_args=("$@")
scope=full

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
        if ((${#target_args[@]} > 0)); then
            scope=targets
        fi
        ;;
    go|go-build|guards|site)
        if (($# != 0)); then
            die "$mode takes no path arguments"
        fi
        ;;
esac

command -v docker >/dev/null 2>&1 || die "docker CLI is required on the Linux host"
command -v git >/dev/null 2>&1 || die "git is required on the Linux host"
command -v tar >/dev/null 2>&1 || die "tar is required to snapshot the verified runner context"
command -v flock >/dev/null 2>&1 \
    || die "flock is required so runs sharing PICA_STATE_DIR cannot overlap"

if [[ -n "$snapshot_invocation" ]]; then
    check_clean_absolute_path "PICA_RUNNER_SOURCE" "$launcher_source"
    runner_root=$(cd -- "$launcher_source" 2>/dev/null && pwd -P) \
        || die "verified runner checkout is unavailable: $launcher_source"
    [[ "$runner_root" == "$launcher_source" ]] \
        || die "verified runner checkout contains a symlink component: $launcher_source"
else
    runner_root=$(git_safe -C "$SCRIPT_DIR" rev-parse --show-toplevel 2>/dev/null) \
        || die "run.sh must be inside a clean Pica Git checkout"
fi
runner_root=$(cd -- "$runner_root" && pwd -P) \
    || die "run.sh must be inside a clean Pica Git checkout"
verify_runner_checkout "$runner_root"
runner_sha=$(git_safe -C "$runner_root" rev-parse HEAD)
[[ "$runner_sha" == "$sha" ]] \
    || die "runner checkout is $runner_sha, but the requested test SHA is $sha"
runner_rel=build/test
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
materialize_launcher "$runner_root" "$runner_rel"

image=${PICA_IMAGE:-pica-test:local}
[[ "$image" =~ ^[A-Za-z0-9][A-Za-z0-9_.:/-]*$ ]] \
    || die "PICA_IMAGE must be a valid image name without whitespace or control characters"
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
    check_clean_absolute_path "PICA_CACHE_DIR" "$cache_dir"
    [[ "$cache_dir" != *,* ]] || die "PICA_CACHE_DIR must not contain commas"
    [[ ! -L "$cache_dir" ]] || die "PICA_CACHE_DIR must not be a symlink: $cache_dir"
    [[ -z "${PICA_CACHE_VOLUME:-}" ]] \
        || die "set either PICA_CACHE_DIR or PICA_CACHE_VOLUME, not both"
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
[[ "$repo_url" =~ ^https://github\.com/[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9._-]+(\.git)?$ ]] \
    || die "PICA_REPO_URL must be a plain public GitHub HTTPS URL without credentials, query strings or fragments"

if [[ -n "${PICA_GOPROXY:-}" ]]; then
    [[ "$PICA_GOPROXY" =~ ^[^[:space:]@?#]+$ ]] \
        || die "PICA_GOPROXY must not contain whitespace, credentials, query strings or fragments"
fi

go_test_run=${PICA_GO_TEST_RUN:-}
if [[ -n "$go_test_run" ]]; then
    if [[ "$mode" == go-test || "$mode" == go ]]; then
        [[ ${#go_test_run} -le 512 ]] \
            || die "PICA_GO_TEST_RUN must be at most 512 characters"
        [[ "$go_test_run" != *$'\n'* && "$go_test_run" != *$'\r'* ]] \
            || die "PICA_GO_TEST_RUN must not contain newlines"
    fi
fi

ui_shard=${PICA_UI_SHARD:-}
if [[ "$mode" == ui && -n "$ui_shard" ]]; then
    [[ "$ui_shard" =~ ^([1-9][0-9]*)/([1-9][0-9]*)$ ]] \
        || die "PICA_UI_SHARD must be a 1-based I/N value, such as 2/10"
    (( BASH_REMATCH[1] <= BASH_REMATCH[2] )) \
        || die "PICA_UI_SHARD index must not exceed its shard count"
    if ((${#target_args[@]} == 0)); then
        scope=shard
    fi
fi

go_timeout=${PICA_GO_TIMEOUT:-30m}
race=${PICA_RACE:-0}
browser=${PICA_BROWSER:-both}
ui_base_sha=${PICA_UI_BASE_SHA:-}
ui_batch_size=${PICA_UI_BATCH_SIZE:-25}
ui_concurrency=${PICA_UI_CONCURRENCY:-1}
ui_timeout_ms=${PICA_UI_TIMEOUT_MS:-1800000}
ui_reporter=${PICA_UI_REPORTER:-dot}
ui_baseline=

case "$mode" in
    go-test|go)
        [[ "$go_timeout" =~ ^[0-9]+(ns|us|ms|s|m|h)$ ]] \
            || die "PICA_GO_TIMEOUT must be a Go duration such as 30m"
        [[ "$race" == 0 || "$race" == 1 ]] || die "PICA_RACE must be 0 or 1"
        ;;
    ui)
        case "$browser" in
            both|chromium|webkit) ;;
            *) die "PICA_BROWSER must be both, chromium, or webkit" ;;
        esac
        if [[ -n "$ui_base_sha" ]]; then
            [[ "$ui_base_sha" =~ ^[0-9a-fA-F]{40}$ ]] \
                || die "PICA_UI_BASE_SHA must be an exact 40-character commit SHA"
            ui_base_sha="${ui_base_sha,,}"
        fi
        [[ "$ui_batch_size" =~ ^[0-9]+$ ]] \
            || die "PICA_UI_BATCH_SIZE must be a non-negative integer"
        [[ "$ui_concurrency" =~ ^[1-9][0-9]*$ ]] \
            || die "PICA_UI_CONCURRENCY must be a positive integer"
        [[ "$ui_timeout_ms" =~ ^[1-9][0-9]*$ ]] \
            || die "PICA_UI_TIMEOUT_MS must be a positive integer"
        [[ "$ui_reporter" =~ ^[a-z][a-z0-9-]*$ ]] \
            || die "PICA_UI_REPORTER must be a reporter name such as dot or spec"
        ui_baseline=$ui_base_sha
        if [[ -z "$ui_baseline" ]]; then
            ui_baseline=$(first_parent "$runner_root" "$runner_sha") || ui_baseline=
            [[ -n "$ui_baseline" ]] || ui_baseline=none
        fi
        ;;
esac

home_real=$(cd -- "$HOME" && pwd -P) \
    || die "cannot resolve HOME"
state_dir=${PICA_STATE_DIR:-/var/tmp/pica-test}
log_root=${PICA_LOG_DIR:-$state_dir/runs}
check_clean_absolute_path "PICA_STATE_DIR" "$state_dir"
check_clean_absolute_path "PICA_LOG_DIR" "$log_root"
state_real=$(canonical_candidate "$state_dir" "PICA_STATE_DIR") \
    || die "cannot resolve PICA_STATE_DIR: $state_dir"
log_real=$(canonical_candidate "$log_root" "PICA_LOG_DIR") \
    || die "cannot resolve PICA_LOG_DIR: $log_root"
if [[ -n "$cache_dir" ]]; then
    cache_real=$(canonical_candidate "$cache_dir" "PICA_CACHE_DIR") \
        || die "cannot resolve PICA_CACHE_DIR: $cache_dir"
    for protected_real in "$home_real" "$runner_root" "$state_real" "$log_real"; do
        if path_is_within "$cache_real" "$protected_real" ||
            path_is_within "$protected_real" "$cache_real"; then
            die "PICA_CACHE_DIR $cache_dir must not overlap $protected_real"
        fi
    done
fi
ensure_managed_directory "$state_dir" "PICA_STATE_DIR"
ensure_managed_directory "$log_root" "PICA_LOG_DIR"

lock_file="$state_dir/run.lock"
if [[ -e "$lock_file" || -L "$lock_file" ]]; then
    [[ -f "$lock_file" && ! -L "$lock_file" ]] \
        || die "state lock must be a regular file, not a symlink or directory: $lock_file"
    [[ "$(stat -c '%u' -- "$lock_file")" == "$(id -u)" ]] \
        || die "state lock is not owned by uid $(id -u): $lock_file"
else
    (set -o noclobber; : > "$lock_file") \
        || die "cannot create the state lock: $lock_file"
fi
chmod 0600 "$lock_file"
exec 9>>"$lock_file"
if ! flock -n 9; then
    printf 'pica-test: waiting for the active run on this host...\n' >&2
    while ! flock -n 9; do
        sleep 1
    done
fi

if [[ -n "$cache_dir" ]]; then
    if [[ ! -e "$cache_dir" && ! -L "$cache_dir" ]]; then
        cache_ancestor=$(existing_ancestor "$cache_dir")
        check_cache_parent "$cache_ancestor"
        mkdir -m 0770 -- "$cache_dir" \
            || die "cannot create PICA_CACHE_DIR at $cache_dir"
    else
        cache_parent=${cache_dir%/*}
        [[ -n "$cache_parent" ]] || cache_parent=/
        check_cache_parent "$cache_parent"
    fi
    resolved_cache=$(cd -- "$cache_dir" && pwd -P) \
        || die "cannot resolve PICA_CACHE_DIR: $cache_dir"
    [[ "$resolved_cache" == "$cache_real" ]] \
        || die "PICA_CACHE_DIR changed while validating: $cache_dir"
    check_cache_bind_source "$cache_dir"
fi

started=$(date -u +%Y-%m-%dT%H:%M:%SZ)
run_id="$(date -u +%Y%m%dT%H%M%SZ)-${mode}-${sha:0:12}-$$"
run_dir="$log_root/$run_id"
logs_dir="$run_dir/logs"
output_log="$run_dir/output.log"
result_file="$run_dir/result.txt"
exit_code_file="$run_dir/exit-code"
container_cid_file="$run_dir/container.cid"
container_exit_file="$run_dir/.container-exit"
image_id=
result_written=
runner_context_root=
container_cid=
container_wait_pid=
container_logs_pid=
active_process_group=
signal_rc=

cleanup_runner_context() {
    local owner mode resolved
    [[ -n "$runner_context_root" && "$runner_context_root" == "$run_dir/.runner" ]] \
        || return 0
    [[ -d "$run_dir" && ! -L "$run_dir" ]] || return 0
    [[ "$(stat -c '%u' -- "$run_dir" 2>/dev/null)" == "$(id -u)" ]] || return 0
    [[ "$(stat -c '%a' -- "$run_dir" 2>/dev/null)" == 700 ]] || return 0
    [[ -d "$runner_context_root" && ! -L "$runner_context_root" ]] || return 0
    owner=$(stat -c '%u' -- "$runner_context_root" 2>/dev/null) || return 0
    [[ "$owner" == "$(id -u)" ]] || return 0
    mode=$(stat -c '%a' -- "$runner_context_root" 2>/dev/null) || return 0
    [[ "$mode" == 700 ]] || return 0
    resolved=$(cd -P -- "$runner_context_root" 2>/dev/null && pwd -P) || return 0
    [[ "$resolved" == "$runner_context_root" ]] || return 0
    rm -rf -- "$runner_context_root" || true
}

publish_result_file() {
    local source=$1 destination=$2
    [[ ! -d "$destination" && ! -L "$destination" ]] || return 1
    mv -T -- "$source" "$destination"
}

write_result() {
    local rc=$1 result_tmp exit_tmp target_index
    [[ -z "$result_written" ]] || return 0
    result_tmp=$(mktemp "$run_dir/.result.XXXXXXXX") \
        || {
            printf 'pica-test: warning: cannot create temporary result file\n' >&2
            return 1
        }
    exit_tmp=$(mktemp "$run_dir/.exit-code.XXXXXXXX") \
        || {
            rm -f -- "$result_tmp"
            printf 'pica-test: warning: cannot create temporary exit-code file\n' >&2
            return 1
        }
    chmod 0600 "$result_tmp" "$exit_tmp" \
        || {
            rm -f -- "$result_tmp" "$exit_tmp"
            return 1
        }
    if ! printf '%s\n' "$rc" > "$exit_tmp" ||
        ! {
        printf 'mode=%s\n' "$mode"
        printf 'sha=%s\n' "$sha"
        printf 'runner_sha=%s\n' "$runner_sha"
        printf 'repo_url=%s\n' "$repo_url"
        printf 'cache=%s\n' "$cache_desc"
        printf 'scope=%s\n' "$scope"
        printf 'target_count=%d\n' "${#target_args[@]}"
        for target_index in "${!target_args[@]}"; do
            printf 'target_%d=%q\n' "$((target_index + 1))" "${target_args[$target_index]}"
        done
        printf 'cpus=%s\n' "$cpus"
        printf 'memory=%s\n' "$memory"
        printf 'pids=%s\n' "$pids"
        printf 'shm=%s\n' "$shm"
        if [[ "$mode" == go-test || "$mode" == go ]]; then
            printf 'go_timeout=%s\n' "$go_timeout"
            printf 'race=%s\n' "$race"
            [[ -z "$go_test_run" ]] || printf 'go_test_run=%s\n' "$go_test_run"
        fi
        if [[ "$mode" == ui ]]; then
            printf 'browser=%s\n' "$browser"
            printf 'ui_baseline=%s\n' "$ui_baseline"
            [[ -z "$ui_shard" ]] || printf 'ui_shard=%s\n' "$ui_shard"
            printf 'ui_batch_size=%s\n' "$ui_batch_size"
            printf 'ui_concurrency=%s\n' "$ui_concurrency"
            printf 'ui_timeout_ms=%s\n' "$ui_timeout_ms"
            printf 'ui_reporter=%s\n' "$ui_reporter"
        fi
        printf 'image=%s\n' "$image"
        [[ -z "$image_id" ]] || printf 'image_id=%s\n' "$image_id"
        printf 'exit_code=%s\n' "$rc"
        printf 'started=%s\n' "$started"
        printf 'finished=%s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)"
        printf 'output_log=%s\n' "$output_log"
    } > "$result_tmp"; then
        rm -f -- "$result_tmp" "$exit_tmp"
        printf 'pica-test: warning: cannot write temporary result files\n' >&2
        return 1
    fi
    if [[ -e "$exit_code_file" || -L "$exit_code_file" ]] ||
        [[ -e "$result_file" || -L "$result_file" ]]; then
        rm -f -- "$result_tmp" "$exit_tmp"
        printf 'pica-test: warning: result path already exists\n' >&2
        return 1
    fi
    if ! publish_result_file "$result_tmp" "$result_file"; then
        rm -f -- "$result_tmp" "$exit_tmp"
        printf 'pica-test: warning: cannot publish result.txt atomically\n' >&2
        return 1
    fi
    if ! publish_result_file "$exit_tmp" "$exit_code_file"; then
        rm -f -- "$result_tmp"
        rm -f -- "$result_file"
        printf 'pica-test: warning: cannot publish exit-code atomically\n' >&2
        return 1
    fi
    result_written=1
    printf 'pica-test: exit=%d log=%s\n' "$rc" "$output_log" >&2
}

stop_process_group() {
    local pid=$1 attempt
    [[ -n "$pid" ]] || return 0
    kill -TERM -- "-$pid" 2>/dev/null || kill -TERM "$pid" 2>/dev/null || true
    for attempt in 1 2 3 4 5 6 7 8 9 10; do
        kill -0 "$pid" 2>/dev/null || break
        sleep 0.2
    done
    kill -KILL -- "-$pid" 2>/dev/null || kill -KILL "$pid" 2>/dev/null || true
    wait "$pid" 2>/dev/null || true
}

stop_container() {
    local cid=$container_cid cid_contents label_cids
    if [[ -z "$cid" && -f "$container_cid_file" && ! -L "$container_cid_file" ]]; then
        cid_contents=$(<"$container_cid_file")
        [[ "$cid_contents" =~ ^[0-9a-f]{64}$ ]] && cid=$cid_contents
    fi
    if [[ -z "$cid" ]]; then
        label_cids=
        label_cids=$(docker ps --all --no-trunc --quiet \
            --filter label=org.pica.managed=true \
            --filter "label=org.pica.run-id=$run_id" 2>/dev/null || true)
        if [[ "$label_cids" =~ ^[0-9a-f]{64}$ ]]; then
            cid=$label_cids
        fi
    fi
    if [[ -n "$cid" ]]; then
        if ! docker stop --time=10 "$cid" >> "$output_log" 2>&1; then
            docker kill "$cid" >> "$output_log" 2>&1 || true
        fi
        docker wait "$cid" >/dev/null 2>&1 || true
        if [[ -n "$container_wait_pid" ]]; then
            kill "$container_wait_pid" 2>/dev/null || true
            wait "$container_wait_pid" 2>/dev/null || true
            container_wait_pid=
        fi
        if [[ -n "$container_logs_pid" ]]; then
            kill "$container_logs_pid" 2>/dev/null || true
            wait "$container_logs_pid" 2>/dev/null || true
            container_logs_pid=
        fi
        docker rm -f "$cid" >> "$output_log" 2>&1 || true
        container_cid=
    else
        if [[ -n "$container_wait_pid" ]]; then
            kill "$container_wait_pid" 2>/dev/null || true
            wait "$container_wait_pid" 2>/dev/null || true
            container_wait_pid=
        fi
        if [[ -n "$container_logs_pid" ]]; then
            kill "$container_logs_pid" 2>/dev/null || true
            wait "$container_logs_pid" 2>/dev/null || true
            container_logs_pid=
        fi
    fi
    if [[ -f "$container_cid_file" || -L "$container_cid_file" ]]; then
        rm -f -- "$container_cid_file"
    fi
    if [[ -f "$container_exit_file" || -L "$container_exit_file" ]]; then
        rm -f -- "$container_exit_file"
    fi
}

finalize() {
    local rc=$1
    trap '' INT HUP TERM
    trap - EXIT
    stop_process_group "$active_process_group"
    active_process_group=
    stop_container || true
    write_result "$rc" || true
    cleanup_runner_context || true
    cleanup_launcher_snapshot || true
    exit "$rc"
}

finish() {
    exit "$1"
}

on_exit() {
    local rc=$?
    trap - EXIT
    if [[ -n "$signal_rc" ]]; then
        rc=$signal_rc
    fi
    finalize "$rc"
}

on_signal() {
    local signal=$1 rc=$2
    if [[ -z "$signal_rc" ]]; then
        signal_rc=$rc
    fi
    trap '' INT HUP TERM
    printf 'pica-test: interrupted by SIG%s\n' "$signal" >&2 || true
    if [[ -f "$output_log" && ! -L "$output_log" ]]; then
        printf 'pica-test: interrupted by SIG%s\n' "$signal" \
            >> "$output_log" 2>/dev/null || true
    fi
    exit "$signal_rc"
}

[[ ! -e "$run_dir" && ! -L "$run_dir" ]] \
    || die "run directory already exists: $run_dir"
mkdir -m 0700 -- "$run_dir" \
    || die "cannot create private run directory: $run_dir"
trap on_exit EXIT
trap 'on_signal INT 130' INT
trap 'on_signal HUP 129' HUP
trap 'on_signal TERM 143' TERM

mkdir -m 2730 -- "$logs_dir" \
    || die "cannot create run logs directory: $logs_dir"
chmod 2730 "$logs_dir"
for reserved in "$output_log" "$result_file" "$exit_code_file" \
    "$container_cid_file" "$container_exit_file" "$run_dir/.runner"; do
    [[ ! -e "$reserved" && ! -L "$reserved" ]] \
        || die "run directory contains a pre-existing entry: $reserved"
done
[[ "$(stat -c '%u:%g %a' -- "$logs_dir")" == "$(id -u):$host_gid 2730" ]] \
    || die "run logs directory has unexpected owner or mode: $logs_dir"
(set -o noclobber; : > "$output_log") \
    || die "cannot create run output log: $output_log"
[[ -f "$output_log" && ! -L "$output_log" ]] \
    || die "run output log must be a regular file: $output_log"
chmod 0600 "$output_log"
(set -o noclobber; : > "$container_exit_file") \
    || die "cannot create container exit-code file: $container_exit_file"
chmod 0600 "$container_exit_file"

if [[ -n "$check_cache" ]]; then
    if ! check_cache_writable_by_container "$cache_dir" 2>&1 | tee -a "$output_log"; then
        finish 2
    fi
fi

{
    printf 'pica-test: mode=%s sha=%s runner_sha=%s repo=%s image=%s\n' \
        "$mode" "$sha" "$runner_sha" "$repo_url" "$image"
    printf 'pica-test: cache=%s\n' "$cache_desc"
    printf 'pica-test: limits cpus=%s memory=%s pids=%s shm=%s\n' \
        "$cpus" "$memory" "$pids" "$shm"
} | tee -a "$output_log"

runner_context_root="$run_dir/.runner"
mkdir -m 0700 -- "$runner_context_root" \
    || finish 2
runner_context="$runner_context_root/$runner_rel"
mkdir -m 0700 -- "$runner_context_root/build" \
    || finish 2
mkdir -m 0700 -- "$runner_context" \
    || finish 2
if ! git_safe -C "$runner_root" archive --format=tar "$runner_sha" -- "$runner_rel" \
    | tar -x -C "$runner_context_root"; then
    printf 'pica-test: could not snapshot runner context from %s\n' "$runner_sha" \
        | tee -a "$output_log" >&2
    finish 2
fi
for runner_file in Dockerfile entrypoint.sh package.json package-lock.json; do
    [[ -f "$runner_context/$runner_file" && ! -L "$runner_context/$runner_file" ]] \
        || {
            printf 'pica-test: verified runner snapshot is incomplete or symlinked: %s\n' \
                "$runner_context/$runner_file" | tee -a "$output_log" >&2
            finish 2
        }
done
[[ "$(git_safe -C "$runner_root" hash-object --no-filters -- "$runner_context/entrypoint.sh")" == \
    "$(runner_blob_at "$runner_root" "$runner_sha" "$runner_rel/entrypoint.sh")" ]] \
    || {
        printf 'pica-test: runner snapshot entrypoint.sh does not match %s\n' "$runner_sha" \
            | tee -a "$output_log" >&2
        finish 2
    }

set +e
set -m
(
    set +m
    env \
        http_proxy= https_proxy= ftp_proxy= all_proxy= no_proxy= \
        HTTP_PROXY= HTTPS_PROXY= FTP_PROXY= ALL_PROXY= NO_PROXY= \
        docker build --build-arg "PICA_RUNNER_SHA=$runner_sha" \
        -f "$runner_context/Dockerfile" -t "$image" "$runner_context" 2>&1 \
        | tee -a "$output_log"
    exit "${PIPESTATUS[0]}"
) &
active_process_group=$!
set +m
wait "$active_process_group"
rc=$?
active_process_group=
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
            | tee -a "$output_log" >&2
        finish 2
    }
[[ "$inspected_image_id" =~ ^sha256:[0-9a-fA-F]{64}$ ]] \
    || {
        printf 'pica-test: image inspect returned an invalid ID: %s\n' "$inspected_image_id" \
            | tee -a "$output_log" >&2
        finish 2
    }
if [[ -z "$image_runner_sha" || "$image_runner_sha" == '<no value>' ]]; then
    printf 'pica-test: image is missing the org.pica.runner-sha label\n' \
        | tee -a "$output_log" >&2
    finish 2
fi
if [[ "$image_runner_sha" != "$runner_sha" ]]; then
    printf 'pica-test: image runner SHA %s does not match checkout %s; rebuild the image\n' \
        "$image_runner_sha" "$runner_sha" | tee -a "$output_log" >&2
    finish 2
fi
image_id=$inspected_image_id
printf 'pica-test: image_id=%s runner_sha=%s\n' "$image_id" "$image_runner_sha" \
    | tee -a "$output_log"

if [[ -z "$cache_dir" ]] && ! docker volume inspect "$cache_volume" >/dev/null 2>&1; then
    set +e
    docker volume create "$cache_volume" 2>&1 | tee -a "$output_log"
    rc=${PIPESTATUS[0]}
    set -e
    if (( rc != 0 )); then
        finish "$rc"
    fi
fi

env_args=(--env "PICA_REPO_URL=$repo_url")
if [[ "$mode" == go-test || "$mode" == go ]]; then
    env_args+=(
        --env "PICA_GO_TIMEOUT=$go_timeout"
        --env "PICA_RACE=$race"
    )
    [[ -z "$go_test_run" ]] || env_args+=(--env "PICA_GO_TEST_RUN=$go_test_run")
fi
if [[ "$mode" == ui ]]; then
    env_args+=(
        --env "PICA_BROWSER=$browser"
        --env "PICA_UI_BATCH_SIZE=$ui_batch_size"
        --env "PICA_UI_CONCURRENCY=$ui_concurrency"
        --env "PICA_UI_TIMEOUT_MS=$ui_timeout_ms"
        --env "PICA_UI_REPORTER=$ui_reporter"
    )
    [[ -z "$ui_base_sha" ]] || env_args+=(--env "PICA_UI_BASE_SHA=$ui_base_sha")
    [[ -z "$ui_shard" ]] || env_args+=(--env "PICA_UI_SHARD=$ui_shard")
fi
if [[ -n "${PICA_GOPROXY:-}" ]]; then
    env_args+=(--env "GOPROXY=$PICA_GOPROXY")
fi

[[ ! -e "$container_cid_file" && ! -L "$container_cid_file" ]] \
    || finish 2
set +e
set -m
(
    set +m
    docker run --detach --cidfile="$container_cid_file" --init \
        --label org.pica.managed=true \
        --label "org.pica.run-id=$run_id" \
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
        "$image_id" "$mode" "$sha" "$@" >> "$output_log" 2>&1
) &
active_process_group=$!
set +m
wait "$active_process_group"
rc=$?
active_process_group=
set -e
if (( rc != 0 )); then
    finish "$rc"
fi
[[ -f "$container_cid_file" && ! -L "$container_cid_file" ]] \
    || finish 2
container_cid=$(<"$container_cid_file")
[[ "$container_cid" =~ ^[0-9a-f]{64}$ ]] \
    || finish 2
docker logs --follow "$container_cid" >> "$output_log" 2>&1 &
container_logs_pid=$!
docker wait "$container_cid" > "$container_exit_file" 2>> "$output_log" &
container_wait_pid=$!
set +e
wait "$container_wait_pid"
wait_rc=$?
set -e
container_wait_pid=
container_exit=$(<"$container_exit_file")
printf '%s\n' "$container_exit" >> "$output_log"
if [[ ! "$container_exit" =~ ^[0-9]{1,3}$ ]] || (( container_exit > 255 )); then
    if (( wait_rc != 0 )); then
        finish "$wait_rc"
    fi
    finish 2
fi
wait "$container_logs_pid" 2>/dev/null || true
container_logs_pid=
rm -f -- "$container_exit_file"
docker rm -f "$container_cid" >> "$output_log" 2>&1 || true
container_cid=
rm -f -- "$container_cid_file"

finish "$container_exit"
