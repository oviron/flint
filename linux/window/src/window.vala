// The window: a sidebar of pages, a header bar that follows the page, the
// header of the state, and the page.
public class Flint.MainWindow : Adw.ApplicationWindow {
    public Agent agent { get; construct; }
    public Prefs prefs { get; construct; }
    public Adw.ToastOverlay toasts;

    const string[] PAGES = { "servers", "routing", "connections", "log", "settings" };
    const string[] ICONS = { "network-server-symbolic", "mail-forward-symbolic", "network-transmit-receive-symbolic", "text-x-generic-symbolic", "emblem-system-symbolic" };

    HashTable<string, Page> pages = new HashTable<string, Page> (str_hash, str_equal);
    StatusHeader header;
    Adw.NavigationSplitView split;
    Adw.NavigationPage sidebar_page;
    Adw.NavigationPage content_page;
    Gtk.ListBox nav;
    Gtk.ListBox nav_foot;
    Gtk.Label[] nav_labels = {};
    Adw.WindowTitle title_widget;
    Gtk.Box tools_slot;
    Gtk.ToggleButton search_button;
    Gtk.SearchBar search_bar;
    Gtk.SearchEntry search;
    Gtk.MenuButton main_menu;
    Adw.Banner banner;
    CrashBanner crashes;
    Adw.AlertDialog? consent_dialog;
    bool asking_consent;
    bool left_alone;
    Gtk.Box body;
    Gtk.Stack stack;
    Page? current;
    string page = "servers";
    string shown_lang = "";
    public string settings_tab = "general";

    public MainWindow (Adw.Application app, Agent agent, Prefs prefs, string start_page) {
        Object (application: app, agent: agent, prefs: prefs);
        title = "Flint";
        icon_name = "io.github.oviron.flint";
        set_default_size (prefs.width, prefs.height);
        if (prefs.maximized) {
            maximize ();
        }
        width_request = 360;
        height_request = 400;
        build ();
        add_actions ();
        shown_lang = L.current ();
        make_pages ();
        show_page (start_page);

        agent.changed.connect (() => redraw (false));
        agent.activate.connect ((p, token) => {
            if (p != "") {
                show_page (p);
            }
            // Without the token of the start that asked, the desktop may
            // only flash the window instead of raising it: XDG activation on
            // Wayland, the startup ID on X11.
            if (token != "") {
                set_startup_id (token);
            }
            present_window ();
        });
        // The command line may have changed the lists while the window was aside.
        notify["is-active"].connect (() => {
            if (is_active) {
                Fmt.invalidate_lan ();
                agent.refresh ();
            }
        });
        close_request.connect (() => {
            save_size ();
            if (current != null) {
                agent.sync_writes = true;
                current.hidden ();
                agent.sync_writes = false;
            }
            return false;
        });
    }

    public void present_window () {
        // Raising the window from the tray is still the same showing.
        if (!visible) {
            left_alone = false;
        }
        present ();
        if (!left_alone && !asking_consent && visible_dialog == null && needs_consent ()) {
            ask_consent.begin ();
        }
    }

    bool needs_consent () {
        var state = agent.app.telemetry;
        return state != null && state.enabled && !state.asked;
    }

    async void ask_consent () {
        asking_consent = true;
        var dialog = Telemetry.consent_question (this);
        consent_dialog = dialog;
        var answer = yield Ui.choose (dialog);
        consent_dialog = null;
        if (answer != "no" && answer != "crashes" && answer != "all") {
            left_alone = true;
        } else if (needs_consent ()) {
            var reply = yield agent.consent (answer != "no", answer == "all");
            if (!reply.ok) {
                left_alone = true;
                Ui.toast (Markup.escape_text (reply.error));
            }
        }
        asking_consent = false;
    }

