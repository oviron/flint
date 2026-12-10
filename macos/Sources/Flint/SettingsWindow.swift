import AppKit
import ServiceManagement

/// A label that updates its wrap width to its laid-out bounds so multiline
/// titles and notes expand cleanly in resizable Auto Layout containers.
private final class WrappingLabel: NSTextField {
    init(text: String) {
        super.init(frame: .zero)
        stringValue = text
        isEditable = false
        isSelectable = false
        isBezeled = false
        drawsBackground = false
        usesSingleLineMode = false
        lineBreakMode = .byWordWrapping
        maximumNumberOfLines = 0
        (cell as? NSTextFieldCell)?.wraps = true
        (cell as? NSTextFieldCell)?.isScrollable = false
        setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
        setContentCompressionResistancePriority(.required, for: .vertical)
    }

    @available(*, unavailable)
    required init?(coder: NSCoder) { fatalError() }

    override func layout() {
        super.layout()
        let width = bounds.width
        if width > 0, abs(preferredMaxLayoutWidth - width) > 0.5 {
            preferredMaxLayoutWidth = width
            invalidateIntrinsicContentSize()
            superview?.needsLayout = true
        }
    }
}

private final class FlippedView: NSView {
    override var isFlipped: Bool { true }
}

private final class SettingsTabController: NSTabViewController {
    var onBeforeSwitch: (() -> Bool)?

    override func tabView(_ tabView: NSTabView, shouldSelect tabViewItem: NSTabViewItem?) -> Bool {
        onBeforeSwitch?() ?? true
    }

    override func tabView(_ tabView: NSTabView, didSelect tabViewItem: NSTabViewItem?) {
        super.tabView(tabView, didSelect: tabViewItem)
        view.window?.title = L("Settings")
        // Two passes let WrappingLabel resolve bounds.width -> preferredMaxLayoutWidth
        // and expand its scroll document height before first paint.
        if let content = tabViewItem?.view {
            content.layoutSubtreeIfNeeded()
            (content as? NSScrollView)?.documentView?.layoutSubtreeIfNeeded()
            content.layoutSubtreeIfNeeded()
        }
    }
}

/// The settings window: three toolbar tabs (General, Network, System), each
/// scrollable inside a resizable window, with rows of a name and a control.
final class SettingsWindowController: NSWindowController, NSWindowDelegate {
    private let protect = NSSwitch()
    private let login = NSSwitch()
    private let autoConnect = NSSwitch()
    private let port = NSTextField()
    private let lan = NSSwitch()
    private let auth = NSTextField()
    private let dns = NSTextField()
    private let hotKey = HotKeyRecorder()
    private let removeHelper = NSButton(title: L("Remove"), target: nil, action: nil)
    private var removing = false
    private var closing = false
    private var sentPort: Int?
    private var sentAuth: String?
    private var sentDNS: String?
    private let updateTitle = WrappingLabel(text: "")
    private let updateNote = WrappingLabel(text: "")
    private let updateButton = NSButton(title: L("Check Now"), target: nil, action: nil)
    private let autoUpdate = NSSwitch()
    private let crashesSwitch = NSSwitch()
    private let statsSwitch = NSSwitch()
    private let reportsNote = WrappingLabel(text: "")
    private let reportButton = NSButton(title: L("Report a Problem…"), target: nil, action: nil)
    private let clearButton = NSButton(title: L("Delete Unsent"), target: nil, action: nil)
    private let privacyButton = NSButton(title: L("What Is Sent…"), target: nil, action: nil)
    private var telemetryOn: NSView!
    private var telemetryOff: NSView!
    private let pirateIcon = NSSwitch()
    private let saveBackupButton = NSButton(title: L("Save a Backup…"), target: nil, action: nil)
    private let restoreBackupButton = NSButton(title: L("Restore from a Backup…"), target: nil, action: nil)
    private let licenseButton = NSButton(title: L("Source & License…"), target: nil, action: nil)

