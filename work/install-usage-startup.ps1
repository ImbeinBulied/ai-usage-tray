$ErrorActionPreference = 'Stop'
$taskName = 'AI Usage Tray'
$launcher = (Resolve-Path 'outputs\Start-UsageTray.vbs').Path
$script = (Resolve-Path 'outputs\UsageTray.ps1').Path
$sid = [Security.Principal.WindowsIdentity]::GetCurrent().User.Value
$command = Join-Path $env:WINDIR 'System32\wscript.exe'
$argsXml = [Security.SecurityElement]::Escape('"' + $launcher + '" /refresh')
$dirXml = [Security.SecurityElement]::Escape((Split-Path -Parent $launcher))
$wakeQuery = @"
<QueryList><Query Id="0" Path="System"><Select Path="System">*[System[(Provider[@Name='Microsoft-Windows-Power-Troubleshooter'] and EventID=1) or (Provider[@Name='Microsoft-Windows-Kernel-Power'] and (EventID=107 or EventID=507))]]</Select></Query></QueryList>
"@
$subscription = [Security.SecurityElement]::Escape($wakeQuery)
$xml = @"
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo><Description>Starts the AI Usage Tray at sign-in and refreshes it on resume.</Description></RegistrationInfo>
  <Triggers>
    <LogonTrigger><Enabled>true</Enabled><UserId>$sid</UserId></LogonTrigger>
    <EventTrigger><Enabled>true</Enabled><Subscription>$subscription</Subscription></EventTrigger>
  </Triggers>
  <Principals><Principal id="User"><UserId>$sid</UserId><LogonType>InteractiveToken</LogonType><RunLevel>LeastPrivilege</RunLevel></Principal></Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <StartWhenAvailable>true</StartWhenAvailable>
    <ExecutionTimeLimit>PT1M</ExecutionTimeLimit>
  </Settings>
  <Actions Context="User"><Exec><Command>$command</Command><Arguments>$argsXml</Arguments><WorkingDirectory>$dirXml</WorkingDirectory></Exec></Actions>
</Task>
"@
$pattern = '(?i)\s-File\s+"?' + [regex]::Escape($script) + '"?(?:\s|$)'
function Find-UsageTray {
    Get-CimInstance Win32_Process -Filter "Name = 'powershell.exe'" | Where-Object { $_.CommandLine -match $pattern }
}
$task = Register-ScheduledTask -TaskName $taskName -Xml $xml -Force
$task.Triggers | ForEach-Object { $_.CimClass.CimClassName }
foreach ($instance in @(Find-UsageTray)) { Stop-Process -Id $instance.ProcessId }
Start-ScheduledTask -TaskName $taskName
$deadline = [DateTime]::UtcNow.AddSeconds(10)
do {
    Start-Sleep -Milliseconds 300
    $instances = @(Find-UsageTray)
} until ($instances.Count -or [DateTime]::UtcNow -ge $deadline)
if ($instances.Count -ne 1) { throw "Expected one running usage app; found $($instances.Count)." }
$instances | Select-Object ProcessId,SessionId
(Get-ScheduledTaskInfo -TaskName $taskName).LastTaskResult
