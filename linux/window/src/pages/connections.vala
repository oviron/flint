// The connections page: what goes through the core right now, where to, by
// which rule and how much, as ConnectionsPage.cs and ConnectionsView.swift
// draw it.
namespace Flint.ConnectionsPage {
    public Page make (MainWindow window) {
        return new ConnectionsView (window);
    }
}

namespace Flint {
    /// One open connection in the table. The item stays the same while the
    /// connection is open, so its row is kept and only its numbers change.
    public class ConnItem : Object {
        public string id;
        public string host;
        public string host_key;
        public string tip;
        public string via;
        public string through;
        /// "dim" for past the server, "error" for refused, "" for through it.
        public string through_look;
        public string rule;
        public string haystack;
        public int64 download = -1;
        public int64 upload = -1;
        public int64 start;
        public string down_text = "";
        public string up_text = "";
        public string age_text = "";
        /// What the row shows changed.
        public signal void changed ();

        public ConnItem (Connection c) {
            id = c.id;
            // The port says something only when it is not the usual one.
            var usual = c.port == 443 || c.port == 80;
            host = usual ? c.host : "%s:%d".printf (c.host, c.port);
            host_key = host.collate_key_for_filename ();
            tip = "%s %s:%d".printf (c.network.up (), c.host, c.port);
            via = c.via;
            // What goes through the server, what goes past it, what is refused.
            switch (c.via) {
            case "DIRECT":
                through = L.t ("directly");
                through_look = "dim";
                break;
            case "REJECT":
            case "REJECT-DROP":
                through = L.t ("refused");
                through_look = "error";
                break;
            default:
                through = c.via;
                through_look = "";
                break;
            }
            rule = rule_title (c.rule);
            // The search finds what the core says and what the row says.
            haystack = string.join (" ", host, c.via, c.rule, through, rule).casefold ();
            bool moved;
            take (c, out moved);
        }

        /// Takes the latest numbers. moved: a number changed, so the order by
        /// it may have; the result: what the row shows changed.
        public bool take (Connection c, out bool moved) {
            moved = c.download != download || c.upload != upload;
            var shown = false;
            if (c.download != download) {
                download = c.download;
                var t = Fmt.amount (download);
                shown = shown || t != down_text;
                down_text = t;
            }
            if (c.upload != upload) {
                upload = c.upload;
                var t = Fmt.amount (upload);
                shown = shown || t != up_text;
                up_text = t;
            }
            start = c.start;
            var age = Fmt.age (start);
            if (age != age_text) {
                age_text = age;
                shown = true;
            }
            return shown;
        }

        /// A rule the way a person would say it, not the way the core names it.
        static string rule_title (string rule) {
            var parts = rule.split (",", 2);
            var kind = parts.length > 0 ? parts[0] : "";
            var payload = parts.length > 1 ? parts[1] : "";
            switch (kind) {
            case "Match":
                return L.t ("everything else");
            case "DomainSuffix":
                return "." + payload;
            case "Domain":
            case "IPCIDR":
            case "IPCIDR6":
                return payload;
            case "DomainKeyword":
                return "*" + payload + "*";
            case "RuleSet":
                return L.f ("list “%@”", payload.replace ("geosite-", "").replace ("geoip-", ""));
            default:
                return rule;
            }
        }
    }

    /// A cell of the table: one column of one connection. A label cannot
    /// be made a kind of its own in GTK 4, so a box holds it.
    class ConnCell : Gtk.Box {
        public int column;
        public ConnItem? item;
        Gtk.Label text;
        ulong changed_id;

        public ConnCell (int column) {
            this.column = column;
            text = Ui.label ("");
            text.hexpand = true;
            text.ellipsize = Pango.EllipsizeMode.END;
            if (column >= 2) {
                text.add_css_class ("dim-label");
            }
            if (column >= 3) {
                text.add_css_class ("numeric");
            }
            append (text);
        }

        public void bind (ConnItem item) {
            this.item = item;
            changed_id = item.changed.connect (draw);
            draw_once ();
            draw ();
        }

        public void unbind () {
            if (item != null && changed_id != 0) {
                item.disconnect (changed_id);
            }
            changed_id = 0;
            item = null;
        }

        /// What does not change while the connection is open. A row is bound
        /// again each time the order moves it, so only what differs is set.
        void draw_once () {
            switch (column) {
            case 0:
                text.label = item.host;
                tip (item.tip);
                break;
            case 1:
                text.label = item.through;
                tip (item.via != item.through ? item.via : null);
                look ("dim-label", item.through_look == "dim");
                look ("error", item.through_look == "error");
                break;
            case 2:
                // A long list name is cut short in the column.
                text.label = item.rule;
                tip (item.rule);
                break;
            }
        }

        void tip (string? t) {
            if (text.tooltip_text != t) {
                text.tooltip_text = t;
            }
        }

