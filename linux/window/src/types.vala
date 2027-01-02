// What the agent sends and takes, in the shapes of internal/agent,
// internal/model, internal/bridge and internal/app. A field the agent left
// out reads as empty.
namespace Flint {
    namespace J {
        public string str (Json.Object? o, string name) {
            if (o == null || !o.has_member (name)) {
                return "";
            }
            var node = o.get_member (name);
            return node.get_node_type () == Json.NodeType.VALUE && node.get_value_type () == typeof (string) ? node.get_string () : "";
        }

        public int64 num (Json.Object? o, string name) {
            if (o == null || !o.has_member (name)) {
                return 0;
            }
            var node = o.get_member (name);
            if (node.get_node_type () != Json.NodeType.VALUE) {
                return 0;
            }
            var type = node.get_value_type ();
            if (type == typeof (int64)) {
                return node.get_int ();
            }
            if (type == typeof (double)) {
                return (int64) node.get_double ();
            }
            return 0;
        }

        public bool flag (Json.Object? o, string name, bool otherwise = false) {
            if (o == null || !o.has_member (name)) {
                return otherwise;
            }
            var node = o.get_member (name);
            return node.get_node_type () == Json.NodeType.VALUE && node.get_value_type () == typeof (bool) ? node.get_boolean () : otherwise;
        }

        public double real (Json.Object? o, string name) {
            if (o == null || !o.has_member (name)) {
                return 0;
            }
            var node = o.get_member (name);
            if (node.get_node_type () != Json.NodeType.VALUE) {
                return 0;
            }
            var type = node.get_value_type ();
            if (type == typeof (double)) {
                return node.get_double ();
            }
            if (type == typeof (int64)) {
                return (double) node.get_int ();
            }
            return 0;
        }

        public Json.Object? obj (Json.Object? o, string name) {
            if (o == null || !o.has_member (name)) {
                return null;
            }
            var node = o.get_member (name);
            return node.get_node_type () == Json.NodeType.OBJECT ? node.get_object () : null;
        }

        public Json.Array? arr (Json.Object? o, string name) {
            if (o == null || !o.has_member (name)) {
                return null;
            }
            var node = o.get_member (name);
            return node.get_node_type () == Json.NodeType.ARRAY ? node.get_array () : null;
        }

        public delegate void ObjFn (Json.Object o);

        public void each_obj (Json.Object? o, string name, ObjFn fn) {
            var a = arr (o, name);
            if (a == null) {
                return;
            }
            a.foreach_element ((_, i, n) => {
                if (n.get_node_type () == Json.NodeType.OBJECT) {
                    fn (n.get_object ());
                }
            });
        }

        public string[] strings (Json.Object? o, string name) {
            string[] out = {};
            var a = arr (o, name);
            if (a == null) {
                return out;
            }
            a.foreach_element ((_, i, node) => {
                if (node.get_value_type () == typeof (string)) {
                    out += node.get_string ();
                }
            });
            return out;
        }
    }

    public class Server : Object {
        public string id;
        public string name;
        public string group;
        public string protocol;
        /// Where the server lets traffic out, a two-letter code, once it was asked.
        public string country;

        public Server.from_json (Json.Object o) {
            id = J.str (o, "id");
            name = J.str (o, "name");
            group = J.str (o, "group");
            protocol = J.str (o, "protocol");
            country = J.str (o, "country");
        }
    }

    public class Policy : Object {
        public string name;
        public bool builtin;
        public int rules;

        public Policy.from_json (Json.Object o) {
            name = J.str (o, "name");
            builtin = J.flag (o, "builtin");
            rules = (int) J.num (o, "rules");
        }
    }

    /// A group of servers read from an address. The address stays in the engine.
    public class Subscription : Object {
        public string name;
        public string host;
        public int64 updated;
        public int64 used;
        public int64 total;
        public int64 expire;
        public string problem;
        public string agent;
        public int every;
        public string skip;
        /// When the traffic counts from zero again; 0 when not known.
        public int64 reset;
        /// The provider's text and its https links; the page may carry a
        /// token, so its address is not shown.
        public string announce;
        public string support;
        public string page;

