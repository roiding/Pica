#!/usr/bin/env bash
set -euo pipefail
umask 022

SCRIPT_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
host_uid=$(id -u)
host_home=${HOME:-}
[[ -z "$host_home" || "$host_home" == / ]] || host_home=${host_home%/}
script_dir_real=$(cd -P -- "$SCRIPT_DIR" && pwd -P) || script_dir_real=$SCRIPT_DIR
bootstrap_tmp_root="/var/tmp/pica-test-$host_uid"
snapshot_mode=0
launcher_snapshot_dir=
created_temporary_dirs=()
result_written=
active_process_group=
source_dir=$script_dir_real
snapshot_parent=${script_dir_real%/*}
snapshot_base=${script_dir_real##*/}
if [[ "${PICA_TEST_HOST_SNAPSHOT:-}" == 1 &&
    -n "${PICA_TEST_HOST_SOURCE_DIR:-}" &&
    "$snapshot_parent" == "$bootstrap_tmp_root" &&
    "$snapshot_base" == launcher.* &&
    -f "$script_dir_real/run-host.sh" &&
    ! -L "$script_dir_real/run-host.sh" ]]; then
    snapshot_mode=1
    launcher_snapshot_dir=$script_dir_real
    source_dir=$PICA_TEST_HOST_SOURCE_DIR
fi

for name in "${!GIT_@}"; do
    unset "$name"
done
export GIT_TERMINAL_PROMPT=0
export GIT_CONFIG_NOSYSTEM=1
export GIT_CONFIG_GLOBAL=/dev/null
export GIT_CONFIG_SYSTEM=/dev/null
export GIT_NO_REPLACE_OBJECTS=1
export GIT_ASKPASS=/bin/false
export GIT_SSH_COMMAND=false

die() {
    printf 'pica-test-host: %s\n' "$*" >&2
    exit 2
}

git_safe() {
    git --no-replace-objects -c core.fsmonitor=false -c core.untrackedCache=false "$@"
}

