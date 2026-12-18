// The window's own memory: its size and how its lists are shown. It lives in
// the data folder the host names, beside what the host keeps.
public class Flint.Prefs : Object {
    public int width = 1100;
    public int height = 720;
    public bool maximized;
    public string server_tab = "";
    public string server_order = "added";
    /// Captain Flint's icon in place of the app's own.
    public bool pirate_icon;
    public GenericSet<string> collapsed_groups = new GenericSet<string> (str_hash, str_equal);

    string path;

    public Prefs (string dir) {
        path = Path.build_filename (dir, "window.json");
        try {
            var parser = new Json.Parser ();
            parser.load_from_file (path);
            var root = parser.get_root ();
            if (root == null || root.get_node_type () != Json.NodeType.OBJECT) {
                return;
            }
            var o = root.get_object ();
            var w = (int) J.num (o, "width");
            var h = (int) J.num (o, "height");
            if (w >= 360 && h >= 360) {
                width = w;
                height = h;
            }
            maximized = J.flag (o, "maximized");
            server_tab = J.str (o, "serverTab");
            var order = J.str (o, "serverOrder");
            if (order == "added" || order == "name" || order == "latency") {
                server_order = order;
            }
            pirate_icon = J.flag (o, "pirateIcon");
            foreach (var g in J.strings (o, "collapsedGroups")) {
                if (g != "") {
                    collapsed_groups.add (g);
                }
            }
        } catch (Error e) {
        }
    }

    public bool is_collapsed (string group) {
        return collapsed_groups.contains (group);
    }

    public void toggle_collapsed (string group) {
        if (collapsed_groups.contains (group)) {
            collapsed_groups.remove (group);
        } else {
            collapsed_groups.add (group);
        }
        save ();
    }

    public string collapsed_key () {
        var list = new GenericArray<string> ();
        collapsed_groups.foreach ((g) => list.add (g));
        list.sort_with_data ((a, b) => strcmp (a, b));
        var sb = new StringBuilder ();
        foreach (var g in list) {
            sb.append (g).append_c ('\n');
        }
        return sb.str;
    }

    public void save () {
        var b = new Json.Builder ();
        b.begin_object ();
        b.set_member_name ("width").add_int_value (width);
        b.set_member_name ("height").add_int_value (height);
        b.set_member_name ("maximized").add_boolean_value (maximized);
        b.set_member_name ("serverTab").add_string_value (server_tab);
        b.set_member_name ("serverOrder").add_string_value (server_order);
        b.set_member_name ("pirateIcon").add_boolean_value (pirate_icon);
        b.set_member_name ("collapsedGroups").begin_array ();
        collapsed_groups.foreach ((g) => b.add_string_value (g));
        b.end_array ();
        b.end_object ();
        try {
            DirUtils.create_with_parents (Path.get_dirname (path), 0700);
            FileUtils.set_contents (path, Json.to_string (b.get_root (), true));
        } catch (Error e) {
        }
    }
}
