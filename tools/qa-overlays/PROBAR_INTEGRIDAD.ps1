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
  # La identidad del controlador llega como root-info-controlador.json.
  foreach($item in Get-ChildItem -LiteralPath $round -Force){$name=if($item.Name -ceq 'root-info.json'){'root-info-controlador.json'}else{$item.Name};Copy-Item -LiteralPath $item.FullName -Destination (Join-Path $perf $name) -Recurse}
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
 $remoteRoot='C:\VantareQA\tanda-20261202T000000Z'
 $archiveCode=New-TandaArchiveCopyCode $remoteRoot $script:TandaMaxEvidenceBytes
 $markerCode=New-TandaMarkerCode $remoteRoot
 # Comportamiento: el código que el servidor manda al PC no ejecuta tar (el archivo lo hace el trabajador), abre el marcador y el archivo
 # por el ayudante sin seguir enlaces, y la comparación de hashes del sampler elevado existe. El comportamiento real, en PROBAR_LECTURAS_ELEVADAS.ps1.
 Require ($archiveCode -cnotmatch 'tar\.exe|Start-Process|Invoke-Expression' -and $archiveCode -cmatch 'TandaFs\]::CopyWithHash' -and $markerCode -cmatch 'evidence-tar\.json' -and $markerCode -cmatch 'TandaFs\]::Exists' -and [bool](Get-Command Assert-TandaElevatedHashes -CommandType Function -ErrorAction SilentlyContinue)) 'El servidor archiva la evidencia con tar elevado, no la abre sin seguir enlaces o no compara los hashes'
 # ===== Recálculo en el servidor (H3): resultado.json y la identidad del trabajador no se aceptan sin más =====
 $python='C:/Program Files/Python313/python.exe'
 $gen=Join-Path $work 'gen.py'
 @'
import csv, json, sys
from pathlib import Path
d = Path(sys.argv[1]); anchor = int(sys.argv[2])
m = d / "muestreo"; m.mkdir(parents=True)
identity = {"process_id": 42, "created_utc": "2026-11-16T00:00:00Z", "image_name": "vantare-overlays.exe", "image_sha256": "a" * 64}
(m / "completo.json").write_text(json.dumps({"complete": True, "health_only": False, "qpc_frequency": 1000, "family": {"42": identity["created_utc"]}}))
(m / "entorno.json").write_text(json.dumps({"root_process_id": 42}))
(m / "CAPTURA-LISTA.json").write_text(json.dumps({"ready": True, "qpc": 100000, "frequency": 1000}))
rows = [{"qpc": 100000 + i * 1000, "process_id": 42, "created_utc": identity["created_utc"], "cpu_time_100ns": i * 100000, "private_bytes": 2**20, "working_set_bytes": 2 * 2**20} for i in range(61)]
with (m / "procesos.csv").open("w", newline="", encoding="utf-8") as f:
    w = csv.DictWriter(f, fieldnames=list(rows[0])); w.writeheader(); w.writerows(rows)