        /// The provider said something beside the numbers.
        public bool has_more {
            get { return announce != "" || support != "" || page != ""; }
        }

        public Subscription.from_json (Json.Object o) {
            name = J.str (o, "name");
            host = J.str (o, "host");
            updated = J.num (o, "updated");
            used = J.num (o, "used");
            total = J.num (o, "total");
            expire = J.num (o, "expire");
            problem = J.str (o, "problem");
            agent = J.str (o, "agent");
            every = (int) J.num (o, "every");
            skip = J.str (o, "skip");
            reset = J.num (o, "reset");
            announce = J.str (o, "announce");
            support = J.str (o, "support");
            page = J.str (o, "page");
        }
    }

    public class EngineView : Object {
        public GenericArray<Server> servers = new GenericArray<Server> ();
        public string selected = "";
        public GenericArray<Policy> policies = new GenericArray<Policy> ();
        public string policy = "";
        public bool protect = true;
        /// "proxy", "system" or "tun".
        public string mode = "proxy";
        public int port = 7890;
        public bool auto_connect;
        public GenericArray<Subscription> subscriptions = new GenericArray<Subscription> ();
        public bool lan;
        public string auth = "";
        public string dns = "";
        /// Share the tunnel with the devices on the system's shared networks.
        public bool share;

        public EngineView () {}

        public EngineView.from_json (Json.Object? o) {
            J.each_obj (o, "servers", (it) => servers.add (new Server.from_json (it)));
            selected = J.str (o, "selected");
            J.each_obj (o, "policies", (it) => policies.add (new Policy.from_json (it)));
            policy = J.str (o, "policy");
            protect = J.flag (o, "protect", true);
            mode = J.str (o, "mode");
            if (mode == "") {
                mode = "proxy";
            }
            port = (int) J.num (o, "port");
            auto_connect = J.flag (o, "autoConnect");
            J.each_obj (o, "subscriptions", (it) => subscriptions.add (new Subscription.from_json (it)));
            lan = J.flag (o, "lan");
            auth = J.str (o, "auth");
            dns = J.str (o, "dns");
            share = J.flag (o, "share");
        }

        public Server? server (string id) {
            foreach (var s in servers) {
                if (s.id == id) {
                    return s;
                }
            }
            return null;
        }

        public Subscription? subscription (string name) {
            foreach (var s in subscriptions) {
                if (s.name == name) {
                    return s;
                }
            }
            return null;
        }
    }

    /// A core: its line, its version, and the hash of its program.
    public class CoreId : Object {
        public string line;
        public string mihomo;
        public string sha256;

        public CoreId.from_json (Json.Object o) {
            line = J.str (o, "line");
            mihomo = J.str (o, "mihomo");
            sha256 = J.str (o, "sha256");
        }
    }

    public class TunnelStatus : Object {
        public bool installed = true;
        public bool outdated;
        public bool running;
        public bool captured;
        public string server = "";
        public string policy = "";
        public int64 since;
        public string mode = "";
        public int port;
        /// The running port is open to the local network too.
        public bool lan;
        public string guard = "";
        public string guard_problem = "";
        public bool blocked;
        /// The tunnel is shared; the networks it is shared with right now, and
        /// why it cannot be, in the language of the app.
        public bool share;
        public string[] share_targets = {};
        public string share_problem = "";
        /// In the tunnel mode the helper runs another core than the chosen
        /// one and has to be installed again.
        public bool core_pending;
        /// The core that runs, or that the next start runs.
        public CoreId? core;

        public TunnelStatus () {}

        public TunnelStatus.from_json (Json.Object? o) {
            installed = J.flag (o, "installed", true);
            outdated = J.flag (o, "outdated");
            running = J.flag (o, "running");
            captured = J.flag (o, "captured");
            server = J.str (o, "server");
            policy = J.str (o, "policy");
            since = J.num (o, "since");
            mode = J.str (o, "mode");
            port = (int) J.num (o, "port");
            lan = J.flag (o, "lan");
            guard = J.str (o, "guard");
            guard_problem = J.str (o, "guardProblem");
            blocked = J.flag (o, "blocked");
            share = J.flag (o, "share");
            share_targets = J.strings (o, "shareTargets");
            share_problem = J.str (o, "shareProblem");
            core_pending = J.flag (o, "corePending");
            var c = J.obj (o, "core");
            core = c != null ? new CoreId.from_json (c) : null;
        }

