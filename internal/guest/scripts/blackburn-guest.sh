#!/bin/bash
set -euo pipefail

fail() {
	printf 'blackburn-guest: %s\n' "$*" >&2
	exit 1
}

find_brew() {
	if command -v brew >/dev/null 2>&1; then
		command -v brew
	elif [ -x /opt/homebrew/bin/brew ]; then
		printf '%s\n' /opt/homebrew/bin/brew
	elif [ -x /usr/local/bin/brew ]; then
		printf '%s\n' /usr/local/bin/brew
	else
		return 1
	fi
}

install_brew() {
	if ! command -v curl >/dev/null 2>&1; then
		fail 'curl is required to install Homebrew'
	fi
	NONINTERACTIVE=1 /bin/bash -c "$(curl -fsSL https://raw.githubusercontent.com/Homebrew/install/HEAD/install.sh)"
	if [ "$(uname -m)" = arm64 ] && [ -x /opt/homebrew/bin/brew ]; then
		export PATH="/opt/homebrew/bin:$PATH"
	elif [ -x /usr/local/bin/brew ]; then
		export PATH="/usr/local/bin:$PATH"
	fi
}

base() {
	sudo -n true || fail 'configure passwordless sudo for the guest provisioning commands'
	sudo -n pmset -a sleep 0 displaysleep 0 disksleep 0
	sudo -n defaults write /Library/Preferences/.GlobalPreferences METAL_ERROR_MODE -int 5
	defaults write NSGlobalDomain METAL_ERROR_MODE -int 5
	sudo -n DevToolsSecurity -enable
	for pref in reduceMotion reduceTransparency; do
		if ! defaults write com.apple.universalaccess "$pref" -bool true 2>/dev/null; then
			printf 'blackburn-guest: note: macOS TCC blocked remote write to com.apple.universalaccess (%s); toggle it in System Settings -> Accessibility -> Display if desired\n' "$pref" >&2
		fi
	done
}

tools() {
	if ! find_brew >/dev/null 2>&1; then
		install_brew
	fi
	brew_bin="$(find_brew)"
	export PATH="$(dirname "$brew_bin"):$PATH"
	if ! command -v node >/dev/null 2>&1; then
		"$brew_bin" install node
	fi
	if ! "$brew_bin" list --formula portable-ruby >/dev/null 2>&1; then
		"$brew_bin" install portable-ruby
	fi
	ruby_prefix="$("$brew_bin" --prefix portable-ruby)"
	mkdir -p "$HOME/.local/portable-ruby"
	ln -sfn "$ruby_prefix" "$HOME/.local/portable-ruby/current"
	export GEM_HOME="$HOME/.local/portable-ruby/gems"
	mkdir -p "$GEM_HOME"
	export PATH="$GEM_HOME/bin:$HOME/.local/portable-ruby/current/bin:$PATH"
	if ! command -v pod >/dev/null 2>&1; then
		gem install cocoapods --no-document
	fi
	command -v go >/dev/null 2>&1 || fail 'install Go before provisioning simulator tools'
	GOBIN="$HOME/go/bin" go install github.com/MobAI-App/simslim/cmd/simslim@latest
	mkdir -p "$HOME/.blackburn/agent-device/bin"
	npm install --prefix "$HOME/.blackburn/agent-device" --no-save --no-audit --no-fund agent-device@0.21.31
	ln -sfn "$HOME/.blackburn/agent-device/node_modules/.bin/agent-device" "$HOME/.blackburn/agent-device/bin/agent-device"
}

apple_tools() {
	if ! find_brew >/dev/null 2>&1; then
		install_brew
	fi
	brew_bin="$(find_brew)"
	export GEM_HOME="$HOME/.local/portable-ruby/gems"
	export PATH="$GEM_HOME/bin:$(dirname "$brew_bin"):$HOME/.local/portable-ruby/current/bin:$PATH"
	if ! command -v ruby >/dev/null 2>&1; then
		fail 'run tools first to install portable Ruby'
	fi
	gem install xcodeproj fastlane --no-document
	if ! command -v xcodegen >/dev/null 2>&1; then
		"$brew_bin" install xcodegen
	fi
}

