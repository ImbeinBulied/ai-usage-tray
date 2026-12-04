param([switch]$RefreshExisting)

$isFirstInstance = $false
$usageSignal = [Threading.EventWaitHandle]::new($false, 'AutoReset', 'Local\CodexUsageTray-20261108', [ref]$isFirstInstance)
if (-not $isFirstInstance) {
    if ($RefreshExisting) { $null = $usageSignal.Set() }
    $usageSignal.Dispose()
    return
}
$script:usageRefreshDue = [DateTime]::UtcNow.AddSeconds(1)

Add-Type -AssemblyName System.Windows.Forms
Add-Type -AssemblyName System.Drawing
[System.Windows.Forms.Application]::EnableVisualStyles()

function Get-CodexUsage {
    $exe = (Get-Command codex.exe -ErrorAction Stop).Source
    $info = [Diagnostics.ProcessStartInfo]::new($exe, 'app-server')
    $info.UseShellExecute = $false
    $info.CreateNoWindow = $true
    $info.RedirectStandardInput = $true
    $info.RedirectStandardOutput = $true
    $info.RedirectStandardError = $true
    $p = [Diagnostics.Process]::Start($info)
    $null = $p.StandardError.ReadToEndAsync()
    try {
        $p.StandardInput.WriteLine('{"id":1,"method":"initialize","params":{"clientInfo":{"name":"usage_tray","title":"Usage Tray","version":"1.0"}}}')
        $p.StandardInput.WriteLine('{"method":"initialized","params":{}}')
        $p.StandardInput.WriteLine('{"id":2,"method":"account/rateLimits/read"}')
        $p.StandardInput.Flush()
        $deadline = [DateTime]::UtcNow.AddSeconds(15)
        while ([DateTime]::UtcNow -lt $deadline) {
            $read = $p.StandardOutput.ReadLineAsync()
            if (-not $read.Wait([Math]::Max(1, [int]($deadline - [DateTime]::UtcNow).TotalMilliseconds))) { throw 'Codex timed out' }
            if ($null -eq $read.Result) { throw 'Codex app server stopped' }
            try { $message = $read.Result | ConvertFrom-Json } catch { continue }
            if ($message.id -eq 2) {
                if ($message.error) { throw 'Codex could not read limits; check your sign-in' }
                return $message.result.rateLimits
            }
        }
        throw 'Codex timed out'
    } finally {
        if (-not $p.HasExited) { $p.Kill() }
        $p.Dispose()
    }
}
function Get-GoUsage {
    $key = $env:OPENCODE_API_KEY
    if (-not $key) {
        $path = Join-Path $env:USERPROFILE '.local\share\opencode\auth.json'
        if (Test-Path $path) { $key = (Get-Content -Raw -LiteralPath $path | ConvertFrom-Json).'opencode-go'.key }
    }
    if (-not $key) { throw 'OpenCode Go key not found' }
    $data = Invoke-RestMethod -Uri 'https://opencode.ai/zen/go/v1/usage' -Headers @{ Authorization = "Bearer $key" } -MaximumRedirection 0 -TimeoutSec 12
    if (-not $data.usage) { throw 'OpenCode returned an unexpected response' }
    return $data.usage
}
function New-Window($name, $percent, $reset, [int]$minutes = 0, [switch]$Unix, [switch]$CalendarMonth) {
    if ($null -eq $percent) { return }
    $date = $null
    if ($reset) {
        try {
            if ($Unix) { $date = [DateTimeOffset]::FromUnixTimeSeconds([long]$reset).ToLocalTime() }
            else { $date = ([DateTimeOffset]$reset).ToLocalTime() }
        } catch { $date = $null }
    }
    if ($CalendarMonth -and $date) {
        $billingReset = $date.ToUniversalTime()
        $minutes = ($billingReset - $billingReset.AddMonths(-1)).TotalMinutes
    }
    [pscustomobject]@{ Name = $name; Percent = [double]$percent; Reset = $date; Minutes = $minutes }
}
function Get-PaceFraction($window, [DateTimeOffset]$now) {
    if (!$window -or !$window.Reset -or $window.Minutes -le 300 -or $window.Reset -le $now) { return }
    [Math]::Min(1.0, ($window.Reset - $now).TotalMinutes / $window.Minutes)
}
function Format-Countdown($date, $now) {
    if (-not $date) { return 'reset unavailable' }
    $left = $date - $now
    if ($left.TotalMinutes -lt 1) { return 'less than 1m left' }
    if ($left.Days -gt 0) { return '{0}d {1}h left' -f $left.Days, $left.Hours }
    if ($left.Hours -gt 0) { return '{0}h {1}m left' -f $left.Hours, $left.Minutes }
    return '{0}m left' -f $left.Minutes
}
# Published China State Council holiday dates. Weekends stay off-peak.
$deepSeekHolidays = @{
    2026 = @('0101-0103', '0215-0223', '0404-0406', '0501-0505', '0619-0621', '0925-0927', '1001-1007')
    2027 = @('0101-0103', '0205-0213', '0403-0405', '0501-0505', '0609-0609', '0915-0915', '1001-1007')
}
function Get-DeepSeekDay($day) {
    if ($day.DayOfWeek -in 'Saturday', 'Sunday') { return 'Off-peak' }
    if (-not $deepSeekHolidays.ContainsKey($day.Year)) { return 'Unverified' }
    $monthDay = $day.ToString('MMdd', [Globalization.CultureInfo]::InvariantCulture)
    foreach ($range in $deepSeekHolidays[$day.Year]) {
        $first, $last = $range -split '-'
        if ($monthDay -ge $first -and $monthDay -le $last) { return 'Off-peak' }
    }
    return 'Weekday'
}
function Get-DeepSeekPeriod([DateTimeOffset]$now) {
    $utc = $now.UtcDateTime
    $day = $utc.Date
    $schedule = Get-DeepSeekDay $day
    $hour = $utc.TimeOfDay.TotalHours
    $current = 'Off-peak'
    if (($hour -ge 1 -and $hour -lt 4) -or ($hour -ge 6 -and $hour -lt 10)) {
        if ($schedule -eq 'Unverified') { $current = 'Unverified' }
        if ($schedule -eq 'Weekday') { $current = 'Peak' }
    }
    $next = $null
    for ($offset = 0; $offset -lt 14 -and -not $next; $offset++) {
        $date = $day.AddDays($offset)
        $schedule = Get-DeepSeekDay $date
        if ($schedule -eq 'Unverified') { break }
        if ($schedule -ne 'Weekday') { continue }
        foreach ($boundary in 1, 4, 6, 10) {
            $candidate = $date.AddHours($boundary)
            if ($candidate -gt $utc) {
                $next = [DateTimeOffset]::new($candidate)
                break
            }
        }
    }
    [pscustomobject]@{ Current = $current; Next = $next }
}
function Update-DeepSeekLabel {
    $now = [DateTimeOffset]::Now
    $minute = [Math]::Floor($now.ToUnixTimeSeconds() / 60)
    if ($deepSeekLabel.Tag -eq $minute) { return }
    $deepSeekLabel.Tag = $minute
    $period = Get-DeepSeekPeriod $now
    $deepSeekLabel.Text = "DeepSeek · $($period.Current)"
    $deepSeekLabel.ForeColor = switch ($period.Current) {
        'Peak' { [Drawing.ColorTranslator]::FromHtml('#e6b96c') }
        'Off-peak' { [Drawing.ColorTranslator]::FromHtml('#86c99c') }
        default { $muted }
    }
    if ($period.Next) {
        $deepSeekLabel.Text += ' · ' + ((Format-Countdown $period.Next $now) -replace ' left$', '')
        $nextState = if ($period.Current -eq 'Peak') { 'Off-peak' } else { 'Peak' }
        $cardTips.SetToolTip($deepSeekLabel, "$nextState starts $($period.Next.ToLocalTime().ToString('ddd, MMM d HH:mm')) local time.")
    } else {
        $cardTips.SetToolTip($deepSeekLabel, 'The next switch requires a confirmed Chinese public holiday calendar.')
    }
}