        /// One line for people: what is true right now. Only the tunnel needs
        /// the helper, so only a mode that is not ready speaks of it.
        public unowned string headline (bool helper_ready) {
            if (!helper_ready) {
                return installed ? L.t ("Helper needs an update") : L.t ("Helper is not installed");
            }
            if (blocked) {
                return mode == "system" ? L.t ("The proxy is down") : L.t ("Internet is blocked");
            }
            if (!running) {
                return L.t ("Off");
            }
            if (!captured) {
                return L.t ("Not working");
            }
            return L.t ("Connected");
        }
    }

    public class Connection : Object {
        public string id;
        public string host;
        public int port;
        public string network;
        public string via;
        public string rule;
        public int64 upload;
        public int64 download;
        public int64 start;

        public Connection.from_json (Json.Object o) {
            id = J.str (o, "id");
            host = J.str (o, "host");
            port = (int) J.num (o, "port");
            network = J.str (o, "network");
            via = J.str (o, "via");
            rule = J.str (o, "rule");
            upload = J.num (o, "upload");
            download = J.num (o, "download");
            start = J.num (o, "start");
        }
    }

    public class Stats : Object {
        public int64 up;
        public int64 down;
        public int64 up_total;
        public int64 down_total;
        public GenericArray<Connection> connections = new GenericArray<Connection> ();
        public int open;

        public Stats.from_json (Json.Object o) {
            up = J.num (o, "up");
            down = J.num (o, "down");
            up_total = J.num (o, "upTotal");
            down_total = J.num (o, "downTotal");
            open = (int) J.num (o, "open");
            J.each_obj (o, "connections", (it) => connections.add (new Connection.from_json (it)));
        }
    }

    /// Where the running server lets traffic out: the address sites see.
    public class Exit : Object {
        public string ip;
        public string country;

        public Exit.from_json (Json.Object o) {
            ip = J.str (o, "ip");
            country = J.str (o, "country");
        }
    }

    public class Delay : Object {
        /// "waiting", "ms" or "failed".
        public string state;
        public int ms;
        public string error;

        public Delay.from_json (Json.Object o) {
            state = J.str (o, "state");
            ms = (int) J.num (o, "ms");
            error = J.str (o, "error");
        }

        public bool same (Delay? other) {
            return other != null && other.state == state && other.ms == ms;
        }
    }

    public class Snapshot : Object {
        public EngineView view = new EngineView ();
        public TunnelStatus status = new TunnelStatus ();
        public bool busy;
        public string problem = "";
        public HashTable<string, Delay> delays = new HashTable<string, Delay> (str_hash, str_equal);
        public Stats? stats;
        /// The last minute of traffic: down and up, a sample a second.
        public GenericArray<int64?> history_down = new GenericArray<int64?> ();
        public GenericArray<int64?> history_up = new GenericArray<int64?> ();
        public Exit? exit;
        public string[] updating = {};
        public bool helper_ready = true;
        public bool test;
        public bool loaded;
        public string share_note = "";

        public Snapshot () {}

        public Snapshot.from_json (Json.Object o) {
            view = new EngineView.from_json (J.obj (o, "view"));
            status = new TunnelStatus.from_json (J.obj (o, "status"));
            busy = J.flag (o, "busy");
            problem = J.str (o, "problem");
            var d = J.obj (o, "delays");
            if (d != null) {
                d.foreach_member ((_, id, n) => {
                    if (n.get_node_type () == Json.NodeType.OBJECT) {
                        delays[id] = new Delay.from_json (n.get_object ());
                    }
                });
            }
            var st = J.obj (o, "stats");
            stats = st != null ? new Stats.from_json (st) : null;
            var h = J.arr (o, "history");
            if (h != null) {
                h.foreach_element ((_, i, n) => {
                    if (n.get_node_type () != Json.NodeType.ARRAY) {
                        return;
                    }
                    var pair = n.get_array ();
                    if (pair.get_length () >= 2
                        && pair.get_element (0).get_value_type () == typeof (int64)
                        && pair.get_element (1).get_value_type () == typeof (int64)) {
                        history_down.add (pair.get_int_element (0));
                        history_up.add (pair.get_int_element (1));
                    }
                });
            }
            var e = J.obj (o, "exit");
            exit = e != null ? new Exit.from_json (e) : null;
            updating = J.strings (o, "updating");
            helper_ready = J.flag (o, "helperReady", true);
            test = J.flag (o, "test");
            loaded = J.flag (o, "loaded");
            share_note = J.str (o, "shareNote");
        }

