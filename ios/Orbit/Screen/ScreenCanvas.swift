// SPDX-License-Identifier: GPL-3.0-or-later
import AVFoundation
import SwiftUI
import UIKit

/// The PC's picture with pinch zoom, and the touch gestures that become its mouse (PROTOCOL 15 "Phone UI").
///
/// Trackpad (default): drag moves a pointer, tap clicks there (tap twice: double click), hold then drag selects or
/// drags, hold and lift or a two-finger tap right-clicks, two fingers scroll, pinch zooms and the zoomed view follows
/// the pointer. Touch: a tap clicks where the finger is, a drag drags there, hold right-clicks.
final class ScreenCanvasView: UIView, UIGestureRecognizerDelegate {
    /// The events to send: prefix as it is, then wrapped in the keyboard's sticky modifiers (Ctrl+click).
    var onInput: ((_ prefix: [InputEvent], _ wrapped: [InputEvent]) -> Void)?
    var trackpad = true { didSet { drawPointer() } }
    /// The video has no pointer in it: draw the PC's (from its cursor records) in touch mode too.
    private(set) var pointerInPicture = true

    private let content = UIView()
    private let imageLayer = CALayer()
    private var videoLayer: AVSampleBufferDisplayLayer?
    private let pointer = CAShapeLayer()
    private var layout = PictureLayout()
    /// The trackpad pointer, 0..1 of the picture.
    private var cursor = (x: 0.5, y: 0.5)
    private var pcCursor: (Double, Double)?
    private var lastLocalMove = Date.distantPast
    private var scroll = ScrollNotches()
    private var dragging = false
    private var holding = false
    private var held: CGFloat = 0
    private var lastHold = CGPoint.zero
    private var pinching = false
    private let pinch = UIPinchGestureRecognizer()
    private let twoFingerPan = UIPanGestureRecognizer()
    private let haptic = UIImpactFeedbackGenerator(style: .medium)

