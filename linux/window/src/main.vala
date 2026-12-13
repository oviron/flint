// The window process. flint, the host, starts it with the socket of its
// agent and, at times, the page to show; it lives while the window is open.
//
//   flint-window --socket <path> [--data <dir>] [--page servers|routing|connections|log|settings]
//
// A second start while a window is open brings that one up instead.
public class Flint.App : Adw.Application {
    MainWindow? window;
    Agent? agent;
    // A start is under way or done; the agent is gone and the window says so.
    bool started;
    bool dead;
    bool ending;
    bool signals;
    // What a start or the host asked for before the window was made.
    string pending_page = "";
    string pending_token = "";
    // Counts the connections, so a dialog of an old one does not end a new one.
    uint generation;
    public int exit_code;

    public App () {
        Object (application_id: "io.github.oviron.flint", flags: ApplicationFlags.HANDLES_COMMAND_LINE);
        OptionEntry[] options = {
            { "socket", 0, 0, OptionArg.FILENAME, null, "The socket of the agent", "PATH" },
            { "data", 0, 0, OptionArg.FILENAME, null, "Where the window keeps its settings", "DIR" },
            { "page", 0, 0, OptionArg.STRING, null, "The page to show", "PAGE" },
            { "theme", 0, 0, OptionArg.STRING, null, "light or dark in place of the system's, to look at it", "THEME" },
            { null },
        };
        add_main_option_entries (options);
    }

    static string? option (VariantDict o, string name) {
        var v = o.lookup_value (name, null);
        if (v == null) {
            return null;
        }
        // Paths come as bytes, words as text.
        return v.is_of_type (VariantType.BYTESTRING) ? v.get_bytestring () : v.get_string ();
    }

    public override int command_line (ApplicationCommandLine cmd) {
        var o = cmd.get_options_dict ();
        var page = option (o, "page") ?? "";
        // A window whose agent is gone gives way to this start, which comes
        // with a new one: the host started again.
        MainWindow? stale = null;
        if (dead) {
            stale = window;
            window = null;
            Ui.parent = null;
            dead = false;
            started = false;
            generation++;
        }
        if (started) {
            if (window != null) {
                if (page != "") {
                    window.show_page (page);
                }
                window.present_window ();
            } else if (page != "") {
                // Still waiting for the first state: one window, one socket.
                pending_page = page;
            }
            return 0;
        }
        started = true;
        var theme = option (o, "theme");
        if (theme != null) {
            style_manager.color_scheme = theme == "dark" ? Adw.ColorScheme.FORCE_DARK : Adw.ColorScheme.FORCE_LIGHT;
        }
        var socket = option (o, "socket") ?? default_socket ();
        var data = option (o, "data") ?? Path.build_filename (Environment.get_user_state_dir (), "flint");
        hold ();
        if (stale != null) {
            stale.destroy ();
        }
        if (!signals) {
            signals = true;
            // The host ends the window with SIGTERM when it quits: the
            // window keeps its size and goes, whatever dialog is open, and
            // says nothing of the connection that goes with the host.
            Unix.signal_add (Posix.Signal.TERM, () => {
                ending = true;
                if (window != null) {
                    window.save_size ();
                }
                quit ();
                return Source.REMOVE;
            });
        }
        pending_page = page;
        pending_token = "";
        start.begin (socket, data);
        return 0;
    }

    /// Where the host listens: $XDG_RUNTIME_DIR/flint/app.sock.
    static string default_socket () {
        return Path.build_filename (Environment.get_user_runtime_dir (), "flint", "app.sock");
    }

    async void start (string socket, string data) {
        try {
            agent = yield Agent.dial (socket);
        } catch (Error e) {
            // The host starts the window only once it listens; a window
            // started by hand has nobody to talk to.
            if (e is Refused.FOREIGN) {
                stderr.printf ("flint-window: another program answered in place of Flint (%s); nothing was sent to it\n", e.message);
            } else {
                stderr.printf ("flint-window: Flint is not running: %s: %s\n", socket, e.message);
            }
            exit_code = 1;
            release ();
            return;
        }
        // The window is made once the first state came: its words are in
        // the language the agent shows.
        ulong first = 0;
        first = agent.changed.connect (() => {
            agent.disconnect (first);
            window = new MainWindow (this, agent, new Prefs (data), pending_page);
            Ui.parent = window;
            if (pending_token != "") {
                window.set_startup_id (pending_token);
            }
            window.present_window ();
            release ();
        });
        // The host takes the window for one from its hello on, and may ask
        // it to come forward before the first state makes it.
        agent.activate.connect ((p, token) => {
            if (window == null) {
                if (p != "") {
                    pending_page = p;
                }
                if (token != "") {
                    pending_token = token;
                }
            }
        });
        agent.lost.connect (lost);
        agent.start ();
        agent.hello ();
        agent.watch (true);
    }

    /// The agent went away: when it quit, the window goes with it; otherwise
    /// the person is told why the window closes.
    void lost (bool quit) {
        if (ending) {
            return;
        }
        if (window == null || quit) {
            if (window == null) {
                exit_code = 1;
                release ();
            }
            this.quit ();
            return;
        }
        dead = true;
        var gen = generation;
        var dialog = new Adw.AlertDialog (L.t ("The connection to Flint was lost."), L.t ("The window closes. Start Flint again to open it."));
        dialog.add_response ("close", L.t ("Close Window"));
        dialog.default_response = "close";
        dialog.close_response = "close";
        Ui.choose.begin (dialog, () => {
            if (gen == generation) {
                this.quit ();
            }
        });
    }

    public override void startup () {
        base.startup ();
        // A Wayland desktop without the settings portal, as sway or a bare
        // compositor, tells GTK no resolution: gtk-xft-dpi stays -1, and
        // libadwaita, which sizes its columns in sp from it, shrinks every
        // page of Settings to its narrowest. Text is drawn at 96 dpi then,
        // so the columns are given the same.
        var settings = Gtk.Settings.get_default ();
        if (settings != null && settings.gtk_xft_dpi <= 0) {
            settings.gtk_xft_dpi = 96 * 1024;
        }
    }

    public override void shutdown () {
        if (agent != null) {
            agent.close ();
        }
        base.shutdown ();
    }

    public static int main (string[] args) {
        // A window of lists draws well on the processor, and the GL renderer
        // costs some 200 MB more where the GPU is emulated (llvmpipe). One
        // who wants it sets GSK_RENDERER.
        Environment.set_variable ("GSK_RENDERER", "cairo", false);
        var app = new App ();
        var status = app.run (args);
        return app.exit_code != 0 ? app.exit_code : status;
    }
}
