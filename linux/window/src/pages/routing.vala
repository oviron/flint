// The routing page: the policies and their editor. To be made, as
// RoutingPage.cs and RoutingView.swift draw it.
namespace Flint.RoutingPage {
    public Page make (MainWindow window) {
        return new PlannedPage ("routing", L.t ("Routing"), "mail-forward-symbolic");
    }
}
