namespace Flint.Telemetry {
    public async void ask_consent (MainWindow window) {
        var dialog = new Adw.AlertDialog (L.t ("Help Improve Flint?"),
            L.t ("Flint can send its developers crash reports and usage statistics. Neither holds your servers, the sites you open or anything that identifies you or this computer. You can change this in Settings at any time."));
        dialog.add_response ("no", L.t ("Don't Send"));
        dialog.add_response ("crashes", L.t ("Send Crash Reports"));
        dialog.add_response ("all", L.t ("Send Reports and Statistics"));
        dialog.set_response_appearance ("all", Adw.ResponseAppearance.SUGGESTED);
        // Dismissing the question leaves it unanswered.
        dialog.close_response = "close";
        var state = window.agent.app.telemetry;
        if (state != null && state.privacy != "") {
            var privacy = state.privacy;
            var link = new Gtk.LinkButton.with_label (privacy, L.t ("What Is Sent…"));
            link.halign = Gtk.Align.CENTER;
            link.activate_link.connect (() => {
                Ui.open_uri.begin (window, privacy);
                return true;
            });
            dialog.extra_child = link;
        }
        var answer = yield Ui.choose (dialog);
        if (answer == "no" || answer == "crashes" || answer == "all") {
            var reply = yield window.agent.consent (answer != "no", answer == "all");
            if (!reply.ok) {
                Ui.toast (Markup.escape_text (reply.error));
            }
        }
    }
}

// A banner with room for two actions and a crash summary.
public class Flint.CrashBanner : Gtk.Box {
    Agent agent;
    Gtk.Label heading;
    Gtk.Label description;
    Gtk.Label count;
    Gtk.Label summary;
    Gtk.Button send;
    Gtk.Button discard;
    bool working;

    public CrashBanner (Agent agent) {
        Object (orientation: Gtk.Orientation.VERTICAL, spacing: 6);
        this.agent = agent;
        add_css_class ("card");
        add_css_class ("crash-banner");
        margin_start = margin_end = 12;
        margin_bottom = 10;
        visible = false;

        heading = Ui.label ("", { "heading" });
        heading.wrap = true;
        description = Ui.label ("");
        description.wrap = true;
        count = Ui.label ("");
        count.wrap = true;
        summary = Ui.label ("", { "dim-label", "caption" });
        summary.wrap = true;
        summary.wrap_mode = Pango.WrapMode.WORD_CHAR;
        summary.lines = 2;
        summary.ellipsize = Pango.EllipsizeMode.END;
        append (heading);
        append (description);
        append (count);
        append (summary);

        var buttons = new Gtk.Box (Gtk.Orientation.HORIZONTAL, 6);
        buttons.halign = Gtk.Align.END;
        discard = new Gtk.Button ();
        discard.clicked.connect (() => act.begin ("discardCrashes"));
        send = new Gtk.Button ();
        send.add_css_class ("suggested-action");
        send.clicked.connect (() => act.begin ("sendCrashes"));
        buttons.append (discard);
        buttons.append (send);
        append (buttons);
    }

    public void update () {
        var state = agent.app.telemetry;
        if (state == null || !state.enabled || state.pending.length == 0) {
            visible = false;
            return;
        }
        heading.label = L.t ("Flint quit unexpectedly");
        description.label = L.t ("Send a report to the developers? It holds the error and where in Flint it happened, without your servers or sites.");
        count.visible = state.pending.length > 1;
        count.label = L.f ("Crashes kept on this computer: %d", (int) state.pending.length);
        // The host sends the newest crash first.
        summary.label = state.pending[0].summary;
        summary.visible = summary.label != "";
        send.label = L.t ("Send");
        discard.label = L.t ("Don't Send");
        send.sensitive = discard.sensitive = !working;
        visible = true;
    }

    async void act (string action) {
        working = true;
        update ();
        var reply = yield agent.ask (action);
        working = false;
        update ();
        if (!reply.ok) {
            Ui.toast (Markup.escape_text (reply.error));
        }
    }
}