function Get-CodexWindowName($minutes, $fallback) {
    if ($minutes -eq 10080) { return 'Weekly' }
    if ($minutes -gt 0 -and $minutes % 60 -eq 0) { return '{0}h' -f ($minutes / 60) }
    if ($minutes -gt 0) { return "${minutes}m" }
    return $fallback
}

function Get-AntigravityUsage {
    $profileRoot = Join-Path $env:USERPROFILE '.t3\userdata\providers\antigravity'
    $tokenFile = Get-ChildItem -Path (Join-Path $profileRoot '*\antigravity-acp\acp_token.json') -File -ErrorAction SilentlyContinue |
        Sort-Object LastWriteTime -Descending | Select-Object -First 1
    if (-not $tokenFile) { throw 'Sign in to Antigravity in T3 Code.' }
    $token = Get-Content -Raw -LiteralPath $tokenFile.FullName | ConvertFrom-Json
    if (-not $token.client_id -or -not $token.client_secret -or -not $token.refresh_token) {
        throw 'Reconnect Antigravity in T3 Code.'
    }
    $auth = Invoke-RestMethod -Method Post -Uri 'https://oauth2.googleapis.com/token' -Body @{
        client_id = $token.client_id
        client_secret = $token.client_secret
        refresh_token = $token.refresh_token
        grant_type = 'refresh_token'
    } -ContentType 'application/x-www-form-urlencoded' -MaximumRedirection 0 -TimeoutSec 8 -ErrorAction Stop
    if (-not $auth.access_token) { throw 'Antigravity sign-in expired.' }
    $headers = @{ Authorization = "Bearer $($auth.access_token)" }
    $agent = 'antigravity/hub/2.26.0 (aidev_client; os_type=win32; arch=x64; cl=963137146)'
    $body = if ($token.project_id) { @{ project = $token.project_id } | ConvertTo-Json -Compress } else { '{}' }
    $windows = @{}
    foreach ($endpoint in 'daily-cloudcode-pa.googleapis.com', 'cloudcode-pa.googleapis.com') {
        try {
            $summary = Invoke-RestMethod -Method Post -Uri "https://${endpoint}/v1internal:retrieveUserQuotaSummary" -Headers $headers -UserAgent $agent -ContentType 'application/json' -Body $body -MaximumRedirection 0 -TimeoutSec 6 -ErrorAction Stop
        } catch { continue }
        $groups = @($summary.groups | Where-Object { $_.buckets })
        if (-not $groups.Count) { $groups = @(@{ buckets = $summary.buckets }) }
        foreach ($group in $groups) {
            foreach ($bucket in $group.buckets) {
                if ($bucket.disabled -or $null -eq $bucket.remainingFraction -or -not $bucket.bucketId) { continue }
                $name = switch -Wildcard ($bucket.bucketId) {
                    'gemini-argon-*' { 'Gemini Argon'; break }
                    'gemini-*' { 'Gemini'; break }
                    '3p-*' { 'Claude & GPT'; break }
                    default { if ($group.displayName) { $group.displayName } else { $bucket.bucketId } }
                }
                $period = switch ($bucket.window) {
                    'weekly' { 'Weekly' }
                    '5h' { '5h' }
                    default { if ($bucket.displayName) { $bucket.displayName } else { 'Quota' } }
                }
                $minutes = switch ($bucket.window) {
                    'weekly' { 10080 }
                    '5h' { 300 }
                    default { 0 }
                }
                $percent = [Math]::Min(100.0, [Math]::Max(0.0, 100.0 * [double]$bucket.remainingFraction))
                $id = "$($bucket.bucketId)/$period"
                if (-not $windows.ContainsKey($id) -or $percent -lt $windows[$id].Percent) {
                    $windows[$id] = New-Window "$name · $period" $percent $bucket.resetTime $minutes
                }
            }
        }
    }
    if (-not $windows.Count) { throw 'Antigravity did not return quota data.' }
    $windows.Values | Sort-Object Name
}
$canvas = [Drawing.ColorTranslator]::FromHtml('#000000')
$surface = [Drawing.ColorTranslator]::FromHtml('#111111')
$line = [Drawing.ColorTranslator]::FromHtml('#2b2b2b')
$ink = [Drawing.ColorTranslator]::FromHtml('#f1f3f7')
$muted = [Drawing.ColorTranslator]::FromHtml('#a0a0a0')
$font = [Drawing.Font]::new('Segoe UI', 9)
$bold = [Drawing.Font]::new('Segoe UI', 9, [Drawing.FontStyle]::Bold)

$form = [Windows.Forms.Form]::new()
$form.Text = 'AI Usage'
$form.Font = $font
$form.AutoScaleMode = 'Font'
$form.ClientSize = [Drawing.Size]::new(346, 610)
$form.FormBorderStyle = 'None'
$form.StartPosition = 'Manual'
$form.BackColor = $canvas
$form.ForeColor = $ink
$form.ShowInTaskbar = $false
$form.TopMost = $true
$form.KeyPreview = $true

function New-Label($parent, $text, $x, $y, $width, $height, $color) {
    $label = [Windows.Forms.Label]::new()
    $label.SetBounds($x, $y, $width, $height)
    $label.Text = $text
    $label.ForeColor = $color
    $parent.Controls.Add($label)
    return $label
}
# Windows may repaint before PowerShell has a runspace on the calling thread.
Add-Type -ReferencedAssemblies System.Windows.Forms, System.Drawing, ([PSObject].Assembly.Location) -TypeDefinition @"
using System;
using System.Collections;
using System.Drawing;
using System.Drawing.Drawing2D;
using System.Runtime.InteropServices;
using System.Windows.Forms;
using System.Management.Automation.Runspaces;

public static class UsageTrayEvents
{
    // Keep native message dispatch independent of whichever runspace was last active.
    private static void Invoke(Runspace ui, Action action)
    {
        var previous = Runspace.DefaultRunspace;
        Runspace.DefaultRunspace = ui;
        try { action(); }
        finally { Runspace.DefaultRunspace = previous; }
    }

    public static EventHandler Bind(EventHandler handler)
    {
        var ui = Runspace.DefaultRunspace;
        return (sender, e) => Invoke(ui, () => handler(sender, e));
    }

    public static KeyEventHandler BindKey(KeyEventHandler handler)
    {
        var ui = Runspace.DefaultRunspace;
        return (sender, e) => Invoke(ui, () => handler(sender, e));
    }

    public static FormClosingEventHandler BindClosing(FormClosingEventHandler handler)
    {
        var ui = Runspace.DefaultRunspace;
        return (sender, e) => Invoke(ui, () => handler(sender, e));
    }
}

public static class UsageMemory
{
    [StructLayout(LayoutKind.Sequential)]
    private struct MemoryStatus
    {
        public uint Length, Load;
        public ulong TotalPhysical, AvailablePhysical, TotalCommit, AvailableCommit;
        public ulong TotalVirtual, AvailableVirtual, AvailableExtendedVirtual;
    }

    [DllImport("kernel32.dll")]
    [return: MarshalAs(UnmanagedType.Bool)]
    private static extern bool GlobalMemoryStatusEx(ref MemoryStatus status);

    public static bool IsLow()
    {
        var status = new MemoryStatus();
        status.Length = (uint)Marshal.SizeOf(typeof(MemoryStatus));
        return GlobalMemoryStatusEx(ref status) && status.AvailableCommit < 128UL * 1024 * 1024;
    }
}

public sealed class UsageHoverForm : Form
{
    protected override bool ShowWithoutActivation { get { return true; } }

