// The settings page: protection, the local port and the network, what
// happens at start, updates, the core, telemetry, backups, the helper and the license, as
// SettingsPage.cs and SettingsWindow.swift lay them out, in the rows of
// libadwaita. There is no shortcut to connect: the host offers none on Linux
// (app.noHotKey), as Wayland gives one only through a portal.
public class Flint.SettingsView : Object, Flint.Page {
    const string LICENSE = "https://github.com/flint-proxy/flint/blob/main/LICENSE";
    const string SOURCE = "https://github.com/flint-proxy/flint";

    unowned MainWindow window;
    Agent agent { get { return window.agent; } }
    Gtk.Box root_box;
    Gtk.StackSwitcher switcher;
    Gtk.Stack stack;
    Adw.SwitchRow protect;
    Adw.SwitchRow lan;
    Adw.SwitchRow share;
    Adw.SwitchRow login;
    Adw.SwitchRow auto_connect;
    Adw.SwitchRow pirate;
    Adw.SwitchRow auto_update;
    Adw.SwitchRow crash_reports;
    Adw.SwitchRow usage_stats;
    Gtk.Label reports_note;
    Gtk.FlowBox reports_actions;
    Gtk.Button delete_unsent;
    Gtk.Button what_is_sent;
    bool clearing_telemetry;
    Field port;
    Field auth;
    Field dns;
    Adw.ActionRow auth_row;
    Adw.ActionRow update_row;
    Gtk.Button update_button;
    Gtk.Button install_helper;
    Gtk.Button remove_helper;
    CoresGroup cores;
    bool filling;
    bool helper_working;

    delegate void Take (string value);

    /// A field and what is done with what is typed in it. What the person
    /// changed is not written over until it is taken.
    class Field : Object {
        public Gtk.Entry entry;
        public Take take;
        public bool edited;
    }

    static unowned string app_icon (bool pirate) {
        return pirate ? "io.github.oviron.flint-pirate" : "io.github.oviron.flint";
    }

    public SettingsView (MainWindow window) {
        this.window = window;
        // The window's own icon, where the desktop takes it from the window
        // (X11); Wayland shows the one of the desktop entry.
        window.icon_name = app_icon (window.prefs.pirate_icon);
        build ();
        var about_action = new SimpleAction ("about", null);
        about_action.activate.connect (about);
        window.add_action (about_action);
    }

    public void close () {
        root_box = null;
        switcher = null;
        stack = null;
        protect = null;
        lan = null;
        share = null;
        login = null;
        auto_connect = null;
        pirate = null;
        auto_update = null;
        crash_reports = null;
        usage_stats = null;
        reports_note = null;
        reports_actions = null;
        delete_unsent = null;
        what_is_sent = null;
        port = null;
        auth = null;
        dns = null;
        auth_row = null;
        update_row = null;
        update_button = null;
        install_helper = null;
        remove_helper = null;
        cores.close ();
        cores = null;
    }

    public string name { get { return "settings"; } }
    public Gtk.Widget view { get { return root_box; } }
    public string title { owned get { return L.t ("Settings"); } }
    // As on Windows, the settings are shown without the header of the state.
    public bool shows_status { get { return false; } }

