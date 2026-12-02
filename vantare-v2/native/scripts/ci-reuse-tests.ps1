# Execution only: never invoke Cargo's compiler or acquire a build slot here.
param(
    [Parameter(Mandatory)][ValidateSet('test', 'telemetria', 'lifecycle')][string]$Suite,
    # Partición de nextest (`hash:1/2`, `count:2/3`, `slice:1/3`). Vacía = todo.
    # Las particiones son disjuntas y exhaustivas: 1/2 + 2/2 = la suite completa.
    [string]$Partition = ''
)
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
if ($Partition -and $Partition -notmatch '^(hash|count|slice):[0-9]+/[0-9]+$') {
    throw 'Partición de nextest inválida.'
}
if ($Suite -eq 'lifecycle' -and $Partition) { throw 'lifecycle no acepta particiones.' }
$target = [IO.Path]::GetFullPath((Join-Path $env:RUNNER_TEMP 'vantare-targets/ci'))
$download = (Join-Path $env:RUNNER_TEMP 'vantare-test-archive')
$native = [IO.Path]::GetFullPath((Split-Path $PSScriptRoot))
$scope = Get-Content -LiteralPath (Join-Path $download 'ci-scope.json') -Raw | ConvertFrom-Json
$revision = & git -C $native rev-parse HEAD
if ($LASTEXITCODE -or $scope.revision -cne $revision -or
    $scope.workspace -ine $native -or $scope.target -ine $target) {
    throw 'El archivo de tests no corresponde al SHA, workspace o target actual.'
}
if (($Suite -eq 'telemetria' -and -not $scope.telemetry) -or
    ($Suite -eq 'lifecycle' -and -not $scope.lifecycle)) {
    Write-Host "$Suite no corresponde al diff; integración conserva la cobertura completa."
    return
}
# Keep the original absolute target: several existing process tests embed Cargo paths.
$extract = (Join-Path $env:RUNNER_TEMP 'vantare-test-extract')
[IO.Directory]::CreateDirectory($extract) | Out-Null
& cargo-nextest nextest list --archive-file (Join-Path $download 'nextest-tests.tar.zst') --extract-to $extract --list-type binaries-only --profile ci
if ($LASTEXITCODE) { throw 'No se pudo extraer el archivo de tests.' }
if (Test-Path -LiteralPath $target) { throw 'El job de ejecución debe empezar sin target de compilación.' }
. (Join-Path $PSScriptRoot 'target-slot.ps1')
if (-not (Test-VantareTargetPath $target) -or -not (Test-VantareTargetPath $extract)) { throw 'Extracción fuera de RUNNER_TEMP.' }
[IO.Directory]::CreateDirectory((Split-Path $target)) | Out-Null
Move-Item -LiteralPath (Join-Path $extract 'target') -Destination $target
$env:VANTARE_NATIVE_DATA_ROOT = Join-Path $target 'qa-data'
$env:LOCALAPPDATA = $env:VANTARE_NATIVE_DATA_ROOT
$env:APPDATA = $env:VANTARE_NATIVE_DATA_ROOT
[IO.Directory]::CreateDirectory($env:VANTARE_NATIVE_DATA_ROOT) | Out-Null
$env:TMP = Join-Path $target 'tmp'
$env:TEMP = $env:TMP
[IO.Directory]::CreateDirectory($env:TMP) | Out-Null
$env:PATH = "$(Join-Path $target 'debug');$env:PATH"
Push-Location $native
try {
    if ($Suite -eq 'lifecycle') {
        if ($scope.overlays) {
            $overlayArchive = Join-Path $env:RUNNER_TEMP 'vantare-overlay-archive'
            $overlayRevision = (Get-Content (Join-Path $overlayArchive 'source-sha.txt') -Raw).Trim()
            if ($overlayRevision -cne $scope.revision) { throw 'Los overlays archivados pertenecen a otro SHA.' }
            foreach ($variant in @('normal', 'qa')) {
                $source = Join-Path $overlayArchive $variant
                if (-not (Test-Path (Join-Path $source 'vantare-overlays.exe'))) { throw "Faltan overlays $variant." }
                $destination = Join-Path $target "debug/lifecycle/$variant"
                [IO.Directory]::CreateDirectory($destination) | Out-Null
                Copy-Item -LiteralPath (Join-Path $source 'vantare-overlays.exe') -Destination $destination -Force
            }
        }
        $lifecycle = @(Get-Content (Join-Path $target 'debug/ci-lifecycle/manifest.json') -Raw | ConvertFrom-Json)
        if (-not $lifecycle.Count) { throw 'El scope exige lifecycle pero no hay arneses archivados.' }
        foreach ($artifact in $lifecycle | Sort-Object package) {
            $working = [IO.Path]::GetFullPath((Join-Path $native $artifact.directory))
            if (-not $working.StartsWith($native + [IO.Path]::DirectorySeparatorChar, [StringComparison]::OrdinalIgnoreCase) -or
                [IO.Path]::GetFileName($artifact.image) -cne $artifact.image) { throw 'Ruta del arnés fuera del archivo esperado.' }
            $env:CARGO_MANIFEST_DIR = $working
            $env:CARGO_PKG_NAME = $artifact.package
            Push-Location $working
            try {
                & (Join-Path $target "debug/ci-lifecycle/$($artifact.image)")
                if ($LASTEXITCODE) { throw "Lifecycle de $($artifact.package) falló: $LASTEXITCODE" }
            } finally { Pop-Location }
        }
    } else {
        if ($Suite -eq 'test') {
            # Architecture tests embed env!(CARGO): install the exact prebuilt
            # toolchain at that path before invoking it, without compiling.
            & rustup toolchain install 1.99.1 --profile minimal --no-self-update
            if ($LASTEXITCODE) { throw 'No se pudo instalar el toolchain precompilado 1.99.1.' }
            & rustup run 1.99.1 cargo --version
            if ($LASTEXITCODE) { throw 'No se pudo preparar Cargo 1.99.1 para los tests de arquitectura.' }
            # A restored source cache can predate Cargo.lock. The archive contains
            # binaries, not registry metadata; offline architecture tests still
            # resolve every workspace member (including unbuilt crates).
            & rustup run 1.99.1 cargo fetch --locked --target x86_64-pc-windows-msvc
            if ($LASTEXITCODE) { throw 'No se pudieron preparar las fuentes del workspace para los tests offline.' }
            & rustup run 1.99.1 cargo tree --offline --locked --workspace --depth 0 --prefix none
            if ($LASTEXITCODE) { throw 'El workspace no se puede resolver sin red tras preparar las fuentes.' }
        }
        # Tests build their QA roots from RUNNER_TEMP (not TEMP/TMP): only this process sees the
        # NTFS folder published by ci-ntfs-temp.ps1 when the real RUNNER_TEMP is not NTFS (#2977).
        if ($env:VANTARE_CI_NTFS_TEMP) {
            # Some tests (runtime prune_tests) create their directories with std::env::temp_dir().
            $env:RUNNER_TEMP = $env:VANTARE_CI_NTFS_TEMP
            $env:TMP = Join-Path $env:VANTARE_CI_NTFS_TEMP 'tmp'
            $env:TEMP = $env:TMP
            [IO.Directory]::CreateDirectory($env:TMP) | Out-Null
        }
        $env:CARGO_TARGET_DIR = $target
        $profile = if ($Suite -eq 'telemetria') { 'telemetria' } else { 'default' }
        $partitionArgs = if ($Partition) { @('--partition', $Partition) } else { @() }
        & cargo-nextest nextest run --binaries-metadata (Join-Path $target 'nextest/binaries-metadata.json') --cargo-metadata (Join-Path $target 'nextest/cargo-metadata.json') --profile $profile @partitionArgs
    }
    if ($LASTEXITCODE) { throw "Suite $Suite falló (código $LASTEXITCODE)." }
} finally { Pop-Location }
