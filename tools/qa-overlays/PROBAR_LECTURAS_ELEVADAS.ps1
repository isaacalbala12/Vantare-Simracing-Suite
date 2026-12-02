# Lecturas y escrituras ELEVADAS de ficheros del trabajador (ISA-2365, revision Opus P1/P2/P3). El codigo remoto REAL que genera el
# servidor se ejecuta aqui con Windows PowerShell 5.1 sobre una sesion de prueba en una carpeta temporal con un "trabajador"
# hostil (enlaces simbolicos, colgantes, de red, junctions, enlaces duros). Ningun PC remoto, ningun SSH.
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
 foreach($d in 'evidence','diagnostico','salida-elevada'){$null=New-Item -ItemType Directory (Join-Path $root $d) -Force}
 $root
}
try{
 $victimDir=Join-Path $work 'victima';$null=New-Item -ItemType Directory $victimDir
 $secret=Join-Path $victimDir 'secreto.txt';[IO.File]::WriteAllText($secret,'SECRETO-DEL-SISTEMA')

 # El codigo remoto es ASCII y compila: lo exige el arranque verificado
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
 $r=Invoke-Remote $code;Require ($r.code -ne 0 -and $r.out -match 'enlace') "Un marcador que es un enlace debe rechazarse: $($r.out)"
 # diagnostico sustituido por un enlace a una ruta de red: se rechaza SIN seguirlo (sin trafico SMB ni esperas)
 Remove-Item -LiteralPath (Join-Path $root 'diagnostico') -Recurse -Force
 New-RawLink (Join-Path $root 'diagnostico') '\\127.0.0.1\C$' -Directory
 $r=Invoke-Remote $code;Require ($r.code -ne 0 -and $r.out -match 'enlace en la ruta' -and $r.seconds -lt 60) "diagnostico enlazado a una ruta de red debe rechazarse: $($r.out)"
 (Get-Item -LiteralPath (Join-Path $root 'diagnostico') -Force).Delete()
 $null=New-Item -ItemType Junction -Path (Join-Path $root 'diagnostico') -Target $victimDir
 $r=Invoke-Remote $code;Require ($r.code -ne 0 -and $r.out -match 'enlace en la ruta') "diagnostico como junction debe rechazarse: $($r.out)"
 (Get-Item -LiteralPath (Join-Path $root 'diagnostico') -Force).Delete()

 # ================= evidence.tar: un handle para tamano, hash y copia =================
 $root=New-Session 'tar'
 $bytes=New-Object byte[] 200000;(New-Object Random 11).NextBytes($bytes)
 $tar=Join-Path $root 'diagnostico\evidence.tar';[IO.File]::WriteAllBytes($tar,$bytes)
 $expected=(Get-FileHash -LiteralPath $tar -Algorithm SHA256).Hash.ToLowerInvariant()
 $copy=Join-Path $root 'salida-elevada\evidence.tar'
 $r=Invoke-Remote (New-TandaArchiveCopyCode $root 10MB)
 Require ($r.code -eq 0 -and $r.out -ceq $expected) "El hash del archivo no coincide: $($r.out)"
 Require ((Get-FileHash -LiteralPath $copy -Algorithm SHA256).Hash.ToLowerInvariant() -ceq $expected) 'La copia de salida-elevada no es identica'
 Remove-Item -LiteralPath $copy
 $r=Invoke-Remote (New-TandaArchiveCopyCode $root 1000)
 Require ($r.code -ne 0 -and $r.out -match 'excede el tope' -and -not (Test-Path -LiteralPath $copy)) "El tope no se aplico antes de copiar: $($r.out)"
 # archivo que es un enlace simbolico al secreto (o a un fichero que no deberia copiarse): no se copia
 Remove-Item -LiteralPath $tar
 New-RawLink $tar $secret
 $r=Invoke-Remote (New-TandaArchiveCopyCode $root 10MB)
 Require ($r.code -ne 0 -and $r.out -match 'enlace' -and -not (Test-Path -LiteralPath $copy)) "Se copio un archivo que es un enlace: $($r.out)"
 Remove-Item -LiteralPath $tar
 # enlace duro (el fichero real tiene dos nombres)
 [IO.File]::WriteAllBytes((Join-Path $victimDir 'duro-origen.tar'),$bytes)
 $null=New-Item -ItemType HardLink -Path $tar -Target (Join-Path $victimDir 'duro-origen.tar')
 $r=Invoke-Remote (New-TandaArchiveCopyCode $root 10MB)
 Require ($r.code -ne 0 -and $r.out -match 'enlaces duros' -and -not (Test-Path -LiteralPath $copy)) "Se copio un archivo con enlaces duros: $($r.out)"
 Remove-Item -LiteralPath $tar

 # ================= ACK copia-servidor.json: nunca sobre un enlace =================
 $root=New-Session 'ack'
 $hash='A'*64;$dest='D:\VantareServer\evidence\x'
 $ackFile=Join-Path $root 'evidence\copia-servidor.json'
 $r=Invoke-Remote (New-TandaAckCode $root $hash $dest)
 Require ($r.code -eq 0 -and (Test-Path -LiteralPath $ackFile)) "No se escribio el ACK: $($r.out)"
 $ack=Get-Content -LiteralPath $ackFile -Raw|ConvertFrom-Json
 Require ($ack.verified -eq $true -and $ack.hash_manifest -ceq $hash -and $ack.destination -ceq $dest) 'El ACK no tiene el contenido esperado'
 $r=Invoke-Remote (New-TandaAckCode $root $hash $dest);Require ($r.code -ne 0 -and $r.out -match 'ACK ya existe') 'Un segundo ACK deberia rechazarse'
 # enlace colgante: ni el codigo nuevo escribe a su destino
 Remove-Item -LiteralPath $ackFile
 $target=Join-Path $victimDir 'escrito-por-el-servidor.json'
 New-RawLink $ackFile $target
 $r=Invoke-Remote (New-TandaAckCode $root $hash $dest)
 Require ($r.code -ne 0 -and -not (Test-Path -LiteralPath $target)) "El ACK nuevo escribio a traves de un enlace colgante: $($r.out)"
 (Get-Item -LiteralPath $ackFile -Force).Delete()
 # evidence sustituido por un junction a otra carpeta: el codigo ANTERIOR (Test-Path + Set-Content) escribia en el destino del junction
 Remove-Item -LiteralPath (Join-Path $root 'evidence') -Recurse -Force
 $null=New-Item -ItemType Junction -Path (Join-Path $root 'evidence') -Target $victimDir
 $slash=$root.Replace('\','/')
 $old="if(Test-Path '$slash/evidence/copia-servidor.json'){throw 'ACK ya existe'};@{verified=`$true;hash_manifest='$hash';destination='$dest'}|ConvertTo-Json|Set-Content '$slash/evidence/copia-servidor.json' -Encoding utf8"
 $r=Invoke-Remote ("`$ErrorActionPreference='Stop'`n"+$old)
 Require (Test-Path -LiteralPath (Join-Path $victimDir 'copia-servidor.json')) 'Control de la prueba: el codigo ANTERIOR deberia escribir a traves del junction'
 Remove-Item -LiteralPath (Join-Path $victimDir 'copia-servidor.json')
 $r=Invoke-Remote (New-TandaAckCode $root $hash $dest)
 Require ($r.code -ne 0 -and -not (Test-Path -LiteralPath (Join-Path $victimDir 'copia-servidor.json'))) "El ACK se escribio a traves de un junction: $($r.out)"
 (Get-Item -LiteralPath (Join-Path $root 'evidence') -Force).Delete()

 # ================= apagado.json (lo escribe el trabajador; el servidor lo lee) =================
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
 $r=Invoke-Remote $read;Require ($r.code -ne 0 -and $r.out -match 'mayor que 4096') "Un apagado.json enorme debe rechazarse: $($r.out)"
 # carpetas que NO son del trabajador no se aceptan
 $threw=$false;try{$null=New-TandaWorkerFileReadCode $root 'salida-elevada' 'x' 10}catch{$threw=$true}
 Require $threw 'Se acepto leer una carpeta que no es del trabajador'

 # ================= limpieza elevada: qa-core del trabajador =================
 $session=New-Session 'limpieza'
 $null=New-Item -ItemType Directory (Join-Path $session 'qa-core'),(Join-Path $session 'measurement-qa')
 # Igual que Remove-TandaRemoteMeasurement: el cuerpo de la funcion se envia como bloque y se invoca con la sesion.
 $cleanupCode="`$ErrorActionPreference='Stop'`n"+(New-TandaFsPrelude)+"& { "+((Get-Command Clear-TandaMeasurementFiles -CommandType Function).ScriptBlock.ToString())+" } '$session'"
 $r=Invoke-Remote $cleanupCode;Require ($r.code -eq 0) "La limpieza con qa-core vacia fallo: $($r.out)"
 [IO.File]::WriteAllText((Join-Path $session 'qa-core\perfil.txt'),'x')
 $r=Invoke-Remote $cleanupCode;Require ($r.code -ne 0 -and $r.out -match 'qa-core sigue con el perfil') "qa-core ocupada deberia avisar: $($r.out)"
 Remove-Item -LiteralPath (Join-Path $session 'qa-core') -Recurse -Force
 New-RawLink (Join-Path $session 'qa-core') '\\127.0.0.1\C$' -Directory
 $r=Invoke-Remote $cleanupCode;Require ($r.code -ne 0 -and $r.out -match 'enlace' -and $r.seconds -lt 60) "qa-core como enlace a una ruta de red debe rechazarse: $($r.out)"
 (Get-Item -LiteralPath (Join-Path $session 'qa-core') -Force).Delete()

 "PASS: el codigo remoto elevado (5.1) fija la cadena sin seguir enlaces: marcador, archivo (un handle: tope, hash y copia), ACK (nunca sobre un enlace, colgante ni junction: el codigo anterior escribia a traves del junction), apagado.json y qa-core; rutas de red rechazadas sin esperas"
}finally{
 foreach($path in Get-ChildItem -LiteralPath $work -Recurse -Force -Attributes ReparsePoint -ErrorAction SilentlyContinue){try{$path.Delete()}catch{}}
 Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
}
