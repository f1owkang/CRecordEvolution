#!/bin/sh
# 只提供输入事件，计时使用系统 timeout 和 /proc/uptime。
set -eu

repo=$(CDPATH='' cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
PATH="/usr/bin:/bin:$PATH"
export PATH

sed -n \
    -e '/^_rk_now()/,/^}/p' \
    -e '/^_rk_parse()/,/^}/p' \
    -e '/^read_key()/,/^}/p' \
    "$repo/customize.sh" >"$work/key-functions.sh"
. "$work/key-functions.sh"

mkdir -p "$work/bin" "$work/no-getevent" "$work/only-getevent"
cat >"$work/bin/getevent" <<'SH'
#!/bin/sh
n=0
if [ -f "$EVENT_COUNTS" ]; then read -r n <"$EVENT_COUNTS" || n=0; fi
n=$((n + 1))
printf '%s\n' "$n" >"$EVENT_COUNTS"
if [ ! -f "$EVENT_PLAN/$n" ]; then sleep 30; exit 0; fi
IFS='|' read -r delay event <"$EVENT_PLAN/$n"
[ "$delay" = 0 ] || sleep "$delay"
case "$event" in
@term) exit 143 ;;
@fail) exit 1 ;;
@empty) exit 0 ;;
*) printf '%s\n' "$event" ;;
esac
SH
chmod +x "$work/bin/getevent"
command cp "$work/bin/getevent" "$work/only-getevent/getevent"
chmod +x "$work/only-getevent/getevent"
PATH="$work/bin:$PATH"
export PATH

new_plan()
{
    name=$1
    EVENT_PLAN="$work/$name.plan"
    EVENT_COUNTS="$work/$name.counts"
    mkdir -p "$EVENT_PLAN"
    EVENT_TOTAL=0
    export EVENT_PLAN EVENT_COUNTS
}

plan()
{
    EVENT_TOTAL=$((EVENT_TOTAL + 1))
    printf '%s|%s\n' "$1" "$2" >"$EVENT_PLAN/$EVENT_TOTAL"
}

fail()
{
    printf 'FAIL %s: %s\n' "$name" "$*" >&2
    exit 1
}

assert_parse()
{
    actual=$(_rk_parse "$2")
    [ "$actual" = "$1" ] || fail "parse [$2] => [$actual], want [$1]"
}

name=parse
for state in DOWN 1 00000001; do
    assert_parse UP "/dev/input/event2: EV_KEY KEY_VOLUMEUP $state"
    assert_parse DOWN "/dev/input/event2: EV_KEY KEY_VOLUMEDOWN $state"
done
assert_parse UP 'EV_KEY KEY_VOLUMEUP DOWN'
for state in UP up 0 00000000 REPEAT repeat 2 00000002 HOLD UNKNOWN; do
    assert_parse '' "/dev/input/event2: EV_KEY KEY_VOLUMEUP $state"
    assert_parse '' "/dev/input/event2: EV_KEY KEY_VOLUMEDOWN $state"
done
assert_parse '' '/dev/input/event2: EV_KEY KEY_POWER DOWN'
assert_parse '' '/dev/input/event2: EV_MSC KEY_VOLUMEUP DOWN'
assert_parse '' 'not an event'
printf 'PASS parse down-values, releases, repeats and unknown events\n'

name=unrelated-events
new_plan "$name"
i=0
while [ "$i" -lt 15 ]; do
    plan 0 '/dev/input/event2: EV_KEY KEY_POWER DOWN'
    i=$((i + 1))
done
plan 0 '/dev/input/event2: EV_KEY KEY_VOLUMEUP DOWN'
result=$(read_key 10)
[ "$result" = UP ] || fail "result [$result] != [UP]"
printf 'PASS %s\n' "$name"

name=normal-timeout
new_plan "$name"
start=$(_rk_now)
result=$(read_key 1)
elapsed=$(( $(_rk_now) - start ))
[ "$result" = TIMEOUT ] || fail "result [$result] != [TIMEOUT]"
[ "$elapsed" -ge 100 ] || fail "timed out after $elapsed cs"
[ "$elapsed" -le 300 ] || fail "timeout overshot to $elapsed cs"
printf 'PASS %s (%s cs)\n' "$name" "$elapsed"

name=late-event
new_plan "$name"
plan 1 '/dev/input/event2: EV_KEY KEY_VOLUMEUP DOWN'
result=$(read_key 1)
[ "$result" = TIMEOUT ] || fail "result [$result] != [TIMEOUT]"
printf 'PASS %s\n' "$name"

name=early-failure
new_plan "$name"
plan 0 '@fail'
start=$(_rk_now)
result=$(read_key 5)
elapsed=$(( $(_rk_now) - start ))
[ "$result" = UNAVAILABLE ] || fail "result [$result] != [UNAVAILABLE]"
[ "$elapsed" -lt 400 ] || fail "failure looked like a timeout after $elapsed cs"
printf 'PASS %s\n' "$name"

name=empty-output
new_plan "$name"
plan 0 '@empty'
result=$(read_key 5)
[ "$result" = UNAVAILABLE ] || fail "result [$result] != [UNAVAILABLE]"
printf 'PASS %s\n' "$name"

name=signal-status-after-deadline
new_plan "$name"
plan 0.4 '/dev/input/event2: EV_KEY KEY_POWER DOWN'
plan 2.8 '@term'
start=$(_rk_now)
result=$(read_key 3)
elapsed=$(( $(_rk_now) - start ))
[ "$result" = TIMEOUT ] || fail "result [$result] != [TIMEOUT]"
[ "$elapsed" -ge 300 ] || fail "signal was accepted before deadline at $elapsed cs"
printf 'PASS %s (%s cs)\n' "$name" "$elapsed"

name=missing-getevent
new_plan "$name"
result=$(PATH="$work/no-getevent:/usr/bin:/bin"; export PATH; read_key 5)
[ "$result" = UNAVAILABLE ] || fail "result [$result] != [UNAVAILABLE]"
printf 'PASS %s\n' "$name"

name=missing-timeout
new_plan "$name"
result=$(PATH="$work/only-getevent"; export PATH; read_key 5)
[ "$result" = UNAVAILABLE ] || fail "result [$result] != [UNAVAILABLE]"
printf 'PASS %s\n' "$name"
