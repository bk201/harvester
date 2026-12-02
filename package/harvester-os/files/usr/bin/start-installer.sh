#!/bin/bash -e

if [ -z "$TTY" ]; then
    export TTY=$(tty)
fi

export TERM=linux

SOCKET=/run/harvester-installer/api.sock

if grep -q "harvester.installer.ui=legacy" /proc/cmdline; then
    # The legacy console UI. setup-installer.sh does not start the
    # installer API server with it.
    harvester-installer
else
    # The installer API server (harvester-installer.service) is started
    # with this console; wait for its socket.
    for i in $(seq 1 60); do
        [ -S "$SOCKET" ] && break
        [ "$i" = 1 ] && echo "Waiting for the Harvester installer service..."
        sleep 1
    done

    if ! harvester-installer ui --socket "$SOCKET"; then
        # agetty starts this script again; do not retry in a tight loop.
        sleep 5
        exit 1
    fi
fi
# Do not allow bash prompt if the installer doesn't exit with status 0

# We're not starting the shell using /bin/login, so we need to set $HOME manually
export HOME=/root
bash -l
