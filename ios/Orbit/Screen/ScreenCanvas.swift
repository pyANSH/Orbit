// SPDX-License-Identifier: GPL-3.0-or-later
import AVFoundation
import SwiftUI
import UIKit
import VideoToolbox

/// The PC's picture with pinch zoom, and the fingers that become its mouse (Core/TouchGestures.swift: which gesture is
/// which; Core/PointerMotion.swift: how fast the pointer goes). Remote control has no picture: the whole view is a
/// trackpad then, which moves the PC's pointer from wherever it is, like a laptop's.
final class ScreenCanvasView: UIView {
    weak var model: ScreenModel?
    var trackpad = true {
        didSet {
            guard trackpad != oldValue else { return }
            perform(gestures.cancel())
            gestures.trackpad = trackpad
            drawPointer()
        }
    }
    /// The iPhone's keyboard covers part of the screen: the picture keeps its size in landscape.
    var keyboard = false { didSet { if keyboard != oldValue { setNeedsLayout() } } }

    private let content = UIView()
    private let imageLayer = CALayer()
    private var videoLayer: AVSampleBufferDisplayLayer?
    /// The pointer where the picture has the PC's own in it (MJPEG): a ring around the exact point.
    private let ring = CAShapeLayer()
    /// The pointer over the video, which has none: drawn in the PC's shape.
    private let arrow = CALayer()
    private var art = PointerArt.arrow
    private var shape = "default"
    private var layout = PictureLayout()
    /// No picture, only a trackpad (Remote control).
    private var pad = false
    /// The trackpad pointer, 0..1 of the picture.
    private(set) var cursor = (x: 0.5, y: 0.5)
    /// Where the pointer drawn here is, when that is ours to say: the mouse buttons press there. nil: where the PC's is.
    var pointer: (Double, Double)? { pad || !trackpad ? nil : (cursor.x, cursor.y) }
    private var pcCursor: (Double, Double)?
    private var pcHides = false
    private var lastLocalMove = Date.distantPast
    private var gestures = TouchGestures()
    private var ids: [ObjectIdentifier: Int] = [:]
    private var nextId = 0
    private var holdTimer: Timer?
    private var speed = PointerSpeed()
    private var glide: ScrollMomentum?
    private var link: CADisplayLink?
    private var lastTap = (x: 0.0, y: 0.0, at: Date.distantPast)
    private let haptic = UIImpactFeedbackGenerator(style: .medium)

