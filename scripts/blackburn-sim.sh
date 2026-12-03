#!/usr/bin/env bash
set -euo pipefail
ROOT=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
BLACKBURN=${BLACKBURN_BIN:-$ROOT/bin/blackburn}
XCROSS=${XCROSS_BIN:-$ROOT/bin/xcross}
export PATH="$ROOT/bin:$PATH"
export BLACKBURN_SSH_HOST=${BLACKBURN_SSH_HOST:-blackburn}
export XCROSS_SIMULATOR_ARCH=${XCROSS_SIMULATOR_ARCH:-x86_64}
export XCROSS_SIMULATOR_HOST=${XCROSS_SIMULATOR_HOST:-$BLACKBURN_SSH_HOST}
fail() { printf '%s\n' "$*" >&2; exit 1; }
[[ "$XCROSS_SIMULATOR_HOST" =~ ^[A-Za-z0-9_][A-Za-z0-9_.@+:\[\]-]*$ ]] || fail "Invalid XCROSS_SIMULATOR_HOST: $XCROSS_SIMULATOR_HOST"
usage() {
  cat <<'EOF'
Usage: scripts/blackburn-sim.sh COMMAND [arguments]
  doctor                         Read-only prerequisite checks
  setup                          Build, create, start, and prewarm the VM
  extract-sdk [Xcode.xip|Xcode.app] Install local SDK or copy Xcode from the guest
  build-sim [Flutter build options] Build a simulator app with xcross
  run-sim [Flutter run options]    Lease a simulator and start Flutter hot reload
  mount-workspace                 Mount a shared project directory in the guest
Environment: XCROSS_SIMULATOR_ARCH, XCROSS_SIMULATOR_HOST, BLACKBURN_SSH_HOST,
  BLACKBURN_WORKSPACE, BLACKBURN_BIN, XCROSS_BIN.
EOF
}
cmd=${1:-help}; if (($#)); then shift; fi
case "$cmd" in
  doctor)
    "$BLACKBURN" doctor
    "$BLACKBURN" vm gpus
    ;;
  setup)
    "$BLACKBURN" init --auto
    "$BLACKBURN" vm build
    "$BLACKBURN" vm create
    "$BLACKBURN" up
    "$BLACKBURN" vm next
    ;;
  extract-sdk)
    if (($#)); then
      "$XCROSS" sdk install "$1"
    else
      donor=$(mktemp -d "${TMPDIR:-/tmp}/blackburn-xcode.XXXXXX")
      trap 'rm -rf -- "$donor"' EXIT
      printf 'Copying installed Xcode from %s (requires substantial disk space)\n' "$XCROSS_SIMULATOR_HOST"
      rsync -a --protect-args -e 'ssh -o BatchMode=yes' -- "$XCROSS_SIMULATOR_HOST:/Applications/Xcode.app" "$donor/"
      "$XCROSS" sdk install "$donor/Xcode.app"
    fi
    ;;
  mount-workspace)
    workspace=${BLACKBURN_WORKSPACE:-$PWD}
    ssh -o BatchMode=yes -- "$XCROSS_SIMULATOR_HOST" \
      'mkdir -p /Users/Shared/BlackburnWorkspace && /sbin/mount_smbfs -N //guest@10.0.2.2/workspace /Users/Shared/BlackburnWorkspace'
    printf 'Mounted shared workspace for %s.\n' "$workspace"
    ;;
  build-sim)
    "$XCROSS" flutter build --target-platform simulator --debug "$@"
    ;;
  run-sim)
    device=$("$BLACKBURN" sim up)
    "$XCROSS" flutter run --target-platform simulator --udid "$device" "$@"
    ;;
  help|-h|--help)
    usage
    ;;
  *)
    usage >&2
    exit 2
    ;;
esac
