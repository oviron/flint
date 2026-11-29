// The log page: what the core wrote. To be made, as LogPage.cs and
// LogView.swift draw it.
namespace Flint.LogPage {
    public Page make (MainWindow window) {
        return new PlannedPage ("log", L.t ("Log"), "text-x-generic-symbolic");
    }
}
