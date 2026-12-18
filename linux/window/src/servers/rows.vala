// The rows of the list of servers: a server, or the heading of a group.
namespace Flint {
    public class ServerItem : Object {
        /// A heading names a group; a server row holds a server.
        public string group;
        public Server? server;
        public bool collapsible;
        public bool collapsed;
        public int hidden_count;
        /// Drawn again: a measurement or a subscription changed.
        public signal void changed ();

        public ServerItem.heading (string group, bool collapsible = false, bool collapsed = false, int hidden_count = 0) {
            this.group = group;
            this.collapsible = collapsible;
            this.collapsed = collapsed;
            this.hidden_count = hidden_count;
        }

        public ServerItem.row (Server server) {
            this.server = server;
            this.group = server.group;
        }

        public bool is_heading {
            get { return server == null; }
        }
    }

    /// The colour of a delay: quick, bearable, slow. The number is one round
    /// trip to a site through the server over a connection already up.
    public string delay_class (int ms) {
        return ms < 150 ? "quick" : ms < 400 ? "bearable" : "slow";
    }

    /// What a row of the list shows; the list makes as many as fit on screen
    /// and binds them to the items in view.
    public class ServerRow : Gtk.Box {
        unowned ServersPage page;
        ServerItem? item;
        ulong changed_id;

        Gtk.Box server_box;
        Gtk.Image mark;
        Gtk.Label flag;
        Gtk.Label title;
        Gtk.Label protocol;
        Gtk.Box delay_box;
        Gtk.Label dot;
        Gtk.Label delay;
        Gtk.Spinner waiting;

        Gtk.Box heading_box;
        Gtk.Button chevron;
        Gtk.Label heading;
        Gtk.Label count;
        Gtk.Label about;
        Gtk.Button refresh;
        Gtk.Spinner refreshing;

        public ServerRow (ServersPage page) {
            Object (orientation: Gtk.Orientation.HORIZONTAL, spacing: 0);
            this.page = page;

            mark = new Gtk.Image.from_icon_name ("object-select-symbolic");
            mark.add_css_class ("accent");
            mark.width_request = 16;
            flag = new Gtk.Label ("");
            flag.width_chars = 2;
            title = Ui.label ("");
            title.hexpand = true;
            title.ellipsize = Pango.EllipsizeMode.END;
            protocol = Ui.label ("", { "dim-label" });
            protocol.ellipsize = Pango.EllipsizeMode.END;
            // A column of its own width, as in the other apps.
            protocol.width_chars = 22;
            protocol.max_width_chars = 22;
            page.bind_property ("compact", protocol, "visible", BindingFlags.SYNC_CREATE | BindingFlags.INVERT_BOOLEAN);
            dot = new Gtk.Label ("●");
            dot.add_css_class ("delay-dot");
            delay = Ui.label ("", { "dim-label", "numeric", "caption" });
            waiting = new Gtk.Spinner ();
            delay_box = new Gtk.Box (Gtk.Orientation.HORIZONTAL, 6);
            delay_box.width_request = 84;
            delay_box.append (dot);
            delay_box.append (delay);
            delay_box.append (waiting);
            server_box = new Gtk.Box (Gtk.Orientation.HORIZONTAL, 10);
            server_box.hexpand = true;
            server_box.append (mark);
            server_box.append (flag);
            server_box.append (title);
            server_box.append (protocol);
            server_box.append (delay_box);
            append (server_box);

            chevron = new Gtk.Button.from_icon_name ("pan-down-symbolic");
            chevron.add_css_class ("flat");
            chevron.add_css_class ("group-chevron");
            chevron.valign = Gtk.Align.CENTER;
            chevron.clicked.connect (() => {
                if (item != null && item.is_heading && item.collapsible) {
                    page.toggle_group (item.group);
                }
            });
            heading = Ui.label ("", { "heading" });
            count = Ui.label ("", { "dim-label", "caption", "numeric" });
            about = Ui.label ("", { "dim-label", "caption" });
            about.hexpand = true;
            about.ellipsize = Pango.EllipsizeMode.END;
            refresh = new Gtk.Button.from_icon_name ("view-refresh-symbolic");
            refresh.add_css_class ("flat");
            refresh.add_css_class ("circular");
            refresh.valign = Gtk.Align.CENTER;
            refresh.clicked.connect (() => {
                if (item != null) {
                    page.subscriptions.update (item.group);
                }
            });
            refreshing = new Gtk.Spinner ();
            refreshing.spinning = true;
            refreshing.margin_end = 8;
            heading_box = new Gtk.Box (Gtk.Orientation.HORIZONTAL, 10);
            heading_box.hexpand = true;
            heading_box.append (chevron);
            heading_box.append (heading);
            heading_box.append (count);
            heading_box.append (about);
            heading_box.append (refresh);
            heading_box.append (refreshing);
            var toggle_click = new Gtk.GestureClick ();
            toggle_click.button = Gdk.BUTTON_PRIMARY;
            toggle_click.released.connect ((n, x, y) => {
                if (item == null || !item.is_heading || !item.collapsible) {
                    return;
                }
                if (x < 0 || y < 0 || x > heading_box.get_width () || y > heading_box.get_height ()) {
                    return;
                }
                var picked = heading_box.pick (x, y, Gtk.PickFlags.DEFAULT);
                if (picked != null && (picked == refresh || picked.is_ancestor (refresh)
                    || picked == chevron || picked.is_ancestor (chevron))) {
                    return;
                }
                page.toggle_group (item.group);
            });
            heading_box.add_controller (toggle_click);
            append (heading_box);

            // The menu is made for the row under the click: a server or a group.
            var click = new Gtk.GestureClick ();
            click.button = Gdk.BUTTON_SECONDARY;
            click.pressed.connect ((n, x, y) => {
                if (item != null) {
                    page.open_menu (this, item, x, y);
                }
            });
            add_controller (click);
        }

