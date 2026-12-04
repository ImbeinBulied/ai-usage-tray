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
function New-Window($name, $percent, $reset, [int]$minutes = 0, [switch]$Unix) {
    if ($null -eq $percent) { return }
    $date = $null
    if ($reset) {
        try {
            if ($Unix) { $date = [DateTimeOffset]::FromUnixTimeSeconds([long]$reset).ToLocalTime() }
            else { $date = ([DateTimeOffset]$reset).ToLocalTime() }
        } catch { $date = $null }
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
function Get-CodexWindowName($minutes, $fallback) {
    if ($minutes -eq 10080) { return 'Weekly' }
    if ($minutes -gt 0 -and $minutes % 60 -eq 0) { return '{0}h' -f ($minutes / 60) }
    if ($minutes -gt 0) { return "${minutes}m" }
    return $fallback
}

$canvas = [Drawing.ColorTranslator]::FromHtml('#000000')
$surface = [Drawing.ColorTranslator]::FromHtml('#111111')
$line = [Drawing.ColorTranslator]::FromHtml('#2b2b2b')
$ink = [Drawing.ColorTranslator]::FromHtml('#f1f3f7')
$muted = [Drawing.ColorTranslator]::FromHtml('#a0a0a0')
$fill = [Drawing.ColorTranslator]::FromHtml('#b4b4b4')
$fillBrush = [Drawing.SolidBrush]::new($fill)
$font = [Drawing.Font]::new('Segoe UI', 9)
$bold = [Drawing.Font]::new('Segoe UI', 9, [Drawing.FontStyle]::Bold)

$form = [Windows.Forms.Form]::new()
$form.Text = 'AI Usage'
$form.Font = $font
$form.AutoScaleMode = 'Font'
$form.ClientSize = [Drawing.Size]::new(346, 406)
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
function Draw-RoundedFill($graphics, $brush, [int]$x, [int]$y, [int]$width, [int]$height, [int]$radius) {
    if ($width -le 0 -or $height -le 0) { return }
    $d = [Math]::Min(2 * $radius, [Math]::Min($width, $height))
    $path = [Drawing.Drawing2D.GraphicsPath]::new()
    try {
        $path.AddArc($x, $y, $d, $d, 180, 90)
        $path.AddArc(($x + $width - $d), $y, $d, $d, 270, 90)
        $path.AddArc(($x + $width - $d), ($y + $height - $d), $d, $d, 0, 90)
        $path.AddArc($x, ($y + $height - $d), $d, $d, 90, 90)
        $path.CloseFigure()
        $graphics.FillPath($brush, $path)
    } finally { $path.Dispose() }
}
$borderBrush = [Drawing.SolidBrush]::new($line)
$surfaceBrush = [Drawing.SolidBrush]::new($surface)
$goBrush = [Drawing.SolidBrush]::new([Drawing.ColorTranslator]::FromHtml('#5b9bbd'))
$codexBrush = [Drawing.SolidBrush]::new($ink)
$large = [Drawing.Font]::new('Segoe UI Semibold', 18)
$small = [Drawing.Font]::new('Segoe UI', 8)
$cardTips = [Windows.Forms.ToolTip]::new()
function New-Card($title, $initial, $top, $rowCount, $accent) {
    $height = 116 + (32 * $rowCount)
    $panel = [Windows.Forms.Panel]::new()
    $panel.SetBounds(8, $top, 330, $height)
    $panel.BackColor = $surface
    $panel.Add_Paint({
        param($sender, $e)
        $e.Graphics.SmoothingMode = 'AntiAlias'
        $e.Graphics.Clear($canvas)
        Draw-RoundedFill $e.Graphics $borderBrush 0 0 $sender.Width $sender.Height 12
        Draw-RoundedFill $e.Graphics $surfaceBrush 1 1 ($sender.Width - 2) ($sender.Height - 2) 11
    })
    $form.Controls.Add($panel)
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
            $bar.Add_Paint({
                param($sender, $e)
                $e.Graphics.SmoothingMode = 'AntiAlias'
                Draw-RoundedFill $e.Graphics $borderBrush 0 0 $sender.Width $sender.Height 3
                Draw-RoundedFill $e.Graphics $sender.Tag.Accent 0 0 ([int]($sender.Width * $sender.Tag.Fraction)) $sender.Height 3
            })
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
    return @{ Metric = $metric; Period = $period; Rows = $rows; Reset = $reset; Pace = $pace; Remaining = $remaining }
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
$status = New-Label $form 'Loading...' 10 379 150 20 $muted
$status.Font = $small
function New-FooterButton($text, $x, $width) {
    $button = [Windows.Forms.Button]::new()
    $button.Text = $text
    $button.SetBounds($x, 372, $width, 26)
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
$hide.Add_Click({ $form.Hide() })
$form.Add_KeyDown({ param($sender, $e) if ($e.KeyCode -eq 'Escape') { $form.Hide() } })

function Update-Usage {
    $status.Text = 'Refreshing...'
    $form.Refresh()
    try {
        $c = Get-CodexUsage
        $primary = New-Window (Get-CodexWindowName $c.primary.windowDurationMins 'Primary') $c.primary.usedPercent $c.primary.resetsAt $c.primary.windowDurationMins -Unix
        $secondary = New-Window (Get-CodexWindowName $c.secondary.windowDurationMins 'Secondary') $c.secondary.usedPercent $c.secondary.resetsAt $c.secondary.windowDurationMins -Unix
        if ($secondary) {
            Set-Card $codexCard $secondary @($primary | Where-Object { $_ }) 'No limits available'
        } else {
            Set-Card $codexCard $primary @() 'No limits available'
        }
    } catch { Set-Card $codexCard $null @() "Limits unavailable.`nCheck your Codex sign-in." }
    try {
        $g = Get-GoUsage
        $windows = @(
            New-Window '5h' $g.rolling.percent $g.rolling.resetsAt 300
            New-Window 'Weekly' $g.weekly.percent $g.weekly.resetsAt 10080
            New-Window 'Monthly' $g.monthly.percent $g.monthly.resetsAt
        )
        $focus = $windows | Select-Object -Last 1
        Set-Card $goCard $focus @($windows | Select-Object -SkipLast 1) 'No limits available'
    } catch { Set-Card $goCard $null @() "Limits unavailable.`nCheck your OpenCode Go key and connection." }
    $status.Text = 'Checked ' + (Get-Date).ToString('HH:mm')
}
$tray = [Windows.Forms.NotifyIcon]::new()
$tray.Icon = [Drawing.SystemIcons]::Information
$tray.Text = 'AI usage - click to open'
$menu = [Windows.Forms.ContextMenuStrip]::new()
$openItem = $menu.Items.Add('Open usage')
$refreshItem = $menu.Items.Add('Refresh')
$exitItem = $menu.Items.Add('Exit')
$tray.ContextMenuStrip = $menu
$tray.Visible = $true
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
$launcher.Add_Shown({
    # Clip the native minimum-width window to the button's hit area.
    $toggle.Left = $launcher.ClientSize.Width - $toggle.Width
    $launcher.Region = [Drawing.Region]::new($toggle.Bounds)
    $area = [Windows.Forms.Screen]::PrimaryScreen.WorkingArea
    $launcher.Location = [Drawing.Point]::new(($area.Right - $launcher.Width - 16), ($area.Bottom - $launcher.Height - 16))
})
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
$toggle.Add_Paint({
    param($sender, $eventArgs)
    $x = [int](($sender.ClientSize.Width - 18) / 2)
    $y = [int](($sender.ClientSize.Height - 16) / 2)
    $eventArgs.Graphics.FillRectangle($fillBrush, $x, ($y + 10), 4, 6)
    $eventArgs.Graphics.FillRectangle($fillBrush, ($x + 7), ($y + 5), 4, 11)
    $eventArgs.Graphics.FillRectangle($fillBrush, ($x + 14), $y, 4, 16)
})

function Show-Card {
    $area = [Windows.Forms.Screen]::FromControl($launcher).WorkingArea
    $x = [Math]::Max($area.Left, $launcher.Right - $form.Width)
    $y = [Math]::Max($area.Top, $launcher.Top - $form.Height - 8)
    $form.Location = [Drawing.Point]::new($x, $y)
    $form.Show()
    $form.Activate()
}
$toggle.Add_Click({ if ($form.Visible) { $form.Hide() } else { Show-Card } })
$form.Add_FormClosing({ param($sender, $e) if ($e.CloseReason -eq 'UserClosing') { $e.Cancel = $true; $form.Hide() } })
$tray.Add_MouseClick({ param($sender, $e) if ($e.Button -eq 'Left') { Show-Card } })
$openItem.Add_Click({ Show-Card })
$refreshItem.Add_Click({ Update-Usage })
$refresh.Add_Click({ Update-Usage })
$exitItem.Add_Click({ $tray.Visible = $false; $tray.Dispose(); [Windows.Forms.Application]::Exit() })
$timer = [Windows.Forms.Timer]::new()
$timer.Interval = 300000
$timer.Add_Tick({ Update-Usage })
$timer.Start()

$area = [Windows.Forms.Screen]::PrimaryScreen.WorkingArea
$launcher.Location = [Drawing.Point]::new(($area.Right - $launcher.Width - 16), ($area.Bottom - $launcher.Height - 16))

function Get-CodexUsage {
    @{
        primary = @{ usedPercent = 5; windowDurationMins = 300; resetsAt = [DateTimeOffset]::Now.AddHours(3.5).ToUnixTimeSeconds() }
        secondary = @{ usedPercent = 46; windowDurationMins = 10080; resetsAt = [DateTimeOffset]::Now.AddDays(2.96).ToUnixTimeSeconds() }
    }
}
function Get-GoUsage {
    @{
        rolling = @{ percent = 1; resetsAt = [DateTimeOffset]::Now.AddHours(4.18).ToString('o') }
        weekly = @{ percent = 60; resetsAt = [DateTimeOffset]::Now.AddHours(8.3).ToString('o') }
        monthly = @{ percent = 90; resetsAt = [DateTimeOffset]::Now.AddDays(2.04).ToString('o') }
    }
}

$ErrorActionPreference = 'Stop'
$launcher.Show()
[Windows.Forms.Application]::DoEvents()
$toggle.PerformClick()
Update-Usage
[Windows.Forms.Application]::DoEvents()
if ($codexCard.Metric.Text -ne '46%' -or $goCard.Metric.Text -ne '90%' -or $goCard.Rows[1].Bar.Tag.Fraction -ne 0.6 -or $codexCard.Pace.Text -notmatch 'Under pace') { throw 'Usage state did not render' }
$bitmap = [Drawing.Bitmap]::new($form.Width, $form.Height)
$form.DrawToBitmap($bitmap, [Drawing.Rectangle]::new(0, 0, $bitmap.Width, $bitmap.Height))
$bitmap.Save((Join-Path $PSScriptRoot 't3-usage-preview.png'))
$bitmap.Dispose()
Set-Card $goCard $null @() 'Limits unavailable.'
if ($goCard.Metric.Text -ne '--' -or $goCard.Rows[0].Bar.Visible) { throw 'Missing data state did not clear previous usage' }
$toggle.PerformClick()
if ($form.Visible -or -not $launcher.Visible -or -not $launcher.TopMost -or $timer.Interval -ne 300000) { throw 'Floating button or refresh regression' }
$tray.Dispose()
$launcher.Dispose()
$form.Dispose()