        void look (string name, bool on) {
            if (on && !text.has_css_class (name)) {
                text.add_css_class (name);
            } else if (!on && text.has_css_class (name)) {
                text.remove_css_class (name);
            }
        }

        void draw () {
            switch (column) {
            case 3:
                text.label = item.down_text;
                break;
            case 4:
                text.label = item.up_text;
                break;
            case 5:
                text.label = item.age_text;
                break;
            }
        }
    }

    public class ConnectionsView : Object, Flint.Page {
        unowned MainWindow window;
        Agent agent { get { return window.agent; } }

        Gtk.Box root;
        Gtk.Stack stack;
        Gtk.ColumnView table;
        Gtk.ScrolledWindow scroller;
        bool resorting;
        ListStore store;
        Gtk.CustomFilter filter;
        Gtk.FilterListModel filtered;
        Gtk.SortListModel sorted;
        Gtk.SingleSelection selection;
        Adw.StatusPage empty;
        Gtk.Button pause;
        Gtk.PopoverMenu? menu;
        SimpleActionGroup row_actions;
        ConnItem? menu_item;

        HashTable<string, ConnItem> items = new HashTable<string, ConnItem> (str_hash, str_equal);
        /// The list as it was when the person paused it; null while it follows the core.
        GenericArray<Connection>? frozen;
        string needle = "";
        bool visible;

        public string name { get { return "connections"; } }
        public Gtk.Widget view { get { return root; } }
        public string title { owned get { return L.t ("Connections"); } }
        public string subtitle {
            owned get {
                var s = agent.s;
                var open = s.status.running && s.stats != null ? s.stats.open : 0;
                return open == 0 ? "" : L.n ("%d open", open);
            }
        }
        public Gtk.Widget? tools { get { return pause; } }
        public bool searchable { get { return true; } }

        public ConnectionsView (MainWindow window) {
            this.window = window;

            store = new ListStore (typeof (ConnItem));
            filter = new Gtk.CustomFilter ((o) => needle == "" || needle in ((ConnItem) o).haystack);
            filtered = new Gtk.FilterListModel (store, filter);
            table = new Gtk.ColumnView (null);
            sorted = new Gtk.SortListModel (filtered, table.sorter);
            selection = new Gtk.SingleSelection (sorted);
            selection.autoselect = false;
            selection.can_unselect = true;
            table.model = selection;
            table.add_css_class ("connection-table");
            table.reorderable = false;
            table.update_property (Gtk.AccessibleProperty.LABEL, L.t ("Connections"), -1);
            add_columns ();

            // Delete closes the chosen connection, as on Windows.
            var keys = new Gtk.EventControllerKey ();
            keys.propagation_phase = Gtk.PropagationPhase.CAPTURE;
            keys.key_pressed.connect ((keyval, code, state) => {
                if (keyval != Gdk.Key.Delete && keyval != Gdk.Key.KP_Delete) {
                    return false;
                }
                var item = selection.selected_item as ConnItem;
                if (item != null) {
                    close_connection (item);
                }
                return true;
            });
            table.add_controller (keys);
            var click = new Gtk.GestureClick ();
            click.button = Gdk.BUTTON_SECONDARY;
            click.pressed.connect ((n, x, y) => open_menu (x, y));
            table.add_controller (click);

            scroller = new Gtk.ScrolledWindow ();

            // A line under the header of the state once the list runs under it.

            scroller.add_css_class ("undershoot-top");
            scroller.vexpand = true;
            scroller.child = table;
            // A bar that shows itself on every move would redraw the table
            // many times a second while the rows move under the pointer.
            scroller.overlay_scrolling = false;
            // A new order is read from its top. The list keeps the row it
            // shows first in view, wherever the order takes it.
            table.sorter.changed.connect (() => {
                if (!resorting && sorted.get_n_items () > 0) {
                    table.scroll_to (0, null, Gtk.ListScrollFlags.NONE, null);
                }
            });

            empty = new Adw.StatusPage ();
            empty.vexpand = true;

            stack = new Gtk.Stack ();
            stack.vexpand = true;
            stack.add_named (scroller, "list");
            stack.add_named (empty, "empty");

            root = new Gtk.Box (Gtk.Orientation.VERTICAL, 0);
            root.append (stack);
            root.destroy.connect (() => {
                if (menu != null) {
                    menu.unparent ();
                }
            });
            root.map.connect (() => update (false));
            root.notify["parent"].connect (() => {
                if (root != null && root.parent == null) {
                    release ();
                }
            });

            pause = new Gtk.Button ();
            pause.clicked.connect (() => paused = !paused);
            draw_pause ();

            row_actions = new SimpleActionGroup ();
            var close = new SimpleAction ("close", null);
            close.activate.connect (() => {
                if (menu != null) {
                    menu.popdown ();
                }
                table.grab_focus ();
                if (menu_item != null) {
                    close_connection (menu_item);
                }
            });
            row_actions.add_action (close);
            root.insert_action_group ("conn", row_actions);
        }

