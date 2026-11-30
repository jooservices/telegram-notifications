#!/bin/sh
set -eu

if [ "$#" -ne 1 ] || [ ! -x "$1" ]; then
    echo 'worker loop requires one executable worker path' >&2
    exit 2
fi

interval=${WORKER_POLL_SECONDS:-1}
case "$interval" in
    [1-9]|[1-5][0-9]|60) ;;
    *)
        echo 'WORKER_POLL_SECONDS must be an integer from 1 to 60' >&2
        exit 2
        ;;
esac

# systemd sends SIGTERM to the entire control group, including the child.
trap 'exit 0' TERM INT
while :; do
    "$1"
    sleep "$interval"
done
