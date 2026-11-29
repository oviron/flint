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
        var drop = new Gtk.DropTarget (Type.INVALID, Gdk.DragAction.COPY);
        drop.set_gtypes ({ typeof (Gdk.FileList), typeof (string) });
        drop.drop.connect ((value, x, y) => {
            if (value.holds (typeof (Gdk.FileList))) {
                var files = ((Gdk.FileList) value.get_boxed ()).get_files ();
                if (files != null) {
                    from_file_at (files.data);
                }
                return true;
            }
            if (value.holds (typeof (string))) {
                var text = value.get_string ();
                if (text != null && text.strip () != "") {
                    import_text (text);
                }
                return true;
            }
            return false;
        });
        target.add_controller (drop);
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
        var filters = new ListStore (typeof (Gtk.FileFilter));
        var lists = new Gtk.FileFilter ();
        string[] patterns = { "*.txt", "*.json", "*.yaml", "*.yml", "*.conf" };
        lists.name = string.joinv (";", patterns);
        foreach (var p in patterns) {
            lists.add_pattern (p);
        }
        filters.append (lists);
        if (Qr.available) {
            var pictures = new Gtk.FileFilter ();
            pictures.add_pixbuf_formats ();
            pictures.name = L.t ("Pictures");
            filters.append (pictures);
        }
        var any = new Gtk.FileFilter ();
        any.name = L.t ("All Files");
        any.add_pattern ("*");
        filters.append (any);
        dialog.filters = filters;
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
        var name = file.get_basename () ?? "";
        try {
            // Read up to the limit and no further: the size a file reports
            // may be wrong or change while it is read.
            var input = yield file.read_async ();
            var bytes = new ByteArray ();
            while (true) {
                var chunk = yield input.read_bytes_async (64 * 1024);
                if (chunk.get_size () == 0) {
                    break;
                }
                bytes.append (chunk.get_data ());
                if (bytes.len > LIMIT) {
                    yield Ui.say (L.t ("Nothing was imported"), L.f ("“%@” is larger than 1 MB: a list of servers or a rules file is smaller.", name));
                    return;
                }
            }
            yield input.close_async ();
            var length = (ssize_t) bytes.len;
            bytes.append ({ 0 });
            var text = (string) bytes.data;
            if (!text.validate (length)) {
                yield Ui.say (L.t ("Nothing was imported"), L.t ("The file could not be read") + ": " + name);
                return;
            }
            import_text (text);
        } catch (Error e) {
            yield Ui.say (L.t ("Nothing was imported"), L.t ("The file could not be read") + ": " + name);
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

    /// The text when it is one web address and nothing more.
    public static string? subscription_url (string text) {
        var trimmed = text.strip ();
        if (trimmed == "" || "\n" in trimmed || "\r" in trimmed) {
            return null;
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
            var reply = agent.do.end (res);
            var imported = reply.imported != null ? reply.imported.imported.length : 0;
            var failed = reply.imported != null ? reply.imported.failed : new GenericArray<Failure> ();
            // A clean import needs no dialog: the new rows are the answer.
            if (failed.length == 0 && reply.ok) {
                return;
            }
            // A failure to save comes first: then nothing was kept, whatever
            // the count of the entries read says.
            string[] lines = {};
            if (!reply.ok) {
                lines += reply.error;
            }
            foreach (var f in failed) {
                lines += L.f ("Entry %d: %@", f.entry, f.reason);
            }
            var title = reply.ok && imported > 0 ? L.f ("Imported %d, not imported %d", imported, failed.length) : L.t ("Nothing was imported");
            Ui.say.begin (title, string.joinv ("\n\n", lines));
        });
    }
}