    void build () {
        root_box = new Gtk.Box (Gtk.Orientation.VERTICAL, 0);
        stack = new Gtk.Stack ();
        stack.vexpand = true;
        stack.transition_type = Gtk.StackTransitionType.CROSSFADE;

        switcher = new Gtk.StackSwitcher ();
        switcher.stack = stack;
        switcher.halign = Gtk.Align.CENTER;
        switcher.margin_top = 12;
        switcher.margin_bottom = 4;
        root_box.append (switcher);
        root_box.append (stack);

        var general_page = new Adw.PreferencesPage ();
        var network_page = new Adw.PreferencesPage ();
        var system_page = new Adw.PreferencesPage ();

        // Linux has its own reach: the guard holds this computer's own
        // traffic, and the system proxy is set in GNOME and KDE Plasma only.
        protect = switch_row (L.t ("Let nothing go past Flint"),
            L.t ("In TUN mode nothing leaves this computer past the tunnel, IPv6 included; traffic it forwards for containers and virtual machines is not covered. If the connection breaks, the internet stays off until it is back or you turn it off; in System Proxy mode, which works in GNOME and KDE Plasma, that holds for the apps that follow the system proxy. The local network always works."),
            (on) => apply.begin ("protect", on ? "on" : "off"));
        network_page.add (group ({ protect }));

        // The number is checked here, not clamped: a wrong one is said, not changed.
        port = field (null, 6, Gtk.InputPurpose.DIGITS, (value) => {
            var number = port_number (value);
            if (number == 0) {
                // The port in use stays, as on macOS.
                show_field (port, agent.s.view.port.to_string ());
                Ui.say.begin (L.t ("The setting was not changed"), L.t ("The local port is a whole number from 1024 to 65535."));
                return;
            }
            if (number != agent.s.view.port) {
                apply.begin ("port", number.to_string ());
            }
        });
        lan = switch_row (L.t ("Let the local network use it"), L.t ("Other devices at home can point at this computer's address and the port."),
            (on) => apply.begin ("lan", on ? "on" : "off"));
        auth = field (L.t ("user:password"), 18, Gtk.InputPurpose.FREE_FORM, (value) => {
            if (value != agent.s.view.auth) {
                apply.begin ("auth", value);
            }
        });
        auth_row = field_row (L.t ("Login for other devices"), L.t ("Empty asks for none. This computer is never asked."), auth.entry);
        network_page.add (group ({ field_row (L.t ("Local port"), L.t ("HTTP and SOCKS on 127.0.0.1"), port.entry), lan, auth_row }));

        dns = field (null, 24, Gtk.InputPurpose.URL, (value) => {
            if (value != agent.s.view.dns) {
                apply.begin ("dns", value);
            }
        });
        share = switch_row (L.t ("Share the tunnel"), null,
            (on) => apply.begin ("share", on ? "on" : "off"));
        network_page.add (group ({ field_row (L.t ("DNS in TUN mode"), L.t ("Resolves names for what goes through the tunnel."), dns.entry), share }));

        login = switch_row (L.t ("Launch at Login"), null, (on) => {
            agent.set_login.begin (on, (obj, res) => {
                var reply = agent.set_login.end (res);
                if (!reply.ok) {
                    Ui.say.begin (L.t ("The setting was not changed"), reply.error);
                }
                // What the host now holds, whichever way it went.
                update (false);
            });
        });
        auto_connect = switch_row (L.t ("Connect when Flint starts"), null,
            (on) => apply.begin ("autoConnect", on ? "on" : "off", true));
        // The desktop shows the icon of the desktop entry on Wayland and in
        // the dock, so the choice reaches the window on X11 and the about box.
        pirate = switch_row (L.t ("Captain Flint icon"), L.t ("Use the pirate icon in About Flint and for the window on X11."), (on) => {
            window.prefs.pirate_icon = on;
            window.prefs.save ();
            window.icon_name = app_icon (on);
        });
        general_page.add (group ({ login, auto_connect, pirate }));

        update_button = new Gtk.Button ();
        update_button.valign = Gtk.Align.CENTER;
        update_button.clicked.connect (update_clicked);
        update_row = new Adw.ActionRow ();
        update_row.use_markup = false;
        update_row.add_suffix (update_button);
        auto_update = switch_row (L.t ("Check for updates automatically"), L.t ("Once a day, on GitHub."), (on) => agent.set_auto_update (on));
        system_page.add (group ({ update_row, auto_update }));
        cores = new CoresGroup (agent);
        system_page.add (cores.group);
        system_page.add (telemetry_group ());

        var backup = group ({
            action_row (L.t ("Save a Backup…"), "document-save-symbolic", save_backup),
            action_row (L.t ("Restore from a Backup…"), "document-open-symbolic", restore_backup),
        });
        backup.title = L.t ("Backup");
        backup.description = L.t ("The backup holds the keys of your servers and the addresses of your subscriptions. Keep it where others cannot read it.");
        system_page.add (backup);

        install_helper = new Gtk.Button ();
        install_helper.valign = Gtk.Align.CENTER;
        install_helper.clicked.connect (() => {
            helper_working = true;
            show_helper ();
            agent.install_helper.begin ((obj, res) => helper_done (agent.install_helper.end (res), L.t ("The helper was not installed")));
        });
        remove_helper = new Gtk.Button.with_label (L.t ("Remove"));
        remove_helper.valign = Gtk.Align.CENTER;
        remove_helper.clicked.connect (() => {
            helper_working = true;
            show_helper ();
            agent.remove_helper.begin ((obj, res) => helper_done (agent.remove_helper.end (res), L.t ("The helper was not removed")));
        });
        var helper = new Adw.ActionRow ();
        helper.use_markup = false;
        helper.title = L.t ("System helper");
        helper.subtitle = L.t ("Runs TUN with administrator rights and stays on the computer when Flint is gone. Remove it from a computer you leave: turning TUN on installs it again.");
        helper.add_suffix (install_helper);
        helper.add_suffix (remove_helper);
        system_page.add (group ({ helper }));

        var license = action_row (L.t ("License"), "adw-external-link-symbolic", () => Ui.open_uri.begin (window, LICENSE));
        license.subtitle = L.t ("GNU GPL-3.0, without warranty. Powered by mihomo and Concord (GPL-3.0).");
        license.tooltip_text = L.t ("Source & License…");
        system_page.add (group ({ license, action_row (L.t ("About Flint"), "go-next-symbolic", about) }));

        stack.add_titled (general_page, "general", L.t ("General"));
        stack.add_titled (network_page, "network", L.t ("Network"));
        stack.add_titled (system_page, "system", L.t ("System"));
        var target = window.settings_tab;
        if (target != "general" && target != "network" && target != "system") {
            target = "general";
        }
        stack.visible_child_name = target;
        stack.notify["visible-child-name"].connect (on_tab_changed);
    }

