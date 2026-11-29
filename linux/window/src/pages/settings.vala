// The settings page: protection, the local port and the network, what
// happens at start, updates, backups, the helper and the license, as
// SettingsPage.cs and SettingsWindow.swift lay them out, in the rows of
// libadwaita. There is no shortcut to connect: the host offers none on Linux
// (app.noHotKey), as Wayland gives one only through a portal.
namespace Flint.SettingsPage {
    public Page make (MainWindow window) {
        return new SettingsView (window);
    }
}

/// The icons of the app, built into the window: the about box and the window
/// find them even where the package has not put them in the icon theme.
namespace Flint.Icons {
    bool added;

    public void add () {
        var display = Gdk.Display.get_default ();
        if (added || display == null) {
            return;
        }
        added = true;
        Gtk.IconTheme.get_for_display (display).add_resource_path ("/io/github/oviron/flint/icons");
    }

    /// The icon of the app, or Captain Flint's when the person chose it.
    public unowned string app (bool pirate) {
        return pirate ? "io.github.oviron.flint-pirate" : "io.github.oviron.flint";
    }
}

public class Flint.SettingsView : Object, Flint.Page {
    const string LICENSE = "https://github.com/oviron/flint/blob/main/LICENSE";
    const string SOURCE = "https://github.com/oviron/flint";

    unowned MainWindow window;
    Agent agent { get { return window.agent; } }
    Adw.PreferencesPage page;
    Adw.SwitchRow protect;
    Adw.SwitchRow lan;
    Adw.SwitchRow login;
    Adw.SwitchRow auto_connect;
    Adw.SwitchRow pirate;
    Adw.SwitchRow auto_update;
    Gtk.Entry port;
    Gtk.Entry auth;
    Gtk.Entry dns;
    Adw.ActionRow auth_row;
    // A field is not written over while it is being typed in.
    Gtk.EventControllerFocus port_focus;
    Gtk.EventControllerFocus auth_focus;
    Gtk.EventControllerFocus dns_focus;
    Adw.ActionRow update_row;
    Gtk.Button update_button;
    Gtk.Button helper_button;
    bool filling;
    bool saying;
    bool helper_working;

    public SettingsView (MainWindow window) {
        this.window = window;
        Icons.add ();
        // The window's own icon, where the desktop takes it from the window
        // (X11); Wayland shows the one of the desktop entry.
        window.icon_name = Icons.app (window.prefs.pirate_icon);
        build ();
        var about_action = new SimpleAction ("about", null);
        about_action.activate.connect (about);
        window.add_action (about_action);
    }

    public string name { get { return "settings"; } }
    public Gtk.Widget view { get { return page; } }
    public string title { owned get { return L.t ("Settings"); } }
    // As on Windows, the settings are shown without the header of the state.
    public bool shows_status { get { return false; } }

