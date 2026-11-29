// The log page: what the helper and the core wrote, the place to look when
// something does not connect, as LogPage.cs and LogView.swift draw it.
namespace Flint.LogPage {
    public Page make (MainWindow window) {
        return new LogView (window);
    }
}

namespace Flint {
    /// One line of the log, taken apart: the helper writes a date and words,
    /// the core writes time="…" level=… msg="…".
    public class LogItem : Object {
        public string raw;
        public string time = "";
        public string text;
        /// "warning", "error", "dim" or "" for plain.
        public string look = "";

        public LogItem (string line) {
            raw = line;
            text = line;
            if (line.has_prefix ("time=\"")) {
                var level = line.index_of ("\" level=");
                var message = line.index_of (" msg=\"");
                if (level > 0 && message > level) {
                    // 2026-11-27T18:38:28.107400000+03:00 → 18:38:28
                    var stamp = line.substring (6, level - 6);
                    var t = stamp.index_of_char ('T');
                    time = t >= 0 ? stamp.substring (t + 1) : stamp;
                    if (time.length > 8) {
                        time = time.substring (0, 8);
                    }
                    var name = line.substring (level + 8, message - level - 8);
                    var body = line.substring (message + 6);
                    if (body.has_suffix ("\"")) {
                        body = body.substring (0, body.length - 1);
                    }
                    text = body.replace ("\\\"", "\"");
                    switch (name) {
                    case "warning":
                        look = "warning";
                        break;
                    case "error":
                    case "fatal":
                        look = "error";
                        break;
                    case "debug":
                        look = "dim";
                        break;
                    }
                    return;
                }
            }
            if (line.length > 20 && line[4] == '/') {
                // 2026/11/27 18:38:15 the core died…
                time = line.substring (11, 8);
                text = line.substring (20);
                if ("died" in text || "did not" in text || text.has_prefix ("guard:") || text.has_prefix ("system proxy:")) {
                    look = "warning";
                }
                return;
            }
            look = "dim";
        }
    }

    /// A line of the log on screen; the list makes as many as fit and binds
    /// them to the lines in view.
    class LogRow : Gtk.Box {
        unowned LogView page;
        Gtk.Label time;
        Gtk.Label text;
        public Gtk.ListItem? list_item;

        public LogRow (LogView page) {
            Object (orientation: Gtk.Orientation.HORIZONTAL, spacing: 12);
            this.page = page;
            add_css_class ("log-line");
            time = Ui.label ("", { "dim-label", "monospace" });
            time.valign = Gtk.Align.START;
            time.width_chars = 8;
            text = Ui.label ("", { "monospace" });
            text.hexpand = true;
            text.wrap = true;
            text.wrap_mode = Pango.WrapMode.WORD_CHAR;
            // Long lines wrap at the width of the page, not of the line.
            text.width_chars = 1;
            append (time);
            append (text);

            var click = new Gtk.GestureClick ();
            click.button = Gdk.BUTTON_SECONDARY;
            // A method, not a closure: a closure would hold the row and the
            // page, and the row holds it.
            click.pressed.connect (pressed);
            add_controller (click);
        }

        void pressed (int n, double x, double y) {
            if (list_item != null) {
                page.open_menu (this, list_item.position, x, y);
            }
        }

        public void bind (LogItem item, Gtk.ListItem li) {
            list_item = li;
            time.label = item.time;
            time.visible = item.time != "";
            text.label = item.text;
            string[] looks = { "warning", "error", "dim-label" };
            foreach (var c in looks) {
                text.remove_css_class (c);
            }
            if (item.look != "") {
                text.add_css_class (item.look == "dim" ? "dim-label" : item.look);
            }
        }

        public void unbind () {
            list_item = null;
        }
    }

    public class LogView : Object, Flint.Page {
        unowned MainWindow window;

        Gtk.Box root;
        Gtk.Stack stack;
        Gtk.ScrolledWindow scroller;
        Gtk.ListView list;
        ListStore store;
        Gtk.CustomFilter filter;
        Gtk.FilterListModel filtered;
        Gtk.MultiSelection selection;
        Adw.StatusPage empty;
        Gtk.PopoverMenu? menu;
        SimpleActionGroup row_actions;

        string raw = "";
        bool read_once;
        bool reading;
        uint timer;
        uint tick;
        string needle = "";

        public string name { get { return "log"; } }
        public Gtk.Widget view { get { return root; } }
        public string title { owned get { return L.t ("Log"); } }
        public bool searchable { get { return true; } }

