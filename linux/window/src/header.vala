// What is true right now, the one button that changes it, and the choices
// people change most: the header above the pages, as Header.cs and
// HeaderView.swift draw it. What asks for attention is said in the banner
// under the header bar.
public class Flint.StatusHeader : Object {
    unowned MainWindow window;
    Agent agent { get { return window.agent; } }
    Adw.Banner banner;

    public Adw.BreakpointBin view;
    Gtk.Box card;
    Gtk.Box badge;
    Gtk.Image badge_icon;
    Gtk.Label headline;
    Gtk.Label test_mark;
    Gtk.Label detail;
    Gtk.Label exit_line;
    Gtk.Box traffic;
    TrafficGraph graph;
    Gtk.Label down_rate;
    Gtk.Label up_rate;
    Gtk.Spinner spinner;
    Gtk.Button button;
    Gtk.ToggleButton[] modes = {};
    const string[] MODE_NAMES = { "proxy", "system", "tun" };
    Gtk.DropDown policies;
    Gtk.StringList policy_titles;
    string[] policy_names = {};
    Gtk.Button address;
    Gtk.Label address_text;
    Gtk.Image address_icon;
    bool installing;
    bool copied;
    bool filling;
    string look = "";
    ulong banner_sig;
    uint copy_timer;

    public StatusHeader (MainWindow window, Adw.Banner banner) {
        this.window = window;
        this.banner = banner;

        badge_icon = new Gtk.Image ();
        badge_icon.pixel_size = 24;
        badge_icon.halign = badge_icon.valign = Gtk.Align.CENTER;
        badge = new Gtk.Box (Gtk.Orientation.VERTICAL, 0);
        badge.homogeneous = true;
        badge.add_css_class ("badge");
        badge.halign = badge.valign = Gtk.Align.CENTER;
        badge.append (badge_icon);

        headline = Ui.label ("", { "title-2" });
        // Cut short only where the window is too narrow for the word.
        headline.ellipsize = Pango.EllipsizeMode.END;
        test_mark = Ui.label (L.t ("Test environment"), { "caption-heading", "warning" });
        test_mark.valign = Gtk.Align.CENTER;
        var title_row = new Gtk.Box (Gtk.Orientation.HORIZONTAL, 10);
        title_row.append (headline);
        title_row.append (test_mark);
        detail = Ui.label ("", { "dim-label" });
        detail.ellipsize = Pango.EllipsizeMode.END;
        exit_line = Ui.label ("", { "dim-label" });
        exit_line.ellipsize = Pango.EllipsizeMode.END;
        var titles = new Gtk.Box (Gtk.Orientation.VERTICAL, 3);
        titles.valign = Gtk.Align.CENTER;
        titles.hexpand = true;
        titles.append (title_row);
        titles.append (detail);
        titles.append (exit_line);

        graph = new TrafficGraph ();
        down_rate = Ui.label ("", { "caption", "numeric", "dim-label" });
        up_rate = Ui.label ("", { "caption", "numeric", "dim-label" });
        var rates = new Gtk.Box (Gtk.Orientation.VERTICAL, 3);
        rates.valign = Gtk.Align.CENTER;
        rates.width_request = 84;
        rates.append (down_rate);
        rates.append (up_rate);
        traffic = new Gtk.Box (Gtk.Orientation.HORIZONTAL, 10);
        traffic.valign = Gtk.Align.CENTER;
        traffic.append (graph);
        traffic.append (rates);
        // Shown or not by the traffic; the slot is put away on a narrow header.
        var traffic_slot = new Adw.Bin ();
        traffic_slot.child = traffic;

        spinner = new Gtk.Spinner ();
        spinner.valign = Gtk.Align.CENTER;
        // No Enter shortcut: a stray key must not turn the connection on or off.
        button = new Gtk.Button ();
        button.add_css_class ("pill");
        button.valign = Gtk.Align.CENTER;
        button.clicked.connect (() => agent.toggle ());

        var top = new Gtk.Box (Gtk.Orientation.HORIZONTAL, 14);
        top.append (badge);
        top.append (titles);
        top.append (traffic_slot);
        top.append (spinner);
        top.append (button);

        // The modes as one segmented switch.
        var segments = new Gtk.Box (Gtk.Orientation.HORIZONTAL, 0);
        segments.add_css_class ("linked");
        segments.valign = Gtk.Align.CENTER;
        string[] titles_of_modes = { L.t ("Port Only"), L.t ("System Proxy"), L.t ("TUN") };
        string[] tips = {
            L.t ("Nothing changes in the system: only apps pointed at the local port use it."),
            L.t ("Apps that follow the system proxy setting go through the local port."),
            L.t ("Everything on this computer goes through the tunnel."),
        };
        for (int i = 0; i < 3; i++) {
            var b = new Gtk.ToggleButton.with_label (titles_of_modes[i]);
            b.tooltip_text = tips[i];
            if (i > 0) {
                b.group = modes[0];
            }
            var name = MODE_NAMES[i];
            b.toggled.connect (() => mode_toggled (b, name));
            modes += b;
            segments.append (b);
        }

        policy_titles = new Gtk.StringList (null);
        policies = new Gtk.DropDown (policy_titles, null);
        // The button is as wide as the name, up to a limit; the name is cut
        // short only when the window is too narrow for it, and never in the list.
        policies.factory = policy_factory (true);
        policies.list_factory = policy_factory (false);
        policies.tooltip_text = L.t ("Routing: which connections go through the server.");
        policies.valign = Gtk.Align.CENTER;
        policies.notify["selected"].connect (() => {
            var i = policies.selected;
            if (filling || i == Gtk.INVALID_LIST_POSITION || i >= policy_names.length) {
                return;
            }
            if (policy_names[i] != agent.s.view.policy) {
                agent.select_policy (policy_names[i]);
            }
        });

        address_text = Ui.label ("", { "numeric" });
        address_icon = new Gtk.Image.from_icon_name ("edit-copy-symbolic");
        var address_box = new Gtk.Box (Gtk.Orientation.HORIZONTAL, 6);
        address_box.append (address_text);
        address_box.append (address_icon);
        address = new Gtk.Button ();
        address.child = address_box;
        address.add_css_class ("flat");
        address.valign = Gtk.Align.CENTER;
        address.tooltip_text = L.t ("The local port for HTTP and SOCKS. Click to copy; change it in Settings.");
        address.clicked.connect (copy_address);

        var spacer = new Gtk.Box (Gtk.Orientation.HORIZONTAL, 0);
        spacer.hexpand = true;
        var rest = new Gtk.Box (Gtk.Orientation.HORIZONTAL, 10);
        rest.hexpand = true;
        rest.append (policies);
        rest.append (spacer);
        rest.append (address);
        var choices = new Gtk.Box (Gtk.Orientation.HORIZONTAL, 10);
        choices.append (segments);
        choices.append (rest);

        card = new Gtk.Box (Gtk.Orientation.VERTICAL, 14);
        card.add_css_class ("card");
        card.add_css_class ("status-card");
        card.append (top);
        card.append (choices);

        var frame = new Gtk.Box (Gtk.Orientation.VERTICAL, 0);
        frame.add_css_class ("status-header");
        frame.append (card);

        // A header narrower than the switches and the choices in one row,
        // in a narrow window or beside the sidebar, puts them in two and
        // leaves the graph out. The header measures itself, not the window:
        // the sidebar takes a part of it or none.
        view = new Adw.BreakpointBin ();
        view.width_request = 320;
        view.height_request = 120;
        view.child = frame;
        var narrow = new Adw.Breakpoint (Adw.BreakpointCondition.parse ("max-width: 720sp"));
        narrow.add_setter (choices, "orientation", Gtk.Orientation.VERTICAL);
        narrow.add_setter (traffic_slot, "visible", false);
        // The colour of the card says the state; the words need the room.
        narrow.add_setter (badge, "visible", false);
        narrow.add_setter (frame, "css-classes", new string[] { "status-header", "narrow" });
        view.add_breakpoint (narrow);

        banner_sig = banner.button_clicked.connect (notice_action);
    }