(m / "presentmon.csv").write_text("ProcessID,SwapChainAddress,CPUStartQPC,MsCPUBusy\n42,0x1,%d,0\n" % (108000 if anchor == 0 else 109000), encoding="utf-8")
(d / "identidad.json").write_text(json.dumps(identity))
(d / "root-info-controlador.json").write_text(json.dumps({**identity, "start_qpc": 1}))
(d / "origen.json").write_text(json.dumps({"first_core_observe_qpc": anchor}))
'@|Set-Content -LiteralPath $gen -Encoding ASCII
 function New-AnalysisFixture([string]$Name,[string]$State){
  $destination=Join-Path $work $Name;$perf=Join-Path $destination 'perf\ronda-a';$null=New-Item -ItemType Directory -Path $perf -Force
  $anchor=if($State -ceq 'replay'){102000}else{0}
  & $python -I -B $gen $perf $anchor;Require ($LASTEXITCODE -eq 0) 'No se generó el caso sintético'
  $identity=Join-Path $perf 'identidad.json'
  & $python -I -B "$PSScriptRoot/medidas.py" (Join-Path $perf 'muestreo') $identity (Join-Path $perf 'resultado.json') ([string]$anchor);Require ($LASTEXITCODE -eq 0) 'medidas.py falló en el caso sintético'
  @{destination=$destination;perf=$perf;cases=@(@{id='ronda-a';state=$State;motor='gpui'})}
 }
 # Exes del KIT por motor (lo que declara el manifiesto): la imagen medida del caso sintetico es la del motor gpui.
 $images=@{gpui=@{name='vantare-overlays.exe';sha256=('a'*64)};rune=@{name='vantare-overlays-rune.exe';sha256=('b'*64)}}
 foreach($state in 'replay','waiting'){
  $f=New-AnalysisFixture "analisis-$state" $state
  Assert-TandaServerAnalysis $f.destination $f.cases $python "$PSScriptRoot/medidas.py" $images
  Require (Test-Path -LiteralPath (Join-Path $f.perf 'resultado-servidor.json')) 'El servidor no dejó su recálculo'
 }
 $mutations=@(
  @{n='el trabajador mide otro PID';apply={param($p) $i=Get-Content -LiteralPath (Join-Path $p 'identidad.json') -Raw|ConvertFrom-Json;$i.process_id=43;$i|ConvertTo-Json|Set-Content -LiteralPath (Join-Path $p 'identidad.json')};expect='*midió un proceso distinto*'},
  @{n='otra fecha de creación';apply={param($p) $i=Get-Content -LiteralPath (Join-Path $p 'identidad.json') -Raw|ConvertFrom-Json;$i.created_utc='2026-11-17T00:00:00Z';$i|ConvertTo-Json|Set-Content -LiteralPath (Join-Path $p 'identidad.json')};expect='*midió un proceso distinto*'},
  @{n='resultado.json adulterado';apply={param($p) $r=Get-Content -LiteralPath (Join-Path $p 'resultado.json') -Raw|ConvertFrom-Json;$r.cpu_ms_s=[double]$r.cpu_ms_s*0.5;$r|ConvertTo-Json|Set-Content -LiteralPath (Join-Path $p 'resultado.json')};expect='*no coincide con el recalculado (cpu_ms_s)*'},
  @{n='presents inventados en resultado.json';apply={param($p) $r=Get-Content -LiteralPath (Join-Path $p 'resultado.json') -Raw|ConvertFrom-Json;$r.presents=999;$r|ConvertTo-Json|Set-Content -LiteralPath (Join-Path $p 'resultado.json')};expect='*(presents)*'},
  @{n='ancla fuera de la ventana del sampler';apply={param($p) [IO.File]::WriteAllText((Join-Path $p 'origen.json'),'{"first_core_observe_qpc":900000}')};expect='*ancla de QPC fuera*'},
  @{n='ancla anterior al sampler';apply={param($p) [IO.File]::WriteAllText((Join-Path $p 'origen.json'),'{"first_core_observe_qpc":5}')};expect='*ancla de QPC fuera*'},
  @{n='sin identidad del controlador';apply={param($p) Remove-Item -LiteralPath (Join-Path $p 'root-info-controlador.json')};expect='*'},
  @{n='CSV cambiado tras calcular el resultado';apply={param($p) Add-Content -LiteralPath (Join-Path $p 'muestreo\procesos.csv') '120500,42,2026-11-16T00:00:00Z,99999999,1,1'};expect='*'}
 )
 foreach($case in $mutations){
  $f=New-AnalysisFixture ('analisis-m-'+[guid]::NewGuid().ToString('N').Substring(0,6)) 'replay'
  & $case.apply $f.perf
  $caught='';try{Assert-TandaServerAnalysis $f.destination $f.cases $python "$PSScriptRoot/medidas.py" $images}catch{$caught=$_.Exception.Message}
  Require ($caught -like "QA_INTEGRIDAD:*$($case.expect.TrimStart([char]42))") "El recálculo no rechazó como se esperaba ($($case.n)): [$caught]"
 }
 # ===== La imagen medida es el exe del KIT (QA_IMAGEN): el trabajador no decide cual es la imagen buena =====
 function Set-ControllerImage($Perf,[scriptblock]$Change){
  $file=Join-Path $Perf 'root-info-controlador.json'
  $data=Get-Content -LiteralPath $file -Raw|ConvertFrom-Json -AsHashtable
  & $Change $data
  [IO.File]::WriteAllText($file,(ConvertTo-Json -InputObject $data -Compress),(New-Object Text.UTF8Encoding $false))
 }
 $imageCases=@(
  @{n='el hash coincide en mayusculas';change={param($d) $d.image_sha256=('A'*64)};images=$images;motor='gpui';ok=$true},
  @{n='el hash coincide en minusculas';change={param($d)};images=$images;motor='gpui';ok=$true},
  @{n='hash distinto';change={param($d) $d.image_sha256=('c'*64)};images=$images;motor='gpui';ok=$false},
  @{n='hash ausente';change={param($d) $d.Remove('image_sha256')};images=$images;motor='gpui';ok=$false},
  @{n='hash vacio';change={param($d) $d.image_sha256=''};images=$images;motor='gpui';ok=$false},
  @{n='hash mal formado';change={param($d) $d.image_sha256='no-es-un-hash'};images=$images;motor='gpui';ok=$false},
  @{n='motor equivocado: la ronda es rune y se midio el exe gpui';change={param($d)};images=$images;motor='rune';ok=$false},
  @{n='nombre de imagen de otro motor con el hash del kit';change={param($d) $d.image_name='vantare-overlays-rune.exe'};images=$images;motor='gpui';ok=$false},
  @{n='el manifiesto no declara el exe del motor';change={param($d)};images=@{rune=$images.rune};motor='gpui';ok=$false},
  @{n='sin exes del manifiesto';change={param($d)};images=$null;motor='gpui';ok=$false},
  @{n='el manifiesto declara un hash mal formado';change={param($d)};images=@{gpui=@{name='vantare-overlays.exe';sha256='zz'}};motor='gpui';ok=$false}
 )
 foreach($case in $imageCases){
  $f=New-AnalysisFixture ('imagen-'+[guid]::NewGuid().ToString('N').Substring(0,6)) 'replay'
  Set-ControllerImage $f.perf $case.change
  $cases=@(@{id='ronda-a';state='replay';motor=$case.motor})
  $caught='';try{Assert-TandaServerAnalysis $f.destination $cases $python "$PSScriptRoot/medidas.py" $case.images}catch{$caught=$_.Exception.Message}
  if($case.ok){Require ($caught -eq '') "Se rechazo una imagen valida ($($case.n)): [$caught]"}
  else{Require ($caught -like 'QA_IMAGEN:*') "No se rechazo con QA_IMAGEN ($($case.n)): [$caught]"}
 }
 # El manifiesto real del kit (files[] con bin/<exe>) da los hashes por motor; sin ellos no hay forma de validar.
 $fakeManifest=@{files=@(@{path='bin/vantare-overlays.exe';sha256=('A'*64)},@{path='bin/vantare-overlays-rune.exe';sha256=('B'*64)},@{path='bin/otro.exe';sha256=('C'*64)})}
 $expectedImages=Get-TandaExpectedImages $fakeManifest
 Require ($expectedImages.gpui.sha256 -ceq ('a'*64) -and $expectedImages.rune.sha256 -ceq ('b'*64) -and $expectedImages.gpui.name -ceq 'vantare-overlays.exe') 'Get-TandaExpectedImages no lee los exes del manifiesto'
 Require ((Get-TandaExpectedImages @{files=@(@{path='bin/vantare-overlays.exe';sha256='mal'})}).Count -eq 0) 'Un hash mal formado del manifiesto se acepto'
 Require ((Get-TandaExpectedImages @{}).Count -eq 0) 'Un manifiesto sin ficheros dio imagenes esperadas'
 # Tope de tamaño del archivo de la evidencia (disco D: del servidor).
 $capSession=Join-Path $work 'tope';$null=New-Item -ItemType Directory -Path (Join-Path $capSession 'evidence'),(Join-Path $capSession 'diagnostico') -Force
 [IO.File]::WriteAllBytes((Join-Path $capSession 'evidence\grande.bin'),[byte[]]::new(4096))
 $savedCap=$script:TandaMaxEvidenceBytes
 try{
  $script:TandaMaxEvidenceBytes=1024
  Require (Test-Throws {$null=New-TandaEvidenceArchive (Join-Path $capSession 'evidence')} 'QA_EVIDENCIA: la evidencia ocupa*excede el tope*') 'Una evidencia que excede el tope se archivó'
  Require (-not (Test-Path -LiteralPath (Join-Path $capSession 'diagnostico\evidence.tar'))) 'Quedó un archivo tras rechazar por tamaño'
  $script:TandaMaxEvidenceBytes=1MB
  Require ($null -ne (New-TandaEvidenceArchive (Join-Path $capSession 'evidence'))) 'Una evidencia bajo el tope no se archivó'
 }finally{$script:TandaMaxEvidenceBytes=$savedCap}
 Require ($archiveCode.Contains([string]$script:TandaMaxEvidenceBytes) -and [bool](Get-Command Assert-TandaServerAnalysis -CommandType Function -ErrorAction SilentlyContinue)) 'El servidor no aplica el tope en la copia ni recalcula'
}finally{
 foreach($path in Get-ChildItem -LiteralPath $work -Recurse -Force -Attributes ReparsePoint -ErrorAction SilentlyContinue){try{$path.Delete()}catch{}}
 Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
}
'PASS: hashes.json del sampler elevado (leído con el código remoto real en 5.1) contra la evidencia: CSV alterado/borrado/inventado, resultado, hashes.json y rondas ausentes rechazados; archivo de la evidencia por el trabajador, sin enlaces ni tar elevado; sin PC'
