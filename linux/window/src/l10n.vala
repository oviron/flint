// The strings of the app, read from the files the macOS app uses as they are:
// the key is the English text, the Russian file holds the translation. They
// are built into the program; the agent says which language to show.
namespace Flint.L {
    HashTable<string, string>? strings;
    HashTable<string, HashTable<string, string>>? plurals;
    string? lang;

    /// The language shown, as the strings files name it.
    public unowned string current () {
        return lang ?? "";
    }

    /// The language of the system, as the strings files name it.
    public string system_language () {
        foreach (unowned string name in Intl.get_language_names ()) {
            if (name == "C" || name == "POSIX" || name.has_prefix ("C.")) {
                continue;
            }
            var code = name.split_set ("_.@")[0];
            if (code.length >= 2) {
                return code;
            }
        }
        return "en";
    }

    /// Takes the language the agent shows its menu in; the window says the
    /// same. Reports whether it changed.
    public bool use (string language) {
        var want = language == "" ? system_language () : language;
        if (want == lang && strings != null) {
            return false;
        }
        lang = want;
        strings = want == "ru" ? parse_strings (read ("ru.strings")) : new HashTable<string, string> (str_hash, str_equal);
        plurals = parse_plurals (read (want == "ru" ? "ru.stringsdict" : "en.stringsdict"));
        return true;
    }

    public unowned string t (string key) {
        if (strings == null) {
            use ("");
        }
        unowned string? s = strings.lookup (key);
        return s ?? key;
    }

    /// Formats the text for key: %@ and %d in the order given.
    public string f (string key, ...) {
        var args = va_list ();
        string[] values = {};
        // The arguments are strings for %@ and ints for %d, in the order the
        // key gives them.
        for (int i = 0; i + 1 < key.length; i++) {
            if (key[i] != '%') {
                continue;
            }
            var c = key[i + 1];
            if (c == '%') {
                i++;
            } else if (c == '@') {
                values += args.arg<string> ();
                i++;
            } else if (c == 'd') {
                values += args.arg<int> ().to_string ();
                i++;
            }
        }
        return fill (t (key), values);
    }

    /// A key whose words follow a count, such as "%d servers".
    public string n (string key, int64 count) {
        var forms = plurals != null ? plurals.lookup (key) : null;
        if (forms != null) {
            var form = lang == "ru" ? russian_form (count) : (count == 1 ? "one" : "other");
            unowned string? s = forms.lookup (form) ?? forms.lookup ("other");
            if (s != null) {
                return fill (s, { count.to_string () });
            }
        }
        return fill (t (key), { count.to_string () });
    }

    string fill (string text, string[] values) {
        var sb = new StringBuilder ();
        int next = 0;
        for (int i = 0; i < text.length; i++) {
            char c = text[i];
            if (c == '%' && i + 1 < text.length) {
                char d = text[i + 1];
                if (d == '%') {
                    sb.append_c ('%');
                    i++;
                    continue;
                }
                if (d == '@' || d == 'd') {
                    sb.append (next < values.length ? values[next] : "");
                    next++;
                    i++;
                    continue;
                }
            }
            sb.append_c (c);
        }
        return sb.str;
    }

    string russian_form (int64 n) {
        var n10 = n % 10;
        var n100 = n % 100;
        if (n10 == 1 && n100 != 11) {
            return "one";
        }
        if (n10 >= 2 && n10 <= 4 && (n100 < 12 || n100 > 14)) {
            return "few";
        }
        return "many";
    }

    string read (string name) {
        try {
            var bytes = resources_lookup_data ("/io/github/oviron/flint/l10n/" + name, ResourceLookupFlags.NONE);
            return (string) bytes.get_data ();
        } catch (Error e) {
            return "";
        }
    }

    /// Lines of the form "key" = "value"; with the escapes the files use.
    HashTable<string, string> parse_strings (string text) {
        var map = new HashTable<string, string> (str_hash, str_equal);
        foreach (var raw in text.split ("\n")) {
            var line = raw.strip ();
            if (!line.has_prefix ("\"")) {
                continue;
            }
            int at = 0;
            var key = quoted (line, ref at);
            if (key == null) {
                continue;
            }
            while (at < line.length && line[at] != '=') {
                at++;
            }
            at++;
            while (at < line.length && line[at] != '"') {
                at++;
            }
            var value = quoted (line, ref at);
            if (value != null) {
                map[key] = value;
            }
        }
        return map;
    }

    string? quoted (string s, ref int at) {
        if (at >= s.length || s[at] != '"') {
            return null;
        }
        var sb = new StringBuilder ();
        for (int i = at + 1; i < s.length; i++) {
            char c = s[i];
            if (c == '\\' && i + 1 < s.length) {
                char e = s[++i];
                sb.append_c (e == 'n' ? '\n' : e == 't' ? '\t' : e);
                continue;
            }
            if (c == '"') {
                at = i + 1;
                return sb.str;
            }
            sb.append_c (c);
        }
        return null;
    }

    /// An element of a property list: its name, its text and what it holds.
    class Node {
        public string name;
        public string text = "";
        public GenericArray<Node> nodes = new GenericArray<Node> ();

        public Node (string name) {
            this.name = name;
        }
    }

    /// Reads a property list into nodes.
    class Plist {
        public Node root = new Node ("");
        GenericArray<Node> stack = new GenericArray<Node> ();

        public Plist (string text) {
            stack.add (root);
            MarkupParser parser = { start_element, end_element, text_found, null, null };
            // The document type names a file on Apple's site; nothing needs it.
            var start = text.index_of ("<plist");
            if (start < 0) {
                return;
            }
            try {
                new MarkupParseContext (parser, 0, this, null).parse (text.substring (start), -1);
            } catch (MarkupError e) {
                root = new Node ("");
            }
        }

        void start_element (MarkupParseContext ctx, string name, string[] attr_names, string[] attr_values) throws MarkupError {
            var node = new Node (name);
            stack[stack.length - 1].nodes.add (node);
            stack.add (node);
        }

        void end_element (MarkupParseContext ctx, string name) throws MarkupError {
            stack.remove_index (stack.length - 1);
        }

        void text_found (MarkupParseContext ctx, string t, size_t len) throws MarkupError {
            var top = stack[stack.length - 1];
            top.text += t.substring (0, (long) len);
        }
    }

    /// The plural forms of a stringsdict: key → form → text.
    HashTable<string, HashTable<string, string>> parse_plurals (string text) {
        var map = new HashTable<string, HashTable<string, string>> (str_hash, str_equal);
        var root = new Plist (text).root;
        if (root.nodes.length == 0 || root.nodes[0].nodes.length == 0) {
            return map;
        }
        var dict = root.nodes[0].nodes[0];
        for (int i = 0; i + 1 < dict.nodes.length; i += 2) {
            var key = dict.nodes[i].text;
            var entry = dict.nodes[i + 1];
            var forms = new HashTable<string, string> (str_hash, str_equal);
            for (int j = 0; j + 1 < entry.nodes.length; j += 2) {
                var value = entry.nodes[j + 1];
                if (value.name != "dict") {
                    continue;
                }
                for (int k = 0; k + 1 < value.nodes.length; k += 2) {
                    var form = value.nodes[k].text;
                    var t = value.nodes[k + 1];
                    if (t.name == "string" && !form.has_prefix ("NSString")) {
                        forms[form] = t.text;
                    }
                }
            }
            map[key] = forms;
        }
        return map;
    }
}