        void add_columns () {
            string[] titles = { L.t ("Destination"), L.t ("Through"), L.t ("Rule"), "↓", "↑", L.t ("Open For") };
            int[] widths = { -1, 130, 210, 90, 90, 84 };
            for (int i = 0; i < titles.length; i++) {
                var column = i;
                var factory = new Gtk.SignalListItemFactory ();
                factory.setup.connect ((f, o) => ((Gtk.ListItem) o).child = new ConnCell (column));
                factory.bind.connect ((f, o) => {
                    var li = (Gtk.ListItem) o;
                    ((ConnCell) li.child).bind ((ConnItem) li.item);
                });
                factory.unbind.connect ((f, o) => ((ConnCell) ((Gtk.ListItem) o).child).unbind ());
                var c = new Gtk.ColumnViewColumn (titles[i], factory);
                if (widths[i] < 0) {
                    c.expand = true;
                } else {
                    c.fixed_width = widths[i];
                }
                c.resizable = true;
                c.sorter = new Gtk.CustomSorter ((a, b) => compare (column, (ConnItem) a, (ConnItem) b));
                table.append_column (c);
            }
        }

        static int compare (int column, ConnItem a, ConnItem b) {
            switch (column) {
            case 0:
                return strcmp (a.host_key, b.host_key);
            case 1:
                return a.through.collate (b.through);
            case 2:
                return a.rule.collate (b.rule);
            case 3:
                return a.download < b.download ? -1 : (a.download > b.download ? 1 : 0);
            case 4:
                return a.upload < b.upload ? -1 : (a.upload > b.upload ? 1 : 0);
            default:
                // Up is the youngest first, as the core lists them.
                return a.start > b.start ? -1 : (a.start < b.start ? 1 : 0);
            }
        }

        /// A paused list stays as it is, to be read and acted on; the counters
        /// in the header go on.
        public bool paused {
            get { return frozen != null; }
            set {
                if (value == paused) {
                    return;
                }
                if (value) {
                    var s = agent.s;
                    frozen = new GenericArray<Connection> ();
                    if (s.status.running && s.stats != null) {
                        foreach (var c in s.stats.connections) {
                            frozen.add (c);
                        }
                    }
                } else {
                    frozen = null;
                }
                draw_pause ();
                if (visible) {
                    update (true);
                }
            }
        }

        void draw_pause () {
            var label = paused ? L.t ("Resume") : L.t ("Pause");
            pause.icon_name = paused ? "media-playback-start-symbolic" : "media-playback-pause-symbolic";
            pause.tooltip_text = label;
            pause.update_property (Gtk.AccessibleProperty.LABEL, label, -1);
            pause.sensitive = agent.s.status.running;
        }

        public void shown () {
            visible = true;
        }

        public void hidden () {
            visible = false;
            if (menu != null) {
                menu.popdown ();
            }
            // Another page lets the list go again.
            frozen = null;
            draw_pause ();
        }

        public void search (string text) {
            var next = text.strip ().casefold ();
            if (next == needle) {
                return;
            }
            needle = next;
            filter.changed (Gtk.FilterChange.DIFFERENT);
            update (false);
        }

        public void update (bool force) {
            // The list changes every second; nothing to do while nobody looks,
            // the sidebar of a narrow window covering the page included.
            if (!visible || !root.get_mapped ()) {
                return;
            }
            var s = agent.s;
            var running = s.status.running;
            // Nothing to hold once the connection is off.
            if (frozen != null && !running) {
                frozen = null;
            }
            draw_pause ();
            GenericArray<Connection> all;
            if (frozen != null) {
                all = frozen;
            } else if (running && s.stats != null) {
                all = s.stats.connections;
            } else {
                all = new GenericArray<Connection> ();
            }
            take (all);

            if (!running) {
                show_empty ("network-transmit-receive-symbolic", L.t ("Nothing runs"), L.t ("Connections appear here while Flint is on."));
            } else if (all.length == 0) {
                show_empty ("network-transmit-receive-symbolic", L.t ("No open connections"), null);
            } else if (filtered.get_n_items () == 0) {
                show_empty ("system-search-symbolic", L.t ("Nothing matches the search"), null);
            } else {
                stack.visible_child_name = "list";
            }
        }

        void show_empty (string icon, string title, string? text) {
            empty.icon_name = icon;
            empty.title = title;
            empty.description = text;
            stack.visible_child_name = "empty";
        }