    void on_tab_changed () {
        if (stack == null) {
            return;
        }
        commit_all ();
        window.settings_tab = stack.visible_child_name ?? "general";
    }

    static Adw.PreferencesGroup group (Gtk.Widget[] rows) {
        var g = new Adw.PreferencesGroup ();
        foreach (var r in rows) {
            g.add (r);
        }
        return g;
    }

    Adw.PreferencesGroup telemetry_group () {
        crash_reports = switch_row (L.t ("Send crash reports"),
            L.t ("When Flint, its core or its helper fails. Otherwise a crash stays on this computer and Flint offers to send it."),
            (on) => change_consent.begin (on, null));
        usage_stats = switch_row (L.t ("Send usage statistics"),
            L.t ("Short events such as a start or a connection, with fixed labels: no names, addresses or IDs."),
            (on) => change_consent.begin (null, on));

        var report = new Gtk.Button.with_label (L.t ("Report a Problem…"));
        report.clicked.connect (() => new ReportDialog (agent).present (window));
        delete_unsent = new Gtk.Button.with_label (L.t ("Delete Unsent"));
        delete_unsent.clicked.connect (() => clear_telemetry.begin ());
        what_is_sent = new Gtk.Button.with_label (L.t ("What Is Sent…"));
        what_is_sent.clicked.connect (() => {
            var state = agent.app.telemetry;
            if (state != null && state.privacy != "") {
                Ui.open_uri.begin (window, state.privacy);
            }
        });
        reports_actions = new Gtk.FlowBox ();
        reports_actions.selection_mode = Gtk.SelectionMode.NONE;
        // The row's width, not the buttons' natural one: given only that, the
        // box puts one button on a line, while the row was measured for one
        // line of them, and the buttons spill over the next group.
        reports_actions.halign = Gtk.Align.FILL;
        reports_actions.min_children_per_line = 1;
        reports_actions.max_children_per_line = 3;
        reports_actions.column_spacing = 6;
        reports_actions.row_spacing = 6;
        Gtk.Button[] buttons = { report, delete_unsent, what_is_sent };
        foreach (var button in buttons) {
            var child = new Gtk.FlowBoxChild ();
            child.focusable = false;
            child.halign = Gtk.Align.START;
            child.child = button;
            reports_actions.append (child);
        }

        reports_note = Ui.label ("", { "dim-label", "caption" });
        reports_note.wrap = true;
        var details = new Gtk.Box (Gtk.Orientation.VERTICAL, 4);
        details.margin_start = details.margin_end = 12;
        details.margin_top = details.margin_bottom = 10;
        details.append (Ui.label (L.t ("Reports and statistics")));
        details.append (reports_note);
        details.append (reports_actions);
        var reports = new Adw.PreferencesRow ();
        reports.title = L.t ("Reports and statistics");
        reports.activatable = false;
        reports.child = details;
        return group ({ crash_reports, usage_stats, reports });
    }

