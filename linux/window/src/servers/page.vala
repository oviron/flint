// The servers: one list, filled by importing, pasting or dropping links, as
// ServersPage.cs and ServersView.swift draw it.
public class Flint.ServersPage : Object, Flint.Page {
    unowned MainWindow window;
    public Agent agent { get { return window.agent; } }
    public Importer importer;
    public Subscriptions subscriptions;

    Gtk.Box root;
    Adw.BreakpointBin bin;
    Gtk.ScrolledWindow tab_scroll;
    Gtk.Box tabs;
    string[] tab_groups = {};
    bool filling_tabs;
    Gtk.Stack stack;
    Gtk.ScrolledWindow scroller;
    Gtk.ListView list;
    ListStore store;
    Gtk.MultiSelection selection;
    Adw.StatusPage empty;
    Gtk.Button empty_button;
    Gtk.PopoverMenu? menu;
    Gtk.Box tool_box;
    SimpleActionGroup row_actions;
    // The rows a menu acts on, and the group under a heading's menu.
    Server[] menu_rows = {};
    string menu_group = "";

    string query = "";
    string key = "";
    HashTable<string, Delay> delays = new HashTable<string, Delay> (str_hash, str_equal);
    string updating = "";
    Server[] shown_servers = {};
    bool fixing;
    uint scroll_gen;

    public string name { get { return "servers"; } }
    public Gtk.Widget view { get { return bin; } }
    /// The page is too narrow for the column of protocols.
    public bool compact { get; set; }
    public string title { owned get { return L.t ("Servers"); } }
    public string subtitle {
        owned get {
            var n = agent.s.view.servers.length;
            return n == 0 ? "" : L.n ("%d servers", n);
        }
    }
    public Gtk.Widget? tools { get { return tool_box; } }
    public bool searchable { get { return true; } }

    public string order {
        get { return window.prefs.server_order; }
        set {
            window.prefs.server_order = value;
            update (true);
        }
    }

    string tab {
        get { return window.prefs.server_tab; }
        set { window.prefs.server_tab = value; }
    }

