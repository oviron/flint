// Servers come in as text: pasted, read from a file, dropped onto the
// window, or read from the QR codes of a picture. A single web address is
// a subscription.
public class Flint.Importer : Object {
    unowned ServersPage page;
    Agent agent { get { return page.agent; } }

    /// A profile or a rules file is small; anything larger is not one.
    public const int64 LIMIT = 1 << 20;
    const string[] PICTURES = { ".png", ".jpg", ".jpeg", ".bmp", ".gif", ".tif", ".tiff", ".webp" };

    public Importer (ServersPage page) {
        this.page = page;
    }

    public static bool is_picture (string name) {
        var lower = name.down ();
        foreach (var ext in PICTURES) {
            if (lower.has_suffix (ext)) {
                return true;
            }
        }
        return false;
    }

    /// Files and text dropped onto the page are imported.
    public void accept_drops (Gtk.Widget target) {
        Ui.accept_drops (target, from_file_at, import_text);
    }

    public void from_clipboard () {
        var clipboard = Gdk.Display.get_default ().get_clipboard ();
        var formats = clipboard.formats;
        // A copied picture of a QR code is a server too: a screenshot, a photo.
        if (!formats.contain_gtype (typeof (string)) && formats.contain_gtype (typeof (Gdk.Texture)) && Qr.available) {
            clipboard.read_texture_async.begin (null, (obj, res) => {
                try {
                    var texture = clipboard.read_texture_async.end (res);
                    if (texture != null) {
                        import_picture (texture);
                    }
                } catch (Error e) {
                    Ui.say.begin (L.t ("The clipboard could not be read"), e.message);
                }
            });
            return;
        }
        clipboard.read_text_async.begin (null, (obj, res) => {
            string? text = null;
            try {
                text = clipboard.read_text_async.end (res);
            } catch (Error e) {
                if (!(e is IOError.NOT_SUPPORTED)) {
                    Ui.say.begin (L.t ("The clipboard could not be read"), e.message);
                    return;
                }
            }
            if (text == null || text.strip () == "") {
                Ui.say.begin (L.t ("The clipboard has no text"), L.t ("Copy a server link first: in Throne, right-click a profile and copy it as a link."));
                return;
            }
            import_text (text);
        });
    }

    public void from_file () {
        var dialog = new Gtk.FileDialog ();
        string[] patterns = { "*.txt", "*.json", "*.yaml", "*.yml", "*.conf" };
        var lists = Ui.file_filter (string.joinv (";", patterns), patterns);
        Gtk.FileFilter[] filters = { lists };
        if (Qr.available) {
            var pictures = new Gtk.FileFilter ();
            pictures.add_pixbuf_formats ();
            pictures.name = L.t ("Pictures");
            filters += pictures;
        }
        dialog.filters = Ui.file_filters (filters);
        dialog.default_filter = lists;
        dialog.open.begin ((Gtk.Window) page.view.get_root (), null, (obj, res) => {
            try {
                var file = dialog.open.end (res);
                if (file != null) {
                    from_file_at (file);
                }
            } catch (Error e) {
                // Dismissed: nothing to say.
            }
        });
    }

    void from_file_at (File file) {
        var name = file.get_basename () ?? "";
        if (is_picture (name) && Qr.available) {
            Qr.read_file.begin (file, (obj, res) => {
                try {
                    import_codes (Qr.read_file.end (res));
                } catch (Error e) {
                    Ui.say.begin (L.t ("The picture could not be read"), e.message);
                }
            });
            return;
        }
        read_file.begin (file);
    }

    async void read_file (File file) {
        var text = yield Ui.read_small_file (file, LIMIT, L.t ("Nothing was imported"));
        if (text != null) {
            import_text (text);
        }
    }

    /// Reads the QR codes of a picture and imports what they say.
    void import_picture (Gdk.Texture picture) {
        Qr.read.begin (picture, (obj, res) => {
            try {
                import_codes (Qr.read.end (res));
            } catch (Error e) {
                Ui.say.begin (L.t ("The picture could not be read"), e.message);
            }
        });
    }

    void import_codes (string[] codes) {
        if (codes.length == 0) {
            Ui.say.begin (L.t ("No QR code was found in the picture"));
        } else {
            import_text (string.joinv ("\n", codes));
        }
    }

    /// The text when it is one web address or happ://add/ link and nothing more.
    public static string? subscription_url (string text) {
        var trimmed = text.strip ();
        if (trimmed == "" || "\n" in trimmed || "\r" in trimmed) {
            return null;
        }
        if (trimmed.down ().has_prefix ("happ://add/") && trimmed.length > "happ://add/".length) {
            return trimmed;
        }
        try {
            var uri = Uri.parse (trimmed, UriFlags.NONE);
            var scheme = uri.get_scheme ().down ();
            if ((scheme != "http" && scheme != "https") || uri.get_host () == null || uri.get_host () == "") {
                return null;
            }
        } catch (Error e) {
            return null;
        }
        return trimmed;
    }

    public void import_text (string text) {
        // The files are held to the same limit; the agent takes no line
        // longer than 16 MB and would drop the connection instead of saying so.
        if (text.length > LIMIT) {
            Ui.say.begin (L.t ("Nothing was imported"), L.t ("The text is larger than 1 MB: a list of servers is smaller."));
            return;
        }
        var url = subscription_url (text);
        if (url != null) {
            page.subscriptions.add (url);
            return;
        }
        var r = new Request ("import");
        r.text = text;
        agent.do.begin (r, true, (obj, res) => {
            report_import (agent.do.end (res), L.t ("Nothing was imported"), 0);
        });
    }

    /// Reports any import or subscription failures or warnings; clean imports stay quiet.
    public static void report_import (Reply reply, string not_done, int max_entries = 8) {
        var imported = reply.imported != null ? reply.imported.imported.length : 0;
        var failed = reply.imported != null ? reply.imported.failed : new GenericArray<Failure> ();
        var warnings = reply.imported != null ? reply.imported.warnings : new GenericArray<ImportWarning> ();
        if (reply.ok && failed.length == 0 && warnings.length == 0) {
            return;
        }
        string[] lines = {};
        if (!reply.ok) {
            lines += reply.error;
        }
        var limit = max_entries > 0 ? int.min ((int) failed.length, max_entries) : (int) failed.length;
        for (int i = 0; i < limit; i++) {
            lines += L.f ("Entry %d: %@", failed[i].entry, failed[i].reason);
        }
        var warn_limit = max_entries > 0 ? int.min ((int) warnings.length, max_entries) : (int) warnings.length;
        for (int i = 0; i < warn_limit; i++) {
            lines += "%s: %s".printf (warnings[i].name, warnings[i].reason);
        }
        string title;
        if (reply.ok && failed.length == 0) {
            title = L.f ("Imported %d", imported);
        } else {
            title = reply.ok && (imported > 0 || max_entries > 0)
                ? L.f ("Imported %d, not imported %d", imported, failed.length)
                : not_done;
        }
        Ui.say.begin (title, string.joinv ("\n\n", lines));
    }
}