    public void close () {
        if (banner_sig != 0) {
            banner.disconnect (banner_sig);
            banner_sig = 0;
        }
        if (copy_timer != 0) {
            Source.remove (copy_timer);
            copy_timer = 0;
        }
    }

    static Gtk.ListItemFactory policy_factory (bool short) {
        var f = new Gtk.SignalListItemFactory ();
        f.setup.connect ((_, o) => {
            var label = new Gtk.Label ("");
            label.xalign = 0;
            if (short) {
                label.ellipsize = Pango.EllipsizeMode.END;
                label.max_width_chars = 40;
                label.width_chars = 8;
            }
            ((Gtk.ListItem) o).child = label;
        });
        f.bind.connect ((_, o) => {
            var li = (Gtk.ListItem) o;
            ((Gtk.Label) li.child).label = ((Gtk.StringObject) li.item).string;
        });
        return f;
    }

    void mode_toggled (Gtk.ToggleButton b, string name) {
        if (filling) {
            return;
        }
        if (!b.active) {
            return;
        }
        update ();
        // The tunnel installs the helper first; declined, the mode stays and
        // the switches are drawn again.
        agent.set_mode.begin (name, (obj, res) => {
            agent.set_mode.end (res);
            update ();
        });
    }

    /// The state as a word the style sheet knows: on, warn, blocked or off.
    string look_of (Snapshot s) {
        var st = s.status;
        if (s.helper_ready && st.blocked) {
            return "blocked";
        }
        if (!s.helper_ready || (st.running && !st.captured)) {
            return "warn";
        }
        return st.running ? "on" : "off";
    }