    public ServersPage (MainWindow window) {
        this.window = window;
        importer = new Importer (this);
        subscriptions = new Subscriptions (this);

        // A tab per group once there are two.
        tabs = new Gtk.Box (Gtk.Orientation.HORIZONTAL, 0);
        tabs.add_css_class ("linked");
        tabs.halign = Gtk.Align.CENTER;
        tab_scroll = new Gtk.ScrolledWindow ();
        tab_scroll.vscrollbar_policy = Gtk.PolicyType.NEVER;
        tab_scroll.hscrollbar_policy = Gtk.PolicyType.AUTOMATIC;
        tab_scroll.propagate_natural_width = true;
        tab_scroll.halign = Gtk.Align.CENTER;
        tab_scroll.child = tabs;
        tab_scroll.add_css_class ("server-tabs");
        tab_scroll.update_property (Gtk.AccessibleProperty.LABEL, L.t ("Server Groups"), -1);

        store = new ListStore (typeof (ServerItem));
        selection = new Gtk.MultiSelection (store);
        selection.selection_changed.connect (() => {
            if (fixing) {
                return;
            }
            // Headings are not chosen, also by Select All.
            fixing = true;
            for (uint i = 0; i < store.get_n_items (); i++) {
                var item = (ServerItem) store.get_item (i);
                if (item.is_heading && selection.is_selected (i)) {
                    selection.unselect_item (i);
                }
            }
            fixing = false;
        });
        var factory = new Gtk.SignalListItemFactory ();
        factory.setup.connect ((f, o) => {
            var li = (Gtk.ListItem) o;
            li.child = new ServerRow (this);
        });
        factory.bind.connect ((f, o) => {
            var li = (Gtk.ListItem) o;
            ((ServerRow) li.child).bind ((ServerItem) li.item, li);
        });
        factory.unbind.connect ((f, o) => {
            var li = (Gtk.ListItem) o;
            ((ServerRow) li.child).unbind ();
        });
        list = new Gtk.ListView (selection, factory);
        list.add_css_class ("server-list");
        list.add_css_class ("navigation-sidebar");
        list.update_property (Gtk.AccessibleProperty.LABEL, L.t ("Servers"), -1);
        // A double click or Enter is the whole wish: this server, now.
        list.activate.connect ((position) => {
            var item = (ServerItem) store.get_item (position);
            if (item != null && !item.is_heading) {
                connect_to (item.server);
            }
        });
        var keys = new Gtk.EventControllerKey ();
        // Before the rows: they would pass the key on to the list's own bindings.
        keys.propagation_phase = Gtk.PropagationPhase.CAPTURE;
        keys.key_pressed.connect ((keyval, code, state) => {
            if (keyval == Gdk.Key.Delete || keyval == Gdk.Key.KP_Delete) {
                delete_rows (null);
                return true;
            }
            if (keyval == Gdk.Key.Menu || (keyval == Gdk.Key.F10 && (state & Gdk.ModifierType.SHIFT_MASK) != 0)) {
                var chosen = selected ();
                if (chosen.length > 0) {
                    open_menu (list, new ServerItem.row (chosen[0]), 24, 36);
                }
                return true;
            }
            return false;
        });
        list.add_controller (keys);

        scroller = new Gtk.ScrolledWindow ();
        scroller.add_css_class ("undershoot-top");
        scroller.hscrollbar_policy = Gtk.PolicyType.NEVER;
        scroller.vexpand = true;
        scroller.child = list;

        empty_button = new Gtk.Button.with_label (L.t ("Import from Clipboard"));
        empty_button.add_css_class ("pill");
        empty_button.add_css_class ("suggested-action");
        empty_button.halign = Gtk.Align.CENTER;
        empty_button.clicked.connect (() => importer.from_clipboard ());
        empty = new Adw.StatusPage ();
        empty.vexpand = true;

        stack = new Gtk.Stack ();
        stack.vexpand = true;
        stack.add_named (scroller, "list");
        stack.add_named (empty, "empty");

        root = new Gtk.Box (Gtk.Orientation.VERTICAL, 0);
        root.add_css_class ("servers-page");
        root.append (tab_scroll);
        root.append (stack);
        importer.accept_drops (root);
        bin = new Adw.BreakpointBin ();
        bin.width_request = 320;
        bin.height_request = 200;
        bin.child = root;
        var narrow = new Adw.Breakpoint (Adw.BreakpointCondition.parse ("max-width: 500sp"));
        // Methods, not closures or setters: they would hold the page.
        narrow.apply.connect (narrow_on);
        narrow.unapply.connect (narrow_off);
        bin.add_breakpoint (narrow);

        add_row_actions ();
        make_tools ();
        add_window_actions ();
    }

    public void close () {
        scroll_gen++;
        if (menu != null) {
            menu.unparent ();
            menu = null;
        }
        root = null;
        bin = null;
        tab_scroll = null;
        tabs = null;
        stack = null;
        scroller = null;
        list = null;
        store = null;
        selection = null;
        empty = null;
        empty_button = null;
        tool_box = null;
        row_actions = null;
    }

    void narrow_on () {
        compact = true;
    }

    void narrow_off () {
        compact = false;
    }

