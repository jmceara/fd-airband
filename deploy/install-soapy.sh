#!/usr/bin/env bash
# Installs SoapySDR (BSL-1.0) and its RTL-SDR and Airspy modules from the distribution packages.
# Linux only; needs administrator rights. FD_DRY_RUN=1 prints the commands.
set -euo pipefail

# shellcheck source=lib.sh
. "$(dirname "${BASH_SOURCE[0]}")/lib.sh"

[ "$(uname -s)" = "Linux" ] || die "install-soapy.sh: Linux only"
command -v apt-get >/dev/null 2>&1 || die "no apt-get here: install SoapySDR 0.8 with your package manager"
# shellcheck disable=SC2046
as_root apt-get install -y $(deps apt.soapy)
info "SoapySDR installed"