snapshot_is_safe_to_remove() {
    local parent base parent_owner parent_mode snapshot_owner snapshot_mode resolved
    [[ -n "$launcher_snapshot_dir" ]] || return 1
    [[ -d "$launcher_snapshot_dir" && ! -L "$launcher_snapshot_dir" ]] || return 1
    parent=${launcher_snapshot_dir%/*}
    base=${launcher_snapshot_dir##*/}
    [[ "$parent" == "$bootstrap_tmp_root" && "$base" == launcher.* ]] || return 1
    [[ -d "$parent" && ! -L "$parent" ]] || return 1
    parent_owner=$(stat -c '%u' -- "$parent" 2>/dev/null) || return 1
    [[ "$parent_owner" == "$host_uid" ]] || return 1
    parent_mode=$(stat -c '%a' -- "$parent" 2>/dev/null) || return 1
    (( (8#$parent_mode & 077) == 0 )) || return 1
    resolved=$(cd -P -- "$parent" 2>/dev/null && pwd -P) || return 1
    [[ "$resolved" == "$parent" ]] || return 1
    snapshot_owner=$(stat -c '%u' -- "$launcher_snapshot_dir" 2>/dev/null) || return 1
    [[ "$snapshot_owner" == "$host_uid" ]] || return 1
    snapshot_mode=$(stat -c '%a' -- "$launcher_snapshot_dir" 2>/dev/null) || return 1
    (( (8#$snapshot_mode & 077) == 0 )) || return 1
    resolved=$(cd -P -- "$launcher_snapshot_dir" 2>/dev/null && pwd -P) || return 1
    [[ "$resolved" == "$launcher_snapshot_dir" ]]
}

cleanup_snapshot_on_exit() {
    snapshot_is_safe_to_remove || return 0
    rm -rf -- "$launcher_snapshot_dir" 2>/dev/null || true
}

if (( snapshot_mode )); then
    trap cleanup_snapshot_on_exit EXIT
fi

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

path_is_within() {
    local child=$1 parent=$2
    [[ "$parent" == / ]] && {
        [[ "$child" == /* ]]
        return
    }
    [[ "$child" == "$parent" || "$child" == "$parent"/* ]]
}

forbid_overlap() {
    local left_label=$1 left=$2 right_label=$3 right=$4
    if path_is_within "$left" "$right" || path_is_within "$right" "$left"; then
        die "$left_label $left overlaps $right_label $right"
    fi
}

forbid_inside() {
    local child_label=$1 child=$2 parent_label=$3 parent=$4
    if path_is_within "$child" "$parent"; then
        die "$child_label $child must not be inside or equal to $parent_label $parent"
    fi
}

check_not_broad_directory() {
    local label=$1 dir=$2 broad
    for broad in / /home /root /tmp /var /var/tmp /usr /etc /opt /data /data/home "$host_home"; do
        [[ -z "$broad" || "$dir" != "$broad" ]] \
            || die "$label must not be the broad directory $dir"
    done
}

resolved_safe_dir=
ensure_safe_directory() {
    local label=$1 path=$2 create_mode=${3:-} part current= normalized= owner mode
    local -a parts=()
    local IFS=/

    [[ "$path" == /* ]] || die "$label must be an absolute path: $path"
    [[ "$path" != *$'\n'* && "$path" != *$'\r'* ]] \
        || die "$label must not contain newlines: $path"
    [[ "$path" != / ]] || die "$label must not be /"
    read -r -a parts <<< "${path#/}" || true
    for part in "${parts[@]}"; do
        [[ -n "$part" ]] || continue
        [[ "$part" != . && "$part" != .. ]] \
            || die "$label must not contain . or .. components: $path"
        normalized+="/$part"
        current=$normalized
        if [[ -L "$current" ]]; then
            die "$label must not traverse a symlink: $current"
        fi
        if [[ ! -e "$current" ]]; then
            if [[ -n "$create_mode" ]]; then
                if ! mkdir -m "$create_mode" -- "$current" 2>/dev/null; then
                    [[ -L "$current" ]] && die "$label must not traverse a symlink: $current"
                    [[ -d "$current" ]] || die "$label could not create $current"
                fi
            elif ! mkdir -- "$current" 2>/dev/null; then
                [[ -L "$current" ]] && die "$label must not traverse a symlink: $current"
                [[ -d "$current" ]] || die "$label could not create $current"
            fi
        fi
        [[ -d "$current" && ! -L "$current" ]] \
            || die "$label component must be a real directory: $current"
        owner=$(stat -c '%u' -- "$current") || die "cannot stat $current"
        [[ "$owner" == "$host_uid" || "$owner" == 0 ]] \
            || die "$label component $current is owned by uid $owner; use a directory owned by uid $host_uid or root"
        mode=$(stat -c '%a' -- "$current") || die "cannot stat $current"
        if (( (8#$mode & 2) != 0 && (8#$mode & 01000) == 0 )); then
            die "$label component $current is world-writable (mode $mode)"
        fi
    done
    [[ -n "$normalized" ]] || die "$label must name a directory: $path"

    check_not_broad_directory "$label" "$normalized"
    [[ -d "$normalized" && ! -L "$normalized" ]] \
        || die "$label must be a real directory: $path"
    owner=$(stat -c '%u' -- "$normalized") || die "cannot stat $normalized"
    [[ "$owner" == "$host_uid" ]] \
        || die "$label $normalized is owned by uid $owner, not $host_uid"
    mode=$(stat -c '%a' -- "$normalized") || die "cannot stat $normalized"
    if (( (8#$mode & 2) != 0 )); then
        die "$label $normalized is world-writable (mode $mode)"
    fi
    [[ -w "$normalized" && -x "$normalized" ]] \
        || die "$label $normalized is not writable and searchable by uid $host_uid"
    resolved_safe_dir=$(cd -P -- "$normalized" && pwd -P) \
        || die "cannot resolve $label $normalized"
    [[ "$resolved_safe_dir" == "$normalized" ]] \
        || die "$label $normalized resolves through a symlink to $resolved_safe_dir"
}

check_private_directory_target() {
    local label=$1 path=$2 parent

    [[ "$path" == /* ]] || die "$label must be an absolute path: $path"
    parent=${path%/*}
    [[ -n "$parent" ]] || parent=/
    ensure_safe_directory "parent of $label" "$parent"
    [[ "$resolved_safe_dir" == "$parent" ]] \
        || die "parent of $label resolves unexpectedly: $parent -> $resolved_safe_dir"
    [[ ! -e "$path" && ! -L "$path" ]] || die "$label already exists: $path"
}

secure_private_directory() {
    local label=$1 path=$2 owner mode resolved

    [[ -d "$path" && ! -L "$path" ]] || die "$label must be a real directory: $path"
    chmod 0700 -- "$path" || die "cannot secure $label: $path"
    owner=$(stat -c '%u' -- "$path") || die "cannot stat $label: $path"
    [[ "$owner" == "$host_uid" ]] \
        || die "$label is owned by uid $owner, not $host_uid: $path"
    mode=$(stat -c '%a' -- "$path") || die "cannot stat $label: $path"
    (( (8#$mode & 077) == 0 )) || die "$label mode $mode is not private: $path"
    resolved=$(cd -P -- "$path" && pwd -P) || die "cannot resolve $label: $path"
    [[ "$resolved" == "$path" ]] \
        || die "$label resolves through a symlink: $path -> $resolved"
}

create_private_directory() {
    local label=$1 path=$2 temporary=${3:-0} tracked_index=-1

    check_private_directory_target "$label" "$path"
    if (( temporary )); then
        created_temporary_dirs+=("$path")
        tracked_index=$((${#created_temporary_dirs[@]} - 1))
    fi
    if ! mkdir -m 0700 -- "$path"; then
        if (( tracked_index >= 0 )); then
            unset "created_temporary_dirs[$tracked_index]"
        fi
        die "cannot create $label: $path"
    fi
    secure_private_directory "$label" "$path"
}

report_cleanup_warning() {
    local message=$1 output_log=

    printf 'pica-test-host: %s\n' "$message" >&2 || true
    output_log="${run_dir:-}/output.log"
    if [[ -n "${run_dir:-}" && -f "$output_log" && ! -L "$output_log" ]]; then
        printf 'pica-test-host: %s\n' "$message" >> "$output_log" 2>/dev/null || true
    fi
}

cleanup_created_temporary_dirs() {
    local index dir parent expected_parent parent_owner parent_mode owner mode resolved
    local count=${#created_temporary_dirs[@]}

    for ((index = count - 1; index >= 0; index--)); do
        dir=${created_temporary_dirs[index]}
        [[ -n "$dir" ]] || continue
        case "$dir" in
            "$work_root/$run_id") expected_parent=$work_root ;;
            "$work_dir/tools"|"$work_dir/browsers") expected_parent=$work_dir ;;
            "$home_root/$run_id") expected_parent=$home_root ;;
            "$tmp_root/r$$") expected_parent=$tmp_root ;;
            *) continue ;;
        esac
        parent=${dir%/*}
        [[ "$parent" == "$expected_parent" ]] || continue
        [[ -d "$parent" && ! -L "$parent" ]] || continue
        parent_owner=$(stat -c '%u' -- "$parent" 2>/dev/null) || continue
        [[ "$parent_owner" == "$host_uid" ]] || continue
        parent_mode=$(stat -c '%a' -- "$parent" 2>/dev/null) || continue
        (( (8#$parent_mode & 022) == 0 )) || continue
        resolved=$(cd -P -- "$parent" 2>/dev/null && pwd -P) || continue
        [[ "$resolved" == "$parent" ]] || continue
        [[ -d "$dir" && ! -L "$dir" ]] || continue
        owner=$(stat -c '%u' -- "$dir" 2>/dev/null) || continue
        [[ "$owner" == "$host_uid" ]] || continue
        mode=$(stat -c '%a' -- "$dir" 2>/dev/null) || continue
        [[ "$mode" == 700 ]] || continue
        resolved=$(cd -P -- "$dir" 2>/dev/null && pwd -P) || continue
        [[ "$resolved" == "$dir" ]] || continue
        if ! rm -rf -- "$dir"; then
            report_cleanup_warning "warning: temporary files could not all be removed"
        fi
    done
}

cleanup() {
    cleanup_created_temporary_dirs || true
    if snapshot_is_safe_to_remove; then
        if ! rm -rf -- "$launcher_snapshot_dir"; then
            report_cleanup_warning "warning: launcher snapshot could not be removed"
        fi
    fi
}

publish_result_file() {
    local source=$1 target=$2
    if [[ -e "$target" || -L "$target" ]]; then
        [[ -f "$target" && ! -L "$target" ]] \
            || return 1
    fi
    mv -T -- "$source" "$target"
}

write_result() {
    local rc=$1 result_tmp exit_tmp result_file exit_code_file target_index
    [[ -z "$result_written" ]] || return 0
    result_file="$run_dir/result.txt"
    exit_code_file="$run_dir/exit-code"
    result_tmp=$(mktemp -- "$run_dir/.result.txt.XXXXXX") || return 1
    if ! {
        printf 'mode=%s\n' "$mode"
        printf 'sha=%s\n' "$sha"
        printf 'runner_sha=%s\n' "$runner_sha"
        printf 'repo_url=%s\n' "$repo_url"
        printf 'cache=%s\n' "$cache_dir"
        printf 'scope=%s\n' "$scope"
        printf 'target_count=%d\n' "${#target_args[@]}"
        for target_index in "${!target_args[@]}"; do
            printf 'target_%d=%q\n' "$((target_index + 1))" "${target_args[$target_index]}"
        done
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
        printf 'exit_code=%s\n' "$rc"
        printf 'started=%s\n' "$started"
        printf 'finished=%s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)"
        printf 'output_log=%s\n' "$run_dir/output.log"
    } > "$result_tmp"; then
        rm -f -- "$result_tmp" || true
        return 1
    fi
    if ! exit_tmp=$(mktemp -- "$run_dir/.exit-code.XXXXXX"); then
        rm -f -- "$result_tmp" || true
        return 1
    fi
    if ! printf '%s\n' "$rc" > "$exit_tmp"; then
        rm -f -- "$result_tmp" "$exit_tmp" || true
        return 1
    fi
    if ! chmod 0600 -- "$result_tmp" "$exit_tmp"; then
        rm -f -- "$result_tmp" "$exit_tmp" || true
        return 1
    fi
    if [[ -e "$result_file" || -L "$result_file" ||
        -e "$exit_code_file" || -L "$exit_code_file" ]]; then
        rm -f -- "$result_tmp" "$exit_tmp" || true
        return 1
    fi
    if ! publish_result_file "$result_tmp" "$result_file"; then
        rm -f -- "$result_tmp" "$exit_tmp" || true
        return 1
    fi
    if ! publish_result_file "$exit_tmp" "$exit_code_file"; then
        rm -f -- "$exit_tmp" "$result_file" || true
        return 1
    fi
    result_written=1
    printf 'pica-test-host: exit=%d log=%s\n' "$rc" "$run_dir/output.log" >&2 || true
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

on_exit() {
    local rc=$?
    trap - EXIT
    trap '' INT HUP TERM
    stop_process_group "$active_process_group"
    active_process_group=
    if ! write_result "$rc"; then
        printf 'pica-test-host: warning: could not write result files\n' >&2 || true
    fi
    cleanup || true
    exit "$rc"
}

on_signal() {
    local signal=$1 rc=$2
    trap '' INT HUP TERM
    if [[ -f "$run_dir/output.log" && ! -L "$run_dir/output.log" ]]; then
        if ! printf 'pica-test-host: interrupted by SIG%s\n' "$signal" \
            | tee -a "$run_dir/output.log" >&2; then
            printf 'pica-test-host: warning: could not log SIG%s\n' "$signal" >&2 || true
        fi
    elif ! printf 'pica-test-host: interrupted by SIG%s\n' "$signal" >&2; then
        printf 'pica-test-host: warning: could not log SIG%s\n' "$signal" >&2 || true
    fi
    exit "$rc"
}

cache_die() {
    printf 'pica-test-host: %s\n' "$*" | tee -a "$run_dir/output.log" >&2 || true
    exit 2
}

check_cache_directory() {
    local dir=$1 marker marker_content owner mode cache_owner cache_mode
    local unexpected entry resolved probe

    [[ -d "$dir" && ! -L "$dir" ]] || cache_die "cache $dir must be a real directory"
    resolved=$(cd -P -- "$dir" && pwd -P) || cache_die "cannot resolve cache $dir"
    [[ "$resolved" == "$dir" ]] \
        || cache_die "cache $dir resolves through a symlink to $resolved"
    check_not_broad_directory "cache directory" "$dir"
    owner=$(stat -c '%u' -- "$dir") || cache_die "cannot stat cache $dir"
    [[ "$owner" == "$host_uid" ]] \
        || cache_die "cache $dir is owned by uid $owner, not $host_uid"
    mode=$(stat -c '%a' -- "$dir") || cache_die "cannot stat cache $dir"
    if (( (8#$mode & 8#22) != 0 )); then
        cache_die "cache $dir must not be group- or world-writable (mode $mode); use a dedicated cache directory"
    fi
    [[ -w "$dir" && -x "$dir" ]] \
        || cache_die "cache $dir is not writable and searchable by uid $host_uid"
    cache_owner=$owner
    cache_mode=$mode

    marker="$dir/.pica-test-cache"
    [[ ! -L "$marker" ]] || cache_die "cache marker $marker must not be a symlink"
    [[ ! -e "$marker" || -f "$marker" ]] \
        || cache_die "cache marker $marker must be a regular file"
    if [[ -e "$marker" ]]; then
        owner=$(stat -c '%u' -- "$marker") || cache_die "cannot stat cache marker $marker"
        [[ "$owner" == "$host_uid" ]] \
            || cache_die "cache marker $marker is owned by uid $owner, not $host_uid"
        mode=$(stat -c '%a' -- "$marker") || cache_die "cannot stat cache marker $marker"
        (( (8#$mode & 8#22) == 0 )) \
            || cache_die "cache marker $marker must not be group- or world-writable (mode $mode)"
        marker_content=$(<"$marker") \
            || cache_die "cannot read cache marker $marker"
        [[ "$marker_content" == "Pica dedicated remote-test cache." ]] \
            || cache_die "cache marker $marker does not contain the dedicated-cache marker text"
    fi

    unexpected=$(find "$dir" -xdev -mindepth 1 -maxdepth 1 \
        ! -name .pica-test-cache \
        ! \( -type d \( -name go-build -o -name go-mod -o -name npm \) \) \
        -print -quit) || cache_die "could not inspect cache $dir"
    [[ -z "$unexpected" ]] \
        || cache_die "cache $dir contains $unexpected; use a dedicated cache directory (marker: .pica-test-cache)"

    for entry in go-build go-mod npm; do
        if [[ -e "$dir/$entry" || -L "$dir/$entry" ]]; then
            [[ -d "$dir/$entry" && ! -L "$dir/$entry" ]] \
                || cache_die "cache entry $dir/$entry must be a real directory, not a symlink or file"
            owner=$(stat -c '%u' -- "$dir/$entry") \
                || cache_die "cannot stat cache entry $dir/$entry"
            [[ "$owner" == "$host_uid" ]] \
                || cache_die "cache entry $dir/$entry is owned by uid $owner, not $host_uid"
            mode=$(stat -c '%a' -- "$dir/$entry") \
                || cache_die "cannot stat cache entry $dir/$entry"
            (( (8#$mode & 8#22) == 0 )) \
                || cache_die "cache entry $dir/$entry must not be group- or world-writable (mode $mode)"
            [[ -w "$dir/$entry" && -x "$dir/$entry" ]] \
                || cache_die "cache entry $dir/$entry is not writable and searchable by uid $host_uid"
        fi
    done

    if [[ ! -e "$marker" ]]; then
        (set -o noclobber; printf 'Pica dedicated remote-test cache.\n' > "$marker") \
            || cache_die "cannot create the dedicated-cache marker $marker"
        [[ -f "$marker" && ! -L "$marker" ]] \
            || cache_die "cache marker $marker is not a regular file"
        owner=$(stat -c '%u' -- "$marker") || cache_die "cannot stat cache marker $marker"
        [[ "$owner" == "$host_uid" ]] \
            || cache_die "cache marker $marker is owned by uid $owner, not $host_uid"
        marker_content=$(<"$marker") \
            || cache_die "cannot read cache marker $marker"
        [[ "$marker_content" == "Pica dedicated remote-test cache." ]] \
            || cache_die "cache marker $marker was not created with the expected content"
    fi

    probe=$(mktemp -d -- "$dir/.pica-write-test.XXXXXX") \
        || cache_die "cache $dir cannot create a directory as uid $host_uid"
    rmdir -- "$probe" || cache_die "cache $dir left probe $probe behind"
    printf 'pica-test-host: cache=%s owner=%s mode=%s\n' \
        "$dir" "$cache_owner" "$cache_mode" | tee -a "$run_dir/output.log" >&2 || true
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
target_args=("$@")
scope=full
case "$mode" in
    go|go-vet|go-build|go-test|guards|site|ui) ;;
    *) die "unknown mode: $mode" ;;
esac
[[ "$sha" =~ ^[0-9a-fA-F]{40}$ ]] || die "expected an exact 40-character commit SHA"
sha=${sha,,}
if (( snapshot_mode )); then
    [[ "$source_dir" == /* ]] || die "launcher snapshot source directory must be absolute"
    [[ "$source_dir" != *$'\n'* && "$source_dir" != *$'\r'* ]] \
        || die "launcher snapshot source directory must not contain newlines"
    source_dir=$(cd -P -- "$source_dir" && pwd -P) \
        || die "launcher snapshot source directory is unavailable"
fi
runner_root=$(git_safe -C "$source_dir" rev-parse --show-toplevel 2>/dev/null) \
    || die "run-host.sh must be inside a clean Pica Git checkout"
runner_sha=$(git_safe -C "$runner_root" rev-parse HEAD)
[[ "$runner_sha" == "$sha" ]] \
    || die "runner checkout is $runner_sha, but the requested test SHA is $sha"
runner_rel=${source_dir#"$runner_root"/}
[[ "$runner_rel" != "$source_dir" && -n "$runner_rel" ]] \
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
        if ((${#target_args[@]} > 0)); then
            scope=targets
        fi
        ;;
    go|go-build|guards|site)
        (($# == 0)) || die "$mode takes no path arguments"
        ;;
esac

for tool in go node bun git tee env mktemp find flock; do
    command -v "$tool" >/dev/null 2>&1 || die "missing required tool: $tool"
done

runner_snapshot_entrypoint=
if (( snapshot_mode )); then
    snapshot_parent_dir=${launcher_snapshot_dir%/*}
    [[ -d "$snapshot_parent_dir" && ! -L "$snapshot_parent_dir" ]] \
        || die "private launcher temporary root is unavailable"
    [[ -d "$launcher_snapshot_dir" && ! -L "$launcher_snapshot_dir" ]] \
        || die "private launcher snapshot directory is unavailable"
    ensure_safe_directory "temporary root" "$snapshot_parent_dir"
    [[ "$resolved_safe_dir" == "$snapshot_parent_dir" ]] \
        || die "private launcher temporary root resolves unexpectedly"
    ensure_safe_directory "launcher snapshot" "$launcher_snapshot_dir"
    [[ "$resolved_safe_dir" == "$launcher_snapshot_dir" ]] \
        || die "private launcher snapshot directory resolves unexpectedly"
    snapshot_parent_mode=$(stat -c '%a' -- "$snapshot_parent_dir") \
        || die "cannot stat private launcher temporary root"
    (( (8#$snapshot_parent_mode & 077) == 0 )) \
        || die "private launcher temporary root must not be group- or world-accessible"
    snapshot_dir_mode=$(stat -c '%a' -- "$launcher_snapshot_dir") \
        || die "cannot stat private launcher snapshot directory"
    (( (8#$snapshot_dir_mode & 077) == 0 )) \
        || die "private launcher snapshot directory must not be group- or world-accessible"
    snapshot_entrypoint="$launcher_snapshot_dir/entrypoint.sh"
    [[ "${PICA_TEST_HOST_ENTRYPOINT:-}" == "$snapshot_entrypoint" ]] \
        || die "private launcher entrypoint metadata is incomplete"
    for name in run-host.sh entrypoint.sh; do
        snapshot_file="$launcher_snapshot_dir/$name"
        [[ -f "$snapshot_file" && ! -L "$snapshot_file" ]] \
            || die "private launcher snapshot $name must be a regular file"
        [[ "$(stat -c '%u' -- "$snapshot_file")" == "$host_uid" ]] \
            || die "private launcher snapshot $name has an unexpected owner"
        snapshot_file_mode=$(stat -c '%a' -- "$snapshot_file") \
            || die "cannot stat private launcher snapshot $name"
        (( (8#$snapshot_file_mode & 8#277) == 0 )) \
            || die "private launcher snapshot $name must not be writable or accessible by group or others"
        [[ -r "$snapshot_file" && -x "$snapshot_file" ]] \
            || die "private launcher snapshot $name is not readable and executable"
        committed_blob=$(git_safe -C "$runner_root" \
            rev-parse "$runner_sha:$runner_rel/$name") \
            || die "cannot read $name from commit $sha"
        [[ "$committed_blob" =~ ^[0-9a-f]{40}$ ]] \
            || die "invalid blob for $name at commit $sha"
        snapshot_blob=$(git_safe -C "$runner_root" \
            hash-object --no-filters -- "$snapshot_file") \
            || die "cannot hash private launcher snapshot $name"
        [[ "$snapshot_blob" == "$committed_blob" ]] \
            || die "private launcher snapshot $name does not match commit $sha"
    done
    runner_snapshot_entrypoint=$snapshot_entrypoint
fi

if (( ! snapshot_mode )); then
    ensure_safe_directory "temporary root" "$bootstrap_tmp_root" 0700
    bootstrap_tmp_root=$resolved_safe_dir
    chmod 0700 -- "$bootstrap_tmp_root" \
        || die "cannot secure temporary root: $bootstrap_tmp_root"
    launcher_snapshot_dir=$(mktemp -d -- "$bootstrap_tmp_root/launcher.XXXXXX") \
        || die "cannot create private launcher snapshot directory"
    trap cleanup_snapshot_on_exit EXIT
    ensure_safe_directory "launcher snapshot" "$launcher_snapshot_dir"
    launcher_snapshot_dir=$resolved_safe_dir
    snapshot_dir_mode=$(stat -c '%a' -- "$launcher_snapshot_dir") \
        || die "cannot stat private launcher snapshot directory"
    (( (8#$snapshot_dir_mode & 077) == 0 )) \
        || die "private launcher snapshot directory must not be group- or world-accessible"
    snapshot_launcher_blob=$(git_safe -C "$runner_root" \
        rev-parse "$runner_sha:$runner_rel/run-host.sh") \
        || die "cannot read run-host.sh from commit $sha"
    [[ "$snapshot_launcher_blob" =~ ^[0-9a-f]{40}$ ]] \
        || die "invalid blob for run-host.sh at commit $sha"
    snapshot_entrypoint_blob=$(git_safe -C "$runner_root" \
        rev-parse "$runner_sha:$runner_rel/entrypoint.sh") \
        || die "cannot read entrypoint.sh from commit $sha"
    [[ "$snapshot_entrypoint_blob" =~ ^[0-9a-f]{40}$ ]] \
        || die "invalid blob for entrypoint.sh at commit $sha"
    snapshot_script="$launcher_snapshot_dir/run-host.sh"
    if ! (set -o noclobber; git_safe -C "$runner_root" \
        cat-file blob "$snapshot_launcher_blob" > "$snapshot_script"); then
        rm -rf -- "$launcher_snapshot_dir" || true
        die "could not read run-host.sh from the verified runner commit"
    fi
    if [[ ! -f "$snapshot_script" || -L "$snapshot_script" ]]; then
        rm -rf -- "$launcher_snapshot_dir" || true
        die "launcher snapshot is not a regular file"
    fi
    if ! chmod 0500 -- "$snapshot_script"; then
        rm -rf -- "$launcher_snapshot_dir" || true
        die "cannot secure launcher snapshot"
    fi
    snapshot_actual_blob=$(git_safe -C "$runner_root" \
        hash-object --no-filters -- "$snapshot_script") || {
        rm -rf -- "$launcher_snapshot_dir" || true
        die "cannot verify launcher snapshot"
    }
    if [[ "$snapshot_actual_blob" != "$snapshot_launcher_blob" ]]; then
        rm -rf -- "$launcher_snapshot_dir" || true
        die "launcher snapshot does not match commit $sha"
    fi
    snapshot_entrypoint="$launcher_snapshot_dir/entrypoint.sh"
    if ! (set -o noclobber; git_safe -C "$runner_root" \
        cat-file blob "$snapshot_entrypoint_blob" > "$snapshot_entrypoint"); then
        rm -rf -- "$launcher_snapshot_dir" || true
        die "could not read entrypoint.sh from the verified runner commit"
    fi
    if [[ ! -f "$snapshot_entrypoint" || -L "$snapshot_entrypoint" ]] ||
        ! chmod 0500 -- "$snapshot_entrypoint"; then
        rm -rf -- "$launcher_snapshot_dir" || true
        die "cannot secure entrypoint snapshot"
    fi
    snapshot_actual_blob=$(git_safe -C "$runner_root" \
        hash-object --no-filters -- "$snapshot_entrypoint") || {
        rm -rf -- "$launcher_snapshot_dir" || true
        die "cannot verify entrypoint snapshot"
    }
    if [[ "$snapshot_actual_blob" != "$snapshot_entrypoint_blob" ]]; then
        rm -rf -- "$launcher_snapshot_dir" || true
        die "entrypoint snapshot does not match commit $sha"
    fi
    export PICA_TEST_HOST_SNAPSHOT=1
    export PICA_TEST_HOST_SOURCE_DIR="$source_dir"
    export PICA_TEST_HOST_ENTRYPOINT="$snapshot_entrypoint"
    bash_bin=$(command -v bash) \
        || die "bash is required to execute the private launcher snapshot"
    [[ "$bash_bin" == /* ]] || die "bash must resolve to an absolute path"
    if ! exec "$bash_bin" "$snapshot_script" "$mode" "$sha" "$@"; then
        rm -rf -- "$launcher_snapshot_dir" || true
        die "could not execute private launcher snapshot"
    fi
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

go_timeout=${PICA_GO_TIMEOUT:-30m}
race=${PICA_RACE:-0}
browser=${PICA_BROWSER:-both}
ui_base_sha=${PICA_UI_BASE_SHA:-}
ui_shard=${PICA_UI_SHARD:-}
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
            ui_baseline=$ui_base_sha
        else
            ui_baseline=$(first_parent "$runner_root" "$runner_sha") || ui_baseline=
            [[ -n "$ui_baseline" ]] || ui_baseline=none
        fi
        if [[ -n "$ui_shard" ]]; then
            [[ "$ui_shard" =~ ^([1-9][0-9]*)/([1-9][0-9]*)$ ]] \
                || die "PICA_UI_SHARD must be a 1-based I/N value, such as 2/10"
            (( BASH_REMATCH[1] <= BASH_REMATCH[2] )) \
                || die "PICA_UI_SHARD index must not exceed its shard count"
            if ((${#target_args[@]} == 0)); then
                scope=shard
            fi
        fi
        [[ "$ui_batch_size" =~ ^[0-9]+$ ]] \
            || die "PICA_UI_BATCH_SIZE must be a non-negative integer"
        [[ "$ui_concurrency" =~ ^[1-9][0-9]*$ ]] \
            || die "PICA_UI_CONCURRENCY must be a positive integer"
        [[ "$ui_timeout_ms" =~ ^[1-9][0-9]*$ ]] \
            || die "PICA_UI_TIMEOUT_MS must be a positive integer"
        [[ "$ui_reporter" =~ ^[a-z][a-z0-9-]*$ ]] \
            || die "PICA_UI_REPORTER must be a reporter name such as dot or spec"
        ;;
esac

check_path_layout() {
    local work_base="$state_dir/work" home_base="$state_dir/home"

    forbid_overlap "log root" "$log_root" "work root" "$work_base"
    forbid_overlap "log root" "$log_root" "HOME root" "$home_base"
    forbid_overlap "log root" "$log_root" "temporary root" "$tmp_root"
    forbid_inside "log root" "$log_root" "run directory" "$run_dir"

    forbid_overlap "cache directory" "$cache_dir" "work root" "$work_base"
    forbid_overlap "cache directory" "$cache_dir" "HOME root" "$home_base"
    forbid_inside "temporary root" "$tmp_root" "cache directory" "$cache_dir"
    forbid_inside "state directory" "$state_dir" "cache directory" "$cache_dir"
    forbid_inside "state directory" "$state_dir" "log root" "$log_root"
    forbid_overlap "state directory" "$state_dir" "temporary root" "$tmp_root"
    forbid_inside "state directory" "$state_dir" "run directory" "$run_dir"
    forbid_overlap "state directory" "$state_dir" "temporary directory" "$tmp_dir"

    forbid_overlap "log root" "$log_root" "cache directory" "$cache_dir"
    forbid_overlap "log root" "$log_root" "work directory" "$work_dir"
    forbid_overlap "log root" "$log_root" "HOME directory" "$home_dir"
    forbid_overlap "log root" "$log_root" "temporary directory" "$tmp_dir"

    forbid_overlap "cache directory" "$cache_dir" "work directory" "$work_dir"
    forbid_overlap "cache directory" "$cache_dir" "HOME directory" "$home_dir"
    forbid_overlap "cache directory" "$cache_dir" "temporary directory" "$tmp_dir"
    forbid_overlap "cache directory" "$cache_dir" "run directory" "$run_dir"

    forbid_overlap "work directory" "$work_dir" "HOME directory" "$home_dir"
    forbid_overlap "work directory" "$work_dir" "temporary directory" "$tmp_dir"
    forbid_overlap "work directory" "$work_dir" "run directory" "$run_dir"
    forbid_overlap "HOME directory" "$home_dir" "temporary directory" "$tmp_dir"
    forbid_overlap "HOME directory" "$home_dir" "run directory" "$run_dir"
    forbid_overlap "temporary directory" "$tmp_dir" "run directory" "$run_dir"
}

state_dir=${PICA_STATE_DIR:-/data/pica-test}
ensure_safe_directory "PICA_STATE_DIR" "$state_dir"
state_dir=$resolved_safe_dir
log_root=${PICA_LOG_DIR:-$state_dir/runs}
ensure_safe_directory "PICA_LOG_DIR" "$log_root"
log_root=$resolved_safe_dir

tmp_root="/var/tmp/pica-test-$host_uid"
ensure_safe_directory "temporary root" "$tmp_root" 0700
tmp_root=$resolved_safe_dir
chmod 0700 -- "$tmp_root" || die "cannot secure temporary root: $tmp_root"

cache_dir=${PICA_CACHE_DIR:-$state_dir/cache}
if [[ -n "${PICA_CACHE_DIR:-}" ]]; then
    [[ "$cache_dir" == /* ]] || die "PICA_CACHE_DIR must be an absolute path"
    [[ "$cache_dir" != *,* ]] || die "PICA_CACHE_DIR must not contain commas"
fi
ensure_safe_directory "cache directory" "$cache_dir"
cache_dir=$resolved_safe_dir

work_root="$state_dir/work"
home_root="$state_dir/home"

started=$(date -u +%Y-%m-%dT%H:%M:%SZ)
run_id="$(date -u +%Y%m%dT%H%M%SZ)-${mode}-${sha:0:12}-$$"
run_dir="$log_root/$run_id"
work_dir="$work_root/$run_id"
home_dir="$home_root/$run_id"
tmp_dir="$tmp_root/r$$"
tools_dir="$work_dir/tools"
browser_dir="$work_dir/browsers"

check_path_layout

lock_file="$state_dir/run.lock"
if [[ -L "$lock_file" ]]; then
    die "state lock must not be a symlink: $lock_file"
fi
if [[ -e "$lock_file" ]]; then
    [[ -f "$lock_file" ]] || die "state lock must be a regular file: $lock_file"
    [[ "$(stat -c '%u' -- "$lock_file")" == "$host_uid" ]] \
        || die "state lock $lock_file is owned by uid $(stat -c '%u' -- "$lock_file"), not $host_uid"
    lock_mode=$(stat -c '%a' -- "$lock_file") \
        || die "cannot stat state lock $lock_file"
    (( (8#$lock_mode & 8#22) == 0 )) \
        || die "state lock $lock_file must not be group- or world-writable (mode $lock_mode)"
fi
exec 9>>"$lock_file" || die "cannot open state lock $lock_file"
[[ -f "$lock_file" && ! -L "$lock_file" ]] \
    || die "state lock must be a regular file after opening: $lock_file"
[[ "$(stat -c '%u' -- "$lock_file")" == "$host_uid" ]] \
    || die "state lock $lock_file changed owner after opening"
chmod 0600 -- "$lock_file" || die "cannot secure state lock $lock_file"
if ! flock -n 9; then
    printf 'pica-test-host: waiting for the active run in this sandbox...\n' >&2
    flock 9
fi

ensure_safe_directory "work root" "$work_root"
[[ "$resolved_safe_dir" == "$work_root" ]] \
    || die "work root resolves unexpectedly: $work_root -> $resolved_safe_dir"
ensure_safe_directory "HOME root" "$home_root"
[[ "$resolved_safe_dir" == "$home_root" ]] \
    || die "HOME root resolves unexpectedly: $home_root -> $resolved_safe_dir"

check_private_directory_target "run directory" "$run_dir"
mkdir -m 0700 -- "$run_dir" || die "cannot create run directory: $run_dir"
trap on_exit EXIT
trap 'on_signal INT 130' INT
trap 'on_signal HUP 129' HUP
trap 'on_signal TERM 143' TERM
secure_private_directory "run directory" "$run_dir"

create_private_directory "run logs directory" "$run_dir/logs"
create_private_directory "work directory" "$work_dir" 1
create_private_directory "tools directory" "$tools_dir" 1
create_private_directory "browser directory" "$browser_dir" 1
create_private_directory "HOME directory" "$home_dir" 1
create_private_directory "temporary directory" "$tmp_dir" 1

(set -o noclobber; : > "$run_dir/output.log") \
    || die "cannot create output log: $run_dir/output.log"
[[ -f "$run_dir/output.log" && ! -L "$run_dir/output.log" ]] \
    || die "output log must be a regular file: $run_dir/output.log"
chmod 0600 -- "$run_dir/output.log" || die "cannot secure output log: $run_dir/output.log"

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

if [[ -z "$runner_snapshot_entrypoint" ]]; then
    runner_snapshot="$work_dir/runner"
    create_private_directory "runner snapshot" "$runner_snapshot"
    runner_snapshot_entrypoint="$runner_snapshot/entrypoint.sh"
    (set -o noclobber; git_safe -C "$runner_root" show "$runner_sha:$runner_rel/entrypoint.sh" \
        > "$runner_snapshot_entrypoint") \
        || die "could not read entrypoint.sh from the verified runner commit"
    [[ -f "$runner_snapshot_entrypoint" && ! -L "$runner_snapshot_entrypoint" ]] \
        || die "runner snapshot entrypoint is not a regular file"
    chmod 0500 -- "$runner_snapshot_entrypoint" \
        || die "cannot secure runner snapshot entrypoint"
fi

check_cache_directory "$cache_dir"
printf 'pica-test-host: mode=%s sha=%s runner_sha=%s repo=%s\n' \
    "$mode" "$sha" "$runner_sha" "$repo_url" | tee -a "$run_dir/output.log" || true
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
    "GIT_NO_REPLACE_OBJECTS=$GIT_NO_REPLACE_OBJECTS"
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
set -m
(
    set +m
    env -i "${runner_env[@]}" \
        "$runner_snapshot_entrypoint" "$mode" "$sha" "$@" 2>&1 \
        | tee -a "$run_dir/output.log"
    exit "${PIPESTATUS[0]}"
) &
active_process_group=$!
set +m
wait "$active_process_group"
rc=$?
active_process_group=
set -e
exit "$rc"
