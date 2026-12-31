// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI
import UIKit

/// Takes everything typed on this iPhone for the PC: the iPhone's keyboard, input methods that compose text (Japanese,
/// Chinese, Korean), swipe typing, dictation, and a keyboard connected to the iPhone. It holds the focus the whole
/// time the PC's screen is open, so a connected keyboard works without opening the key panel; the iPhone's own
/// keyboard only shows with the panel.
///
/// A text view does the composing. What changes in its text goes to the PC as text and Backspace (TypedText).
/// Autocorrection and smart punctuation are off, so the PC gets exactly the keys pressed.
final class KeyCatcherView: UITextView, UITextViewDelegate {
    /// Text typed. false: it became a shortcut there (a sticky modifier was on), so it isn't text to go on from.
    var onText: ((String) -> Bool)?
    var onBackspace: (() -> Void)?
    /// The text being composed, "" when none.
    var onCompose: ((String) -> Void)?
    /// A key or combination from a connected keyboard; again = it is held down.
    var onKey: ((_ combo: String, _ again: Bool) -> Void)?
    /// The modifiers held on a connected keyboard (for Ctrl+click).
    var onModifiers: ((Set<String>) -> Void)?
    var keys = ScreenKeys(os: nil)

    /// The iPhone's keyboard is wanted (the key panel is open).
    var showsKeyboard = false {
        didSet {
            guard showsKeyboard != oldValue else { return }
            inputView = showsKeyboard ? nil : noKeyboard
            reloadInputViews()
        }
    }
    /// Takes the focus and keeps it.
    var wanted = false { didSet { if wanted != oldValue { focus() } } }

    private let noKeyboard = UIView(frame: .zero)
    private var typed = TypedText()
    /// What was typed before the text being composed didn't arrive.
    private var stale = false
    private var held: [Int: Task<Void, Never>] = [:] // keys pressed on a connected keyboard, repeating
    private var modifiers: [Int: String] = [:]