    void show_telemetry () {
        var state = agent.app.telemetry;
        var enabled = state != null && state.enabled;
        crash_reports.visible = usage_stats.visible = reports_actions.visible = enabled;
        crash_reports.active = enabled && state.crashes;
        usage_stats.active = enabled && state.stats;
        delete_unsent.sensitive = enabled && state.queued > 0 && !clearing_telemetry;
        what_is_sent.sensitive = enabled && state.privacy != "";
        if (!enabled) {
            reports_note.label = L.t ("This build sends nothing: only Flint's own builds send reports.");
        } else if (state.queued > 0) {
            reports_note.label = L.f ("Waiting to be sent: %d", state.queued);
        } else {
            reports_note.label = L.t ("Nothing is waiting to be sent.");
        }
    }

    async void change_consent (bool? crashes, bool? stats) {
        var reply = yield agent.consent (crashes, stats);
        if (!reply.ok) {
            if (root_box != null) {
                update (false);
            }
            Ui.toast (Markup.escape_text (reply.error));
        }
    }

    async void clear_telemetry () {
        clearing_telemetry = true;
        delete_unsent.sensitive = false;
        var reply = yield agent.ask ("clearTelemetry");
        clearing_telemetry = false;
        if (root_box != null) {
            update (false);
        }
        if (!reply.ok) {
            Ui.toast (Markup.escape_text (reply.error));
        }
    }

    delegate void Turned (bool on);

    /// A switch turned by the person, by a click or the keyboard; not when
    /// the page puts what the agent holds in it.
    Adw.SwitchRow switch_row (string title, string? subtitle, owned Turned turned) {
        var row = new Adw.SwitchRow ();
        row.use_markup = false;
        row.title = title;
        if (subtitle != null) {
            row.subtitle = subtitle;
        }
        row.notify["active"].connect (() => {
            if (!filling) {
                turned (row.active);
            }
        });
        return row;
    }

    /// A field is taken when Enter is pressed, the focus leaves it or the
    /// page is left: once for what was typed. What the engine then holds is
    /// put in it again.
    Field field (string? placeholder, int chars, Gtk.InputPurpose purpose, owned Take take) {
        var e = new Gtk.Entry ();
        e.valign = Gtk.Align.CENTER;
        // As wide as chars where there is room; a narrow window gives the
        // words of the row the room first.
        e.width_chars = int.max (6, chars / 2);
        e.max_width_chars = chars;
        e.input_purpose = purpose;
        if (placeholder != null) {
            e.placeholder_text = placeholder;
        }
        var f = new Field ();
        f.entry = e;
        f.take = (owned) take;
        e.changed.connect (() => {
            if (!filling) {
                f.edited = true;
            }
        });
        e.activate.connect (() => commit (f));
        var focus = new Gtk.EventControllerFocus ();
        focus.leave.connect (() => commit (f));
        e.add_controller (focus);
        return f;
    }

    void commit (Field f) {
        if (f.edited) {
            f.edited = false;
            f.take (f.entry.text.strip ());
        }
    }

    /// Puts what the engine holds in a field the person has not changed.
    void show_field (Field f, string value) {
        if (f.edited || f.entry.text == value) {
            return;
        }
        var was = filling;
        filling = true;
        f.entry.text = value;
        filling = was;
    }

    /// Sends a setting. What the engine refuses is said here, not in the
    /// banner, and the page shows again what the engine holds.
    async void apply (string op, string text, bool @do = false) {
        var r = new Request (op);
        r.text = text;
        var reply = @do ? yield agent.@do (r, true) : yield agent.change (r, true);
        if (!reply.ok) {
            update (false);
            yield Ui.say (L.t ("The setting was not changed"), reply.error);
        }
    }

