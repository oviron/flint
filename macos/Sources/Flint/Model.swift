import AppKit
import CFlint

extension Notification.Name {
    static let modelChanged = Notification.Name("flint.modelChanged")
    /// The traffic counters changed. They change every second, so they have a
    /// notification of their own: the lists need not be rebuilt for them.
    static let statsChanged = Notification.Name("flint.statsChanged")
}

func L(_ key: String) -> String { NSLocalizedString(key, comment: "") }

/// What the app knows: the shared Go model (internal/model), the same one
/// the Windows app runs on. It keeps the rules: what is in progress, which
/// line a request waits on, when the counters and the exit address are read.
/// This side holds the last state it sent, so the menu and the window read it
/// and hear when it changes, and hands it what the person does.
final class Model {
    static let shared = Model()

    /// The app was pointed at a helper or a data folder of its own, as a test
    /// run is. Windows mark themselves then.
    static let testEnvironment: Bool = {
        let environment = ProcessInfo.processInfo.environment
        return environment["FLINT_HELPER_SOCK"] != nil || environment["FLINT_HOME"] != nil
    }()

    private(set) var view = EngineView()
    private(set) var status = TunnelStatus()
    /// A change of the tunnel is on its way to the helper.
    private(set) var busy = false
    /// The last thing that went wrong, for the window to show until it is dismissed.
    private(set) var problem: String?

    /// What measuring a server gave; nothing for a server that was not measured.
    enum Delay: Equatable {
        case waiting
        case ms(Int)
        case failed(String)
    }

    private(set) var delays: [String: Delay] = [:]

    /// The traffic of the core, while a window watches it and something runs.
    private(set) var stats: Stats?
    /// The speeds of the last minute, oldest first, for the graph.
    private(set) var history: [(down: Int, up: Int)] = []
    static let historyLength = 60

    /// Where the running server lets traffic out; nil until it is known, and
    /// when it could not be found out.
    private(set) var exit: Exit?

    /// The subscriptions that are being read right now.
    private(set) var updating: Set<String> = []

    /// The helper is there and takes this app's requests.
    private(set) var helperReady = false
    private(set) var shareNote = ""

    /// Where updating stands: a newer release, a check or an install on its way.
    private(set) var update = UpdateState()

    /// Where crash reports and statistics stand; not enabled until the engine says.
    private(set) var telemetry = TelemetryState()
    /// A send or a discard of the kept crashes is on its way; every banner reads it.
    private(set) var crashesBusy = false

    /// The cores to choose from; nil where the host offers none.
    private(set) var cores: CoresState?

    var selectedServer: Server? { view.servers.first { $0.id == view.selected } }

    /// What waits for a reply, by the ID of its message.
    private var pending: [Int: (Reply) -> Void] = [:]
    private var lastID = 0

    func start() {
        let language = Bundle.main.preferredLocalizations.first ?? "en"
        language.withCString { FlintStart(UnsafeMutablePointer(mutating: $0), receive) }
    }

    /// An event of the model, as it comes from the engine.
    fileprivate struct Event: Decodable {
        let event: String
        var id: Int? = nil
        var model: Snapshot? = nil
        var app: AppInfo? = nil
        var reply: Reply? = nil
    }

    /// What the engine keeps beside the model.
    fileprivate struct AppInfo: Decodable {
        var update: UpdateState? = nil
        var telemetry: TelemetryState? = nil
        var cores: CoresState? = nil
    }

    fileprivate struct Snapshot: Decodable {
        struct Measured: Decodable {
            let state: String
            var ms: Int? = nil
            var error: String? = nil
        }

        let view: EngineView
        let status: TunnelStatus
        let busy: Bool
        var problem: String? = nil
        let delays: [String: Measured]
        var stats: Stats? = nil
        let history: [[Int]]
        var exit: Exit? = nil
        let updating: [String]
        let helperReady: Bool
        let shareNote: String
    }

    /// Takes an event on the main thread: the state first, then the reply
    /// that waits on it, which the engine sends after the state it made.
    fileprivate func take(_ event: Event) {
        // Asked by the engine: the update is ready to take this app's place.
        if event.event == "quit" {
            NSApp.terminate(nil)
            return
        }
        if let update = event.app?.update, update != self.update {
            self.update = update
            NotificationCenter.default.post(name: .modelChanged, object: self)
        }
        if let telemetry = event.app?.telemetry, telemetry != self.telemetry {
            self.telemetry = telemetry
            NotificationCenter.default.post(name: .modelChanged, object: self)
        }
        if let cores = event.app?.cores, cores != self.cores {
            self.cores = cores
            NotificationCenter.default.post(name: .modelChanged, object: self)
        }
        if let snapshot = event.model { take(snapshot) }
        if event.event == "reply", let id = event.id, let done = pending.removeValue(forKey: id) {
            done(event.reply ?? Reply(error: nil, view: nil, status: nil, imported: nil))
        }
    }