    /// The order, the measurement and what adds servers, in the header bar.
    void make_tools () {
        var orders = new Menu ();
        orders.append (L.t ("As Added"), "win.server-order::added");
        orders.append (L.t ("By Name"), "win.server-order::name");
        orders.append (L.t ("By Latency"), "win.server-order::latency");
        var order_button = new Gtk.MenuButton ();
        order_button.icon_name = "view-sort-descending-symbolic";
        order_button.menu_model = orders;
        order_button.tooltip_text = L.t ("Order");

        var measure = new Gtk.Button.from_icon_name ("power-profile-performance-symbolic");
        measure.tooltip_text = L.t ("Test Latency");
        measure.action_name = "win.measure";

        var add = new Menu ();
        var imports = new Menu ();
        imports.append (L.t ("Import from Clipboard"), "win.import-clipboard");
        imports.append (L.t ("Import from File…"), "win.import-file");
        add.append_section (null, imports);
        var subs = new Menu ();
        subs.append (L.t ("Add a Subscription…"), "win.add-subscription");
        subs.append (L.t ("Update Subscriptions"), "win.update-subscriptions");
        add.append_section (null, subs);
        var add_button = new Gtk.MenuButton ();
        add_button.icon_name = "list-add-symbolic";
        add_button.menu_model = add;
        add_button.tooltip_text = L.t ("Add servers");

        tool_box = new Gtk.Box (Gtk.Orientation.HORIZONTAL, 6);
        tool_box.append (order_button);
        tool_box.append (measure);
        tool_box.append (add_button);
    }

    /// The keys of the macOS menus, with Ctrl for Command. They work from
    /// any page and bring this one to the front.
    void add_window_actions () {
        add_action ("import-clipboard", { "<Control><Shift>v" }, () => {
            window.show_page ("servers");
            importer.from_clipboard ();
        });
        add_action ("import-file", { "<Control>o" }, () => {
            window.show_page ("servers");
            importer.from_file ();
        });
        add_action ("add-subscription", {}, () => {
            window.show_page ("servers");
            subscriptions.add (null);
        });
        add_action ("update-subscriptions", { "<Control>r" }, () => agent.update_all ());
        add_action ("measure", { "<Control>t" }, () => {
            window.show_page ("servers");
            measure_all ();
        });
        var order_action = new SimpleAction.stateful ("server-order", VariantType.STRING, new Variant.string (order));
        order_action.activate.connect ((a, v) => {
            a.set_state (v);
            order = v.get_string ();
        });
        window.add_action (order_action);
    }

    void add_action (string name, string[] accels, owned Ui.Act act) {
        var a = new SimpleAction (name, null);
        a.activate.connect (() => {
            // The focus leaves the menu first: a dialog gives it back, when
            // it closes, to where it was, and in a closed menu the keys of
            // the window would reach nothing.
            if (menu != null) {
                menu.popdown ();
            }
            list.grab_focus ();
            act ();
        });
        window.add_keyed (a, accels);
    }

    /// What the menus of the rows do.
    void add_row_actions () {
        row_actions = new SimpleActionGroup ();
        row_action ("use", () => {
            if (menu_rows.length > 0) {
                agent.select_server (menu_rows[0].id);
            }
        });
        row_action ("measure", () => agent.measure (ids (menu_rows)));
        row_action ("copy-link", () => with_link (menu_rows, (v, link) => {
            Ui.copy (link, true);
            Ui.toast (L.t ("Copied"));
        }));
        row_action ("qr", () => with_link (menu_rows, (v, link) => Qr.show.begin (v.name, link)));
        row_action ("move-group", () => move_to_group (menu_rows));
        row_action ("delete", () => delete_rows (menu_rows));
        row_action ("sub-update", () => subscriptions.update (menu_group));
        row_action ("sub-settings", () => subscriptions.edit (menu_group));
        row_action ("sub-delete", () => subscriptions.remove (menu_group));
        root.insert_action_group ("row", row_actions);
    }

    void row_action (string name, owned Ui.Act act) {
        var a = new SimpleAction (name, null);
        a.activate.connect (() => {
            // The focus leaves the menu first: a dialog gives it back, when
            // it closes, to where it was, and in a closed menu the keys of
            // the window would reach nothing.
            if (menu != null) {
                menu.popdown ();
            }
            list.grab_focus ();
            act ();
        });
        row_actions.add_action (a);
    }

    void enable (string name, bool on) {
        ((SimpleAction) row_actions.lookup_action (name)).set_enabled (on);
    }

