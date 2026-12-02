# Windows PowerShell 5.1 del sistema compila los .cs del sampler a una DLL en TEMP, anota su SHA-256 y la carga desde
# esos mismos bytes; powercfg se llama por la carpeta del sistema (API), no por PATH. Sin ETW, PresentMon ni GPU.
$ErrorActionPreference='Stop'
Set-StrictMode -Version Latest
$script=Join-Path $PSScriptRoot 'MUESTREAR.ps1'
$ast=[Management.Automation.Language.Parser]::ParseFile($script,[ref]$null,[ref]$null)
$function=$ast.Find({param($node) $node -is [Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -ceq 'Import-Vantare141Source'},$true)
if (-not $function) { throw 'MUESTREAR.ps1 no define Import-Vantare141Source.' }
$text=Get-Content -LiteralPath $script -Raw
if ($text -match '&\s+powercfg\b' -or $text -notmatch "SystemDirectory\) 'powercfg\.exe'") { throw 'powercfg se resuelve por PATH.' }
$shell=Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe'
$work=Join-Path ([IO.Path]::GetTempPath()) ('vantare-compilar-'+[guid]::NewGuid().ToString('N'))
$null=New-Item -ItemType Directory -Path (Join-Path $work 'tmp')
function Invoke-Compile([string]$Temp,[string]$Name,[string]$Source) {
    $code=@"
`$ErrorActionPreference='Stop'
`$env:TEMP='$Temp';`$env:TMP='$Temp'
`$script:CompiledAssemblies=[ordered]@{}
$($function.Extent.Text)
Import-Vantare141Source '$Source' '$Name'
`$type=@{Contadores='Vantare141.Counters';Captura='Vantare141.CaptureSession';Temperatura='Vantare141.GpuThermals';TandaFs='TandaFs'}[`'$Name`']
if (-not (`$type -as [type])) { throw 'El tipo no quedó cargado.' }
`$script:CompiledAssemblies[`'$Name`']
"@
    $encoded=[Convert]::ToBase64String([Text.Encoding]::Unicode.GetBytes($code))
    $out=& $shell -NoProfile -NonInteractive -ExecutionPolicy Bypass -EncodedCommand $encoded 2>&1
    @{code=$LASTEXITCODE;out=($out -join "`n").Trim()}
}
try {
    foreach ($name in 'Contadores','Captura','Temperatura','TandaFs') {
        $result=Invoke-Compile (Join-Path $work 'tmp') $name (Join-Path $PSScriptRoot ($name+'.cs'))
        if ($result.code -ne 0 -or $result.out -cnotmatch '\A[0-9a-f]{64}\z') { throw "No compila $name en 5.1: $($result.out)" }
    }
    if (@(Get-ChildItem -LiteralPath (Join-Path $work 'tmp') -Filter 'vantare141-*.dll').Count) { throw 'Quedó una DLL compilada en TEMP.' }
    # La DLL se escribe en TEMP: sin carpeta TEMP no hay compilación (no cae a otro sitio ni en memoria).
    $missing=Invoke-Compile (Join-Path $work 'no-existe') 'Contadores' (Join-Path $PSScriptRoot 'Contadores.cs')
    if ($missing.code -eq 0) { throw 'Compiló sin la carpeta TEMP: no usa OutputAssembly en TEMP.' }
    # Código con error de compilación: se rechaza.
    $bad=Join-Path $work 'malo.cs';Set-Content -LiteralPath $bad 'namespace Vantare141 { public class Counters { int x = ; } }'
    $broken=Invoke-Compile (Join-Path $work 'tmp') 'Contadores' $bad
    if ($broken.code -eq 0 -or $broken.out -notmatch 'No compila') { throw 'Un C# roto no se rechazó.' }
} finally { Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue }
# TandaFs.cs: la copia del muestreador es IDÉNTICA a la fuente única de tools/qa-overlays (la usan TANDA por SSH y el controlador).
$shared=Join-Path $PSScriptRoot '..\..\..\..\tools\qa-overlays\TandaFs.cs'
if (-not (Test-Path -LiteralPath $shared)) { throw 'No se encuentra tools/qa-overlays/TandaFs.cs' }
if ((Get-Content -LiteralPath (Join-Path $PSScriptRoot 'TandaFs.cs') -Raw).Replace("`r`n","`n") -cne (Get-Content -LiteralPath $shared -Raw).Replace("`r`n","`n")) { throw 'TandaFs.cs del muestreador distinto de tools/qa-overlays/TandaFs.cs' }
# La imagen del proceso medido se BLOQUEA al recibir su identidad (sin leerla: leer 200 MB durante el arranque contaminaría la medición) y su
# hash se calcula al final DESDE ESE HANDLE; nada de Get-FileHash sobre la ruta, que sigue enlaces y la vuelve a resolver tras la ronda.
$calls=@($ast.FindAll({param($node) $node -is [Management.Automation.Language.InvokeMemberExpressionAst] -and $node.Expression.Extent.Text -in '[TandaFs]','$rootImageLock'},$true))
$lock=@($calls|Where-Object {$_.Member.Value -ceq 'LockFile'});$hash=@($calls|Where-Object {$_.Member.Value -ceq 'ComputeSha256'});$dispose=@($calls|Where-Object {$_.Member.Value -ceq 'Dispose'})
$sampling=$ast.Find({param($node) $node -is [Management.Automation.Language.StringConstantExpressionAst] -and $node.Value -ceq 'sampler_cpu_time_100ns'},$true)
if ($lock.Count -ne 1 -or $hash.Count -ne 1 -or $dispose.Count -ne 1 -or -not $sampling) { throw 'MUESTREAR.ps1 no bloquea la imagen medida con TandaFs.' }
if (-not ($lock[0].Extent.StartOffset -lt $sampling.Extent.StartOffset -and $sampling.Extent.StartOffset -lt $hash[0].Extent.StartOffset)) { throw 'La imagen debe bloquearse antes de muestrear y comprobarse después.' }
if (@($ast.FindAll({param($node) $node -is [Management.Automation.Language.CommandAst] -and $node.GetCommandName() -ceq 'Get-FileHash'},$true)|Where-Object {$_.Extent.Text -match 'rootImage'}).Count) { throw 'El hash de la imagen medida se calcula con Get-FileHash sobre la ruta.' }
# Los hijos de las pruebas negativas terminan con codigo != 0 a proposito; no se lo dejamos a quien nos llama (el paso de CI usa $LASTEXITCODE).
$global:LASTEXITCODE=0
Write-Output 'PASS: 5.1 compila Contadores/Captura/Temperatura/TandaFs a DLL en TEMP con SHA-256 y carga los mismos bytes; powercfg por carpeta del sistema; la imagen medida se bloquea antes de muestrear y se comprueba después desde el mismo handle; TandaFs.cs idéntico al de tools/qa-overlays.'