        public LogView (MainWindow window) {
            this.window = window;

            store = new ListStore (typeof (LogItem));
            filter = new Gtk.CustomFilter ((o) => needle == "" || needle in ((LogItem) o).raw.casefold ());
            filtered = new Gtk.FilterListModel (store, filter);
            selection = new Gtk.MultiSelection (filtered);
            var factory = new Gtk.SignalListItemFactory ();
            factory.setup.connect ((f, o) => ((Gtk.ListItem) o).child = new LogRow (this));
            factory.bind.connect ((f, o) => {
                var li = (Gtk.ListItem) o;
                ((LogRow) li.child).bind ((LogItem) li.item, li);
            });
            factory.unbind.connect ((f, o) => ((LogRow) ((Gtk.ListItem) o).child).unbind ());
            list = new Gtk.ListView (selection, factory);
            list.add_css_class ("log-list");
            list.update_property (Gtk.AccessibleProperty.LABEL, L.t ("Log"), -1);
            // Ctrl+A is the list's own; Ctrl+C copies what is chosen.
            var keys = new Gtk.ShortcutController ();
            keys.add_shortcut (new Gtk.Shortcut (Gtk.ShortcutTrigger.parse_string ("<Control>c"), new Gtk.CallbackAction ((w, args) => {
                copy ();
                return true;
            })));
            list.add_controller (keys);

            scroller = new Gtk.ScrolledWindow ();

            // A line under the header of the state once the list runs under it.

            scroller.add_css_class ("undershoot-top");
            scroller.hscrollbar_policy = Gtk.PolicyType.NEVER;
            scroller.vexpand = true;
            scroller.child = list;

            empty = new Adw.StatusPage ();
            empty.vexpand = true;

            stack = new Gtk.Stack ();
            stack.vexpand = true;
            stack.add_named (scroller, "list");
            stack.add_named (empty, "empty");

            root = new Gtk.Box (Gtk.Orientation.VERTICAL, 0);
            root.append (stack);
            root.destroy.connect (() => {
                stop ();
                if (menu != null) {
                    menu.unparent ();
                }
            });
            root.notify["parent"].connect (() => {
                if (root != null && root.parent == null) {
                    release ();
                }
            });

            row_actions = new SimpleActionGroup ();
            var copy_action = new SimpleAction ("copy", null);
            copy_action.activate.connect (() => {
                done_with_menu ();
                copy ();
            });
            row_actions.add_action (copy_action);
            var all_action = new SimpleAction ("select-all", null);
            all_action.activate.connect (() => {
                done_with_menu ();
                selection.select_all ();
            });
            row_actions.add_action (all_action);
            root.insert_action_group ("log", row_actions);
        }

        /// The log is read only while the page is in front.
        public void shown () {
            read ();
            if (timer == 0) {
                timer = Timeout.add_seconds (2, () => {
                    // The sidebar of a narrow window covers the page
                    // without leaving it.
                    if (list.get_mapped ()) {
                        read ();
                    }
                    return Source.CONTINUE;
                });
            }
        }

        public void hidden () {
            stop ();
            if (menu != null) {
                menu.popdown ();
            }
        }

        void stop () {
            if (timer != 0) {
                Source.remove (timer);
                timer = 0;
            }
        }

        /// A page the window let go of lets go of its widgets: they hold the
        /// page in their handlers, and the page holds them.
        void release () {
            stop ();
            if (menu != null) {
                menu.unparent ();
            }
            menu = null;
            root = null;
            stack = null;
            scroller = null;
            list = null;
            selection = null;
            filtered = null;
            filter = null;
            store = null;
            empty = null;
            row_actions = null;
            raw = "";
        }

        public void search (string text) {
            var next = text.strip ().casefold ();
            if (next == needle) {
                return;
            }
            needle = next;
            filter.changed (Gtk.FilterChange.DIFFERENT);
            render (true);
        }

        public void update (bool force) {
            if (force && read_once) {
                render (at_end ());
            }
        }

        void read () {
            // One question at a time: a slow answer is not asked again.
            if (reading) {
                return;
            }
            reading = true;
            window.agent.aside.begin (new Request ("log"), (o, res) => {
                var reply = window.agent.aside.end (res);
                reading = false;
                // A failed read is not an empty log.
                if (root == null || reply.error != "" || (read_once && reply.log == raw)) {
                    return;
                }
                read_once = true;
                raw = reply.log;
                var follow = at_end ();
                take ();
                render (follow);
            });
        }