    override init(frame: CGRect) {
        super.init(frame: frame)
        backgroundColor = .black
        clipsToBounds = true
        isMultipleTouchEnabled = true
        addSubview(content)
        imageLayer.contentsGravity = .resize
        imageLayer.magnificationFilter = .linear
        content.layer.addSublayer(imageLayer)
        let ring = UIBezierPath(ovalIn: CGRect(x: -9, y: -9, width: 18, height: 18))
        pointer.path = ring.cgPath
        pointer.fillColor = UIColor.white.withAlphaComponent(0.25).cgColor
        pointer.strokeColor = UIColor.white.cgColor
        pointer.lineWidth = 2
        pointer.shadowColor = UIColor.black.cgColor
        pointer.shadowOpacity = 0.8
        pointer.shadowRadius = 1.5
        pointer.shadowOffset = .zero
        pointer.isHidden = true
        layer.addSublayer(pointer)

        let tap = UITapGestureRecognizer(target: self, action: #selector(onTap(_:)))
        let twoFingerTap = UITapGestureRecognizer(target: self, action: #selector(onTwoFingerTap(_:)))
        twoFingerTap.numberOfTouchesRequired = 2
        let hold = UILongPressGestureRecognizer(target: self, action: #selector(onHold(_:)))
        hold.minimumPressDuration = 0.4
        let pan = UIPanGestureRecognizer(target: self, action: #selector(onPan(_:)))
        pan.minimumNumberOfTouches = 1
        pan.maximumNumberOfTouches = 1
        twoFingerPan.addTarget(self, action: #selector(onTwoFingerPan(_:)))
        twoFingerPan.minimumNumberOfTouches = 2
        twoFingerPan.maximumNumberOfTouches = 2
        twoFingerPan.delegate = self
        pinch.addTarget(self, action: #selector(onPinch(_:)))
        pinch.delegate = self
        for g in [tap, twoFingerTap, hold, pan, twoFingerPan, pinch] as [UIGestureRecognizer] { addGestureRecognizer(g) }
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not used") }

    override func layoutSubviews() {
        super.layoutSubviews()
        layout.viewW = Double(bounds.width)
        layout.viewH = Double(bounds.height)
        layout.clamp()
        layoutPicture()
    }

    // MARK: picture

    /// Shows the video layer (H.264) instead of still images.
    func showVideo(_ l: AVSampleBufferDisplayLayer) {
        guard videoLayer !== l else { return }
        videoLayer?.removeFromSuperlayer()
        videoLayer = l
        imageLayer.contents = nil
        content.layer.addSublayer(l)
        pointerInPicture = false
        layoutPicture()
    }

    /// Remote control: no picture, an outlined pad the shape of the PC's screen with the pointer on it.
    func showPad() {
        imageLayer.contents = nil
        content.layer.borderWidth = 1
        content.layer.borderColor = UIColor.white.withAlphaComponent(0.25).cgColor
        content.layer.cornerRadius = 8
    }

    /// Back to still images (MJPEG, which has the PC's pointer in it).
    func showImages() {
        videoLayer?.removeFromSuperlayer()
        videoLayer = nil
        pointerInPicture = true
        pcCursor = nil
        layoutPicture()
    }

    func showImage(_ image: CGImage) {
        CATransaction.begin()
        CATransaction.setDisableActions(true)
        imageLayer.contents = image
        CATransaction.commit()
        setPicture(w: image.width, h: image.height)
    }

    /// The picture's size (from a video config or an image); keeps the zoom.
    func setPicture(w: Int, h: Int) {
        guard w > 0, h > 0, Double(w) != layout.picW || Double(h) != layout.picH else { return }
        layout.picW = Double(w)
        layout.picH = Double(h)
        layout.clamp()
        layoutPicture()
    }

    func resetZoom() {
        layout.reset()
        layout.clamp()
        layoutPicture()
    }

    /// The PC's pointer from a cursor record. In trackpad mode the local pointer follows it while the finger rests.
    func setPCCursor(_ p: (Double, Double)?) {
        pcCursor = p
        if trackpad, let p, Date().timeIntervalSince(lastLocalMove) > 1, !dragging, !holding { cursor = (x: p.0, y: p.1) }
        drawPointer()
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
        let p: (Double, Double)? = trackpad ? (cursor.x, cursor.y) : (pointerInPicture ? nil : pcCursor)
        CATransaction.begin()
        CATransaction.setDisableActions(true)
        if let p {
            let (x, y) = layout.viewPoint(p.0, p.1)
            pointer.position = CGPoint(x: x, y: y)
            pointer.isHidden = false
        } else {
            pointer.isHidden = true
        }
        CATransaction.commit()
    }

    // MARK: gestures

    private func picturePoint(_ p: CGPoint) -> (Double, Double)? { layout.picturePoint(Double(p.x), Double(p.y)) }

    private func send(_ prefix: [InputEvent], _ wrapped: [InputEvent] = []) { onInput?(prefix, wrapped) }

    /// Where a click goes: the pointer (trackpad) or the finger (touch). Touch also moves the pointer there.
    private func target(_ g: UIGestureRecognizer) -> (Double, Double)? {
        if trackpad { return (cursor.x, cursor.y) }
        guard let p = picturePoint(g.location(in: self)) else { return nil }
        cursor = (x: p.0, y: p.1)
        drawPointer()
        return p
    }

    /// Moves the trackpad pointer by a finger's movement in view points; a zoomed view follows it.
    private func nudge(_ d: CGPoint) {
        let r = layout.shown
        guard r.w > 0, r.h > 0 else { return }
        cursor.x = min(max(cursor.x + Double(d.x) / r.w, 0), 1)
        cursor.y = min(max(cursor.y + Double(d.y) / r.h, 0), 1)
        lastLocalMove = Date()
        layout.follow(cursor.x, cursor.y)
        layoutPicture()
        send([ScreenEvents.move(cursor.x, cursor.y)])
    }

    @objc private func onTap(_ g: UITapGestureRecognizer) {
        guard let p = target(g) else { return }
        send([ScreenEvents.move(p.0, p.1)], [ScreenEvents.click()])
    }

    @objc private func onTwoFingerTap(_ g: UITapGestureRecognizer) {
        send([ScreenEvents.move(cursor.x, cursor.y)], [ScreenEvents.click(ScreenEvents.right)])
    }

    @objc private func onHold(_ g: UILongPressGestureRecognizer) {
        let loc = g.location(in: self)
        if !trackpad {
            // Touch: hold = right click where the finger is.
            if g.state == .began, let p = target(g) {
                haptic.impactOccurred()
                send([ScreenEvents.move(p.0, p.1)], [ScreenEvents.click(ScreenEvents.right)])
            }
            return
        }
        switch g.state {
        case .began:
            haptic.impactOccurred()
            holding = true
            dragging = false
            held = 0
            lastHold = loc
        case .changed:
            let d = CGPoint(x: loc.x - lastHold.x, y: loc.y - lastHold.y)
            lastHold = loc
            if !dragging {
                held += hypot(d.x, d.y)
                guard held >= 8 else { return }
                dragging = true // hold, then drag: press at the pointer and move with it
                send([ScreenEvents.move(cursor.x, cursor.y), ScreenEvents.down()])
            }
            nudge(d)
        case .ended, .cancelled, .failed:
            if dragging {
                send([ScreenEvents.up()])
            } else if holding && g.state == .ended {
                send([ScreenEvents.move(cursor.x, cursor.y)], [ScreenEvents.click(ScreenEvents.right)]) // hold and lift
            }
            dragging = false
            holding = false
        default:
            break
        }
    }

    @objc private func onPan(_ g: UIPanGestureRecognizer) {
        if trackpad {
            if g.state == .changed || g.state == .ended {
                nudge(g.translation(in: self))
                g.setTranslation(.zero, in: self)
            }
            return
        }
        switch g.state {
        case .began:
            // Touch: press where the drag started, move with the finger, let go at the end.
            let now = g.location(in: self), t = g.translation(in: self)
            guard let p = picturePoint(CGPoint(x: now.x - t.x, y: now.y - t.y)) else { return }
            dragging = true
            cursor = (x: p.0, y: p.1)
            send([ScreenEvents.move(p.0, p.1), ScreenEvents.down()])
        case .changed:
            guard dragging, let p = picturePoint(g.location(in: self)) else { return }
            cursor = (x: p.0, y: p.1)
            send([ScreenEvents.move(p.0, p.1)])
        case .ended, .cancelled, .failed:
            if dragging { send([ScreenEvents.up()]) }
            dragging = false
        default:
            break
        }
        drawPointer()
    }

    @objc private func onTwoFingerPan(_ g: UIPanGestureRecognizer) {
        let t = g.translation(in: self)
        g.setTranslation(.zero, in: self)
        switch g.state {
        case .began:
            scroll.reset()
        case .changed:
            if pinching {
                layout.pan(Double(t.x), Double(t.y))
                layoutPicture()
            } else {
                let n = scroll.add(Double(t.y))
                if n != 0 { send([ScreenEvents.scroll(n)]) }
            }
        default:
            break
        }
    }

    @objc private func onPinch(_ g: UIPinchGestureRecognizer) {
        switch g.state {
        case .began:
            pinching = true
        case .changed:
            let c = g.location(in: self)
            layout.zoom(by: Double(g.scale), at: Double(c.x), Double(c.y))
            g.scale = 1
            layoutPicture()
        default:
            pinching = false
        }
    }

    func gestureRecognizer(_ g: UIGestureRecognizer, shouldRecognizeSimultaneouslyWith other: UIGestureRecognizer) -> Bool {
        (g === pinch && other === twoFingerPan) || (g === twoFingerPan && other === pinch)
    }
}

struct ScreenCanvas: UIViewRepresentable {
    let model: ScreenModel
    let trackpad: Bool

    func makeUIView(context: Context) -> ScreenCanvasView {
        let v = ScreenCanvasView()
        model.attach(v)
        return v
    }

    func updateUIView(_ v: ScreenCanvasView, context: Context) {
        if v.trackpad != trackpad { v.trackpad = trackpad }
    }
}

/// Catches what the iPhone keyboard types (characters, Return, Delete) and hands it on: the keyboard panel's
/// first responder. Autocorrection and smart punctuation are off, so the PC gets exactly the keys pressed.
final class KeyCatcherView: UIView, UIKeyInput {
    var onText: ((String) -> Void)?
    var onBackspace: (() -> Void)?

    override var canBecomeFirstResponder: Bool { true }
    var hasText: Bool { true } // so Delete always reaches deleteBackward
    func insertText(_ text: String) { onText?(text) }
    func deleteBackward() { onBackspace?() }

    var autocorrectionType: UITextAutocorrectionType = .no
    var autocapitalizationType: UITextAutocapitalizationType = .none
    var spellCheckingType: UITextSpellCheckingType = .no
    var smartQuotesType: UITextSmartQuotesType = .no
    var smartDashesType: UITextSmartDashesType = .no
    var smartInsertDeleteType: UITextSmartInsertDeleteType = .no
    var keyboardType: UIKeyboardType = .default
    var returnKeyType: UIReturnKeyType = .default
}

struct KeyCatcher: UIViewRepresentable {
    var active: Bool
    var onText: (String) -> Void
    var onBackspace: () -> Void

    func makeUIView(context: Context) -> KeyCatcherView { KeyCatcherView() }

    func updateUIView(_ v: KeyCatcherView, context: Context) {
        v.onText = onText
        v.onBackspace = onBackspace
        if active && !v.isFirstResponder {
            DispatchQueue.main.async { _ = v.becomeFirstResponder() }
        } else if !active && v.isFirstResponder {
            DispatchQueue.main.async { _ = v.resignFirstResponder() }
        }
    }
}