        /// Brings the items to the connections given, in their order: a
        /// connection still open keeps its item and its row.
        void take (GenericArray<Connection> all) {
            var old = items;
            var next = new Object[all.length];
            var kept = new HashTable<string, ConnItem> (str_hash, str_equal);
            var moved = false;
            for (int k = 0; k < all.length; k++) {
                var c = all[k];
                var item = old.lookup (c.id);
                if (item == null) {
                    item = new ConnItem (c);
                } else {
                    bool m;
                    if (item.take (c, out m)) {
                        item.changed ();
                    }
                    moved = moved || m;
                }
                kept[c.id] = item;
                next[k] = item;
            }
            items = kept;
            // The table keeps the row it shows first in view, wherever it
            // goes; a reader at the top stays at the top, as in the other
            // windows, and sees the new connections come.
            var top = scroller.vadjustment.value < 1;
            var first = sorted.get_n_items () > 0 ? sorted.get_item (0) : null;

            // One change from the first item that differs to the last: GTK 4.14
            // binds a row again whenever its position moves, so a change at a
            // time would bind the rows after it again for each.
            uint n = store.get_n_items ();
            uint m = next.length;
            uint head = 0;
            while (head < n && head < m && store.get_item (head) == next[head]) {
                head++;
            }
            uint tail = 0;
            while (tail < n - head && tail < m - head && store.get_item (n - 1 - tail) == next[m - 1 - tail]) {
                tail++;
            }
            if (head < n || head < m) {
                store.splice (head, n - head - tail, next[head:m - tail]);
            }
            // An order by a number follows the numbers.
            if (moved && ((Gtk.ColumnViewSorter) table.sorter).primary_sort_column != null) {
                resorting = true;
                table.sorter.changed (Gtk.SorterChange.DIFFERENT);
                resorting = false;
            }
            if (top && sorted.get_n_items () > 0 && sorted.get_item (0) != first) {
                table.scroll_to (0, null, Gtk.ListScrollFlags.NONE, null);
            }
        }

        /// The menu of the row under a right click.
        void open_menu (double x, double y) {
            var item = item_at (table.pick (x, y, Gtk.PickFlags.DEFAULT));
            if (item == null) {
                return;
            }
            menu_item = item;
            for (uint i = 0; i < sorted.get_n_items (); i++) {
                if (sorted.get_item (i) == item) {
                    selection.selected = i;
                    break;
                }
            }
            var m = new Menu ();
            var close = new MenuItem (L.t ("Close Connection"), "conn.close");
            close.set_attribute_value ("accel", new Variant.string ("Delete"));
            m.append_item (close);
            // A new menu for each click, hung on the page: GTK 4.14 cut the
            // last item off a menu given another model.
            if (menu != null) {
                menu.unparent ();
            }
            menu = new Gtk.PopoverMenu.from_model (m);
            menu.has_arrow = false;
            menu.halign = Gtk.Align.START;
            menu.set_parent (root);
            // Closed with Escape too, the keys go back to the list.
            menu.closed.connect (() => table.grab_focus ());
            Graphene.Point at;
            table.compute_point (root, Graphene.Point () { x = (float) x, y = (float) y }, out at);
            menu.pointing_to = Gdk.Rectangle () { x = (int) at.x, y = (int) at.y, width = 1, height = 1 };
            menu.popup ();
        }

        /// The connection of the row a widget of the table belongs to.
        ConnItem? item_at (Gtk.Widget? w) {
            for (; w != null && w != table; w = w.get_parent ()) {
                var cell = w as ConnCell;
                // Between the words of a row: its cells hold them.
                for (var c = w; cell == null && c != null && (c.css_name == "row" || c.css_name == "cell"); c = c.get_first_child ()) {
                    cell = c.get_first_child () as ConnCell;
                }
                if (cell != null) {
                    return cell.item;
                }
            }
            return null;
        }

        void close_connection (ConnItem item) {
            var r = new Request ("close");
            r.name = item.id;
            var id = item.id;
            agent.aside.begin (r, (o, res) => {
                var reply = agent.aside.end (res);
                if (root == null) {
                    return;
                }
                if (reply.error != "") {
                    Ui.toast (reply.error);
                    return;
                }
                // A paused list does not hear of it: the row goes now.
                if (frozen != null) {
                    for (int i = 0; i < frozen.length; i++) {
                        if (frozen[i].id == id) {
                            frozen.remove_index (i);
                            break;
                        }
                    }
                    update (false);
                }
            });
        }

        /// A page the window let go of lets go of its widgets: they hold the
        /// page in their handlers, and the page holds them.
        void release () {
            visible = false;
            if (menu != null) {
                menu.unparent ();
            }
            menu = null;
            menu_item = null;
            root = null;
            stack = null;
            table = null;
            scroller = null;
            selection = null;
            sorted = null;
            filtered = null;
            filter = null;
            store = null;
            empty = null;
            pause = null;
            row_actions = null;
            items.remove_all ();
            frozen = null;
        }
    }
}
