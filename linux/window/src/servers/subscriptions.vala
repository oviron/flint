// Subscriptions: groups of servers read from an address the provider gave.
public class Flint.Subscriptions : Object {
    unowned ServersPage page;
    Agent agent { get { return page.agent; } }

    public Subscriptions (ServersPage page) {
        this.page = page;
    }

    static Adw.EntryRow field (string title, string text = "") {
        var row = new Adw.EntryRow ();
        row.title = title;
        row.text = text;
        return row;
    }

    static Gtk.ListBox fields (Adw.EntryRow[] rows) {
        var box = new Gtk.ListBox ();
        box.selection_mode = Gtk.SelectionMode.NONE;
        box.add_css_class ("boxed-list");
        foreach (var r in rows) {
            box.append (r);
        }
        return box;
    }

    /// Asks for the address of a subscription and adds it.
    public void add (string? prefill) {
        var address = field ("https://");
        address.input_purpose = Gtk.InputPurpose.URL;
        var name = field (L.t ("Name (optional)"));
        var dialog = new Adw.AlertDialog (L.t ("Add a Subscription"), L.t ("The address your provider gave you. Flint reads the list of servers from it and keeps it up to date."));
        dialog.extra_child = fields ({ address, name });
        dialog.add_response ("cancel", L.t ("Cancel"));
        dialog.add_response ("add", L.t ("Add"));
        dialog.set_response_appearance ("add", Adw.ResponseAppearance.SUGGESTED);
        dialog.default_response = "add";
        dialog.close_response = "cancel";
        address.changed.connect (() => dialog.set_response_enabled ("add", address.text.strip () != ""));
        address.activates_default = true;
        name.activates_default = true;
        if (prefill != null) {
            address.text = prefill;
        } else {
            dialog.set_response_enabled ("add", false);
            // A copied address is most likely the one to add.
            var clipboard = Gdk.Display.get_default ().get_clipboard ();
            if (clipboard.formats.contain_gtype (typeof (string))) {
                clipboard.read_text_async.begin (null, (obj, res) => {
                    try {
                        var text = clipboard.read_text_async.end (res);
                        var copied = text != null ? Importer.subscription_url (text) : null;
                        if (copied != null && address.text == "") {
                            address.text = copied;
                        }
                    } catch (Error e) {
                    }
                });
            }
        }
        Ui.choose.begin (dialog, (obj, res) => {
            if (Ui.choose.end (res) != "add") {
                return;
            }
            var r = new Request ("subAdd");
            r.name = name.text;
            r.text = address.text.strip ();
            agent.subscription.begin (r, (o, rs) => {
                var reply = agent.subscription.end (rs);
                var failed = reply.imported != null ? reply.imported.failed : new GenericArray<Failure> ();
                if (reply.ok && failed.length == 0) {
                    return;
                }
                string[] lines = {};
                if (!reply.ok) {
                    lines += reply.error;
                }
                for (int i = 0; i < failed.length && i < 8; i++) {
                    lines += L.f ("Entry %d: %@", failed[i].entry, failed[i].reason);
                }
                var imported = reply.imported != null ? reply.imported.imported.length : 0;
                var title = reply.ok ? L.f ("Imported %d, not imported %d", imported, failed.length) : L.t ("The subscription was not added");
                Ui.say.begin (title, string.joinv ("\n\n", lines));
            });
        });
    }

    public void update (string name) {
        if (agent.s.is_updating (name)) {
            return;
        }
        var r = new Request ("subUpdate");
        r.name = name;
        agent.subscription.begin (r, (obj, res) => {
            var reply = agent.subscription.end (res);
            if (!reply.ok) {
                Ui.say.begin (L.f ("The subscription “%@” was not updated", name), reply.error);
            }
        });
    }

    public void edit (string name) {
        var sub = agent.s.view.subscription (name);
        if (sub == null) {
            return;
        }
        var address = field (L.t ("New address (leave empty to keep)"));
        address.input_purpose = Gtk.InputPurpose.URL;
        var client = field (L.t ("Client name told to the provider"), sub.agent);
        var every = field (L.t ("Hours between updates (empty: as the provider says)"), sub.every > 0 ? sub.every.to_string () : "");
        every.input_purpose = Gtk.InputPurpose.DIGITS;
        var skip = field (L.t ("Leave out servers with these words, comma-separated"), sub.skip);
        var dialog = new Adw.AlertDialog (L.f ("Subscription “%@”", name), sub.host);
        dialog.extra_child = fields ({ address, client, every, skip });
        dialog.add_response ("cancel", L.t ("Cancel"));
        dialog.add_response ("save", L.t ("Save"));
        dialog.set_response_appearance ("save", Adw.ResponseAppearance.SUGGESTED);
        dialog.default_response = "save";
        dialog.close_response = "cancel";
        Ui.choose.begin (dialog, (obj, res) => {
            if (Ui.choose.end (res) != "save") {
                return;
            }
            var hours = int.parse (every.text.strip ());
            var r = new Request ("subEdit");
            r.name = name;
            r.text = address.text.strip ();
            r.agent = client.text;
            r.every = hours.to_string ();
            r.skip = skip.text;
            agent.subscription.begin (r, (o, rs) => {
                var reply = agent.subscription.end (rs);
                if (!reply.ok) {
                    Ui.say.begin (L.f ("The subscription “%@” was not updated", name), reply.error);
                }
            });
        });
    }

    public void remove (string name) {
        Ui.ask.begin (L.f ("Delete the subscription “%@”?", name), L.t ("Its servers will be deleted with it."), L.t ("Delete"), true, (obj, res) => {
            if (!Ui.ask.end (res)) {
                return;
            }
            var r = new Request ("subRemove");
            r.name = name;
            agent.do.begin (r, false);
        });
    }
}
