// What every page draws with: messages, questions, the clipboard.
namespace Flint.Ui {
    /// The window dialogs open over.
    public unowned Gtk.Widget? parent;

    /// Shows a dialog and waits for its answer. libadwaita 1.5 leaves the
    /// focus behind the dialog when nothing in it takes it by itself, and the
    /// keys then reach nothing; the focus is put on its default button, so
    /// Enter gives the default answer, or else on the first thing that takes it.
    public async string choose (Adw.AlertDialog dialog) {
        string answer = dialog.close_response;
        ulong id = dialog.response.connect ((r) => {
            answer = r;
            choose.callback ();
        });
        dialog.present (parent);
        if (dialog.get_focus () == null) {
            var button = dialog.default_widget;
            if (button != null && button.sensitive) {
                dialog.focus_widget = button;
            } else {
                dialog.child_focus (Gtk.DirectionType.TAB_FORWARD);
            }
        }
        yield;
        dialog.disconnect (id);
        return answer;
    }

    /// Says something and waits until it was read.
    public async void say (string title, string text = "") {
        var dialog = new Adw.AlertDialog (title, text != "" ? text : null);
        dialog.add_response ("ok", L.t ("OK"));
        dialog.default_response = "ok";
        dialog.close_response = "ok";
        dialog.body_use_markup = false;
        yield choose (dialog);
    }

    /// Asks before something is done; true when the answer is to do it.
    public async bool ask (string title, string text, string action, bool destructive = false) {
        var dialog = new Adw.AlertDialog (title, text != "" ? text : null);
        dialog.add_response ("cancel", L.t ("Cancel"));
        dialog.add_response ("ok", action);
        dialog.set_response_appearance ("ok", destructive ? Adw.ResponseAppearance.DESTRUCTIVE : Adw.ResponseAppearance.SUGGESTED);
        // Enter does what is safe.
        dialog.default_response = destructive ? "cancel" : "ok";
        dialog.close_response = "cancel";
        return (yield choose (dialog)) == "ok";
    }

    /// Puts text on the clipboard. A secret, such as the link of a server,
    /// is not kept by clipboard managers that respect the hint.
    public void copy (string text, bool secret) {
        var display = Gdk.Display.get_default ();
        if (display == null) {
            return;
        }
        var clipboard = display.get_clipboard ();
        if (!secret) {
            clipboard.set_text (text);
            return;
        }
        var plain = new Gdk.ContentProvider.for_bytes ("text/plain;charset=utf-8", new Bytes (text.data));
        var hint = new Gdk.ContentProvider.for_bytes ("x-kde-passwordManagerHint", new Bytes ("secret".data));
        clipboard.set_content (new Gdk.ContentProvider.union ({ plain, hint }));
    }

    public Gtk.Label label (string text, string[] classes = {}) {
        var l = new Gtk.Label (text);
        l.xalign = 0;
        foreach (var c in classes) {
            l.add_css_class (c);
        }
        return l;
    }

    public async void open_uri (Gtk.Window window, string uri) {
        var launcher = new Gtk.UriLauncher (uri);
        try {
            yield launcher.launch (window, null);
        } catch (Error e) {
            // There may be no browser on this desktop.
        }
    }

    public delegate void Act ();
    public delegate void FileCb (File file);
    public delegate void TextCb (string text);

    /// Shows a short note at the foot of the window.
    public void toast (string text) {
        var window = parent as MainWindow;
        if (window != null) {
            window.toasts.add_toast (new Adw.Toast (text));
        }
    }

    public Gtk.ListBox boxed (Gtk.Widget[] rows) {
        var box = new Gtk.ListBox ();
        box.selection_mode = Gtk.SelectionMode.NONE;
        box.add_css_class ("boxed-list");
        foreach (var r in rows) {
            box.append (r);
        }
        return box;
    }

