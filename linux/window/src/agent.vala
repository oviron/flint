// The agent is the host process, flint: it holds the engine and the state,
// and this window draws what it sends and sends what the person does. One
// JSON object per line each way, over a local socket.

/// Why connecting to the agent failed.
public errordomain Flint.Refused {
    NOT_RUNNING,
    FOREIGN,
}

public class Flint.Agent : Object {
    SocketConnection connection;
    DataInputStream input;
    OutputStream output;
    // Lines wait here and go out one after another: the window never waits
    // for the socket.
    Queue<string> outbox = new Queue<string> ();
    bool writing;
    bool gone;
    bool quitting;
    Cancellable cancel = new Cancellable ();

    class Pending {
        public Reply? reply;
        public SourceFunc done;

        public Pending (owned SourceFunc done) {
            this.done = (owned) done;
        }
    }
    HashTable<int, Pending> pending = new HashTable<int, Pending> (direct_hash, direct_equal);
    int next_id;

    public Snapshot s { get; private set; default = new Snapshot (); }
    public AppInfo app { get; private set; default = new AppInfo (); }
    /// Set during window close so final settings commits reach the socket before shutdown.
    public bool sync_writes;

    /// The state changed.
    public signal void changed ();
    /// The host asks the window to come forward, at a page if not empty,
    /// with the desktop's startup token if it has one.
    public signal void activate (string page, string token);
    /// The agent is gone. quit: it said it is quitting, so there is nothing to explain.
    public signal void lost (bool quit);

    Agent (SocketConnection connection) {
        this.connection = connection;
        input = new DataInputStream (connection.input_stream);
        output = connection.output_stream;
    }

    /// Connects to the agent. The socket lives in a folder only this user can
    /// enter, and the process that serves it must run as this user too.
    public static async Agent dial (string path) throws Error {
        var client = new SocketClient ();
        client.timeout = 3;
        SocketConnection connection;
        try {
            connection = yield client.connect_async (new UnixSocketAddress (path));
        } catch (Error e) {
            throw new Refused.NOT_RUNNING (e.message);
        }
        // The time limit was for connecting: the line then waits as long as
        // nothing happens.
        connection.socket.timeout = 0;
        try {
            var credentials = connection.socket.get_credentials ();
            if (credentials.get_unix_user () != Posix.getuid ()) {
                yield connection.close_async ();
                throw new Refused.FOREIGN ("the socket is served by another user");
            }
        } catch (IOError e) {
            throw new Refused.FOREIGN (e.message);
        }
        return new Agent (connection);
    }

    /// Reads what the agent sends until it goes away.
    public void start () {
        read.begin ();
    }

    async void read () {
        var parser = new Json.Parser ();
        try {
            while (true) {
                size_t length;
                // A line holds the whole state; with many servers it is long.
                var line = yield input.read_line_utf8_async (Priority.DEFAULT, cancel, out length);
                if (line == null) {
                    break;
                }
                if (length == 0) {
                    continue;
                }
                try {
                    parser.load_from_data (line, (ssize_t) length);
                } catch (Error e) {
                    continue;
                }
                var root = parser.get_root ();
                if (root != null && root.get_node_type () == Json.NodeType.OBJECT) {
                    take (root.get_object ());
                }
            }
        } catch (Error e) {
            if (!(e is IOError.CANCELLED)) {
                warning ("the connection to the agent broke: %s", e.message);
            }
        }
        var closing = gone;
        drop ();
        if (!closing) {
            lost (quitting);
        }
    }

    void take (Json.Object e) {
        switch (J.str (e, "event")) {
        case "model":
            var model = J.obj (e, "model");
            if (model != null) {
                s = new Snapshot.from_json (model);
            }
            var a = J.obj (e, "app");
            if (a != null) {
                app = new AppInfo.from_json (a);
                L.use (app.lang);
            }
            changed ();
            break;
        case "reply":
            var id = (int) J.num (e, "id");
            var p = pending.lookup (id);
            if (p != null) {
                pending.remove (id);
                p.reply = new Reply.from_json (J.obj (e, "reply"));
                p.done ();
            }
            break;
        case "activate":
            activate (J.str (e, "page"), J.str (e, "token"));
            break;
        case "quit":
            // The app is quitting: the line closes next, and that is expected.
            quitting = true;
            break;
        }
    }

    /// The socket is closed or broken: nothing more goes out, and every
    /// question still waiting is answered with the reason.
    void drop () {
        if (gone) {
            return;
        }
        gone = true;
        outbox.clear ();
        Pending[] waiting = {};
        pending.foreach ((id, p) => waiting += p);
        pending.remove_all ();
        foreach (var p in waiting) {
            p.reply = new Reply.failed (L.t ("The connection to Flint was lost."));
            Idle.add ((owned) p.done);
        }
    }

    /// The window is closing: what it still waits for is let go.
    public void close () {
        drop ();
        cancel.cancel ();
        try {
            connection.close ();
        } catch (Error e) {
        }
    }

    void send_line (string line) {
        if (gone) {
            return;
        }
        var data = line + "\n";
        if (sync_writes) {
            try {
                connection.socket.timeout = 1;
                size_t written;
                while (!outbox.is_empty ()) {
                    output.write_all (outbox.pop_head ().data, out written);
                }
                output.write_all (data.data, out written);
            } catch (Error e) {
            }
            return;
        }
        outbox.push_tail (data);
        if (!writing) {
            write.begin ();
        }
    }

