#!/usr/bin/env bash
# Run on Linux after the macOS guest becomes reachable over SSH.
set -euo pipefail
ssh_alias=${BLACKBURN_SSH_ALIAS:-blackburn}
if [[ ! "$ssh_alias" =~ ^[A-Za-z0-9_][A-Za-z0-9_.@+:\[\]-]*$ ]]; then
  printf 'Invalid BLACKBURN_SSH_ALIAS: %s\n' "$ssh_alias" >&2
  exit 2
fi
ssh -o BatchMode=yes -o ConnectTimeout=10 -- "$ssh_alias" /bin/bash -s <<'GUEST'
set -euo pipefail
export DEVELOPER_DIR=/Applications/Xcode.app/Contents/Developer
work="$HOME/blackburn-xcode-repair-$(date +%Y%m%d-%H%M%S)"
mkdir -p "$work"
exec > >(tee "$work/repair.log") 2>&1
echo "Repair log and backups: $work"
test "$(uname -m)" = x86_64
sudo -n true
packages=/Applications/Xcode.app/Contents/Resources/Packages
ls -lh "$packages"
file "$DEVELOPER_DIR/usr/bin/xcodebuild"
shopt -s nullglob
pkgs=("$packages/"*.pkg)
test "${#pkgs[@]}" -gt 0

# Expand before installing: never replace a framework with another ARM-only copy.
for pkg in "${pkgs[@]}"; do
  name="$(basename "$pkg" .pkg)"
  pkgutil --payload-files "$pkg" > "$work/$name.payload.txt"
  pkgutil --expand-full "$pkg" "$work/$name"
done
for name in DVTDownloads CoreDevice; do
  found=0
  while IFS= read -r binary; do
    file "$binary"
    if /usr/bin/lipo -archs "$binary" | /usr/bin/grep -Eq '(^| )x86_64(h)?( |$)'; then found=1; fi
  done < <(find "$work" -type f -path "*/$name.framework/Versions/*/$name")
  if [ "$found" != 1 ]; then echo "STOP: no Intel $name payload found. See $work; nothing installed."; exit 1; fi
done

# Preserve installed private frameworks before running Apple's installers.
if [ -d /Library/Developer/PrivateFrameworks ]; then sudo ditto /Library/Developer/PrivateFrameworks "$work/PrivateFrameworks.before"; fi
for pkg in "${pkgs[@]}"; do sudo installer -pkg "$pkg" -target /; done

# Restore only frameworks for which the installer skipped the verified Intel payload.
for name in DVTDownloads CoreDevice ROCKit; do
  dest="/Library/Developer/PrivateFrameworks/$name.framework"
  if /usr/bin/lipo -archs "$dest/Versions/A/$name" 2>/dev/null | /usr/bin/grep -Eq '(^| )x86_64(h)?( |$)'; then continue; fi
  source_framework=''
  while IFS= read -r binary; do
    if /usr/bin/lipo -archs "$binary" | /usr/bin/grep -Eq '(^| )x86_64(h)?( |$)'; then source_framework="${binary%%.framework/*}.framework"; break; fi
  done < <(find "$work" -type f -path "*/$name.framework/Versions/*/$name" ! -path "$work/PrivateFrameworks.before/*")
  test -n "$source_framework" || { echo "No Intel payload for $name"; exit 1; }
  if [ -e "$dest" ]; then sudo mv "$dest" "$work/$name.framework.after-installer"; fi
  sudo ditto "$source_framework" "$dest"
  sudo chown -R root:wheel "$dest"
done
sudo xcode-select --switch "$DEVELOPER_DIR"
sudo xcodebuild -runFirstLaunch
for name in DVTDownloads CoreDevice ROCKit; do file "/Library/Developer/PrivateFrameworks/$name.framework/Versions/A/$name"; done
xcodebuild -version
xcrun simctl list

test -x "$HOME/.blackburn/blackburn-guest"
"$HOME/.blackburn/blackburn-guest" runtime
test -x "$HOME/go/bin/simslim" || "$HOME/.blackburn/blackburn-guest" tools
test -x "$HOME/go/bin/simslim"
"$HOME/.blackburn/blackburn-guest" pool create
xcrun simctl list devices available -j > "$work/devices.json"
udid="$(python3 - "$work/devices.json" <<'PY'
import json, sys
with open(sys.argv[1]) as f:
    devices = json.load(f)['devices']
matches = [d for group in devices.values() for d in group
           if d.get('isAvailable') and ('(blackburn slim 1)' in d['name'] or '(macbox slim 1)' in d['name'])]
if len(matches) != 1:
    raise SystemExit('Expected one Blackburn slim 1 simulator; inspect pool list')
print(matches[0]['udid'])
PY
)"
state="$(xcrun simctl list devices available | grep "$udid")"
case "$state" in *Booted*) ;; *) xcrun simctl boot "$udid" ;; esac
xcrun simctl bootstatus "$udid" -b
xcrun simctl io "$udid" screenshot "$work/simulator.png"
"$HOME/.blackburn/blackburn-guest" pool list
echo "Verified booted simulator UDID: $udid"
echo "Screenshot and full log: $work"
GUEST