    void build () {
        // The sidebar: the pages, and the settings at the foot.
        nav = new Gtk.ListBox ();
        nav.add_css_class ("navigation-sidebar");
        nav_foot = new Gtk.ListBox ();
        nav_foot.add_css_class ("navigation-sidebar");
        for (int i = 0; i < PAGES.length; i++) {
            var icon = new Gtk.Image.from_icon_name (ICONS[i]);
            var label = new Gtk.Label ("");
            label.xalign = 0;
            nav_labels += label;
            var box = new Gtk.Box (Gtk.Orientation.HORIZONTAL, 12);
            box.append (icon);
            box.append (label);
            var row = new Gtk.ListBoxRow ();
            row.child = box;
            row.set_data<string> ("page", PAGES[i]);
            (PAGES[i] == "settings" ? nav_foot : nav).append (row);
        }
        // A list selects the row the keyboard moves to, and Tab moves from
        // row to row: Tab through the sidebar opened each page in turn and
        // never reached the page. The lists select nothing; a page opens when
        // its row is clicked or activated, and the row of the page shown is
        // drawn as selected (show_page).
        nav.selection_mode = Gtk.SelectionMode.NONE;
        nav_foot.selection_mode = Gtk.SelectionMode.NONE;
        nav.row_activated.connect ((row) => show_page (row.get_data<string> ("page")));
        nav_foot.row_activated.connect ((row) => show_page (row.get_data<string> ("page")));
        var nav_box = new Gtk.Box (Gtk.Orientation.VERTICAL, 0);
        nav.vexpand = true;
        nav_box.append (nav);
        nav_box.append (nav_foot);
        var nav_scroll = new Gtk.ScrolledWindow ();
        nav_scroll.hscrollbar_policy = Gtk.PolicyType.NEVER;
        nav_scroll.child = nav_box;

        // People quit from the window as well: GNOME may show no tray icon.
        main_menu = new Gtk.MenuButton ();
        main_menu.icon_name = "open-menu-symbolic";
        main_menu.primary = true;
        var sidebar_bar = new Adw.HeaderBar ();
        sidebar_bar.pack_end (main_menu);
        var sidebar_view = new Adw.ToolbarView ();
        sidebar_view.add_top_bar (sidebar_bar);
        sidebar_view.content = nav_scroll;
        sidebar_page = new Adw.NavigationPage (sidebar_view, "Flint");

        title_widget = new Adw.WindowTitle ("", "");
        tools_slot = new Gtk.Box (Gtk.Orientation.HORIZONTAL, 6);
        search_button = new Gtk.ToggleButton ();
        search_button.icon_name = "system-search-symbolic";
        var content_bar = new Adw.HeaderBar ();
        content_bar.title_widget = title_widget;
        content_bar.pack_end (search_button);
        content_bar.pack_end (tools_slot);

        search = new Gtk.SearchEntry ();
        search.hexpand = true;
        search.search_changed.connect (() => {
            if (current != null) {
                current.search (search.text);
            }
        });
        var clamp = new Adw.Clamp ();
        clamp.maximum_size = 480;
        clamp.child = search;
        search_bar = new Gtk.SearchBar ();
        search_bar.child = clamp;
        search_bar.connect_entry (search);
        search_bar.bind_property ("search-mode-enabled", search_button, "active", BindingFlags.BIDIRECTIONAL | BindingFlags.SYNC_CREATE);
        search_bar.notify["search-mode-enabled"].connect (() => {
            // A search that is put away shows the whole list again.
            if (!search_bar.search_mode_enabled && search.text != "") {
                search.text = "";
            }
        });

        banner = new Adw.Banner ("");

        stack = new Gtk.Stack ();
        stack.vexpand = true;
        stack.hhomogeneous = false;
        stack.vhomogeneous = false;
        // The banner heads the body rather than being a bar of the view:
        // libadwaita 1.5 lays the content of a toolbar view out for the
        // height of a banner on one line, and a wrapped one covered it.
        body = new Gtk.Box (Gtk.Orientation.VERTICAL, 0);
        body.append (banner);
        crashes = new CrashBanner (agent);
        body.append (crashes);
        body.append (stack);

        var content_view = new Adw.ToolbarView ();
        content_view.add_top_bar (content_bar);
        content_view.add_top_bar (search_bar);
        content_view.content = body;
        content_page = new Adw.NavigationPage (content_view, "");

        split = new Adw.NavigationSplitView ();
        split.sidebar = sidebar_page;
        split.content = content_page;
        split.min_sidebar_width = 200;
        split.max_sidebar_width = 220;
        // A narrow window opens on the page, not on the list of pages.
        split.show_content = true;

        toasts = new Adw.ToastOverlay ();
        toasts.child = split;
        content = toasts;

        // A narrow window shows the sidebar and the page one at a time.
        var narrow = new Adw.Breakpoint (Adw.BreakpointCondition.parse ("max-width: 720sp"));
        narrow.add_setter (split, "collapsed", true);
        add_breakpoint (narrow);
    }

