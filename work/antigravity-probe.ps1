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