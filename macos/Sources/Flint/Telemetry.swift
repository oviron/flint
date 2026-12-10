import AppKit

/// Opens the public description of what is sent.
func openPrivacy() {
    let address = Model.shared.telemetry.privacy
    if let url = URL(string: address.isEmpty ? "https://github.com/oviron/flint/blob/main/PRIVACY.md" : address) {
        NSWorkspace.shared.open(url)
    }
}

/// The one-time question about crash reports and statistics.
enum TelemetryConsent {
    private static var sheet: NSAlert?
    private static var monitor: Any?
    /// The question was closed without an answer, or failed: it is not put
    /// again on this appearance of the window, only on the next.
    private static var leftAlone = false

    /// Asks when this build can send and the person was never asked. Closing
    /// the sheet is no answer: it is asked again when the window next
    /// appears (`appearing`), not on every change of the state.
    static func askIfNeeded(on window: NSWindow, appearing: Bool = false) {
        let t = Model.shared.telemetry
        if appearing { leftAlone = false }
        // Answered meanwhile, in Settings or elsewhere: the sheet is stale.
        if let open = sheet {
            if t.asked || !t.enabled { window.endSheet(open.window, returnCode: .abort) }
            return
        }
        guard t.enabled, !t.asked, !leftAlone, window.isVisible, !window.isMiniaturized, window.attachedSheet == nil else { return }
        let alert = NSAlert()
        alert.messageText = L("Help Improve Flint?")
        alert.informativeText = L("Flint can send its developers crash reports and usage statistics. Neither holds your servers, the sites you open or anything that identifies you or this computer. You can change this in Settings at any time.")
        alert.addButton(withTitle: L("Send Reports and Statistics"))
        alert.addButton(withTitle: L("Send Crash Reports"))
        alert.addButton(withTitle: L("Don't Send"))
        let link = NSButton(title: L("What Is Sent…"), target: LinkTarget.shared, action: #selector(LinkTarget.open))
        link.bezelStyle = .inline
        link.isBordered = false
        link.contentTintColor = .linkColor
        link.sizeToFit()
        alert.accessoryView = link
        sheet = alert
        // Escape closes the sheet without an answer.
        monitor = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { event in
            guard event.keyCode == 53, let open = sheet else { return event }
            window.endSheet(open.window, returnCode: .abort)
            return nil
        }
        alert.beginSheetModal(for: window) { response in
            sheet = nil
            if let monitor { NSEvent.removeMonitor(monitor) }
            monitor = nil
            leftAlone = true
            let choice: (Bool, Bool)
            switch response {
            case .alertFirstButtonReturn: choice = (true, true)
            case .alertSecondButtonReturn: choice = (true, false)
            case .alertThirdButtonReturn: choice = (false, false)
            default: return
            }
            Model.shared.setConsent(crashes: choice.0, stats: choice.1) { error in
                guard let error, window.isVisible, window.attachedSheet == nil else { return }
                let failed = NSAlert()
                failed.messageText = L("The setting was not changed")
                failed.informativeText = error
                failed.beginSheetModal(for: window)
            }
        }
    }
}

private final class LinkTarget: NSObject {
    static let shared = LinkTarget()
    @objc func open() { openPrivacy() }
}

/// The strip under the header that offers the crashes kept on this computer.
final class CrashBanner: NSView {
    private let title = NSTextField(labelWithString: L("Flint quit unexpectedly"))
    private let text = NSTextField(wrappingLabelWithString: L("Send a report to the developers? It holds the error and where in Flint it happened, without your servers or sites."))
    private let count = NSTextField(labelWithString: "")
    private let summary = NSTextField(labelWithString: "")
    private let send = NSButton(title: L("Send"), target: nil, action: nil)
    private let discard = NSButton(title: L("Don't Send"), target: nil, action: nil)
    /// A send or a discard is on its way: neither button can be clicked.
    private var busy = false