xcode_install() {
	[ "$#" -eq 1 ] || fail 'usage: blackburn-guest xcode <xip-path>'
	xip_path="$1"
	[ -f "$xip_path" ] || fail 'Xcode archive must be a regular file'
	case "$xip_path" in
		*.xip) ;;
		*) fail 'Xcode archive must have a .xip suffix' ;;
	esac
	xip_dir="$(cd "$(dirname "$xip_path")" && pwd -P)"
	xip_path="$xip_dir/$(basename "$xip_path")"
	case "$xip_path" in
		"$HOME/Desktop/"*|"$HOME/Documents/"*|"$HOME/Downloads/"*|"$HOME/Library/Mobile Documents/"*)
			fail 'stage the Xcode archive outside Desktop, Documents, Downloads, or iCloud Drive'
			;;
	esac
	[ ! -e /Applications/Xcode.app ] || fail '/Applications/Xcode.app already exists; move it before installing another Xcode'
	stage="$(mktemp -d "${TMPDIR:-/tmp}/blackburn-xcode.XXXXXX")"
	trap 'rm -rf "$stage"' EXIT
	(cd "$stage" && xip -x "$xip_path")
	[ -d "$stage/Xcode.app" ] || fail 'Xcode archive did not extract Xcode.app'
	if [ "$(uname -m)" = x86_64 ]; then
		archs="$(lipo -archs "$stage/Xcode.app/Contents/Developer/usr/bin/clang")"
		printf '%s\n' "$archs" | grep -Eq '(^| )x86_64( |$)' || fail 'Xcode archive has no x86_64 clang slice'
	fi
	sudo -n ditto "$stage/Xcode.app" /Applications/Xcode.app
	sudo -n xcode-select -s /Applications/Xcode.app/Contents/Developer
	sudo -n xcodebuild -license accept
	sudo -n xcodebuild -runFirstLaunch
}

runtime() {
	if [ "$#" -gt 1 ]; then
		fail 'usage: blackburn-guest runtime [dmg-path]'
	fi
	if [ "$#" -eq 1 ]; then
		[ -f "$1" ] || fail 'runtime image must be a regular file'
		xcrun simctl runtime add "$1"
	else
		xcodebuild -downloadPlatform iOS
	fi
}

pool() {
	[ "$#" -eq 1 ] || fail 'usage: blackburn-guest pool create|list'
	case "$1" in
		list)
			xcrun simctl list devices | grep -E '\(blackburn (full|slim 1|slim 2|sharp|small)\)' || true
			;;
		create)
			runtime_id="$(xcrun simctl list runtimes available | awk '/iOS .* - / {print $NF; exit}')"
			device_type="$(xcrun simctl list devicetypes | awk -F '[()]' '/^iPhone .*\(/ {print $2; exit}')"
			[ -n "$runtime_id" ] || fail 'install an iOS Simulator runtime first'
			[ -n "$device_type" ] || fail 'Xcode has no available iPhone simulator device type'
			for spec in 'full' 'slim 1' 'slim 2' 'sharp' 'small'; do
				if ! xcrun simctl list devices available | grep -F "(blackburn $spec)" >/dev/null 2>&1; then
					xcrun simctl create "iPhone pool (blackburn $spec)" "$device_type" "$runtime_id"
				fi
			done
			for spec in 'slim 1' 'slim 2' 'small'; do
				udid="$(xcrun simctl list devices available | sed -n "/(blackburn $spec)/s/.*(\([A-Fa-f0-9-][A-Fa-f0-9-]*\)).*/\1/p" | head -n 1)"
				[ -n "$udid" ] || fail "could not resolve the blackburn $spec simulator UDID"
				"$HOME/go/bin/simslim" on "$udid"
			done
			pool list
			;;
		*) fail 'usage: blackburn-guest pool create|list' ;;
	esac
}

prewarm() {
	gpu=''
	for candidate in /Library/GPUBundles/reims-graphics.bundle /Library/Extensions/ReimsGraphics.kext /Library/Extensions/Graft.kext; do
		if [ -e "$candidate" ]; then gpu="$candidate"; break; fi
	done
	if [ -n "$gpu" ]; then
		identity="$gpu/Contents/Info.plist"
		[ -f "$identity" ] || identity="$gpu"
	elif [ -x /System/Library/Extensions/AppleParavirtGPUMetalIOGPUFamily.bundle/Contents/MacOS/AppleParavirtGPUMetalIOGPUFamily ]; then
		gpu=/System/Library/Extensions/AppleParavirtGPUMetalIOGPUFamily.bundle
		identity="$gpu/Contents/MacOS/AppleParavirtGPUMetalIOGPUFamily"
	else
		fail 'no supported simulator GPU bundle was detected'
	fi
	/usr/bin/shasum -a 256 "$identity"
	/usr/bin/xcrun simctl list devices --json >/dev/null
}

main() {
	[ "$#" -gt 0 ] || fail 'usage: blackburn-guest base|tools|apple-tools|xcode|runtime|pool|prewarm'
	command="$1"
	shift
	case "$command" in
		base) base "$@" ;;
		tools) tools "$@" ;;
		apple-tools) apple_tools "$@" ;;
		xcode) xcode_install "$@" ;;
		runtime) runtime "$@" ;;
		pool) pool "$@" ;;
		prewarm) prewarm "$@" ;;
		*) fail "unknown subcommand: $command" ;;
	esac
}

main "$@"