    init() {
        super.init(frame: .zero, textContainer: nil)
        delegate = self
        inputView = noKeyboard
        autocorrectionType = .no
        autocapitalizationType = .none
        spellCheckingType = .no
        smartQuotesType = .no
        smartDashesType = .no
        smartInsertDeleteType = .no
        inlinePredictionType = .no
        keyboardAppearance = .dark
        isScrollEnabled = false
        isAccessibilityElement = false
        accessibilityElementsHidden = true
        let n = NotificationCenter.default
        // iOS takes the focus away for its own sheets and when Orbit leaves the screen: take it back after.
        n.addObserver(self, selector: #selector(focus), name: UIApplication.didBecomeActiveNotification, object: nil)
        n.addObserver(self, selector: #selector(leave), name: UIApplication.willResignActiveNotification, object: nil)
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not used") }

    override func didMoveToWindow() {
        super.didMoveToWindow()
        if window == nil { leave() } else { focus() }
    }

    @objc private func focus() {
        DispatchQueue.main.async { [weak self] in
            guard let self, self.window != nil else { return }
            if self.wanted, !self.isFirstResponder { self.becomeFirstResponder() }
            if !self.wanted, self.isFirstResponder { _ = self.resignFirstResponder() }
        }
    }

    @objc private func leave() {
        stopRepeating()
        if !modifiers.isEmpty { modifiers = [:]; onModifiers?([]) }
    }

    override func resignFirstResponder() -> Bool {
        leave()
        return super.resignFirstResponder()
    }

    /// The caret on the PC is about to go somewhere else (a click, an arrow, Enter): what is being composed goes where
    /// it was written, and what was typed before can't be corrected any more.
    func caretMoves() {
        if markedTextRange != nil {
            unmarkText()
            textViewDidChange(self)
        }
        forget()
    }

    /// Text didn't arrive: what was typed isn't there to correct. Text being composed stays, and goes when it is done.
    func lost() {
        if markedTextRange == nil { forget() } else { stale = true }
    }

    private func forget() {
        stale = false
        if !text.isEmpty { text = "" }
        typed.reset()
        onCompose?("")
    }

    // MARK: the iPhone's keyboard

    override var hasText: Bool { true } // Delete repeats also with nothing typed here

    override func deleteBackward() {
        if text.isEmpty { onBackspace?() } else { super.deleteBackward() }
    }

    func textViewDidChange(_ v: UITextView) {
        if let r = markedTextRange {
            onCompose?(text(in: r) ?? "")
            return
        }
        onCompose?("")
        let c = typed.change(to: text)
        if !stale { for _ in 0..<c.deletes { onBackspace?() } }
        let isText = c.insert.isEmpty || (onText?(c.insert) ?? true)
        if stale || !isText || c.insert.contains(where: \.isNewline) || text.count > 400 { forget() }
    }

    /// Copy, Paste, Select all and the rest belong to the PC: their keys arrive below instead of acting on this view.
    override func canPerformAction(_ action: Selector, withSender sender: Any?) -> Bool { false }

    // MARK: a connected keyboard

    private func stopRepeating() {
        held.values.forEach { $0.cancel() }
        held = [:]
    }

    override func pressesBegan(_ presses: Set<UIPress>, with event: UIPressesEvent?) {
        var rest = presses
        for p in presses {
            guard let k = p.key else { continue }
            let usage = k.keyCode.rawValue
            if let m = keys.modifier(usage) {
                modifiers[usage] = m
                stopRepeating() // the combination that repeats isn't pressed any more
                onModifiers?(Set(modifiers.values))
                continue
            }
            let f = k.modifierFlags
            let press = ScreenKeys.Press(usage: usage, plain: k.charactersIgnoringModifiers, ctrl: f.contains(.control), alt: f.contains(.alternate),
                                         shift: f.contains(.shift), cmd: f.contains(.command), rightAlt: modifiers[0xE6] != nil,
                                         composing: markedTextRange != nil)
            guard let combo = keys.combo(press) else { continue }
            rest.remove(p)
            onKey?(combo, false)
            stopRepeating() // like a keyboard: only the last key pressed repeats
            guard keys.repeats(combo) else { continue }
            held[usage] = Task { [weak self] in
                try? await Task.sleep(nanoseconds: 450_000_000)
                while !Task.isCancelled, let self {
                    self.onKey?(combo, true)
                    try? await Task.sleep(nanoseconds: 60_000_000)
                }
            }
        }
        if !rest.isEmpty { super.pressesBegan(rest, with: event) }
    }

    private func lifted(_ presses: Set<UIPress>) {
        for p in presses {
            guard let usage = p.key?.keyCode.rawValue else { continue }
            held.removeValue(forKey: usage)?.cancel()
            if modifiers.removeValue(forKey: usage) != nil { stopRepeating(); onModifiers?(Set(modifiers.values)) }
        }
    }

    override func pressesEnded(_ presses: Set<UIPress>, with event: UIPressesEvent?) {
        lifted(presses)
        super.pressesEnded(presses, with: event)
    }

    override func pressesCancelled(_ presses: Set<UIPress>, with event: UIPressesEvent?) {
        lifted(presses)
        super.pressesCancelled(presses, with: event)
    }
}

struct KeyCatcher: UIViewRepresentable {
    let model: ScreenModel
    /// The PC's screen is live and nothing on this iPhone wants the focus (a sheet, a password).
    var active: Bool
    /// The key panel is open.
    var keyboard: Bool

    func makeUIView(context: Context) -> KeyCatcherView {
        let v = KeyCatcherView()
        v.keys = model.keys
        v.onText = { [weak model] in model?.typeText($0) ?? true }
        v.onBackspace = { [weak model] in model?.backspace() }
        v.onCompose = { [weak model] in model?.compose($0) }
        v.onKey = { [weak model] in model?.hardwareKey($0, again: $1) }
        v.onModifiers = { [weak model] in model?.heldModifiers = $0 }
        model.catcher = v
        return v
    }

    func updateUIView(_ v: KeyCatcherView, context: Context) {
        v.showsKeyboard = keyboard
        v.wanted = active
    }
}
