#!/bin/sh
# Execute only the readiness function, never the installation commands.
set -eu
installer="$(dirname "$0")/openwrt-installer.sh"
{
    printf '%s\n' 'set -eu'
    sed -n '/^wait_healthy() {$/,/^}$/ { s/|| sleep 1/|| advance_test_clock 1/; p; }' "$installer"
    cat <<'TEST'
binary=fake_core
cfg=/test/config.yaml
advance_test_clock() {
    [ "$1" = 1 ] || exit 1
    tick=$((tick + 1))
}
service_running() {
    [ "$tick" -ge "$start" ] && [ "$tick" -lt "$stop" ]
}
fake_core() {
    [ "$*" = "-config /test/config.yaml -check-health" ] || exit 1
    checks=$((checks + 1))
    [ "$tick" -ge "$healthy" ]
}
check() {
    name=$1
    start=$2
    stop=$3
    healthy=$4
    tick=1
    checks=0
    status=0
    wait_healthy || status=$?
    if [ "$status:$tick:$checks" != "$5" ]; then
        echo "$name: expected $5, got $status:$tick:$checks" >&2
        exit 1
    fi
    echo "PASS $name"
}
# First running tick, first stopped tick, first healthy tick, status:tick:probes.
check immediate       1 100  1 0:1:1
check procd-delay     3 100  4 0:4:2
check original-limit  1 100 12 0:12:12
check loading-rules   1 100 23 0:23:23
check last-probe      1 100 60 0:60:60
check never-started  99 100  1 1:12:0
check stopped-late    1  17 18 1:17:16
check never-ready     1 100 61 1:60:60
TEST
} | sh
