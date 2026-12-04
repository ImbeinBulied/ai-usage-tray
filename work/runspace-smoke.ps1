$state = [Management.Automation.Runspaces.InitialSessionState]::CreateDefault2()
$state.Commands.Add([Management.Automation.Runspaces.SessionStateFunctionEntry]::new('Get-Demo', 'return 123'))
$pool = [RunspaceFactory]::CreateRunspacePool(1,3,$state,$Host)
$pool.ThreadOptions = 'ReuseThread'
$pool.Open()
$worker = [PowerShell]::Create()
$worker.RunspacePool = $pool
$null = $worker.AddCommand('Get-Demo')
$handle = $worker.BeginInvoke()
if (-not $handle.AsyncWaitHandle.WaitOne(5000)) { throw 'Runspace invocation never completed' }
$worker.EndInvoke($handle)
$worker.Dispose()
$pool.Dispose()