    /// Opens the menu of a row where it was clicked or by keyboard.
    public void open_menu (Gtk.Widget anchor, ServerItem item, double x, double y) {
        var m = new Menu ();
        if (item.is_heading) {
            if (agent.s.view.subscription (item.group) == null) {
                return;
            }
            menu_group = item.group;
            var top = new Menu ();
            top.append (L.t ("Update Subscription"), "row.sub-update");
            top.append (L.t ("Subscription Settings…"), "row.sub-settings");
            m.append_section (null, top);
            var bottom = new Menu ();
            bottom.append (L.t ("Delete Subscription…"), "row.sub-delete");
            m.append_section (null, bottom);
        } else {
            menu_rows = action_rows (item.server);
            var can_move = all_manual (menu_rows);
            enable ("use", menu_rows.length == 1);
            enable ("measure", menu_rows.length > 0);
            enable ("copy-link", menu_rows.length == 1);
            enable ("qr", menu_rows.length == 1);
            enable ("move-group", can_move);
            enable ("delete", menu_rows.length > 0);
            var top = new Menu ();
            top.append (L.t ("Use This Server"), "row.use");
            top.append (L.t ("Test Latency"), "row.measure");
            m.append_section (null, top);
            var middle = new Menu ();
            middle.append (L.t ("Copy Link"), "row.copy-link");
            if (Qr.available) {
                middle.append (L.t ("Show QR Code…"), "row.qr");
            }
            if (can_move) {
                middle.append (L.t ("Move to Group…"), "row.move-group");
            }
            m.append_section (null, middle);
            var bottom = new Menu ();
            bottom.append (L.t ("Delete"), "row.delete");
            m.append_section (null, bottom);
        }
        Ui.popup_menu (ref menu, root, anchor, x, y, m, list);
    }

    static string[] ids (Server[] rows) {
        string[] out = {};
        foreach (var v in rows) {
            out += v.id;
        }
        return out;
    }

    public void search (string text) {
        if (text != query) {
            query = text;
            update (true);
        }
    }

    public void toggle_group (string group) {
        if (query.strip () != "") {
            return;
        }
        window.prefs.toggle_collapsed (group);
        update (false);
    }

