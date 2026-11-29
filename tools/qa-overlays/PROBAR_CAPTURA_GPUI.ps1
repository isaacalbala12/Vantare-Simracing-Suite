#requires -Version 7
# Contrato del ensayo obligatorio. Todos los procesos son falsos.
$ErrorActionPreference='Stop'
. "$PSScriptRoot/TANDA.ps1" -SoloFunciones
$env:VANTARE_SIN_GRAFICOS='1'
$sandbox=Join-Path ([IO.Path]::GetTempPath()) ('vantare-ensayo-gpui-'+[guid]::NewGuid().ToString('N'))
$null=New-Item -ItemType Directory (Join-Path $sandbox 'kit/bin') -Force
$kit=Join-Path $sandbox 'kit'
$expectedImage=Join-Path $kit 'bin/vantare-overlays.exe'
$ci=Join-Path $kit 'ci-binarios.json'
$output=Join-Path $sandbox 'evidence'
$null=New-Item -ItemType Directory $output
try {
 Set-Content -LiteralPath $expectedImage 'Proceso falso'
 Write-TandaJson @{version=1;state=@{}} (Join-Path $kit 'scene.json')
 Write-TandaJson @{kind='relative'} (Join-Path $kit 'settings.json')
 $sha='a'*40
 Write-TandaJson @{source_sha=$sha;run_id='1';files=@(@{file='vantare-overlays.exe';sha256=(Get-FileHash $expectedImage).Hash.ToLowerInvariant()})} $ci
 $manifest=@{source_sha=$sha;ci_artifact=@{run_id='1';receipt_sha256=(Get-FileHash $ci).Hash.ToLowerInvariant()};
  gpui_probe=@{scene='scene.json';settings='settings.json';kind='relative'}}
 $script:oldBuild=$false
 $script:result=@{code=1;stderr='captura: GRAPHICS_DISABLED';stdout=''}
 $script:calls=0
 function Assert-TandaGpuiGuardSource([string]$SourceSha){
  if($SourceSha -cne $sha -or $script:oldBuild){throw 'GPUI_GUARD_UNVERIFIED'}
 }
 function Invoke-TandaProcess([string]$Image,[string[]]$Arguments,[string]$Log,[int]$Timeout,[hashtable]$Environment){
  $script:calls++
  if($Image -cne $expectedImage -or $Arguments[0] -cne '--capture-batch' -or $Environment.VANTARE_SIN_GRAFICOS -cne '1'){throw 'Invocación inesperada'}
  $batch=Read-TandaJson $Arguments[1]
  if($batch.Count -ne 1 -or $batch[0].scene -cne (Join-Path $kit 'scene.json') -or
     $batch[0].output -cne (Join-Path $output 'ensayo-gpui.png') -or $batch[0].widget -cne 'relative'){
   throw 'El ensayo debe pedir una sola captura con salida fuera del kit'
  }
  $script:result
 }
 function Assert-ProbeRejected([string]$Token){
  $caught=$false
  try {$null=Invoke-TandaGpuiDryRun $kit $output $manifest} catch {$caught=$_.Exception.Message -clike "$Token*"}
  if(-not $caught){throw "Se esperaba rechazo $Token"}
 }
 foreach($scope in @('visual-lifecycle','measurement-qa')){
  $manifest.scope=$scope
  $result=Invoke-TandaGpuiDryRun $kit $output $manifest
  if($result.code -ne 1 -or $result.stderr -cne 'captura: GRAPHICS_DISABLED'){throw 'Resultado incorrecto para el guard'}
 }
 $script:result=@{code=1;stderr='captura: El sistema no puede encontrar la ruta especificada. (os error 3)'}
 Assert-ProbeRejected 'GPUI_GUARD_FAILED'
 $script:result=@{code=0;stderr=''}
 Assert-ProbeRejected 'GPUI_GUARD_FAILED'
 $script:oldBuild=$true
 $before=$script:calls
 Assert-ProbeRejected 'GPUI_GUARD_UNVERIFIED'
 if($script:calls -ne $before){throw 'Se intentó ejecutar un GPUI sin guarda comprobada'}
 $script:oldBuild=$false
 $env:VANTARE_SIN_GRAFICOS='0'
 Assert-ProbeRejected 'GPUI_GUARD_UNVERIFIED'
 if($script:calls -ne $before){throw 'Se intentó ejecutar GPUI con gráficos habilitados'}
 $env:VANTARE_SIN_GRAFICOS='1'
 Set-Content -LiteralPath $expectedImage 'Ejecutable modificado'
 Assert-ProbeRejected 'GPUI_GUARD_UNVERIFIED'
 if($script:calls -ne $before){throw 'Se intentó ejecutar un GPUI con hash distinto'}
 Write-Output 'OK: guarda GPUI, fallo histórico y rechazo de ejecutables sin comprobar'
} finally {
 if((Resolve-Path -LiteralPath $sandbox).Path -ceq $sandbox){Remove-Item -LiteralPath $sandbox -Recurse -Force}
}
