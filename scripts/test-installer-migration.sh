#!/bin/sh
# Run with sh scripts/test-installer-migration.sh. All processes and module files are fixtures.
set -eu

repo=$(CDPATH='' cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
real_flock=$(command -v flock || :)
scanner="$work/scanner.test"
# Use the production scanner against a disposable process tree.
(cd "$repo" && go test -c -o "$scanner" ./cmd/batteryd)

# Redirect only the disposable installer copy. Keep the real descriptor check.
sed -e 's|/data/adb/modules/|${MOCK_OLD_ROOT}/|' \
    -e '/\/proc\/self\/fd\//b' -e 's|"/proc/|"${MOCK_PROC}/|g' \
    "$repo/customize.sh" >"$work/customize.sh"

cat >"$work/mocks.sh" <<'SH'
set -eu

mock_proc()
{
    pid=$1
    start=$2
    comm=$3
    executable=$4
    shift 4
    mkdir -p "$MOCK_PROC/$pid"
    printf '%s\n' "$comm" >"$MOCK_PROC/$pid/comm"
    printf '%s (%s) S 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 %s 0\n' "$pid" "$comm" "$start" >"$MOCK_PROC/$pid/stat"
    printf '%s\n' "$executable" >"$MOCK_PROC/$pid/exe"
    printf '%s\000' "$executable" "$@" >"$MOCK_PROC/$pid/cmdline"
}

getprop() { printf 'en-US\n'; }
abort() { printf '%s\n' "$*"; exit 1; }

readlink()
{
    case "$1" in
        "$MOCK_PROC/"*/exe) cat "$1" ;;
        *) command readlink "$@" ;;
    esac
}

kill()
{
    printf 'signal %s %s\n' "$1" "$2" >>"$MOCK_LOG"
    [ "$2" = 421 ] || return 1
    case "$MOCK_CASE" in
        failed_signal) [ "$1" = -TERM ] && return 1 ;;
        stubborn) [ "$1" = -TERM ] && return 0 ;;
        cannot_stop) return 0 ;;
        restart_after_stop)
            mock_proc 422 300 batteryd "$MOCK_OLD/bin/batteryd" daemon
            ;;
        reused_after_term)
            mock_proc 421 200 other /system/bin/other
            return 0
            ;;
    esac
    rm -rf "$MOCK_PROC/$2"
}

sleep()
{
    if [ "$MOCK_CASE" = failed_signal ]; then
        rm -rf "$MOCK_PROC/421"
    fi
}

flock()
{
    printf 'flock\n' >>"$MOCK_LOG"
    [ "$MOCK_CASE" != restart_before_lock ] || return 1
    [ "$MOCK_LOCK" -ef /proc/self/fd/9 ] || return 1
    if [ -n "$MOCK_REAL_FLOCK" ]; then "$MOCK_REAL_FLOCK" "$@"; fi
}

cp()
{
    if [ "$MOCK_CASE" = restart_before_backup ] && [ "$1" = -a ]; then
        mock_proc 422 300 batteryd "$MOCK_OLD/bin/batteryd" daemon
    fi
    command cp "$@"
}

mv()
{
    if [ "$MOCK_CASE" = replace_failure ]; then return 1; fi
    command mv "$@"
}

nohup()
{
    if [ "$MOCK_LOCK" -ef /proc/self/fd/9 ] ||
        { [ -n "$MOCK_REAL_FLOCK" ] && ! "$MOCK_REAL_FLOCK" -n "$MOCK_LOCK" true; }; then
        printf 'recovery inherited lock\n' >>"$MOCK_LOG"
    fi
    printf 'restart %s\n' "$*" >>"$MOCK_LOG"
    : >"$MOCK_LOG.restarted"
}

