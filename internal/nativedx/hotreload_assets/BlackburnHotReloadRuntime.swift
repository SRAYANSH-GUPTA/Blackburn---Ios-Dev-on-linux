import Foundation
import UIKit
import Darwin

private let reloadQueue = DispatchQueue(label: "blackburn.hotreload")
private var reloadTimer: DispatchSourceTimer?
private var handles: [UnsafeMutableRawPointer] = []

private func refreshView(_ view: UIView) {
    view.setNeedsLayout()
    view.setNeedsDisplay()
    view.setNeedsUpdateConstraints()
    for child in view.subviews { refreshView(child) }
}
private func refreshController(_ controller: UIViewController) {
    let injected = NSSelectorFromString("injected")
    if controller.responds(to: injected) { controller.perform(injected) }
    if controller.isViewLoaded { refreshView(controller.view) }
    for child in controller.children { refreshController(child) }
    if let presented = controller.presentedViewController { refreshController(presented) }
}
@_cdecl("blackburn_hotreload_start")
public func blackburnHotReloadStart() {
    guard let dir = ProcessInfo.processInfo.environment["BLACKBURN_HOTRELOAD_DIR"], !dir.isEmpty else { return }
    reloadQueue.async {
        guard reloadTimer == nil else { return }
        var lastSeq = 0
        let timer = DispatchSource.makeTimerSource(queue: reloadQueue)
        timer.schedule(deadline: .now(), repeating: .milliseconds(15))
        timer.setEventHandler {
            guard let data = try? Data(contentsOf: URL(fileURLWithPath: dir + "/trigger.json")),
                  let trigger = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
                  let seq = trigger["seq"] as? Int, seq > lastSeq,
                  let dylib = trigger["dylib"] as? String,
                  dylib == (dylib as NSString).lastPathComponent, dylib.hasPrefix("eval_"), dylib.hasSuffix(".dylib")
            else { return }
            lastSeq = seq
            DispatchQueue.main.async {
                let path = dir + "/" + dylib
                var ack: [String: Any] = ["seq": seq, "ok": false, "rebound_symbols": 0, "patched_objc_classes": 0, "error": ""]
                if let handle = dlopen(path, RTLD_NOW | RTLD_GLOBAL) {
                    handles.append(handle)
                    var result = blackburn_patch_loaded_dylib(handle, path)
                    let error = withUnsafePointer(to: &result.error) {
                        $0.withMemoryRebound(to: CChar.self, capacity: 256) { String(cString: $0) }
                    }
                    ack["ok"] = error.isEmpty
                    ack["error"] = error
                    ack["rebound_symbols"] = result.rebound_symbols
                    ack["patched_objc_classes"] = result.patched_objc_classes
                    if error.isEmpty {
                        let swiftuiInvalidated = blackburn_swiftui_invalidate_all() != 0
                        ack["swiftui_invalidated"] = swiftuiInvalidated
                        NotificationCenter.default.post(name: Notification.Name("INJECTION_BUNDLE_NOTIFICATION"), object: nil)
                        NotificationCenter.default.post(name: Notification.Name("BLACKBURN_HOTRELOAD_NOTIFICATION"), object: nil)
                        for scene in UIApplication.shared.connectedScenes {
                            guard let scene = scene as? UIWindowScene else { continue }
                            for window in scene.windows {
                                refreshView(window)
                                if let root = window.rootViewController { refreshController(root) }
                            }
                        }
                    }
                } else {
                    ack["error"] = dlerror().map { String(cString: $0) } ?? "dlopen failed"
                }
                if let data = try? JSONSerialization.data(withJSONObject: ack) {
                    try? data.write(to: URL(fileURLWithPath: dir + "/ack.json"), options: .atomic)
                }
            }
        }
        reloadTimer = timer
        timer.resume()
    }
}
