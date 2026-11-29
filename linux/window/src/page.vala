// A page of the window: it draws from the state, and the window shows it
// under the header of the state with its title and tools in the header bar.
//
// To add a page: implement this in a file of its own and make it in
// MainWindow.make_pages. Keys that belong to a page are window actions the
// page adds in its constructor; the window makes the pages again when the
// language changes, so a page only reads its words when it is made or drawn.
public interface Flint.Page : Object {
    /// The name the agent and --page use: servers, routing, connections, log, settings.
    public abstract string name { get; }
    public abstract Gtk.Widget view { get; }
    public abstract string title { owned get; }
    /// A line under the title, such as how many servers there are; "" for none.
    public virtual string subtitle { owned get { return ""; } }
    /// Buttons for the end of the header bar, beside the search; null for none.
    public virtual Gtk.Widget? tools { get { return null; } }
    /// The search field is offered on this page.
    public virtual bool searchable { get { return false; } }
    /// The header of the state is shown above this page.
    public virtual bool shows_status { get { return true; } }

    /// Draws the state; force draws it even when it seems not to have changed.
    public abstract void update (bool force);
    /// What the search field holds.
    public virtual void search (string query) {}
    public virtual void shown () {}
    public virtual void hidden () {}
}

/// A page still to be made: it says what it will hold.
public class Flint.PlannedPage : Object, Flint.Page {
    string _name;
    string _title;
    Adw.StatusPage status;

    public PlannedPage (string name, string title, string icon) {
        _name = name;
        _title = title;
        status = new Adw.StatusPage ();
        status.icon_name = icon;
        status.title = title;
        status.vexpand = true;
    }

    public string name { get { return _name; } }
    public Gtk.Widget view { get { return status; } }
    public string title { owned get { return _title; } }

    public void update (bool force) {}
}
