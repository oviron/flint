// The settings page: the port, the network, protection, the helper, backups
// and updates. To be made, as SettingsPage.cs and SettingsWindow.swift draw it.
namespace Flint.SettingsPage {
    public Page make (MainWindow window) {
        return new PlannedPage ("settings", L.t ("Settings"), "emblem-system-symbolic");
    }
}