    private func take(_ s: Snapshot) {
        var delays: [String: Delay] = [:]
        for (id, d) in s.delays {
            switch d.state {
            case "waiting": delays[id] = .waiting
            case "ms": delays[id] = .ms(d.ms ?? 0)
            default: delays[id] = .failed(d.error ?? "")
            }
        }
        let problem = s.problem.flatMap { $0.isEmpty ? nil : $0 }
        let updating = Set(s.updating)
        let history = s.history.compactMap { $0.count == 2 ? (down: $0[0], up: $0[1]) : nil }
        // The counters change every second; the lists are redrawn only when
        // something else did.
        let changed = view != s.view || status != s.status || busy != s.busy || self.problem != problem
            || self.delays != delays || exit != s.exit || self.updating != updating || helperReady != s.helperReady
            || shareNote != s.shareNote
        let counted = stats != s.stats || !self.history.elementsEqual(history, by: { $0 == $1 })
        view = s.view
        status = s.status
        busy = s.busy
        self.problem = problem
        self.delays = delays
        stats = s.stats
        self.history = history
        exit = s.exit
        self.updating = updating
        helperReady = s.helperReady
        shareNote = s.shareNote
        if changed { NotificationCenter.default.post(name: .modelChanged, object: self) }
        if counted { NotificationCenter.default.post(name: .statsChanged, object: self) }
    }

    /// Hands the model an action; with done, its reply comes back to it.
    private func send(_ action: String, _ fields: [String: Any] = [:], then done: ((Reply) -> Void)? = nil) {
        var message = fields
        message["action"] = action
        if let done {
            lastID += 1
            message["id"] = lastID
            pending[lastID] = done
        }
        guard let data = try? JSONSerialization.data(withJSONObject: message),
              let text = String(data: data, encoding: .utf8)
        else { return }
        text.withCString { FlintSend(UnsafeMutablePointer(mutating: $0)) }
    }

    /// An engine request on one of the model's lines: "change" for what alters
    /// what runs, "do" for the rest, "aside" for quick reads beside the
    /// changes, "subscription" for what waits for a provider. A quiet
    /// request's error goes to done alone.
    private func request(_ line: String, _ request: [String: Any], quiet: Bool = false, then done: ((Reply) -> Void)? = nil) {
        send(line, ["request": request, "quiet": quiet], then: done)
    }

    func refresh() { send("refresh") }
    func toggle() { send("toggle") }
    func turnOff() { send("turnOff") }
    func dismissProblem() { send("dismiss") }

    /// Chooses a server and turns the tunnel on through it.
    func connect(server: String) { send("connect", ["server": server]) }

    /// Measures the servers one after another; results arrive one by one.
    func measure(servers: [String]) { send("measure", ["servers": servers]) }

    /// A window that shows traffic asks for the counters; without one nobody
    /// reads them. The window and the menu bar panel both watch.
    func watchStats(_ on: Bool) { send("watch", ["on": on]) }

    func select(server: String = "", policy: String = "") {
        request("change", ["op": "select", "server": server, "policy": policy])
    }

    /// The tunnel needs the helper: the engine installs it first, through the
    /// system's prompt. Declined, the mode stays, and the switches are drawn again.
    func setMode(_ mode: String) {
        guard mode != view.mode else { return }
        request("change", ["op": "mode", "text": mode]) { _ in
            NotificationCenter.default.post(name: .modelChanged, object: self)
        }
    }

    /// Installs the helper through the system's prompt; nil is success or a
    /// prompt the person declined.
    func installHelper(then done: @escaping (String?) -> Void) {
        send("installHelper") { done($0.error) }
    }

    /// Removes the helper through the system's prompt; nil is success or a
    /// prompt the person declined.
    func removeHelper(then done: @escaping (String?) -> Void) {
        send("removeHelper") { done($0.error) }
    }

    /// Turns off what runs, before the app quits.
    func stop() { FlintStop() }

    func setPort(_ port: Int) {
        guard port != view.port else { return }
        request("change", ["op": "port", "text": String(port)])
    }

    func setLAN(_ on: Bool) {
        guard on != view.lan else { return }
        request("change", ["op": "lan", "text": on ? "on" : "off"])
    }

