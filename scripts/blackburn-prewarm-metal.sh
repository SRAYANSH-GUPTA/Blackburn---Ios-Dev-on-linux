#!/usr/bin/env bash
# Run on Linux after the macOS guest becomes reachable over SSH.
# Work around compressed Metal-plugin page-in failures without changing the SSV.
set -euo pipefail
ssh_alias=${BLACKBURN_SSH_ALIAS:-blackburn}
if [[ ! "$ssh_alias" =~ ^[A-Za-z0-9_][A-Za-z0-9_.@+:\[\]-]*$ ]]; then
  printf 'Invalid BLACKBURN_SSH_ALIAS: %s\n' "$ssh_alias" >&2
  exit 2
fi
ssh -o BatchMode=yes -o ConnectTimeout=10 -- "$ssh_alias" /bin/bash -s <<'GUEST'
set -euo pipefail
gpu=''
for candidate in /Library/GPUBundles/reims-graphics.bundle /Library/Extensions/ReimsGraphics.kext /Library/Extensions/Graft.kext; do
  if [ -e "$candidate" ]; then gpu="$candidate"; break; fi
done
if [ -n "$gpu" ]; then
  identity="$gpu/Contents/Info.plist"
  [ -f "$identity" ] || identity="$gpu"
elif [ -x /System/Library/Extensions/AppleParavirtGPUMetalIOGPUFamily.bundle/Contents/MacOS/AppleParavirtGPUMetalIOGPUFamily ]; then
  identity=/System/Library/Extensions/AppleParavirtGPUMetalIOGPUFamily.bundle/Contents/MacOS/AppleParavirtGPUMetalIOGPUFamily
else
  echo 'No supported simulator GPU bundle found' >&2
  exit 1
fi
/usr/bin/shasum -a 256 "$identity"
/usr/bin/xcrun simctl list devices --json >/dev/null
GUEST