    protected override void WndProc(ref Message message)
    {
        const int MouseActivate = 0x0021;
        const int NoActivate = 3;
        if (message.Msg == MouseActivate)
        {
            message.Result = (IntPtr)NoActivate;
            return;
        }
        base.WndProc(ref message);
    }
}

public sealed class UsageDragButton : Button
{
    protected override void OnPaint(PaintEventArgs e)
    {
        e.Graphics.Clear(BackColor);
        if (Image == null) return;
        int x = (ClientSize.Width - Image.Width) / 2;
        int y = (ClientSize.Height - Image.Height) / 2;
        e.Graphics.DrawImageUnscaled(Image, x, y);
    }

    private Point origin, start;
    private bool dragged;

    protected override void OnMouseDown(MouseEventArgs e)
    {
        if (e.Button == MouseButtons.Left)
        {
            dragged = false;
            origin = Cursor.Position;
            start = FindForm().Location;
        }
        base.OnMouseDown(e);
    }

    protected override void OnMouseMove(MouseEventArgs e)
    {
        base.OnMouseMove(e);
        if (!Capture || e.Button != MouseButtons.Left) return;
        Point cursor = Cursor.Position;
        int dx = cursor.X - origin.X, dy = cursor.Y - origin.Y;
        Size threshold = SystemInformation.DragSize;
        if (!dragged && Math.Abs(dx) * 2 < threshold.Width && Math.Abs(dy) * 2 < threshold.Height) return;
        dragged = true;
        Form window = FindForm();
        Rectangle area = Screen.FromPoint(cursor).WorkingArea;
        window.Location = new Point(
            Math.Max(area.Left, Math.Min(start.X + dx, area.Right - window.Width)),
            Math.Max(area.Top, Math.Min(start.Y + dy, area.Bottom - window.Height)));
    }

    protected override void OnClick(EventArgs e)
    {
        if (!dragged) base.OnClick(e);
    }

    protected override void OnMouseUp(MouseEventArgs e)
    {
        base.OnMouseUp(e);
        if (e.Button == MouseButtons.Left) dragged = false;
    }
}

public static class UsageTrayPainting
{
    public static void AttachCard(Panel panel, Color canvas, Brush border, Brush surface)
    {
        panel.Paint += (sender, e) =>
        {
            e.Graphics.SmoothingMode = SmoothingMode.AntiAlias;
            e.Graphics.Clear(canvas);
            FillRounded(e.Graphics, border, 0, 0, panel.Width, panel.Height, 12);
            FillRounded(e.Graphics, surface, 1, 1, panel.Width - 2, panel.Height - 2, 11);
        };
    }

    public static void AttachBar(Label bar, Brush track)
    {
        bar.Paint += (sender, e) =>
        {
            var data = (IDictionary)bar.Tag;
            const int inset = 2;
            int width = bar.Width - 2 * inset;
            if (width <= 0) return;
            double fraction;
            if (!double.TryParse(Convert.ToString(data["Fraction"]), out fraction) || double.IsNaN(fraction))
                fraction = 0;
            int filled = (int)Math.Round(width * Math.Max(0, Math.Min(1, fraction)));
            e.Graphics.Clear(bar.BackColor);
            e.Graphics.FillRectangle(track, inset, 2, width, bar.Height - 4);
            if (filled > 0) e.Graphics.FillRectangle((Brush)data["Accent"], inset, 2, filled, bar.Height - 4);
            double pace;
            if (double.TryParse(Convert.ToString(data["Pace"]), out pace) && !double.IsNaN(pace))
            {
                int x = inset + (int)Math.Round((width - 1) * Math.Max(0, Math.Min(1, pace)));
                e.Graphics.DrawLine(Pens.White, x, 0, x, bar.Height - 1);
            }
        };
    }

    public static void AttachRing(Label label, Color track, Color background)
    {
        label.Paint += (sender, e) =>
        {
            var data = (IDictionary)label.Tag;
            const float start = 120, span = 300;
            float sweep = (float)(span * Convert.ToDouble(data["Fraction"]));
            var bounds = new Rectangle(3, 3, label.Width - 7, label.Height - 7);
            e.Graphics.Clear(background);
            e.Graphics.SmoothingMode = SmoothingMode.AntiAlias;
            using (var guide = new Pen(track, 3))
            using (var accent = new Pen((Color)data["Accent"], 3))
            {
                e.Graphics.DrawArc(guide, bounds, start, span);
                if (sweep > 0) e.Graphics.DrawArc(accent, bounds, start, sweep);
            }
            if (data["Pace"] != null)
            {
                double angle = (start + span * Convert.ToDouble(data["Pace"])) * Math.PI / 180;
                double dx = Math.Cos(angle), dy = Math.Sin(angle);
                float cx = bounds.Left + bounds.Width / 2f, cy = bounds.Top + bounds.Height / 2f;
                double radius = bounds.Width / 2.0;
                using (var edge = new Pen(background, 3.5f))
                using (var tick = new Pen(Color.White, 1.5f))
                {
                    var inner = new PointF(cx + (float)((radius - 3) * dx), cy + (float)((radius - 3) * dy));
                    var outer = new PointF(cx + (float)((radius + 3) * dx), cy + (float)((radius + 3) * dy));
                    e.Graphics.DrawLine(edge, inner, outer);
                    e.Graphics.DrawLine(tick, inner, outer);
                }
            }
            TextRenderer.DrawText(e.Graphics, label.Text, label.Font, label.ClientRectangle,
                label.ForeColor, TextFormatFlags.HorizontalCenter | TextFormatFlags.VerticalCenter);
        };
    }