    init() {
        let window = NSWindow(
            contentRect: NSRect(x: 0, y: 0, width: 580, height: 520),
            styleMask: [.titled, .closable, .resizable], backing: .buffered, defer: false
        )
        window.title = L("Settings")
        window.toolbarStyle = .preference
        window.isReleasedWhenClosed = false
        super.init(window: window)
        window.delegate = self

        for (toggle, action) in [(protect, #selector(protectChanged)), (login, #selector(loginChanged)), (autoConnect, #selector(autoConnectChanged))] {
            toggle.target = self
            toggle.action = action
        }

        port.alignment = .right
        port.target = self
        port.action = #selector(portChanged)
        (port.cell as? NSTextFieldCell)?.sendsActionOnEndEditing = true
        port.widthAnchor.constraint(equalToConstant: 76).isActive = true
        lan.target = self
        lan.action = #selector(lanChanged)
        auth.placeholderString = L("user:password")
        auth.target = self
        auth.action = #selector(authChanged)
        (auth.cell as? NSTextFieldCell)?.sendsActionOnEndEditing = true
        auth.widthAnchor.constraint(equalToConstant: 170).isActive = true
        dns.target = self
        dns.action = #selector(dnsChanged)
        (dns.cell as? NSTextFieldCell)?.sendsActionOnEndEditing = true
        dns.widthAnchor.constraint(equalToConstant: 215).isActive = true
        removeHelper.target = self
        removeHelper.action = #selector(removeHelperClicked)
        updateButton.target = self
        updateButton.action = #selector(updateClicked)
        autoUpdate.target = self
        autoUpdate.action = #selector(autoUpdateChanged)
        for (control, action) in [(crashesSwitch, #selector(crashesChanged)), (statsSwitch, #selector(statsChanged))] {
            control.target = self
            control.action = action
        }
        for (button, action) in [(reportButton, #selector(reportClicked)), (clearButton, #selector(clearClicked)), (privacyButton, #selector(privacyClicked))] {
            button.target = self
            button.action = action
        }
        pirateIcon.target = self
        pirateIcon.action = #selector(pirateIconChanged)
        saveBackupButton.target = self
        saveBackupButton.action = #selector(saveBackupClicked)
        restoreBackupButton.target = self
        restoreBackupButton.action = #selector(restoreBackupClicked)
        licenseButton.target = self
        licenseButton.action = #selector(openLicense)

        let general = tabPage([
            group([
                row(L("Launch at Login"), nil, login),
                row(L("Connect when Flint starts"), nil, autoConnect),
                row(L("Captain Flint icon"), L("Use the pirate icon for the app."), pirateIcon),
            ]),
            group([
                row(L("Shortcut to connect"), L("Works from any app."), hotKey),
            ]),
        ])
        let network = tabPage([
            group([
                row(L("Let nothing go past Flint"),
                    L("In TUN mode nothing leaves this Mac past the tunnel, IPv6 included. If the connection breaks, the internet stays off until it is back or you turn it off; in System Proxy mode that holds for the apps that follow the system proxy. The local network always works."),
                    protect),
            ]),
            group([
                row(L("Local port"), L("HTTP and SOCKS on 127.0.0.1"), port),
                row(L("Let the local network use it"), L("Other devices at home can point at this Mac's address and the port."), lan),
                row(L("Login for other devices"), L("Empty asks for none. This Mac is never asked."), auth),
            ]),
            group([
                row(L("DNS in TUN mode"), L("Resolves names for what goes through the tunnel."), dns),
            ]),
        ])
        let backupButtons = NSStackView(views: [saveBackupButton, restoreBackupButton])
        backupButtons.orientation = .horizontal
        backupButtons.spacing = 8
        let reportButtons = NSStackView(views: [reportButton, clearButton, privacyButton])
        reportButtons.orientation = .horizontal
        reportButtons.spacing = 8
        telemetryOn = group([
            row(L("Send crash reports"),
                L("When Flint, its core or its helper fails. Otherwise a crash stays on this computer and Flint offers to send it."),
                crashesSwitch),
            row(L("Send usage statistics"),
                L("Short events such as a start or a connection, with fixed labels: no names, addresses or IDs."),
                statsSwitch),
            stackedRow(WrappingLabel(text: L("Reports and statistics")), reportsNote, reportButtons),
        ])
        telemetryOff = group([
            stackedRow(WrappingLabel(text: L("Reports and statistics")),
                       WrappingLabel(text: L("This build sends nothing: only Flint's own builds send reports.")), nil),
        ])
        let system = tabPage([
            group([
                row(updateTitle, updateNote, updateButton),
                row(L("Check for updates automatically"), L("Once a day, on GitHub."), autoUpdate),
            ]),
            telemetryOn,
            telemetryOff,
            group([
                stackedRow(L("Backup"),
                    L("The backup holds the keys of your servers and the addresses of your subscriptions. Keep it where others cannot read it."),
                    backupButtons),
            ]),
            group([
                row(L("System helper"),
                    L("Runs TUN with administrator rights and stays on the computer when Flint is gone. Remove it from a computer you leave: turning TUN on installs it again."),
                    removeHelper),
            ]),
            group([
                row(L("License"),
                    L("GNU GPL-3.0, without warranty. Powered by mihomo (GPL-3.0) and WireGuard WFP (MIT)."),
                    licenseButton),
            ]),
        ])

        let tabs = SettingsTabController()
        tabs.tabStyle = .toolbar
        tabs.transitionOptions = []
        tabs.onBeforeSwitch = { [weak self] in
            guard let self else { return true }
            self.hotKey.stop()
            return self.window?.makeFirstResponder(nil) ?? true
        }
        tabs.addTabViewItem(tabItem(general, title: L("General"), symbol: "gearshape"))
        tabs.addTabViewItem(tabItem(network, title: L("Network"), symbol: "network"))
        tabs.addTabViewItem(tabItem(system, title: L("System"), symbol: "wrench.and.screwdriver"))

        window.contentViewController = tabs
        window.contentMinSize = NSSize(width: 480, height: 340)
        window.setContentSize(NSSize(width: 580, height: 520))
        window.center()
        window.setFrameAutosaveName("FlintSettingsWindow")
        clampFrameToScreen(window)
        window.title = L("Settings")
        // Nothing is being typed until the person clicks the field.
        window.initialFirstResponder = nil
        DispatchQueue.main.async { [weak window] in window?.makeFirstResponder(nil) }

        NotificationCenter.default.addObserver(self, selector: #selector(update), name: .modelChanged, object: nil)
        update()
    }

    @available(*, unavailable)
    required init?(coder: NSCoder) { fatalError() }

    private func tabItem(_ controller: NSViewController, title: String, symbol: String) -> NSTabViewItem {
        let item = NSTabViewItem(viewController: controller)
        item.label = title
        item.image = NSImage(systemSymbolName: symbol, accessibilityDescription: title)
        return item
    }

    private func tabPage(_ groups: [NSView]) -> NSViewController {
        let column = NSStackView(views: groups)
        column.orientation = .vertical
        column.alignment = .leading
        column.spacing = 14
        column.edgeInsets = NSEdgeInsets(top: 16, left: 20, bottom: 20, right: 20)
        column.translatesAutoresizingMaskIntoConstraints = false

        let doc = FlippedView()
        doc.translatesAutoresizingMaskIntoConstraints = false
        doc.addSubview(column)
        NSLayoutConstraint.activate([
            column.topAnchor.constraint(equalTo: doc.topAnchor),
            column.leadingAnchor.constraint(equalTo: doc.leadingAnchor),
            column.trailingAnchor.constraint(equalTo: doc.trailingAnchor),
            column.bottomAnchor.constraint(equalTo: doc.bottomAnchor),
        ])
        for box in column.arrangedSubviews {
            box.widthAnchor.constraint(equalTo: column.widthAnchor, constant: -40).isActive = true
        }

        let scroll = NSScrollView()
        scroll.drawsBackground = false
        scroll.borderType = .noBorder
        scroll.hasVerticalScroller = true
        scroll.hasHorizontalScroller = false
        scroll.autohidesScrollers = true
        scroll.documentView = doc

        NSLayoutConstraint.activate([
            doc.leadingAnchor.constraint(equalTo: scroll.contentView.leadingAnchor),
            doc.widthAnchor.constraint(equalTo: scroll.contentView.widthAnchor),
        ])

        let controller = NSViewController()
        controller.view = scroll
        return controller
    }

    private func clampFrameToScreen(_ window: NSWindow) {
        guard let vis = (window.screen ?? NSScreen.main)?.visibleFrame else { return }
        var frame = window.frame
        frame.size.width = min(max(frame.width, window.minSize.width), vis.width)
        frame.size.height = min(max(frame.height, window.minSize.height), vis.height)
        if frame.maxX > vis.maxX { frame.origin.x = vis.maxX - frame.width }
        if frame.minX < vis.minX { frame.origin.x = vis.minX }
        if frame.minY < vis.minY { frame.origin.y = vis.minY }
        if frame.maxY > vis.maxY { frame.origin.y = vis.maxY - frame.height }
        window.setFrame(frame, display: false)
    }

    func windowShouldClose(_ sender: NSWindow) -> Bool {
        closing = true
        hotKey.stop()
        sender.makeFirstResponder(nil)
        return true
    }

    func windowWillClose(_ notification: Notification) {
        (NSApp.delegate as? NSWindowDelegate)?.windowWillClose?(notification)
    }

    /// One row: what it is, a note under it when it needs one, and its control.
    private func row(_ title: String, _ note: String?, _ control: NSView) -> NSView {
        row(WrappingLabel(text: title), note.map { WrappingLabel(text: $0) }, control)
    }

    /// A row whose words change: the labels are kept by the caller.
    private func row(_ name: NSTextField, _ about: NSTextField?, _ control: NSView) -> NSView {
        let words = NSStackView(views: [name])
        words.orientation = .vertical
        words.alignment = .leading
        words.spacing = 3
        name.widthAnchor.constraint(equalTo: words.widthAnchor).isActive = true
        if let about {
            about.font = .systemFont(ofSize: 11)
            about.textColor = .secondaryLabelColor
            words.addArrangedSubview(about)
            about.widthAnchor.constraint(equalTo: words.widthAnchor).isActive = true
        }
        words.setContentHuggingPriority(.defaultLow, for: .horizontal)
        words.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
        control.setContentHuggingPriority(.required, for: .horizontal)
        control.setContentCompressionResistancePriority(.required, for: .horizontal)

        words.translatesAutoresizingMaskIntoConstraints = false
        control.translatesAutoresizingMaskIntoConstraints = false
        let padded = NSView()
        padded.addSubview(words)
        padded.addSubview(control)
        let hug = padded.heightAnchor.constraint(equalToConstant: 44)
        hug.priority = .defaultLow
        NSLayoutConstraint.activate([
            words.leadingAnchor.constraint(equalTo: padded.leadingAnchor, constant: 14),
            words.trailingAnchor.constraint(equalTo: control.leadingAnchor, constant: -16),
            words.topAnchor.constraint(greaterThanOrEqualTo: padded.topAnchor, constant: 11),
            words.bottomAnchor.constraint(lessThanOrEqualTo: padded.bottomAnchor, constant: -11),
            words.centerYAnchor.constraint(equalTo: padded.centerYAnchor),

            control.trailingAnchor.constraint(equalTo: padded.trailingAnchor, constant: -14),
            control.topAnchor.constraint(greaterThanOrEqualTo: padded.topAnchor, constant: 11),
            control.bottomAnchor.constraint(lessThanOrEqualTo: padded.bottomAnchor, constant: -11),
            control.centerYAnchor.constraint(equalTo: padded.centerYAnchor),

            padded.heightAnchor.constraint(greaterThanOrEqualToConstant: 44),
            hug,
        ])
        return padded
    }

    /// A row whose action buttons sit cleanly below its full-width description.
    private func stackedRow(_ title: String, _ note: String, _ footer: NSView) -> NSView {
        stackedRow(WrappingLabel(text: title), WrappingLabel(text: note), footer)
    }

    /// The same with labels the caller keeps; with no footer it is words alone.
    private func stackedRow(_ heading: NSTextField, _ body: NSTextField, _ footer: NSView?) -> NSView {
        body.font = .systemFont(ofSize: 11)
        body.textColor = .secondaryLabelColor
        let column = NSStackView(views: [heading, body] + (footer.map { [$0] } ?? []))
        column.orientation = .vertical
        column.alignment = .leading
        column.spacing = 8
        column.setCustomSpacing(3, after: heading)
        heading.widthAnchor.constraint(equalTo: column.widthAnchor).isActive = true
        body.widthAnchor.constraint(equalTo: column.widthAnchor).isActive = true
        column.translatesAutoresizingMaskIntoConstraints = false
        let padded = NSView()
        padded.addSubview(column)
        NSLayoutConstraint.activate([
            column.topAnchor.constraint(equalTo: padded.topAnchor, constant: 11),
            column.bottomAnchor.constraint(equalTo: padded.bottomAnchor, constant: -11),
            column.leadingAnchor.constraint(equalTo: padded.leadingAnchor, constant: 14),
            column.trailingAnchor.constraint(equalTo: padded.trailingAnchor, constant: -14),
        ])
        return padded
    }

    /// Rows that belong together, on one rounded panel with lines between them.
    private func group(_ rows: [NSView]) -> NSView {
        let box = NSBox()
        box.boxType = .custom
        box.titlePosition = .noTitle
        box.borderWidth = 0
        box.cornerRadius = 10
        box.fillColor = .quaternarySystemFill
        box.contentViewMargins = .zero
        let column = NSStackView()
        column.orientation = .vertical
        column.alignment = .centerX
        column.spacing = 0
        for (index, row) in rows.enumerated() {
            if index > 0 {
                let line = NSBox()
                line.boxType = .separator
                column.addArrangedSubview(line)
                // The line stops short of the edges, as the words do.
                line.widthAnchor.constraint(equalTo: column.widthAnchor, constant: -28).isActive = true
            }
            column.addArrangedSubview(row)
            row.widthAnchor.constraint(equalTo: column.widthAnchor).isActive = true
        }
        column.translatesAutoresizingMaskIntoConstraints = false
        box.contentView?.addSubview(column)
        NSLayoutConstraint.activate([
            column.topAnchor.constraint(equalTo: box.topAnchor),
            column.leadingAnchor.constraint(equalTo: box.leadingAnchor),
            column.trailingAnchor.constraint(equalTo: box.trailingAnchor),
            column.bottomAnchor.constraint(equalTo: box.bottomAnchor),
        ])
        return box
    }

    @objc private func update() {
        protect.state = Model.shared.view.protect ? .on : .off
        protect.isEnabled = !Model.shared.busy
        login.state = SMAppService.mainApp.status == .enabled ? .on : .off
        autoConnect.state = Model.shared.view.autoConnect ? .on : .off
        pirateIcon.state = UserDefaults.standard.bool(forKey: "pirateIcon") ? .on : .off
        // Not while the field is being typed in.
        if port.currentEditor() == nil {
            port.stringValue = String(Model.shared.view.port)
            sentPort = nil
        }
        port.isEnabled = !Model.shared.busy
        lan.state = Model.shared.view.lan ? .on : .off
        lan.isEnabled = !Model.shared.busy
        if auth.currentEditor() == nil {
            auth.stringValue = Model.shared.view.auth
            sentAuth = nil
        }
        auth.isEnabled = Model.shared.view.lan && !Model.shared.busy
        if dns.currentEditor() == nil {
            dns.stringValue = Model.shared.view.dns
            sentDNS = nil
        }
        dns.isEnabled = !Model.shared.busy
        saveBackupButton.isEnabled = !Model.shared.busy
        restoreBackupButton.isEnabled = !Model.shared.busy
        updateUpdate()
        updateTelemetry()
        removeHelper.isEnabled = Model.shared.status.installed && !Model.shared.status.running && !Model.shared.status.blocked && !Model.shared.busy && !removing
        // A value the engine refused is said once, by the window.
        if let problem = Model.shared.problem, let window, window.attachedSheet == nil, window.isKeyWindow {
            Model.shared.dismissProblem()
            let alert = NSAlert()
            alert.messageText = L("The setting was not changed")
            alert.informativeText = problem
            alert.beginSheetModal(for: window)
        }
    }

    /// The version, what the last check found, and the one button that does
    /// the next thing: check, update, or open the release page.
    private func updateUpdate() {
        let u = Model.shared.update
        updateTitle.stringValue = "Flint " + (u.current.isEmpty ? "" : u.current)
        let note: String
        if !u.enabled {
            note = L("Updates come to copies installed from the GitHub releases.")
        } else if u.installing {
            note = L("Downloading the update…")
        } else if u.checking {
            note = L("Checking…")
        } else if let error = u.error, !error.isEmpty {
            note = error
        } else if let latest = u.latest {
            note = String(format: L("Version %@ is out. Updating restarts Flint."), latest)
        } else if u.checked != nil {
            note = L("This is the latest version.")
        } else {
            note = L("Not checked yet.")
        }
        updateNote.stringValue = note
        if let latest = u.latest, u.enabled {
            updateButton.title = u.canInstall ? String(format: L("Update to %@"), latest) : L("Download…")
        } else {
            updateButton.title = L("Check Now")
        }
        updateButton.isEnabled = u.enabled && !u.checking && !u.installing
        autoUpdate.state = u.auto ? .on : .off
        autoUpdate.isEnabled = u.enabled
    }

    private func updateTelemetry() {
        let t = Model.shared.telemetry
        telemetryOn.isHidden = !t.enabled
        telemetryOff.isHidden = t.enabled
        crashesSwitch.state = t.crashes ? .on : .off
        statsSwitch.state = t.stats ? .on : .off
        reportsNote.stringValue = t.queued > 0
            ? String(format: L("Waiting to be sent: %d"), t.queued)
            : L("Nothing is waiting to be sent.")
        clearButton.isEnabled = t.queued > 0
    }

    @objc private func crashesChanged() {
        Model.shared.setConsent(crashes: crashesSwitch.state == .on)
    }

    @objc private func statsChanged() {
        Model.shared.setConsent(stats: statsSwitch.state == .on)
    }

    @objc private func reportClicked() {
        if let window { ReportSheet.present(on: window) }
    }

    @objc private func clearClicked() { Model.shared.clearTelemetry() }

    @objc private func privacyClicked() { openPrivacy() }

    @objc private func updateClicked() {
        let u = Model.shared.update
        guard u.latest != nil else {
            Model.shared.checkUpdate { _ in }
            return
        }
        if !u.canInstall {
            if let page = u.page, let url = URL(string: page) { NSWorkspace.shared.open(url) }
            return
        }
        Model.shared.installUpdate { _ in }
    }

    @objc private func autoUpdateChanged() { Model.shared.setAutoUpdate(autoUpdate.state == .on) }

    @objc private func pirateIconChanged() {
        UserDefaults.standard.set(pirateIcon.state == .on, forKey: "pirateIcon")
        (NSApp.delegate as? AppDelegate)?.applyAppIcon()
    }

    @objc private func saveBackupClicked() {
        (NSApp.delegate as? AppDelegate)?.saveBackup(saveBackupButton)
    }

    @objc private func restoreBackupClicked() {
        (NSApp.delegate as? AppDelegate)?.restoreBackup(restoreBackupButton)
    }

    @objc private func openLicense() {
        if let url = URL(string: "https://github.com/oviron/flint/blob/main/LICENSE") {
            NSWorkspace.shared.open(url)
        }
    }

    @objc private func lanChanged() { Model.shared.setLAN(lan.state == .on) }

    @objc private func authChanged() {
        let value = auth.stringValue.trimmingCharacters(in: .whitespaces)
        guard value != sentAuth, value != Model.shared.view.auth else { return }
        sentAuth = value
        Model.shared.setAuth(value)
    }

    @objc private func dnsChanged() {
        let value = dns.stringValue.trimmingCharacters(in: .whitespaces)
        guard value != sentDNS, value != Model.shared.view.dns else { return }
        sentDNS = value
        Model.shared.setDNS(value)
    }

    @objc private func protectChanged() {
        Model.shared.setProtect(protect.state == .on)
    }

    @objc private func autoConnectChanged() {
        Model.shared.setAutoConnect(autoConnect.state == .on)
    }

    @objc private func portChanged() {
        let text = port.stringValue.trimmingCharacters(in: .whitespaces)
        guard let value = Int(text), (1024...65535).contains(value) else {
            port.stringValue = String(Model.shared.view.port)
            sentPort = nil
            if !closing, let window, window.attachedSheet == nil {
                let alert = NSAlert()
                alert.messageText = L("The setting was not changed")
                alert.informativeText = L("The local port is a whole number from 1024 to 65535.")
                alert.beginSheetModal(for: window)
            }
            return
        }
        guard value != sentPort, value != Model.shared.view.port else { return }
        sentPort = value
        Model.shared.setPort(value)
    }

    @objc private func removeHelperClicked() {
        removing = true
        update()
        Model.shared.removeHelper { [weak self] error in
            DispatchQueue.main.async {
                self?.removing = false
                self?.update()
                if let error, let window = self?.window {
                    let alert = NSAlert()
                    alert.messageText = L("The helper was not removed")
                    alert.informativeText = error
                    alert.beginSheetModal(for: window)
                }
            }
        }
    }

    /// The system keeps the list of what starts at login; this adds or removes the app.
    @objc private func loginChanged() {
        let service = SMAppService.mainApp
        do {
            if login.state == .on { try service.register() } else { try service.unregister() }
        } catch {
            if let window { NSAlert(error: error).beginSheetModal(for: window) }
        }
        update()
    }
}