    public void update (bool shown = true) {
        var s = agent.s;
        if (!shown) {
            update_notice (s);
            return;
        }
        var st = s.status;
        filling = true;

        var next = look_of (s);
        if (next != look) {
            if (look != "") {
                card.remove_css_class (look);
                badge.remove_css_class (look);
            }
            look = next;
            card.add_css_class (look);
            badge.add_css_class (look);
            badge_icon.icon_name = look == "on" ? "security-high-symbolic" : look == "blocked" ? "security-low-symbolic" : look == "warn" ? "dialog-warning-symbolic" : "security-medium-symbolic";
        }
        test_mark.visible = s.test;
        headline.label = st.headline (s.helper_ready);

        // While on, say what runs; while off, say what would.
        var selected = s.selected_server ();
        var server = st.running ? st.server : (selected != null ? selected.name : "");
        if (st.blocked) {
            if (st.mode == "system") {
                detail.label = st.server == "" ? L.t ("The core stopped") : L.f ("The connection through %@ stopped", st.server);
            } else {
                detail.label = st.server == "" ? L.t ("The tunnel is down") : L.f ("The tunnel through %@ is down", st.server);
            }
        } else if (server == "") {
            detail.label = L.t ("Choose a server to connect");
        } else {
            string[] parts = { server };
            var since = st.running && st.captured && st.since > 0 ? Fmt.moment (st.since) : null;
            if (since != null) {
                parts += L.f ("since %@", since);
            }
            if (st.running && st.guard == "full") {
                parts += L.t ("protected");
            }
            if (st.running && st.share && st.share_targets.length > 0 && st.share_problem == "") {
                parts += L.t ("shared");
            }
            detail.label = string.joinv ("  ·  ", parts);
        }

        // Where the server lets traffic out, once that is known.
        if (st.running && s.exit != null) {
            var e = s.exit;
            exit_line.label = e.country != "" ? Fmt.flag (e.country) + "  " + Fmt.country (e.country) + "  ·  " + e.ip : e.ip;
            exit_line.visible = true;
        } else {
            exit_line.visible = false;
        }

        // While on, the switches show what runs; while off, what would.
        var mode = st.running && st.mode != "" ? st.mode : s.view.mode;
        for (int i = 0; i < 3; i++) {
            modes[i].active = MODE_NAMES[i] == mode;
            modes[i].sensitive = !s.busy;
        }

        var policy = st.running && st.policy != "" ? st.policy : s.view.policy;
        string[] names = {};
        foreach (var p in s.view.policies) {
            names += p.name;
        }
        if (string.joinv ("\n", names) != string.joinv ("\n", policy_names)) {
            policy_names = names;
            string[] titles = {};
            foreach (var p in s.view.policies) {
                titles += Fmt.policy_title (p.name);
            }
            policy_titles.splice (0, policy_titles.get_n_items (), titles);
        }
        uint index = Gtk.INVALID_LIST_POSITION;
        for (uint i = 0; i < policy_names.length; i++) {
            if (policy_names[i] == policy) {
                index = i;
            }
        }
        policies.selected = index;
        policies.sensitive = !s.busy;

        if (!copied) {
            // Open to the network, the port is reached by this computer's
            // address there; what runs says so itself, the setting is for when
            // nothing does.
            var open = st.running ? st.lan : s.view.lan;
            var host = open ? (Fmt.lan_address () ?? "127.0.0.1") : "127.0.0.1";
            address_text.label = "%s:%d".printf (host, st.running && st.port > 0 ? st.port : s.view.port);
        }

        button.label = st.running ? L.t ("Disconnect") : st.blocked ? L.t ("Connect Again") : L.t ("Connect");
        button.sensitive = s.helper_ready && !s.busy && (st.running || selected != null);
        // Turning on is the thing to do here; turning off is not.
        if (button.sensitive && !st.running) {
            button.add_css_class ("suggested-action");
        } else {
            button.remove_css_class ("suggested-action");
        }
        spinner.spinning = s.busy || installing;
        spinner.visible = spinner.spinning;

        update_notice (s);
        filling = false;
        update_traffic (s);
    }

