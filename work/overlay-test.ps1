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
    if ($minutes -eq 10080) { return 'Wk' }
    if ($minutes -gt 0 -and $minutes % 60 -eq 0) { return '{0}h' -f ($minutes / 60) }
    if ($minutes -gt 0) { return "${minutes}m" }
    return $fallback
}

$canvas = [Drawing.ColorTranslator]::FromHtml('#151515')
$surface = [Drawing.ColorTranslator]::FromHtml('#191919')
$line = [Drawing.ColorTranslator]::FromHtml('#555555')
$ink = [Drawing.ColorTranslator]::FromHtml('#dedede')
$muted = [Drawing.ColorTranslator]::FromHtml('#a0a0a0')
$fill = [Drawing.ColorTranslator]::FromHtml('#b4b4b4')
$fillBrush = [Drawing.SolidBrush]::new($fill)
$font = [Drawing.Font]::new('Consolas', 11)
$bold = [Drawing.Font]::new('Consolas', 11, [Drawing.FontStyle]::Bold)

$form = [Windows.Forms.Form]::new()
$form.Text = 'AI Usage'
$form.Font = $font
$form.AutoScaleMode = 'Font'
$form.ClientSize = [Drawing.Size]::new(332, 400)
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
function New-Card($title, $top) {
    $panel = [Windows.Forms.Panel]::new()
    $panel.SetBounds(0, $top, 332, 174)
    $panel.BackColor = $line
    $form.Controls.Add($panel)
    $content = [Windows.Forms.Panel]::new()
    $content.SetBounds(1, 1, 330, 172)
    $content.BackColor = $surface
    $panel.Controls.Add($content)

    $heading = New-Label $content $title 8 7 241 20 $ink
    $heading.Font = $bold
    $metric = New-Label $content '--' 252 7 67 20 $ink
    $metric.Font = $bold
    $metric.TextAlign = 'TopRight'
    $track = New-Label $content ('·' * 20) 10 28 180 18 $muted
    $track.UseCompatibleTextRendering = $true
    $track.Tag = 0
    $track.Add_Paint({
        param($sender, $eventArgs)
        $eventArgs.Graphics.FillRectangle($fillBrush, 0, 0, [int]$sender.Tag, $sender.Height)
    })
    $detail = New-Label $content 'Loading usage...' 8 49 311 114 $muted
    return @{ Metric = $metric; Track = $track; Detail = $detail }
}
function Set-Card($card, $focus, $other, $errorText) {
    $card.Metric.Text = '--'
    $card.Track.Tag = 0
    $card.Track.Visible = $false
    if (-not $focus) {
        $card.Detail.Text = $errorText
        return
    }
    $now = [DateTimeOffset]::Now
    $card.Metric.Text = '{0:0}%' -f $focus.Percent
    $card.Track.Visible = $true
    $fraction = [Math]::Min(1.0, [Math]::Max(0.0, $focus.Percent / 100))
    $card.Track.Tag = [int]($card.Track.Width * $fraction)
    $card.Track.Invalidate()
    $lines = @()
    if ($other.Count) {
        $lines += ($other | ForEach-Object { '{0} {1:0}%' -f $_.Name, $_.Percent }) -join '  ·  '
        $lines += ($other | ForEach-Object { '{0} {1}' -f $_.Name, (Format-Countdown $_.Reset $now) })
    }
    if ($focus.Reset) {
        $lines += 'Resets: ' + $focus.Reset.ToString('MMM d, HH:mm')
        $lines += Format-Countdown $focus.Reset $now
        $days = ($focus.Reset - $now).TotalDays
        if ($days -ge 1) {
            $lines += 'Remaining {0:0.#}%/day' -f ([Math]::Max(0.0, 100 - $focus.Percent) / $days)
        }
        if ($focus.Minutes -gt 0 -and $days -gt 0) {
            $elapsed = [Math]::Max(0.0, 1 - ($days * 1440 / $focus.Minutes))
            $difference = $elapsed * 100 - $focus.Percent
            if ([Math]::Abs($difference) -ge 0.1) {
                $pace = if ($difference -gt 0) { 'Under' } else { 'Over' }
                $lines += '{0} pace by {1:0.#}%' -f $pace, [Math]::Abs($difference)
            }
        }
    } else { $lines += 'Reset time unavailable' }
    $card.Detail.Text = $lines -join [Environment]::NewLine
}

$codexCard = New-Card 'ChatGPT (Codex)' 0
$goCard = New-Card 'OpenCode Go' 190
$status = New-Label $form 'Loading...' 7 374 163 20 $muted
function New-FooterButton($text, $x, $width) {
    $button = [Windows.Forms.Button]::new()
    $button.Text = $text
    $button.SetBounds($x, 369, $width, 26)
    $button.FlatStyle = 'Flat'
    $button.FlatAppearance.BorderColor = $line
    $button.FlatAppearance.MouseOverBackColor = $line
    $button.BackColor = $surface
    $button.ForeColor = $ink
    $form.Controls.Add($button)
    return $button
}
$refresh = New-FooterButton 'Refresh' 170 88
$hide = New-FooterButton 'Hide' 264 62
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
            New-Window 'Wk' $g.weekly.percent $g.weekly.resetsAt 10080
            New-Window 'Mo' $g.monthly.percent $g.monthly.resetsAt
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

$ErrorActionPreference = 'Stop'
$launcher.Show()
[Windows.Forms.Application]::DoEvents()
if ($toggle.Width -ne 40 -or $toggle.Height -ne 40 -or $launcher.Region.IsVisible(0, 20) -ne ($toggle.Left -eq 0) -or -not $launcher.Region.IsVisible($toggle.Left + 20, 20)) { throw "Incorrect button hit area" }
if (-not $launcher.Visible -or -not $launcher.TopMost -or $form.Visible) { throw 'Launcher did not start on its own' }
$toggle.PerformClick()
if (-not $form.Visible -or -not $form.TopMost -or $form.Bottom -ge $launcher.Top) { throw 'Usage card did not open above launcher' }
$toggle.PerformClick()
if ($form.Visible -or -not $launcher.Visible) { throw 'Second click did not hide the card' }
$bitmap = [Drawing.Bitmap]::new($launcher.Width, $launcher.Height)
$launcher.DrawToBitmap($bitmap, [Drawing.Rectangle]::new(0, 0, $bitmap.Width, $bitmap.Height))
$cropped = $bitmap.Clone($toggle.Bounds, $bitmap.PixelFormat)
$cropped.Save((Join-Path $PSScriptRoot 'floating-button.png'))
$cropped.Dispose()
$bitmap.Dispose()
$tray.Dispose()
$launcher.Dispose()
$form.Dispose()