    void commit_all () {
        commit (port);
        commit (auth);
        commit (dns);
    }

    /// Ctrl+W or another page: what was typed is not lost.
    public void hidden () {
        commit_all ();
    }

    /// One row: what it is, a note under it, and its field; a click on the
    /// row puts the cursor in the field.
    static Adw.ActionRow field_row (string title, string subtitle, Gtk.Entry entry) {
        var row = new Adw.ActionRow ();
        row.use_markup = false;
        row.title = title;
        row.subtitle = subtitle;
        row.add_suffix (entry);
        row.activatable_widget = entry;
        // Tab goes straight to the field, not to the row first.
        row.focusable = false;
        return row;
    }

    static Adw.ActionRow action_row (string title, string icon, owned Ui.Act act) {
        var row = new Adw.ActionRow ();
        row.use_markup = false;
        row.title = title;
        row.activatable = true;
        row.add_suffix (new Gtk.Image.from_icon_name (icon));
        row.activated.connect (() => act ());
        return row;
    }

    /// The port in a field, or 0 when it is not a whole number from 1024 to 65535.
    static int port_number (string text) {
        if (text.length == 0 || text.length > 5) {
            return 0;
        }
        for (int i = 0; i < text.length; i++) {
            if (!text[i].isdigit ()) {
                return 0;
            }
        }
        var n = int.parse (text);
        return n >= 1024 && n <= 65535 ? n : 0;
    }

    public void update (bool force) {
        var s = agent.s;
        filling = true;
        protect.active = s.view.protect;
        protect.sensitive = !s.busy;
        login.active = agent.app.login;
        auto_connect.active = s.view.auto_connect;
        pirate.active = window.prefs.pirate_icon;
        show_field (port, s.view.port.to_string ());
        port.entry.sensitive = !s.busy;
        lan.active = s.view.lan;
        lan.sensitive = !s.busy;
        show_field (auth, s.view.auth);
        // The login is asked only of devices on the network.
        auth_row.sensitive = s.view.lan && !s.busy;
        show_field (dns, s.view.dns);
        dns.entry.sensitive = !s.busy;
        share.active = s.view.share;
        share.sensitive = !s.busy;
        share.subtitle = s.share_note;
        show_update ();
        cores.update ();
        show_telemetry ();
        show_helper ();
        filling = false;
    }

    /// The version, what the last check found, and the one button that does
    /// the next thing: check, update, or open the release page. Packages are
    /// installed by the system's package manager, and the note says so.
    void show_update () {
        var app = agent.app;
        var u = app.update;
        var current = u != null ? u.current : app.version;
        update_row.title = current == "" ? "Flint" : "Flint " + current;
        var enabled = u != null && u.enabled;
        string note;
        if (!enabled) {
            note = L.t ("Updates come to copies installed from the GitHub releases.");
        } else if (u.installing) {
            note = L.t ("Downloading the update…");
        } else if (u.checking) {
            note = L.t ("Checking…");
        } else if (u.error != "") {
            note = u.error;
        } else if (u.latest != "") {
            note = u.can_install
                ? L.f ("Version %@ is out. Updating restarts Flint.", u.latest)
                : L.f ("Version %@ is out. Install it with your package manager.", u.latest);
        } else if (u.checked > 0) {
            note = L.t ("This is the latest version.");
        } else {
            note = L.t ("Not checked yet.");
        }
        update_row.subtitle = note;
        var offered = enabled && u.latest != "";
        // Built apart: a choice between owned and unowned strings in Vala
        // frees the one it took.
        string label;
        if (!offered) {
            label = L.t ("Check Now");
        } else if (u.can_install) {
            label = L.f ("Update to %@", u.latest);
        } else {
            label = L.t ("Download…");
        }
        update_button.label = label;
        update_button.sensitive = enabled && !u.checking && !u.installing;
        if (offered) {
            update_button.add_css_class ("suggested-action");
        } else {
            update_button.remove_css_class ("suggested-action");
        }
        auto_update.active = u != null && u.auto_update;
        auto_update.sensitive = enabled;
    }

