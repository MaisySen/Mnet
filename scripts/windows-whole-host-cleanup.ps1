# Takes away what TestWholeHost of cmd/mnet installs, for a run that was
# stopped before it could do so itself. GitHub's own runners only.
if ($env:MNET_REAL_DESKTOP -cne '1' -or $env:GITHUB_ACTIONS -cne 'true' -or $env:RUNNER_ENVIRONMENT -cne 'github-hosted') {
    Write-Host 'This is only for GitHub''s own runners.'
    exit 1
}
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
$service = 'mnetd'
$dir = 'C:\Mnet'
$state = 'C:\MnetState'
$mark = 'C:\Mnet\made-by-TestWholeHost'
$adapter = 'mnet0'
$rule = 'Mnet screen sharing'

function Wait-Until([scriptblock]$Done) {
    $until = [DateTime]::UtcNow.AddSeconds(20)
    while (-not (& $Done)) {
        if ([DateTime]::UtcNow -gt $until) { return $false }
        Start-Sleep -Milliseconds 250
    }
    return $true
}

# The test makes the mark only after it found nothing of Mnet here.
if (-not (Test-Path -LiteralPath $mark)) {
    Write-Host 'Nothing to clean up.'
    exit 0
}
$left = @()
if (Get-Service -Name $service -ErrorAction SilentlyContinue) {
    # Deleted first, or Windows starts it again when its process is ended.
    sc.exe delete $service
    if ($LASTEXITCODE -ne 0) { $left += "sc.exe delete gave $LASTEXITCODE" }
    try { Stop-Service -Name $service -Force -NoWait } catch { Write-Host "Stop: $_" }
    $null = Wait-Until { -not (Get-Process -Name $service -ErrorAction SilentlyContinue) }
}
Get-Process | Where-Object { $_.Path -like "$dir\*" } | Stop-Process -Force
if (-not (Wait-Until { -not (Get-Service -Name $service -ErrorAction SilentlyContinue) })) { $left += "the service $service" }
if (Get-NetFirewallRule -DisplayName $rule -ErrorAction SilentlyContinue) { Remove-NetFirewallRule -DisplayName $rule }
if (-not (Wait-Until { -not (Get-NetAdapter -Name $adapter -IncludeHidden -ErrorAction SilentlyContinue) })) { $left += "the adapter $adapter" }
# The folder with the mark goes last.
foreach ($folder in $state, $dir) {
    if (-not (Wait-Until { Remove-Item -LiteralPath $folder -Recurse -Force -ErrorAction SilentlyContinue; -not (Test-Path -LiteralPath $folder) })) { $left += $folder }
}
if ($left) {
    Write-Host "Left behind: $($left -join ', ')"
    exit 1
}
Write-Host 'The service, the adapter, the firewall rule and the folders are gone.'
