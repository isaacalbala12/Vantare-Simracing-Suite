$ErrorActionPreference = 'Stop'
if (-not $env:VANTARE_SLOT_TARGET) { throw 'Invocar por compilar.ps1.' }
$target = $env:VANTARE_SLOT_TARGET
# #2977: unit tests and the matrix build their QA roots from the RUNNER_TEMP variable. When that
# volume is not NTFS, only those test processes see the NTFS folder as RUNNER_TEMP; targets,
# caches and artifacts keep the real one.
function Invoke-TestsOnNtfs([scriptblock]$Tests) {
    $real = $env:RUNNER_TEMP
    if ($env:VANTARE_CI_NTFS_TEMP) { $env:RUNNER_TEMP = $env:VANTARE_CI_NTFS_TEMP }
    try { & $Tests } finally { $env:RUNNER_TEMP = $real }
}
Remove-Item Env:CARGO_TARGET_DIR -ErrorAction SilentlyContinue
& cargo build --manifest-path native/Cargo.toml -p vantare-services --example matrix-verifier --locked --offline -j 4 --target-dir $target
if ($LASTEXITCODE) { throw 'matrix TEST verifier build failed' }
& cargo build --manifest-path native/Cargo.toml -p vantare-services --bin vantare-services --locked --offline -j 4 --target-dir $target
if ($LASTEXITCODE) { throw 'real services signer build failed' }
& cargo build --manifest-path native/Cargo.toml -p vantare-installer --example verify-package --no-default-features --features write-engine --locked --offline -j 4 --target-dir $target
if ($LASTEXITCODE) { throw 'real package verifier build failed' }
Invoke-TestsOnNtfs { & cargo test --manifest-path native/Cargo.toml -p vantare-services --features hub-update-qa --lib --locked --offline -j 4 --target-dir $target update_manifest }
if ($LASTEXITCODE) { throw 'regresión de la autoridad TEST en update_manifest' }
# #2771: activar solo la feature de services (p. ej. por unificación) no puede compilar
# un vantare.exe con la clave TEST.
$previousPreference = $ErrorActionPreference
$ErrorActionPreference = 'Continue'
$unified = @(& cargo check --manifest-path native/Cargo.toml -p vantare-runtime --bin vantare --features vantare-services/hub-update-qa --locked --offline -j 4 --target-dir $target 2>&1 | ForEach-Object { "$_" })
$unifiedExit = $LASTEXITCODE
$ErrorActionPreference = $previousPreference
if (-not $unifiedExit -or -not @($unified -match 'vantare-services/hub-update-qa no puede entrar en vantare').Count) {
  $unified | Select-Object -Last 20 | Write-Host
  throw 'la clave TEST de services compiló en vantare.exe'
}
'Solo vantare-services/hub-update-qa: vantare.exe no compila (assert de vantare) PASS'
foreach ($shell in @('powershell.exe', 'pwsh')) {
  $policy = if ($shell -eq 'powershell.exe') { @('-ExecutionPolicy', 'Bypass') } else { @() }
  & $shell -NoProfile @policy -File native/packaging/build-tooling-tests.ps1 -QaRoot "$env:RUNNER_TEMP/installation-tooling" -Verifier "$target/debug/examples/matrix-verifier.exe" -ServicesExecutable "$target/debug/vantare-services.exe" -PackageVerifier "$target/debug/examples/verify-package.exe"
  if ($LASTEXITCODE) { throw "release tooling regression: $shell" }
}
& cargo build --manifest-path native/Cargo.toml -p vantare-installer --no-default-features --example probe-read-matrix --locked --offline -j 4 --target-dir $target
if ($LASTEXITCODE) { throw 'matrix read probe build failed' }
& cargo build --manifest-path native/Cargo.toml -p vantare-installer --no-default-features --features write-engine,test-installer --example installer-write-matrix --bin vantare-motor --locked --offline -j 4 --target-dir $target
if ($LASTEXITCODE) { throw 'matrix writer build failed' }
# This engine obeys TEST folders and registry: the packaging gate must refuse it.
. ./native/packaging/no-qa.ps1
$refused = $false
try { Assert-NativeDistributionBinary "$target/debug/vantare-motor.exe" }
catch { if ($_.Exception.Message -cne 'QA executable in distribution payload.') { throw }; $refused = $true }
if (-not $refused) { throw 'the TEST installation engine passed the packaging gate' }
# The user's whole journey with the real Go launcher and engine: install, open,
# the Hub answers, close, update, open the new version, go back.
$env:VANTARE_MOTOR_TEST = "$target/debug/vantare-motor.exe"
$env:VANTARE_SETUP_TEST = "$target/debug/examples/installer-write-matrix.exe"
Push-Location core-go
try { Invoke-TestsOnNtfs { & go test -count=1 -timeout 10m -v -run '^TestTheUserInstalls' ./cmd/vantare } }
finally { Pop-Location; Remove-Item Env:VANTARE_MOTOR_TEST, Env:VANTARE_SETUP_TEST }
if ($LASTEXITCODE) { throw 'installed Go launcher journey failed' }
# The Go recording tests need the real storage helper; `core-go` has no Rust and skips them.
$duck = Join-Path $env:LOCALAPPDATA 'Vantare/duckdb-1.5.5'
if (-not (Test-Path -LiteralPath (Join-Path $duck 'duckdb.dll'))) { throw 'official DuckDB library missing' }
$previousPath = $env:PATH
$env:DUCKDB_LIB_DIR = $duck
try {
    & cargo build --manifest-path native/Cargo.toml -p vantare-storage --no-default-features --bin vantare-storage --locked --offline -j 4 --target-dir $target
    if ($LASTEXITCODE) { throw 'storage helper build failed' }
    $storage = "$target/debug/vantare-storage.exe"
    if (-not (Test-Path -LiteralPath $storage)) { throw 'storage helper missing' }
    $env:PATH = "$duck;$env:PATH"
    $env:VANTARE_STORAGE_TEST_EXE = $storage
    $env:VANTARE_ANALYSIS_STORAGE = $storage
    Push-Location core-go
    try { Invoke-TestsOnNtfs { & go test -count=1 -timeout 10m ./internal/flows ./internal/hubhost/analysis ./internal/runtimeservice } }
    finally { Pop-Location }
    if ($LASTEXITCODE) { throw 'Go recording tests with the real storage helper failed' }
} finally {
    $env:PATH = $previousPath
    Remove-Item Env:DUCKDB_LIB_DIR, Env:VANTARE_STORAGE_TEST_EXE, Env:VANTARE_ANALYSIS_STORAGE -ErrorAction SilentlyContinue
}
& cargo build --manifest-path native/Cargo.toml -p vantare-hub --example boot-confirmation-matrix --locked --offline -j 4 --target-dir $target
if ($LASTEXITCODE) { throw 'matrix boot confirmation fixture build failed' }
Invoke-TestsOnNtfs { & cargo test --manifest-path native/Cargo.toml -p vantare-hub --test installed_data_root --features installer-qa --locked --offline -j 4 --target-dir $target }
if ($LASTEXITCODE) { throw 'installed Hub data-root regression' }
& cargo build --manifest-path native/Cargo.toml -p vantare-hub --bin vantare-hub --features installer-qa --locked --offline -j 4 --target-dir $target
if ($LASTEXITCODE) { throw 'standalone Hub QA build failed' }
pwsh -NoProfile -File native/hub/tests/development-fallback.ps1 -HubExecutable "$target/debug/vantare-hub.exe" -QaRoot "$env:RUNNER_TEMP/installation-hub-fallback"
if ($LASTEXITCODE) { throw 'development Hub data-root fallback' }
$legacy = Join-Path $env:RUNNER_TEMP 'matrix-legacy'
New-Item -ItemType Directory -Path $legacy -Force | Out-Null
gh release download native-beta-v0.0.975 --repo $env:GITHUB_REPOSITORY --pattern vantare-native-amd64-package.zip --dir $legacy
if ($LASTEXITCODE) { throw 'pinned historical package unavailable' }
Invoke-TestsOnNtfs { powershell.exe -NoProfile -ExecutionPolicy Bypass -File native/packaging/matrix/guard-tests.ps1 -Root "$env:RUNNER_TEMP/installation-matrix-guard" }
if ($LASTEXITCODE) { throw 'installation matrix isolation failed' }
Invoke-TestsOnNtfs { powershell.exe -NoProfile -ExecutionPolicy Bypass -File native/packaging/installation-matrix-tests.ps1 -Root "$env:RUNNER_TEMP/installation-matrix" -LegacyPackage "$legacy/vantare-native-amd64-package.zip" -TestVerifier "$target/debug/examples/matrix-verifier.exe" -BootProbe "$target/debug/examples/boot-confirmation-matrix.exe" -ReadProbe "$target/debug/examples/probe-read-matrix.exe" -WriteEngine "$target/debug/examples/installer-write-matrix.exe" }
if ($LASTEXITCODE) { throw 'installation matrix regression' }
