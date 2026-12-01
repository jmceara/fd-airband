#!/usr/bin/env bash
# Installs libairspy (BSD-3-Clause, the distribution package) and gives the Airspy to plugdev.
# Linux only; needs administrator rights. FD_DRY_RUN=1 prints the commands.
#   ./install-airspy.sh [--access-only]
set -euo pipefail

# shellcheck source=lib.sh
. "$(dirname "${BASH_SOURCE[0]}")/lib.sh"

RULES="/etc/udev/rules.d/52-airspy-fd.rules"

[ "$(uname -s)" = "Linux" ] || die "install-airspy.sh: Linux only"

if [ "${1:-}" != "--access-only" ]; then
    command -v apt-get >/dev/null 2>&1 || die "no apt-get here: install libairspy with your package manager, then run $0 --access-only"
    # shellcheck disable=SC2046
    as_root apt-get install -y $(deps apt.airspy)
fi

# The distribution package ships its own rules; ours only fill the gap.
rules=""
for id in $(deps usb.airspy); do
    udev_rule_present "$id" && continue
    rules="${rules}SUBSYSTEMS==\"usb\", ATTRS{idVendor}==\"${id%:*}\", ATTRS{idProduct}==\"${id#*:}\", MODE=\"0660\", GROUP=\"plugdev\""$'\n'
done
if [ -n "$rules" ]; then
    printf '%s' "$rules" | write_root_file "$RULES"
    info "Installed the udev rules in $RULES"
fi
ensure_plugdev
reload_udev
info "Airspy ready"
