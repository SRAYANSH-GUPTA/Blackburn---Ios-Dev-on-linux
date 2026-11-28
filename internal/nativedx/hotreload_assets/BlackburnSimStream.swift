import Foundation
import CoreGraphics
import ImageIO
import IOSurface
import ObjectiveC
import Darwin

typealias FrameCB = @convention(block) () -> Void
typealias SurfCB = @convention(block) (IOSurface?, IOSurface?) -> Void
typealias PropCB = @convention(block) (AnyObject?) -> Void
@objc protocol FramebufferDescriptor {
    @objc(registerScreenCallbacksWithUUID:callbackQueue:frameCallback:surfacesChangedCallback:propertiesChangedCallback:)
    func registerScreenCallbacks(uuid: UUID, callbackQueue: DispatchQueue, frameCallback: @escaping FrameCB,
                                 surfacesChangedCallback: @escaping SurfCB, propertiesChangedCallback: @escaping PropCB)
    @objc(unregisterScreenCallbacksWithUUID:)
    func unregisterScreenCallbacks(uuid: UUID)
}
func warn(_ text: String) { FileHandle.standardError.write(Data((text + "\n").utf8)) }
func die(_ text: String) -> Never { warn(text); exit(1) }
var udid = "", fps = 24, maxWidth = 420, quality = 75
let args = CommandLine.arguments
var i = 1
while i < args.count {
    guard i + 1 < args.count else { die("missing option value") }
    let value = args[i + 1]
    switch args[i] {
    case "--udid": udid = value
    case "--fps": fps = Int(value) ?? 0
    case "--max-width": maxWidth = Int(value) ?? 0
    case "--quality": quality = Int(value) ?? 0
    default: die("unknown option \(args[i])")
    }
    i += 2
}
guard let deviceID = NSUUID(uuidString: udid), (1...30).contains(fps),
      (160...1200).contains(maxWidth), (30...95).contains(quality) else { die("invalid stream options; --udid is required") }
let select = Process()
let pipe = Pipe()
select.executableURL = URL(fileURLWithPath: "/usr/bin/xcode-select")
select.arguments = ["-p"]
select.standardOutput = pipe
do { try select.run() } catch { die("xcode-select: \(error)") }
let developerData = pipe.fileHandleForReading.readDataToEndOfFile()
select.waitUntilExit()
guard select.terminationStatus == 0, let developer = String(data: developerData, encoding: .utf8)?.trimmingCharacters(in: .whitespacesAndNewlines), !developer.isEmpty else { die("no active Xcode") }
guard dlopen("/Library/Developer/PrivateFrameworks/CoreSimulator.framework/CoreSimulator", RTLD_NOW) != nil else { die("cannot load CoreSimulator") }
let kit = dlopen(developer + "/Library/PrivateFrameworks/SimulatorKit.framework/SimulatorKit", RTLD_NOW)
guard let cls = NSClassFromString("SimServiceContext") as? NSObject.Type,
      let context = cls.perform(NSSelectorFromString("sharedServiceContextForDeveloperDir:error:"), with: developer, with: nil)?.takeUnretainedValue() as? NSObject,
      let set = context.perform(NSSelectorFromString("defaultDeviceSetWithError:"), with: nil)?.takeUnretainedValue() as? NSObject,
      let devices = set.value(forKey: "devicesByUDID") as? [NSUUID: NSObject], let device = devices[deviceID],
      let io = device.perform(NSSelectorFromString("io"))?.takeUnretainedValue() as? NSObject else { die("simulator \(udid) not found") }
