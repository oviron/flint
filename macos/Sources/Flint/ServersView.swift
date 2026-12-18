import AppKit
import UniformTypeIdentifiers

/// The servers: one table, filled by importing, pasting or dropping links.
final class ServersViewController: NSViewController, NSTableViewDataSource, NSTableViewDelegate, NSMenuItemValidation, NSMenuDelegate, NSGestureRecognizerDelegate {
    /// A row is a server or the heading of a group of them.
    private enum Row {
        case group(String, collapsible: Bool, collapsed: Bool, hiddenCount: Int)
        case server(Server)
    }

    private let table = ListTableView()
    private let empty = EmptyStateView(symbol: "server.rack")
    private var rows: [Row] = []
    /// One tab for all servers and one per group, shown once there are two groups.
    private let tabs = NSSegmentedControl()
    private let tabBar = NSView()
    /// The groups the tabs stand for, after the tab of all; "" is all.
    private var tabGroups: [String] = []
    /// The list starts under the tabs, or at the top when there are none.
    private var listUnderTabs: NSLayoutConstraint!
    private var listAtTop: NSLayoutConstraint!
    private var tab = UserDefaults.standard.string(forKey: "serverTab") ?? "" {
        didSet { UserDefaults.standard.set(tab, forKey: "serverTab") }
    }
    private var collapsedGroups = Set(UserDefaults.standard.stringArray(forKey: "collapsedGroups") ?? []) {
        didSet { UserDefaults.standard.set(Array(collapsedGroups).sorted(), forKey: "collapsedGroups") }
    }

    private func server(at index: Int) -> Server? {
        guard index >= 0, index < rows.count, case .server(let server) = rows[index] else { return nil }
        return server
    }

    private var shownServers: [Server] {
        rows.compactMap { if case .server(let server) = $0 { return server } else { return nil } }
    }

    /// What the search field of the toolbar holds.
    var query = "" {
        didSet { if isViewLoaded, query != oldValue { reload() } }
    }

    /// The order of the servers inside a group.
    enum Order: String, CaseIterable {
        case added, name, latency

        var title: String {
            switch self {
            case .added: return L("As Added")
            case .name: return L("By Name")
            case .latency: return L("By Latency")
            }
        }
    }

    var order = Order(rawValue: UserDefaults.standard.string(forKey: "serverOrder") ?? "") ?? .added {
        didSet {
            UserDefaults.standard.set(order.rawValue, forKey: "serverOrder")
            if isViewLoaded { reload() }
        }
    }

    override func loadView() {
        let root = DropView()
        root.onDrop = { [weak self] text, _ in self?.importText(text) }
        root.onDropImage = { [weak self] image in self?.importImage(image) }

        // A list, not a sheet of data: no header, the order is chosen in the toolbar.
        for (id, width) in [("mark", 26.0), ("flag", 22.0), ("name", 260.0), ("protocol", 220.0), ("delay", 96.0)] {
            let column = NSTableColumn(identifier: .init(id))
            column.width = width
            column.minWidth = id == "mark" || id == "flag" ? width : 60
            if id == "mark" || id == "flag" { column.maxWidth = width }
            // Only the name gives and takes room: the rest keep their width.
            column.resizingMask = id == "name" ? [.autoresizingMask, .userResizingMask] : []
            if id == "delay" { column.maxWidth = 110 }
            table.addTableColumn(column)
        }
        table.headerView = nil
        table.style = .inset
        table.rowHeight = 28
        table.intercellSpacing = NSSize(width: 8, height: 2)
        table.usesAlternatingRowBackgroundColors = false
        table.allowsMultipleSelection = true
        // The name takes what is left; the rest keep their width.
        table.columnAutoresizingStyle = .uniformColumnAutoresizingStyle
        table.dataSource = self
        table.delegate = self
        table.target = self
        table.doubleAction = #selector(connectClicked(_:))
        table.onDelete = { [weak self] in self?.delete(nil) }
        table.setAccessibilityLabel(L("Servers"))
        // The menu is made for the row under the click: a server or a group.
        let menu = NSMenu()
        menu.delegate = self
        table.menu = menu

        let scroll = NSScrollView()
        scroll.documentView = table
        scroll.hasVerticalScroller = true
        scroll.drawsBackground = false
        scroll.borderType = .noBorder

        empty.button.title = L("Import from Clipboard")
        empty.button.target = self
        empty.button.action = #selector(importFromClipboardPressed(_:))

        tabs.segmentStyle = .automatic
        tabs.trackingMode = .selectOne
        tabs.target = self
        tabs.action = #selector(tabChanged(_:))
        tabs.setAccessibilityLabel(L("Server Groups"))
        tabs.translatesAutoresizingMaskIntoConstraints = false
        tabBar.addSubview(tabs)
        NSLayoutConstraint.activate([
            tabs.topAnchor.constraint(equalTo: tabBar.topAnchor, constant: 10),
            tabs.bottomAnchor.constraint(equalTo: tabBar.bottomAnchor, constant: -4),
            tabs.centerXAnchor.constraint(equalTo: tabBar.centerXAnchor),
            tabs.leadingAnchor.constraint(greaterThanOrEqualTo: tabBar.leadingAnchor, constant: 16),
            tabs.trailingAnchor.constraint(lessThanOrEqualTo: tabBar.trailingAnchor, constant: -16),
        ])
        for subview in [tabBar, scroll, empty] as [NSView] {
            subview.translatesAutoresizingMaskIntoConstraints = false
            root.addSubview(subview)
        }
        // The tabs above the list; without them the list goes up to the top.
        listUnderTabs = scroll.topAnchor.constraint(equalTo: tabBar.bottomAnchor)
        listAtTop = scroll.topAnchor.constraint(equalTo: root.topAnchor)
        NSLayoutConstraint.activate([
            tabBar.topAnchor.constraint(equalTo: root.topAnchor),
            tabBar.leadingAnchor.constraint(equalTo: root.leadingAnchor),
            tabBar.trailingAnchor.constraint(equalTo: root.trailingAnchor),
            listAtTop,
            scroll.leadingAnchor.constraint(equalTo: root.leadingAnchor),
            scroll.trailingAnchor.constraint(equalTo: root.trailingAnchor),
            scroll.bottomAnchor.constraint(equalTo: root.bottomAnchor),
            empty.centerXAnchor.constraint(equalTo: root.centerXAnchor),
            empty.centerYAnchor.constraint(equalTo: root.centerYAnchor),
            empty.widthAnchor.constraint(lessThanOrEqualTo: root.widthAnchor, constant: -60),
        ])
        view = root
    }

