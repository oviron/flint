// A server as a QR code, for another device to scan, and the QR codes in a
// picture, as servers to import. Both need libraries a build may leave out
// (meson -Dqr=enabled): libqrencode draws, zbar reads.
namespace Flint.Qr {
#if QR
    public const bool available = true;
#else
    public const bool available = false;
#endif

    /// Draws a code, sharp at any size: dark squares on white.
    class Code : Gtk.Widget {
        bool[] dark;
        int n;

        public Code (bool[] dark, int n, int side) {
            this.dark = dark;
            this.n = n;
            width_request = side;
            height_request = side;
            halign = valign = Gtk.Align.CENTER;
        }

        public override void snapshot (Gtk.Snapshot s) {
            // Whole pixels and one square per run of dark modules, or the
            // edges between them show as hairlines.
            var side = int.min (get_width (), get_height ());
            var cell = side / n;
            var origin = (side - cell * n) / 2;
            var black = Gdk.RGBA () { red = 0, green = 0, blue = 0, alpha = 1 };
            for (int y = 0; y < n; y++) {
                for (int x = 0; x < n; x++) {
                    if (!dark[y * n + x]) {
                        continue;
                    }
                    var run = 1;
                    while (x + run < n && dark[y * n + x + run]) {
                        run++;
                    }
                    var r = Graphene.Rect ();
                    r.init (origin + x * cell, origin + y * cell, run * cell, cell);
                    s.append_color (black, r);
                    x += run - 1;
                }
            }
        }
    }

    /// The modules of a code for text, row by row; null when it does not fit.
    bool[]? encode (string text, out int width) {
        width = 0;
#if QR
        var code = QREncode.encode_string (text, 0, QREncode.EcLevel.M, QREncode.Mode.B8, true);
        if (code == null) {
            return null;
        }
        width = code.width;
        var dark = new bool[width * width];
        unowned uint8[] data = code.data;
        for (int i = 0; i < width * width; i++) {
            dark[i] = (data[i] & 1) != 0;
        }
        return dark;
#else
        return null;
#endif
    }

    /// The dialog that shows a server as a code.
    public async void show (string name, string link) {
        var column = new Gtk.Box (Gtk.Orientation.VERTICAL, 14);
        column.margin_start = column.margin_end = 24;
        column.margin_bottom = 24;
        column.margin_top = 6;
        int n;
        var dark = encode (link, out n);
        if (dark != null) {
            // A code is read against white, whatever the theme.
            var plate = new Gtk.Box (Gtk.Orientation.VERTICAL, 0);
            plate.add_css_class ("qr-plate");
            plate.halign = Gtk.Align.CENTER;
            plate.append (new Code (dark, n, 280));
            column.append (plate);
        } else {
            // The link is still there to be copied and passed on another way.
            var too_long = new Gtk.Label (L.t ("The link is too long for a QR code. Copy it and pass it on another way."));
            too_long.wrap = true;
            too_long.max_width_chars = 36;
            column.append (too_long);
        }
        var note = new Gtk.Label (L.t ("The code holds the keys of this server. Show it only to devices you trust."));
        note.wrap = true;
        note.justify = Gtk.Justification.CENTER;
        note.max_width_chars = 40;
        note.add_css_class ("dim-label");
        note.add_css_class ("caption");
        column.append (note);

        var copy = new Gtk.Button.with_label (L.t ("Copy Link"));
        copy.add_css_class ("pill");
        var done = new Gtk.Button.with_label (L.t ("Done"));
        done.add_css_class ("pill");
        done.add_css_class ("suggested-action");
        var buttons = new Gtk.Box (Gtk.Orientation.HORIZONTAL, 12);
        buttons.halign = Gtk.Align.CENTER;
        buttons.homogeneous = true;
        buttons.append (copy);
        buttons.append (done);
        column.append (buttons);

        var bar = new Adw.HeaderBar ();
        var view = new Adw.ToolbarView ();
        view.add_top_bar (bar);
        view.content = column;
        var dialog = new Adw.Dialog ();
        dialog.title = name;
        dialog.child = view;
        dialog.default_widget = done;
        dialog.focus_widget = done;
        // The dialog stays: the link is copied beside the code, not instead of it.
        copy.clicked.connect (() => {
            Ui.copy (link, true);
            copy.label = L.t ("Copied");
            Timeout.add (1200, () => {
                copy.label = L.t ("Copy Link");
                return Source.REMOVE;
            });
        });
        done.clicked.connect (() => dialog.close ());
        dialog.closed.connect (() => show.callback ());
        dialog.present (Ui.parent);
        yield;
    }

#if QR
    /// A picture in grey, one byte a pixel, made smaller when it is large: a
    /// code needs far fewer pixels than a photo has. The pixels are rows of
    /// stride bytes, bpp a pixel, with red, green, blue and alpha (-1: none)
    /// at the offsets given; premultiplied as GDK hands them out, straight as
    /// gdk-pixbuf does.
    uint8[] grey (uint8[] pixels, int width, int height, int stride, int bpp, int r_at, int g_at, int b_at, int a_at, bool premultiplied, out int w, out int h) {
        int step = int.max (1, (int.max (width, height) + 1999) / 2000);
        w = width / step;
        h = height / step;
        var out = new uint8[w * h];
        for (int y = 0; y < h; y++) {
            for (int x = 0; x < w; x++) {
                var at = (y * step) * stride + (x * step) * bpp;
                int r = pixels[at + r_at], g = pixels[at + g_at], b = pixels[at + b_at];
                int a = a_at >= 0 ? pixels[at + a_at] : 255;
                var luma = (r * 299 + g * 587 + b * 114) / 1000;
                // What is transparent is read as white, as a page shows it.
                if (!premultiplied) {
                    luma = luma * a / 255;
                }
                out[y * w + x] = (uint8) int.min (255, luma + (255 - a));
            }
        }
        return out;
    }