mkdir -p "$MOCK_PROC/self"
: >"$MOCK_PROC/self/stat"
mock_proc 1 1 init /system/bin/init
case "$MOCK_CASE" in
    no_pid) mock_proc 421 100 batteryd "$MOCK_OLD/bin/batteryd (deleted)" ;;
    no_pid_alias)
        mock_proc 421 100 alias "$MOCK_OLD/bin/batteryd" daemon
        printf 'alias\nwith newline\000daemon\000' >"$MOCK_PROC/421/cmdline"
        ;;
    stale_active) mock_proc 421 100 batteryd "$MOCK_OLD/bin/batteryd" daemon
                  mock_proc 422 200 other /system/bin/other
                  printf '422\n' >"$MOCK_LOCK" ;;
    invalid_active) mock_proc 421 100 batteryd "$MOCK_OLD/bin/batteryd" daemon
                    printf '4\n21\n' >"$MOCK_LOCK" ;;
    duplicate_collectors) mock_proc 421 100 batteryd "$MOCK_OLD/bin/batteryd" daemon
                          mock_proc 422 200 batteryd "$MOCK_OLD/bin/batteryd (deleted)" daemon
                          printf '421\n' >"$MOCK_LOCK" ;;
    unreadable_proc) mock_proc 421 100 batteryd "$MOCK_OLD/bin/batteryd" daemon
                     rm "$MOCK_PROC/421/exe" ;;
    unreadable_cmdline) mock_proc 421 100 alias "$MOCK_OLD/bin/batteryd (deleted)" daemon
                        rm "$MOCK_PROC/421/cmdline" ;;
    empty_subcommand) mock_proc 421 100 batteryd "$MOCK_OLD/bin/batteryd" '' ;;
    many_procs)
        p=10000
        while [ "$p" -lt 10300 ]; do
            mock_proc "$p" 200 other /system/bin/other
            p=$((p + 1))
        done
        ;;
    no_proc_visibility) rm "$MOCK_PROC/self/stat" ;;
    no_init_visibility) rm "$MOCK_PROC/1/comm" ;;
    recycled_idle) mock_proc 421 200 other /system/bin/other
                   printf '421\n' >"$MOCK_LOCK" ;;
    unrelated_same_exe)
        mock_proc 421 200 batteryd "$MOCK_OLD/bin/batteryd" history
        printf '421\n' >"$MOCK_LOCK"
        ;;
    newline_subcommand)
        mock_proc 421 200 batteryd "$MOCK_OLD/bin/batteryd"
        printf 'batteryd\000daemon\nother\000' >"$MOCK_PROC/421/cmdline"
        printf '421\n' >"$MOCK_LOCK"
        ;;
    stale_idle) printf '421\n' >"$MOCK_LOCK" ;;
    stopped_failure|failed_signal|stubborn|cannot_stop|reused_after_term|replace_failure|restart_after_stop)
        mock_proc 421 100 batteryd "$MOCK_OLD/bin/batteryd" daemon
        printf '421\n' >"$MOCK_LOCK" ;;
esac

. "$1"
SH

fail()
{
    printf 'FAIL %s: %s\n' "$name" "$*" >&2
    command cat "$case_dir/output" "$case_dir/calls" >&2
    exit 1
}

expect_call()
{
    grep -Eq "$1" "$case_dir/calls" || fail "missing call $1"
}

reject_call()
{
    if grep -Eq "$1" "$case_dir/calls"; then fail "unexpected call $1"; fi
}

run_case()
{
    name=$1
    case_dir="$work/$name"
    old_root="$case_dir/modules"
    old="$old_root/CRecordEvolution"
    new="$case_dir/new"
    mkdir -p "$old/data" "$old/bin" "$new/data" "$new/bin"
    command cp "$repo/module.prop" "$old/module.prop"
    command cp "$repo/module.prop" "$new/module.prop"
    printf 'source database\n' >"$old/data/battery.db"
    printf 'wal\n' >"$old/data/battery.db-wal"
    printf 'settings\n' >"$old/data/.settings"
    printf 'untouched\n' >"$new/data/existing"
    : >"$case_dir/calls"

    cat >"$new/bin/batteryd" <<'SH'
#!/bin/sh
set -eu
printf '%s\n' "$1" >>"$MOCK_LOG"
if [ "$1" = upgrade-collectors ]; then
    MSYS2_ENV_CONV_EXCL=CRE_INSTALLER_OLD_EXE CRE_INSTALLER_SCANNER=1 \
        CRE_INSTALLER_OLD_EXE="$MOCK_OLD/bin/batteryd" \
        exec "$MOCK_SCANNER" -test.run '^TestInstallerCollectorSubprocess$' -- "$MOCK_PROC" "$2"
fi
[ "$1" = backup ]
[ "$MOCK_LOCK" -ef /proc/self/fd/9 ]
if [ -n "$MOCK_REAL_FLOCK" ] && "$MOCK_REAL_FLOCK" -n "$MOCK_LOCK" true; then
    printf 'another caller obtained the lock\n' >>"$MOCK_LOG"
    exit 1
fi
case "$MOCK_CASE" in
    stopped_failure|idle_failure|failed_signal) exit 1 ;;
    lock_replaced_during_backup) mv "$MOCK_LOCK" "$MOCK_LOCK.unlinked"; : >"$MOCK_LOCK" ;;