        public Server? selected_server () {
            return view.server (view.selected);
        }

        public bool is_updating (string name) {
            return name in updating;
        }
    }

    /// Where updating stands, as internal/update keeps it.
    public class UpdateState : Object {
        public string current;
        /// A copy built from a release tag: it can follow the releases.
        public bool enabled;
        public bool auto_update;
        public bool checking;
        public string latest;
        public string page;
        public int64 checked;
        /// This copy runs the new installer itself; otherwise its page is opened.
        public bool can_install;
        public bool installing;
        public string error;

        public UpdateState.from_json (Json.Object o) {
            current = J.str (o, "current");
            enabled = J.flag (o, "enabled");
            auto_update = J.flag (o, "auto");
            checking = J.flag (o, "checking");
            latest = J.str (o, "latest");
            page = J.str (o, "page");
            checked = J.num (o, "checked");
            can_install = J.flag (o, "canInstall");
            installing = J.flag (o, "installing");
            error = J.str (o, "error");
        }
    }

    public class Crash : Object {
        public string id;
        public string process;
        public string kind;
        public int64 time;
        public string summary;

        public Crash.from_json (Json.Object o) {
            id = J.str (o, "id");
            process = J.str (o, "process");
            kind = J.str (o, "kind");
            time = J.num (o, "time");
            summary = J.str (o, "summary");
        }
    }

    public class TelemetryState : Object {
        public bool enabled;
        public bool asked;
        public bool crashes;
        public bool stats;
        public GenericArray<Crash> pending = new GenericArray<Crash> ();
        public int queued;
        public string privacy;

        public TelemetryState.from_json (Json.Object o) {
            enabled = J.flag (o, "enabled");
            asked = J.flag (o, "asked");
            crashes = J.flag (o, "crashes");
            stats = J.flag (o, "stats");
            J.each_obj (o, "pending", (it) => pending.add (new Crash.from_json (it)));
            queued = (int) J.num (o, "queued");
            privacy = J.str (o, "privacy");
        }
    }

    /// A core the person can choose, as internal/cores lists it.
    public class CoreLine : Object {
        public string id;
        public bool built_in;
        /// Of the built-in line: a newer build runs in place of the app's own.
        public bool downloaded;
        public string mihomo;
        /// The version of a newer build that can be downloaded, or "".
        public string update;
        /// "ready", "absent" or "downloading".
        public string state;
        /// While downloading, from 0 to 1.
        public double progress;
        public int64 size;
        /// The last download that failed, until the next try.
        public string error;

        public CoreLine.from_json (Json.Object o) {
            id = J.str (o, "id");
            built_in = J.flag (o, "builtIn");
            downloaded = J.flag (o, "downloaded");
            update = J.str (o, "update");
            mihomo = J.str (o, "mihomo");
            state = J.str (o, "state");
            progress = J.real (o, "progress");
            size = J.num (o, "size");
            error = J.str (o, "error");
        }
    }

    public class CoresState : Object {
        /// The line the person chose.
        public string selected;
        /// The line the next start runs: the chosen one once it is there.
        public string active;
        /// False in a copy built by hand: only the built-in line is there.
        public bool can_download;
        public GenericArray<CoreLine> lines = new GenericArray<CoreLine> ();

        public CoresState.from_json (Json.Object o) {
            selected = J.str (o, "selected");
            active = J.str (o, "active");
            can_download = J.flag (o, "canDownload");
            J.each_obj (o, "lines", (it) => lines.add (new CoreLine.from_json (it)));
        }
    }

