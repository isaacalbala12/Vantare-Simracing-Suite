# Lecturas ELEVADAS de ficheros del trabajador (ISA-2365, revision Opus). El codigo remoto REAL que genera el servidor se ejecuta aqui con
# Windows PowerShell 5.1 sobre una sesion de prueba en una carpeta temporal con un "trabajador" hostil (enlaces simbolicos, colgantes,
# de red, junctions, enlaces duros). Ningun PC remoto, ningun SSH. Las comprobaciones son por EFECTOS (codigo de salida, ficheros que
# aparecen o no) y no por el texto de los mensajes.
$ErrorActionPreference='Stop'
. "$PSScriptRoot/TANDA.ps1" -SoloFunciones
function Require([bool]$Condition,[string]$Message){if(-not $Condition){throw "FALLO: $Message"}}
$ps51=Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe'
function New-RawLink([string]$Path,[string]$Target,[switch]$Directory){$flag=if($Directory){'/D'}else{''};$null=& cmd.exe /c "mklink $flag `"$Path`" `"$Target`" >NUL";if($LASTEXITCODE){throw "mklink fallo: $Path"}}
$work=Join-Path ([IO.Path]::GetTempPath()) ('lecturas-'+[guid]::NewGuid().ToString('N'));$null=New-Item -ItemType Directory $work
$script:counter=0
function Invoke-Remote([string]$Code){
 $script:counter++
 $file=Join-Path $work ("remoto$script:counter.ps1");[IO.File]::WriteAllText($file,$Code,(New-Object Text.UTF8Encoding $false))
 $clock=[Diagnostics.Stopwatch]::StartNew()
 $out=& $ps51 -NoProfile -NonInteractive -ExecutionPolicy Bypass -File $file 2>&1
 [pscustomobject]@{code=$LASTEXITCODE;out=(($out|ForEach-Object {[string]$_}) -join "`n").Trim();seconds=$clock.Elapsed.TotalSeconds}
}
function New-Session([string]$Name){
 $root=Join-Path $work $Name
 foreach($d in 'evidence','diagnostico','qa-core','salida-elevada','privado','measurement-qa'){$null=New-Item -ItemType Directory (Join-Path $root $d) -Force}
 $root
}
# Foto de lo que hay bajo una carpeta del trabajador (nombres relativos y tamanos): lo elevado no debe cambiarla.
function Get-Snapshot([string]$Path){@(Get-ChildItem -LiteralPath $Path -Recurse -Force -ErrorAction SilentlyContinue|ForEach-Object {$_.FullName.Substring($Path.Length)+'|'+$_.Length}|Sort-Object) -join "`n"}
try{
 $victimDir=Join-Path $work 'victima';$null=New-Item -ItemType Directory $victimDir
 $secret=Join-Path $victimDir 'secreto.txt';[IO.File]::WriteAllText($secret,'SECRETO-DEL-SISTEMA')
 $sample=New-TandaMarkerCode 'C:\VantareQA\tanda-20261202T000000Z'
 Require ($sample -cnotmatch '[^\x00-\x7F]') 'El codigo remoto no es ASCII'

 # ================= marcador diagnostico/evidence-tar.json =================
 $root=New-Session 'marcador'
 $code=New-TandaMarkerCode $root
 $r=Invoke-Remote $code;Require ($r.code -eq 0 -and $r.out -ceq 'False') "Sin marcador deberia dar False: $($r.out)"
 [IO.File]::WriteAllText((Join-Path $root 'diagnostico\evidence-tar.json'),'{}')
 $r=Invoke-Remote $code;Require ($r.code -eq 0 -and $r.out -ceq 'True') "Con marcador deberia dar True: $($r.out)"
 Remove-Item -LiteralPath (Join-Path $root 'diagnostico\evidence-tar.json')
 New-RawLink (Join-Path $root 'diagnostico\evidence-tar.json') $secret
 $r=Invoke-Remote $code;Require ($r.code -ne 0 -and $r.out -notmatch 'True') "Un marcador que es un enlace debe rechazarse: $($r.out)"
 Remove-Item -LiteralPath (Join-Path $root 'diagnostico') -Recurse -Force
 New-RawLink (Join-Path $root 'diagnostico') '\\127.0.0.1\C$' -Directory
 $r=Invoke-Remote $code;Require ($r.code -ne 0 -and $r.seconds -lt 60) "diagnostico enlazado a una ruta de red debe rechazarse sin esperas: $($r.out)"
 (Get-Item -LiteralPath (Join-Path $root 'diagnostico') -Force).Delete()
 $null=New-Item -ItemType Junction -Path (Join-Path $root 'diagnostico') -Target $victimDir
 $r=Invoke-Remote $code;Require ($r.code -ne 0) "diagnostico como junction debe rechazarse: $($r.out)"
 (Get-Item -LiteralPath (Join-Path $root 'diagnostico') -Force).Delete()

 # ================= evidence.tar: un handle -> copia en privado\ ; nada bajo carpetas del trabajador =================
 $root=New-Session 'tar'
 $bytes=New-Object byte[] 200000;(New-Object Random 11).NextBytes($bytes)
 $tar=Join-Path $root 'diagnostico\evidence.tar';[IO.File]::WriteAllBytes($tar,$bytes)
 $expected=(Get-FileHash -LiteralPath $tar -Algorithm SHA256).Hash.ToLowerInvariant()
 $copy=Join-Path $root 'privado\evidence.tar'
 $r=Invoke-Remote (New-TandaArchiveCopyCode $root 10MB)
 Require ($r.code -eq 0 -and $r.out -ceq $expected) "El hash del archivo no coincide: $($r.out)"
 Require ((Get-FileHash -LiteralPath $copy -Algorithm SHA256).Hash.ToLowerInvariant() -ceq $expected) 'La copia de privado no es identica'
 Remove-Item -LiteralPath $copy
 $r=Invoke-Remote (New-TandaArchiveCopyCode $root 1000)
 Require ($r.code -ne 0 -and -not (Test-Path -LiteralPath $copy)) "El tope no se aplico antes de copiar: $($r.out)"
 Remove-Item -LiteralPath $tar
 New-RawLink $tar $secret
 $r=Invoke-Remote (New-TandaArchiveCopyCode $root 10MB)
 Require ($r.code -ne 0 -and -not (Test-Path -LiteralPath $copy)) "Se copio un archivo que es un enlace: $($r.out)"
 Remove-Item -LiteralPath $tar
 [IO.File]::WriteAllBytes((Join-Path $victimDir 'duro-origen.tar'),$bytes)
 $null=New-Item -ItemType HardLink -Path $tar -Target (Join-Path $victimDir 'duro-origen.tar')
 $r=Invoke-Remote (New-TandaArchiveCopyCode $root 10MB)
 Require ($r.code -ne 0 -and -not (Test-Path -LiteralPath $copy)) "Se copio un archivo con enlaces duros: $($r.out)"
 Remove-Item -LiteralPath $tar
 # privado sustituido por un enlace/junction: no se escribe en su destino (privado es de administradores, pero se comprueba igualmente)
 [IO.File]::WriteAllBytes($tar,$bytes)
 Remove-Item -LiteralPath (Join-Path $root 'privado') -Recurse -Force
 $null=New-Item -ItemType Junction -Path (Join-Path $root 'privado') -Target $victimDir
 $r=Invoke-Remote (New-TandaArchiveCopyCode $root 10MB)
 Require ($r.code -ne 0 -and -not (Test-Path -LiteralPath (Join-Path $victimDir 'evidence.tar'))) "La copia se escribio a traves de un junction: $($r.out)"
 (Get-Item -LiteralPath (Join-Path $root 'privado') -Force).Delete()

 # ================= NINGUN codigo elevado crea ni cambia nada bajo evidence/, diagnostico/ ni qa-core/ =================
 # Se ejecutan TODOS los constructores contra un trabajador hostil y se compara el contenido antes y despues (incluido el destino
 # de un junction puesto por el trabajador). El codigo anterior (Test-Path + Set-Content del ACK) escribia a traves de un junction.
 $root=New-Session 'sin-escritura'
 $null=New-Item -ItemType Directory (Join-Path $work 'objetivo-junction') -Force
 foreach($d in 'evidence','diagnostico','qa-core'){
  [IO.File]::WriteAllText((Join-Path $root "$d\propio.txt"),'x')
  New-RawLink (Join-Path $root "$d\colgante.json") (Join-Path $work 'objetivo-junction\creado-por-lo-elevado.json')
 }
 [IO.File]::WriteAllBytes((Join-Path $root 'diagnostico\evidence.tar'),$bytes)
 [IO.File]::WriteAllText((Join-Path $root 'diagnostico\evidence-tar.json'),'{}')
 $targets=@('evidence','diagnostico','qa-core')|ForEach-Object {Join-Path $root $_}
 $before=($targets|ForEach-Object {Get-Snapshot $_}) -join '#'
 $beforeTarget=Get-Snapshot (Join-Path $work 'objetivo-junction')
 foreach($code in (New-TandaMarkerCode $root),(New-TandaArchiveCopyCode $root 10MB),(New-TandaWorkerFileReadCode $root 'evidence' 'apagado.json' 4096),(New-TandaWorkerFileReadCode $root 'diagnostico' 'trabajador-error.json' 4096)){
  $null=Invoke-Remote $code
 }
 Require ((($targets|ForEach-Object {Get-Snapshot $_}) -join '#') -ceq $before) 'Un codigo elevado cambio algo bajo una carpeta del trabajador'
 Require ((Get-Snapshot (Join-Path $work 'objetivo-junction')) -ceq $beforeTarget) 'Un codigo elevado escribio a traves de un enlace del trabajador'
 # Control de la prueba: el codigo ANTERIOR del ACK (Test-Path + Set-Content bajo evidence/) escribia a traves de un junction.
 $junctionRoot=New-Session 'ack-anterior'
 Remove-Item -LiteralPath (Join-Path $junctionRoot 'evidence') -Recurse -Force
 $null=New-Item -ItemType Junction -Path (Join-Path $junctionRoot 'evidence') -Target $victimDir
 $slash=$junctionRoot.Replace('\','/')
 $old="if(Test-Path '$slash/evidence/copia-servidor.json'){throw 'ACK ya existe'};@{verified=`$true;hash_manifest='$('A'*64)';destination='x'}|ConvertTo-Json|Set-Content '$slash/evidence/copia-servidor.json' -Encoding utf8"
 $null=Invoke-Remote ("`$ErrorActionPreference='Stop'`n"+$old)
 Require (Test-Path -LiteralPath (Join-Path $victimDir 'copia-servidor.json')) 'Control de la prueba: el codigo ANTERIOR deberia escribir a traves del junction'
 Remove-Item -LiteralPath (Join-Path $victimDir 'copia-servidor.json')
 (Get-Item -LiteralPath (Join-Path $junctionRoot 'evidence') -Force).Delete()
 # El codigo de produccion ya no contiene ninguna escritura hacia el trabajador: ni el ACK ni un constructor que cree ficheros.
 Require ($null -eq (Get-Command New-TandaAckCode -ErrorAction SilentlyContinue)) 'Sigue existiendo un constructor del ACK en evidence/'

 # ================= apagado.json (lo escribe el trabajador; el servidor solo lo lee) =================
 $root=New-Session 'apagado'
 $read=New-TandaWorkerFileReadCode $root 'evidence' 'apagado.json' 4096
 $r=Invoke-Remote $read;Require ($r.code -eq 0 -and $r.out -ceq '') "Sin apagado.json no debe imprimir nada: $($r.out)"
 [IO.File]::WriteAllText((Join-Path $root 'evidence\apagado.json'),'{"accepted":true}')
 $r=Invoke-Remote $read;Require ($r.code -eq 0 -and $r.out -ceq '{"accepted":true}') "No se leyo apagado.json: $($r.out)"
 Remove-Item -LiteralPath (Join-Path $root 'evidence\apagado.json')
 New-RawLink (Join-Path $root 'evidence\apagado.json') $secret
 $r=Invoke-Remote $read;Require ($r.code -ne 0 -and $r.out -notmatch 'SECRETO-DEL-SISTEMA') "apagado.json enlazado filtro el contenido del destino: $($r.out)"
 Remove-Item -LiteralPath (Join-Path $root 'evidence\apagado.json')
 [IO.File]::WriteAllText((Join-Path $root 'evidence\apagado.json'),('x'*5000))
 $r=Invoke-Remote $read;Require ($r.code -ne 0 -and $r.out -notmatch 'x{50}') "Un apagado.json enorme debe rechazarse sin imprimirse: $($r.out)"
 $threw=$false;try{$null=New-TandaWorkerFileReadCode $root 'salida-elevada' 'x' 10}catch{$threw=$true}
 Require $threw 'Se acepto leer una carpeta que no es del trabajador'

 # ================= limpieza remota COMPLETA (Remove-TandaRemoteMeasurement) con la ruta C:/ real =================
 # Se captura el codigo que enviaria, se apunta C:\VantareQA a una carpeta temporal y se ejecuta con 5.1 (Get-ScheduledTask sin tareas).
 $script:captured=$null
 function Invoke-TandaSsh {param($Target,$Code,$Seconds,$Paso) $script:captured=$Code;''}
 $stamp='20261202T000000Z';$remoteSlash="C:/VantareQA/tanda-$stamp"
 Remove-TandaRemoteMeasurement $remoteSlash "Vantare-tanda-$stamp"
 Require ($script:captured -and $script:captured.Contains("C:\VantareQA\tanda-$stamp")) 'La limpieza no usa la ruta con barras invertidas'
 $fakeRoot=Join-Path $work 'VantareQA'
 function Invoke-Cleanup([string]$Case){
  $session=Join-Path $fakeRoot "tanda-$stamp"
  Remove-Item -LiteralPath $fakeRoot -Recurse -Force -ErrorAction SilentlyContinue
  foreach($d in 'measurement-qa','salida-elevada'){$null=New-Item -ItemType Directory (Join-Path $session $d) -Force}
  if($Case -ne 'sin-qa-core'){$null=New-Item -ItemType Directory (Join-Path $session 'qa-core')}
  switch($Case){
   'ocupada'{[IO.File]::WriteAllText((Join-Path $session 'qa-core\perfil.txt'),'x')}
   'enlace'{Remove-Item -LiteralPath (Join-Path $session 'qa-core') -Recurse -Force;New-RawLink (Join-Path $session 'qa-core') '\\127.0.0.1\C$' -Directory}
   'junction'{Remove-Item -LiteralPath (Join-Path $session 'qa-core') -Recurse -Force;$null=New-Item -ItemType Junction -Path (Join-Path $session 'qa-core') -Target $victimDir}
  }
  $text="`$ErrorActionPreference='Stop'`nfunction Get-ScheduledTask{param(`$TaskName,`$ErrorAction)}`n"+$script:captured.Replace('C:\VantareQA',$fakeRoot).Replace('C:/VantareQA',$fakeRoot.Replace('\','/'))
  $r=Invoke-Remote $text
  foreach($path in Get-ChildItem -LiteralPath $fakeRoot -Recurse -Force -Attributes ReparsePoint -ErrorAction SilentlyContinue){try{$path.Delete()}catch{}}
  $r
 }
 $r=Invoke-Cleanup 'vacia';Require ($r.code -eq 0) "La limpieza completa con qa-core vacia fallo: $($r.out)"
 $r=Invoke-Cleanup 'sin-qa-core';Require ($r.code -eq 0) "La limpieza completa sin qa-core debe tolerarse: $($r.out)"
 $r=Invoke-Cleanup 'ocupada';Require ($r.code -ne 0) 'La limpieza no aviso de qa-core ocupada'
 $r=Invoke-Cleanup 'enlace';Require ($r.code -ne 0 -and $r.seconds -lt 60) "qa-core como enlace a una ruta de red debe rechazarse sin esperas: $($r.out)"
 $r=Invoke-Cleanup 'junction';Require ($r.code -ne 0) "qa-core como junction debe rechazarse: $($r.out)"
 Require (@(Get-ChildItem -LiteralPath $victimDir -Force).Count -ge 1 -and (Test-Path -LiteralPath $secret)) 'La limpieza toco el destino del junction'

 "PASS: el codigo remoto elevado (5.1) solo LEE de carpetas del trabajador, sin seguir enlaces: marcador, archivo (un handle: tope, hash y copia a privado), apagado.json y qa-core; ningun codigo elevado crea ni cambia nada bajo evidence/diagnostico/qa-core (el codigo anterior escribia a traves de un junction); la limpieza completa con la ruta C:/ real y sin qa-core funciona; rutas de red rechazadas sin esperas"
}finally{
 foreach($path in Get-ChildItem -LiteralPath $work -Recurse -Force -Attributes ReparsePoint -ErrorAction SilentlyContinue){try{$path.Delete()}catch{}}
 Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
}