    public void show_empty (Adw.StatusPage empty, Gtk.Stack stack, string icon, string title, string? text = null, Gtk.Widget? child = null) {
        empty.icon_name = icon;
        empty.title = title;
        empty.description = text;
        empty.child = child;
        stack.visible_child_name = "empty";
    }

    /// Opens a fresh context menu at (x, y) in anchor's coordinates.
    /// GTK 4.14 clips items when reusing a PopoverMenu with a new model.
    public void popup_menu (ref Gtk.PopoverMenu? menu, Gtk.Widget parent, Gtk.Widget anchor, double x, double y, Menu model, Gtk.Widget? refocus = null) {
        if (menu != null) {
            menu.unparent ();
        }
        var pop = new Gtk.PopoverMenu.from_model (model);
        pop.has_arrow = false;
        pop.halign = Gtk.Align.START;
        pop.set_parent (parent);
        if (refocus != null) {
            unowned Gtk.Widget target = refocus;
            pop.closed.connect (() => target.grab_focus ());
        }
        Graphene.Point at;
        anchor.compute_point (parent, Graphene.Point () { x = (float) x, y = (float) y }, out at);
        pop.pointing_to = Gdk.Rectangle () { x = (int) at.x, y = (int) at.y, width = 1, height = 1 };
        menu = pop;
        pop.popup ();
    }

    public Gtk.FileFilter file_filter (string name, string[] patterns, string? mime = null) {
        var f = new Gtk.FileFilter ();
        f.name = name;
        foreach (var p in patterns) {
            f.add_pattern (p);
        }
        if (mime != null) {
            f.add_mime_type (mime);
        }
        return f;
    }

    public ListStore file_filters (Gtk.FileFilter[] list, bool include_all = true) {
        var store = new ListStore (typeof (Gtk.FileFilter));
        foreach (var f in list) {
            store.append (f);
        }
        if (include_all) {
            store.append (file_filter (L.t ("All Files"), { "*" }));
        }
        return store;
    }

    /// Attaches a DropTarget for files and text.
    public void accept_drops (Gtk.Widget target, owned FileCb on_file, owned TextCb on_text) {
        var drop = new Gtk.DropTarget (Type.INVALID, Gdk.DragAction.COPY);
        drop.set_gtypes ({ typeof (Gdk.FileList), typeof (string) });
        drop.drop.connect ((value, x, y) => {
            if (value.holds (typeof (Gdk.FileList))) {
                var files = ((Gdk.FileList) value.get_boxed ()).get_files ();
                if (files != null) {
                    on_file (files.data);
                }
                return true;
            }
            if (value.holds (typeof (string))) {
                var text = value.get_string ();
                if (text != null && text.strip () != "") {
                    on_text (text);
                }
                return true;
            }
            return false;
        });
        target.add_controller (drop);
    }

    /// Reads a UTF-8 text file up to limit bytes, stripping any leading UTF-8 BOM.
    public async string? read_small_file (File file, int64 limit, string err_title) {
        var name = file.get_basename () ?? "";
        try {
            var input = yield file.read_async ();
            var bytes = new ByteArray ();
            while (true) {
                var chunk = yield input.read_bytes_async (64 * 1024);
                if (chunk.get_size () == 0) {
                    break;
                }
                bytes.append (chunk.get_data ());
                if (bytes.len > limit) {
                    yield say (err_title, L.f ("“%@” is larger than 1 MB: a list of servers or a rules file is smaller.", name));
                    return null;
                }
            }
            yield input.close_async ();
            var length = (ssize_t) bytes.len;
            bytes.append ({ 0 });
            var text = (string) bytes.data;
            if (!text.validate (length)) {
                yield say (err_title, L.t ("The file could not be read") + ": " + name);
                return null;
            }
            if (text.has_prefix ("\uFEFF")) {
                text = text.substring (3);
            }
            return text;
        } catch (Error e) {
            yield say (err_title, L.t ("The file could not be read") + ": " + name);
            return null;
        }
    }
}