    /// Adds an action of the window that keys reach. The keys of the window
    /// reach it also under a dialog, which then lost them to the window: a
    /// second editor opened, the window closed under the one being filled,
    /// Ctrl+Shift+V did not paste. While a dialog is open these actions are
    /// off, and its keys stay with the dialog. Quitting is not one of them.
    public void add_keyed (SimpleAction action, string[] accels = {}) {
        add_action (action);
        // The pages are made again in another language: the name is there once.
        if (!(action.name in keyed)) {
            keyed += action.name;
        }
        action.set_enabled (visible_dialog == null);
        if (accels.length > 0) {
            application.set_accels_for_action ("win." + action.name, accels);
        }
    }

    string[] keyed = {};

    void dialog_changed () {
        var open = visible_dialog != null;
        foreach (var name in keyed) {
            ((SimpleAction) lookup_action (name)).set_enabled (!open);
        }
        search_bar.key_capture_widget = (!open && current != null && current.searchable) ? this : null;
    }

    void add_actions () {
        notify["visible-dialog"].connect (dialog_changed);
        var page_action = new SimpleAction ("page", VariantType.STRING);
        page_action.activate.connect ((a, v) => {
            show_page (v.get_string ());
            split.show_content = true;
        });
        add_keyed (page_action);
        for (int i = 0; i < 4; i++) {
            application.set_accels_for_action ("win.page::" + PAGES[i], { "<Control>%d".printf (i + 1) });
        }
        application.set_accels_for_action ("win.page::settings", { "<Control>comma" });

        var find = new SimpleAction ("find", null);
        find.activate.connect (() => {
            if (current == null || !current.searchable) {
                show_page ("servers");
            }
            search_bar.search_mode_enabled = true;
            search.grab_focus ();
            search.select_region (0, -1);
        });
        add_keyed (find, { "<Control>f" });

        var close_window = new SimpleAction ("close", null);
        close_window.activate.connect (() => close ());
        add_keyed (close_window, { "<Control>w" });

        var disconnect = new SimpleAction ("disconnect", null);
        disconnect.activate.connect (() => agent.turn_off ());
        add_action (disconnect);

        // Quitting ends the app, not only this window: the connection goes with it.
        var quit = new SimpleAction ("quit", null);
        quit.activate.connect (() => agent.quit ());
        add_action (quit);
        application.set_accels_for_action ("win.quit", { "<Control>q" });
    }

    void make_pages () {
        if (current != null) {
            current.hidden ();
        }
        pages.foreach ((name, p) => {
            p.close ();
            stack.remove (p.view);
        });
        pages.remove_all ();
        current = null;

        if (header != null) {
            header.close ();
            body.remove (header.view);
        }
        header = new StatusHeader (this, banner);
        body.insert_child_after (header.view, banner);

        Page[] made = {
            new ServersPage (this),
            new PoliciesPage (this),
            new ConnectionsView (this),
            new LogView (this),
            new SettingsView (this),
        };
        foreach (var p in made) {
            pages[p.name] = p;
            stack.add_named (p.view, p.name);
        }
        relabel ();
    }

