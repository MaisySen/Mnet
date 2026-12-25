# Installs the Mnet control server so that it starts with Windows, without
# anyone signed in. Run in PowerShell as administrator:
#
#   install.ps1 -Exe path\to\mnet-control.exe     put the files in place
#   install.ps1 -Import path\to\old-host.env       take the old host's settings from its .env export
#   install.ps1 -App path\to\folder                offer the updates.json and Android app in that folder to phones
#   install.ps1 -Start                            after settings.env is filled in
#   install.ps1 -Remove                           stop it and remove the start with Windows
#
# It runs as Windows' "Local Service", which may do little on this computer.
# Only administrators, the system and that account can read the settings.
#Requires -RunAsAdministrator
param([string]$Exe, [string[]]$Import, [string]$App, [switch]$Start, [switch]$Remove)
$ErrorActionPreference = 'Stop'
$folder = Join-Path $env:ProgramData 'MnetControl'
$task = 'Mnet control server'

function Stop-Server {
    Stop-ScheduledTask -TaskName $task -ErrorAction SilentlyContinue
    # Ending the task ends PowerShell, not always the server it started.
    Get-Process -Name 'mnet-control' -ErrorAction SilentlyContinue |
        Where-Object { $_.Path -eq (Join-Path $folder 'mnet-control.exe') } | Stop-Process -Force
}

if ($Remove) {
    Stop-Server
    Unregister-ScheduledTask -TaskName $task -Confirm:$false -ErrorAction SilentlyContinue
    "Removed. The settings and logs are still in $folder."
    return
}

if ($Exe) {
    $exe = (Resolve-Path -LiteralPath $Exe).Path
    Stop-Server
    if (Test-Path -LiteralPath $folder) {
        $owner = (Get-Acl -LiteralPath $folder).GetOwner([Security.Principal.SecurityIdentifier]).Value
        if ($owner -notin 'S-1-5-32-544', 'S-1-5-18') { throw "$folder was made by someone else. Look at what is in it, then remove it and run this again." }
    } else {
        New-Item -ItemType Directory $folder | Out-Null
    }
    # Before anything is put in: administrators and the system everything, Local Service reads.
    & icacls.exe $folder /inheritance:r /grant:r '*S-1-5-32-544:(OI)(CI)F' '*S-1-5-18:(OI)(CI)F' '*S-1-5-19:(OI)(CI)RX' | Out-Null
    if ($LASTEXITCODE) { throw "The access rights of $folder could not be set." }
    & icacls.exe $folder /setowner '*S-1-5-32-544' | Out-Null
    if ($LASTEXITCODE) { throw "The owner of $folder could not be set." }
    New-Item -ItemType Directory -Force (Join-Path $folder 'data') | Out-Null
    & icacls.exe (Join-Path $folder 'data') /grant '*S-1-5-19:(OI)(CI)M' | Out-Null
    if ($LASTEXITCODE) { throw 'The access rights of the data folder could not be set.' }
    Copy-Item -Force -LiteralPath $exe (Join-Path $folder 'mnet-control.exe')
    Copy-Item -Force -LiteralPath (Join-Path $PSScriptRoot 'run.ps1') (Join-Path $folder 'run.ps1')
    $settings = Join-Path $folder 'settings.env'
    if (-not (Test-Path -LiteralPath $settings)) { Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'settings.env.example') $settings }
    "Files are in $folder. Fill in settings.env there, then run install.ps1 -Start."
}

if ($Import) {
    # Only what has to stay the same is taken. Values are never shown.
    $same = 'MNET_MULTIES_URL', 'MNET_MULTIES_SECRET', 'MNET_STATE_SCOPE', 'MNET_STATE_KEY', 'MNET_ADMIN_PASSWORD'
    $settings = Join-Path $folder 'settings.env'
    $lines = [Collections.Generic.List[string]][IO.File]::ReadAllLines($settings)
    $taken = @()
    foreach ($line in ($Import | ForEach-Object { [IO.File]::ReadAllLines((Resolve-Path -LiteralPath $_).Path) })) {
        if ($line -notmatch '^\s*(?:export\s+)?([A-Z0-9_]+)\s*=\s*(.*?)\s*$') { continue }
        $name = $Matches[1]; $value = $Matches[2]
        if ($same -notcontains $name) { continue }
        if ($value -match '^"(.*)"$' -or $value -match "^'(.*)'$") { $value = $Matches[1] }
        if ($value -eq '') { continue }
        $at = $lines.FindIndex([Predicate[string]] { param($l) $l.StartsWith("$name=") })
        if ($at -ge 0) { $lines[$at] = "$name=$value" } else { $lines.Add("$name=$value") }
        $taken += $name
    }
    [IO.File]::WriteAllLines($settings, $lines)
    "Taken from the old host: $($taken -join ', ')"
}

if ($App) {
    $new = Get-Content -Raw -LiteralPath (Join-Path $App 'updates.json') | ConvertFrom-Json
    $to = Join-Path $folder 'app'
    New-Item -ItemType Directory -Force $to | Out-Null
    # The app first, then the file that offers it. Replaced as a whole, so a phone never reads half of it.
    if ($new.android) { Copy-Item -Force -LiteralPath (Join-Path $App $new.android.file) $to }
    Copy-Item -Force -LiteralPath (Join-Path $App 'updates.json') (Join-Path $to 'updates.new')
    Move-Item -Force -LiteralPath (Join-Path $to 'updates.new') (Join-Path $to 'updates.json')
    Get-ChildItem -LiteralPath $to -Filter 'mnet-*.apk' | Where-Object { -not $new.android -or $_.Name -ne $new.android.file } | Remove-Item -Force
    "Offered now: Android $($new.android.version), iPhone $($new.ios.version)"
}

if ($Start) {
    & (Join-Path $folder 'run.ps1') -Folder $folder -Check
    Stop-Server
    $action = New-ScheduledTaskAction -Execute "$env:SystemRoot\System32\WindowsPowerShell\v1.0\powershell.exe" `
        -Argument "-NoProfile -NonInteractive -ExecutionPolicy Bypass -File `"$folder\run.ps1`" -Folder `"$folder`""
    $options = New-ScheduledTaskSettingsSet -ExecutionTimeLimit ([TimeSpan]::Zero) -RestartCount 999 -RestartInterval (New-TimeSpan -Minutes 1) `
        -MultipleInstances IgnoreNew -StartWhenAvailable -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -Priority 5
    Register-ScheduledTask -Force -TaskName $task -Action $action -Trigger (New-ScheduledTaskTrigger -AtStartup) -Settings $options `
        -Principal (New-ScheduledTaskPrincipal -UserId 'NT AUTHORITY\LOCAL SERVICE' -LogonType ServiceAccount -RunLevel Limited) | Out-Null
    Start-ScheduledTask -TaskName $task
    'Started. It starts with Windows from now on.'
}
