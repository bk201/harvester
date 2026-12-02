#!/bin/bash
# Create a systemd drop-in unit to run installer on the first console tty. e.g.,
# if a system is booted with `console=tty1 console=ttyS0` parameters, the 
# script replaces the default login prompt on tty1 wth the installer.


create_drop_in()
{
  DROP_IN_DIRECTORY=$1

  echo "Create installer drop-in in ${DROP_IN_DIRECTORY}..."
  mkdir -p ${DROP_IN_DIRECTORY} 
  {
  # The console runs a client of the installer API server, except with
  # the legacy UI, which must not run next to the server: both would start
  # an automatic install.
  if ! grep -q "harvester.installer.ui=legacy" /proc/cmdline; then
    cat <<"EOF"
[Unit]
Wants=harvester-installer.service
After=harvester-installer.service

EOF
  fi
  cat <<"EOF"
[Service]
EnvironmentFile=-/etc/rancher/installer/env

# Do not show kernel messages on this TTY, it messes up the installer UI
# NOTE: it doesn't work for serial console
ExecStartPre=/usr/bin/setterm --msg off

# Lower the console log level, so kernel messages are not printed on serial
# consoles either; emergency messages still are. Restore it on stop.
ExecStartPre=-/usr/bin/dmesg --console-off
ExecStopPost=-/usr/bin/dmesg --console-on

# Disable systemd messages before starting the installer
# See https://www.freedesktop.org/software/systemd/man/systemd.html#SIGRTMIN+21
# Send SIGRTMIN+21
ExecStartPre=/usr/bin/kill -s 55 1

# Enable systemd messager after stopping the installer
# Send SIGRTMIN+20
ExecStopPost=/usr/bin/kill -s 54 1

# clear the original command in getty@.service
ExecStart=

# override with the new command
ExecStart=-/sbin/agetty -n -l /usr/bin/start-installer.sh %I $TERM
EOF
  } > "${DROP_IN_DIRECTORY}/override.conf"

}


# Remove the installer drop-ins written on an earlier boot, so the
# installer does not also start on a console that is no longer the first
# one (/etc/systemd persists on installed nodes). Only the drop-ins are
# removed: getty.target.wants holds the links that start the gettys.
echo "Remove installer getty drop-ins..."
for dir in /etc/systemd/system/getty@*.service.d /etc/systemd/system/serial-getty@*.service.d; do
  [ -d "${dir}" ] || continue
  rm -f "${dir}/override.conf"
  rmdir --ignore-fail-on-non-empty "${dir}"
done

# reverse the ttys to start from the last one
read -r -a tty_list < /sys/class/tty/console/active

for TTY in "${tty_list[@]}"; do
  tty_num=${TTY#tty}

 #for arm64 the terminals are named /dev/ttyAMA*
 #skip /dev/ttyAMA* if an additional tty is present
 #on equinix metal /dev/ttyAMA is the only terminal available
 #so needs to be used as default option
  PLATFORM=$(uname -m)
  if [[ $PLATFORM == "aarch64" && ${#tty_list[@]} > 1 ]]
  then
    if  [[ $tty_num =~ ^AMA[0-9]+$ ]]; then
      continue
    fi
  fi

  # tty1 ~ tty64
  if [[ $tty_num =~ ^[0-9]+$ ]]; then
    create_drop_in "/etc/systemd/system/getty@${TTY}.service.d"
    
    break
  fi

 
  # might be serial console

  # check type is not 0
  tty_type=$(cat "/sys/class/tty/${TTY}/type")
  if [ "x${tty_type}" = "x0" ]; then
    continue
  fi
  
  create_drop_in "/etc/systemd/system/serial-getty@${TTY}.service.d"
  break
done