    private static void FillRounded(Graphics graphics, Brush brush, int x, int y, int width, int height, int radius)
    {
        if (width <= 0 || height <= 0) return;
        int diameter = Math.Min(2 * radius, Math.Min(width, height));
        using (var path = new GraphicsPath())
        {
            path.AddArc(x, y, diameter, diameter, 180, 90);
            path.AddArc(x + width - diameter, y, diameter, diameter, 270, 90);
            path.AddArc(x + width - diameter, y + height - diameter, diameter, diameter, 0, 90);
            path.AddArc(x, y + height - diameter, diameter, diameter, 90, 90);
            path.CloseFigure();
            graphics.FillPath(brush, path);
        }
    }
}
"@
$borderBrush = [Drawing.SolidBrush]::new($line)
$surfaceBrush = [Drawing.SolidBrush]::new($surface)
$goBrush = [Drawing.SolidBrush]::new([Drawing.ColorTranslator]::FromHtml('#5b9bbd'))
$codexBrush = [Drawing.SolidBrush]::new($ink)
$large = [Drawing.Font]::new('Segoe UI Semibold', 18)
$small = [Drawing.Font]::new('Segoe UI', 8)
$cardTips = [Windows.Forms.ToolTip]::new()
function New-CardSurface($top, $height) {
    $panel = [Windows.Forms.Panel]::new()
    $panel.SetBounds(8, $top, 330, $height)
    $panel.BackColor = $surface
    [UsageTrayPainting]::AttachCard($panel, $canvas, $borderBrush, $surfaceBrush)
    $form.Controls.Add($panel)
    return $panel
}
$ledgerFont = [Drawing.Font]::new('Segoe UI', 9.5)
$ledgerFocusFont = [Drawing.Font]::new('Segoe UI Semibold', 12)
$ledgerValueFont = [Drawing.Font]::new('Segoe UI Semibold', 10)
$ledgerSecondary = [Drawing.ColorTranslator]::FromHtml('#c4ccc8')
function New-Card($title, $initial, $top, $rowCount, $accent) {
    $height = 128 + 26 * $rowCount
    $panel = New-CardSurface $top $height
    $badge = New-Label $panel $initial 13 13 30 30 $ink
    $badge.BackColor = $line
    $badge.TextAlign = 'MiddleCenter'
    $badge.Font = $bold
    $heading = New-Label $panel $title 50 18 175 20 $ink
    $heading.Font = $bold
    $count = $rowCount + 1
    $rows = @(
        for ($i = 0; $i -lt $count; $i++) {
            $y = 47 + 26 * $i
            $name = New-Label $panel '' 13 $y 73 22 $ink
            $value = New-Label $panel '' 86 $y 63 22 $ink
            $resetTime = New-Label $panel '' 149 $y 104 22 $ledgerSecondary
            $bar = New-Label $panel '' 264 ($y + 6) 52 10 $ink
            $bar.Tag = @{ Fraction = 0.0; Accent = $accent }
            [UsageTrayPainting]::AttachBar($bar, $borderBrush)
            $name.Font = $ledgerFont
            $value.Font = $ledgerValueFont
            $resetTime.Font = $ledgerFont
            $value.TextAlign = 'MiddleRight'
            $resetTime.TextAlign = 'MiddleRight'
            @{ Name = $name; Value = $value; Reset = $resetTime; Bar = $bar }
        }
    )
    $divider = New-Label $panel '' 14 ($height - 50) 300 1 $ink
    $divider.BackColor = $line
    $reset = New-Label $panel 'Loading usage...' 12 ($height - 47) 305 20 $ledgerSecondary
    $pace = New-Label $panel '' 12 ($height - 25) 146 17 $muted
    $reset.Font = $ledgerFont
    $pace.Font = $ledgerFont
    $remaining = New-Label $panel '' 158 ($height - 25) 158 17 $muted
    $remaining.Font = $ledgerFont
    $remaining.TextAlign = 'TopRight'
    return @{ Panel = $panel; Heading = $heading; Rows = $rows; Reset = $reset; Pace = $pace; Remaining = $remaining }
}
function Set-Card($card, $focus, $other, $errorText) {
    $card.Reset.Text = $errorText -replace '\r?\n', ' '
    $card.Pace.Text = ''
    $card.Remaining.Text = ''
    $cardTips.SetToolTip($card.Reset, '')
    $now = [DateTimeOffset]::Now
    $windows = @(@($focus) + @($other) | Where-Object { $_ })
    for ($i = 0; $i -lt $card.Rows.Count; $i++) {
        $row = $card.Rows[$i]
        $window = $windows[$i]
        foreach ($control in @($row.Name, $row.Value, $row.Reset, $row.Bar)) { $control.Visible = [bool]$window }
        if (!$window) { continue }
        $remaining = [Math]::Max(0, [Math]::Min(100, 100 - $window.Percent))
        $row.Name.Text = $window.Name
        $isFocus = $focus -and $window.Name -eq $focus.Name
        $row.Name.Font = if ($isFocus) { $ledgerValueFont } else { $ledgerFont }
        $row.Value.Font = if ($isFocus) { $ledgerFocusFont } else { $ledgerValueFont }
        $row.Bar.Height = if ($isFocus) { 13 } else { 8 }
        $row.Bar.Top = 47 + 26 * $i + $(if ($isFocus) { 4 } else { 7 })
        $row.Value.ForeColor = if ($isFocus) { $row.Bar.Tag.Accent.Color } else { $ledgerSecondary }
        $row.Value.Text = '{0:0}%' -f $remaining
        $row.Reset.Text = if ($window.Reset) { $window.Reset.ToString('MMM d HH:mm') } else { '—' }
        $row.Bar.Tag.Fraction = $remaining / 100
        $row.Bar.Tag.Pace = Get-PaceFraction $window $now
        $row.Bar.Invalidate()
    }
    if (-not $focus) { return }
    $card.Reset.Text = 'Reset time unavailable'
    if (-not $focus.Reset) { return }
    $countdown = Format-Countdown $focus.Reset $now
    $card.Reset.Text = '{0} resets in {1}' -f $focus.Name, ($countdown -replace ' left$', '')
    if ($focus.Reset -le $now) { $card.Reset.Text = "$($focus.Name) awaiting reset" }
    $cardTips.SetToolTip($card.Reset, $focus.Reset.ToString('MMM d, HH:mm'))
    $days = ($focus.Reset - $now).TotalDays
    $remaining = [Math]::Max(0.0, 100 - $focus.Percent)
    $card.Remaining.Text = '{0:0.#}% left' -f $remaining
    if ($days -ge 1) { $card.Remaining.Text = '{0:0.#}% / day left' -f ($remaining / $days) }
    $pace = Get-PaceFraction $focus $now
    if ($null -ne $pace) {
        $difference = $remaining - ($pace * 100)
        if ([Math]::Abs($difference) -lt 0.5) {
            $card.Pace.Text = 'On pace'
            $card.Pace.ForeColor = $muted
        } elseif ($difference -gt 0) {
            $card.Pace.Text = 'Under pace by {0:0.#}%' -f $difference
            $card.Pace.ForeColor = [Drawing.ColorTranslator]::FromHtml('#86c99c')
        } else {
            $card.Pace.Text = 'Over pace by {0:0.#}%' -f (-$difference)
            $card.Pace.ForeColor = [Drawing.ColorTranslator]::FromHtml('#e6b96c')
        }
    }
}

$title = New-Label $form 'Usage limits' 11 6 194 22 $ink
$title.Font = $bold
$codexCard = New-Card 'ChatGPT (Codex)' '✦' 31 1 $codexBrush
$goCard = New-Card 'OpenCode Go' '⌘' 193 2 $goBrush
$goCard.Heading.Top = 10
$deepSeekLabel = New-Label $goCard.Panel '' 50 30 174 17 $muted
$deepSeekLabel.Font = $small
Update-DeepSeekLabel
$antigravityPanel = New-CardSurface 381 188
$antigravityBadge = New-Label $antigravityPanel '✧' 13 13 30 30 $ink
$antigravityBadge.BackColor = $line
$antigravityBadge.TextAlign = 'MiddleCenter'
$antigravityBadge.Font = $bold
$antigravityHeading = New-Label $antigravityPanel 'Antigravity' 50 18 150 20 $ink
$antigravityHeading.Font = $bold
$antigravityCaption = New-Label $antigravityPanel 'Model quotas' 202 19 114 18 $muted
$antigravityCaption.TextAlign = 'TopRight'
$antigravityCaption.Font = $small
$antigravityRows = [Windows.Forms.Panel]::new()
$antigravityRows.SetBounds(13, 47, 305, 111)
$antigravityRows.AutoScroll = $true
$antigravityPanel.Controls.Add($antigravityRows)
$antigravityDivider = New-Label $antigravityPanel '' 14 160 300 1 $ink
$antigravityDivider.BackColor = $line
$antigravityPace = New-Label $antigravityPanel 'Weekly pace unavailable' 12 163 303 21 $ledgerSecondary
$antigravityPace.Font = $ledgerFont
$antigravityBrush = [Drawing.SolidBrush]::new([Drawing.ColorTranslator]::FromHtml('#8c7bd1'))
$lowQuotaBrush = [Drawing.SolidBrush]::new([Drawing.ColorTranslator]::FromHtml('#e6b96c'))
$null = New-Label $antigravityRows 'Loading usage...' 0 0 290 22 $muted

