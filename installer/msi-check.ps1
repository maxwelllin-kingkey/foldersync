# Builds FolderSync.msi from dist/FolderSync.exe and installs it over the
# version the website offers: exactly one FolderSync must be left, the new one,
# and removing it must leave none. For a build machine only: it installs and
# removes FolderSync on this computer.
$ErrorActionPreference = "Stop"
if (-not $env:CI) { throw "only on a build machine: it replaces and removes the FolderSync installed here" }
$root = Split-Path -Parent $PSScriptRoot
$version = (Get-Content -Raw (Join-Path $root "VERSION")).Trim()
$work = Join-Path $env:RUNNER_TEMP "msi"
New-Item -ItemType Directory -Force $work | Out-Null
dotnet tool install --global wix --version 5.0.2 | Out-Null
$wix = Join-Path $env:USERPROFILE ".dotnet\tools\wix.exe"
$new = Join-Path $work "new.msi"
& $wix build -arch x64 -d "Version=$version" -d "ExePath=$root\dist\FolderSync.exe" -d "IconPath=$root\.release\FolderSync.ico" -o $new (Join-Path $PSScriptRoot "FolderSync.wxs")
if ($LASTEXITCODE -ne 0) { throw "the installer was not built" }
$old = Join-Path $work "old.msi"
Invoke-WebRequest "https://streaming-cdn.ewin888.com/downloads/FolderSync.msi" -OutFile $old

function Invoke-Installer([string]$what, [string[]]$arguments) {
  $log = Join-Path $work "$what.log"
  $run = Start-Process msiexec -ArgumentList ($arguments + @("/qn", "/norestart", "/l*v", "`"$log`"")) -Wait -PassThru
  if ($run.ExitCode -ne 0) { Get-Content $log -Tail 60; throw "${what}: msiexec ended with $($run.ExitCode)" }
}
function Get-Installed {
  @(Get-ItemProperty "HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\*", "HKLM:\Software\Microsoft\Windows\CurrentVersion\Uninstall\*" -ErrorAction SilentlyContinue |
    Where-Object { $_.PSObject.Properties["DisplayName"] -and $_.DisplayName -eq "FolderSync" } | ForEach-Object { $_.DisplayVersion })
}
Invoke-Installer "old" @("/i", "`"$old`"")
Write-Host "installed from the website: $(Get-Installed)"
if (@(Get-Installed).Count -ne 1) { throw "the website's installer left $(@(Get-Installed).Count) entries" }
Invoke-Installer "new" @("/i", "`"$new`"")
$after = @(Get-Installed)
Write-Host "after the new installer: $after"
if ($after.Count -ne 1 -or $after[0] -ne $version) { throw "expected only $version" }
$program = Join-Path $env:LOCALAPPDATA "Programs\FolderSync\FolderSync.exe"
if ((Get-FileHash $program).Hash -ne (Get-FileHash "$root\dist\FolderSync.exe").Hash) { throw "the program was not replaced" }
Invoke-Installer "remove" @("/x", "`"$new`"")
if (@(Get-Installed).Count -ne 0 -or (Test-Path $program)) { throw "something was left after removing" }
Write-Host "the installer upgrades and removes cleanly"
