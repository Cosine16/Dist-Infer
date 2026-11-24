#!/bin/sh
set -eu
umask 077
test -c /dev/net/tun
test -r /proc/self/status
test -d /sys/class/net
test -x /opt/field-tailscale/current/tailscaled
install -d -m 0700 /run/field-tailscale /var/lib/field-tailscale
exec /opt/field-tailscale/current/tailscaled \
    --socket=/run/field-tailscale/tailscaled.sock \
    --state=/var/lib/field-tailscale/tailscaled.state --tun=tailscale0
