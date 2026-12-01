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
`$type=@{Contadores='Vantare141.Counters';Captura='Vantare141.CaptureSession';Temperatura='Vantare141.GpuThermals'}[`'$Name`']
if (-not (`$type -as [type])) { throw 'El tipo no quedó cargado.' }
`$script:CompiledAssemblies[`'$Name`']
"@
    $encoded=[Convert]::ToBase64String([Text.Encoding]::Unicode.GetBytes($code))
    $out=& $shell -NoProfile -NonInteractive -ExecutionPolicy Bypass -EncodedCommand $encoded 2>&1
    @{code=$LASTEXITCODE;out=($out -join "`n").Trim()}
}
try {
    foreach ($name in 'Contadores','Captura','Temperatura') {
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
# Los hijos de las pruebas negativas terminan con codigo != 0 a proposito; no se lo dejamos a quien nos llama (el paso de CI usa $LASTEXITCODE).
$global:LASTEXITCODE=0
Write-Output 'PASS: 5.1 compila Contadores/Captura/Temperatura a DLL en TEMP con SHA-256 y carga los mismos bytes; powercfg por carpeta del sistema.'
