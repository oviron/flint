// The connections page: what goes where right now. To be made, as
// ConnectionsPage.cs and ConnectionsView.swift draw it.
namespace Flint.ConnectionsPage {
    public Page make (MainWindow window) {
        return new PlannedPage ("connections", L.t ("Connections"), "network-transmit-receive-symbolic");
    }
}