    override func viewDidLoad() {
        super.viewDidLoad()
        NotificationCenter.default.addObserver(self, selector: #selector(reload), name: .modelChanged, object: nil)
        reload()
    }

    override func viewDidLayout() {
        super.viewDidLayout()
        table.sizeToFit()
    }

    @objc private func reload() {
        let chosen = Set(table.selectedRowIndexes.compactMap { server(at: $0)?.id })
        let all = Model.shared.view.servers
        let needle = query.trimmingCharacters(in: .whitespaces).lowercased()
        var list = all
        if !needle.isEmpty {
            list = list.filter { ($0.name + " " + $0.proto + " " + $0.group).lowercased().contains(needle) }
        }
        switch order {
        case .added:
            break
        case .name:
            list.sort { $0.name.localizedStandardCompare($1.name) == .orderedAscending }
        case .latency:
            // Measured ones by the number; no answer after them; not measured last.
            let value: (Server) -> Int = {
                switch Model.shared.delays[$0.id] {
                case .ms(let ms): return ms
                case .failed: return Int.max - 1
                default: return Int.max
                }
            }
            // The sort keeps the order of servers that are equal, so the list
            // does not jump while results arrive.
            list = list.enumerated().sorted { a, b in
                value(a.element) != value(b.element) ? value(a.element) < value(b.element) : a.offset < b.offset
            }.map(\.element)
        }

        // Groups get headings once there is more than one, or one is a
        // subscription: its heading says when it was read and lets it be read again.
        let subscriptions = Model.shared.view.subscriptions.map(\.name)
        var groups = subscriptions
        for group in all.map(\.group) where !groups.contains(group) {
            // What was added by hand comes first.
            groups.insert(group, at: groups.count - subscriptions.count)
        }
        updateTabs(groups)
        // The chosen tab stays chosen while its group is not there, as before
        // the list has loaded; meanwhile all servers show.
        let current = tabGroups.contains(tab) ? tab : ""
        if !current.isEmpty {
            // One group: its servers, under the heading only a subscription has,
            // since that heading says how fresh it is and can read it again.
            let members = list.filter { $0.group == current }
            rows = subscriptions.contains(current) && (needle.isEmpty || !members.isEmpty)
                ? [.group(current, collapsible: false, collapsed: false, hiddenCount: 0)]
                : []
            rows += members.map { .server($0) }
        } else if groups.count > 1 || !subscriptions.isEmpty {
            rows = []
            for group in groups {
                let members = list.filter { $0.group == group }
                // While searching, a group with nothing found is not shown.
                if members.isEmpty, !needle.isEmpty || !subscriptions.contains(group) { continue }
                let collapsed = needle.isEmpty && collapsedGroups.contains(group)
                rows.append(.group(group, collapsible: true, collapsed: collapsed, hiddenCount: collapsed ? members.count : 0))
                if !collapsed {
                    rows += members.map { .server($0) }
                }
            }
        } else {
            rows = list.map { .server($0) }
        }
        table.reloadData()
        table.selectRowIndexes(IndexSet(rows.indices.filter { index in server(at: index).map { chosen.contains($0.id) } ?? false }), byExtendingSelection: false)

        table.enclosingScrollView?.isHidden = rows.isEmpty
        if all.isEmpty {
            empty.show(title: L("No servers yet"),
                       text: L("Copy a server link in Throne and paste it here, or drop a file with links onto this window."),
                       button: true)
        } else if rows.isEmpty {
            empty.show(title: L("Nothing matches the search"), text: "", button: false)
        } else {
            empty.isHidden = true
        }
    }

    /// Shows a tab per group once there are two; while the chosen group is
    /// not there, the tab of all is lit.
    private func updateTabs(_ groups: [String]) {
        let shown = groups.count > 1 ? groups : []
        tabBar.isHidden = shown.isEmpty
        // The one that goes off goes first, so that the two never hold at once.
        let (on, off) = shown.isEmpty ? (listAtTop!, listUnderTabs!) : (listUnderTabs!, listAtTop!)
        off.isActive = false
        on.isActive = true
        if shown != tabGroups {
            tabGroups = shown
            let titles = [L("All Servers")] + shown.map { $0 == "default" ? L("Added by Hand") : $0 }
            tabs.segmentCount = titles.count
            for (index, title) in titles.enumerated() {
                tabs.setLabel(title, forSegment: index)
                tabs.setWidth(0, forSegment: index)
            }
        }
        if !shown.isEmpty {
            tabs.selectedSegment = (shown.firstIndex(of: tab) ?? -1) + 1
        }
    }

    @objc private func tabChanged(_ sender: NSSegmentedControl) {
        let index = sender.selectedSegment
        tab = index > 0 && index <= tabGroups.count ? tabGroups[index - 1] : ""
        reload()
        table.scrollRowToVisible(0)
    }

    func numberOfRows(in tableView: NSTableView) -> Int { rows.count }

    func tableView(_ tableView: NSTableView, isGroupRow row: Int) -> Bool {
        if case .group = rows[row] { return true }
        return false
    }

    func tableView(_ tableView: NSTableView, shouldSelectRow row: Int) -> Bool { server(at: row) != nil }

    func tableView(_ tableView: NSTableView, heightOfRow row: Int) -> CGFloat {
        if case .group = rows[row] { return 30 }
        return 28
    }

    func tableView(_ tableView: NSTableView, viewFor tableColumn: NSTableColumn?, row: Int) -> NSView? {
        if case .group(let name, let collapsible, let collapsed, let hiddenCount) = rows[row] {
            return groupCell(name, collapsible: collapsible, collapsed: collapsed, hiddenCount: hiddenCount)
        }
        guard let column = tableColumn, let server = server(at: row) else { return nil }
        let selected = server.id == Model.shared.view.selected
        if column.identifier.rawValue == "mark" { return markCell(selected) }
        if column.identifier.rawValue == "flag" { return flagCell(server) }
        if column.identifier.rawValue == "delay" { return delayCell(Model.shared.delays[server.id]) }
        let text: String
        switch column.identifier.rawValue {
        case "protocol":
            // The engine speaks English; this note is for the person.
            text = server.proto.replacingOccurrences(of: "certificate not checked", with: L("certificate not checked"))
        default: text = server.name
        }
        return textCell(text, secondary: column.identifier.rawValue != "name", strong: selected)
    }

    /// The heading of a group. For a subscription it says how fresh it is and
    /// what the provider told about the account, and has a button to read it again.
    private func groupCell(_ name: String, collapsible: Bool, collapsed: Bool, hiddenCount: Int) -> NSView {
        let cell = NSTableCellView()
        let displayName = name == "default" ? L("Added by Hand") : name
        // "default" is where servers added by hand go; people need not see the word.
        let title = NSTextField(labelWithString: displayName)
        title.font = .systemFont(ofSize: 12, weight: .semibold)
        title.textColor = .secondaryLabelColor
        title.setContentCompressionResistancePriority(.defaultHigh, for: .horizontal)

        var views: [NSView] = []
        if collapsible {
            let symbol = collapsed ? "chevron.right" : "chevron.down"
            let chevron = GroupDisclosureButton(
                image: NSImage(systemSymbolName: symbol, accessibilityDescription: nil) ?? NSImage(),
                target: self,
                action: #selector(toggleGroupClicked(_:))
            )
            chevron.isBordered = false
            chevron.symbolConfiguration = .init(pointSize: 10, weight: .semibold)
            chevron.contentTintColor = .secondaryLabelColor
            chevron.identifier = .init(name)
            chevron.setAccessibilityLabel(displayName)
            chevron.setContentHuggingPriority(.required, for: .horizontal)
            chevron.setContentCompressionResistancePriority(.required, for: .horizontal)
            views.append(chevron)
        }
        views.append(title)

        if collapsed, hiddenCount > 0 {
            let count = NSTextField(labelWithString: String.localizedStringWithFormat(L("%d servers"), hiddenCount))
            count.font = .systemFont(ofSize: 11)
            count.textColor = .tertiaryLabelColor
            count.setContentCompressionResistancePriority(.defaultHigh, for: .horizontal)
            views.append(count)
        }

        let spacer = NSView()
        spacer.setContentHuggingPriority(.init(1), for: .horizontal)

        if let subscription = Model.shared.view.subscriptions.first(where: { $0.name == name }) {
            let about = NSTextField(labelWithString: subscriptionAbout(subscription))
            about.font = .systemFont(ofSize: 11)
            about.textColor = subscription.problem.isEmpty ? .tertiaryLabelColor : .systemOrange
            about.lineBreakMode = .byTruncatingTail
            about.toolTip = subscription.problem.isEmpty ? subscription.host : subscription.problem
            about.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
            views += [about, spacer]
            if Model.shared.updating.contains(name) {
                let spinner = NSProgressIndicator()
                spinner.style = .spinning
                spinner.controlSize = .small
                spinner.startAnimation(nil)
                views.append(spinner)
            } else {
                let refresh = NSButton(image: NSImage(systemSymbolName: "arrow.clockwise", accessibilityDescription: L("Update Subscription")) ?? NSImage(), target: self, action: #selector(updateClicked(_:)))
                refresh.isBordered = false
                refresh.toolTip = L("Update Subscription")
                refresh.identifier = .init(name)
                views.append(refresh)
            }
        } else {
            views.append(spacer)
        }

        let line = NSStackView(views: views)
        line.orientation = .horizontal
        line.alignment = .centerY
        line.spacing = 8
        line.translatesAutoresizingMaskIntoConstraints = false
        cell.addSubview(line)
        cell.textField = title
        NSLayoutConstraint.activate([
            line.leadingAnchor.constraint(equalTo: cell.leadingAnchor, constant: 6),
            line.trailingAnchor.constraint(equalTo: cell.trailingAnchor, constant: -10),
            line.centerYAnchor.constraint(equalTo: cell.centerYAnchor),
        ])
        if collapsible {
            cell.identifier = .init(name)
            let click = NSClickGestureRecognizer(target: self, action: #selector(groupHeaderClicked(_:)))
            click.delegate = self
            cell.addGestureRecognizer(click)
        }
        return cell
    }

    func gestureRecognizer(_ gestureRecognizer: NSGestureRecognizer, shouldAttemptToRecognizeWith event: NSEvent) -> Bool {
        guard let view = gestureRecognizer.view else { return true }
        let point = view.convert(event.locationInWindow, from: nil)
        var hit = view.hitTest(point)
        while let current = hit {
            if current is NSButton { return false }
            if current === view { break }
            hit = current.superview
        }
        return true
    }

    @objc private func toggleGroupClicked(_ sender: NSButton) {
        guard let name = sender.identifier?.rawValue else { return }
        let focused = view.window?.firstResponder === sender
        toggleGroup(name, restoreFocus: focused)
    }

    @objc private func groupHeaderClicked(_ sender: NSClickGestureRecognizer) {
        guard let name = sender.view?.identifier?.rawValue else { return }
        toggleGroup(name)
    }

    private func toggleGroup(_ name: String, restoreFocus: Bool = false) {
        guard query.trimmingCharacters(in: .whitespaces).isEmpty else { return }
        if collapsedGroups.contains(name) {
            collapsedGroups.remove(name)
        } else {
            collapsedGroups.insert(name)
        }
        reload()
        if restoreFocus, let rowIndex = rows.firstIndex(where: {
            if case .group(let rowName, _, _, _) = $0 { return rowName == name }
            return false
        }) {
            if let rowView = table.rowView(atRow: rowIndex, makeIfNecessary: false),
               let button = Self.findDisclosureButton(in: rowView) {
                view.window?.makeFirstResponder(button)
            }
        }
    }

    private static func findDisclosureButton(in view: NSView) -> GroupDisclosureButton? {
        if let button = view as? GroupDisclosureButton { return button }
        for subview in view.subviews {
            if let found = findDisclosureButton(in: subview) { return found }
        }
        return nil
    }

    private static let relative = RelativeDateTimeFormatter()
    private static let day: DateFormatter = {
        let formatter = DateFormatter()
        formatter.dateStyle = .medium
        formatter.timeStyle = .none
        return formatter
    }()

    private func subscriptionAbout(_ subscription: Subscription) -> String {
        if !subscription.problem.isEmpty { return L("The last update failed") }
        var parts: [String] = []
        if subscription.updated > 0 {
            let updated = Date(timeIntervalSince1970: TimeInterval(subscription.updated))
            if Date().timeIntervalSince(updated) < 60 {
                parts.append(L("updated just now"))
            } else {
                parts.append(String(format: L("updated %@"), Self.relative.localizedString(for: updated, relativeTo: Date())))
            }
        }
        if subscription.total > 0 {
            parts.append(String(format: L("%@ of %@ used"), amount(subscription.used), amount(subscription.total)))
        }
        if subscription.expire > 0 {
            parts.append(String(format: L("until %@"), Self.day.string(from: Date(timeIntervalSince1970: TimeInterval(subscription.expire)))))
        }
        return parts.joined(separator: "  ·  ")
    }

    @objc private func updateClicked(_ sender: NSButton) {
        if let name = sender.identifier?.rawValue { updateSubscription(name) }
    }

    private func updateSubscription(_ name: String) {
        Model.shared.updateSubscription(name) { [weak self] result, error in
            self?.reportImport(result, error: error, notDone: String(format: L("The subscription “%@” was not updated"), name), maxEntries: 8)
        }
    }

    /// The menu of the row under the click.
    func menuNeedsUpdate(_ menu: NSMenu) {
        menu.removeAllItems()
        let clicked = table.clickedRow
        if clicked >= 0, clicked < rows.count, case .group(let name, _, _, _) = rows[clicked] {
            guard Model.shared.view.subscriptions.contains(where: { $0.name == name }) else { return }
            let update = menu.addItem(withTitle: L("Update Subscription"), action: #selector(updateFromMenu(_:)), keyEquivalent: "")
            update.target = self
            update.representedObject = name
            let settings = menu.addItem(withTitle: L("Subscription Settings…"), action: #selector(editSubscription(_:)), keyEquivalent: "")
            settings.target = self
            settings.representedObject = name
            menu.addItem(.separator())
            let remove = menu.addItem(withTitle: L("Delete Subscription…"), action: #selector(removeSubscription(_:)), keyEquivalent: "")
            remove.target = self
            remove.representedObject = name
            return
        }
        menu.addItem(withTitle: L("Use This Server"), action: #selector(useSelected(_:)), keyEquivalent: "").target = self
        menu.addItem(withTitle: L("Test Latency"), action: #selector(measureSelected(_:)), keyEquivalent: "").target = self
        menu.addItem(.separator())
        menu.addItem(withTitle: L("Copy Link"), action: #selector(copyLink(_:)), keyEquivalent: "").target = self
        menu.addItem(withTitle: L("Show QR Code…"), action: #selector(showQR(_:)), keyEquivalent: "").target = self
        let subscriptions = Set(Model.shared.view.subscriptions.map(\.name))
        let targets = actionRows
        if !targets.isEmpty, targets.allSatisfy({ !subscriptions.contains($0.group) }) {
            menu.addItem(.separator())
            menu.addItem(withTitle: L("Move to Group…"), action: #selector(moveToGroup(_:)), keyEquivalent: "").target = self
        }
        menu.addItem(.separator())
        menu.addItem(withTitle: L("Delete"), action: #selector(delete(_:)), keyEquivalent: "").target = self
    }

    /// The link of the one server an action is about.
    private func withLink(_ then: @escaping (Server, String) -> Void) {
        let servers = actionRows
        guard servers.count == 1 else { return }
        Model.shared.link(server: servers[0].id) { [weak self] link, error in
            if let link { then(servers[0], link) } else {
                self?.report(title: L("This server cannot be written as a link"), text: error ?? "")
            }
        }
    }

    @objc private func copyLink(_ sender: Any?) {
        withLink { _, link in
            NSPasteboard.general.clearContents()
            NSPasteboard.general.setString(link, forType: .string)
        }
    }

    @objc private func showQR(_ sender: Any?) {
        withLink { [weak self] server, link in
            self?.presentAsSheet(QRSheetController(name: server.name, link: link))
        }
    }

    @objc private func editSubscription(_ sender: NSMenuItem) {
        guard let name = sender.representedObject as? String, let window = view.window,
              let subscription = Model.shared.view.subscriptions.first(where: { $0.name == name }) else { return }
        let address = NSTextField()
        address.placeholderString = L("New address (leave empty to keep)")
        let agent = NSTextField(string: subscription.agent)
        agent.placeholderString = L("Client name told to the provider")
        let every = NSTextField(string: subscription.every > 0 ? String(subscription.every) : "")
        every.placeholderString = L("Hours between updates (empty: as the provider says)")
        let skip = NSTextField(string: subscription.skip)
        skip.placeholderString = L("Leave out servers with these words, comma-separated")
        let fields = NSStackView(views: [address, agent, every, skip])
        fields.orientation = .vertical
        fields.spacing = 8
        fields.frame = NSRect(x: 0, y: 0, width: 380, height: 4 * 22 + 3 * 8)
        for field in fields.arrangedSubviews { field.widthAnchor.constraint(equalToConstant: 380).isActive = true }
        let alert = NSAlert()
        alert.messageText = String(format: L("Subscription “%@”"), name)
        alert.informativeText = subscription.host
        alert.accessoryView = fields
        alert.addButton(withTitle: L("Save"))
        alert.addButton(withTitle: L("Cancel"))
        alert.beginSheetModal(for: window) { [weak self] response in
            guard response == .alertFirstButtonReturn else { return }
            Model.shared.editSubscription(name, address: address.stringValue, agent: agent.stringValue,
                                          every: Int(every.stringValue.trimmingCharacters(in: .whitespaces)) ?? 0,
                                          skip: skip.stringValue) { [weak self] result, error in
                self?.reportImport(result, error: error, notDone: String(format: L("The subscription “%@” was not updated"), name), maxEntries: 8)
            }
        }
    }

    @objc private func updateFromMenu(_ sender: NSMenuItem) {
        if let name = sender.representedObject as? String { updateSubscription(name) }
    }

    @objc private func removeSubscription(_ sender: NSMenuItem) {
        guard let name = sender.representedObject as? String, let window = view.window else { return }
        let alert = NSAlert()
        alert.messageText = String(format: L("Delete the subscription “%@”?"), name)
        alert.informativeText = L("Its servers will be deleted with it.")
        alert.addButton(withTitle: L("Delete")).hasDestructiveAction = true
        alert.addButton(withTitle: L("Cancel"))
        alert.beginSheetModal(for: window) { response in
            if response == .alertFirstButtonReturn { Model.shared.removeSubscription(name) }
        }
    }

    /// Asks for the address of a subscription and adds it.
    func addSubscription(prefill: String? = nil) {
        guard let window = view.window else { return }
        let address = NSTextField()
        address.placeholderString = "https://"
        let name = NSTextField()
        name.placeholderString = L("Name (optional)")
        let fields = NSStackView(views: [address, name])
        fields.orientation = .vertical
        fields.spacing = 8
        fields.frame = NSRect(x: 0, y: 0, width: 320, height: 56)
        for field in [address, name] { field.widthAnchor.constraint(equalToConstant: 320).isActive = true }
        if let prefill {
            address.stringValue = prefill
        } else if let copied = NSPasteboard.general.string(forType: .string),
                  let url = Self.subscriptionURL(copied) {
            // A copied address is most likely the one to add.
            address.stringValue = url
        }
        let alert = NSAlert()
        alert.messageText = L("Add a Subscription")
        alert.informativeText = L("The address your provider gave you. Flint reads the list of servers from it and keeps it up to date.")
        alert.accessoryView = fields
        alert.addButton(withTitle: L("Add"))
        alert.addButton(withTitle: L("Cancel"))
        alert.window.initialFirstResponder = address
        alert.beginSheetModal(for: window) { [weak self] response in
            guard response == .alertFirstButtonReturn else { return }
            Model.shared.addSubscription(name: name.stringValue, address: address.stringValue) { result, error in
                self?.reportImport(result, error: error, notDone: L("The subscription was not added"), maxEntries: 8)
            }
        }
    }

    /// The rows an action is about: the one under a right-click when it is
    /// outside the selection, else the selection.
    private var actionRows: [Server] {
        let clicked = table.clickedRow
        let indexes = clicked >= 0 && !table.selectedRowIndexes.contains(clicked)
            ? IndexSet(integer: clicked) : table.selectedRowIndexes
        return indexes.compactMap { server(at: $0) }
    }

    func validateMenuItem(_ menuItem: NSMenuItem) -> Bool {
        switch menuItem.action {
        case #selector(useSelected(_:)), #selector(copyLink(_:)), #selector(showQR(_:)): return actionRows.count == 1
        case #selector(delete(_:)), #selector(measureSelected(_:)): return !actionRows.isEmpty
        case #selector(moveToGroup(_:)):
            let subscriptions = Set(Model.shared.view.subscriptions.map(\.name))
            let targets = actionRows
            return !targets.isEmpty && targets.allSatisfy { !subscriptions.contains($0.group) }
        default: return true
        }
    }

    @objc private func moveToGroup(_ sender: Any?) {
        let servers = actionRows
        guard !servers.isEmpty, let window = view.window else { return }
        let subscriptions = Set(Model.shared.view.subscriptions.map(\.name))
        guard servers.allSatisfy({ !subscriptions.contains($0.group) }) else { return }

        var seen = Set<String>()
        var existingGroups: [String] = []
        for server in Model.shared.view.servers {
            if server.group != "default", !subscriptions.contains(server.group), seen.insert(server.group).inserted {
                existingGroups.append(server.group)
            }
        }

        let combo = NSComboBox(frame: NSRect(x: 0, y: 0, width: 320, height: 26))
        combo.usesDataSource = false
        combo.completes = true
        combo.placeholderString = L("Group name")
        combo.addItems(withObjectValues: existingGroups)

        let alert = NSAlert()
        alert.messageText = L("Move to Group")
        alert.informativeText = L("Choose an existing group or type a new name. Leave empty for Added by Hand.")
        alert.accessoryView = combo
        alert.addButton(withTitle: L("Move"))
        alert.addButton(withTitle: L("Cancel"))
        alert.window.initialFirstResponder = combo
        let ids = servers.map(\.id)
        alert.beginSheetModal(for: window) { response in
            guard response == .alertFirstButtonReturn else { return }
            let target = combo.stringValue.trimmingCharacters(in: .whitespacesAndNewlines)
            Model.shared.setGroup(target, servers: ids)
        }
    }

    @objc func useSelected(_ sender: Any?) {
        let servers = actionRows
        if servers.count == 1 { Model.shared.select(server: servers[0].id) }
    }

    /// A double click is the whole wish: this server, now.
    @objc private func connectClicked(_ sender: Any?) {
        guard let server = server(at: table.clickedRow), Model.shared.helperReady, !Model.shared.busy else { return }
        Model.shared.connect(server: server.id)
    }

    @objc private func measureSelected(_ sender: Any?) {
        Model.shared.measure(servers: actionRows.map(\.id))
    }

    /// Measures every server the table shows, in its order.
    func measureAll() {
        Model.shared.measure(servers: shownServers.map(\.id))
    }

    /// Edit > Delete and the Delete key.
    @objc func delete(_ sender: Any?) {
        let servers = actionRows
        guard !servers.isEmpty, let window = view.window else { return }
        let alert = NSAlert()
        alert.messageText = servers.count == 1
            ? String(format: L("Delete the server “%@”?"), servers[0].name)
            : L("Delete the selected servers?")
        alert.informativeText = servers.count == 1
            ? L("To get it back, you will have to import it again.")
            : servers.map(\.name).joined(separator: ", ")
        alert.addButton(withTitle: L("Delete")).hasDestructiveAction = true
        alert.addButton(withTitle: L("Cancel"))
        alert.beginSheetModal(for: window) { response in
            if response == .alertFirstButtonReturn { Model.shared.remove(servers: servers.map(\.id)) }
        }
    }

    @objc private func importFromClipboardPressed(_ sender: Any?) { importFromClipboard() }

    func importFromClipboard() {
        // A copied picture of a QR code is a server too: a screenshot, a photo.
        if NSPasteboard.general.string(forType: .string) == nil,
           let image = NSPasteboard.general.readObjects(forClasses: [NSImage.self])?.first as? NSImage {
            importImage(image)
            return
        }
        guard let text = NSPasteboard.general.string(forType: .string), !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
            report(title: L("The clipboard has no text"), text: L("Copy a server link first: in Throne, right-click a profile and copy it as a link."))
            return
        }
        importText(text)
    }

    func importFromFile() {
        guard let window = view.window else { return }
        let panel = NSOpenPanel()
        panel.allowedContentTypes = [.plainText, .json, .text] + ["yaml", "yml", "conf"].compactMap { UTType(filenameExtension: $0) }
        panel.allowsMultipleSelection = false
        panel.beginSheetModal(for: window) { [weak self] response in
            guard response == .OK, let url = panel.url else { return }
            guard let text = try? String(contentsOf: url, encoding: .utf8) else {
                self?.report(title: L("The file could not be read"), text: url.lastPathComponent)
                return
            }
            self?.importText(text)
        }
    }

    /// Reads the QR codes of a picture and imports what they say.
    func importImage(_ image: NSImage) {
        let texts = QRCode.texts(in: image)
        if texts.isEmpty {
            report(title: L("No QR code was found in the picture"), text: "")
        } else {
            importText(texts.joined(separator: "\n"))
        }
    }

    private static func subscriptionURL(_ text: String) -> String? {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty, !trimmed.contains("\n"), !trimmed.contains("\r") else { return nil }
        if trimmed.lowercased().hasPrefix("happ://add/"), trimmed.count > "happ://add/".count {
            return trimmed
        }
        guard let url = URL(string: trimmed),
              let scheme = url.scheme?.lowercased(),
              scheme == "http" || scheme == "https",
              let host = url.host, !host.isEmpty else { return nil }
        return trimmed
    }

    private func importText(_ text: String) {
        if let url = Self.subscriptionURL(text) {
            addSubscription(prefill: url)
            return
        }
        Model.shared.importServers(text) { [weak self] result, error in
            self?.reportImport(result, error: error, notDone: L("Nothing was imported"), maxEntries: 0)
        }
    }

    private func reportImport(_ result: ImportResult?, error: String?, notDone: String, maxEntries: Int) {
        let imported = result?.imported.count ?? 0
        let failed = result?.failed ?? []
        let warnings = result?.warnings ?? []
        // A clean import needs no dialog: the new rows are the answer.
        if error == nil, failed.isEmpty, warnings.isEmpty { return }
        let shownFailed = maxEntries > 0 ? Array(failed.prefix(maxEntries)) : failed
        let shownWarnings = maxEntries > 0 ? Array(warnings.prefix(maxEntries)) : warnings
        var lines = shownFailed.map { String(format: L("Entry %d: %@"), $0.entry, $0.reason) }
        lines += shownWarnings.map { "\($0.name): \($0.reason)" }
        if let error { lines.insert(error, at: 0) }
        let title: String
        if error != nil {
            title = notDone
        } else if !failed.isEmpty {
            title = (imported > 0 || maxEntries > 0)
                ? String(format: L("Imported %d, not imported %d"), imported, failed.count)
                : notDone
        } else {
            title = String(format: L("Imported %d"), imported)
        }
        report(title: title, text: lines.joined(separator: "\n\n"))
    }

    private func report(title: String, text: String) {
        guard let window = view.window else { return }
        let alert = NSAlert()
        alert.messageText = title
        alert.informativeText = text
        alert.beginSheetModal(for: window)
    }
}

/// The cell of the column that marks the chosen row.
func markCell(_ chosen: Bool) -> NSView {
    let cell = NSTableCellView()
    let image = NSImageView()
    if chosen {
        image.image = NSImage(systemSymbolName: "checkmark.circle.fill", accessibilityDescription: L("Selected"))
        image.symbolConfiguration = .init(pointSize: 14, weight: .medium)
        image.contentTintColor = .controlAccentColor
    }
    image.translatesAutoresizingMaskIntoConstraints = false
    cell.addSubview(image)
    cell.imageView = image
    NSLayoutConstraint.activate([
        image.centerXAnchor.constraint(equalTo: cell.centerXAnchor),
        image.centerYAnchor.constraint(equalTo: cell.centerYAnchor),
    ])
    return cell
}

/// The flag of the country a server lets traffic out in, as it was last
/// found; nothing while that is not known.
func flagCell(_ server: Server) -> NSView {
    let cell = NSTableCellView()
    guard let flag = server.flag else { return cell }
    let label = NSTextField(labelWithString: flag)
    label.font = .systemFont(ofSize: 15)
    label.alignment = .center
    if let code = server.country {
        label.setAccessibilityLabel(Locale.current.localizedString(forRegionCode: code) ?? code)
    }
    label.translatesAutoresizingMaskIntoConstraints = false
    cell.addSubview(label)
    NSLayoutConstraint.activate([
        label.centerXAnchor.constraint(equalTo: cell.centerXAnchor),
        label.centerYAnchor.constraint(equalTo: cell.centerYAnchor),
    ])
    return cell
}

/// The colour of a delay: quick, bearable, slow. The number is one round trip
/// to a site through the server over a connection that is already up.
func delayColor(_ ms: Int) -> NSColor {
    if ms < 150 { return .systemGreen }
    if ms < 400 { return .systemYellow }
    return .systemOrange
}

/// The cell of the latency column: a coloured dot and a number, a spinner
/// while it is on its way, or the word that there was no answer, with the
/// reason on hover.
func delayCell(_ delay: Model.Delay?) -> NSView {
    let cell = NSTableCellView()
    var views: [NSView] = []
    switch delay {
    case .ms(let ms):
        let dot = NSImageView(image: NSImage(systemSymbolName: "circle.fill", accessibilityDescription: nil) ?? NSImage())
        dot.symbolConfiguration = .init(pointSize: 6, weight: .regular)
        dot.contentTintColor = delayColor(ms)
        let label = NSTextField(labelWithString: String(format: L("%d ms"), ms))
        label.font = .monospacedDigitSystemFont(ofSize: 12, weight: .regular)
        label.textColor = .secondaryLabelColor
        cell.textField = label
        views = [dot, label]
    case .failed(let reason):
        let dot = NSImageView(image: NSImage(systemSymbolName: "circle.fill", accessibilityDescription: nil) ?? NSImage())
        dot.symbolConfiguration = .init(pointSize: 6, weight: .regular)
        dot.contentTintColor = .systemRed
        let label = NSTextField(labelWithString: L("No answer"))
        label.font = .systemFont(ofSize: 12)
        label.textColor = .secondaryLabelColor
        cell.textField = label
        cell.toolTip = reason
        views = [dot, label]
    case .waiting:
        let spinner = NSProgressIndicator()
        spinner.style = .spinning
        spinner.controlSize = .small
        spinner.startAnimation(nil)
        views = [spinner]
    case nil:
        return cell
    }
    let line = NSStackView(views: views)
    line.orientation = .horizontal
    line.alignment = .centerY
    line.spacing = 6
    line.translatesAutoresizingMaskIntoConstraints = false
    cell.addSubview(line)
    NSLayoutConstraint.activate([
        line.leadingAnchor.constraint(equalTo: cell.leadingAnchor, constant: 2),
        line.centerYAnchor.constraint(equalTo: cell.centerYAnchor),
    ])
    return cell
}

/// A one-line text cell; the table recolours it on a selected row.
func textCell(_ text: String, secondary: Bool, strong: Bool) -> NSView {
    let cell = NSTableCellView()
    let label = NSTextField(labelWithString: text)
    label.lineBreakMode = .byTruncatingTail
    if secondary { label.textColor = .secondaryLabelColor }
    if strong, !secondary { label.font = .systemFont(ofSize: NSFont.systemFontSize, weight: .semibold) }
    label.translatesAutoresizingMaskIntoConstraints = false
    cell.addSubview(label)
    cell.textField = label
    NSLayoutConstraint.activate([
        label.leadingAnchor.constraint(equalTo: cell.leadingAnchor, constant: 2),
        label.trailingAnchor.constraint(equalTo: cell.trailingAnchor, constant: -2),
        label.centerYAnchor.constraint(equalTo: cell.centerYAnchor),
    ])
    return cell
}

/// What a page shows in place of an empty list.
final class EmptyStateView: NSStackView {
    let button = NSButton(title: "", target: nil, action: nil)
    private let title = NSTextField(labelWithString: "")
    private let text = NSTextField(wrappingLabelWithString: "")

    init(symbol: String) {
        super.init(frame: .zero)
        let image = NSImageView(image: NSImage(systemSymbolName: symbol, accessibilityDescription: nil) ?? NSImage())
        image.symbolConfiguration = .init(pointSize: 34, weight: .regular)
        image.contentTintColor = .tertiaryLabelColor
        title.font = .systemFont(ofSize: 15, weight: .semibold)
        title.textColor = .secondaryLabelColor
        text.font = .systemFont(ofSize: 12)
        text.textColor = .secondaryLabelColor
        text.alignment = .center
        button.bezelStyle = .push
        orientation = .vertical
        alignment = .centerX
        spacing = 8
        setViews([image, title, text, button], in: .center)
        setCustomSpacing(12, after: image)
        setCustomSpacing(14, after: text)
        text.widthAnchor.constraint(lessThanOrEqualToConstant: 340).isActive = true
    }

    @available(*, unavailable)
    required init?(coder: NSCoder) { fatalError() }

    func show(title: String, text: String, button: Bool) {
        self.title.stringValue = title
        self.text.stringValue = text
        self.text.isHidden = text.isEmpty
        self.button.isHidden = !button
        isHidden = false
    }
}

/// Focusable disclosure button for collapsible server group headers.
private final class GroupDisclosureButton: NSButton {
    override var acceptsFirstResponder: Bool { true }

    override func keyDown(with event: NSEvent) {
        if event.keyCode == 36 || event.keyCode == 76 {
            performClick(nil)
        } else {
            super.keyDown(with: event)
        }
    }
}