        public void bind (ServerItem item, Gtk.ListItem list_item) {
            this.item = item;
            // Headings are not chosen, nor stopped at by the keys.
            list_item.selectable = !item.is_heading;
            list_item.activatable = !item.is_heading;
            list_item.focusable = !item.is_heading;
            var row = get_parent ();
            if (row != null) {
                if (item.is_heading) {
                    row.add_css_class ("group-heading");
                    if (item.collapsible) {
                        row.add_css_class ("collapsible");
                    } else {
                        row.remove_css_class ("collapsible");
                    }
                } else {
                    row.remove_css_class ("group-heading");
                    row.remove_css_class ("collapsible");
                }
            }
            changed_id = item.changed.connect (draw);
            draw ();
        }

        public void unbind () {
            if (item != null && changed_id != 0) {
                item.disconnect (changed_id);
            }
            changed_id = 0;
            item = null;
            var row = get_parent ();
            if (row != null) {
                row.remove_css_class ("group-heading");
                row.remove_css_class ("collapsible");
            }
        }

        void draw () {
            var s = page.agent.s;
            server_box.visible = !item.is_heading;
            heading_box.visible = item.is_heading;
            if (item.is_heading) {
                draw_heading (s);
                return;
            }
            var v = item.server;
            var selected = v.id == s.view.selected;
            mark.opacity = selected ? 1 : 0;
            mark.tooltip_text = selected ? L.t ("Selected") : null;
            flag.label = Fmt.flag (v.country);
            flag.tooltip_text = v.country != "" ? Fmt.country (v.country) : null;
            title.label = v.name;
            if (selected) {
                title.add_css_class ("heading");
            } else {
                title.remove_css_class ("heading");
            }
            // The engine speaks English; this note is for the person.
            protocol.label = v.protocol.replace ("certificate not checked", L.t ("certificate not checked"));
            protocol.tooltip_text = protocol.label;
            draw_delay (s.delays.lookup (v.id));
        }

        void draw_delay (Delay? d) {
            var state = d != null ? d.state : "";
            dot.visible = state == "ms" || state == "failed";
            delay.visible = dot.visible;
            waiting.visible = state == "waiting";
            waiting.spinning = waiting.visible;
            string[] looks = { "quick", "bearable", "slow", "failed" };
            foreach (var c in looks) {
                dot.remove_css_class (c);
            }
            delay_box.tooltip_text = null;
            if (state == "ms") {
                dot.add_css_class (delay_class (d.ms));
                delay.label = L.f ("%d ms", d.ms);
            } else if (state == "failed") {
                dot.add_css_class ("failed");
                delay.label = L.t ("No answer");
                delay_box.tooltip_text = d.error != "" ? d.error : null;
            }
        }

        /// The heading of a group. For a subscription it says how fresh it is
        /// and what the provider told about the account, and reads it again.
        void draw_heading (Snapshot s) {
            var name = item.group;
            // "default" is where servers added by hand go; people need not see the word.
            heading.label = name == "default" ? L.t ("Added by Hand") : name;
            chevron.visible = item.collapsible;
            if (item.collapsible) {
                chevron.icon_name = item.collapsed ? "pan-end-symbolic" : "pan-down-symbolic";
                chevron.update_state (Gtk.AccessibleState.EXPANDED, !item.collapsed, -1);
                chevron.update_property (Gtk.AccessibleProperty.LABEL, heading.label, -1);
            }
            count.visible = item.collapsed;
            if (item.collapsed) {
                count.label = L.n ("%d servers", item.hidden_count);
            }
            var sub = s.view.subscription (name);
            about.visible = sub != null;
            refresh.visible = sub != null && !s.is_updating (name);
            refreshing.visible = sub != null && s.is_updating (name);
            if (sub == null) {
                return;
            }
            about.label = about_subscription (sub);
            about.tooltip_text = sub.problem != "" ? sub.problem : sub.host;
            if (sub.problem != "") {
                about.add_css_class ("warning");
                about.remove_css_class ("dim-label");
            } else {
                about.remove_css_class ("warning");
                about.add_css_class ("dim-label");
            }
            refresh.tooltip_text = L.t ("Update Subscription");
        }

        static string about_subscription (Subscription sub) {
            if (sub.problem != "") {
                return L.t ("The last update failed");
            }
            string[] parts = {};
            if (sub.updated > 0) {
                if (new DateTime.now_utc ().to_unix () - sub.updated < 60) {
                    parts += L.t ("updated just now");
                } else {
                    var ago = Fmt.ago (sub.updated);
                    if (ago != null) {
                        parts += L.f ("updated %@", ago);
                    }
                }
            }
            if (sub.total > 0) {
                parts += L.f ("%@ of %@ used", Fmt.amount (sub.used), Fmt.amount (sub.total));
            }
            var until = sub.expire > 0 ? Fmt.day (sub.expire) : null;
            if (until != null) {
                parts += L.f ("until %@", until);
            }
            return string.joinv ("  ·  ", parts);
        }
    }
}
