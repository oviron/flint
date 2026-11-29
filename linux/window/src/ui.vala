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

    /// Shows a short note at the foot of the window.
    public void toast (string text) {
        var window = parent as MainWindow;
        if (window != null) {
            window.toasts.add_toast (new Adw.Toast (text));
        }
    }
}