io.perform(NSSelectorFromString("updateIOPorts"))
guard let ports = io.value(forKey: "deviceIOPorts") as? [NSObject] else { die("no simulator IO ports") }
func surfaceOf(_ descriptor: NSObject) -> IOSurface? {
    for name in ["framebufferSurface", "maskedFramebufferSurface"] {
        let selector = NSSelectorFromString(name)
        if descriptor.responds(to: selector), let value = descriptor.perform(selector)?.takeUnretainedValue() {
            return unsafeBitCast(value, to: IOSurface.self)
        }
    }
    return nil
}
var descriptor: NSObject?, largest = -1
for port in ports {
    guard let identifier = port.perform(NSSelectorFromString("portIdentifier"))?.takeUnretainedValue(),
          "\(identifier)" == "com.apple.framebuffer.display",
          let candidate = port.perform(NSSelectorFromString("descriptor"))?.takeUnretainedValue() as? NSObject,
          candidate.responds(to: NSSelectorFromString("framebufferSurface")) else { continue }
    let surface = surfaceOf(candidate)
    let area = surface.map { IOSurfaceGetWidth($0) * IOSurfaceGetHeight($0) } ?? 0
    if area > largest { largest = area; descriptor = candidate }
}
guard let descriptor,
      descriptor.responds(to: NSSelectorFromString("registerScreenCallbacksWithUUID:callbackQueue:frameCallback:surfacesChangedCallback:propertiesChangedCallback:")),
      descriptor.responds(to: NSSelectorFromString("unregisterScreenCallbacksWithUUID:")) else { die("no framebuffer callbacks") }
let framebuffer = unsafeBitCast(descriptor, to: FramebufferDescriptor.self)
let queue = DispatchQueue(label: "blackburn.sim.stream", qos: .userInteractive)
let outputLock = NSLock()
let stateLock = NSLock()
let uuid = UUID()
// All capture state belongs to queue; callbacks coalesce into one pending encode.
var surface = surfaceOf(descriptor)
var lastSurface: IOSurface?, lastSeed: UInt32?, lastEmit = Date.distantPast
var forceEmit = true
var pending: DispatchWorkItem?
var orientation: UInt32 = 1
var workspacePort: mach_port_t = 0
let lookupSel = NSSelectorFromString("lookup:error:")
typealias LookupFn = @convention(c) (AnyObject, Selector, NSString, UnsafeMutablePointer<NSError?>?) -> UInt32
let lookupImp = device.responds(to: lookupSel) ? class_getMethodImplementation(type(of: device), lookupSel) : nil
let lookupFn = lookupImp.map { unsafeBitCast($0, to: LookupFn.self) }

func currentOrientation() -> UInt32 {
    stateLock.lock()
    let v = orientation
    stateLock.unlock()
    return v
}

func resolveWorkspacePortLocked() -> mach_port_t {
    if workspacePort != 0 { return workspacePort }
    guard let fn = lookupFn else { return 0 }
    var err: NSError? = nil
    let port = fn(device, lookupSel, "PurpleWorkspacePort" as NSString, &err)
    if port != 0 && port != 0xffffffff && port != 0xfffffffe {
        workspacePort = port
        return port
    }
    return 0
}

func releaseWorkspacePortLocked() {
    if workspacePort != 0 {
        mach_port_deallocate(mach_task_self_, workspacePort)
        workspacePort = 0
    }
}

func sendOrientation(_ value: UInt32) {
    stateLock.lock()
    defer { stateLock.unlock() }
    let raw = UnsafeMutableRawBufferPointer.allocate(byteCount: 0x6c, alignment: 8)
    defer { raw.deallocate() }
    for attempt in 0..<2 {
        let port = resolveWorkspacePortLocked()
        guard port != 0 else {
            if attempt == 1 { warn("warning: PurpleWorkspacePort unavailable") }
            return
        }
        raw.initializeMemory(as: UInt8.self, repeating: 0)
        raw.storeBytes(of: UInt32(0x00000013).littleEndian, toByteOffset: 0x00, as: UInt32.self)
        raw.storeBytes(of: UInt32(0x6c).littleEndian, toByteOffset: 0x04, as: UInt32.self)
        raw.storeBytes(of: UInt32(port).littleEndian, toByteOffset: 0x08, as: UInt32.self)
        raw.storeBytes(of: Int32(0x7b).littleEndian, toByteOffset: 0x14, as: Int32.self)
        raw.storeBytes(of: UInt32(0x00020032).littleEndian, toByteOffset: 0x18, as: UInt32.self)
        raw.storeBytes(of: UInt32(4).littleEndian, toByteOffset: 0x48, as: UInt32.self)
        raw.storeBytes(of: UInt32(value).littleEndian, toByteOffset: 0x4c, as: UInt32.self)
        let header = raw.baseAddress!.assumingMemoryBound(to: mach_msg_header_t.self)
        let rc = Darwin.mach_msg(header, MACH_SEND_MSG, 0x6c, 0, mach_port_name_t(MACH_PORT_NULL), MACH_MSG_TIMEOUT_NONE, mach_port_name_t(MACH_PORT_NULL))
        if rc == KERN_SUCCESS { return }
        releaseWorkspacePortLocked()
        if attempt == 1 { warn("warning: orientation mach_msg failed (\(rc))") }
    }
}