    func setShare(_ on: Bool) {
        guard on != view.share else { return }
        request("change", ["op": "share", "text": on ? "on" : "off"])
    }

    func setAuth(_ auth: String) {
        guard auth != view.auth else { return }
        request("change", ["op": "auth", "text": auth])
    }

    func setDNS(_ address: String) {
        guard address != view.dns else { return }
        request("change", ["op": "dns", "text": address])
    }

    func setProtect(_ on: Bool) { request("change", ["op": "protect", "text": on ? "on" : "off"]) }

    func setAutoConnect(_ on: Bool) { request("do", ["op": "autoConnect", "text": on ? "on" : "off"]) }

    func remove(servers: [String]) {
        for id in servers { request("do", ["op": "remove", "server": id]) }
    }

    func setGroup(_ group: String, servers: [String]) {
        request("do", ["op": "setGroup", "servers": servers, "group": group])
    }

    func importServers(_ text: String, then done: @escaping (ImportResult?, String?) -> Void) {
        request("do", ["op": "import", "text": text], quiet: true) { done($0.imported, $0.error) }
    }

    /// A server as a share link; it carries the keys of the server.
    func link(server: String, then done: @escaping (String?, String?) -> Void) {
        request("do", ["op": "link", "server": server], quiet: true) { done($0.link, $0.error) }
    }

    func importPolicy(name: String, text: String, then done: @escaping (String?) -> Void) {
        request("change", ["op": "policyImport", "name": name, "text": text], quiet: true) { done($0.error) }
    }

    func remove(policy: String) { request("do", ["op": "policyRemove", "name": policy]) }

    func readPolicy(_ name: String, then done: @escaping (PolicyDocument?, String?) -> Void) {
        request("do", ["op": "policyRead", "name": name], quiet: true) { done($0.document, $0.error) }
    }

    /// Saves a policy; a tunnel that runs by it takes the new rules at once.
    func writePolicy(_ policy: [String: String], then done: @escaping (String?) -> Void) {
        request("change", policy, quiet: true) { done($0.error) }
    }

    func writeBackup(to path: String, then done: @escaping (String?) -> Void) {
        request("do", ["op": "backupWrite", "name": path], quiet: true) { done($0.error) }
    }

    func readBackup(from path: String, then done: @escaping (String?) -> Void) {
        request("do", ["op": "backupRead", "name": path], quiet: true) { done($0.error) }
    }

    func close(connection id: String) { request("aside", ["op": "close", "name": id]) }

    /// The end of the helper's log.
    func readLog(then done: @escaping (String?) -> Void) {
        request("aside", ["op": "log"]) { done($0.log) }
    }

    func addSubscription(name: String, address: String, then done: @escaping (ImportResult?, String?) -> Void) {
        request("subscription", ["op": "subAdd", "name": name, "text": address]) { done($0.imported, $0.error) }
    }

    func updateSubscription(_ name: String, then done: @escaping (ImportResult?, String?) -> Void) {
        request("subscription", ["op": "subUpdate", "name": name]) { done($0.imported, $0.error) }
    }

    func editSubscription(_ name: String, address: String, agent: String, every: Int, skip: String, then done: @escaping (ImportResult?, String?) -> Void) {
        request("subscription", ["op": "subEdit", "name": name, "text": address, "agent": agent, "every": String(every), "skip": skip]) { done($0.imported, $0.error) }
    }

    func updateAllSubscriptions() { send("updateAll") }

    /// Asks GitHub for a newer release; nil is no error.
    func checkUpdate(then done: @escaping (String?) -> Void) { send("checkUpdate") { done($0.error) } }

    func setAutoUpdate(_ on: Bool) { send("autoUpdate", ["on": on]) }

    /// Fetches the newer release and puts it in this app's place; the app
    /// quits for that. Nil is no error.
    func installUpdate(then done: @escaping (String?) -> Void) { send("installUpdate") { done($0.error) } }

    /// Chooses the core of a line, downloading it first when it is not here:
    /// the reply comes once it is chosen, which can take a while. Nil is no error.
    func useCore(_ line: String, then done: @escaping (String?) -> Void) {
        send("useCore", ["text": line]) { done($0.error) }
    }

    /// Downloads the newest build of a line; it runs from the next start.
    /// Nil is no error.
    func updateCore(_ line: String, then done: @escaping (String?) -> Void) {
        send("updateCore", ["text": line]) { done($0.error) }
    }

    /// Deletes a downloaded core that is not chosen, or, for the built-in
    /// line, goes back to the one the app carries; nil is no error.
    func removeCore(_ line: String, then done: @escaping (String?) -> Void) {
        send("removeCore", ["text": line]) { done($0.error) }
    }