function Set-AntigravityRows($windows) {
    $antigravityPace.Text = 'Weekly pace unavailable'
    $antigravityPace.ForeColor = $ledgerSecondary
    foreach ($period in '5h', 'Weekly') {
        $hoverUsage["Antigravity Gemini/$period"] = $windows |
            Where-Object { $_.Name -eq "Gemini · $period" } |
            Sort-Object Percent, Reset | Select-Object -First 1
    }
    $windows = @($windows | Where-Object { $_.Name -notin @('Gemini · 5h', 'Gemini · Weekly') })
    while ($antigravityRows.Controls.Count) { $antigravityRows.Controls[0].Dispose() }
    $antigravityRows.AutoScrollPosition = [Drawing.Point]::Empty
    if (-not $windows.Count) {
        $null = New-Label $antigravityRows "Limits unavailable.`nCheck your Antigravity sign-in in T3 Code." 0 2 295 44 $muted
        return
    }
    $windows = @($windows | Sort-Object { if ($_.Name -eq 'Gemini · Weekly') { 0 } else { 1 } }, Name)
    $antigravityCaption.Text = 'Model quotas'
    $width = $antigravityRows.ClientSize.Width
    if ($windows.Count -gt 6) { $width -= [Windows.Forms.SystemInformation]::VerticalScrollBarWidth }
    $now = [DateTimeOffset]::Now
    for ($i = 0; $i -lt $windows.Count; $i++) {
        $window = $windows[$i]
        $top = $i * 27
        $label = New-Label $antigravityRows $window.Name 0 $top ($width - 126) 19 $ink
        $isFocus = $window.Name -eq 'Gemini · Weekly'
        $label.Font = if ($isFocus) { $ledgerValueFont } else { $ledgerFont }
        $metric = New-Label $antigravityRows ('{0:0}%' -f $window.Percent) ($width - 126) $top 49 24 $ink
        $metric.Font = if ($isFocus) { $ledgerFocusFont } else { $ledgerValueFont }
        $metric.ForeColor = if ($isFocus) { [Drawing.ColorTranslator]::FromHtml('#c6adee') } else { $ledgerSecondary }
        $metric.TextAlign = 'TopRight'
        $barHeight = if ($isFocus) { 13 } else { 8 }
        $barOffset = if ($isFocus) { 5 } else { 7 }
        $bar = New-Label $antigravityRows '' ($width - 66) ($top + $barOffset) 64 $barHeight $ink
        $bar.Tag = @{
            Fraction = $window.Percent / 100
            Pace = Get-PaceFraction $window $now
            Accent = $antigravityBrush
        }
        if ($window.Percent -le 25) { $bar.Tag.Accent = $lowQuotaBrush }
        [UsageTrayPainting]::AttachBar($bar, $borderBrush)
        if ($window.Reset) {
            $resetText = 'Reset: {0} · {1}' -f $window.Reset.ToString('MMM d, HH:mm'), (Format-Countdown $window.Reset $now)
            if ($null -ne $bar.Tag.Pace) {
                $expected = $bar.Tag.Pace * 100
                $delta = $window.Percent - $expected
                $paceText = if ([Math]::Abs($delta) -lt 0.5) { 'On pace' }
                    elseif ($delta -gt 0) { '{0:0.#}% under pace' -f $delta }
                    else { '{0:0.#}% over pace' -f (-$delta) }
                $resetText += "`nEven pace: $([Math]::Round($expected))% left. $paceText."
                if ($isFocus) {
                    if ([Math]::Abs($delta) -lt 0.5) {
                        $antigravityPace.Text = 'On pace'
                    } elseif ($delta -gt 0) {
                        $antigravityPace.Text = 'Under pace by {0:0.#}%' -f $delta
                        $antigravityPace.ForeColor = [Drawing.ColorTranslator]::FromHtml('#86c99c')
                    } else {
                        $antigravityPace.Text = 'Over pace by {0:0.#}%' -f (-$delta)
                        $antigravityPace.ForeColor = [Drawing.ColorTranslator]::FromHtml('#e6b96c')
                    }
                }
            }
            foreach ($control in @($label, $metric, $bar)) { $cardTips.SetToolTip($control, $resetText) }
        }
    }
}

$status = New-Label $form 'Loading...' 10 583 150 20 $muted
$status.Font = $small
function New-FooterButton($text, $x, $width) {
    $button = [Windows.Forms.Button]::new()
    $button.Text = $text
    $button.SetBounds($x, 576, $width, 26)
    $button.FlatStyle = 'Flat'
    $button.FlatAppearance.BorderColor = $line
    $button.FlatAppearance.MouseOverBackColor = $line
    $button.BackColor = $surface
    $button.ForeColor = $ink
    $form.Controls.Add($button)
    return $button
}
$refresh = New-FooterButton 'Refresh' 182 86
$hide = New-FooterButton 'Hide' 274 64
$hide.Add_Click([UsageTrayEvents]::Bind({ Hide-Card }))
$form.Add_KeyDown([UsageTrayEvents]::BindKey({ param($sender, $e) if ($e.KeyCode -eq 'Escape') { Hide-Card } }))

$hoverUsage = @{}
function Set-CodexResult($limits) {
    $primary = New-Window (Get-CodexWindowName $limits.primary.windowDurationMins 'Primary') $limits.primary.usedPercent $limits.primary.resetsAt $limits.primary.windowDurationMins -Unix
    $secondary = New-Window (Get-CodexWindowName $limits.secondary.windowDurationMins 'Secondary') $limits.secondary.usedPercent $limits.secondary.resetsAt $limits.secondary.windowDurationMins -Unix
    $hoverUsage['Codex/5h'] = @($primary, $secondary) | Where-Object { $_.Minutes -eq 300 } | Select-Object -First 1
    $hoverUsage['Codex/Weekly'] = @($primary, $secondary) | Where-Object { $_.Minutes -eq 10080 } | Select-Object -First 1
    if ($secondary) {
        Set-Card $codexCard $secondary @($primary | Where-Object { $_ }) 'No limits available'
    } else {
        Set-Card $codexCard $primary @() "Limits unavailable.`nCheck your Codex sign-in."
    }
}
function Set-GoResult($usage) {
    $windows = @(
        New-Window '5h' $usage.rolling.percent $usage.rolling.resetsAt 300
        New-Window 'Weekly' $usage.weekly.percent $usage.weekly.resetsAt 10080
        New-Window 'Monthly' $usage.monthly.percent $usage.monthly.resetsAt -CalendarMonth
    )
    $hoverUsage['OpenCode Go/5h'] = $windows | Where-Object { $_.Name -eq '5h' }
    $hoverUsage['OpenCode Go/Weekly'] = $windows | Where-Object { $_.Name -eq 'Weekly' }
    $hoverUsage['OpenCode Go/Monthly'] = $windows | Where-Object { $_.Name -eq 'Monthly' }
    $focus = $windows | Select-Object -Last 1
    Set-Card $goCard $focus @($windows | Select-Object -SkipLast 1) "Limits unavailable.`nCheck your OpenCode Go key and connection."
}

