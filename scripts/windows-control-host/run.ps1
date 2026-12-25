# Runs the Mnet control server on a Windows computer, behind a tunnel that
# ends on this computer. install.ps1 starts it with Windows; -Check only says
# whether the settings are complete, and starts nothing.
param(
    [string]$Folder = $PSScriptRoot,
    [switch]$Check
)
$ErrorActionPreference = 'Stop'

$settings = Join-Path $Folder 'settings.env'
$known = 'MNET_BASE_URL', 'MNET_LISTEN', 'MNET_DEFAULT_NETWORK', 'MNET_MULTIES_URL', 'MNET_MULTIES_SECRET', 'MNET_STATE_SCOPE',
    'MNET_STATE_KEY', 'MNET_STATE_KEY_PREVIOUS', 'MNET_ADMIN_PASSWORD', 'MNET_RELAY_MONTHLY_GB'
$needed = 'MNET_BASE_URL', 'MNET_LISTEN', 'MNET_MULTIES_URL', 'MNET_MULTIES_SECRET', 'MNET_STATE_SCOPE', 'MNET_STATE_KEY', 'MNET_ADMIN_PASSWORD'

if (-not (Test-Path -LiteralPath $settings)) { throw "There is no settings file at $settings." }
$values = @{}
foreach ($line in [IO.File]::ReadAllLines($settings)) {
    $line = $line.Trim()
    if ($line -eq '' -or $line.StartsWith('#')) { continue }
    $at = $line.IndexOf('=')
    if ($at -lt 1) { throw 'A line in settings.env is not NAME=value.' }   # never the line itself: it may be a secret
    $name = $line.Substring(0, $at).Trim()
    if ($known -notcontains $name) { throw "settings.env has a name this server does not use: $name" }
    $values[$name] = $line.Substring($at + 1).Trim()
}
$missing = @($needed | Where-Object { -not $values[$_] })
if ($missing.Count) { throw "Still to fill in, in settings.env: $($missing -join ', ')" }
if ($values.MNET_BASE_URL -notmatch '^https://[^/]+$') { throw 'MNET_BASE_URL has to be an https address with nothing after the host.' }
# Only this computer may reach the server directly. The tunnel ends here.
if ($values.MNET_LISTEN -notmatch '^127\.0\.0\.1:\d+$') { throw 'MNET_LISTEN has to be 127.0.0.1 and a port.' }
if ($values.MNET_STATE_KEY -notmatch '^[A-Za-z0-9_-]{43}$') { throw 'MNET_STATE_KEY has to be the 43 characters of the key in use.' }
$exe = Join-Path $Folder 'mnet-control.exe'
if (-not (Test-Path -LiteralPath $exe)) { throw "There is no mnet-control.exe in $Folder." }
if ($Check) { 'The settings are complete.'; return }

$data = Join-Path $Folder 'data'
New-Item -ItemType Directory -Force $data | Out-Null
foreach ($name in $known) { [Environment]::SetEnvironmentVariable($name, $null) }
[Environment]::SetEnvironmentVariable('MNET_STATE_INIT_FORCE', $null)
foreach ($name in $values.Keys) { [Environment]::SetEnvironmentVariable($name, $values[$name]) }
# The devices are kept in Multies, sealed, exactly as on the old host.
$env:MNET_STATE_STORE = 'multies'
$env:MNET_TRUSTED_PROXIES = '127.0.0.1/32'
# The app updates offered to phones: updates.json and the Android app it names.
$env:MNET_APP_DIR = Join-Path $Folder 'app'
$log = Join-Path $data 'server.log'

while ($true) {
    if ((Test-Path -LiteralPath $log) -and (Get-Item -LiteralPath $log).Length -gt 10MB) {
        Move-Item -Force -LiteralPath $log "$log.1"
    }
    # cmd appends what the server writes as it is; Windows PowerShell would turn its lines into error records.
    & "$env:SystemRoot\System32\cmd.exe" /d /c "`"`"$exe`" -listen $($values.MNET_LISTEN) -base-url $($values.MNET_BASE_URL) -data `"$(Join-Path $data 'mnet-control.json')`" >> `"$log`" 2>&1`""
    Start-Sleep -Seconds 10
}
