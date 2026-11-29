// The dialog a policy is written in: three lists for most people, the rules
// themselves for those who want the order in their own hands, as
// PolicyEditor.cs and PolicyEditor.swift draw it.
public class Flint.PolicyEditor : Adw.Dialog {
    unowned Agent agent;
    // The name of the policy edited; null makes a new one.
    string? original;

    Adw.EntryRow name_row;
    Gtk.ToggleButton as_lists;
    Gtk.ToggleButton as_rules;
    Gtk.Box lists;
    Gtk.TextView direct;
    Gtk.TextView proxy;
    Gtk.TextView block;
    Adw.ComboRow rest;
    Gtk.Widget rules_field;
    Gtk.TextView rules;
    Gtk.Label problem;
    Gtk.Button save;
    Gtk.Button cancel;
    Gtk.Box body;
    bool saving;

    public static PolicyEditor open (MainWindow window, PolicyDocument doc, string? original) {
        var editor = new PolicyEditor (window.agent, doc, original);
        editor.present (window);
        // libadwaita 1.5 leaves the focus behind a dialog that has nothing
        // taking it by itself: it goes where the writing starts.
        editor.focus_widget = original == null ? (Gtk.Widget) editor.name_row : (editor.as_lists.active ? editor.direct : editor.rules);
        return editor;
    }

    PolicyEditor (Agent agent, PolicyDocument doc, string? original) {
        this.agent = agent;
        this.original = original;
        title = original == null ? L.t ("New Policy") : L.f ("Policy “%@”", doc.name);
        content_width = 560;
        content_height = 660;

        cancel = new Gtk.Button.with_label (L.t ("Cancel"));
        cancel.clicked.connect (() => close ());
        save = new Gtk.Button.with_label (L.t ("Save"));
        save.add_css_class ("suggested-action");
        save.clicked.connect (save_policy);
        default_widget = save;
        var bar = new Adw.HeaderBar ();
        bar.show_start_title_buttons = false;
        bar.show_end_title_buttons = false;
        bar.pack_start (cancel);
        bar.pack_end (save);

        // Lists or rules. Rules that are not in the order of lists cannot be
        // shown as lists without changing what they mean.
        as_lists = new Gtk.ToggleButton.with_label (L.t ("Lists"));
        as_rules = new Gtk.ToggleButton.with_label (L.t ("Rules"));
        as_rules.group = as_lists;
        as_lists.sensitive = doc.listed;
        var tabs = new Gtk.Box (Gtk.Orientation.HORIZONTAL, 0);
        tabs.add_css_class ("linked");
        tabs.halign = Gtk.Align.CENTER;
        tabs.append (as_lists);
        tabs.append (as_rules);

        name_row = new Adw.EntryRow ();
        name_row.title = L.t ("Name: letters, digits and dashes");
        name_row.text = doc.name;
        name_row.activates_default = true;
        var name_box = boxed (name_row);
        name_box.visible = original == null;

        direct = editor (doc.direct, L.t ("Directly"));
        proxy = editor (doc.proxy, L.t ("Through the server"));
        block = editor (doc.block, L.t ("Refuse"));
        lists = new Gtk.Box (Gtk.Orientation.VERTICAL, 6);
        list_field (L.t ("Directly"), direct, "teal", "go-next-symbolic");
        list_field (L.t ("Through the server"), proxy, "indigo", "security-high-symbolic");
        list_field (L.t ("Refuse"), block, "red", "action-unavailable-symbolic");
        rest = new Adw.ComboRow ();
        rest.title = L.t ("Everything else goes");
        rest.model = new Gtk.StringList ({ L.t ("through the server"), L.t ("directly") });
        rest.selected = doc.rest == "DIRECT" ? 1 : 0;
        var rest_box = boxed (rest);
        rest_box.margin_top = 6;
        lists.append (rest_box);
        var hint = Ui.label (L.t ("One per line. A name stands for itself and everything under it: example.com, .ru. A network: 10.0.0.0/8. Or say the kind: domain:exact.example, keyword:word, geosite:youtube, geoip:us."), { "dim-label", "caption" });
        hint.wrap = true;
        hint.margin_top = 6;
        lists.append (hint);

        rules = editor (doc.text, L.t ("Rules"));
        rules_field = scrolled (rules);
        rules_field.vexpand = true;
        rules_field.height_request = 330;

        var column = new Gtk.Box (Gtk.Orientation.VERTICAL, 12);
        column.margin_top = 6;
        column.margin_bottom = 18;
        column.margin_start = 18;
        column.margin_end = 18;
        column.append (tabs);
        column.append (name_box);
        column.append (lists);
        column.append (rules_field);
        var scroller = new Gtk.ScrolledWindow ();
        scroller.hscrollbar_policy = Gtk.PolicyType.NEVER;
        scroller.vexpand = true;
        scroller.child = column;

        // What the engine found wrong stays in sight below the fields.
        problem = Ui.label ("", { "error" });
        problem.wrap = true;
        problem.wrap_mode = Pango.WrapMode.WORD_CHAR;
        problem.selectable = true;
        problem.margin_top = 10;
        problem.margin_bottom = 10;
        problem.margin_start = 18;
        problem.margin_end = 18;
        problem.visible = false;

        // Under the scroller rather than a bottom bar of the view: libadwaita
        // 1.5 gives a bar the height of one line, and a wrapped one was cut.
        body = new Gtk.Box (Gtk.Orientation.VERTICAL, 0);
        body.append (scroller);
        body.append (problem);
        var view = new Adw.ToolbarView ();
        view.add_top_bar (bar);
        view.content = body;
        child = view;

        (doc.listed ? as_lists : as_rules).active = true;
        as_lists.toggled.connect (switched);
        switched ();

        // Enter saves from the name; Ctrl+Enter saves from anywhere, the
        // fields of lines included.
        var keys = new Gtk.ShortcutController ();
        keys.propagation_phase = Gtk.PropagationPhase.CAPTURE;
        keys.add_shortcut (new Gtk.Shortcut (
            Gtk.ShortcutTrigger.parse_string ("<Control>Return|<Control>KP_Enter"),
            new Gtk.CallbackAction (() => {
                save_policy ();
                return true;
            })));
        add_controller (keys);
    }