$providers = @{
    'Get-CodexUsage' = { param($data) Set-CodexResult ($data | Select-Object -First 1) }
    'Get-GoUsage' = { param($data) Set-GoResult ($data | Select-Object -First 1) }
    'Get-AntigravityUsage' = { param($data) Set-AntigravityRows $data }
}
$workerState = [Management.Automation.Runspaces.InitialSessionState]::CreateDefault2()
foreach ($name in @($providers.Keys) + 'New-Window') {
    $definition = (Get-Command $name -CommandType Function).Definition
    $workerState.Commands.Add([Management.Automation.Runspaces.SessionStateFunctionEntry]::new($name, $definition))
}
$workerPool = [RunspaceFactory]::CreateRunspacePool(1, 1, $workerState, $Host)
$workerPool.ThreadOptions = 'ReuseThread'
$workerPool.Open()
$pending = @{}
$lastSuccess = @{}
$script:refreshFailed = $false
$refreshPoll = [Windows.Forms.Timer]::new()
$refreshPoll.Interval = 200
$refreshPoll.Add_Tick([UsageTrayEvents]::Bind({
    foreach ($name in @($pending.Keys)) {
        $request = $pending[$name]
        if (-not $request.Handle.IsCompleted) { continue }
        try { $data = @($request.Worker.EndInvoke($request.Handle)) }
        catch { $data = @() }
        finally {
            $request.Worker.Dispose()
            $pending.Remove($name)
        }
        if ($data.Count -and $null -ne $data[0]) {
            & $providers[$name] $data
            $lastSuccess[$name] = $true
        } else {
            $script:refreshFailed = $true
            if (-not $lastSuccess.ContainsKey($name)) { & $providers[$name] @() }
        }
    }
    if (-not $pending.Count) {
        $refreshPoll.Stop()
        $status.Text = if ($script:refreshFailed) { 'Some usage may be stale' } else { 'Checked ' + (Get-Date).ToString('HH:mm') }
        $refresh.Enabled = $true
        $script:usageRefreshDue = [DateTime]::UtcNow.AddMinutes(1)
    }
}))
function Update-Usage {
    if ($pending.Count) { return }
    if ([UsageMemory]::IsLow()) {
        $status.Text = 'Waiting for memory'
        $script:usageRefreshDue = [DateTime]::UtcNow.AddMinutes(1)
        return
    }
    $status.Text = 'Refreshing...'
    $refresh.Enabled = $false
    $script:refreshFailed = $false
    foreach ($name in $providers.Keys) {
        $worker = $null
        try {
            $worker = [PowerShell]::Create()
            $worker.RunspacePool = $workerPool
            $null = $worker.AddScript('$ErrorActionPreference = "Stop"; ' + $name)
            $pending[$name] = @{ Worker = $worker; Handle = $worker.BeginInvoke() }
        } catch {
            if ($worker) { $worker.Dispose() }
            $script:refreshFailed = $true
        }
    }
    $refreshPoll.Start()
}
$menu = [Windows.Forms.ContextMenuStrip]::new()
$openItem = $menu.Items.Add('Open usage')
$refreshItem = $menu.Items.Add('Refresh')
$exitItem = $menu.Items.Add('Exit')
$launcher = [UsageHoverForm]::new()
$launcher.AccessibleName = 'AI Usage Button'
$launcher.FormBorderStyle = 'None'
$launcher.StartPosition = 'Manual'
$launcher.ClientSize = [Drawing.Size]::new(30, 30)
$launcher.TopMost = $true
$launcher.ShowInTaskbar = $false

$toggle = [UsageDragButton]::new()
$toggle.AccessibleName = 'Toggle AI usage card'
$toggle.Size = [Drawing.Size]::new(30, 30)
$launcher.Add_Shown([UsageTrayEvents]::Bind({
    # Clip the native minimum-width window to the button's hit area.
    $toggle.Left = $launcher.ClientSize.Width - $toggle.Width
    $launcher.Region = [Drawing.Region]::new($toggle.Bounds)
    $area = [Windows.Forms.Screen]::PrimaryScreen.WorkingArea
    $launcher.Location = [Drawing.Point]::new(($area.Right - $launcher.Width - 16), ($area.Bottom - $launcher.Height - 16))
}))
$buttonBackground = $surface
$launcher.BackColor = $buttonBackground
$toggle.FlatStyle = 'Flat'
$toggle.UseVisualStyleBackColor = $false
$toggle.FlatAppearance.BorderSize = 0
$toggle.FlatAppearance.MouseOverBackColor = $buttonBackground
$toggle.FlatAppearance.MouseDownBackColor = $buttonBackground
$toggle.BackColor = $buttonBackground
$toggle.TabStop = $false
$toggle.Cursor = [Windows.Forms.Cursors]::Hand
$toggle.ContextMenuStrip = $menu
$launcher.Controls.Add($toggle)
function Update-FloatingStatus {
    $color = switch -Regex ($deepSeekLabel.Text) {
        '^DeepSeek · Off-peak' { [Drawing.ColorTranslator]::FromHtml('#86c99c') }
        '^DeepSeek · Peak' { [Drawing.ColorTranslator]::FromHtml('#ef7777') }
        default { [Drawing.Color]::Silver }
    }
    $weekly = $hoverUsage['Codex/Weekly']
    $remaining = if ($weekly) { [Math]::Max(0, [Math]::Min(100, 100 - $weekly.Percent)) } else { $null }
    $iconState = '{0}/{1}' -f $color.ToArgb(), $remaining
    if ($toggle.Tag -eq $iconState) { return }
    $icon = [Drawing.Bitmap]::new(24, 24)
    $graphics = [Drawing.Graphics]::FromImage($icon)
    $track = [Drawing.Pen]::new([Drawing.Color]::DimGray, 2.5)
    $accent = [Drawing.Pen]::new($color, 2.5)
    try {
        $graphics.SmoothingMode = 'AntiAlias'
        $graphics.DrawEllipse($track, 3, 3, 18, 18)
        if ($remaining -gt 0) {
            $fill = [Drawing.SolidBrush]::new($color)
            try {
                $graphics.FillPie($fill, 6, 6, 12, 12, -90, [single](3.6 * $remaining))
            } finally { $fill.Dispose() }
            $graphics.DrawArc($accent, 3, 3, 18, 18, -90, [single](3.6 * $remaining))
        }
    } finally {
        $track.Dispose()
        $accent.Dispose()
        $graphics.Dispose()
    }
    $toggle.Tag = $iconState
    $previous = $toggle.Image
    $toggle.Image = $icon
    if ($previous) { $previous.Dispose() }
}
Update-DeepSeekLabel
Update-FloatingStatus