func jpeg(_ surface: IOSurface) -> (Data, Int, Int, Int, Int)? {
    guard IOSurfaceLock(surface, .readOnly, nil) == 0 else { return nil }
    let image: CGImage?
    let pixelW = IOSurfaceGetWidth(surface), pixelH = IOSurfaceGetHeight(surface)
    let stride = IOSurfaceGetBytesPerRow(surface)
    // Copy while locked so ImageIO never reads a compositor-owned buffer after unlock.
    do {
        defer { IOSurfaceUnlock(surface, .readOnly, nil) }
        guard pixelW > 0, pixelH > 0, stride > 0, stride >= pixelW * 4,
              pixelH <= Int.max / stride else { return nil }
        let base = IOSurfaceGetBaseAddress(surface)
        let data = Data(bytes: base, count: stride * pixelH)
        guard let provider = CGDataProvider(data: data as CFData) else { return nil }
        image = CGImage(width: pixelW, height: pixelH, bitsPerComponent: 8, bitsPerPixel: 32,
                        bytesPerRow: stride, space: CGColorSpaceCreateDeviceRGB(),
                        bitmapInfo: CGBitmapInfo(rawValue: CGBitmapInfo.byteOrder32Little.rawValue | CGImageAlphaInfo.premultipliedFirst.rawValue),
                        provider: provider, decode: nil, shouldInterpolate: true, intent: .defaultIntent)
    }
    guard let image else { return nil }
    let orient = currentOrientation()
    let scaledW = min(pixelW, maxWidth)
    let scaledH = max(1, Int(round(Double(pixelH) * Double(scaledW) / Double(pixelW))))
    let outW = (orient == 3 || orient == 4) ? scaledH : scaledW
    let outH = (orient == 3 || orient == 4) ? scaledW : scaledH
    let rotPixW = (orient == 3 || orient == 4) ? pixelH : pixelW
    let rotPixH = (orient == 3 || orient == 4) ? pixelW : pixelH
    guard let context = CGContext(data: nil, width: outW, height: outH, bitsPerComponent: 8, bytesPerRow: 0,
                                  space: CGColorSpaceCreateDeviceRGB(), bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue) else { return nil }
    context.interpolationQuality = .medium
    switch orient {
    case 2:
        context.translateBy(x: CGFloat(outW), y: CGFloat(outH))
        context.rotate(by: .pi)
    case 3:
        context.translateBy(x: CGFloat(outW), y: 0)
        context.rotate(by: .pi / 2)
    case 4:
        context.translateBy(x: 0, y: CGFloat(outH))
        context.rotate(by: -.pi / 2)
    default:
        break
    }
    context.draw(image, in: CGRect(x: 0, y: 0, width: scaledW, height: scaledH))
    guard let scaled = context.makeImage() else { return nil }
    let data = NSMutableData()
    guard let destination = CGImageDestinationCreateWithData(data, "public.jpeg" as CFString, 1, nil) else { return nil }
    CGImageDestinationAddImage(destination, scaled, [kCGImageDestinationLossyCompressionQuality: Double(quality) / 100.0] as CFDictionary)
    guard CGImageDestinationFinalize(destination) else { return nil }
    return (data as Data, outW, outH, rotPixW, rotPixH)
}
func emit() {
    guard let current = surface ?? surfaceOf(descriptor) else { return }
    let seed = IOSurfaceGetSeed(current)
    guard forceEmit || current !== lastSurface || seed != lastSeed else { return }
    forceEmit = false
    guard let (data, w, h, pw, ph) = jpeg(current) else { return }
    lastSurface = current; lastSeed = seed; lastEmit = Date()
    outputLock.lock()
    defer { outputLock.unlock() }
    let header = Data("FRAME \(data.count) \(w) \(h) \(pw) \(ph)\n".utf8)
    let headerOK = header.withUnsafeBytes { fwrite($0.baseAddress!, 1, header.count, stdout) == header.count }
    let dataOK = data.withUnsafeBytes { fwrite($0.baseAddress!, 1, data.count, stdout) == data.count }
    if !headerOK || !dataOK || fflush(stdout) != 0 { framebuffer.unregisterScreenCallbacks(uuid: uuid); exit(0) }
}
func schedule(force: Bool = false) {
    forceEmit = forceEmit || force
    if force { pending?.cancel(); pending = nil; emit(); return }
    guard pending == nil else { return }
    let delay = max(0, 1.0 / Double(fps) - Date().timeIntervalSince(lastEmit))
    let work = DispatchWorkItem { pending = nil; emit() }
    pending = work
    queue.asyncAfter(deadline: .now() + delay, execute: work)
}
framebuffer.registerScreenCallbacks(uuid: uuid, callbackQueue: queue,
    frameCallback: { schedule() },
    surfacesChangedCallback: { unmasked, masked in surface = unmasked ?? masked; schedule() },
    propertiesChangedCallback: { _ in schedule() })
