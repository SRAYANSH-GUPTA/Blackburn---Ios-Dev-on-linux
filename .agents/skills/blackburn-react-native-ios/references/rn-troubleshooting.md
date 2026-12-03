# React Native & Expo Troubleshooting on Blackburn

## 1. Metro Connection Refused / RedBox ("Could not connect to development server")
- **How Blackburn connects**: Metro listens on Linux `127.0.0.1:<port>` (default `8101`), an SSH `-R 127.0.0.1:<port>:127.0.0.1:<port>` reverse tunnel forwards it to the macOS guest, and Debug builds set `RCT_jsLocation="127.0.0.1:<port>"` in the simulator's `defaults`.
- **Check Metro & tunnel state**:
  ```bash
  blackburn rn metro status --dir=/path/to/app --json
  curl -fsS http://127.0.0.1:8101/status
  ssh blackburn "curl -fsS http://127.0.0.1:8101/status"
  ```
- **Restart cleanly with fresh cache**:
  ```bash
  blackburn rn metro stop --dir=/path/to/app
  blackburn rn metro start --dir=/path/to/app --port=8101 --reset-cache
  ```
- **Port conflict (`--port`)**: Pass `--port=8103` (or another unused port) if multiple checkouts or Android Metro (`8081`) occupy `8101`.

## 2. Native Library Header / Prebuilt Core Errors
- Prebuilt React Native core XCFrameworks speed up builds, but older native modules occasionally require building React Native from source.
- Pass `--rn-from-source` (sets `RCT_USE_PREBUILT_RNCORE=0` and `RCT_USE_RN_DEP=0` on the guest):
  ```bash
  blackburn rn prebuild --dir=/path/to/app --pods --rn-from-source
  blackburn rn build --dir=/path/to/app --rn-from-source
  ```

## 3. `expo-go` Variant Fails on Bare React Native
- `blackburn rn run --variant=expo-go` and `blackburn rn run --variant=expo-go` require `"expo"` in `package.json`.
- For bare React Native (`Flavor: "bare-rn"`), use `--variant=debug` or `--variant=release`.

## 4. Expo Managed `ios/` Changes Not Picked Up
- Blackburn excludes local `ios/` when syncing `"expo-managed"` projects so `npx expo prebuild -p ios` generates a clean native project on the guest.
- Force a clean regenerate and Pod install:
  ```bash
  blackburn rn prebuild --dir=/path/to/app --clean --pods
  ```

## 5. Stale Dependency Cache on Guest
- `internal/rn/pipeline.go` caches SHA-256 of `<lockfile> + package.json` in `~/.blackburn/workspaces/<projectKey>/.blackburn-deps.sum` to skip redundant `npm ci` / `bun install` / `yarn` / `pnpm` runs.
- Keep your Linux lockfile in sync after package.json changes. To regenerate the remote iOS project, rerun blackburn rn prebuild --clean.

## 6. CocoaPods Locale or Ruby Path Errors
- CocoaPods requires UTF-8 (`LANG=en_US.UTF-8`) and Blackburn's portable Ruby (`~/.local/portable-ruby/current/bin`).
- If `pod install` fails over SSH, run:
  ```bash
  blackburn toolchain status --json
  blackburn toolchain repair
  ```

## 7. Build Number Bump Notes (`blackburn deploy release --bump-build`)
- Expo projects bump `expo.ios.buildNumber` in `app.json` (dynamic `app.config.ts` / `app.config.js` configs should be updated manually before `deploy release`).
- Bare React Native projects update `CURRENT_PROJECT_VERSION` in `ios/*.xcodeproj/project.pbxproj`.