    void update_clicked () {
        var u = agent.app.update;
        if (u == null) {
            return;
        }
        if (u.latest == "") {
            agent.check_update.begin ();
        } else if (u.can_install) {
            agent.install_update.begin ();
        } else if (u.page != "") {
            Ui.open_uri.begin (window, u.page);
        }
    }

    /// The helper is installed when it is missing, installed again when it is
    /// from another version or runs another core than the chosen one, and
    /// removed once it is there, an old one too. Removing waits until nothing
    /// runs and no guard holds.
    void show_helper () {
        var s = agent.s;
        var st = s.status;
        var stale = st.outdated || st.core_pending;
        install_helper.visible = !st.installed || stale;
        install_helper.label = stale ? L.t ("Update Helper…") : L.t ("Install Helper…");
        install_helper.sensitive = !helper_working && !s.busy;
        remove_helper.visible = st.installed;
        remove_helper.sensitive = !helper_working && !s.busy && !st.running && !st.blocked;
    }

    void helper_done (Reply reply, string not_done) {
        helper_working = false;
        show_helper ();
        if (!reply.ok) {
            Ui.say.begin (not_done, reply.error);
        }
    }

    /// The engine reads and writes the backup by its path, so a non-local file
    /// is refused with a word; null also when the dialog was dismissed.
    static string? local_path (File? file) {
        if (file == null) {
            return null;
        }
        var path = file.get_path ();
        if (path == null) {
            Ui.say.begin (L.t ("Choose a file on this computer."));
        }
        return path;
    }

    void save_backup () {
        var dialog = new Gtk.FileDialog ();
        dialog.title = L.t ("Save a Backup…").replace ("…", "");
        dialog.initial_name = "Flint backup.json";
        var json = Ui.file_filter ("JSON", { "*.json" }, "application/json");
        dialog.filters = Ui.file_filters ({ json }, false);
        dialog.default_filter = json;
        dialog.save.begin (window, null, (obj, res) => {
            string? path = null;
            try {
                path = local_path (dialog.save.end (res));
            } catch (Error e) {
                // Dismissed: nothing to say.
            }
            if (path == null) {
                return;
            }
            var r = new Request ("backupWrite");
            r.name = path;
            agent.@do.begin (r, true, (o, rs) => {
                var reply = agent.@do.end (rs);
                if (!reply.ok) {
                    Ui.say.begin (L.t ("The backup was not saved"), reply.error);
                }
            });
        });
    }

    void restore_backup () {
        var dialog = new Gtk.FileDialog ();
        dialog.title = L.t ("Restore from a Backup…").replace ("…", "");
        var json = Ui.file_filter ("JSON", { "*.json" }, "application/json");
        dialog.filters = Ui.file_filters ({ json });
        dialog.default_filter = json;
        dialog.open.begin (window, null, (obj, res) => {
            string? path = null;
            try {
                path = local_path (dialog.open.end (res));
            } catch (Error e) {
            }
            if (path != null) {
                restore_from.begin (path);
            }
        });
    }

    async void restore_from (string path) {
        if (!yield Ui.ask (L.t ("Restore from the backup?"),
                L.t ("Everything set up now — servers, subscriptions, policies, settings — is replaced by what the backup holds."),
                L.t ("Restore"), true)) {
            return;
        }
        var r = new Request ("backupRead");
        r.name = path;
        var reply = yield agent.@do (r, true);
        if (!reply.ok) {
            yield Ui.say (L.t ("The backup was not restored"), reply.error);
        }
    }

    void about () {
        var dialog = new Adw.AboutDialog ();
        dialog.application_name = "Flint";
        dialog.application_icon = app_icon (window.prefs.pirate_icon);
        dialog.version = agent.app.version;
        dialog.website = SOURCE;
        dialog.issue_url = SOURCE + "/issues";
        dialog.license_type = Gtk.License.GPL_3_0;
        dialog.add_legal_section ("mihomo", null, Gtk.License.GPL_3_0, null);
        dialog.add_legal_section ("Concord", null, Gtk.License.GPL_3_0, null);
        dialog.present (window);
    }
}