queue.async { schedule(force: true) }

// Private HID APIs are optional: an incompatible SimulatorKit still permits video.
typealias MouseMessage = @convention(c) (UnsafeMutablePointer<CGPoint>, UnsafeMutablePointer<CGPoint>?, UInt32, UInt64, UInt64, Double, Double) -> UnsafeMutableRawPointer?
typealias ButtonMessage = @convention(c) (UInt32, UInt32, UInt32) -> UnsafeMutableRawPointer?
typealias SendMessage = @convention(c) (AnyObject, Selector, UnsafeMutableRawPointer, Bool, DispatchQueue?, AnyObject?) -> Void
typealias SendSimple = @convention(c) (AnyObject, Selector, UnsafeMutableRawPointer) -> Void
var hid: NSObject?
if let hidClass = (NSClassFromString("SimulatorKit.SimDeviceLegacyHIDClient") ?? NSClassFromString("SimDeviceLegacyHIDClient")) as? NSObject.Type,
   let allocated = hidClass.perform(NSSelectorFromString("alloc"))?.takeUnretainedValue() as? NSObject,
   allocated.responds(to: NSSelectorFromString("initWithDevice:error:")) {
    hid = allocated.perform(NSSelectorFromString("initWithDevice:error:"), with: device, with: nil)?.takeRetainedValue() as? NSObject
}
let mouse = kit.flatMap { dlsym($0, "IndigoHIDMessageForMouseNSEvent") }.map { unsafeBitCast($0, to: MouseMessage.self) }
let button = kit.flatMap { dlsym($0, "IndigoHIDMessageForButton") }.map { unsafeBitCast($0, to: ButtonMessage.self) }
let sendSelector = NSSelectorFromString("sendWithMessage:freeWhenDone:completionQueue:completion:")
let simpleSelector = NSSelectorFromString("sendWithMessage:")
let sendMethod = hid.flatMap { $0.responds(to: sendSelector) ? class_getInstanceMethod(type(of: $0), sendSelector) : nil }
let simpleMethod = hid.flatMap { $0.responds(to: simpleSelector) ? class_getInstanceMethod(type(of: $0), simpleSelector) : nil }
if hid == nil || mouse == nil || button == nil || (sendMethod == nil && simpleMethod == nil) { warn("warning: SimulatorKit HID unavailable; video remains enabled") }
func send(_ message: UnsafeMutableRawPointer?) {
    guard let message else { return }
    guard let hid else { free(message); return }
    if let method = sendMethod {
        unsafeBitCast(method_getImplementation(method), to: SendMessage.self)(hid, sendSelector, message, true, nil, nil)
    } else if let method = simpleMethod {
        // shortcut: legacy ownership is undocumented; verify before qualifying older SimulatorKit.
        // Hand the buffer to the client rather than risk freeing an asynchronous message.
        unsafeBitCast(method_getImplementation(method), to: SendSimple.self)(hid, simpleSelector, message)
    } else { free(message) }
}
func touch(_ type: UInt32, _ u: Double, _ v: Double) {
    let cu = min(1, max(0, u))
    let cv = min(1, max(0, v))
    let px: Double
    let py: Double
    switch currentOrientation() {
    case 2:
        px = 1 - cu; py = 1 - cv
    case 3:
        px = 1 - cv; py = cu
    case 4:
        px = cv; py = 1 - cu
    default:
        px = cu; py = cv
    }
    var point = CGPoint(x: px, y: py)
    send(mouse?(&point, nil, 0x32, UInt64(type), 0, 1.0, 1.0))
}
func applyOrientation(_ next: UInt32) {
    stateLock.lock()
    orientation = next
    stateLock.unlock()
    sendOrientation(next)
    queue.async { schedule(force: true) }
    queue.asyncAfter(deadline: .now() + 0.35) { schedule(force: true) }
}
func stop() {
    framebuffer.unregisterScreenCallbacks(uuid: uuid)
    if currentOrientation() != 1 { sendOrientation(1) }
    stateLock.lock()
    releaseWorkspacePortLocked()
    stateLock.unlock()
    exit(0)
}
signal(SIGPIPE, SIG_IGN)
signal(SIGINT, SIG_IGN)
signal(SIGTERM, SIG_IGN)
let signals = [SIGINT, SIGTERM].map { number -> DispatchSourceSignal in
    let source = DispatchSource.makeSignalSource(signal: number, queue: .main)
    source.setEventHandler { stop() }; source.resume(); return source
}
let input = Thread {
    while let line = readLine() {
        let parts = line.split(whereSeparator: { $0.isWhitespace }).map(String.init)
        if parts == ["PING"] { queue.async { schedule(force: true) }; continue }
        if parts.count == 2, parts[0] == "ROTATE" {
            let cur = currentOrientation()
            if parts[1] == "left" {
                let next: UInt32 = (cur == 1) ? 3 : (cur == 3 ? 4 : (cur == 2 ? 4 : 1))
                applyOrientation(next)
            } else if parts[1] == "right" {
                let next: UInt32 = (cur == 1) ? 4 : (cur == 4 ? 3 : (cur == 2 ? 3 : 1))
                applyOrientation(next)
            }
            continue
        }
        if parts.count == 2, parts[0] == "ORIENT",
           let next: UInt32 = ["portrait": 1, "upside-down": 2, "landscape-left": 3, "landscape-right": 4][parts[1]] {
            applyOrientation(next)
            continue
        }
        if parts.count == 2, parts[0] == "BUTTON", let code: UInt32 = ["home": 0, "lock": 1][parts[1]] {
            send(button?(code, 1, 0x33)); usleep(30_000); send(button?(code, 2, 0x33))
        } else if parts.count == 3, parts[0] == "TAP", let x = Double(parts[1]), let y = Double(parts[2]), x.isFinite, y.isFinite {
            touch(1, x, y); usleep(30_000); touch(2, x, y)
        } else if parts.count == 4, parts[0] == "TOUCH", let event: UInt32 = ["down": 1, "move": 6, "up": 2][parts[1]],
                  let x = Double(parts[2]), let y = Double(parts[3]), x.isFinite, y.isFinite { touch(event, x, y) }
    }
    DispatchQueue.main.async { stop() }
}
sendOrientation(1)
input.start()
RunLoop.main.run()