    static Gtk.ListBox boxed (Gtk.Widget row) {
        var box = new Gtk.ListBox ();
        box.selection_mode = Gtk.SelectionMode.NONE;
        box.add_css_class ("boxed-list");
        box.append (row);
        return box;
    }

    /// A plain field for lines of names and rules: fixed pitch, and none of
    /// the help a text field gives to prose. Tab moves on to the next control.
    static Gtk.TextView editor (string text, string label) {
        var view = new Gtk.TextView ();
        view.buffer.text = text;
        view.monospace = true;
        view.accepts_tab = false;
        view.wrap_mode = Gtk.WrapMode.WORD_CHAR;
        view.top_margin = 8;
        view.bottom_margin = 8;
        view.left_margin = 10;
        view.right_margin = 10;
        view.input_hints = Gtk.InputHints.NO_SPELLCHECK | Gtk.InputHints.NO_EMOJI;
        view.update_property (Gtk.AccessibleProperty.LABEL, label, -1);
        return view;
    }

    static Gtk.ScrolledWindow scrolled (Gtk.TextView view) {
        var scroller = new Gtk.ScrolledWindow ();
        scroller.hscrollbar_policy = Gtk.PolicyType.NEVER;
        scroller.child = view;
        scroller.add_css_class ("card");
        scroller.add_css_class ("policy-field");
        scroller.overflow = Gtk.Overflow.HIDDEN;
        return scroller;
    }

    void list_field (string label, Gtk.TextView view, string tint, string icon) {
        var heading = new Gtk.Box (Gtk.Orientation.HORIZONTAL, 8);
        heading.append (PoliciesPage.tile (icon, tint, 20));
        heading.append (Ui.label (label, { "heading" }));
        heading.margin_top = 6;
        lists.append (heading);
        var field = scrolled (view);
        field.height_request = 88;
        lists.append (field);
    }

    void switched () {
        lists.visible = as_lists.active;
        rules_field.visible = !as_lists.active;
        problem.visible = false;
    }

    static string lines (Gtk.TextView view) {
        return view.buffer.text;
    }

    void show_problem (string text) {
        problem.label = text;
        problem.visible = true;
        problem.announce (text, Gtk.AccessibleAnnouncementPriority.HIGH);
    }

    void set_busy (bool on) {
        saving = on;
        can_close = !on;
        save.sensitive = !on;
        cancel.sensitive = !on;
        body.sensitive = !on;
    }

    /// The dialog stays open until the engine took the policy.
    void save_policy () {
        if (saving) {
            return;
        }
        var slug = PoliciesPage.slug (original ?? name_row.text);
        if (slug == "") {
            show_problem (L.t ("Give the policy a name."));
            name_row.grab_focus ();
            return;
        }
        // A new policy does not take the place of one there is: the engine
        // would write over it.
        if (original == null && PoliciesPage.exists (agent, slug)) {
            show_problem (L.f ("There is already a policy named “%@”.", slug));
            name_row.grab_focus ();
            return;
        }
        Request r;
        if (as_lists.active) {
            r = new Request ("policyWriteLists");
            r.direct = lines (direct);
            r.proxy = lines (proxy);
            r.block = lines (block);
            r.rest = rest.selected == 1 ? "DIRECT" : "PROXY";
        } else {
            r = new Request ("policyWrite");
            r.text = lines (rules);
        }
        r.name = slug;
        // The agent drops a line longer than 16 MB instead of answering it;
        // written as JSON, a line break takes two bytes.
        var size = (r.text ?? "").length + (r.direct ?? "").length + (r.proxy ?? "").length + (r.block ?? "").length;
        if (size > 7 * Importer.LIMIT) {
            show_problem (L.t ("The policy is too large to save."));
            return;
        }
        // What was sent is what gets saved: nothing changes or closes the
        // dialog until the engine answers.
        set_busy (true);
        agent.change.begin (r, true, (obj, res) => {
            var reply = agent.change.end (res);
            set_busy (false);
            if (!reply.ok) {
                show_problem (reply.error);
                return;
            }
            force_close ();
        });
    }
}
