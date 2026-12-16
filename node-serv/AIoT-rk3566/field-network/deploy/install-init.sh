#!/system/bin/sh
# Run as root in the Android init mount namespace with a directory of reviewed rc files.
set -eu
staging=${1:?supply staging directory}
case "$staging" in /*) ;; *) exit 2 ;; esac
dir=/vendor/etc/init
names="rk3566_field_network.rc fieldnet-config.rc rk3566_tailscale.rc"
for name in $names; do
    test -s "$staging/$name"
    if [ -e "$dir/$name" ] && ! cmp -s "$dir/$name" "$staging/$name"; then
        echo "Existing definition differs: $name" >&2
        exit 1
    fi
done
# Refuse to remount a block-backed vendor partition.
flags=$(awk '$2=="/vendor"{fs=$3; f=$4} END{if(fs=="overlay") print f}' /proc/self/mounts)
test -n "$flags"
restore_ro=0
added=""
temporary=""
cleanup() {
    result=$?
    trap - EXIT
    if [ -n "$temporary" ]; then rm -f "$temporary"; fi
    if [ "$result" != 0 ]; then
        for name in $added; do rm -f "$dir/$name"; done
    fi
    sync
    if [ "$restore_ro" = 1 ]; then mount -o remount,ro /vendor || exit 1; fi
    exit "$result"
}
trap cleanup EXIT
case ",$flags," in *,ro,*) mount -o remount,rw /vendor; restore_ro=1 ;; esac
for name in $names; do
    if [ -f "$dir/$name" ]; then continue; fi
    temporary=$(mktemp "$dir/.field-install.XXXXXX")
    cat "$staging/$name" > "$temporary"
    chmod 0644 "$temporary"
    chown 0:0 "$temporary"
    mv "$temporary" "$dir/$name"
    temporary=""
    added="$added $name"
    restorecon "$dir/$name"
    cmp -s "$dir/$name" "$staging/$name"
done