esac
cp "$2" "$3"
SH
    chmod +x "$new/bin/batteryd"

    status=0
    MOCK_CASE="$name" MOCK_OLD="$old" MOCK_OLD_ROOT="$old_root" \
        MOCK_PROC="$case_dir/proc" MOCK_LOCK="$old/data/batteryd.lock" \
        MOCK_LOG="$case_dir/calls" MOCK_REAL_FLOCK="$real_flock" MOCK_SCANNER="$scanner" MODPATH="$new" \
        sh "$work/mocks.sh" "$work/customize.sh" >"$case_dir/output" 2>&1 || status=$?

    [ "$(command cat "$old/data/battery.db")" = 'source database' ] || fail 'source database changed'
    [ "$(command cat "$old/data/battery.db-wal")" = wal ] || fail 'source WAL changed'
    [ "$(command cat "$old/data/.settings")" = settings ] || fail 'source settings changed'
    reject_call '^another caller obtained the lock$|^recovery inherited lock$'
    case "$name" in
        no_pid|no_pid_alias|stale_active|invalid_active|duplicate_collectors|unreadable_proc|unreadable_cmdline|no_proc_visibility|no_init_visibility|cannot_stop|restart_after_stop|restart_before_lock|restart_before_backup|lock_replaced_during_backup)
            [ "$status" = 1 ] || fail 'upgrade should abort'
            grep -q 'Could not confirm the previous collector stopped' "$case_dir/output" || fail 'missing collector error'
            [ -f "$new/data/existing" ] || fail 'destination replaced'
            reject_call '^restart '
            case "$name" in
                cannot_stop) expect_call '^signal -TERM 421$'; expect_call '^signal -KILL 421$' ;;
                restart_after_stop) expect_call '^signal -TERM 421$'; reject_call '^signal -KILL ' ;;
                *) reject_call '^signal ' ;;
            esac
            if [ "$name" != lock_replaced_during_backup ]; then reject_call '^backup$'; fi
            [ "$name" != no_pid ] || [ ! -e "$old/data/batteryd.lock" ] || fail 'missing lock was recreated'
            ;;
        stopped_failure|idle_failure|failed_signal|replace_failure)
            [ "$status" = 1 ] || fail 'upgrade should abort'
            expect_call '^backup$'
            case "$name" in
                stopped_failure|replace_failure)
                    expect_call '^signal -TERM 421$'
                    attempts=0
                    while [ ! -f "$case_dir/calls.restarted" ] && [ "$attempts" -lt 3 ]; do
                        sleep 1
                        attempts=$((attempts + 1))
                    done
                    expect_call '^restart '
                    ;;
                *) reject_call '^restart ' ;;
            esac
            ;;
        *)
            [ "$status" = 0 ] || fail 'upgrade should succeed'
            expect_call '^backup$'
            cmp "$old/data/battery.db" "$new/data/battery.db" || fail 'backup missing'
            cmp "$old/data/.settings" "$new/data/.settings" || fail 'settings missing'
            [ ! -e "$new/data/battery.db-wal" ] || fail 'copied live WAL'
            [ ! -e "$new/data/batteryd.lock" ] || fail 'copied runtime lock'
            reject_call '^restart '
            [ "$(grep -c '^upgrade-collectors$' "$case_dir/calls")" = 4 ] || fail 'unexpected scan count'
            grep -q 'Checking that the previous collector is stopped' "$case_dir/output" || fail 'missing scan progress'
            grep -q 'Backing up and verifying previous data' "$case_dir/output" || fail 'missing backup progress'
            grep -q 'Installing the verified data' "$case_dir/output" || fail 'missing migration progress'
            case "$name" in
                stubborn) expect_call '^signal -TERM 421$'; expect_call '^signal -KILL 421$' ;;
                reused_after_term) expect_call '^signal -TERM 421$'; reject_call '^signal -KILL ' ;;
                *) reject_call '^signal ' ;;
            esac
            ;;
    esac
    for staged in "$new/data.new."*; do
        [ ! -e "$staged" ] || fail 'staging directory left behind'
    done
    printf 'PASS %s\n' "$name"
}

for scenario in no_pid no_pid_alias stale_active invalid_active duplicate_collectors unreadable_proc unreadable_cmdline \
    no_proc_visibility no_init_visibility idle stale_idle recycled_idle unrelated_same_exe newline_subcommand empty_subcommand \
    stopped_failure idle_failure failed_signal replace_failure stubborn cannot_stop reused_after_term \
    restart_after_stop restart_before_lock restart_before_backup lock_replaced_during_backup many_procs; do
    run_case "$scenario"
done

if [ -z "$real_flock" ]; then
    printf '%s\n' 'flock is mocked on this host; only the descriptor lifetime and simulated contention were checked.'
fi