    init() {
        super.init(frame: .zero)
        let icon = NSImageView(image: NSImage(systemSymbolName: "exclamationmark.triangle.fill", accessibilityDescription: nil) ?? NSImage())
        icon.contentTintColor = .systemOrange
        icon.setContentHuggingPriority(.required, for: .horizontal)
        title.font = .boldSystemFont(ofSize: 13)
        text.font = .systemFont(ofSize: 12)
        text.textColor = .secondaryLabelColor
        for label in [count, summary] {
            label.font = .systemFont(ofSize: 11)
            label.textColor = .tertiaryLabelColor
            label.lineBreakMode = .byTruncatingTail
        }
        send.target = self
        send.action = #selector(sendClicked)
        send.keyEquivalent = ""
        discard.target = self
        discard.action = #selector(discardClicked)
        let words = NSStackView(views: [title, text, count, summary])
        words.orientation = .vertical
        words.alignment = .leading
        words.spacing = 2
        words.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
        text.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
        summary.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
        let buttons = NSStackView(views: [discard, send])
        buttons.orientation = .horizontal
        buttons.spacing = 8
        buttons.setContentHuggingPriority(.required, for: .horizontal)
        let row = NSStackView(views: [icon, words, buttons])
        row.orientation = .horizontal
        row.alignment = .centerY
        row.spacing = 12
        row.translatesAutoresizingMaskIntoConstraints = false
        addSubview(row)
        let line = NSBox()
        line.boxType = .separator
        line.translatesAutoresizingMaskIntoConstraints = false
        addSubview(line)
        NSLayoutConstraint.activate([
            row.topAnchor.constraint(equalTo: topAnchor, constant: 10),
            row.bottomAnchor.constraint(equalTo: bottomAnchor, constant: -10),
            row.leadingAnchor.constraint(equalTo: leadingAnchor, constant: 16),
            row.trailingAnchor.constraint(equalTo: trailingAnchor, constant: -16),
            line.leadingAnchor.constraint(equalTo: leadingAnchor),
            line.trailingAnchor.constraint(equalTo: trailingAnchor),
            line.bottomAnchor.constraint(equalTo: bottomAnchor),
        ])
        wantsLayer = true
        NotificationCenter.default.addObserver(self, selector: #selector(update), name: .modelChanged, object: nil)
        update()
    }

    @available(*, unavailable)
    required init?(coder: NSCoder) { fatalError() }

    override func updateLayer() {
        layer?.backgroundColor = NSColor.systemOrange.withAlphaComponent(0.1).cgColor
    }

    override func layout() {
        super.layout()
        // The text wraps at the width the words are given.
        let width = text.superview?.bounds.width ?? 0
        if width > 0, abs(text.preferredMaxLayoutWidth - width) > 0.5 {
            text.preferredMaxLayoutWidth = width
            invalidateIntrinsicContentSize()
        }
    }

    @objc private func update() {
        let t = Model.shared.telemetry
        let crashes = t.pending ?? []
        isHidden = !t.enabled || crashes.isEmpty
        count.stringValue = String(format: L("Crashes kept on this computer: %d"), crashes.count)
        count.isHidden = crashes.count < 2
        summary.stringValue = crashes.first?.summary ?? ""
        summary.isHidden = summary.stringValue.isEmpty
        send.isEnabled = !busy
        discard.isEnabled = !busy
    }

    /// The state comes before the reply, so a done request has already taken
    /// the banner away; one that failed keeps it, with the buttons back.
    private func run(_ action: (@escaping (String?) -> Void) -> Void) {
        guard !busy else { return }
        busy = true
        update()
        action { [weak self] _ in
            self?.busy = false
            self?.update()
        }
    }

    @objc private func sendClicked() { run { Model.shared.sendCrashes(then: $0) } }
    @objc private func discardClicked() { run { Model.shared.discardCrashes(then: $0) } }
}

/// The sheet for a message to the developers.
final class ReportSheet: NSObject, NSTextViewDelegate {
    private static var current: ReportSheet?

    private let panel = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 440, height: 340), styleMask: [.titled], backing: .buffered, defer: false)
    private let field = NSTextView()
    private let attach = NSButton(checkboxWithTitle: L("Attach the log"), target: nil, action: nil)
    private let problem = NSTextField(wrappingLabelWithString: "")
    private let send = NSButton(title: L("Send"), target: nil, action: nil)
    private let cancel = NSButton(title: L("Cancel"), target: nil, action: nil)
    private weak var parent: NSWindow?
    /// The message is on its way: nothing can be changed or sent again.
    private var sending = false