    /// The words of the window, again: the language may change with the state.
    void relabel () {
        string[] titles = { L.t ("Servers"), L.t ("Routing"), L.t ("Connections"), L.t ("Log"), L.t ("Settings") };
        for (int i = 0; i < PAGES.length; i++) {
            nav_labels[i].label = titles[i];
        }
        main_menu.tooltip_text = L.t ("Main Menu");
        search_button.tooltip_text = L.t ("Search");
        search.placeholder_text = L.t ("Search");
        var menu = new Menu ();
        var first = new Menu ();
        first.append (L.t ("Disconnect"), "win.disconnect");
        menu.append_section (null, first);
        var last = new Menu ();
        last.append (L.t ("Close Window"), "win.close");
        last.append (L.t ("Quit Flint"), "win.quit");
        menu.append_section (null, last);
        // The settings page adds the action.
        var about = new Menu ();
        about.append (L.t ("About Flint"), "win.about");
        menu.append_section (null, about);
        main_menu.menu_model = menu;
    }

    /// Keeps the size of the window for the next time.
    public void save_size () {
        prefs.maximized = maximized;
        if (!maximized) {
            prefs.width = default_width;
            prefs.height = default_height;
        }
        prefs.save ();
    }

    public void show_page (string name) {
        var next = pages.lookup (name);
        if (next == null) {
            name = "servers";
            next = pages.lookup (name);
        }
        // A narrow window shows the page asked for, not the sidebar.
        split.show_content = true;
        // The sidebar follows, whichever way the page was chosen.
        foreach (var list in new Gtk.ListBox[] { nav, nav_foot }) {
            for (var row = list.get_row_at_index (0); row != null; row = (Gtk.ListBoxRow?) row.get_next_sibling ()) {
                var shown = row.get_data<string> ("page") == name;
                if (shown) {
                    row.set_state_flags (Gtk.StateFlags.SELECTED, false);
                } else {
                    row.unset_state_flags (Gtk.StateFlags.SELECTED);
                }
                row.update_state (Gtk.AccessibleState.SELECTED, shown, -1);
            }
        }
        if (next == current) {
            return;
        }
        if (current != null) {
            current.hidden ();
        }
        page = name;
        current = next;
        stack.visible_child = next.view;
        // The field keeps its text; the page that comes to the front takes it.
        if (next.searchable) {
            next.search (search.text);
        } else {
            search_bar.search_mode_enabled = false;
        }
        // Typing on a page with a list searches it (disabled while a modal dialog is open).
        search_bar.key_capture_widget = (visible_dialog == null && next.searchable) ? this : null;
        next.shown ();
        redraw (true);
    }

    void redraw (bool force) {
        var dialog = consent_dialog;
        if (dialog != null && !needs_consent ()) {
            dialog.force_close ();
        }
        if (L.current () != shown_lang) {
            // The words are taken when things are made: in another language
            // the header and the pages are made again.
            shown_lang = L.current ();
            var name = page;
            make_pages ();
            current = null;
            show_page (name);
            return;
        }
        title = agent.s.test ? "Flint — " + L.t ("Test environment") : "Flint";
        header.view.visible = current.shows_status;
        header.update (current.shows_status);
        crashes.update ();
        current.update (force);
        update_toolbar ();
    }

    /// The title, the tools and the search follow the page.
    public void update_toolbar () {
        title_widget.title = current.title;
        title_widget.subtitle = current.subtitle;
        content_page.title = current.title;
        var tools = current.tools;
        if (tools_slot.get_first_child () != tools) {
            var child = tools_slot.get_first_child ();
            if (child != null) {
                tools_slot.remove (child);
            }
            if (tools != null) {
                tools_slot.append (tools);
            }
        }
        search_button.visible = current.searchable;
        var disconnect = lookup_action ("disconnect") as SimpleAction;
        disconnect.set_enabled (agent.s.status.running || agent.s.status.blocked);
    }
}
