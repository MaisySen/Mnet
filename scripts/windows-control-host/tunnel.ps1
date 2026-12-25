# Runs a Cloudflare tunnel as a Windows service, from the public name to the
# Mnet control server on this computer. Run as administrator, after
# install.ps1 -Exe, `cloudflared tunnel create` and `cloudflared tunnel route dns`:
#
#   tunnel.ps1 -Id <tunnel id> -Credentials <id>.json -HostName mnet.example.com
#   tunnel.ps1 -Remove
#Requires -RunAsAdministrator
param([string]$Id, [string]$Credentials, [string]$HostName, [int]$Port = 18100, [switch]$Remove)
$ErrorActionPreference = 'Stop'
$service = 'MnetTunnel'
$folder = Join-Path $env:ProgramData 'MnetControl\tunnel'

if (Get-Service -Name $service -ErrorAction SilentlyContinue) {
    Stop-Service -Name $service -Force
    & sc.exe delete $service | Out-Null
    if ($LASTEXITCODE) { throw 'The earlier tunnel service could not be removed.' }
    Start-Sleep -Seconds 2
}
if ($Remove) { 'The tunnel service is removed. The tunnel itself is still in Cloudflare.'; return }

if ($Id -notmatch '^[0-9a-f-]{36}$') { throw '-Id has to be the id of the tunnel.' }
if ($HostName -notmatch '^[a-z0-9.-]+$') { throw '-HostName has to be the public name.' }
$exe = @("${env:ProgramFiles(x86)}\cloudflared\cloudflared.exe", "$env:ProgramFiles\cloudflared\cloudflared.exe") |
    Where-Object { Test-Path -LiteralPath $_ } | Select-Object -First 1
if (-not $exe) { throw 'cloudflared is not installed.' }
if (-not (Test-Path -LiteralPath (Split-Path $folder))) { throw 'Run install.ps1 -Exe first.' }
# The folder takes the access rights of MnetControl: administrators, the system, and Local Service to read.
New-Item -ItemType Directory -Force $folder | Out-Null
Copy-Item -Force -LiteralPath $Credentials (Join-Path $folder "$Id.json")
[IO.File]::WriteAllText((Join-Path $folder 'config.yml'), @"
tunnel: $Id
credentials-file: '$folder\$Id.json'
no-autoupdate: true
ingress:
  - hostname: $HostName
    service: http://127.0.0.1:$Port
  - service: http_status:404
"@)
$old = $ErrorActionPreference; $ErrorActionPreference = 'Continue'   # it writes its notes to stderr
& $exe --config "$folder\config.yml" tunnel ingress validate 2>&1 | Out-Null
$bad = $LASTEXITCODE; $ErrorActionPreference = $old
if ($bad) { throw 'cloudflared does not accept the tunnel settings.' }
New-Service -Name $service -DisplayName 'Mnet tunnel' -StartupType Automatic `
    -BinaryPathName "`"$exe`" --config `"$folder\config.yml`" tunnel run" | Out-Null
& sc.exe config $service obj= 'NT AUTHORITY\LocalService' password= '""' | Out-Null
if ($LASTEXITCODE) { throw 'The account of the tunnel service could not be set.' }
& sc.exe failure $service reset= 86400 actions= restart/5000/restart/30000/restart/60000 | Out-Null
Start-Service -Name $service
"The tunnel service is $((Get-Service -Name $service).Status)."