    string[] scan (uint8[] pixels, int w, int h) {
        string[] found = {};
        var scanner = new ZBar.ImageScanner ();
        scanner.set_config (ZBar.SymbolType.NONE, ZBar.Config.ENABLE, 0);
        scanner.set_config (ZBar.SymbolType.QRCODE, ZBar.Config.ENABLE, 1);
        // The image only points at the pixels; it goes before they do.
        ZBar.Image? image = new ZBar.Image ();
        image.set_format (ZBar.fourcc ('Y', '8', '0', '0'));
        image.set_size (w, h);
        image.set_data (pixels, null);
        if (scanner.scan_image (image) > 0) {
            for (unowned ZBar.Symbol? s = image.first_symbol (); s != null; s = s.next ()) {
                var text = s.get_data ();
                if (text != null && text.strip () != "" && !(text in found)) {
                    found += text;
                }
            }
        }
        image = null;
        return found;
    }
#endif

    /// Reads the QR codes in a picture: a screenshot, a photo, a saved code.
    /// Only the copy of its pixels is made here; the rest is done aside, so
    /// the window does not stop.
    public async string[] read (Gdk.Texture picture) throws Error {
#if QR
        int width = picture.width, height = picture.height;
        if ((int64) width * height > 40000000) {
            throw new IOError.NOT_SUPPORTED ("the picture has more than 40 megapixels");
        }
        var rgba = new uint8[width * height * 4];
        picture.download (rgba, width * 4);
        string[] found = {};
        new Thread<void> ("qr", () => {
            int w, h;
            // GDK's default: blue, green, red, alpha, premultiplied.
            var pixels = grey (rgba, width, height, width * 4, 4, 2, 1, 0, 3, true, out w, out h);
            found = scan (pixels, w, h);
            Idle.add (read.callback);
        });
        yield;
        return found;
#else
        return {};
#endif
    }

    /// Reads the QR codes in a picture file. A photo takes a while to
    /// decode, so all of it is done aside.
    public async string[] read_file (File file) throws Error {
#if QR
        string[] found = {};
        Error? failed = null;
        new Thread<void> ("qr", () => {
            try {
                var input = file.read ();
                var loader = new Gdk.PixbufLoader ();
                bool large = false;
                // A size of nothing stops the decoding before the pixels are
                // made. Some decoders say the size only once the file is all in.
                unowned Gdk.PixbufLoader l = loader;
                loader.size_prepared.connect ((w, h) => {
                    large = (int64) w * h > 40000000;
                    if (large) {
                        l.set_size (0, 0);
                    }
                });
                var chunk = new uint8[64 * 1024];
                // Once the size is refused a decoder may fail on what comes
                // next; what is said then is the size.
                Error? broke = null;
                try {
                    while (!large) {
                        var n = input.read (chunk);
                        if (n <= 0) {
                            break;
                        }
                        loader.write (chunk[0:(int) n]);
                    }
                } catch (Error e) {
                    broke = e;
                }
                input.close ();
                try {
                    loader.close ();
                } catch (Error e) {
                    broke = broke ?? e;
                }
                if (large) {
                    throw new IOError.NOT_SUPPORTED ("the picture has more than 40 megapixels");
                }
                if (broke != null) {
                    throw broke;
                }
                var p = loader.get_pixbuf ();
                if (p == null) {
                    throw new IOError.INVALID_DATA ("not a picture");
                }
                int w, h;
                var bytes = p.read_pixel_bytes ();
                var pixels = grey (bytes.get_data (), p.width, p.height, p.rowstride, p.n_channels, 0, 1, 2, p.has_alpha ? 3 : -1, false, out w, out h);
                found = scan (pixels, w, h);
            } catch (Error e) {
                failed = e;
            }
            Idle.add (read_file.callback);
        });
        yield;
        if (failed != null) {
            throw failed;
        }
        return found;
#else
        return {};
#endif
    }
}
