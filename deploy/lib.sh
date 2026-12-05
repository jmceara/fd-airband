#!/usr/bin/env bash
# Shared helpers of run.sh and install-*.sh. Sourced, never run.
# Ported from SatWebReceiver run.sh (relicensed under Apache-2.0 by its author).

DEPLOY_DIR="${DEPLOY_DIR:-$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)}"
DEPS_JSON="$DEPLOY_DIR/deps.json"
# FD_DRY_RUN=1: print every command that would change the system, run none.
FD_DRY_RUN="${FD_DRY_RUN:-0}"
# Never taken from the environment: an inherited value must not answer a sub-script's questions.
AUTO_INSTALL=0

info() { printf '%s\n' "$*"; }
die() { printf 'error: %s\n' "$*" >&2; exit 1; }

# deps <dotted.key>: the value (arrays: one per line) from deps.json. A tiny parser for the subset
# of JSON that file uses, so a clean machine needs neither jq nor python.
deps() {
    awk -v want="$1" '
        { text = text $0 "\n" }
        END {
            n = length(text); depth = 0
            for (i = 1; i <= n; i++) {
                c = substr(text, i, 1)
                if (c == "{" || c == "[") { depth++; kind[depth] = c; key[depth] = ""; wantkey = (c == "{") }
                else if (c == "}" || c == "]") { depth-- }
                else if (c == ",") { wantkey = (kind[depth] == "{") }
                else if (c == "\"") {
                    j = i + 1
                    while (j <= n && substr(text, j, 1) != "\"") j++
                    value = substr(text, i + 1, j - i - 1); i = j
                    if (wantkey) { key[depth] = value; wantkey = 0 }
                    else {
                        path = ""
                        for (d = 1; d <= depth; d++) if (kind[d] == "{") path = path (path == "" ? "" : ".") key[d]
                        if (path == want) print value
                    }
                }
            }
        }' "$DEPS_JSON"
}

# deps_line <dotted.key>: the values joined by spaces.
deps_line() { deps "$1" | tr '\n' ' ' | sed 's/ $//'; }

interactive() {
    [ "${FD_ASSUME_TTY:-0}" = "1" ] || { [ -t 0 ] && [ -t 1 ]; }
}

# confirm <question>: true only on an explicit yes (y, yes, s, sim).
confirm() {
    local answer
    [ "$AUTO_INSTALL" -eq 1 ] && return 0
    printf '%s [y/N, s = sim] ' "$1"
    read -r answer || return 1
    case "$answer" in
        y | Y | yes | YES | Yes | s | S | sim | SIM | Sim) return 0 ;;
        *) return 1 ;;
    esac
}

# run_cmd <command...>: runs it, or prints it under FD_DRY_RUN.
run_cmd() {
    if [ "$FD_DRY_RUN" = "1" ]; then
        printf '  (dry run) %s\n' "$*"
    else
        "$@"
    fi
}

# as_root <command...>: through sudo unless already root.
as_root() {
    if [ "$(id -u)" -eq 0 ]; then run_cmd "$@"; else run_cmd sudo "$@"; fi
}

# apt_install <packages...>: apt-get install -y. A freshly installed Debian has never run "apt-get update", so every
# install fails with "Unable to locate package": refresh the package index first when the machine has none.
apt_install() {
    if ! ls "$FD_SYSROOT"/var/lib/apt/lists/*Packages* >/dev/null 2>&1; then
        info "The package index is empty: refreshing it (apt-get update)"
        as_root apt-get update
    fi
    as_root apt-get install -y "$@"
}

# write_root_file <path>: writes stdin to a root-owned file.
write_root_file() {
    if [ "$FD_DRY_RUN" = "1" ]; then
        printf '  (dry run) write %s:\n' "$1"
        sed 's/^/      /'
    elif [ "$(id -u)" -eq 0 ]; then
        cat >"$1"
    else
        sudo tee "$1" >/dev/null
    fi
}

# The account that has to open the dongles: FD_SDR_USER (a service account) or whoever runs this.
target_user() { printf '%s' "${FD_SDR_USER:-${SUDO_USER:-$(id -un)}}"; }

# FD_SYSROOT prefixes every system path that is only read (tests point it at a fake tree).
FD_SYSROOT="${FD_SYSROOT:-}"

# udev_rule_present <vendor:product>: some udev rules file already names this USB id.
udev_rule_present() {
    local product="${1#*:}" dir
    for dir in /etc/udev/rules.d /usr/lib/udev/rules.d /lib/udev/rules.d /usr/local/lib/udev/rules.d; do
        if grep -qsi "$product" "$FD_SYSROOT$dir"/*.rules 2>/dev/null; then return 0; fi
    done
    return 1
}

dvb_blacklisted() {
    local dir
    for dir in /etc/modprobe.d /lib/modprobe.d /usr/lib/modprobe.d /usr/local/lib/modprobe.d; do
        if grep -qs '^[[:space:]]*blacklist[[:space:]]\+dvb_usb_rtl28xxu' "$FD_SYSROOT$dir"/*.conf 2>/dev/null; then return 0; fi
    done
    return 1
}

module_loaded() { awk '{print $1}' "$FD_SYSROOT/proc/modules" 2>/dev/null | grep -qx "$1"; }

# in_group <user> <group>: membership as recorded in the group database.
in_group() { id -nG "$1" 2>/dev/null | tr ' ' '\n' | grep -qx "$2"; }

# ensure_plugdev: the udev rules grant the dongles to plugdev.
ensure_plugdev() {
    local user
    user="$(target_user)"
    [ "$user" != "root" ] || return 0
    getent group plugdev >/dev/null 2>&1 || as_root groupadd plugdev
    if ! in_group "$user" plugdev; then
        as_root usermod -aG plugdev "$user"
        info "Added $user to the plugdev group: log out and in again before starting the receiver (run.sh does not need it)"
    fi
}

reload_udev() {
    command -v udevadm >/dev/null 2>&1 || return 0
    as_root udevadm control --reload-rules || true
    as_root udevadm trigger --subsystem-match=usb --action=change || true
}
