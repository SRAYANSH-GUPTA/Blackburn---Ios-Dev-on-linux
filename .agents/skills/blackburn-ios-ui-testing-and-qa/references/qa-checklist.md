# Release / QA Verification Matrix

Record build number, guest/runtime version, device UDID, actual pixel dimensions, test data, expected result, observed result, and evidence path. Mark unsupported or untested cases explicitly.

| Area | Cases / control | Pass evidence |
| :--- | :--- | :--- |
| Appearance | `blackburn sim ui --appearance=light`, then `--appearance=dark`; text, sheets, disabled states, adaptive assets | Readable contrast and screenshots in both modes |
| Dynamic Type | `--content-size=extra-small`, `large`, `extra-extra-extra-large`, `accessibility-medium`, `accessibility-extra-extra-extra-large` | Text wraps, controls remain reachable, scrolling works; no clipping |
| Safe area / notch | Boot representative notched iPhone and iPad destinations; portrait/landscape where supported | Content avoids sensor housing, home indicator, keyboard, and bars |
| Accessibility | Stable identifiers, labels/traits, focus order, VoiceOver and touch targets | XCUITest assertions plus manual accessibility observations; screenshot alone is insufficient |
| Deep links | `sim open --url=...`; foreground, background, cold launch, unknown route, expired auth | Correct destination and safe fallback without data leakage |
| Push | `sim push --bundle-id=... --file=...`; foreground/background, tap, denied permission, badge, cold launch | Expected presentation/routing; real APNs transport separately marked untested |
| Permissions | App-scoped `sim privacy --action=revoke`, then `reset` and `grant`, with `--service` / `--bundle-id` | Clear denial explanation, settings recovery, no repeated prompt loop |
| GPS / routes | `sim location --op=set --lat=... --lon=...`; `--op=gpx --gpx=...`; `--op=clear` | Correct location changes, denied/unavailable handling; GPX timing not reproduced |
| Clipboard / media | `sim pbcopy --text=...`, `sim pbpaste`, `sim addmedia --path=...` | Paste and picker flows handle empty/invalid content and photo permissions |
| Offline / TLS | Inject offline failures through app fixtures or a controlled network setup; `sim cert --path=qa-root.pem` in dedicated QA device | Retry/cache UX, invalid TLS rejection, pinned endpoint still rejects wrong certificate; status bar is cosmetic |
| Clean status bar | `sim statusbar` defaults to `9:41`, Wi-Fi, battery 100; `sim statusbar --clear` afterward | Consistent time/battery; no misleading claim that network changed |
| Screenshot collection | Prepare booted, installed destinations; `sim screenshots --devices=... --spec=... --out=...` | Review PNGs, readiness, dimensions, locales, `manifest.json`; no private test data |
| Tests / cleanup | `blackburn test --dir=... --scheme=...`; reset light/large, clear GPS/status overrides | Passing assertions, retained failure evidence, documented leftover trust/permission changes |

Full content-size names: `extra-small`, `small`, `medium`, `large`, `extra-large`, `extra-extra-large`, `extra-extra-extra-large`, `accessibility-medium`, `accessibility-large`, `accessibility-extra-large`, `accessibility-extra-extra-large`, `accessibility-extra-extra-extra-large`. CLI also accepts `increment` and `decrement`.

Simulator results do not establish physical-device performance, camera hardware behavior, real push delivery, or production certificate/provisioning correctness.