    void build () {
        page = new Adw.PreferencesPage ();

        // Linux has its own reach: the guard holds this computer's own
        // traffic, and the system proxy is set in GNOME and KDE Plasma only.
        protect = switch_row (L.t ("Let nothing go past Flint"),
            L.t ("In TUN mode nothing leaves this computer past the tunnel, IPv6 included; traffic it forwards for containers and virtual machines is not covered. If the connection breaks, the internet stays off until it is back or you turn it off; in System Proxy mode, which works in GNOME and KDE Plasma, that holds for the apps that follow the system proxy. The local network always works."),
            (on) => {
                var r = new Request ("protect");
                r.text = on ? "on" : "off";
                agent.change.begin (r);
            });
        page.add (group ({ protect }));

        // The number is checked here, not clamped: a wrong one is said, not changed.
        port = field (null, 6, Gtk.InputPurpose.DIGITS);
        port_focus = commit (port, (value) => {
            var number = port_number (value);
            if (number == 0) {
                // The port in use stays, as on macOS.
                filling = true;
                port.text = agent.s.view.port.to_string ();
                filling = false;
                Ui.say.begin (L.t ("The setting was not changed"), L.t ("The local port is a whole number from 1024 to 65535."));
                return;
            }
            if (number != agent.s.view.port) {
                var r = new Request ("port");
                r.text = number.to_string ();
                agent.change.begin (r);
            }
        });
        lan = switch_row (L.t ("Let the local network use it"), L.t ("Other devices at home can point at this computer's address and the port."), (on) => {
            if (on != agent.s.view.lan) {
                var r = new Request ("lan");
                r.text = on ? "on" : "off";
                agent.change.begin (r);
            }
        });
        auth = field (L.t ("user:password"), 18, Gtk.InputPurpose.FREE_FORM);
        auth_focus = commit (auth, (value) => {
            if (value != agent.s.view.auth) {
                var r = new Request ("auth");
                r.text = value;
                agent.change.begin (r);
            }
        });
        auth_row = field_row (L.t ("Login for other devices"), L.t ("Empty asks for none. This computer is never asked."), auth);
        page.add (group ({ field_row (L.t ("Local port"), L.t ("HTTP and SOCKS on 127.0.0.1"), port), lan, auth_row }));

        dns = field (null, 24, Gtk.InputPurpose.URL);
        dns_focus = commit (dns, (value) => {
            if (value != agent.s.view.dns) {
                var r = new Request ("dns");
                r.text = value;
                agent.change.begin (r);
            }
        });
        page.add (group ({ field_row (L.t ("DNS in TUN mode"), L.t ("Resolves names for what goes through the tunnel."), dns) }));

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
        auto_connect = switch_row (L.t ("Connect when Flint starts"), null, (on) => {
            var r = new Request ("autoConnect");
            r.text = on ? "on" : "off";
            agent.@do.begin (r);
        });
        pirate = switch_row (L.t ("Captain Flint icon"), L.t ("Use the pirate icon for the app."), (on) => {
            window.prefs.pirate_icon = on;
            window.prefs.save ();
            window.icon_name = Icons.app (on);
        });
        page.add (group ({ login, auto_connect, pirate }));

        update_button = new Gtk.Button ();
        update_button.valign = Gtk.Align.CENTER;
        update_button.clicked.connect (update_clicked);
        update_row = new Adw.ActionRow ();
        update_row.use_markup = false;
        update_row.add_suffix (update_button);
        auto_update = switch_row (L.t ("Check for updates automatically"), L.t ("Once a day, on GitHub."), (on) => agent.set_auto_update (on));
        page.add (group ({ update_row, auto_update }));

        var backup = group ({
            action_row (L.t ("Save a Backup…"), "document-save-symbolic", save_backup),
            action_row (L.t ("Restore from a Backup…"), "document-open-symbolic", restore_backup),
        });
        backup.title = L.t ("Backup");
        backup.description = L.t ("The backup holds the keys of your servers and the addresses of your subscriptions. Keep it where others cannot read it.");
        page.add (backup);

        helper_button = new Gtk.Button ();
        helper_button.valign = Gtk.Align.CENTER;
        helper_button.clicked.connect (helper_clicked);
        var helper = new Adw.ActionRow ();
        helper.use_markup = false;
        helper.title = L.t ("System helper");
        helper.subtitle = L.t ("Runs TUN with administrator rights and stays on the computer when Flint is gone. Remove it from a computer you leave: turning TUN on installs it again.");
        helper.add_suffix (helper_button);
        page.add (group ({ helper }));

        var license = action_row (L.t ("License"), "adw-external-link-symbolic", () => open_uri (LICENSE));
        license.subtitle = L.t ("GNU GPL-3.0, without warranty. Powered by mihomo (GPL-3.0).");
        license.tooltip_text = L.t ("Source & License…");
        page.add (group ({ license, action_row (L.t ("About Flint"), "go-next-symbolic", about) }));
    }

