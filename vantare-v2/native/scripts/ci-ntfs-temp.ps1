# CI only (#2977). The product requires NTFS for its atomic commit; some hosted Windows
# runners expose a RUNNER_TEMP volume that is not NTFS. Log the evidence first, then
# publish VANTARE_CI_NTFS_TEMP (a fresh folder on a known NTFS volume) only when needed.
# Never weakens the product check: with no usable NTFS volume the job fails clearly.
param([string]$Label = 'job')
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
function Get-VolumeFormat([string]$Path) {
    $root = [IO.Path]::GetPathRoot([IO.Path]::GetFullPath($Path))
    [pscustomobject]@{ Root = $root; Format = [IO.DriveInfo]::new($root).DriveFormat }
}
Write-Host "::group::Diagnóstico NTFS ($Label)"
Write-Host "ImageOS=$env:ImageOS ImageVersion=$env:ImageVersion RUNNER_OS=$env:RUNNER_OS RUNNER_ARCH=$env:RUNNER_ARCH"
$seen = @{}
foreach ($name in 'RUNNER_TEMP', 'TEMP', 'TMP', 'GITHUB_WORKSPACE') {
    $value = [Environment]::GetEnvironmentVariable($name)
    if (-not $value) { Write-Host "$name=(vacío)"; continue }
    $info = Get-VolumeFormat $value
    Write-Host "$name=$value -> unidad $($info.Root) sistema de archivos $($info.Format)"
    if (-not $seen.ContainsKey($info.Root)) {
        $seen[$info.Root] = $true
        fsutil fsinfo volumeinfo $info.Root.TrimEnd('\')
    }
}
Write-Host 'Volúmenes fijos:'
foreach ($drive in [IO.DriveInfo]::GetDrives() | Where-Object DriveType -EQ 'Fixed') {
    Write-Host ("  {0} {1} libre {2:N1} GB" -f $drive.Name, $drive.DriveFormat, ($drive.AvailableFreeSpace / 1GB))
}
Write-Host '::endgroup::'
if ((Get-VolumeFormat $env:RUNNER_TEMP).Format -ceq 'NTFS') {
    Write-Host 'RUNNER_TEMP ya es NTFS: no se mueve nada.'
    return
}
$run = if ($env:GITHUB_RUN_ID) { "$env:GITHUB_RUN_ID-$env:GITHUB_RUN_ATTEMPT" } else { [string]$PID }
# Prefer a subfolder of the user's NTFS temp: same ACLs, owner and AV exclusions the tests had
# before. Otherwise another known NTFS fixed volume with room.
if ($env:TEMP -and (Get-VolumeFormat $env:TEMP).Format -ceq 'NTFS') {
    $volume = (Get-VolumeFormat $env:TEMP).Root
    $folder = Join-Path $env:TEMP "vantare-ci\$run-$Label"
} else {
    $candidates = @([IO.DriveInfo]::GetDrives() | Where-Object {
        $_.DriveType -eq 'Fixed' -and $_.IsReady -and $_.DriveFormat -ceq 'NTFS' -and $_.AvailableFreeSpace -ge 5GB
    } | Sort-Object { $_.Name -ne 'C:\' })
    if (-not $candidates) {
        throw "El ejecutor no ofrece NTFS: RUNNER_TEMP está en $((Get-VolumeFormat $env:RUNNER_TEMP).Format), TEMP en $((Get-VolumeFormat $env:TEMP).Format) y no hay otro volumen fijo NTFS con 5 GB libres. El producto exige NTFS; no se omite el test."
    }
    $volume = $candidates[0].Name
    $folder = Join-Path $volume "vantare-ci-tmp\$run-$Label"
}
[IO.Directory]::CreateDirectory($folder) | Out-Null
# installation_write.rs expects the NTFS behaviour of the volumes it was written against:
# no 8.3 aliases (a file literally named SERIES~1.DUC must be its own directory entry, not an
# alias of series-1-1.duckdb). The runner's C: creates aliases: probe, and disable them there.
function Test-ShortNames([string]$Directory) {
    $probe = Join-Path $Directory 'series-9-9.duckdb'
    [IO.File]::WriteAllBytes($probe, [byte[]]@())
    try { return (New-Object -ComObject Scripting.FileSystemObject).GetFile($probe).ShortName -cne 'series-9-9.duckdb' }
    finally { Remove-Item -LiteralPath $probe -Force }
}
Write-Host ("Alias 8.3 en {0}: {1}" -f $folder, (Test-ShortNames $folder))
if (Test-ShortNames $folder) {
    fsutil 8dot3name set $volume.TrimEnd('\') 1
    Write-Host ("Alias 8.3 tras desactivarlos: {0}" -f (Test-ShortNames $folder))
}
Write-Host "RUNNER_TEMP no es NTFS: temporales de los tests en $folder (NTFS)."
if ($env:GITHUB_ENV) { "VANTARE_CI_NTFS_TEMP=$folder" >> $env:GITHUB_ENV }
$env:VANTARE_CI_NTFS_TEMP = $folder
