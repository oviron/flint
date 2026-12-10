using System.Diagnostics;
using System.Windows;
using System.Windows.Automation;
using System.Windows.Controls;
using System.Windows.Documents;

namespace Flint;

internal static class TelemetryDialogs
{
    public static void OpenPrivacy(Agent agent)
    {
        if (!Uri.TryCreate(agent.App.Telemetry?.Privacy, UriKind.Absolute, out var page) || page.Scheme != Uri.UriSchemeHttps) return;
        try { Process.Start(new ProcessStartInfo(page.AbsoluteUri) { UseShellExecute = true }); }
        catch (Exception) { }
    }

    public static bool NeedsConsent(Agent agent) => agent.App.Telemetry is { Enabled: true, Asked: false };

    public static Dialog Consent(Agent agent)
    {
        var link = new Hyperlink(new Run(L.T("What Is Sent…")));
        link.SetResourceReference(Hyperlink.ForegroundProperty, "AccentText");
        link.Click += (_, _) => OpenPrivacy(agent);
        var privacy = new TextBlock(link);
        var error = Ui.Text("", 12, null, Ui.Secondary, wrap: true);
        error.Visibility = Visibility.Collapsed;

        async Task<bool> Choose(bool crashes, bool stats)
        {
            if (!NeedsConsent(agent)) return true;
            var reply = await agent.SetConsent(crashes, stats);
            return ShowError(error, L.T("The setting was not changed"), reply);
        }

        return new Dialog
        {
            Title = L.T("Help Improve Flint?"),
            Content = Ui.Column(8,
                Ui.Text(L.T("Flint can send its developers crash reports and usage statistics. Neither holds your servers, the sites you open or anything that identifies you or this computer. You can change this in Settings at any time."), wrap: true),
                privacy, error),
            Primary = L.T("Send Reports and Statistics"),
            Secondary = L.T("Send Crash Reports"),
            Close = L.T("Don't Send"),
            OnPrimary = _ => Choose(true, true),
            OnSecondary = _ => Choose(true, false),
            OnClose = _ => Choose(false, false),
            MaxWidth = 720,
        };
    }

    public static async Task Report(Agent agent)
    {
        var input = new TextBox
        {
            AcceptsReturn = true,
            TextWrapping = TextWrapping.Wrap,
            Height = 96,
            VerticalScrollBarVisibility = ScrollBarVisibility.Auto,
        };
        AutomationProperties.SetName(input, L.T("Report a Problem"));
        var log = new CheckBox { Content = L.T("Attach the log"), IsChecked = false };
        var error = Ui.Text("", 12, null, Ui.Secondary, wrap: true);
        var errorScroll = new ScrollViewer { Content = error, MaxHeight = 68, VerticalScrollBarVisibility = ScrollBarVisibility.Auto, Visibility = Visibility.Collapsed };
        bool CanSend() => !string.IsNullOrWhiteSpace(input.Text);

        var dialog = new Dialog
        {
            Title = L.T("Report a Problem"),
            Content = Ui.Column(8,
                Ui.Text(L.T("Describe what went wrong. Flint's developers get the text as written."), wrap: true),
                input, log,
                Ui.Text(L.T("The log can name your servers and groups. Addresses, links and keys are removed from it."), 12, null, Ui.Secondary, wrap: true),
                errorScroll),
            Primary = L.T("Send"),
            CanSubmit = CanSend,
            HoldOpenWhileSubmitting = true,
            OnPrimary = async _ =>
            {
                input.IsReadOnly = true;
                log.IsEnabled = false;
                try
                {
                    var reply = await agent.Report(input.Text, log.IsChecked == true);
                    var sent = ShowError(error, L.T("Could not send the report"), reply);
                    errorScroll.Visibility = error.Visibility;
                    return sent;
                }
                finally
                {
                    input.IsReadOnly = false;
                    log.IsEnabled = true;
                }
            },
        };
        input.TextChanged += (_, _) =>
        {
            if (dialog.PrimaryButton != null) dialog.PrimaryButton.IsEnabled = CanSend();
        };
        if (await Dialogs.Show(dialog)) await Ui.Say(L.T("The report was sent. Thank you!"), "");
    }

