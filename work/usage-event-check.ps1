param([switch]$RefreshExisting)

$isFirstInstance = $false
$usageSignal = [Threading.EventWaitHandle]::new($false, 'AutoReset', 'Local\CodexUsageTray-EventTest', [ref]$isFirstInstance)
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
                $percent = [Math]::Min(100.0, [Math]::Max(0.0, 100.0 * [double]$bucket.remainingFraction))
                $id = $bucket.bucketId
                if (-not $windows.ContainsKey($id) -or $percent -lt $windows[$id].Percent) {
                    $windows[$id] = New-Window "$name · $period" $percent $bucket.resetTime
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

    public static void ClickWithoutRunspace(Button button)
    {
        var previous = Runspace.DefaultRunspace;
        Runspace.DefaultRunspace = null;
        try { button.PerformClick(); }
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
            var filled = (int)Math.Round(bar.Width * Convert.ToDouble(data["Fraction"]));
            e.Graphics.SmoothingMode = SmoothingMode.AntiAlias;
            FillRounded(e.Graphics, track, 0, 0, bar.Width, bar.Height, 3);
            FillRounded(e.Graphics, (Brush)data["Accent"], 0, 0, filled, bar.Height, 3);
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
function New-Card($title, $initial, $top, $rowCount, $accent) {
    $height = 116 + (32 * $rowCount)
    $panel = New-CardSurface $top $height
    $badge = New-Label $panel $initial 13 13 30 30 $ink
    $badge.BackColor = $line
    $badge.TextAlign = 'MiddleCenter'
    $badge.Font = $bold
    $heading = New-Label $panel $title 50 18 175 20 $ink
    $heading.Font = $bold
    $metric = New-Label $panel '--' 224 7 92 32 $ink
    $metric.Font = $large
    $metric.TextAlign = 'TopRight'
    $period = New-Label $panel '' 195 40 121 16 $muted
    $period.Font = $small
    $period.TextAlign = 'TopRight'
    $rows = @(
        for ($i = 0; $i -lt $rowCount; $i++) {
            $y = 57 + 32 * $i
            $name = New-Label $panel '' 12 $y 70 18 $ink
            $summary = New-Label $panel '' 82 $y 234 18 $muted
            $summary.TextAlign = 'TopRight'
            $summary.Font = $small
            $bar = New-Label $panel '' 14 ($y + 20) 300 6 $ink
            $bar.Tag = @{ Fraction = 0.0; Accent = $accent }
            [UsageTrayPainting]::AttachBar($bar, $borderBrush)
            @{ Name = $name; Summary = $summary; Bar = $bar }
        }
    )
    $divider = New-Label $panel '' 14 ($height - 35) 300 1 $ink
    $divider.BackColor = $line
    $reset = New-Label $panel 'Loading usage...' 12 ($height - 59) 305 19 $muted
    $pace = New-Label $panel '' 12 ($height - 29) 146 17 $muted
    $pace.Font = $small
    $remaining = New-Label $panel '' 158 ($height - 29) 158 17 $muted
    $remaining.Font = $small
    $remaining.TextAlign = 'TopRight'
    return @{ Panel = $panel; Heading = $heading; Metric = $metric; Period = $period; Rows = $rows; Reset = $reset; Pace = $pace; Remaining = $remaining }
}
function Set-Card($card, $focus, $other, $errorText) {
    $card.Metric.Text = '--'
    $card.Period.Text = ''
    $card.Reset.Text = $errorText -replace '\r?\n', ' '
    $card.Pace.Text = ''
    $card.Remaining.Text = ''
    $cardTips.SetToolTip($card.Reset, '')
    for ($i = 0; $i -lt $card.Rows.Count; $i++) {
        $row = $card.Rows[$i]
        $window = $other[$i]
        foreach ($control in @($row.Name, $row.Summary, $row.Bar)) { $control.Visible = [bool]$window }
        if ($window) {
            $row.Name.Text = $window.Name
            $row.Summary.Text = '{0}  ·  {1:0}% used' -f (Format-Countdown $window.Reset ([DateTimeOffset]::Now)), $window.Percent
            $row.Bar.Tag.Fraction = [Math]::Min(1.0, [Math]::Max(0.0, $window.Percent / 100))
            $row.Bar.Invalidate()
        }
    }
    if (-not $focus) { return }
    $now = [DateTimeOffset]::Now
    $card.Metric.Text = '{0:0}%' -f $focus.Percent
    $card.Period.Text = "$($focus.Name) used"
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
    if ($focus.Minutes -gt 0 -and $days -gt 0) {
        $elapsed = [Math]::Max(0.0, 1 - ($days * 1440 / $focus.Minutes))
        $difference = $elapsed * 100 - $focus.Percent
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
$codexCard = New-Card 'ChatGPT (Codex)' 'C' 31 1 $codexBrush
$goCard = New-Card 'OpenCode Go' 'O' 187 2 $goBrush
$goCard.Heading.Top = 10
$deepSeekLabel = New-Label $goCard.Panel '' 50 30 174 17 $muted
$deepSeekLabel.Font = $small
Update-DeepSeekLabel
$antigravityPanel = New-CardSurface 375 194
$antigravityBadge = New-Label $antigravityPanel 'A' 13 13 30 30 $ink
$antigravityBadge.BackColor = $line
$antigravityBadge.TextAlign = 'MiddleCenter'
$antigravityBadge.Font = $bold
$antigravityHeading = New-Label $antigravityPanel 'Antigravity' 50 18 150 20 $ink
$antigravityHeading.Font = $bold
$antigravityCaption = New-Label $antigravityPanel 'Model quotas' 202 19 114 18 $muted
$antigravityCaption.TextAlign = 'TopRight'
$antigravityCaption.Font = $small
$antigravityRows = [Windows.Forms.Panel]::new()
$antigravityRows.SetBounds(13, 47, 305, 138)
$antigravityRows.AutoScroll = $true
$antigravityPanel.Controls.Add($antigravityRows)
$antigravityBrush = [Drawing.SolidBrush]::new([Drawing.ColorTranslator]::FromHtml('#8c7bd1'))
$lowQuotaBrush = [Drawing.SolidBrush]::new([Drawing.ColorTranslator]::FromHtml('#e6b96c'))
$null = New-Label $antigravityRows 'Loading usage...' 0 0 290 22 $muted

function Set-AntigravityRows($windows) {
    while ($antigravityRows.Controls.Count) { $antigravityRows.Controls[0].Dispose() }
    $antigravityRows.AutoScrollPosition = [Drawing.Point]::Empty
    if (-not $windows.Count) {
        $null = New-Label $antigravityRows "Limits unavailable.`nCheck your Antigravity sign-in in T3 Code." 0 2 295 44 $muted
        return
    }
    $width = $antigravityRows.ClientSize.Width
    if ($windows.Count -gt 5) { $width -= [Windows.Forms.SystemInformation]::VerticalScrollBarWidth }
    $now = [DateTimeOffset]::Now
    for ($i = 0; $i -lt $windows.Count; $i++) {
        $window = $windows[$i]
        $top = $i * 27
        $label = New-Label $antigravityRows $window.Name 0 $top ($width - 67) 17 $ink
        $label.Font = $small
        $metric = New-Label $antigravityRows ('{0:0}% left' -f $window.Percent) ($width - 67) $top 67 17 $muted
        $metric.Font = $small
        $metric.TextAlign = 'TopRight'
        $bar = New-Label $antigravityRows '' 2 ($top + 18) ($width - 4) 5 $ink
        $bar.Tag = @{
            Fraction = $window.Percent / 100
            Accent = if ($window.Percent -le 25) { $lowQuotaBrush } else { $antigravityBrush }
        }
        [UsageTrayPainting]::AttachBar($bar, $borderBrush)
        if ($window.Reset) {
            $resetText = 'Reset: {0} · {1}' -f $window.Reset.ToString('MMM d, HH:mm'), (Format-Countdown $window.Reset $now)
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

function Set-CodexResult($limits) {
    $primary = New-Window (Get-CodexWindowName $limits.primary.windowDurationMins 'Primary') $limits.primary.usedPercent $limits.primary.resetsAt $limits.primary.windowDurationMins -Unix
    $secondary = New-Window (Get-CodexWindowName $limits.secondary.windowDurationMins 'Secondary') $limits.secondary.usedPercent $limits.secondary.resetsAt $limits.secondary.windowDurationMins -Unix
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
$workerPool = [RunspaceFactory]::CreateRunspacePool(1, $providers.Count, $workerState, $Host)
$workerPool.ThreadOptions = 'ReuseThread'
$workerPool.Open()
$pending = @{}
$refreshPoll = [Windows.Forms.Timer]::new()
$refreshPoll.Interval = 45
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
        & $providers[$name] $data
    }
    if (-not $pending.Count) {
        $refreshPoll.Stop()
        $status.Text = 'Checked ' + (Get-Date).ToString('HH:mm')
        $refresh.Enabled = $true
        $script:usageRefreshDue = [DateTime]::UtcNow.AddMinutes(5)
    }
}))
function Update-Usage {
    if ($pending.Count) { return }
    $status.Text = 'Refreshing...'
    $refresh.Enabled = $false
    foreach ($name in $providers.Keys) {
        $worker = [PowerShell]::Create()
        $worker.RunspacePool = $workerPool
        $null = $worker.AddScript('$ErrorActionPreference = "Stop"; ' + $name)
        $pending[$name] = @{ Worker = $worker; Handle = $worker.BeginInvoke() }
    }
    $refreshPoll.Start()
}
$menu = [Windows.Forms.ContextMenuStrip]::new()
$openItem = $menu.Items.Add('Open usage')
$refreshItem = $menu.Items.Add('Refresh')
$exitItem = $menu.Items.Add('Exit')
$launcher = [Windows.Forms.Form]::new()
$launcher.AccessibleName = 'AI Usage Button'
$launcher.FormBorderStyle = 'None'
$launcher.StartPosition = 'Manual'
$launcher.ClientSize = [Drawing.Size]::new(40, 40)
$launcher.TopMost = $true
$launcher.ShowInTaskbar = $false

$toggle = [Windows.Forms.Button]::new()
$toggle.AccessibleName = 'Toggle AI usage card'
$toggle.Size = [Drawing.Size]::new(40, 40)
$launcher.Add_Shown([UsageTrayEvents]::Bind({
    # Clip the native minimum-width window to the button's hit area.
    $toggle.Left = $launcher.ClientSize.Width - $toggle.Width
    $launcher.Region = [Drawing.Region]::new($toggle.Bounds)
    $area = [Windows.Forms.Screen]::PrimaryScreen.WorkingArea
    $launcher.Location = [Drawing.Point]::new(($area.Right - $launcher.Width - 16), ($area.Bottom - $launcher.Height - 16))
}))
$toggle.FlatStyle = 'Flat'
$toggle.FlatAppearance.BorderColor = $line
$toggle.FlatAppearance.MouseOverBackColor = [Drawing.Color]::FromArgb(55, 55, 55)
$toggle.FlatAppearance.MouseDownBackColor = $line
$toggle.BackColor = $surface
$toggle.Cursor = [Windows.Forms.Cursors]::Hand
$toggle.ContextMenuStrip = $menu
$launcher.Controls.Add($toggle)
$tooltip = [Windows.Forms.ToolTip]::new()
$tooltip.SetToolTip($toggle, 'Show AI usage')
$toggleIcon = [Drawing.Bitmap]::new(18, 16)
$iconCanvas = [Drawing.Graphics]::FromImage($toggleIcon)
try {
    $iconCanvas.FillRectangle([Drawing.Brushes]::Silver, 0, 10, 4, 6)
    $iconCanvas.FillRectangle([Drawing.Brushes]::Silver, 7, 5, 4, 11)
    $iconCanvas.FillRectangle([Drawing.Brushes]::Silver, 14, 0, 4, 16)
} finally { $iconCanvas.Dispose() }
$toggle.Image = $toggleIcon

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
    if ($script:cardOpen) { $form.Activate(); return }
    $script:cardOpen = $true
    if (-not $form.Visible) {
        $area = [Windows.Forms.Screen]::FromControl($launcher).WorkingArea
        $x = [Math]::Max($area.Left, $launcher.Right - $form.Width)
        $y = [Math]::Max($area.Top, $launcher.Top - $form.Height - 8)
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
$form.Add_FormClosing([UsageTrayEvents]::BindClosing({ param($sender, $e) if ($e.CloseReason -eq 'UserClosing') { $e.Cancel = $true; Hide-Card } }))
$openItem.Add_Click([UsageTrayEvents]::Bind({ Show-Card }))
$refreshItem.Add_Click([UsageTrayEvents]::Bind({ Update-Usage }))
$refresh.Add_Click([UsageTrayEvents]::Bind({ Update-Usage }))
$exitItem.Add_Click([UsageTrayEvents]::Bind({ [Windows.Forms.Application]::Exit() }))
$timer = [Windows.Forms.Timer]::new()
$timer.Interval = 1000
$timer.Add_Tick([UsageTrayEvents]::Bind({
    Update-DeepSeekLabel
    if ($usageSignal.WaitOne(0)) { $script:usageRefreshDue = [DateTime]::UtcNow.AddSeconds(4) }
    if ([DateTime]::UtcNow -ge $script:usageRefreshDue) { Update-Usage }
}))
$timer.Start()
$area = [Windows.Forms.Screen]::PrimaryScreen.WorkingArea
$launcher.Location = [Drawing.Point]::new(($area.Right - $launcher.Width - 16), ($area.Bottom - $launcher.Height - 16))

$ErrorActionPreference = 'Stop'
$launcher.Show()
[UsageTrayEvents]::ClickWithoutRunspace($toggle)
if (-not $form.Visible -or -not $pending.Count) { throw 'Card did not appear before usage completed' }
$until = [DateTime]::UtcNow.AddMilliseconds(250)
do { [Windows.Forms.Application]::DoEvents(); Start-Sleep -Milliseconds 10 } while ([DateTime]::UtcNow -lt $until)
if ($form.Opacity -lt 0.99) { throw 'Open animation did not complete' }
[UsageTrayEvents]::ClickWithoutRunspace($toggle)
[UsageTrayEvents]::ClickWithoutRunspace($toggle)
$until = [DateTime]::UtcNow.AddMilliseconds(250)
do { [Windows.Forms.Application]::DoEvents(); Start-Sleep -Milliseconds 10 } while ([DateTime]::UtcNow -lt $until)
if (-not $form.Visible -or $form.Opacity -lt 0.99) { throw 'Rapid reopen left the card hidden' }
Hide-Card
$until = [DateTime]::UtcNow.AddMilliseconds(220)
do { [Windows.Forms.Application]::DoEvents(); Start-Sleep -Milliseconds 10 } while ([DateTime]::UtcNow -lt $until)
if ($form.Visible) { throw 'Close animation did not hide the card' }
$deadline = [DateTime]::UtcNow.AddSeconds(28)
while ($pending.Count -and [DateTime]::UtcNow -lt $deadline) {
    [Windows.Forms.Application]::DoEvents()
    Start-Sleep -Milliseconds 15
}
if ($pending.Count -or $codexCard.Metric.Text -eq '--' -or $goCard.Metric.Text -eq '--' -or $antigravityRows.Controls.Count -lt 3) { throw "Usage refresh did not complete for every provider. Codex present: $($codexCard.Metric.Text -ne '--'). Go present: $($goCard.Metric.Text -ne '--'). Antigravity present: $($antigravityRows.Controls.Count -gt 1)." }
'Clicks with no active runspace, animations, and all three live quota sources passed.'

$timer.Dispose()
$fade.Dispose()
$refreshPoll.Dispose()
$workerPool.Dispose()
$usageSignal.Dispose()
$launcher.Dispose()
$form.Dispose()