    async void write () {
        writing = true;
        while (!gone && !outbox.is_empty ()) {
            var line = outbox.pop_head ();
            try {
                size_t written;
                yield output.write_all_async (line.data, Priority.DEFAULT, cancel, out written);
            } catch (Error e) {
                // The reader sees the end too and tells the window.
                break;
            }
        }
        writing = false;
    }

    /// What a message carries beside its action and id.
    public delegate void Fill (Json.Builder b);

    string message (string action, int id, Fill? fill) {
        var b = new Json.Builder ();
        b.begin_object ();
        if (id != 0) {
            b.set_member_name ("id").add_int_value (id);
        }
        b.set_member_name ("action").add_string_value (action);
        if (fill != null) {
            fill (b);
        }
        b.end_object ();
        return Json.to_string (b.get_root (), false);
    }

    /// Sends a message that wants no reply.
    public void send (string action, Fill? fill = null) {
        send_line (message (action, 0, fill));
    }

    /// Sends a message and waits for its reply, or for the socket to go.
    public async Reply ask (string action, Fill? fill = null) {
        if (gone) {
            return new Reply.failed (L.t ("The connection to Flint was lost."));
        }
        var id = ++next_id;
        var p = new Pending (ask.callback);
        pending[id] = p;
        send_line (message (action, id, fill));
        yield;
        return p.reply ?? new Reply ();
    }

    async Reply engine (string action, Request r, bool quiet) {
        return yield ask (action, (b) => {
            b.set_member_name ("request");
            r.write (b);
            if (quiet) {
                b.set_member_name ("quiet").add_boolean_value (true);
            }
        });
    }

    // An engine request on one of the agent's lines: "change" for what alters
    // what runs, "do" for the rest, "aside" for quick reads beside the
    // changes, "subscription" for what waits for a provider.
    public async Reply change (Request r, bool quiet = false) {
        return yield engine ("change", r, quiet);
    }

    public async Reply @do (Request r, bool quiet = false) {
        return yield engine ("do", r, quiet);
    }

    public async Reply aside (Request r) {
        return yield engine ("aside", r, false);
    }

    public async Reply subscription (Request r) {
        return yield engine ("subscription", r, false);
    }

    public void hello () {
        send ("hello");
    }

    public void watch (bool on) {
        send ("watch", (b) => b.set_member_name ("on").add_boolean_value (on));
    }

    public void toggle () {
        send ("toggle");
    }

    public void turn_off () {
        send ("turnOff");
    }

    public void refresh () {
        send ("refresh");
    }

    public void update_all () {
        send ("updateAll");
    }

    public void dismiss () {
        send ("dismiss");
    }

    public void quit () {
        send ("quit");
    }

    public void connect_to (string server) {
        send ("connect", (b) => b.set_member_name ("server").add_string_value (server));
    }

    public void measure (string[] servers) {
        if (servers.length == 0) {
            return;
        }
        send ("measure", (b) => {
            b.set_member_name ("servers").begin_array ();
            foreach (var id in servers) {
                b.add_string_value (id);
            }
            b.end_array ();
        });
    }

    public async Reply install_helper () {
        return yield ask ("installHelper");
    }

    public async Reply remove_helper () {
        return yield ask ("removeHelper");
    }

    public async Reply check_update () {
        return yield ask ("checkUpdate");
    }

    public async Reply install_update () {
        return yield ask ("installUpdate");
    }

    /// Chooses the core of a line, downloading it first if it is not there:
    /// the reply waits for the download, and app.cores shows its progress.
    public async Reply use_core (string line) {
        return yield ask ("useCore", (b) => b.set_member_name ("text").add_string_value (line));
    }

    public async Reply remove_core (string line) {
        return yield ask ("removeCore", (b) => b.set_member_name ("text").add_string_value (line));
    }

    public void set_auto_update (bool on) {
        send ("autoUpdate", (b) => b.set_member_name ("on").add_boolean_value (on));
    }

    public async Reply consent (bool? crashes, bool? stats) {
        return yield ask ("consent", (b) => {
            if (crashes != null) {
                b.set_member_name ("crashes").add_boolean_value (crashes);
            }
            if (stats != null) {
                b.set_member_name ("stats").add_boolean_value (stats);
            }
        });
    }

    public async Reply report (string text, bool log) {
        return yield ask ("report", (b) => {
            b.set_member_name ("text").add_string_value (text);
            b.set_member_name ("on").add_boolean_value (log);
        });
    }

    public async Reply set_login (bool on) {
        return yield ask ("login", (b) => b.set_member_name ("on").add_boolean_value (on));
    }

    // The settings, as the macOS model sends them: a value that is already
    // set is not sent again.
    public void select_server (string id) {
        var r = new Request ("select");
        r.server = id;
        change.begin (r);
    }

    public void select_policy (string name) {
        var r = new Request ("select");
        r.policy = name;
        change.begin (r);
    }

    public async Reply set_mode (string mode) {
        if (mode == s.view.mode) {
            return new Reply ();
        }
        var r = new Request ("mode");
        r.text = mode;
        return yield change (r);
    }
}
