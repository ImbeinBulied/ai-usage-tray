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
        } catch { Write-Host ("Quota request: {0} {1}" -f $_.Exception.GetType().Name, [int]$_.Exception.Response.StatusCode); continue }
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
try { Get-AntigravityUsage | Select-Object Name } catch { if ($_.Exception.Message -eq 'Antigravity did not return quota data.') { $_.Exception.Message } else { $_.Exception.GetType().Name; [int]$_.Exception.Response.StatusCode }; exit 1 }