    public class AppInfo : Object {
        public string lang = "";
        public bool login;
        public string version = "";
        public UpdateState? update;
        public TelemetryState? telemetry;
        /// Null where the host offers no choice of core.
        public CoresState? cores;

        public AppInfo () {}

        public AppInfo.from_json (Json.Object o) {
            lang = J.str (o, "lang");
            login = J.flag (o, "login");
            version = J.str (o, "version");
            var u = J.obj (o, "update");
            update = u != null ? new UpdateState.from_json (u) : null;
            var t = J.obj (o, "telemetry");
            telemetry = t != null ? new TelemetryState.from_json (t) : null;
            var c = J.obj (o, "cores");
            cores = c != null ? new CoresState.from_json (c) : null;
        }
    }

    public class Failure : Object {
        public int entry;
        public string reason;
    }

    public class ImportWarning : Object {
        public string name;
        public string reason;
    }

    public class ImportResult : Object {
        public GenericArray<Server> imported = new GenericArray<Server> ();
        public GenericArray<Failure> failed = new GenericArray<Failure> ();
        public GenericArray<ImportWarning> warnings = new GenericArray<ImportWarning> ();

        public ImportResult.from_json (Json.Object o) {
            J.each_obj (o, "imported", (it) => imported.add (new Server.from_json (it)));
            J.each_obj (o, "failed", (it) => {
                var f = new Failure ();
                f.entry = (int) J.num (it, "entry");
                f.reason = J.str (it, "reason");
                failed.add (f);
            });
            J.each_obj (o, "warnings", (it) => {
                var w = new ImportWarning ();
                w.name = J.str (it, "name");
                w.reason = J.str (it, "reason");
                warnings.add (w);
            });
        }
    }

    /// A policy opened by the engine for reading or editing.
    public class PolicyDocument : Object {
        public string name;
        public string text;
        public bool listed;
        public string direct;
        public string proxy;
        public string block;
        public string rest;

        public PolicyDocument.from_json (Json.Object o) {
            name = J.str (o, "name");
            text = J.str (o, "text");
            listed = J.flag (o, "listed");
            direct = J.str (o, "direct");
            proxy = J.str (o, "proxy");
            block = J.str (o, "block");
            rest = J.str (o, "rest");
            if (rest == "") {
                rest = "PROXY";
            }
        }
    }

    /// An engine request: the fields left null are not sent.
    public class Request : Object {
        public string op;
        public string? group;
        public string? text;
        public string? server;
        public string[] servers = {};
        public string? policy;
        public string? name;
        public string? direct;
        public string? proxy;
        public string? block;
        public string? rest;
        public string? agent;
        public string? every;
        public string? skip;

        public Request (string op) {
            this.op = op;
        }

        public void write (Json.Builder b) {
            b.begin_object ();
            b.set_member_name ("op").add_string_value (op);
            string?[] values = { group, text, server, policy, name, direct, proxy, block, rest, agent, every, skip };
            string[] names = { "group", "text", "server", "policy", "name", "direct", "proxy", "block", "rest", "agent", "every", "skip" };
            for (int i = 0; i < names.length; i++) {
                if (values[i] != null) {
                    b.set_member_name (names[i]).add_string_value (values[i]);
                }
            }
            if (servers.length > 0) {
                b.set_member_name ("servers").begin_array ();
                foreach (var id in servers) {
                    b.add_string_value (id);
                }
                b.end_array ();
            }
            b.end_object ();
        }
    }

    public class Reply : Object {
        public string error = "";
        public ImportResult? imported;
        public string link = "";
        public string log = "";
        public PolicyDocument? document;

        public Reply () {}

        public Reply.failed (string error) {
            this.error = error;
        }

        public Reply.from_json (Json.Object? o) {
            error = J.str (o, "error");
            var i = J.obj (o, "imported");
            imported = i != null ? new ImportResult.from_json (i) : null;
            link = J.str (o, "link");
            log = J.str (o, "log");
            var d = J.obj (o, "document");
            document = d != null ? new PolicyDocument.from_json (d) : null;
        }

        public bool ok {
            get { return error == ""; }
        }
    }
}