    /// Sets the given switches; the first answer marks the question answered.
    /// A switch left nil stays as it is.
    func setConsent(crashes: Bool? = nil, stats: Bool? = nil, then done: ((String?) -> Void)? = nil) {
        var fields: [String: Any] = [:]
        if let crashes { fields["crashes"] = crashes }
        if let stats { fields["stats"] = stats }
        send("consent", fields) { reply in
            NotificationCenter.default.post(name: .modelChanged, object: self)
            done?(reply.error)
        }
    }

    /// Sends the crashes kept on this computer, once, whatever the switch.
    func sendCrashes(then done: ((String?) -> Void)? = nil) {
        crashesBusy = true
        send("sendCrashes") { [self] reply in
            crashesBusy = false
            NotificationCenter.default.post(name: .modelChanged, object: self)
            done?(reply.error)
        }
    }

    func discardCrashes(then done: ((String?) -> Void)? = nil) {
        crashesBusy = true
        send("discardCrashes") { [self] reply in
            crashesBusy = false
            NotificationCenter.default.post(name: .modelChanged, object: self)
            done?(reply.error)
        }
    }

    /// Deletes the reports and events that wait to be sent.
    func clearTelemetry() { send("clearTelemetry") { _ in NotificationCenter.default.post(name: .modelChanged, object: self) } }

    /// Sends the person's message, with the end of the log when asked; nil is no error.
    func report(_ text: String, log: Bool, then done: @escaping (String?) -> Void) {
        send("report", ["text": text, "on": log]) { done($0.error) }
    }

    func removeSubscription(_ name: String) { request("do", ["op": "subRemove", "name": name]) }
}

/// Hears the engine, off the main thread: the event is read here and taken
/// on the main thread, in the order it came.
private let receive: FlintEmit = { raw in
    guard let raw else { return }
    let data = Data(bytes: raw, count: strlen(raw))
    guard let event = try? JSONDecoder().decode(Model.Event.self, from: data) else { return }
    DispatchQueue.main.async { Model.shared.take(event) }
}

/// Where updating stands, as internal/update keeps it.
struct UpdateState: Decodable, Equatable {
    var current = ""
    /// A copy built from a release tag: it can follow the releases.
    var enabled = false
    var auto = true
    var checking = false
    var latest: String? = nil
    var page: String? = nil
    var checked: Int? = nil
    /// This copy puts the new one in its place; otherwise its page is opened.
    var canInstall = false
    var installing = false
    var error: String? = nil
}

/// Where crash reports and statistics stand, as internal/telemetry keeps it.
struct TelemetryState: Decodable, Equatable {
    /// This build can send; when not, the window never asks.
    var enabled = false
    var asked = false
    var crashes = false
    var stats = false
    /// Crashes kept on this computer, newest first.
    var pending: [TelemetryCrash]? = nil
    var queued = 0
    var privacy = ""
}

struct TelemetryCrash: Decodable, Equatable {
    var id = ""
    var process = ""
    var kind = ""
    var time: Int64 = 0
    var summary = ""
}

/// The cores to choose from, as internal/cores keeps them.
struct CoresState: Decodable, Equatable {
    /// The line the person chose.
    var selected = ""
    /// The line the next start runs: the chosen one once it is downloaded,
    /// the built-in one until then.
    var active = ""
    /// A release copy: it can download the lines it does not carry.
    var canDownload = false
    var lines: [CoreLine] = []
}

struct CoreLine: Decodable, Equatable {
    /// The line of cores: "compat", which is mihomo, or "concord".
    var id = ""
    var builtIn: Bool? = nil
    /// A downloaded build is here; of the built-in line, it runs in place of
    /// the app's own.
    var downloaded: Bool? = nil
    /// The version of a newer build that can be downloaded.
    var update: String? = nil
    /// The version of the core; "" for a moment at start.
    var mihomo = ""
    /// "ready", "absent" or "downloading".
    var state = ""
    /// While downloading, from 0 to 1.
    var progress: Double? = nil
    var size: Int64? = nil
    /// Why the last download failed, until the next try.
    var error: String? = nil
}

extension TunnelStatus {
    /// One line for people: what is true right now.
    var headline: String {
        // Only the tunnel needs the helper.
        if !Model.shared.helperReady { return installed ? L("Helper needs an update") : L("Helper is not installed") }
        if blocked { return mode == "system" ? L("The proxy is down") : L("Internet is blocked") }
        if !running { return L("Off") }
        if !captured { return L("Not working") }
        return L("Connected")
    }
}
