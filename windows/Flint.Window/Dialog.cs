using System.Windows;
using System.Windows.Controls;
using System.Windows.Input;

namespace Flint;

/// A question or a message over the window: a title, what it is about, and
/// its buttons.
public sealed class Dialog
{
    public string Title = "";
    public UIElement? Content;
    /// The button that does the thing; none for a message.
    public string? Primary;
    public string? Secondary;
    public string Close = L.T("Cancel");
    /// Enter presses the primary button; for what cannot be undone, the other.
    public bool PrimaryIsDefault = true;
    public double MaxWidth = 548;
    /// Called by the primary button; false keeps the dialog open.
    public Func<Dialog, Task<bool>>? OnPrimary;
    public Func<Dialog, Task<bool>>? OnSecondary;
    /// With a choice on the close button, Escape and the title button dismiss it.
    public Func<Dialog, Task<bool>>? OnClose;
    public Func<bool>? CanSubmit;
    public bool HoldOpenWhileSubmitting;
    public Button? PrimaryButton { get; internal set; }
    internal bool Cancelled { get; private set; }
    internal Action? OnCancel { get; set; }

    /// Withdraws a question even if it is still waiting for another dialog.
    internal void Cancel()
    {
        Cancelled = true;
        OnCancel?.Invoke();
    }
}

public static class Dialogs
{
    static Grid? layer;
    static bool open;

    /// A dialog is in front: the window's keys wait.
    public static bool Open => open;
    internal static bool BlocksWindowClose { get; private set; }

    /// The layer of the window the dialogs are drawn on.
    public static void Attach(Grid host)
    {
        layer = host;
        layer.Visibility = Visibility.Collapsed;
        layer.SetResourceReference(Panel.BackgroundProperty, "Smoke");
        KeyboardNavigation.SetTabNavigation(layer, KeyboardNavigationMode.Cycle);
        KeyboardNavigation.SetControlTabNavigation(layer, KeyboardNavigationMode.Cycle);
        KeyboardNavigation.SetDirectionalNavigation(layer, KeyboardNavigationMode.Cycle);
    }

    /// One dialog at a time: a second waits for the first to close. True when
    /// the primary button closed it.
    public static async Task<bool> Show(Dialog d)
    {
        while (open && !d.Cancelled) await Task.Delay(100);
        if (layer == null || d.Cancelled) return false;
        open = true;
        try { return await Present(layer, d); }
        finally
        {
            d.OnCancel = null;
            open = false;
        }
    }

