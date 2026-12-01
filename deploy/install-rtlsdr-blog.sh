#!/usr/bin/env bash
# Ported from SatWebReceiver scripts/install-rtlsdr-blog.sh (relicensed under Apache-2.0 by its author).
#
# Builds and installs the RTL-SDR Blog library (the release that drives the RTL-SDR Blog V4) from
# the tag and commit in deps.json, under /usr/local, and gives the dongle to the plugdev group.
# The library is GPL software: it is built on this machine and loaded at run time, never shipped
# with FD. Linux only. Needs administrator rights.
#
#   ./install-rtlsdr-blog.sh                 purge the distribution's librtlsdr, build, configure
#   ./install-rtlsdr-blog.sh --access-only   only udev rules, DVB-T blacklist and plugdev
#
# FD_DRY_RUN=1 prints the commands. FD_SDR_USER=<account> grants a service account instead.
set -euo pipefail

# shellcheck source=lib.sh
. "$(dirname "${BASH_SOURCE[0]}")/lib.sh"

RULES="/etc/udev/rules.d/rtl-sdr.rules"
BLACKLIST="/etc/modprobe.d/blacklist-rtlsdr-dvb.conf"

[ "$(uname -s)" = "Linux" ] || die "install-rtlsdr-blog.sh: Linux only"

usb_rules() {
    local id
    for id in $(deps usb.rtlsdr); do
        udev_rule_present "$id" && continue
        printf 'SUBSYSTEMS=="usb", ATTRS{idVendor}=="%s", ATTRS{idProduct}=="%s", ENV{ID_SOFTWARE_RADIO}="1", MODE="0660", GROUP="plugdev"\n' \
            "${id%:*}" "${id#*:}"
    done
}

# Idempotent. Rules written by the host installer or by the library are left alone.
setup_device_access() {
    local rules module
    rules="$(usb_rules)"
    if [ -n "$rules" ]; then
        printf '%s\n' "$rules" | write_root_file "$RULES"
        info "Installed the udev rules in $RULES"
    fi
    ensure_plugdev
    if ! dvb_blacklisted; then
        echo "blacklist dvb_usb_rtl28xxu" | write_root_file "$BLACKLIST"
        info "Blacklisted the DVB-T driver in $BLACKLIST"
    fi
    # Release a dongle the DVB-T driver already holds, without a reboot.
    for module in $(deps dvb_modules); do
        if module_loaded "$module"; then
            as_root rmmod "$module" || info "Could not unload $module: replug the dongle or reboot"
        fi
    done
    reload_udev
}

if [ "${1:-}" = "--access-only" ]; then
    setup_device_access
    info "RTL-SDR device access configured; replug the dongle if it is still reported as in use"
    exit 0
fi

TAG="$(deps rtlsdr_blog.tag)"
COMMIT="$(deps rtlsdr_blog.commit)"
REPO="$(deps rtlsdr_blog.repo)"
command -v apt-get >/dev/null 2>&1 || die "no apt-get here: build $REPO tag $TAG by hand, then run $0 --access-only"

info "Removing the distribution's librtlsdr packages, if any"
installed="$(dpkg-query -W -f='${Package} ${Status}\n' 'librtlsdr*' 'rtl-sdr' 2>/dev/null \
    | awk '$4 == "installed" {print $1}' || true)"
if [ -n "$installed" ]; then
    # Purging a library also removes whatever depends on it (a distribution dump1090 or
    # rtl_airband): simulate first and never take those along without a separate yes.
    # shellcheck disable=SC2086
    others="$(apt-get -s purge $installed 2>/dev/null | awk '$1 == "Purg" || $1 == "Remv" {print $2}' \
        | grep -Ev '^(librtlsdr|rtl-sdr)' | sort -u | tr '\n' ' ' || true)"
    if [ -n "$others" ]; then
        info "Removing the distribution's librtlsdr would ALSO remove: $others"
        { interactive && confirm "Remove them too?"; } || die "nothing was changed; remove or rebuild those programs first"
    fi
    # shellcheck disable=SC2086
    as_root apt-get purge -y $installed
fi

info "Installing the build dependencies"
# shellcheck disable=SC2046
as_root apt-get install -y $(deps rtlsdr_blog.build_packages)

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
run_cmd git clone --quiet --depth 1 --branch "$TAG" "$REPO" "$work/rtl-sdr-blog"
if [ "$FD_DRY_RUN" != "1" ]; then
    actual="$(git -C "$work/rtl-sdr-blog" rev-parse HEAD)"
    [ "$actual" = "$COMMIT" ] || die "tag $TAG is commit $actual, expected $COMMIT; nothing was installed"
else
    info "  (dry run) the clone must be commit $COMMIT"
fi

run_cmd cmake -S "$work/rtl-sdr-blog" -B "$work/build" -DINSTALL_UDEV_RULES=ON -DCMAKE_BUILD_TYPE=Release
run_cmd cmake --build "$work/build" -j "$(nproc)"
as_root cmake --install "$work/build"
as_root ldconfig

setup_device_access
info "RTL-SDR Blog library $TAG installed under /usr/local"