    static bool ShowError(TextBlock text, string title, Reply reply)
    {
        if (string.IsNullOrEmpty(reply.Error)) return true;
        text.Text = title + "\n" + reply.Error;
        text.Visibility = Visibility.Visible;
        return false;
    }
}

internal sealed class CrashBanner
{
    readonly Agent agent;
    public Border View { get; }
    readonly TextBlock title = Ui.Text("", 14, Ui.Semibold);
    readonly TextBlock note = Ui.Text("", 12, wrap: true);
    readonly TextBlock count = Ui.Text("", 12, wrap: true);
    readonly TextBlock summary = Ui.Text("", 11);
    readonly Button send = new();
    readonly Button discard = new();
    readonly StackPanel buttons;
    bool answering;
    List<TelemetryCrash>? answered;

    public CrashBanner(Agent agent)
    {
        this.agent = agent;
        send.Click += async (_, _) => await Answer(true);
        discard.Click += async (_, _) => await Answer(false);
        buttons = Ui.Row(6, send, discard);
        buttons.VerticalAlignment = VerticalAlignment.Center;
        var content = Ui.Columns(-1, Ui.Auto);
        content.Children.Add(Ui.Column(3, title, note, count, summary));
        Ui.Place(content, buttons, 1, 16);
        summary.SetResourceReference(TextBlock.ForegroundProperty, "Text2");
        View = new Border
        {
            Child = content,
            Margin = new Thickness(12, 0, 12, 8),
            Padding = new Thickness(12, 8, 12, 8),
            CornerRadius = new CornerRadius(8),
            BorderThickness = new Thickness(1),
            Visibility = Visibility.Collapsed,
        };
        View.SetResourceReference(Border.BackgroundProperty, "FillSecondary");
        View.SetResourceReference(Border.BorderBrushProperty, "CardStroke");
    }

    public void Update(bool show)
    {
        UpdateButtons();
        var state = agent.App.Telemetry;
        var crashes = state?.Pending;
        if (!show || state?.Enabled != true || crashes == null || crashes.Count == 0)
        {
            View.Visibility = Visibility.Collapsed;
            return;
        }
        title.Text = L.T("Flint quit unexpectedly");
        note.Text = L.T("Send a report to the developers? It holds the error and where in Flint it happened, without your servers or sites.");
        count.Text = crashes.Count > 1 ? L.F("Crashes kept on this computer: %d", crashes.Count) : "";
        count.Visibility = crashes.Count > 1 ? Visibility.Visible : Visibility.Collapsed;
        // The host gives the newest crash first.
        summary.Text = crashes[0].Summary ?? "";
        summary.ToolTip = summary.Text;
        summary.Visibility = summary.Text.Length > 0 ? Visibility.Visible : Visibility.Collapsed;
        send.Content = L.T("Send");
        discard.Content = L.T("Don't Send");
        View.Visibility = Visibility.Visible;
    }

    async Task Answer(bool sendReport)
    {
        var pending = agent.App.Telemetry?.Pending;
        if (!buttons.IsEnabled || pending == null || pending.Count == 0) return;
        answering = true;
        buttons.IsEnabled = false;
        try
        {
            var reply = await (sendReport ? agent.SendCrashes() : agent.DiscardCrashes());
            if (string.IsNullOrEmpty(reply.Error)) answered = pending;
            else
                await Ui.Say(sendReport ? L.T("Could not send the report") : L.T("The setting was not changed"), reply.Error!);
        }
        finally
        {
            answering = false;
            UpdateButtons();
        }
    }

    void UpdateButtons()
    {
        // A reply may arrive before the list changes. Still wait for the model.
        var pending = agent.App.Telemetry?.Pending;
        if (answered != null && (pending == null || !answered.Select(c => c.Id).SequenceEqual(pending.Select(c => c.Id))))
            answered = null;
        buttons.IsEnabled = !answering && answered == null;
    }
}