    static Task<bool> Present(Grid host, Dialog d)
    {
        var done = new TaskCompletionSource<bool>();
        var before = Keyboard.FocusedElement;

        var title = Ui.Text(d.Title, 20, Ui.Semibold, null, wrap: true);
        var body = Ui.Column(14);
        Button? dismiss = null;
        if (d.OnClose == null) body.Children.Add(title);
        else
        {
            dismiss = new Button { Content = Ui.Glyph(""), Style = Ui.Style("SubtleButton"), IsCancel = true };
            System.Windows.Automation.AutomationProperties.SetName(dismiss, L.T("Cancel"));
            var heading = Ui.Columns(-1, Ui.Auto);
            heading.Children.Add(title);
            Ui.Place(heading, dismiss, 1, 8);
            body.Children.Add(heading);
        }
        if (d.Content != null) Ui.Add(body, d.Content, 14);
        var top = new Border { Padding = new Thickness(24, 22, 24, 24), Child = body };

        var close = new Button { Content = d.Close, IsCancel = dismiss == null, HorizontalAlignment = HorizontalAlignment.Stretch };
        Button? primary = d.Primary == null ? null : new Button { Content = d.Primary, HorizontalAlignment = HorizontalAlignment.Stretch };
        Button? secondary = d.Secondary == null ? null : new Button { Content = d.Secondary, HorizontalAlignment = HorizontalAlignment.Stretch };
        d.PrimaryButton = primary;
        var buttons = secondary == null ? Ui.Columns(-1, -1) : Ui.Columns(-1, -1, -1);
        if (primary != null) Ui.Place(buttons, primary, 0);
        if (secondary != null) Ui.Place(buttons, secondary, 1, 8);
        Ui.Place(buttons, close, secondary == null ? 1 : 2, 8);
        if (primary != null) primary.IsEnabled = d.CanSubmit?.Invoke() ?? true;
        var accent = primary != null && d.PrimaryIsDefault ? primary : close;
        accent.Style = Ui.Style("AccentButton");
        accent.IsDefault = true;
        var footer = new Border { Padding = new Thickness(24), Child = buttons, CornerRadius = new CornerRadius(0, 0, 8, 8), BorderThickness = new Thickness(0, 1, 0, 0) };
        footer.SetResourceReference(Border.BackgroundProperty, "DialogFooter");
        footer.SetResourceReference(Border.BorderBrushProperty, "Divider");

        var stack = new Grid();
        stack.RowDefinitions.Add(new RowDefinition { Height = new GridLength(1, GridUnitType.Star) });
        stack.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
        stack.Children.Add(top);
        Grid.SetRow(footer, 1);
        stack.Children.Add(footer);
        var card = new Border
        {
            Child = stack,
            CornerRadius = new CornerRadius(8),
            BorderThickness = new Thickness(1),
            MinWidth = 320,
            MaxWidth = d.MaxWidth,
            Margin = new Thickness(24),
            HorizontalAlignment = HorizontalAlignment.Center,
            VerticalAlignment = VerticalAlignment.Center,
            SnapsToDevicePixels = true,
        };
        card.SetResourceReference(Border.BackgroundProperty, "Dialog");
        card.SetResourceReference(Border.BorderBrushProperty, "FlyoutStroke");

        void Finish(bool result)
        {
            // A late answer to a dialog already cancelled leaves the next one be.
            if (done.Task.IsCompleted) return;
            host.Children.Remove(card);
            host.Visibility = Visibility.Collapsed;
            if (before is IInputElement e && e.Focusable) Keyboard.Focus(e);
            done.TrySetResult(result);
        }
        async Task Choose(Func<Dialog, Task<bool>>? action, bool result)
        {
            if (done.Task.IsCompleted || d.Cancelled || BlocksWindowClose) return;
            if (action != null)
            {
                var lockClose = d.OnClose != null || d.HoldOpenWhileSubmitting;
                BlocksWindowClose = d.HoldOpenWhileSubmitting;
                if (primary != null) primary.IsEnabled = false;
                if (secondary != null) secondary.IsEnabled = false;
                if (lockClose) close.IsEnabled = false;
                if (dismiss != null) dismiss.IsEnabled = false;
                try
                {
                    if (!await action(d)) return;
                }
                finally
                {
                    BlocksWindowClose = false;
                    if (primary != null) primary.IsEnabled = d.CanSubmit?.Invoke() ?? true;
                    if (secondary != null) secondary.IsEnabled = true;
                    if (lockClose) close.IsEnabled = true;
                    if (dismiss != null) dismiss.IsEnabled = true;
                }
            }
            Finish(result);
        }
        d.OnCancel = () => Finish(false);
        if (dismiss != null) dismiss.Click += (_, _) => Finish(false);
        close.Click += async (_, _) => await Choose(d.OnClose, false);
        if (primary != null) primary.Click += async (_, _) => await Choose(d.OnPrimary, true);
        if (secondary != null) secondary.Click += async (_, _) => await Choose(d.OnSecondary, true);

        host.Children.Add(card);
        host.Visibility = Visibility.Visible;
        // The first field takes the keys, or else the button Enter presses.
        card.Loaded += (_, _) =>
        {
            if (!card.MoveFocus(new TraversalRequest(FocusNavigationDirection.First)) || Keyboard.FocusedElement is not TextBox)
                accent.Focus();
        };
        return done.Task;
    }
}
