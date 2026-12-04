Set shell = CreateObject("WScript.Shell")
Set files = CreateObject("Scripting.FileSystemObject")
scriptPath = files.BuildPath(files.GetParentFolderName(WScript.ScriptFullName), "UsageTray.ps1")
arguments = ""
If WScript.Arguments.Named.Exists("refresh") Then arguments = " -RefreshExisting"
shell.Run "powershell.exe -NoProfile -ExecutionPolicy Bypass -WindowStyle Hidden -File """ & scriptPath & """" & arguments, 0, False
