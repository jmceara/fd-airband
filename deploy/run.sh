#!/usr/bin/env bash
# Ported from SatWebReceiver run.sh (relicensed under Apache-2.0 by its author).
#
# Checks what the airband receiver needs on Linux (x86_64, ARM64) and macOS, offers to install and
# configure what is missing (always asking first), and starts it.
# Documentation: docs/en/installation.md.
#
#   ./run.sh [run] [-- receiver arguments]   check, offer, start (default)
#   ./run.sh setup [options]                 check and offer; do not start
#   ./run.sh check [options]                 check only; installs nothing; exit 1 if required missing
#
# Options: --config <airband.json>  --with rtlsdr|airspy|soapy|opus|ffmpeg|aplay (repeatable)
# FD_DRY_RUN=1 prints every command that would change the system and runs none.
set -euo pipefail

# shellcheck source=lib.sh
. "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
export FD_DRY_RUN

OS="${FD_OS:-$(uname -s)}"
# The app-local library folder: "native" beside the program (the built-in setup says which).
NATIVE_DIR="${FD_NATIVE_DIR:-$DEPLOY_DIR/native}"
ARCH="$(uname -m)"
COMMAND="run"
CONFIG=""
WITH=""
APP_ARGS=()

usage() { sed -n '3,14s/^# \{0,1\}//p' "${BASH_SOURCE[0]}"; }

parse_args() {
    case "${1:-}" in
        run | setup | check) COMMAND="$1"; shift ;;
        help | -h | --help) usage; exit 0 ;;
    esac
    while [ $# -gt 0 ]; do
        case "$1" in
            --config) [ $# -ge 2 ] || die "--config needs a path"; CONFIG="$2"; shift 2 ;;
            --with) [ $# -ge 2 ] || die "--with needs a name"; WITH="$WITH $2"; shift 2 ;;
            --) shift; APP_ARGS=("$@"); break ;;
            *) die "unknown argument: $1 (./run.sh help)" ;;
        esac
    done
    # The receiver's own -config wins over the default places.
    local i
    if [ -z "$CONFIG" ]; then
        for ((i = 0; i + 1 < ${#APP_ARGS[@]}; i++)); do
            case "${APP_ARGS[i]}" in -config | --config) CONFIG="${APP_ARGS[i + 1]}" ;; esac
        done
    fi
    if [ -z "$CONFIG" ]; then
        local candidate
        for candidate in "${AIRBAND_CONFIG:-}" ./airband.json "$FD_SYSROOT/etc/fd/airband/airband.json"; do
            if [ -n "$candidate" ] && [ -f "$candidate" ]; then CONFIG="$candidate"; break; fi
        done
    fi
}

# --- What the configuration and the USB bus ask for ----------------------------------------------
config_has() { # config_has <key> <value>
    [ -n "$CONFIG" ] && [ -f "$CONFIG" ] && grep -Eq "\"$1\"[[:space:]]*:[[:space:]]*\"$2\"" "$CONFIG"
}

with_listed() { case " $WITH " in *" $1 "*) return 0 ;; *) return 1 ;; esac; }

usb_plugged() { # usb_plugged <rtlsdr|airspy>
    local id device
    for device in "$FD_SYSROOT"/sys/bus/usb/devices/*; do
        [ -r "$device/idVendor" ] || continue
        for id in $(deps "usb.$1"); do
            if [ "$(cat "$device/idVendor"):$(cat "$device/idProduct")" = "$id" ]; then return 0; fi
        done
    done
    return 1
}

blog_v4_plugged() { grep -qs 'Blog V4' "$FD_SYSROOT"/sys/bus/usb/devices/*/product; }

need_rtlsdr() {
    with_listed rtlsdr && return 0
    usb_plugged rtlsdr && return 0
    config_has driver rtlsdr && return 0
    # No configuration yet, or one with no device: the RTL-SDR is the default receiver.
    [ -z "$CONFIG" ] || ! grep -Eq '"driver"[[:space:]]*:' "$CONFIG"
}
need_airspy() { with_listed airspy || usb_plugged airspy || config_has driver airspy; }
need_soapy() { with_listed soapy || config_has driver soapy; }
need_ffmpeg() { with_listed ffmpeg || config_has format mp3; }
need_aplay() { with_listed aplay || config_has type soundcard; }
# Icecast streams are Opus unless the output says mp3; file outputs say "opus".
need_opus() {
    with_listed opus || config_has format opus && return 0
    config_has type icecast && ! config_has format mp3
}

