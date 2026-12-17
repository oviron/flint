// The log page: what the helper and the core wrote, the place to look when
// something does not connect, as LogPage.cs and LogView.swift draw it.
public class Flint.LogView : Object, Flint.Page {
    struct Entry {
        string lower;
        string time;
        string text;
        string look;
    }

    unowned MainWindow window;
    Gtk.Box root;
    Gtk.Stack stack;
    Gtk.ScrolledWindow scroller;
    Gtk.TextView text_view;
    Gtk.TextBuffer buf;
    Gtk.TextMark end_mark;
    Gtk.TextTag tag_dim;
    Gtk.TextTag tag_warning;
    Gtk.TextTag tag_error;
    Adw.StatusPage empty;

    Entry[] entries = {};
    string raw = "";
    bool read_once;
    bool reading;
    uint timer;
    ulong theme_sig;
    string needle = "";

    public string name { get { return "log"; } }
    public Gtk.Widget view { get { return root; } }
    public string title { owned get { return L.t ("Log"); } }
    public bool searchable { get { return true; } }

    public LogView (MainWindow window) {
        this.window = window;

        text_view = new Gtk.TextView ();
        text_view.editable = false;
        text_view.cursor_visible = false;
        text_view.monospace = true;
        text_view.wrap_mode = Gtk.WrapMode.WORD_CHAR;
        text_view.top_margin = 6;
        text_view.bottom_margin = 12;
        text_view.left_margin = 16;
        text_view.right_margin = 16;
        text_view.pixels_below_lines = 2;
        text_view.add_css_class ("log-view");
        text_view.update_property (Gtk.AccessibleProperty.LABEL, L.t ("Log"), -1);

        buf = text_view.buffer;
        Gtk.TextIter end;
        buf.get_end_iter (out end);
        end_mark = buf.create_mark ("end", end, false);
        tag_dim = buf.create_tag ("dim");
        tag_warning = buf.create_tag ("warning");
        tag_error = buf.create_tag ("error");
        apply_colors ();
        theme_sig = Adw.StyleManager.get_default ().notify["dark"].connect (apply_colors);

        scroller = new Gtk.ScrolledWindow ();
        scroller.add_css_class ("undershoot-top");
        scroller.hscrollbar_policy = Gtk.PolicyType.NEVER;
        scroller.overlay_scrolling = false;
        scroller.vexpand = true;
        scroller.child = text_view;

        empty = new Adw.StatusPage ();
        empty.vexpand = true;

        stack = new Gtk.Stack ();
        stack.vexpand = true;
        stack.add_named (scroller, "list");
        stack.add_named (empty, "empty");

        root = new Gtk.Box (Gtk.Orientation.VERTICAL, 0);
        root.append (stack);
    }

    void apply_colors () {
        var dark = Adw.StyleManager.get_default ().dark;
        tag_dim.foreground = dark ? "#9a9996" : "#5e5c64";
        tag_warning.foreground = dark ? "#f8e45c" : "#ae7b03";
        tag_error.foreground = dark ? "#ff7b63" : "#c01c28";
    }

    /// The log is read only while the page is in front.
    public void shown () {
        read ();
        if (timer == 0) {
            timer = Timeout.add_seconds (2, () => {
                if (text_view.get_mapped ()) {
                    read ();
                }
                return Source.CONTINUE;
            });
        }
    }

    public void hidden () {
        stop ();
    }

    public void close () {
        stop ();
        if (theme_sig != 0) {
            Adw.StyleManager.get_default ().disconnect (theme_sig);
            theme_sig = 0;
        }
    }

    void stop () {
        if (timer != 0) {
            Source.remove (timer);
            timer = 0;
        }
    }

    public void search (string text) {
        var next = text.strip ().casefold ();
        if (next == needle) {
            return;
        }
        needle = next;
        render (true);
    }

    public void update (bool force) {
        if (force && read_once) {
            render (at_end ());
        }
    }

    void read () {
        if (reading) {
            return;
        }
        reading = true;
        window.agent.aside.begin (new Request ("log"), (o, res) => {
            var reply = window.agent.aside.end (res);
            reading = false;
            if (reply.error != "" || (read_once && reply.log == raw)) {
                return;
            }
            read_once = true;
            raw = reply.log;
            var follow = at_end ();
            parse_lines ();
            render (follow);
        });
    }

    void parse_lines () {
        Entry[] next = {};
        foreach (unowned string line in raw.split ("\n")) {
            var l = line.has_suffix ("\r") ? line.substring (0, line.length - 1) : line;
            if (l != "") {
                next += parse_entry (l);
            }
        }
        entries = (owned) next;
    }

    static Entry parse_entry (string line) {
        var e = Entry () { lower = line.casefold (), time = "", text = line, look = "" };
        if (line.has_prefix ("time=\"")) {
            var level = line.index_of ("\" level=");
            var message = line.index_of (" msg=\"");
            if (level > 0 && message > level) {
                var stamp = line.substring (6, level - 6);
                var t = stamp.index_of_char ('T');
                e.time = t >= 0 ? stamp.substring (t + 1) : stamp;
                if (e.time.length > 8) {
                    e.time = e.time.substring (0, 8);
                }
                var name = line.substring (level + 8, message - level - 8);
                var body = line.substring (message + 6);
                if (body.has_suffix ("\"")) {
                    body = body.substring (0, body.length - 1);
                }
                e.text = body.replace ("\\\"", "\"");
                switch (name) {
                case "warning": e.look = "warning"; break;
                case "error":
                case "fatal": e.look = "error"; break;
                case "debug": e.look = "dim"; break;
                }
                return e;
            }
        }
        if (line.length > 20 && line[4] == '/') {
            e.time = line.substring (11, 8);
            e.text = line.substring (20);
            if ("died" in e.text || "did not" in e.text || e.text.has_prefix ("guard:") || e.text.has_prefix ("system proxy:")) {
                e.look = "warning";
            }
            return e;
        }
        e.look = "dim";
        return e;
    }

    bool at_end () {
        var adj = scroller.vadjustment;
        return adj.upper <= adj.page_size || adj.value >= adj.upper - adj.page_size - 20;
    }

    void render (bool follow) {
        buf.set_text ("", 0);
        Gtk.TextIter iter;
        buf.get_end_iter (out iter);
        int shown = 0;
        for (int i = 0; i < entries.length; i++) {
            unowned Entry e = entries[i];
            if (needle != "" && !(needle in e.lower)) {
                continue;
            }
            if (shown > 0) {
                buf.insert (ref iter, "\n", 1);
            }
            if (e.time != "") {
                buf.insert_with_tags (ref iter, e.time + "  ", -1, tag_dim);
            }
            Gtk.TextTag? tag = e.look == "warning" ? tag_warning : e.look == "error" ? tag_error : e.look == "dim" ? tag_dim : null;
            if (tag != null) {
                buf.insert_with_tags (ref iter, e.text, -1, tag);
            } else {
                buf.insert (ref iter, e.text, -1);
            }
            shown++;
        }
        if (shown == 0) {
            if (entries.length == 0) {
                Ui.show_empty (empty, stack, "text-x-generic-symbolic", L.t ("The log is empty"), L.t ("The core writes here once something runs."));
            } else {
                Ui.show_empty (empty, stack, "system-search-symbolic", L.t ("Nothing matches the search"));
            }
            return;
        }
        stack.visible_child_name = "list";
        if (follow) {
            buf.move_mark (end_mark, iter);
            text_view.scroll_mark_onscreen (end_mark);
        }
    }
}