        /// Brings the lines to the text read. The log grows at its end, and
        /// what is read is its last part, so lines also go from the start:
        /// the lines already there are kept, and only the change is made.
        void take () {
            string[] lines = {};
            foreach (unowned string line in raw.split ("\n")) {
                var l = line.has_suffix ("\r") ? line.substring (0, line.length - 1) : line;
                if (l != "") {
                    lines += l;
                }
            }
            var had = store.get_n_items ();
            uint dropped = had;
            for (uint k = 0; k < had && lines.length > 0; k++) {
                if (((LogItem) store.get_item (k)).raw != lines[0] || had - k > lines.length) {
                    continue;
                }
                var same = true;
                for (uint i = 1; same && k + i < had; i++) {
                    same = ((LogItem) store.get_item (k + i)).raw == lines[i];
                }
                if (same) {
                    dropped = k;
                    break;
                }
            }
            var kept = had - dropped;
            if (dropped == had) {
                kept = 0;
            }
            var added = new Object[lines.length - kept];
            for (uint i = kept; i < lines.length; i++) {
                added[i - kept] = new LogItem (lines[i]);
            }
            if (dropped > 0 && kept > 0) {
                store.splice (0, dropped, {});
                store.splice (kept, 0, added);
            } else {
                store.splice (kept == 0 ? 0 : had, kept == 0 ? had : 0, added);
            }
        }

        /// A reader at the end follows the log as it grows; one who scrolled
        /// up stays where they are.
        bool at_end () {
            var adj = scroller.vadjustment;
            return adj.value >= adj.upper - adj.page_size - 20;
        }

        void render (bool follow) {
            var n = filtered.get_n_items ();
            if (n == 0) {
                if (store.get_n_items () == 0) {
                    show_empty ("text-x-generic-symbolic", L.t ("The log is empty"), L.t ("The core writes here once something runs."));
                } else {
                    show_empty ("system-search-symbolic", L.t ("Nothing matches the search"), null);
                }
                return;
            }
            stack.visible_child_name = "list";
            // On the next frame: a list that has just come on screen is laid
            // out by then, and GTK 4.14 scrolled one that was not into a void.
            if (follow && tick == 0) {
                var frames = 0;
                tick = list.add_tick_callback (() => {
                    if (++frames < 2) {
                        return Source.CONTINUE;
                    }
                    tick = 0;
                    var last = filtered.get_n_items ();
                    if (last > 0) {
                        list.scroll_to (last - 1, Gtk.ListScrollFlags.NONE, null);
                    }
                    return Source.REMOVE;
                });
            }
        }

        void show_empty (string icon, string title, string? text) {
            empty.icon_name = icon;
            empty.title = title;
            empty.description = text;
            stack.visible_child_name = "empty";
        }

        /// The lines chosen, as written in the log; all lines shown when none is.
        void copy () {
            var n = filtered.get_n_items ();
            var chosen = selection.get_selection ();
            var all = chosen.is_empty ();
            var text = new StringBuilder ();
            for (uint i = 0; i < n; i++) {
                if (all || chosen.contains (i)) {
                    text.append (((LogItem) filtered.get_item (i)).raw).append_c ('\n');
                }
            }
            if (text.len == 0) {
                return;
            }
            Ui.copy (text.str, false);
            Ui.toast (L.t ("Copied"));
        }

        void done_with_menu () {
            if (menu != null) {
                menu.popdown ();
            }
            list.grab_focus ();
        }

        /// The menu of the lines, where the right click was. A line outside
        /// what is chosen becomes the choice.
        public void open_menu (Gtk.Widget row, uint position, double x, double y) {
            if (!selection.is_selected (position)) {
                selection.select_item (position, true);
            }
            var m = new Menu ();
            var copy_item = new MenuItem (L.t ("Copy"), "log.copy");
            copy_item.set_attribute_value ("accel", new Variant.string ("<Control>c"));
            m.append_item (copy_item);
            var all_item = new MenuItem (L.t ("Select All"), "log.select-all");
            all_item.set_attribute_value ("accel", new Variant.string ("<Control>a"));
            m.append_item (all_item);
            // A new menu for each click, hung on the page: GTK 4.14 cut the
            // last item off a menu given another model, and off one on the list.
            if (menu != null) {
                menu.unparent ();
            }
            menu = new Gtk.PopoverMenu.from_model (m);
            menu.has_arrow = false;
            menu.halign = Gtk.Align.START;
            menu.set_parent (root);
            // Closed with Escape too, the keys go back to the list.
            menu.closed.connect (() => list.grab_focus ());
            Graphene.Point at;
            row.compute_point (root, Graphene.Point () { x = (float) x, y = (float) y }, out at);
            menu.pointing_to = Gdk.Rectangle () { x = (int) at.x, y = (int) at.y, width = 1, height = 1 };
            menu.popup ();
        }
    }
}