public class Flint.ReportDialog : Adw.Dialog {
    Agent agent;
    Gtk.TextView editor;
    Gtk.CheckButton attach;
    Gtk.Button send;
    Gtk.Button cancel;
    Gtk.Label problem;
    Gtk.Spinner spinner;
    bool sending;

    public ReportDialog (Agent agent) {
        this.agent = agent;
        title = L.t ("Report a Problem");
        content_width = 480;

        cancel = new Gtk.Button.with_label (L.t ("Cancel"));
        cancel.clicked.connect (() => close ());
        send = new Gtk.Button.with_label (L.t ("Send"));
        send.add_css_class ("suggested-action");
        send.sensitive = false;
        send.clicked.connect (() => submit.begin ());
        spinner = new Gtk.Spinner ();
        spinner.visible = false;
        var bar = new Adw.HeaderBar ();
        bar.show_start_title_buttons = false;
        bar.show_end_title_buttons = false;
        bar.pack_start (cancel);
        bar.pack_end (send);
        bar.pack_end (spinner);

        var instructions = Ui.label (L.t ("Describe what went wrong. Flint's developers get the text as written."));
        instructions.wrap = true;
        editor = new Gtk.TextView ();
        editor.wrap_mode = Gtk.WrapMode.WORD_CHAR;
        editor.accepts_tab = false;
        editor.top_margin = editor.bottom_margin = 8;
        editor.left_margin = editor.right_margin = 10;
        editor.update_property (Gtk.AccessibleProperty.LABEL, instructions.label, -1);
        editor.buffer.changed.connect (() => send.sensitive = !sending && editor.buffer.text.strip () != "");
        var field = new Gtk.ScrolledWindow ();
        field.hscrollbar_policy = Gtk.PolicyType.NEVER;
        field.height_request = 140;
        field.child = editor;
        field.add_css_class ("card");
        field.overflow = Gtk.Overflow.HIDDEN;

        attach = new Gtk.CheckButton.with_label (L.t ("Attach the log"));
        var note = Ui.label (L.t ("The log can name your servers and groups. Addresses, links and keys are removed from it."),
            { "dim-label", "caption" });
        note.wrap = true;
        problem = Ui.label ("", { "error" });
        problem.wrap = true;
        problem.wrap_mode = Pango.WrapMode.WORD_CHAR;
        problem.selectable = true;
        problem.visible = false;

        var column = new Gtk.Box (Gtk.Orientation.VERTICAL, 8);
        column.margin_start = column.margin_end = 18;
        column.margin_top = 6;
        column.margin_bottom = 18;
        column.append (instructions);
        column.append (field);
        column.append (attach);
        column.append (note);
        column.append (problem);
        var scroller = new Gtk.ScrolledWindow ();
        scroller.hscrollbar_policy = Gtk.PolicyType.NEVER;
        scroller.propagate_natural_height = true;
        scroller.child = column;
        var view = new Adw.ToolbarView ();
        view.add_top_bar (bar);
        view.content = scroller;
        child = view;
        focus_widget = editor;
    }

    void set_sending (bool on) {
        sending = on;
        spinner.visible = spinner.spinning = on;
        can_close = cancel.sensitive = editor.editable = attach.sensitive = !on;
        send.sensitive = !on && editor.buffer.text.strip () != "";
    }

    async void submit () {
        var text = editor.buffer.text;
        if (sending || text.strip () == "") {
            return;
        }
        problem.visible = false;
        set_sending (true);
        var reply = yield agent.report (text, attach.active);
        set_sending (false);
        if (reply.ok) {
            close ();
            Ui.toast (L.t ("The report was sent. Thank you!"));
        } else {
            problem.label = L.t ("Could not send the report") + "\n" + reply.error;
            problem.visible = true;
            problem.announce (problem.label, Gtk.AccessibleAnnouncementPriority.HIGH);
        }
    }
}