    public void update (bool force) {
        var s = agent.s;
        var all = s.view.servers;
        var needle = query.strip ().casefold ();
        var sb = new StringBuilder ();
        sb.append_printf ("%s|%s|%s|%s|%s|%s|%s|", s.loaded.to_string (), needle, order, tab, s.view.selected, L.current (), window.prefs.collapsed_key ());
        foreach (var v in all) {
            sb.append (v.id).append (v.name).append (v.group).append (v.protocol).append (v.country).append_c (';');
        }
        foreach (var sub in s.view.subscriptions) {
            sb.append_printf ("%s%lld%lld%lld%lld%s;", sub.name, sub.updated, sub.used, sub.total, sub.expire, sub.problem);
        }
        // The order by latency moves rows as results come; other orders do not.
        if (order == "latency") {
            s.delays.foreach ((id, d) => sb.append_printf ("%s%s%d;", id, d.state, d.ms));
        }
        var next = sb.str;
        if (!force && next == key) {
            // The same rows: only the measurements and the headings change in place.
            refresh ();
            return;
        }
        key = next;

        var chosen = new GenericSet<string> (str_hash, str_equal);
        foreach (var v in selected ()) {
            chosen.add (v.id);
        }
        var shown = new GenericArray<Server> ();
        foreach (var v in all) {
            if (needle == "" || (v.name + " " + v.protocol + " " + v.group).casefold ().contains (needle)) {
                shown.add (v);
            }
        }
        if (order == "name") {
            sort_by_name (shown);
        } else if (order == "latency") {
            sort_by_latency (shown, s.delays);
        }

        // Groups get headings once there is more than one, or one is a
        // subscription: its heading says when it was read and reads it again.
        string[] subscribed = {};
        foreach (var sub in s.view.subscriptions) {
            subscribed += sub.name;
        }
        string[] own = {};
        foreach (var v in all) {
            if (!(v.group in own) && !(v.group in subscribed)) {
                own += v.group;
            }
        }
        string[] groups = own;
        foreach (var g in subscribed) {
            groups += g;
        }
        update_tabs (groups);
        var current = tab in tab_groups ? tab : "";

        var rows = new GenericArray<ServerItem> ();
        if (current != "") {
            var members = members_of (shown, current);
            if (current in subscribed && (needle == "" || members.length > 0)) {
                rows.add (new ServerItem.heading (current));
            }
            foreach (var v in members) {
                rows.add (new ServerItem.row (v));
            }
        } else if (groups.length > 1 || subscribed.length > 0) {
            foreach (var g in groups) {
                var members = members_of (shown, g);
                if (members.length == 0 && (needle != "" || !(g in subscribed))) {
                    continue;
                }
                var collapsed = needle == "" && window.prefs.is_collapsed (g);
                rows.add (new ServerItem.heading (g, true, collapsed, collapsed ? members.length : 0));
                if (!collapsed) {
                    foreach (var v in members) {
                        rows.add (new ServerItem.row (v));
                    }
                }
            }
        } else {
            foreach (var v in shown) {
                rows.add (new ServerItem.row (v));
            }
        }
        shown_servers = {};
        foreach (var item in rows) {
            if (!item.is_heading) {
                shown_servers += item.server;
            }
        }
        remember_delays (s);

        // The list keeps where it was scrolled to and what was chosen.
        var offset = scroller.vadjustment.value;
        fixing = true;
        store.splice (0, store.get_n_items (), (Object[]) rows.data);
        var picked = new Gtk.Bitset.empty ();
        for (uint i = 0; i < rows.length; i++) {
            if (!rows[i].is_heading && chosen.contains (rows[i].server.id)) {
                picked.add (i);
            }
        }
        selection.set_selection (picked, new Gtk.Bitset.range (0, rows.length));
        fixing = false;
        var gen = ++scroll_gen;
        if (offset > 0) {
            Idle.add (() => {
                if (gen == scroll_gen && scroller != null) {
                    scroller.vadjustment.value = offset;
                }
                return Source.REMOVE;
            });
        }

        if (!s.loaded) {
            stack.visible_child_name = "list";
        } else if (all.length == 0 && s.view.subscriptions.length == 0) {
            // A subscription left without servers keeps its heading, to be
            // updated or deleted from there.
            Ui.show_empty (empty, stack, "network-server-symbolic", L.t ("No servers yet"),
                L.t ("Copy a server link in Throne and paste it here, or drop a file with links onto this window."), empty_button);
        } else if (rows.length == 0) {
            Ui.show_empty (empty, stack, "system-search-symbolic", L.t ("Nothing matches the search"));
        } else {
            stack.visible_child_name = "list";
        }
    }

    static Server[] members_of (GenericArray<Server> shown, string group) {
        Server[] out = {};
        foreach (var v in shown) {
            if (v.group == group) {
                out += v;
            }
        }
        return out;
    }

    /// By name, with the numbers in names read as numbers. The sorts of
    /// GLib are stable: equal rows stay in the order they were added.
    static void sort_by_name (GenericArray<Server> list) {
        var keys = new HashTable<Server, string> (direct_hash, direct_equal);
        foreach (var v in list) {
            keys[v] = v.name.collate_key_for_filename ();
        }
        list.sort_with_data ((a, b) => strcmp (keys[a], keys[b]));
    }

    /// Measured ones by the number; no answer after them; not measured last.
    static void sort_by_latency (GenericArray<Server> list, HashTable<string, Delay> delays) {
        list.sort_with_data ((a, b) => {
            var x = latency (delays.lookup (a.id));
            var y = latency (delays.lookup (b.id));
            return x < y ? -1 : x > y ? 1 : 0;
        });
    }

