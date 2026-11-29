// The window process. flint, the host, starts it with the socket of its
// agent and, at times, the page to show; it lives while the window is open.
//
//   flint-window --socket <path> [--data <dir>] [--page servers|routing|connections|log|settings]
//
// A second start while a window is open brings that one up instead.
public class Flint.App : Adw.Application {
    MainWindow? window;
    Agent? agent;
    bool ending;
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
        if (window != null) {
            if (page != "") {
                window.show_page (page);
            }
            window.present ();
            return 0;
        }
        var theme = option (o, "theme");
        if (theme != null) {
            style_manager.color_scheme = theme == "dark" ? Adw.ColorScheme.FORCE_DARK : Adw.ColorScheme.FORCE_LIGHT;
        }
        var socket = option (o, "socket") ?? default_socket ();
        var data = option (o, "data") ?? Path.build_filename (Environment.get_user_state_dir (), "flint");
        hold ();
        // The host ends the window with SIGTERM when it quits: the window
        // closes as if closed by hand, keeping its size, and says nothing of
        // the connection that goes with the host.
        Unix.signal_add (Posix.Signal.TERM, () => {
            ending = true;
            if (window != null) {
                window.close ();
            } else {
                quit ();
            }
            return Source.REMOVE;
        });
        start.begin (socket, data, page);
        return 0;
    }

    /// Where the host listens: $XDG_RUNTIME_DIR/flint/app.sock.
    static string default_socket () {
        return Path.build_filename (Environment.get_user_runtime_dir (), "flint", "app.sock");
    }

    async void start (string socket, string data, string page) {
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
            window = new MainWindow (this, agent, new Prefs (data), page);
            Ui.parent = window;
            window.present ();
            release ();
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
        hold ();
        var dialog = new Adw.AlertDialog (L.t ("The connection to Flint was lost."), L.t ("The window closes. Start Flint again to open it."));
        dialog.add_response ("close", L.t ("Close Window"));
        dialog.default_response = "close";
        dialog.close_response = "close";
        Ui.choose.begin (dialog, () => {
            release ();
            this.quit ();
        });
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