    static Adw.PreferencesGroup group (Gtk.Widget[] rows) {
        var g = new Adw.PreferencesGroup ();
        foreach (var r in rows) {
            g.add (r);
        }
        return g;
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

    static Gtk.Entry field (string? placeholder, int chars, Gtk.InputPurpose purpose) {
        var e = new Gtk.Entry ();
        e.valign = Gtk.Align.CENTER;
        e.width_chars = chars;
        e.max_width_chars = chars;
        e.input_purpose = purpose;
        if (placeholder != null) {
            e.placeholder_text = placeholder;
        }
        return e;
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

    delegate void Act ();

    static Adw.ActionRow action_row (string title, string icon, owned Act act) {
        var row = new Adw.ActionRow ();
        row.use_markup = false;
        row.title = title;
        row.activatable = true;
        row.add_suffix (new Gtk.Image.from_icon_name (icon));
        row.activated.connect (() => act ());
        return row;
    }

    delegate void Take (string value);

    /// A field is taken when Enter is pressed or the focus leaves it: once for
    /// what was typed, whichever comes first. What the engine then says is put
    /// in the field again, and the next value typed is taken anew.
    Gtk.EventControllerFocus commit (Gtk.Entry entry, owned Take take) {
        string? sent = null;
        Act go = () => {
            var value = entry.text.strip ();
            if (value == sent) {
                return;
            }
            sent = value;
            take (value);
        };
        entry.activate.connect (() => go ());
        var focus = new Gtk.EventControllerFocus ();
        focus.leave.connect (() => go ());
        entry.add_controller (focus);
        entry.changed.connect (() => {
            if (filling) {
                sent = null;
            }
        });
        return focus;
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
        login.active = agent.app.login;
        auto_connect.active = s.view.auto_connect;
        pirate.active = window.prefs.pirate_icon;
        if (!port_focus.contains_focus) {
            port.text = s.view.port.to_string ();
        }
        lan.active = s.view.lan;
        if (!auth_focus.contains_focus) {
            auth.text = s.view.auth;
        }
        // The login is asked only of devices on the network.
        auth_row.sensitive = s.view.lan;
        if (!dns_focus.contains_focus) {
            dns.text = s.view.dns;
        }
        show_update ();
        show_helper ();
        filling = false;
        // A value the engine refused is said once, by the page; the banner
        // leaves it to the page.
        if (s.problem != "" && !saying) {
            problem (s.problem);
        }
    }

    void problem (string text) {
        saying = true;
        agent.dismiss ();
        Ui.say.begin (L.t ("The setting was not changed"), text, () => saying = false);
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
            open_uri (u.page);
        }
    }

    /// The button says what the helper needs: to be installed, to be
    /// installed again for this version, or, once it is there, to be removed.
    /// Removing waits until nothing runs and no guard holds.
    void show_helper () {
        var s = agent.s;
        var st = s.status;
        var present = st.installed && !st.outdated;
        helper_button.label = !st.installed ? L.t ("Install Helper…") : st.outdated ? L.t ("Update Helper…") : L.t ("Remove");
        helper_button.sensitive = !helper_working && !s.busy && (!present || (!st.running && !st.blocked));
    }

    void helper_clicked () {
        var st = agent.s.status;
        var removing = st.installed && !st.outdated;
        helper_working = true;
        show_helper ();
        if (removing) {
            agent.remove_helper.begin ((obj, res) => helper_done (agent.remove_helper.end (res), L.t ("The helper was not removed")));
        } else {
            agent.install_helper.begin ((obj, res) => helper_done (agent.install_helper.end (res), L.t ("The helper was not installed")));
        }
    }

    void helper_done (Reply reply, string not_done) {
        helper_working = false;
        show_helper ();
        if (!reply.ok) {
            Ui.say.begin (not_done, reply.error);
        }
    }

    static Gtk.FileFilter json_filter () {
        var json = new Gtk.FileFilter ();
        json.name = "JSON";
        json.add_pattern ("*.json");
        json.add_mime_type ("application/json");
        return json;
    }

    void save_backup () {
        var dialog = new Gtk.FileDialog ();
        dialog.title = L.t ("Save a Backup…");
        dialog.initial_name = "Flint backup.json";
        var filters = new ListStore (typeof (Gtk.FileFilter));
        var json = json_filter ();
        filters.append (json);
        dialog.filters = filters;
        dialog.default_filter = json;
        dialog.save.begin (window, null, (obj, res) => {
            string? path = null;
            try {
                var file = dialog.save.end (res);
                path = file != null ? file.get_path () : null;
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
        dialog.title = L.t ("Restore from a Backup…");
        var filters = new ListStore (typeof (Gtk.FileFilter));
        var json = json_filter ();
        filters.append (json);
        dialog.filters = filters;
        dialog.default_filter = json;
        dialog.open.begin (window, null, (obj, res) => {
            string? path = null;
            try {
                var file = dialog.open.end (res);
                path = file != null ? file.get_path () : null;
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

    void open_uri (string uri) {
        var launcher = new Gtk.UriLauncher (uri);
        launcher.launch.begin (window, null, (obj, res) => {
            try {
                launcher.launch.end (res);
            } catch (Error e) {
                // No browser to open it: the address is where people find it anyway.
            }
        });
    }

    void about () {
        var dialog = new Adw.AboutDialog ();
        dialog.application_name = "Flint";
        dialog.application_icon = Icons.app (window.prefs.pirate_icon);
        dialog.version = agent.app.version;
        dialog.website = SOURCE;
        dialog.issue_url = SOURCE + "/issues";
        dialog.license_type = Gtk.License.GPL_3_0;
        dialog.add_legal_section ("mihomo", null, Gtk.License.GPL_3_0, null);
        dialog.present (window);
    }
}