    static int latency (Delay? d) {
        if (d == null) {
            return int.MAX;
        }
        return d.state == "ms" ? d.ms : d.state == "failed" ? int.MAX - 1 : int.MAX;
    }

    void remember_delays (Snapshot s) {
        delays = new HashTable<string, Delay> (str_hash, str_equal);
        s.delays.foreach ((id, d) => delays[id] = d);
        updating = string.joinv (",", s.updating);
    }

    /// Puts the latest measurements and subscription states into the rows there are.
    void refresh () {
        var s = agent.s;
        var now_updating = string.joinv (",", s.updating);
        var headings = now_updating != updating;
        for (uint i = 0; i < store.get_n_items (); i++) {
            var item = (ServerItem) store.get_item (i);
            if (item.is_heading) {
                if (headings) {
                    item.changed ();
                }
                continue;
            }
            var was = delays.lookup (item.server.id);
            var now = s.delays.lookup (item.server.id);
            if (was == null && now == null) {
                continue;
            }
            if (was != null && was.same (now)) {
                continue;
            }
            item.changed ();
        }
        remember_delays (s);
    }

    void update_tabs (string[] groups) {
        string[] shown = groups.length > 1 ? groups : new string[0];
        tab_scroll.visible = shown.length > 0;
        filling_tabs = true;
        if (string.joinv ("\n", shown) != string.joinv ("\n", tab_groups) || tabs.get_first_child () == null) {
            tab_groups = shown;
            Gtk.Widget? child;
            while ((child = tabs.get_first_child ()) != null) {
                tabs.remove (child);
            }
            Gtk.ToggleButton? first = null;
            add_tab (L.t ("All Servers"), "", ref first);
            foreach (var g in shown) {
                add_tab (g == "default" ? L.t ("Added by Hand") : g, g, ref first);
            }
        }
        if (shown.length > 0) {
            var want = tab in shown ? tab : "";
            for (var c = tabs.get_first_child (); c != null; c = c.get_next_sibling ()) {
                var b = (Gtk.ToggleButton) c;
                b.active = b.get_data<string> ("group") == want;
            }
        }
        filling_tabs = false;
    }

    void add_tab (string title, string group, ref Gtk.ToggleButton? first) {
        var b = new Gtk.ToggleButton.with_label (title);
        b.set_data<string> ("group", group);
        if (first == null) {
            first = b;
        } else {
            b.group = first;
        }
        b.toggled.connect (() => {
            if (filling_tabs || !b.active) {
                return;
            }
            tab = group;
            update (true);
        });
        tabs.append (b);
    }

    Server[] selected () {
        Server[] out = {};
        for (uint i = 0; i < store.get_n_items (); i++) {
            if (selection.is_selected (i)) {
                var item = (ServerItem) store.get_item (i);
                if (!item.is_heading) {
                    out += item.server;
                }
            }
        }
        return out;
    }

    /// The servers an action is about: the one under a right-click when it
    /// is outside the selection, else the selection.
    Server[] action_rows (Server? clicked) {
        var chosen = selected ();
        if (clicked != null) {
            foreach (var v in chosen) {
                if (v.id == clicked.id) {
                    return chosen;
                }
            }
            return { clicked };
        }
        return chosen;
    }

    public delegate void LinkThen (Server v, string link);

    /// The link of the one server an action is about.
    void with_link (Server[] rows, owned LinkThen then) {
        if (rows.length != 1) {
            return;
        }
        var v = rows[0];
        var r = new Request ("link");
        r.server = v.id;
        agent.do.begin (r, true, (obj, res) => {
            var reply = agent.do.end (res);
            if (reply.link != "") {
                then (v, reply.link);
            } else {
                Ui.say.begin (L.t ("This server cannot be written as a link"), reply.error);
            }
        });
    }

    void connect_to (Server v) {
        if (!agent.s.helper_ready || agent.s.busy) {
            return;
        }
        agent.connect_to (v.id);
    }

    /// Measures every server the list shows, in its order.
    public void measure_all () {
        agent.measure (ids (shown_servers));
    }

