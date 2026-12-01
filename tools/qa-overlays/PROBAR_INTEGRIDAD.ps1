#requires -Version 7
# Integridad de resultados (ISA-2365, paquete 5), con código real y sin PC: (1) el servidor compara lo que produjo el sampler
# elevado (hashes.json de salida-elevada, leído con el MISMO código remoto, ejecutado aquí con Windows PowerShell 5.1) con lo
# que llegó en la evidencia; (2) el archivo de la evidencia lo hace el trabajador y se rechazan enlaces. No demuestra nada del PC.
$ErrorActionPreference='Stop'
. "$PSScriptRoot/TANDA.ps1" -SoloFunciones
function Require($Value,[string]$Message){if(-not $Value){throw $Message}}
function Test-Throws([scriptblock]$Block,[string]$Pattern){try{& $Block;return $false}catch{return $_.Exception.Message -like $Pattern}}
$work=Join-Path ([IO.Path]::GetTempPath()) ('vantare-integridad-'+[guid]::NewGuid().ToString('N'))
$null=New-Item -ItemType Directory -Path $work
$remote='C:/VantareQA/tanda-20261201T120000Z'
$shell51=Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe'
function Sha([string]$Path){(Get-FileHash -LiteralPath $Path -Algorithm SHA256).Hash.ToLowerInvariant()}
# --- Una tanda falsa: salida-elevada (lo que escribió el controlador) y su copia en la evidencia (lo que llegó al servidor) ---
function New-Tanda([string]$Name,[string[]]$Ids){
 $qa=Join-Path $work $Name
 $out=Join-Path $qa 'tanda-20261201T120000Z\salida-elevada'
 $destination=Join-Path $work "$Name-destino"
 foreach($id in $Ids){
  $round=Join-Path $out $id
  $null=New-Item -ItemType Directory -Path (Join-Path $round 'muestreo')
  Set-Content -LiteralPath (Join-Path $round 'muestreo\presentmon.csv') "Application,ProcessID`na.exe,1,$id" -Encoding ASCII
  Set-Content -LiteralPath (Join-Path $round 'muestreo\completo.json') '{"complete":true}' -Encoding ASCII
  Set-Content -LiteralPath (Join-Path $round 'sampler.log') 'ok' -Encoding ASCII
  Set-Content -LiteralPath (Join-Path $round 'root-info.json') '{"process_id":1}' -Encoding ASCII
  $rows=@()
  foreach($file in Get-ChildItem -LiteralPath $round -File -Recurse){$rows+=,@{path=$file.FullName.Substring($round.Length+1).Replace('\','/');sha256=(Sha $file.FullName)}}
  $rows+=,@{path='sampler-result.json';sha256=''}
  $result='{"code":0,"finished":true}';[IO.File]::WriteAllText((Join-Path $round 'sampler-result.json'),$result)
  $rows[-1].sha256=Sha (Join-Path $round 'sampler-result.json')
  [IO.File]::WriteAllText((Join-Path $round 'hashes.json'),(ConvertTo-Json -InputObject @($rows) -Compress))
  # Lo que llega a la evidencia: copia de todo salvo root-info.json (lo guarda el trabajador, no el controlador).
  $perf=Join-Path $destination "perf\$id"
  $null=New-Item -ItemType Directory -Path $perf -Force
  foreach($item in Get-ChildItem -LiteralPath $round -Force){Copy-Item -LiteralPath $item.FullName -Destination (Join-Path $perf $item.Name) -Recurse}
 }
 $null=New-Item -ItemType Directory -Path (Join-Path $out 'arbol'),(Join-Path $out 'temp')
 @{qa=$qa;destination=$destination;ids=$Ids}
}
function Get-RemoteInfo($Tanda){
 $code=(New-TandaElevatedHashesCode $remote).Replace('C:/VantareQA',$Tanda.qa.Replace('\','/'))
 $encoded=[Convert]::ToBase64String([Text.Encoding]::Unicode.GetBytes($code))
 $text=& $shell51 -NoProfile -NonInteractive -ExecutionPolicy Bypass -OutputFormat Text -EncodedCommand $encoded 2>&1
 Require ($LASTEXITCODE -eq 0) "El código remoto de hashes falló en 5.1: $text"
 ($text -join "`n")|ConvertFrom-Json -AsHashtable
}
try{
 # ===== Comparación con el código remoto REAL en 5.1 =====
 $ids='round-1','round-2','round-3'
 $tanda=New-Tanda 'ok' $ids
 $info=Get-RemoteInfo $tanda
 Require (@($info.rounds).Count -eq 3 -and @($info.rounds|Where-Object {$_.id -in 'arbol','temp'}).Count -eq 0) 'La lectura remota no lista solo las rondas'
 Assert-TandaElevatedHashes $tanda.destination $info $ids
 Require (Test-Throws {Assert-TandaElevatedHashes $tanda.destination $info @('round-1','round-9')} '*round-9 no tiene hashes.json*') 'Una ronda ausente en el sampler elevado pasó'
 Require (Test-Throws {Assert-TandaElevatedHashes $tanda.destination $info @('Round 1')} '*id de ronda inválido*') 'Un id libre pasó'
 # Mutaciones sobre lo que llegó en la evidencia (cada una sobre una copia fresca).
 $cases=@(
  @{n='CSV alterado';apply={param($p) Add-Content -LiteralPath (Join-Path $p 'perf\round-2\muestreo\presentmon.csv') 'a.exe,1,falso'};expect='*round-2/muestreo/presentmon.csv es distinto*'},
  @{n='CSV sustituido por otro de igual tamaño';apply={param($p) Set-Content -LiteralPath (Join-Path $p 'perf\round-1\muestreo\presentmon.csv') "Application,ProcessID`na.exe,1,XXXXXXX" -Encoding ASCII};expect='*round-1/muestreo/presentmon.csv es distinto*'},
  @{n='CSV borrado';apply={param($p) Remove-Item -LiteralPath (Join-Path $p 'perf\round-3\muestreo\presentmon.csv')};expect='*falta round-3/muestreo/presentmon.csv*'},
  @{n='CSV inventado';apply={param($p) Set-Content -LiteralPath (Join-Path $p 'perf\round-1\muestreo\procesos.csv') 'x'};expect='*round-1/muestreo/procesos.csv no lo produjo*'},
  @{n='resultado del sampler alterado';apply={param($p) Set-Content -LiteralPath (Join-Path $p 'perf\round-2\sampler-result.json') '{"code":0,"finished":true,"x":1}'};expect='*round-2/sampler-result.json es distinto*'},
  @{n='hashes.json de la evidencia alterado';apply={param($p) Add-Content -LiteralPath (Join-Path $p 'perf\round-1\hashes.json') ' '};expect='*round-1/hashes.json no coincide*'},
  @{n='hashes.json ausente en la evidencia';apply={param($p) Remove-Item -LiteralPath (Join-Path $p 'perf\round-3\hashes.json')};expect='*round-3/hashes.json no coincide*'}
 )
 foreach($case in $cases){
  $fresh=New-Tanda ('mut-'+[guid]::NewGuid().ToString('N').Substring(0,6)) $ids
  $freshInfo=Get-RemoteInfo $fresh
  Assert-TandaElevatedHashes $fresh.destination $freshInfo $ids
  & $case.apply $fresh.destination
  Require (Test-Throws {Assert-TandaElevatedHashes $fresh.destination $freshInfo $ids} "QA_INTEGRIDAD:*$($case.expect.TrimStart([char]42))") "Se aceptó: $($case.n)"
 }
 # Mutaciones sobre la lectura remota (lo que llegaría si el controlador no terminó una ronda o la referencia se manipula).
 $half=New-Tanda 'sin-hashes' $ids
 Remove-Item -LiteralPath (Join-Path $half.qa 'tanda-20261201T120000Z\salida-elevada\round-2\hashes.json')
 Require (Test-Throws {Assert-TandaElevatedHashes $half.destination (Get-RemoteInfo $half) $ids} '*round-2 no tiene hashes.json*') 'Una ronda sin hashes.json del controlador pasó'
 $bad=Get-RemoteInfo $tanda
 $bad.rounds[0].rows[0].path='../fuera.txt'
 Require (Test-Throws {Assert-TandaElevatedHashes $tanda.destination $bad $ids} '*fila de hashes inválida*') 'Una ruta con .. pasó'
 $bad=Get-RemoteInfo $tanda
 $bad.rounds[0].rows=@($bad.rounds[0].rows|Where-Object {$_.path -cne 'muestreo/completo.json'})
 Require (Test-Throws {Assert-TandaElevatedHashes $tanda.destination $bad $ids} '*no tiene muestreo/completo.json*') 'Una ronda sin completo.json pasó'
 $bad=Get-RemoteInfo $tanda
 $bad.rounds[0].rows+=,$bad.rounds[0].rows[0]
 Require (Test-Throws {Assert-TandaElevatedHashes $tanda.destination $bad $ids} '*fila duplicada*') 'Una fila duplicada pasó'
 $bad=Get-RemoteInfo $tanda
 $bad.rounds[0].rows[0].sha256='A'*64
 Require (Test-Throws {Assert-TandaElevatedHashes $tanda.destination $bad $ids} '*fila de hashes inválida*') 'Un hash en mayúsculas/ajeno pasó'
 Require (Test-Throws {$null=New-TandaElevatedHashesCode 'C:/Users/isaac/x'} 'QA_INTEGRIDAD: ruta de tanda no autorizada') 'Ruta libre aceptada'
 # ===== Archivo de la evidencia hecho por el trabajador =====
 $session=Join-Path $work 'sesion'
 $evidence=Join-Path $session 'evidence';$diagnostico=Join-Path $session 'diagnostico'
 $null=New-Item -ItemType Directory -Path (Join-Path $evidence 'perf\round-1'),$diagnostico -Force
 Set-Content -LiteralPath (Join-Path $evidence 'estado.json') '{"status":"complete"}'
 Set-Content -LiteralPath (Join-Path $evidence 'perf\round-1\a.txt') 'a'
 $archive=New-TandaEvidenceArchive $evidence
 Require ($archive -ceq (Join-Path $diagnostico 'evidence.tar') -and (Test-Path -LiteralPath (Join-Path $diagnostico 'evidence-tar.json'))) 'El trabajador no dejó archivo y marcador en diagnostico'
 Require (-not (Test-Path -LiteralPath (Join-Path $evidence 'evidence.tar')) -and -not (Test-Path -LiteralPath (Join-Path $evidence 'evidence-tar.json'))) 'El archivo se escribió dentro de la evidencia'
 $restored=Join-Path $work 'restaurada'
 Expand-TandaEvidence $archive $restored
 Require ((Sha (Join-Path $restored 'perf\round-1\a.txt')) -ceq (Sha (Join-Path $evidence 'perf\round-1\a.txt'))) 'El archivo no reproduce la evidencia'
 Require (Test-Throws {$null=New-TandaEvidenceArchive $evidence} 'QA_EVIDENCIA: el archivo de la evidencia ya existe') 'Se sobrescribió un archivo existente'
 Get-ChildItem -LiteralPath $diagnostico -Force|Remove-Item -Force
 $null=New-Item -ItemType Directory -Path (Join-Path $work 'fuera')
 Set-Content -LiteralPath (Join-Path $work 'fuera\secreto.txt') 'no debe entrar'
 $null=New-Item -ItemType Junction -Path (Join-Path $evidence 'enlace') -Target (Join-Path $work 'fuera')
 Require (Test-Throws {$null=New-TandaEvidenceArchive $evidence} 'QA_EVIDENCIA: enlace en la evidencia*') 'Un junction en la evidencia se archivó'
 Require (-not (Test-Path -LiteralPath (Join-Path $diagnostico 'evidence.tar'))) 'Quedó un archivo tras rechazar el enlace'
 (Get-Item -LiteralPath (Join-Path $evidence 'enlace') -Force).Delete()
 Require ($null -eq (New-TandaEvidenceArchive (Join-Path $work 'ensayo-sin-disposicion\evidence'))) 'Sin carpeta diagnostico (ensayos) debe omitirse'
 # El servidor ya no lanza tar elevado sobre la evidencia: solo hashea el archivo del trabajador.
 $server=Get-Content -LiteralPath "$PSScriptRoot/TANDA.ps1" -Raw
 Require (-not $server.Contains('tar.exe') -and $server.Contains('diagnostico/evidence-tar.json') -and $server.Contains('Assert-TandaElevatedHashes')) 'El servidor sigue archivando la evidencia con tar elevado o no compara los hashes'
}finally{
 foreach($path in Get-ChildItem -LiteralPath $work -Recurse -Force -Attributes ReparsePoint -ErrorAction SilentlyContinue){try{$path.Delete()}catch{}}
 Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
}
'PASS: hashes.json del sampler elevado (leído con el código remoto real en 5.1) contra la evidencia: CSV alterado/borrado/inventado, resultado, hashes.json y rondas ausentes rechazados; archivo de la evidencia por el trabajador, sin enlaces ni tar elevado; sin PC'