    void update_notice (Snapshot s) {
        var st = s.status;
        string text = "";
        string action = "";
        bool enabled = true;
        string tip = "";
        if (!s.helper_ready && !st.installed) {
            text = L.t ("To capture the traffic of this computer, Flint needs a system helper. Installing it asks for administrator rights once.");
            action = L.t ("Install Helper…");
            enabled = !installing;
        } else if (!s.helper_ready && st.outdated) {
            text = L.t ("The system helper is from another version of Flint and has to be installed again. A tunnel that is on will stop for a moment.");
            action = L.t ("Update Helper…");
            enabled = !installing;
        } else if (!s.helper_ready && st.core_pending) {
            // The helper is of this version but runs a core the person no
            // longer chose: installing it again hands it the chosen one.
            text = L.t ("The system helper runs another core than the chosen one and has to be installed again.");
            action = L.t ("Update Helper…");
            enabled = !installing;
        } else if (st.blocked) {
            text = st.mode == "system"
                ? L.t ("The system still points at Flint, so apps that follow the system proxy are offline until it is back. They do not go out directly.")
                : L.t ("Protection lets nothing out past the tunnel, so the internet is off until the tunnel is back. The local network works.");
            action = L.t ("Unblock");
            enabled = !s.busy;
        } else if (s.problem != "") {
            text = s.problem;
            action = L.t ("Dismiss");
        } else if (st.running && st.guard_problem != "") {
            text = L.t ("Protection did not turn on: traffic can leave past the tunnel.");
            tip = st.guard_problem;
        }
        banner.title = Markup.escape_text (text);
        banner.button_label = action != "" ? action : null;
        banner.tooltip_text = tip != "" ? tip : null;
        banner.revealed = text != "";
        // The banner has no state of its own for its button: while the
        // helper installs, the click is ignored.
        banner_enabled = enabled;
    }

    bool banner_enabled = true;

    void update_traffic (Snapshot s) {
        if (s.stats == null || !s.status.running) {
            traffic.visible = false;
            return;
        }
        traffic.visible = true;
        graph.draw_history (s.history_down, s.history_up, look);
        down_rate.label = "↓ " + Fmt.rate (s.stats.down);
        up_rate.label = "↑ " + Fmt.rate (s.stats.up);
        traffic.tooltip_text = L.f ("Since the tunnel came up: %@ down, %@ up", Fmt.amount (s.stats.down_total), Fmt.amount (s.stats.up_total));
    }