    bool all_manual (Server[] rows) {
        if (rows.length == 0) {
            return false;
        }
        var view = agent.s.view;
        foreach (var v in rows) {
            if (view.subscription (v.group) != null) {
                return false;
            }
        }
        return true;
    }

    static void add_group_pill (Gtk.FlowBox pills, Adw.EntryRow entry, string label) {
        var pill = new Gtk.Button.with_label (label);
        pill.add_css_class ("group-pill");
        pill.clicked.connect (() => {
            entry.text = label;
            entry.grab_focus ();
        });
        var child = new Gtk.FlowBoxChild ();
        child.focusable = false;
        child.halign = Gtk.Align.START;
        child.child = pill;
        pills.append (child);
    }

    void move_to_group (Server[] rows) {
        if (!all_manual (rows)) {
            return;
        }
        var server_ids = ids (rows);
        var entry = new Adw.EntryRow ();
        entry.title = L.t ("Group name");
        entry.activates_default = true;

        string[] choices = {};
        var view = agent.s.view;
        foreach (var v in view.servers) {
            if (v.group != "" && v.group != "default" && view.subscription (v.group) == null && !(v.group in choices)) {
                choices += v.group;
            }
        }
        bool show_default = false;
        foreach (var v in rows) {
            if (v.group != "" && v.group != "default") {
                show_default = true;
                break;
            }
        }

        Gtk.Widget extra = Ui.boxed ({ entry });
        if (choices.length > 0 || show_default) {
            var pills = new Gtk.FlowBox ();
            pills.selection_mode = Gtk.SelectionMode.NONE;
            pills.halign = Gtk.Align.FILL;
            pills.min_children_per_line = 1;
            pills.max_children_per_line = 6;
            pills.column_spacing = 6;
            pills.row_spacing = 6;
            foreach (var g in choices) {
                add_group_pill (pills, entry, g);
            }
            if (show_default) {
                var reset_pill = new Gtk.Button.with_label (L.t ("Added by Hand"));
                reset_pill.add_css_class ("group-pill");
                reset_pill.clicked.connect (() => {
                    entry.text = "";
                });
                pills.append (reset_pill);
            }
            var box = new Gtk.Box (Gtk.Orientation.VERTICAL, 10);
            box.append (extra);
            box.append (pills);
            extra = box;
        }

        var dialog = new Adw.AlertDialog (L.t ("Move to Group"), L.t ("Choose an existing group or type a new name. Leave empty for Added by Hand."));
        dialog.body_use_markup = false;
        dialog.extra_child = extra;
        dialog.add_response ("cancel", L.t ("Cancel"));
        dialog.add_response ("move", L.t ("Move"));
        dialog.set_response_appearance ("move", Adw.ResponseAppearance.SUGGESTED);
        dialog.default_response = "move";
        dialog.close_response = "cancel";
        Ui.choose.begin (dialog, (obj, res) => {
            if (Ui.choose.end (res) != "move") {
                return;
            }
            var target = entry.text.strip ();
            var r = new Request ("setGroup");
            r.servers = server_ids;
            r.group = target;
            agent.do.begin (r, false);
        });
    }

    void delete_rows (Server[]? given) {
        var rows = given ?? action_rows (null);
        if (rows.length == 0) {
            return;
        }
        string title, text;
        if (rows.length == 1) {
            title = L.f ("Delete the server “%@”?", rows[0].name);
            text = L.t ("To get it back, you will have to import it again.");
        } else {
            title = L.t ("Delete the selected servers?");
            string[] names = {};
            foreach (var v in rows) {
                names += v.name;
            }
            text = string.joinv (", ", names);
        }
        Ui.ask.begin (title, text, L.t ("Delete"), true, (obj, res) => {
            if (!Ui.ask.end (res)) {
                return;
            }
            foreach (var v in rows) {
                var r = new Request ("remove");
                r.server = v.id;
                agent.do.begin (r, false);
            }
        });
    }
}