$fade = [Windows.Forms.Timer]::new()
$fade.Interval = 15
$fadeClock = [Diagnostics.Stopwatch]::new()
$script:cardOpen = $false
$script:fadeFrom = 0.0
$script:fadeTo = 1.0
$script:fadeDuration = 140.0
$fade.Add_Tick([UsageTrayEvents]::Bind({
    $progress = [Math]::Min(1.0, $fadeClock.Elapsed.TotalMilliseconds / $script:fadeDuration)
    $eased = 1 - [Math]::Pow(1 - $progress, 3)
    $form.Opacity = $script:fadeFrom + ($script:fadeTo - $script:fadeFrom) * $eased
    if ($progress -ge 1) {
        $fade.Stop()
        if (-not $script:cardOpen) { $form.Hide() }
    }
}))
function Fade-Card([double]$target, [double]$duration) {
    if (-not [Windows.Forms.SystemInformation]::IsMenuAnimationEnabled) {
        $fade.Stop()
        $form.Opacity = $target
        if ($target -eq 0) { $form.Hide() }
        return
    }
    $script:fadeFrom = $form.Opacity
    $script:fadeTo = $target
    $script:fadeDuration = $duration
    $fadeClock.Restart()
    $fade.Start()
}
function Show-Card {
    $preview.Hide()
    Update-QuotaDashboard
    if ($script:cardOpen) { $form.Activate(); return }
    $script:cardOpen = $true
    if (-not $form.Visible) {
        $area = [Windows.Forms.Screen]::FromControl($launcher).WorkingArea
        $x = [Math]::Max($area.Left, $launcher.Right - $form.Width)
        $y = $launcher.Top - $form.Height - 8
        if ($y -lt $area.Top) {
            $y = [Math]::Max($area.Top, [Math]::Min($launcher.Bottom + 8, $area.Bottom - $form.Height))
        }
        $form.Location = [Drawing.Point]::new($x, $y)
        $form.Opacity = 0
        $form.Show()
    }
    $form.Activate()
    Fade-Card 1 140
    if ($status.Text -eq 'Loading...') { Update-Usage }
}
function Hide-Card {
    if (-not $script:cardOpen) { return }
    $script:cardOpen = $false
    Fade-Card 0 100
}
$toggle.Add_Click([UsageTrayEvents]::Bind({ if ($script:cardOpen) { Hide-Card } else { Show-Card } }))
$form.Add_Deactivate([UsageTrayEvents]::Bind({
    $buttonBounds = $toggle.RectangleToScreen($toggle.ClientRectangle)
    if (!$buttonBounds.Contains([Windows.Forms.Cursor]::Position)) { Hide-Card }
}))
$form.Add_FormClosing([UsageTrayEvents]::BindClosing({ param($sender, $e) if ($e.CloseReason -eq 'UserClosing') { $e.Cancel = $true; Hide-Card } }))
$openItem.Add_Click([UsageTrayEvents]::Bind({ Show-Card }))
$refreshItem.Add_Click([UsageTrayEvents]::Bind({ Update-Usage }))
$refresh.Add_Click([UsageTrayEvents]::Bind({ Update-Usage }))
$exitItem.Add_Click([UsageTrayEvents]::Bind({ [Windows.Forms.Application]::Exit() }))
$timer = [Windows.Forms.Timer]::new()
$timer.Interval = 1000
$timer.Add_Tick([UsageTrayEvents]::Bind({
    Update-DeepSeekLabel
    Update-FloatingStatus
    if ($preview.Visible) { Update-HoverPreview }
    if ($form.Visible) { Update-QuotaDashboard }
    if ($usageSignal.WaitOne(0)) { $script:usageRefreshDue = [DateTime]::UtcNow.AddSeconds(4) }
    if ([DateTime]::UtcNow -ge $script:usageRefreshDue) { Update-Usage }
}))
$preview = [UsageHoverForm]::new()
$preview.StartPosition = 'Manual'
$preview.FormBorderStyle = 'None'
$preview.ShowInTaskbar = $false
$preview.TopMost = $true
$preview.BackColor = $canvas
$preview.Font = $font
$geminiAccent = [Drawing.SolidBrush]::new([Drawing.ColorTranslator]::FromHtml('#c6adee'))
$codexAccent = [Drawing.SolidBrush]::new([Drawing.ColorTranslator]::FromHtml('#b4c9ff'))
$goAccent = [Drawing.SolidBrush]::new([Drawing.ColorTranslator]::FromHtml('#91d9b9'))
$previewRows = @{}
$cards = @(
    @{ Name = 'Codex'; Periods = @('5h', 'Weekly'); Focus = 'Weekly'; Accent = $codexAccent }
    @{ Name = 'OpenCode Go'; Periods = @('5h', 'Weekly', 'Monthly'); Focus = 'Monthly'; Accent = $goAccent }
    @{ Name = 'Antigravity Gemini'; Periods = @('5h', 'Weekly'); Focus = 'Weekly'; Accent = $geminiAccent }
)
$top = 6
foreach ($card in $cards) {
    $panel = [Windows.Forms.Panel]::new()
    $height = 31 + 31 * $card.Periods.Count
    $panel.SetBounds(6, $top, 294, $height)
    $preview.Controls.Add($panel)
    [UsageTrayPainting]::AttachCard($panel, $canvas, $borderBrush, $surfaceBrush)
    $heading = New-Label $panel $card.Name 12 6 270 19 $card.Accent.Color
    $heading.Font = $bold
    for ($i = 0; $i -lt $card.Periods.Count; $i++) {
        $period = $card.Periods[$i]
        $y = 26 + 31 * $i
        $label = New-Label $panel $period 12 $y 65 18 $ink
        $value = New-Label $panel '' 78 $y 57 18 $ink
        $reset = New-Label $panel '' 140 $y 142 18 $ledgerSecondary
        foreach ($caption in @($label, $value, $reset)) { $caption.Font = $small }
        $isPriority = $period -eq $card.Focus
        if ($isPriority) {
            $label.Font = $ledgerValueFont
            $value.Font = $ledgerValueFont
            $value.ForeColor = $card.Accent.Color
        }
        $reset.TextAlign = 'MiddleRight'
        $barHeight = if ($isPriority) { 11 } else { 7 }
        $bar = New-Label $panel '' 12 ($y + 18) 270 $barHeight $ink
        $bar.Tag = @{ Fraction = 0.0; Accent = $card.Accent }
        [UsageTrayPainting]::AttachBar($bar, $borderBrush)
        $previewRows["$($card.Name)/$period"] = @{ Value = $value; Bar = $bar; Reset = $reset; IsGemini = $card.Name -eq 'Antigravity Gemini' }
    }
    $top += $height + 6
}
$preview.ClientSize = [Drawing.Size]::new(306, ($top + 22))
$previewFooter = New-Label $preview '' 12 $top 282 20 $muted
$previewFooter.Font = $small
function Update-HoverPreview {
    $now = [DateTimeOffset]::Now
    foreach ($key in $previewRows.Keys) {
        $row = $previewRows[$key]
        $window = $hoverUsage[$key]
        $remaining = if (!$window) { 0 } elseif ($row.IsGemini) { $window.Percent } else { 100 - $window.Percent }
        $remaining = [Math]::Max(0, [Math]::Min(100, $remaining))
        $row.Value.Text = if ($window) { '{0:0}% left' -f $remaining } else { '—' }
        $row.Bar.Tag.Fraction = $remaining / 100
        $row.Bar.Tag.Pace = Get-PaceFraction $window $now
        $row.Bar.Invalidate()
        $row.Reset.Text = if ($window -and $window.Reset) {
            'Resets ' + $window.Reset.ToString('MMM d HH:mm')
        } elseif (!$window -and ($pending.Count -or $status.Text -eq 'Loading...')) { 'Loading…' } else { 'Unavailable' }
    }
    $previewFooter.Text = $deepSeekLabel.Text
    $previewFooter.ForeColor = $deepSeekLabel.ForeColor
}
$hoverTimer = [Windows.Forms.Timer]::new()
$hoverTimer.Interval = 100
function Update-HoverVisibility {
    $point = [Windows.Forms.Cursor]::Position
    $overButton = $toggle.RectangleToScreen($toggle.ClientRectangle).Contains($point)
    $blocked = $form.Visible -or $menu.Visible -or [Windows.Forms.Control]::MouseButtons -ne 'None'
    if ($blocked -or (-not $overButton -and -not ($preview.Visible -and $preview.Bounds.Contains($point)))) {
        if ($preview.Visible) { $preview.Hide() }
        if (!$overButton) { $hoverTimer.Stop() }
        return
    }
    if ($preview.Visible) { return }
    $buttonBounds = $toggle.RectangleToScreen($toggle.ClientRectangle)
    $area = [Windows.Forms.Screen]::FromPoint($point).WorkingArea
    $x = [Math]::Max($area.Left, [Math]::Min($buttonBounds.Right - $preview.Width, $area.Right - $preview.Width))
    $y = $buttonBounds.Top - $preview.Height
    if ($y -lt $area.Top) { $y = [Math]::Min($buttonBounds.Bottom, $area.Bottom - $preview.Height) }
    $preview.Location = [Drawing.Point]::new($x, [Math]::Max($area.Top, $y))
    Update-HoverPreview
    $preview.Show()
}
$hoverTimer.Add_Tick([UsageTrayEvents]::Bind({ Update-HoverVisibility }))
$toggle.Add_MouseEnter([UsageTrayEvents]::Bind({
    $hoverTimer.Start()
    Update-HoverVisibility
}))
# Full dashboard: priority comparison, then grouped secondary quotas.
$codexCard.Panel.Hide()
$goCard.Panel.Hide()
$antigravityPanel.Hide()
$antigravityPanel.Top = 415
$antigravityHeading.Text = 'More Antigravity limits'
$antigravityDivider.Hide()
$antigravityPace.Hide()
$antigravityRows.Height = 132
$title.Left = 13
$title.Top = 8
$title.Font = $ledgerValueFont
$dashboardDeepSeek = New-Label $form '' 166 9 167 19 $muted
$dashboardDeepSeek.Font = $small
$dashboardDeepSeek.TextAlign = 'MiddleRight'
$priorityPanel = New-CardSurface 31 144
$otherPanel = New-CardSurface 183 223
$otherHeading = New-Label $otherPanel 'Other limits' 12 7 294 19 $ink
$otherHeading.Font = $ledgerValueFont
$panelRule = [Drawing.ColorTranslator]::FromHtml('#292e2b')
foreach ($columnEdge in 110, 214) {
    $rule = New-Label $priorityPanel '' $columnEdge 12 1 119 $muted
    $rule.BackColor = $panelRule
}
$dashboardRows = @{}
$prioritySpecs = @(
    @{ Name = 'Codex'; Period = 'Weekly'; Key = 'Codex/Weekly'; Accent = $codexAccent }
    @{ Name = 'Gemini'; Period = 'Weekly'; Key = 'Antigravity Gemini/Weekly'; Accent = $geminiAccent }
    @{ Name = 'OpenCode Go'; Period = 'Monthly'; Key = 'OpenCode Go/Monthly'; Accent = $goAccent }
)
for ($i = 0; $i -lt $prioritySpecs.Count; $i++) {
    $spec = $prioritySpecs[$i]
    $x = 12 + 104 * $i
    $name = New-Label $priorityPanel $spec.Name $x 10 98 18 $spec.Accent.Color
    $name.Font = $bold
    $periodLabel = New-Label $priorityPanel $spec.Period $x 28 98 15 $ledgerSecondary
    $periodLabel.Font = $small
    $value = New-Label $priorityPanel '—' $x 43 98 31 $ink
    $value.Font = $large
    $bar = New-Label $priorityPanel '' $x 76 93 9 $ink
    $pace = New-Label $priorityPanel '' $x 88 98 18 $muted
    $reset = New-Label $priorityPanel '' $x 107 101 28 $ledgerSecondary
    $pace.Font = $small
    $reset.Font = $small
    $bar.Tag = @{ Fraction = 0.0; Accent = $spec.Accent }
    [UsageTrayPainting]::AttachBar($bar, $borderBrush)
    $dashboardRows[$spec.Key] = @{ Value = $value; Bar = $bar; Pace = $pace; Reset = $reset }
}
$groupSpecs = @(
    @{ Name = 'Antigravity · Gemini'; Keys = @('Antigravity Gemini/5h'); Accent = $geminiAccent }
    @{ Name = 'Codex'; Keys = @('Codex/5h'); Accent = $codexAccent }
    @{ Name = 'OpenCode Go'; Keys = @('OpenCode Go/5h', 'OpenCode Go/Weekly'); Accent = $goAccent }
)
$y = 29
foreach ($group in $groupSpecs) {
    $heading = New-Label $otherPanel $group.Name 12 $y 300 19 $group.Accent.Color
    $heading.Font = $bold
    $y += 21
    foreach ($key in $group.Keys) {
        $period = ($key -split '/')[-1]
        $label = New-Label $otherPanel $period 12 $y 70 19 $ledgerSecondary
        $value = New-Label $otherPanel '—' 252 $y 65 19 $ink
        $label.Font = $ledgerFont
        $value.Font = $ledgerFont
        $value.TextAlign = 'MiddleRight'
        $bar = New-Label $otherPanel '' 80 ($y + 4) 165 10 $ink
        $bar.Tag = @{ Fraction = 0.0; Accent = $group.Accent }
        [UsageTrayPainting]::AttachBar($bar, $borderBrush)
        $dashboardRows[$key] = @{ Value = $value; Bar = $bar }
        $y += 26
    }
    if ($group.Name -ne 'OpenCode Go') {
        $rule = New-Label $otherPanel '' 12 $y 305 1 $muted
        $rule.BackColor = $panelRule
    }
    $y += 5
}
$more = New-FooterButton 'Show more Antigravity limits' 8 330
$more.Top = 413
$more.Height = 29
$more.Font = $ledgerFont
$more.FlatAppearance.BorderColor = $panelRule
$footerRule = New-Label $form '' 8 449 330 1 $muted
$footerRule.BackColor = $panelRule
$refresh.Font = $ledgerValueFont
$hide.Font = $ledgerFont
$refresh.BackColor = [Drawing.ColorTranslator]::FromHtml('#25332c')
$refresh.FlatAppearance.BorderColor = [Drawing.ColorTranslator]::FromHtml('#455b4d')
$refresh.FlatAppearance.MouseOverBackColor = [Drawing.ColorTranslator]::FromHtml('#31443a')
$script:moreExpanded = $false
$form.ClientSize = [Drawing.Size]::new(346, 493)
$refresh.Top = $hide.Top = 457
$status.Top = 462
$antigravityPanel.Top = $otherPanel.Top
$antigravityPanel.Height = $otherPanel.Height
$antigravityRows.Height = 162
$more.Add_Click([UsageTrayEvents]::Bind({
    $script:moreExpanded = !$script:moreExpanded
    $otherPanel.Visible = !$script:moreExpanded
    $antigravityPanel.Visible = $script:moreExpanded
    $more.Text = if ($script:moreExpanded) { 'Back to other limits' } else { 'Show more Antigravity limits' }
}))
function Update-QuotaDashboard {
    $now = [DateTimeOffset]::Now
    $dashboardDeepSeek.Text = $deepSeekLabel.Text -replace '^DeepSeek · ', ''
    $dashboardDeepSeek.ForeColor = $deepSeekLabel.ForeColor
    foreach ($key in $dashboardRows.Keys) {
        $row = $dashboardRows[$key]
        $window = $hoverUsage[$key]
        $remaining = if (!$window) { 0 } elseif ($key.StartsWith('Antigravity')) { $window.Percent } else { 100 - $window.Percent }
        $remaining = [Math]::Max(0, [Math]::Min(100, $remaining))
        $pace = Get-PaceFraction $window $now
        $row.Value.Text = if ($window) { '{0:0}%' -f $remaining } else { '—' }
        $row.Bar.Tag.Fraction = $remaining / 100
        $row.Bar.Tag.Pace = $pace
        $row.Bar.Invalidate()
        if ($row.Pace) {
            $row.Pace.ForeColor = $ledgerSecondary
            $row.Pace.Text = ''
            if ($null -ne $pace) {
                $delta = $remaining - 100 * $pace
                if ([Math]::Abs($delta) -lt 0.5) { $row.Pace.Text = 'On pace' }
                elseif ($delta -gt 0) {
                    $row.Pace.Text = '{0:0.#}% under pace' -f $delta
                    $row.Pace.ForeColor = [Drawing.ColorTranslator]::FromHtml('#86c99c')
                } else {
                    $row.Pace.Text = '{0:0.#}% over pace' -f (-$delta)
                    $row.Pace.ForeColor = [Drawing.ColorTranslator]::FromHtml('#e6b96c')
                }
            }
            $row.Reset.Text = if ($window.Reset) { "Resets " + $window.Reset.ToString('HH:mm') + "`n" + $window.Reset.ToString('ddd, MMM d') } else { '' }
        }
    }
}
$timer.Start()
$area = [Windows.Forms.Screen]::PrimaryScreen.WorkingArea
$launcher.Location = [Drawing.Point]::new(($area.Right - $launcher.Width - 16), ($area.Bottom - $launcher.Height - 16))
try { [Windows.Forms.Application]::Run($launcher) }
finally {
    $hoverTimer.Dispose()
    $preview.Dispose()
    $timer.Dispose()
    $fade.Dispose()
    $refreshPoll.Dispose()
    $stopping = @($pending.Values | ForEach-Object {
        @{ Worker = $_.Worker; Handle = $_.Worker.BeginStop($null, $null) }
    })
    foreach ($request in $stopping) {
        $request.Worker.EndStop($request.Handle)
        $request.Worker.Dispose()
    }
    $workerPool.Dispose()
    if ($toggle.Image) { $toggle.Image.Dispose() }
    $usageSignal.Dispose()
}