# --- Probes ---------------------------------------------------------------------------------------
# library_path <glob>: the first file where the receiver's loader looks.
library_path() {
    local dir file dirs
    if [ "$OS" = "Darwin" ]; then
        dirs="$NATIVE_DIR /opt/homebrew/lib /usr/local/lib /opt/local/lib"
    else
        dirs="$NATIVE_DIR /usr/local/lib /usr/local/lib64 /usr/lib/$ARCH-linux-gnu /usr/lib64 /usr/lib /lib/$ARCH-linux-gnu"
    fi
    for dir in $dirs; do
        [ "$dir" = "$NATIVE_DIR" ] || dir="$FD_SYSROOT$dir"
        for file in "$dir"/$1; do
            if [ -e "$file" ]; then printf '%s' "$file"; return 0; fi
        done
    done
    return 1
}

library_name() { # library_name <rtlsdr|airspy|soapy|opus>
    local base
    case "$1" in rtlsdr) base=librtlsdr ;; airspy) base=libairspy ;; soapy) base=libSoapySDR ;; opus) base=libopus ;; esac
    if [ "$OS" = "Darwin" ]; then printf '%s*.dylib' "$base"; else printf '%s.so*' "$base"; fi
}

# The distribution's librtlsdr before 2.0.2 does not drive the RTL-SDR Blog V4.
distro_rtlsdr_too_old() {
    case "$1" in */usr/local/*) return 1 ;; esac
    command -v dpkg-query >/dev/null 2>&1 || return 1
    local version
    version="$(dpkg-query -W -f='${Version}' librtlsdr0 2>/dev/null || dpkg-query -W -f='${Version}' librtlsdr2 2>/dev/null || true)"
    [ -n "$version" ] && dpkg --compare-versions "$version" lt 2.0.2
}

# --- Report ---------------------------------------------------------------------------------------
REQUIRED=()   # the receiver cannot use the configured hardware without these
WANTED=()     # a configured output or feature stays unavailable without these
PACKAGES=()   # apt or brew package names, installed in one step
STEP_LABELS=()
STEP_COMMANDS=()

ok() { printf '  [ok]       %s\n' "$*"; }
optional() { printf '  [optional] %s\n' "$*"; }
required() { printf '  [MISSING]  %s\n' "$*"; REQUIRED+=("$*"); }
wanted() { printf '  [MISSING]  %s\n' "$*"; WANTED+=("$*"); }

package_manager() { if [ "$OS" = "Darwin" ]; then echo brew; else echo apt; fi; }

need_packages() { # need_packages <deps.json name>
    local package
    for package in $(deps "$(package_manager).$1"); do
        case " ${PACKAGES[*]:-} " in *" $package "*) ;; *) PACKAGES+=("$package") ;; esac
    done
}

add_step() { # add_step <label> <command>; a repeated command is queued once
    local existing
    for existing in "${STEP_COMMANDS[@]:-}"; do [ "$existing" = "$2" ] && return 0; done
    STEP_LABELS+=("$1")
    STEP_COMMANDS+=("$2")
}

check_rtlsdr() {
    local path
    if path="$(library_path "$(library_name rtlsdr)")"; then
        if blog_v4_plugged && distro_rtlsdr_too_old "$path"; then
            required "librtlsdr at $path is too old for the RTL-SDR Blog V4 plugged in"
            add_step "Build and install the RTL-SDR Blog library $(deps rtlsdr_blog.tag) (replaces the distribution's librtlsdr)" \
                "bash \"$DEPLOY_DIR/install-rtlsdr-blog.sh\""
        else
            ok "librtlsdr ($path)"
        fi
    elif [ "$OS" = "Darwin" ]; then
        required "librtlsdr (RTL-SDR driver)"
        need_packages rtlsdr
    else
        required "librtlsdr (RTL-SDR driver)"
        add_step "Build and install the RTL-SDR Blog library $(deps rtlsdr_blog.tag) from $(deps rtlsdr_blog.repo)" \
            "bash \"$DEPLOY_DIR/install-rtlsdr-blog.sh\""
    fi
    [ "$OS" = "Linux" ] || return 0

    local id missing="" module loaded=""
    for id in $(deps usb.rtlsdr); do udev_rule_present "$id" || missing="$missing $id"; done
    for module in $(deps dvb_modules); do module_loaded "$module" && loaded="$loaded $module"; done
    local access=0
    if [ -n "$missing" ]; then required "udev rules for the RTL-SDR ($(echo $missing))"; access=1; else ok "udev rules (RTL-SDR)"; fi
    if ! dvb_blacklisted; then required "DVB-T kernel driver not blacklisted"; access=1; else ok "DVB-T driver blacklisted"; fi
    if [ -n "$loaded" ]; then required "DVB-T kernel modules loaded:$loaded"; access=1; fi
    check_plugdev || access=1
    if [ $access -eq 1 ]; then
        add_step "Configure the access to the RTL-SDR (udev rules, DVB-T blacklist, plugdev)" \
            "bash \"$DEPLOY_DIR/install-rtlsdr-blog.sh\" --access-only"
    fi
}

check_plugdev() {
    local user
    user="$(target_user)"
    if [ "$user" = "root" ] || in_group "$user" plugdev; then
        ok "user $user may open the dongles"
        return 0
    fi
    required "user $user is not in the plugdev group"
    return 1
}

check_airspy() {
    local path installer="bash \"$DEPLOY_DIR/install-airspy.sh\""
    if path="$(library_path "$(library_name airspy)")"; then
        ok "libairspy ($path)"
        [ "$OS" = "Linux" ] || return 0
        local id
        for id in $(deps usb.airspy); do
            if ! udev_rule_present "$id"; then
                required "udev rules for the Airspy ($id)"
                add_step "Configure the access to the Airspy" "$installer --access-only"
            fi
        done
    else
        required "libairspy (Airspy driver)"
        if [ "$OS" = "Linux" ]; then add_step "Install libairspy and its udev rules" "$installer"; else need_packages airspy; fi
    fi
}

check_soapy() {
    local path
    if path="$(library_path "$(library_name soapy)")"; then
        ok "SoapySDR ($path)"
    else
        required "SoapySDR 0.8 (soapy devices in the configuration)"
        if [ "$OS" = "Linux" ]; then add_step "Install SoapySDR and its modules" "bash \"$DEPLOY_DIR/install-soapy.sh\""; else need_packages soapy; fi
    fi
}

check_opus() {
    local path
    if path="$(library_path "$(library_name opus)")"; then
        ok "libopus ($path)"
    elif need_opus; then
        wanted "libopus (Opus outputs: Icecast, .ogg recordings)"
        need_packages opus
    else
        optional "libopus: needed only by Opus outputs"
    fi
}

check_program() { # check_program <program> <deps name> <need function> <what for>
    if command -v "$1" >/dev/null 2>&1; then
        ok "$1"
    elif "$3"; then
        wanted "$1 ($4)"
        need_packages "$2"
    else
        optional "$1: needed only for $4"
    fi
}

check_dependencies() {
    REQUIRED=(); WANTED=(); PACKAGES=(); STEP_LABELS=(); STEP_COMMANDS=()
    info "Dependency check ($OS $ARCH${CONFIG:+, $CONFIG})"
    case "$OS/$ARCH" in
        Linux/x86_64 | Linux/aarch64 | Darwin/arm64 | Darwin/x86_64) ;;
        *) die "unsupported system $OS $ARCH: 64-bit Linux or macOS is required" ;;
    esac
    if need_rtlsdr; then check_rtlsdr; else optional "RTL-SDR: not used by this configuration"; fi
    if need_airspy; then check_airspy; else optional "Airspy: no unit plugged in or configured (--with airspy)"; fi
    if need_soapy; then check_soapy; else optional "SoapySDR: not configured (--with soapy)"; fi
    check_opus
    check_program ffmpeg ffmpeg need_ffmpeg "MP3 recordings and MP3 Icecast streams"
    if [ "$OS" = "Linux" ]; then check_program aplay aplay need_aplay "the sound card output"; fi
    if config_has mode local; then
        optional "local transcription (whisper.cpp): not available in this version; nothing to install"
    fi
}

# --- Installation with confirmation ---------------------------------------------------------------
install_packages_command() {
    if [ "$OS" = "Darwin" ]; then
        echo "run_cmd brew install ${PACKAGES[*]}"
    else
        echo "as_root apt-get install -y ${PACKAGES[*]}"
    fi
}

offer_installation() {
    [ $((${#REQUIRED[@]} + ${#WANTED[@]})) -gt 0 ] || return 0
    if ! interactive; then
        [ ${#REQUIRED[@]} -eq 0 ] || die "no terminal: nothing was installed. Run ${FD_SETUP_HINT:-./run.sh setup} in a terminal, or install the items above"
        info "No terminal: nothing was installed; the outputs above stay unavailable"
        return 0
    fi
    if [ ${#PACKAGES[@]} -gt 0 ]; then
        local manager
        manager="$(package_manager)"
        [ "$manager" = apt ] && manager=apt-get
        if command -v "$manager" >/dev/null 2>&1 || [ "$FD_DRY_RUN" = "1" ]; then
            # Packages first: the later steps may need them.
            STEP_LABELS=("Install the packages: ${PACKAGES[*]}" ${STEP_LABELS[@]+"${STEP_LABELS[@]}"})
            STEP_COMMANDS=("$(install_packages_command)" ${STEP_COMMANDS[@]+"${STEP_COMMANDS[@]}"})
        else
            info "No $manager here: install with your package manager: ${PACKAGES[*]}"
        fi
    fi
    [ ${#STEP_COMMANDS[@]} -gt 0 ] || { finish_installation; return 0; }

    info ""
    info "What would be done (administrator rights are asked by sudo):"
    printf '  - %s\n' "${STEP_LABELS[@]}"
    info ""
    AUTO_INSTALL=0
    if confirm "Do all of it now, without asking again?"; then
        AUTO_INSTALL=1
    elif ! confirm "Confirm step by step instead? (no = skip the installation)"; then
        info "Installation skipped"
        finish_installation
        return 0
    fi
    local index
    for index in "${!STEP_COMMANDS[@]}"; do
        info ""
        info "${STEP_LABELS[$index]}"
        if confirm "Run this step?"; then
            eval "${STEP_COMMANDS[$index]}"
        else
            info "Step skipped"
        fi
    done
    if [ "$FD_DRY_RUN" = "1" ]; then
        info "Dry run: nothing was changed"
        return 0
    fi
    info ""
    info "Checking again"
    check_dependencies
    finish_installation
}

finish_installation() {
    [ ${#REQUIRED[@]} -eq 0 ] || die "required items are still missing (see above)"
}

# --- Run ------------------------------------------------------------------------------------------
find_receiver() {
    local goarch goos candidate
    case "$ARCH" in x86_64) goarch=amd64 ;; *) goarch=arm64 ;; esac
    goos="$(echo "$OS" | tr '[:upper:]' '[:lower:]')"
    for candidate in "${AIRBAND_BIN:-}" "$DEPLOY_DIR/fd-airband" "$DEPLOY_DIR/../fd-airband" \
        "$DEPLOY_DIR/../bin/fd-airband-$goos-$goarch"; do
        if [ -n "$candidate" ] && [ -x "$candidate" ]; then printf '%s' "$candidate"; return 0; fi
    done
    if [ -f "$DEPLOY_DIR/../cmd/airband/main.go" ] && command -v go >/dev/null 2>&1; then
        candidate="$DEPLOY_DIR/../bin/fd-airband-$goos-$goarch"
        info "Building the receiver" >&2
        (cd "$DEPLOY_DIR/.." && go run ./internal/dev build -o "$candidate") >&2
        printf '%s' "$candidate"
        return 0
    fi
    return 1
}

start_receiver() {
    local binary
    binary="$(find_receiver)" || die "receiver binary not found: put fd-airband next to this script, set AIRBAND_BIN, or install Go"
    local command=("$binary" ${APP_ARGS[@]+"${APP_ARGS[@]}"})
    info ""
    info "Starting $binary"
    # Added to plugdev just now: this login does not have the group yet, sg gives it to the receiver.
    if [ "$OS" = "Linux" ] && [ "$(id -u)" -ne 0 ] && in_group "$(id -un)" plugdev \
        && ! id -nG | tr ' ' '\n' | grep -qx plugdev && command -v sg >/dev/null 2>&1; then
        exec sg plugdev -c "$(printf '%q ' "${command[@]}")"
    fi
    exec "${command[@]}"
}

main() {
    parse_args "$@"
    check_dependencies
    case "$COMMAND" in
        check)
            [ ${#REQUIRED[@]} -eq 0 ] || exit 1
            ;;
        setup) offer_installation ;;
        run)
            offer_installation
            if [ "$FD_DRY_RUN" = "1" ]; then info "Dry run: the receiver is not started"; else start_receiver; fi
            ;;
    esac
}

main "$@"