    static func present(on window: NSWindow) {
        guard current == nil, window.attachedSheet == nil else { return }
        let sheet = ReportSheet()
        current = sheet
        sheet.parent = window
        window.beginSheet(sheet.panel)
    }

    private override init() {
        super.init()
        let title = NSTextField(labelWithString: L("Report a Problem"))
        title.font = .boldSystemFont(ofSize: 15)
        let about = NSTextField(wrappingLabelWithString: L("Describe what went wrong. Flint's developers get the text as written."))
        about.font = .systemFont(ofSize: 12)
        about.textColor = .secondaryLabelColor
        let note = NSTextField(wrappingLabelWithString: L("The log can name your servers and groups. Addresses, links and keys are removed from it."))
        note.font = .systemFont(ofSize: 11)
        note.textColor = .secondaryLabelColor
        problem.font = .systemFont(ofSize: 11)
        problem.textColor = .systemRed
        problem.isHidden = true

        field.isRichText = false
        field.font = .systemFont(ofSize: 13)
        field.isAutomaticQuoteSubstitutionEnabled = false
        field.isAutomaticDashSubstitutionEnabled = false
        field.allowsUndo = true
        field.textContainerInset = NSSize(width: 4, height: 6)
        field.isVerticallyResizable = true
        field.autoresizingMask = [.width]
        field.delegate = self
        let scroll = NSScrollView()
        scroll.documentView = field
        scroll.hasVerticalScroller = true
        scroll.borderType = .bezelBorder
        scroll.translatesAutoresizingMaskIntoConstraints = false
        scroll.heightAnchor.constraint(equalToConstant: 130).isActive = true

        send.keyEquivalent = "\r"
        send.isEnabled = false
        send.target = self
        send.action = #selector(sendClicked)
        cancel.keyEquivalent = "\u{1b}"
        cancel.target = self
        cancel.action = #selector(cancelClicked)
        let spacer = NSView()
        let buttons = NSStackView(views: [spacer, cancel, send])
        buttons.orientation = .horizontal
        buttons.spacing = 8

        let column = NSStackView(views: [title, about, scroll, attach, note, problem, buttons])
        column.orientation = .vertical
        column.alignment = .leading
        column.spacing = 10
        column.setCustomSpacing(4, after: attach)
        column.edgeInsets = NSEdgeInsets(top: 20, left: 20, bottom: 20, right: 20)
        for view in [about, scroll, note, problem, buttons] {
            view.widthAnchor.constraint(equalTo: column.widthAnchor, constant: -40).isActive = true
        }
        about.preferredMaxLayoutWidth = 400
        note.preferredMaxLayoutWidth = 400
        problem.preferredMaxLayoutWidth = 400
        panel.contentView = column
        panel.setContentSize(column.fittingSize)
        panel.initialFirstResponder = field
    }

    func textDidChange(_ notification: Notification) {
        guard !sending else { return }
        send.isEnabled = !field.string.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    @objc private func sendClicked() {
        let text = field.string.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty else { return }
        guard !sending else { return }
        problem.isHidden = true
        sending = true
        send.isEnabled = false
        cancel.isEnabled = false
        field.isEditable = false
        attach.isEnabled = false
        Model.shared.report(text, log: attach.state == .on) { [weak self] error in
            guard let self else { return }
            self.sending = false
            self.cancel.isEnabled = true
            self.field.isEditable = true
            self.attach.isEnabled = true
            if let error {
                // The text stays, to be sent again.
                self.send.isEnabled = true
                self.problem.stringValue = L("Could not send the report") + ": " + error
                self.problem.isHidden = false
                return
            }
            let parent = self.parent
            self.finish()
            if let parent {
                let alert = NSAlert()
                alert.messageText = L("The report was sent. Thank you!")
                alert.beginSheetModal(for: parent)
            }
        }
    }

    @objc private func cancelClicked() { finish() }

    private func finish() {
        parent?.endSheet(panel)
        panel.orderOut(nil)
        ReportSheet.current = nil
    }
}
