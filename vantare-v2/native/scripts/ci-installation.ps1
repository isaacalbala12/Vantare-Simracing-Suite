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
Invoke-TestsOnNtfs { & cargo test --manifest-path native/Cargo.toml -p vantare-runtime --bin vantare --features hub-update-qa --locked --offline -j 4 --target-dir $target hub_update_feed::tests }
if ($LASTEXITCODE) { throw 'isolated Hub feed QA authority regression' }
Invoke-TestsOnNtfs { & cargo test --manifest-path native/Cargo.toml -p vantare-services --features hub-update-qa --lib --locked --offline -j 4 --target-dir $target update_manifest }
if ($LASTEXITCODE) { throw 'regresión de la autoridad TEST en update_manifest' }
# #2771: activar solo la feature de services (p. ej. por unificación) no puede compilar
# un vantare.exe con la clave TEST sin los guards ni el contexto aislado de runtime.
$previousPreference = $ErrorActionPreference
$ErrorActionPreference = 'Continue'
$unified = @(& cargo check --manifest-path native/Cargo.toml -p vantare-runtime --bin vantare --features vantare-services/hub-update-qa --locked --offline -j 4 --target-dir $target 2>&1 | ForEach-Object { "$_" })
$unifiedExit = $LASTEXITCODE
$ErrorActionPreference = $previousPreference
if (-not $unifiedExit -or -not @($unified -match 'vantare-services/hub-update-qa exige vantare-runtime/hub-update-qa').Count) {
  $unified | Select-Object -Last 20 | Write-Host
  throw 'la clave TEST de services compiló en vantare.exe sin la feature QA de runtime'
}
'Solo vantare-services/hub-update-qa: vantare.exe no compila (assert de la feature de runtime) PASS'
# #2771: the real TEST-authority launcher, before the matrix replaces it with installer-qa only.
& cargo build --manifest-path native/Cargo.toml -p vantare-runtime --bin vantare --features hub-update-qa --locked --offline -j 4 --target-dir $target
if ($LASTEXITCODE) { throw 'isolated Hub update QA launcher build failed' }
pwsh -NoProfile -File native/packaging/hub-update-qa-exe-tests.ps1 -QaExecutable "$target/debug/vantare.exe" -CleanExecutable "$target/debug/vantare-services.exe" -EvidenceDirectory "$env:RUNNER_TEMP/hub-update-qa-exe" -RefusalRoot "$env:RUNNER_TEMP/hub-update-qa-refusal"
if ($LASTEXITCODE) { throw 'real Hub update QA launcher escaped the gate or ran without isolation' }
# #2771 (P5 PR C): copia del lanzador QA para el recorrido firmado, antes de que la matriz
# lo sustituya por el de installer-qa; y el servidor de feed de pruebas (solo 127.0.0.1).
$feedLauncher = Join-Path $env:RUNNER_TEMP 'hub-update-qa-launcher/vantare.exe'
New-Item -ItemType Directory -Path (Split-Path $feedLauncher) -Force | Out-Null
Copy-Item -LiteralPath "$target/debug/vantare.exe" -Destination $feedLauncher -Force
& cargo build --manifest-path native/Cargo.toml -p vantare-services --example qa-feed-server --locked --offline -j 4 --target-dir $target
# Todavía NO bloquea (condición de la raíz): sin servidor, aviso y sin recorrido firmado.
$feedServerBuilt = -not $LASTEXITCODE
if (-not $feedServerBuilt) { Write-Host '::warning::El servidor de feed de pruebas (qa-feed-server) no compiló; se omite el recorrido firmado' }
foreach ($shell in @('powershell.exe', 'pwsh')) {
  $policy = if ($shell -eq 'powershell.exe') { @('-ExecutionPolicy', 'Bypass') } else { @() }
  & $shell -NoProfile @policy -File native/packaging/build-tooling-tests.ps1 -QaRoot "$env:RUNNER_TEMP/installation-tooling" -Verifier "$target/debug/examples/matrix-verifier.exe" -ServicesExecutable "$target/debug/vantare-services.exe" -PackageVerifier "$target/debug/examples/verify-package.exe"
  if ($LASTEXITCODE) { throw "release tooling regression: $shell" }
}
& cargo build --manifest-path native/Cargo.toml -p vantare-installer --no-default-features --example probe-read-matrix --locked --offline -j 4 --target-dir $target
if ($LASTEXITCODE) { throw 'matrix read probe build failed' }
& cargo build --manifest-path native/Cargo.toml -p vantare-installer --no-default-features --features write-engine,test-installer --example installer-write-matrix --locked --offline -j 4 --target-dir $target
if ($LASTEXITCODE) { throw 'matrix writer build failed' }
& cargo build --manifest-path native/Cargo.toml -p vantare-hub --example boot-confirmation-matrix --locked --offline -j 4 --target-dir $target
if ($LASTEXITCODE) { throw 'matrix boot confirmation fixture build failed' }
# #2849 (P7-3): anfitrión real con las features de producto y la UI de pega, antes del
# vantare.exe de installer-qa. Dos órdenes: el ejemplo activa las dev-dependencies y no
# deben llegar al anfitrión. Todavía NO bloquea: sin binarios, aviso y sin recorrido.
& cargo build --manifest-path native/Cargo.toml -p vantare-hub-host --bin vantare-hub-host --locked --offline -j 4 --target-dir $target
$electronBuilt = -not $LASTEXITCODE
if ($electronBuilt) {
  & cargo build --manifest-path native/Cargo.toml -p vantare-hub-host --example ui-peer --locked --offline -j 4 --target-dir $target
  $electronBuilt = -not $LASTEXITCODE
}
if (-not $electronBuilt) { Write-Host '::warning::El anfitrión real o la UI de pega (electron-boot) no compiló; se omite el arranque Electron instalado' }
& cargo build --manifest-path native/Cargo.toml -p vantare-runtime --bin vantare --features installer-qa --locked --offline -j 4 --target-dir $target
if ($LASTEXITCODE) { throw 'matrix root launcher build failed' }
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
Invoke-TestsOnNtfs { powershell.exe -NoProfile -ExecutionPolicy Bypass -File native/packaging/installation-matrix-tests.ps1 -Root "$env:RUNNER_TEMP/installation-matrix" -LegacyPackage "$legacy/vantare-native-amd64-package.zip" -TestVerifier "$target/debug/examples/matrix-verifier.exe" -BootProbe "$target/debug/examples/boot-confirmation-matrix.exe" -ReadProbe "$target/debug/examples/probe-read-matrix.exe" -WriteEngine "$target/debug/examples/installer-write-matrix.exe" -RootLauncher "$target/debug/vantare.exe" -HubExecutable "$target/debug/vantare-hub.exe" }
if ($LASTEXITCODE) { throw 'installation matrix regression' }
# #2771 (P5 PR C): actualización firmada con la raíz, la sesión y el feed reales. Todavía NO
# bloquea (condición de la raíz): un fallo deja un aviso en el job y no lo tumba.
if ($feedServerBuilt) {
  powershell.exe -NoProfile -ExecutionPolicy Bypass -File native/packaging/matrix/signed-feed-tests.ps1 -Root "$env:RUNNER_TEMP/signed-feed" -TestVerifier "$target/debug/examples/matrix-verifier.exe" -BootProbe "$target/debug/examples/boot-confirmation-matrix.exe" -WriteEngine "$target/debug/examples/installer-write-matrix.exe" -FeedLauncher $feedLauncher -FeedServer "$target/debug/examples/qa-feed-server.exe"
  if ($LASTEXITCODE) { Write-Host '::warning::Recorrido firmado de la matriz (signed-feed-tests.ps1) falló; no bloquea hasta el OK de la raíz' }
}
# #2849 (P7-3): arranque Electron instalado con el anfitrión real y la UI de pega. Todavía
# NO bloquea (condición de la raíz): un fallo deja un aviso en el job y no lo tumba.
if ($electronBuilt) {
  powershell.exe -NoProfile -ExecutionPolicy Bypass -File native/packaging/matrix/electron-boot-tests.ps1 -Root "$env:RUNNER_TEMP/electron-boot" -TestVerifier "$target/debug/examples/matrix-verifier.exe" -BootProbe "$target/debug/examples/boot-confirmation-matrix.exe" -WriteEngine "$target/debug/examples/installer-write-matrix.exe" -RootLauncher "$target/debug/vantare.exe" -HostExecutable "$target/debug/vantare-hub-host.exe" -UiPeer "$target/debug/examples/ui-peer.exe"
  if ($LASTEXITCODE) { Write-Host '::warning::Arranque Electron instalado (electron-boot-tests.ps1) falló; no bloquea hasta el OK de la raíz' }
}