    override init(frame: CGRect) {
        super.init(frame: frame)
        backgroundColor = .black
        clipsToBounds = true
        isMultipleTouchEnabled = true
        isAccessibilityElement = true
        accessibilityTraits = .allowsDirectInteraction
        content.isUserInteractionEnabled = false
        addSubview(content)
        imageLayer.contentsGravity = .resize
        imageLayer.magnificationFilter = .linear
        content.layer.addSublayer(imageLayer)
        let path = UIBezierPath(ovalIn: CGRect(x: -9, y: -9, width: 18, height: 18))
        path.append(UIBezierPath(ovalIn: CGRect(x: -1, y: -1, width: 2, height: 2)))
        ring.path = path.cgPath
        ring.fillColor = UIColor.white.withAlphaComponent(0.25).cgColor
        ring.strokeColor = UIColor.white.cgColor
        ring.lineWidth = 2
        for l in [ring, arrow] {
            l.shadowColor = UIColor.black.cgColor
            l.shadowOpacity = 0.8
            l.shadowRadius = 1.5
            l.shadowOffset = .zero
            l.isHidden = true
            layer.addSublayer(l)
        }
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not used") }

    override func willMove(toWindow w: UIWindow?) {
        super.willMove(toWindow: w)
        if w == nil { letGo() }
    }

    override func layoutSubviews() {
        super.layoutSubviews()
        layout.viewW = Double(bounds.width)
        layout.viewH = Double(bounds.height)
        // Landscape with the keyboard leaves a strip: the picture stays as large as without it.
        let w = window?.bounds.size ?? .zero
        layout.fullH = keyboard && w.width > w.height ? Double(w.height - (window?.safeAreaInsets.bottom ?? 0)) : 0
        layout.clamp()
        layout.follow(cursor.x, cursor.y)
        layoutPicture()
        if !keyboard, bounds.width > 0, bounds.height > 0 { model?.viewResized(bounds.size) }
    }

    // MARK: picture

    /// Shows the video layer (H.264) instead of still images.
    func showVideo(_ l: AVSampleBufferDisplayLayer) {
        guard videoLayer !== l else { return }
        videoLayer?.removeFromSuperlayer()
        videoLayer = l
        imageLayer.contents = nil
        content.layer.addSublayer(l)
        pcHides = false
        layoutPicture()
    }

    /// Remote control: no picture and no pointer of our own; the PC's moves on its own screen.
    func showPad() {
        guard !pad else { return }
        pad = true
        gestures.canZoom = false
        imageLayer.contents = nil
        backgroundColor = UIColor(white: 0.09, alpha: 1)
        layer.cornerRadius = 16
        layer.cornerCurve = .continuous
        drawPointer()
    }

    /// Back to still images (MJPEG, which has the PC's pointer in it).
    func showImages() {
        videoLayer?.removeFromSuperlayer()
        videoLayer = nil
        pcCursor = nil
        pcHides = false
        layoutPicture()
    }

    func showImage(_ image: CGImage) {
        CATransaction.begin()
        CATransaction.setDisableActions(true)
        imageLayer.contents = image
        CATransaction.commit()
        setPicture(w: image.width, h: image.height)
    }

    /// What is shown now, video or image; nil before the first picture.
    func shownPicture() -> CGImage? {
        guard let videoLayer else { return imageLayer.contents.map { $0 as! CGImage } } // only showImage sets it
        guard let frame = videoLayer.sampleBufferRenderer.displayedPixelBuffer() else { return nil }
        var image: CGImage?
        VTCreateCGImageFromCVPixelBuffer(frame, options: nil, imageOut: &image)
        return image
    }

    /// The picture's size (from a video config or an image); keeps the zoom.
    func setPicture(w: Int, h: Int) {
        guard w > 0, h > 0, Double(w) != layout.picW || Double(h) != layout.picH else { return }
        layout.picW = Double(w)
        layout.picH = Double(h)
        layout.clamp()
        layout.follow(cursor.x, cursor.y)
        layoutPicture()
    }

    func resetZoom() {
        layout.reset()
        layout.clamp()
        layoutPicture()
    }

    /// The PC's pointer from a cursor record. In trackpad mode the local pointer follows it while the finger rests.
    func setPCCursor(_ c: VideoCursor) {
        pcCursor = c.point
        pcHides = c.on == false
        if let s = c.shape, s != shape || c.png != nil {
            shape = s
            art = PointerArt.of(c)
        }
        if trackpad, let p = c.point, gestures.isIdle, Date().timeIntervalSince(lastLocalMove) > 0.6 {
            cursor = (x: p.0, y: p.1)
            layout.follow(cursor.x, cursor.y)
            layoutPicture()
        } else {
            drawPointer()
        }
    }

    private func layoutPicture() {
        CATransaction.begin()
        CATransaction.setDisableActions(true)
        let r = layout.shown
        content.frame = CGRect(x: r.x, y: r.y, width: r.w, height: r.h)
        imageLayer.frame = content.bounds
        videoLayer?.frame = content.bounds
        CATransaction.commit()
        drawPointer()
    }

    private func drawPointer() {
        CATransaction.begin()
        CATransaction.setDisableActions(true)
        defer { CATransaction.commit() }
        ring.isHidden = true
        arrow.isHidden = true
        guard !pad else { return }
        if videoLayer == nil {
            guard trackpad else { return } // the picture shows the PC's pointer
            let (x, y) = layout.viewPoint(cursor.x, cursor.y)
            ring.position = CGPoint(x: x, y: y)
            ring.isHidden = false
            return
        }
        // A program that hides the pointer (a video, typing) hides it here too, unless it is being moved.
        let moving = Date().timeIntervalSince(lastLocalMove) < 1.5
        guard let p = trackpad ? (pcHides && !moving ? nil : (cursor.x, cursor.y)) : pcCursor else { return }
        let (x, y) = layout.viewPoint(p.0, p.1)
        arrow.contents = art.image.cgImage
        arrow.contentsScale = art.image.scale
        arrow.frame = CGRect(origin: CGPoint(x: x - art.hot.x, y: y - art.hot.y), size: art.image.size)
        arrow.isHidden = false
    }

    // MARK: touches

    /// Back's swipe and other gestures around this view don't take a finger that is on the trackpad.
    override func gestureRecognizerShouldBegin(_ g: UIGestureRecognizer) -> Bool { g.view === self }

    private func id(_ t: UITouch) -> Int {
        let k = ObjectIdentifier(t)
        if let i = ids[k] { return i }
        nextId += 1
        ids[k] = nextId
        return nextId
    }

    override func touchesBegan(_ touches: Set<UITouch>, with event: UIEvent?) {
        haptic.prepare()
        for t in touches.sorted(by: { $0.timestamp < $1.timestamp }) {
            let p = t.location(in: self)
            perform(gestures.down(id(t), Double(p.x), Double(p.y), at: t.timestamp))
        }
        waitForHold()
    }

    override func touchesMoved(_ touches: Set<UITouch>, with event: UIEvent?) {
        let moved = touches.map { t in
            let p = t.location(in: self)
            return (id: id(t), x: Double(p.x), y: Double(p.y))
        }
        perform(gestures.move(moved, at: touches.map(\.timestamp).max() ?? ProcessInfo.processInfo.systemUptime))
        if gestures.holdAt == nil { holdTimer?.invalidate() }
    }

    override func touchesEnded(_ touches: Set<UITouch>, with event: UIEvent?) {
        for t in touches {
            perform(gestures.up(id(t), at: t.timestamp))
            ids[ObjectIdentifier(t)] = nil
        }
        waitForHold()
    }

    override func touchesCancelled(_ touches: Set<UITouch>, with event: UIEvent?) { letGo() }

    /// Ends whatever the fingers were doing; a pressed button comes up.
    func letGo() {
        ids = [:]
        holdTimer?.invalidate()
        stopGlide()
        perform(gestures.cancel())
    }

    private func waitForHold() {
        holdTimer?.invalidate()
        guard let at = gestures.holdAt else { return }
        let t = Timer(timeInterval: max(at - ProcessInfo.processInfo.systemUptime, 0), repeats: false) { [weak self] _ in
            MainActor.assumeIsolated {
                guard let self else { return }
                self.perform(self.gestures.tick(max(ProcessInfo.processInfo.systemUptime, at)))
            }
        }
        RunLoop.main.add(t, forMode: .common)
        holdTimer = t
    }

    /// Touch: two taps never land on the same point, and the PC takes a double click only within a few pixels. The
    /// second one counts where the first was.
    private func tapped(_ x: Double, _ y: Double) -> (x: Double, y: Double) {
        let now = Date()
        defer { lastTap.at = now }
        if !trackpad, now.timeIntervalSince(lastTap.at) < 0.45, hypot(x - lastTap.x, y - lastTap.y) < 24 { return (lastTap.x, lastTap.y) }
        lastTap.x = x
        lastTap.y = y
        return (x, y)
    }

    /// Where a click goes: nil on the plain trackpad (where the PC's pointer is), the pointer, or the finger (touch),
    /// which takes the pointer there. false: beside the picture, nothing happens.
    private func aim(_ p: (x: Double, y: Double)) -> (ok: Bool, at: (Double, Double)?) {
        if pad { return (true, nil) }
        if !trackpad {
            guard let p = layout.picturePoint(p.x, p.y) else { return (false, nil) }
            cursor = (x: p.0, y: p.1)
            lastLocalMove = Date()
            drawPointer()
        }
        return (true, (cursor.x, cursor.y))
    }

    /// What the fingers did, on the PC.
    func perform(_ actions: [TouchGestures.Action]) {
        guard let model else { return }
        for a in actions {
            switch a {
            case .touched:
                stopGlide()
                speed.reset()
                speed.setting = model.pad.pointer
            case .move(let dx, let dy, let dt):
                let d = speed.move(dx, dy, dt: dt)
                if pad { model.movePointer(by: d.0, d.1) } else { movePointer(d.0, d.1) }
            case .tap(let x, let y):
                let to = aim(tapped(x, y))
                if to.ok { model.click(ScreenEvents.left, at: to.at) }
            case .rightTap(let x, let y):
                let to = aim((x, y))
                if to.ok { model.click(ScreenEvents.right, at: to.at) }
            case .middleTap(let x, let y):
                let to = aim((x, y))
                if to.ok { model.click(ScreenEvents.middle, at: to.at) }
            case .held:
                haptic.impactOccurred()
            case .press(let x, let y):
                let to = aim((x, y))
                if to.ok { model.press(ScreenEvents.left, at: to.at, by: .canvas) }
            case .release:
                model.release(ScreenEvents.left, by: .canvas)
            case .drag(let x, let y):
                if let p = layout.picturePoint(x, y) {
                    cursor = (x: p.0, y: p.1)
                    lastLocalMove = Date()
                    drawPointer()
                    model.movePointer(to: p.0, p.1)
                }
            case .scrollBegan(let x, let y):
                model.scrollBegan(at: trackpad ? nil : aim((x, y)).at) // touch: what is under the fingers scrolls
            case .scroll(let dx, let dy):
                model.scroll(dx, dy)
            case .scrollEnded(let vx, let vy):
                startGlide(vx, vy)
                if glide == nil { model.scrollEnded() }
            case .zoom(let factor, let x, let y, let dx, let dy):
                layout.pan(dx, dy)
                layout.zoom(by: factor, at: x, y)
                layoutPicture()
            }
        }
    }

    /// Moves the pointer over the picture; a zoomed view follows it.
    private func movePointer(_ dx: Double, _ dy: Double) {
        let r = layout.shown, long = max(r.w, r.h)
        cursor.x = min(max(cursor.x + PointerSpeed.part(dx, of: r.w, long: long), 0), 1)
        cursor.y = min(max(cursor.y + PointerSpeed.part(dy, of: r.h, long: long), 0), 1)
        lastLocalMove = Date()
        layout.follow(cursor.x, cursor.y)
        layoutPicture()
        model?.movePointer(to: cursor.x, cursor.y)
    }

    // MARK: scrolling that goes on

    private func startGlide(_ vx: Double, _ vy: Double) {
        guard let g = ScrollMomentum(vx: vx, vy: vy) else { return }
        glide = g
        let l = CADisplayLink(target: self, selector: #selector(onFrame(_:)))
        l.add(to: .main, forMode: .common)
        link = l
    }

    private func stopGlide() {
        link?.invalidate() // it holds this view until then
        link = nil
        if glide != nil { model?.scrollEnded() }
        glide = nil
    }

    @objc private func onFrame(_ l: CADisplayLink) {
        guard let d = glide?.step(l.targetTimestamp - l.timestamp), let model, model.takesInput else { stopGlide(); return }
        model.scroll(d.0, d.1)
    }
}

/// The PC's pointer as it is drawn over the video: its shape, and the point of the image that is the exact position.
struct PointerArt {
    let image: UIImage
    let hot: CGPoint

    static let arrow = symbol("cursorarrow", hot: CGPoint(x: 0.12, y: 0.06))

    static func of(_ c: VideoCursor) -> PointerArt {
        switch c.shape ?? "default" {
        case "text": return PointerArt(image: ibeam, hot: CGPoint(x: ibeam.size.width / 2, y: ibeam.size.height / 2))
        case "pointer": return symbol("hand.point.up.left.fill", hot: CGPoint(x: 0.1, y: 0.05))
        case "crosshair": return symbol("plus", hot: CGPoint(x: 0.5, y: 0.5))
        case "move": return symbol("arrow.up.and.down.and.arrow.left.and.right", hot: CGPoint(x: 0.5, y: 0.5))
        case "ns-resize": return symbol("arrow.up.and.down", hot: CGPoint(x: 0.5, y: 0.5))
        case "ew-resize": return symbol("arrow.left.and.right", hot: CGPoint(x: 0.5, y: 0.5))
        case "nwse-resize": return symbol("arrow.up.left.and.arrow.down.right", hot: CGPoint(x: 0.5, y: 0.5))
        case "nesw-resize": return symbol("arrow.up.right.and.arrow.down.left", hot: CGPoint(x: 0.5, y: 0.5))
        case "not-allowed": return symbol("nosign", hot: CGPoint(x: 0.5, y: 0.5))
        case "image": return own(c) ?? arrow
        default: return arrow // wait, progress and help too: the arrow still shows the exact point
        }
    }

    private static func symbol(_ name: String, hot: CGPoint) -> PointerArt {
        let config = UIImage.SymbolConfiguration(pointSize: 18, weight: .semibold)
        let s = UIImage(systemName: name, withConfiguration: config) ?? UIImage()
        // Drawn into a bitmap: a layer shows a symbol's image without its color. The dark edge keeps it visible on white.
        let edge = 1.0
        let size = CGSize(width: s.size.width + 2 * edge, height: s.size.height + 2 * edge)
        let image = UIGraphicsImageRenderer(size: size).image { _ in
            let dark = s.withTintColor(.black, renderingMode: .alwaysOriginal)
            for (x, y) in [(0.0, 0.0), (1, 0), (2, 0), (0, 1), (2, 1), (0, 2), (1, 2), (2, 2)] { dark.draw(at: CGPoint(x: x * edge, y: y * edge)) }
            s.withTintColor(.white, renderingMode: .alwaysOriginal).draw(at: CGPoint(x: edge, y: edge))
        }
        return PointerArt(image: image, hot: CGPoint(x: edge + s.size.width * hot.x, y: edge + s.size.height * hot.y))
    }

    private static let ibeam: UIImage = UIGraphicsImageRenderer(size: CGSize(width: 14, height: 24)).image { _ in
        let p = UIBezierPath()
        for (a, b) in [((7, 2), (7, 22)), ((3, 2), (11, 2)), ((3, 22), (11, 22))] {
            p.move(to: CGPoint(x: a.0, y: a.1))
            p.addLine(to: CGPoint(x: b.0, y: b.1))
        }
        p.lineCapStyle = .round
        for (width, color) in [(3.6, UIColor.black), (1.6, .white)] {
            p.lineWidth = width
            color.setStroke()
            p.stroke()
        }
    }

    /// An app's own pointer, sent as a small PNG.
    private static func own(_ c: VideoCursor) -> PointerArt? {
        guard let png = c.png, png.hasPrefix("data:image/png;base64,"), png.utf8.count < 262_144,
              let data = Data(base64Encoded: String(png.dropFirst(22))), let raw = UIImage(data: data, scale: 1.5),
              raw.size.width > 0, raw.size.width <= 200, raw.size.height <= 200 else { return nil }
        return PointerArt(image: raw, hot: CGPoint(x: min(max(c.hx ?? 0, 0), 200) / 1.5, y: min(max(c.hy ?? 0, 0), 200) / 1.5))
    }
}

struct ScreenCanvas: UIViewRepresentable {
    let model: ScreenModel
    let trackpad: Bool
    let keyboard: Bool

    func makeUIView(context: Context) -> ScreenCanvasView {
        let v = ScreenCanvasView()
        model.attach(v)
        return v
    }

    func updateUIView(_ v: ScreenCanvasView, context: Context) {
        v.trackpad = trackpad
        v.keyboard = keyboard
        v.accessibilityLabel = model.remote ? "Trackpad for \(model.name)" : "Screen of \(model.name)"
    }

    static func dismantleUIView(_ v: ScreenCanvasView, coordinator: ()) { v.letGo() }
}