    /// Puts the address of the local port on the clipboard, and says so for a moment.
    void copy_address () {
        if (copied) {
            return;
        }
        Ui.copy (address_text.label, false);
        copied = true;
        address_text.label = L.t ("Copied");
        address_icon.icon_name = "object-select-symbolic";
        copy_timer = Timeout.add (1200, () => {
            copy_timer = 0;
            copied = false;
            address_icon.icon_name = "edit-copy-symbolic";
            update (view.visible);
            return Source.REMOVE;
        });
    }

    void notice_action () {
        var s = agent.s;
        if (!banner_enabled) {
            return;
        }
        if (s.helper_ready) {
            // Blocked: the button takes the guard off. Otherwise it hides a message.
            if (s.status.blocked) {
                agent.turn_off ();
            } else {
                agent.dismiss ();
            }
            return;
        }
        installing = true;
        update ();
        agent.install_helper.begin ((obj, res) => {
            var reply = agent.install_helper.end (res);
            installing = false;
            update ();
            if (!reply.ok) {
                Ui.say.begin (L.t ("The helper was not installed"), reply.error);
            }
        });
    }
}

/// The last minute of traffic as a small curve: what came down is the filled
/// shape, what went up is the line over it.
public class Flint.TrafficGraph : Gtk.DrawingArea {
    const int HISTORY = 60;
    int64[] down = {};
    int64[] up = {};
    string look = "";

    public TrafficGraph () {
        content_width = 110;
        content_height = 34;
        valign = Gtk.Align.CENTER;
        add_css_class ("traffic-graph");
        set_draw_func (draw);
    }

    public void draw_history (GenericArray<int64?> downs, GenericArray<int64?> ups, string look) {
        down = {};
        up = {};
        for (int i = 0; i < downs.length && i < ups.length; i++) {
            down += downs[i];
            up += ups[i];
        }
        if (look != this.look) {
            if (this.look != "") {
                remove_css_class (this.look);
            }
            this.look = look;
            add_css_class (look);
        }
        queue_draw ();
    }

    void draw (Gtk.DrawingArea area, Cairo.Context cr, int w, int h) {
        var c = get_color ();
        // The ground line.
        cr.set_source_rgba (c.red, c.green, c.blue, c.alpha * 0.25);
        cr.set_line_width (1);
        cr.move_to (1, h - 1.5);
        cr.line_to (w - 1, h - 1.5);
        cr.stroke ();
        if (down.length < 2) {
            return;
        }
        // The scale never drops under a few kilobytes: an idle line lies flat.
        double peak = 8 << 10;
        for (int i = 0; i < down.length; i++) {
            peak = double.max (peak, double.max (down[i], up[i]));
        }
        double left = 1, right = w - 1, bottom = h - 2, height = h - 4;
        double step = (right - left) / (HISTORY - 1);
        double start = right - step * (down.length - 1);

        cr.set_line_join (Cairo.LineJoin.ROUND);
        cr.move_to (start, bottom);
        for (int i = 0; i < down.length; i++) {
            cr.line_to (start + step * i, bottom - height * down[i] / peak);
        }
        cr.line_to (right, bottom);
        cr.close_path ();
        var fill = new Cairo.Pattern.linear (0, 0, 0, h);
        fill.add_color_stop_rgba (0, c.red, c.green, c.blue, 0.30);
        fill.add_color_stop_rgba (1, c.red, c.green, c.blue, 0.02);
        cr.set_source (fill);
        cr.fill ();

        cr.set_line_width (1.5);
        cr.set_source_rgba (c.red, c.green, c.blue, 0.9);
        for (int i = 0; i < down.length; i++) {
            var y = bottom - height * down[i] / peak;
            if (i == 0) {
                cr.move_to (start, y);
            } else {
                cr.line_to (start + step * i, y);
            }
        }
        cr.stroke ();

        cr.set_line_width (1);
        cr.set_source_rgba (c.red, c.green, c.blue, 0.45);
        for (int i = 0; i < up.length; i++) {
            var y = bottom - height * up[i] / peak;
            if (i == 0) {
                cr.move_to (start, y);
            } else {
                cr.line_to (start + step * i, y);
            }
        }
        cr.stroke ();
    }
}
