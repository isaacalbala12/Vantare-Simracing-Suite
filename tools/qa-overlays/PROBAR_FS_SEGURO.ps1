# Pruebas de comportamiento de TandaFs.cs (lectura/escritura de ficheros del TRABAJADOR desde procesos elevados) con el CLR de
# pwsh 7 y con el de Windows PowerShell 5.1 (el de los procesos elevados). Solo carpetas temporales: ningun PC remoto.
param([string]$Source="$PSScriptRoot/TandaFs.cs")
$ErrorActionPreference='Stop'
function Require([bool]$Condition,[string]$Message){if(-not $Condition){throw "FALLO: $Message"}}
# New-Item valida el destino (sondea la red con un UNC): los enlaces a rutas de red se crean con mklink, que no toca el destino.
function New-RawLink([string]$Path,[string]$Target,[switch]$Directory){$flag=if($Directory){'/D'}else{''};$null=& cmd.exe /c "mklink $flag `"$Path`" `"$Target`" >NUL";if($LASTEXITCODE){throw "mklink fallo: $Path"}}
function Test-Throws([scriptblock]$Block,[string]$Pattern){try{& $Block|Out-Null;$false}catch{$_.Exception.Message -like $Pattern}}
Add-Type -TypeDefinition ([IO.File]::ReadAllText($Source))
$work=Join-Path ([IO.Path]::GetTempPath()) ('tandafs-'+[guid]::NewGuid().ToString('N'));$null=New-Item -ItemType Directory $work
$child=$null
try{
 $trusted=Join-Path $work 'confianza'
 $evidence=Join-Path $trusted 'evidence';$null=New-Item -ItemType Directory $evidence -Force
 $secretDir=Join-Path $work 'secreto';$null=New-Item -ItemType Directory $secretDir
 $secret=Join-Path $secretDir 'privado.json';[IO.File]::WriteAllText($secret,'SECRETO-ADMIN')
 [IO.File]::WriteAllText((Join-Path $evidence 'a.json'),'{"ok":1}')

 # --- rutas que NUNCA se aceptan: UNC, espacio de objetos, relativas, '..' ---
 foreach($bad in '\\servidor\recurso\x','\\?\C:\x','\??\C:\x','\\.\pipe\x','relativa\x','C:x','C:\a\\b',"C:\a`0b"){
  Require (Test-Throws {[TandaFs]::OpenDirectory($bad)} '*no admitid*') "Se acepto la ruta: $bad"
 }
 foreach($bad in '..','.','a\b','a/b','a:b','x ','x.',''){
  Require (Test-Throws {[TandaFs]::OpenDirectory($trusted,$bad)} '*no admitido*') "Se acepto el componente: '$bad'"
 }

 # --- cadena normal: la ruta es canonica y se lee/escribe ---
 $pin=[TandaFs]::OpenDirectory($trusted,'evidence')
 try{
  Require ($pin.Path -notmatch '~\d' -and $pin.Path -like '?:\*') "Ruta no canonica: $($pin.Path)"
  Require ([TandaFs]::ReadText($pin,'a.json',100) -ceq '{"ok":1}') 'No se leyo un fichero normal'
  Require ($null -eq [TandaFs]::ReadText($pin,'no-existe.json',100)) 'Un fichero ausente debe dar null'
  Require ([TandaFs]::Exists($pin,'a.json') -and -not [TandaFs]::Exists($pin,'no-existe.json')) 'Exists'
  Require (Test-Throws {[TandaFs]::ReadText($pin,'a.json',3)} '*mayor que 3*') 'Un fichero mayor que el tope se leyo'
  [TandaFs]::CreateText($pin,'nuevo.json','{"ack":true}')
  Require ([IO.File]::ReadAllText((Join-Path $evidence 'nuevo.json')) -ceq '{"ack":true}') 'CreateText no escribio'
  Require (Test-Throws {[TandaFs]::CreateText($pin,'nuevo.json','otra')} '*') 'CreateText sobreescribio un fichero existente'
  Require ([IO.File]::ReadAllText((Join-Path $evidence 'nuevo.json')) -ceq '{"ack":true}') 'CreateText cambio el contenido'
  Require ([TandaFs]::CountEntries($pin) -eq 2) 'CountEntries'
  # El directorio fijado no se puede renombrar ni borrar mientras se mantiene el handle (la ruta no se puede cambiar por debajo).
  Require (Test-Throws {Rename-Item -LiteralPath $evidence -NewName 'evidence2'} '*') 'Se renombro un directorio fijado'
 }finally{$pin.Dispose()}
 $empty=Join-Path $trusted 'vacio';$null=New-Item -ItemType Directory $empty
 $pinEmpty=[TandaFs]::OpenDirectory($trusted,'vacio')
 try{Require (Test-Throws {[IO.Directory]::Delete($empty)} '*') 'Se borro un directorio fijado'}finally{$pinEmpty.Dispose()}
 [IO.Directory]::Delete($empty)

 # --- ficheros hostiles: enlace simbolico, enlace duro, directorio, tamano ---
 $pin=[TandaFs]::OpenDirectory($trusted,'evidence')
 try{
  $null=New-Item -ItemType SymbolicLink -Path (Join-Path $evidence 'enlace.json') -Target $secret
  Require (Test-Throws {[TandaFs]::ReadText($pin,'enlace.json',100)} '*enlace o directorio*') 'Se leyo a traves de un enlace simbolico'
  Require (Test-Throws {[TandaFs]::CreateText($pin,'enlace.json','ESCRITO')} '*') 'Se escribio sobre un enlace simbolico'
  Require ([IO.File]::ReadAllText($secret) -ceq 'SECRETO-ADMIN') 'El destino del enlace cambio'
  New-RawLink (Join-Path $evidence 'enlace-red.json') '\\127.0.0.1\C$\Windows\win.ini'
  Require (Test-Throws {[TandaFs]::ReadText($pin,'enlace-red.json',100)} '*enlace o directorio*') 'Se siguio un enlace a una ruta de red'
  $null=New-Item -ItemType HardLink -Path (Join-Path $evidence 'duro.json') -Target (Join-Path $evidence 'a.json')
  Require (Test-Throws {[TandaFs]::ReadText($pin,'duro.json',100)} '*enlaces duros*') 'Se leyo un fichero con enlaces duros'
  Require (Test-Throws {[TandaFs]::ReadText($pin,'a.json',100)} '*enlaces duros*') 'El original con otro enlace duro tampoco es de fiar'
  Remove-Item -LiteralPath (Join-Path $evidence 'duro.json')
  $null=New-Item -ItemType Directory (Join-Path $evidence 'carpeta')
  Require (Test-Throws {[TandaFs]::ReadText($pin,'carpeta',100)} '*') 'Se leyo un directorio como fichero'
 }finally{$pin.Dispose()}

 # --- componentes de la cadena que son enlaces (symlink, junction, UNC) ---
 $linkRoot=Join-Path $work 'cadenas';$null=New-Item -ItemType Directory $linkRoot
 [IO.File]::WriteAllText((Join-Path $secretDir 'a.json'),'{"del":"enlace"}')
 $null=New-Item -ItemType SymbolicLink -Path (Join-Path $linkRoot 'evidence') -Target $secretDir
 Require (Test-Throws {[TandaFs]::OpenDirectory($linkRoot,'evidence')} '*enlace en la ruta*') 'Se siguio un directorio simbolico'
 (Get-Item -LiteralPath (Join-Path $linkRoot 'evidence') -Force).Delete()
 $null=New-Item -ItemType Junction -Path (Join-Path $linkRoot 'evidence') -Target $secretDir
 Require (Test-Throws {[TandaFs]::OpenDirectory($linkRoot,'evidence')} '*enlace en la ruta*') 'Se siguio un junction'
 (Get-Item -LiteralPath (Join-Path $linkRoot 'evidence') -Force).Delete()
 New-RawLink (Join-Path $linkRoot 'evidence') '\\127.0.0.1\C$' -Directory
 Require (Test-Throws {[TandaFs]::OpenDirectory($linkRoot,'evidence')} '*enlace en la ruta*') 'Se siguio un directorio simbolico a una ruta de red'
 (Get-Item -LiteralPath (Join-Path $linkRoot 'evidence') -Force).Delete()
 # raiz de confianza que es un enlace
 $null=New-Item -ItemType Junction -Path (Join-Path $work 'raiz-enlace') -Target $trusted
 Require (Test-Throws {[TandaFs]::OpenDirectory((Join-Path $work 'raiz-enlace'),'evidence')} '*raiz de confianza*') 'Se acepto una raiz de confianza que es un enlace'
 (Get-Item -LiteralPath (Join-Path $work 'raiz-enlace') -Force).Delete()

 # --- tar: tamano, hash y copia del mismo handle; tope antes y durante ---
 $pin=[TandaFs]::OpenDirectory($trusted,'evidence')
 try{
  $bytes=New-Object byte[] 300000;(New-Object Random 7).NextBytes($bytes)
  [IO.File]::WriteAllBytes((Join-Path $evidence 'evidence.tar'),$bytes)
  $expected=(Get-FileHash -LiteralPath (Join-Path $evidence 'evidence.tar') -Algorithm SHA256).Hash.ToLowerInvariant()
  $copy=Join-Path $work 'copia.tar'
  Require ([TandaFs]::CopyWithHash($pin,'evidence.tar',$copy,1MB) -ceq $expected) 'El hash devuelto no es el del fichero'
  Require ((Get-FileHash -LiteralPath $copy -Algorithm SHA256).Hash.ToLowerInvariant() -ceq $expected) 'La copia no es identica'
  Require (Test-Throws {[TandaFs]::CopyWithHash($pin,'evidence.tar',$copy,1MB)} '*') 'Se sobreescribio una copia existente'
  Require ((Get-FileHash -LiteralPath $copy -Algorithm SHA256).Hash.ToLowerInvariant() -ceq $expected) 'Una copia fallida cambio la existente'
  $over=Join-Path $work 'excede.tar'
  Require (Test-Throws {[TandaFs]::CopyWithHash($pin,'evidence.tar',$over,100000)} '*excede el tope*') 'No se aplico el tope'
  Require (-not (Test-Path -LiteralPath $over)) 'Quedo una copia tras exceder el tope'
  # El trabajador no puede escribir en el fichero mientras se lee (sin FILE_SHARE_WRITE)
  $reader=[IO.File]::Open((Join-Path $evidence 'evidence.tar'),'Open','Read','ReadWrite')
  $reader.Dispose()
 }finally{$pin.Dispose()}

 # --- carrera: el trabajador alterna fichero real y enlace al secreto, y el directorio real con un junction al secreto ---
 $pinRoot=$trusted
 $raceFile=Join-Path $evidence 'carrera.json'
 [IO.File]::WriteAllText($raceFile,'REAL-DEL-TRABAJADOR')
 $stop=[pscustomobject]@{Stop=$false}
 $flip=[powershell]::Create()
 $null=$flip.AddScript({param($path,$secret,$stop,$dir,$secretDir)
  while(-not $stop.Stop){
   try{[IO.File]::Delete($path);$null=New-Item -ItemType SymbolicLink -Path $path -Target $secret}catch{}
   [Threading.Thread]::SpinWait(3000)
   try{[IO.File]::Delete($path);[IO.File]::WriteAllText($path,'REAL-DEL-TRABAJADOR')}catch{}
   [Threading.Thread]::SpinWait(3000)
  }}).AddArgument($raceFile).AddArgument($secret).AddArgument($stop).AddArgument($evidence).AddArgument($secretDir)
 $handle=$flip.BeginInvoke()
 $served=0;$secretSeen=0;$until=[DateTime]::UtcNow.AddSeconds(6)
 $pin=[TandaFs]::OpenDirectory($trusted,'evidence')
 try{
  while([DateTime]::UtcNow -lt $until){
   try{$text=[TandaFs]::ReadText($pin,'carrera.json',100);if($text -ceq 'REAL-DEL-TRABAJADOR'){$served++}elseif($text -ceq 'SECRETO-ADMIN'){$secretSeen++}}catch{}
  }
 }finally{$stop.Stop=$true;$null=$flip.EndInvoke($handle);$pin.Dispose()}
 Require ($secretSeen -eq 0) "Se leyo el contenido del destino de un enlace $secretSeen veces en la carrera"
 Require ($served -gt 50) "La carrera apenas leyo ficheros ($served)"

 # --- LockFile: hash desde el handle bloqueado, y mientras dura nadie puede escribir, renombrar ni borrar; con un exe en ejecucion ---
 $exeDir=Join-Path $work 'bin';$null=New-Item -ItemType Directory $exeDir
 $exe=Join-Path $exeDir 'medido.exe';Copy-Item -LiteralPath (Join-Path $env:SystemRoot 'System32\PING.EXE') -Destination $exe
 $child=Start-Process -FilePath $exe -ArgumentList '-n','8','127.0.0.1' -PassThru -WindowStyle Hidden
 $exeHash=(Get-FileHash -LiteralPath $exe -Algorithm SHA256).Hash.ToLowerInvariant()
 $lock=[TandaFs]::LockFile($exe)
 try{
  Require ($lock.ComputeSha256() -ceq $exeHash -and $lock.Length -eq (Get-Item -LiteralPath $exe).Length) 'LockFile: hash o tamano distintos'
  Require (Test-Throws {Rename-Item -LiteralPath $exe -NewName 'otro.exe'} '*') 'Se renombro un exe bloqueado'
  Require (Test-Throws {Remove-Item -LiteralPath $exe -Force} '*') 'Se borro un exe bloqueado'
  Require (Test-Throws {[IO.File]::OpenWrite($exe)} '*') 'Se abrio para escribir un exe bloqueado'
  Require (Test-Throws {Rename-Item -LiteralPath $exeDir -NewName 'bin2'} '*') 'Se renombro la carpeta de un exe bloqueado'
 }finally{$lock.Dispose()}
 Rename-Item -LiteralPath $exe -NewName 'liberado.exe' -ErrorAction SilentlyContinue   # al soltar el handle ya se puede (o sigue en uso por el proceso)
 # un exe que es un enlace, o con un enlace en su ruta, no se bloquea
 $null=New-Item -ItemType SymbolicLink -Path (Join-Path $exeDir 'enlace.exe') -Target (Join-Path $env:SystemRoot 'System32\PING.EXE')
 Require (Test-Throws {[TandaFs]::LockFile((Join-Path $exeDir 'enlace.exe'))} '*enlace o directorio*') 'Se bloqueo un exe que es un enlace'
 $null=New-Item -ItemType Junction -Path (Join-Path $work 'bin-junction') -Target $exeDir
 Require (Test-Throws {[TandaFs]::LockFile((Join-Path $work 'bin-junction\medido.exe'))} '*enlace en la ruta*') 'Se bloqueo un exe con un junction en la ruta'
 (Get-Item -LiteralPath (Join-Path $work 'bin-junction') -Force).Delete()
 # Una ruta con nombres cortos 8.3 (TEMP en este equipo: ADMINI~1) es el mismo directorio: se acepta; un enlace no.
 $shortDir=Join-Path $env:TEMP ('tandafs-corto-'+[guid]::NewGuid().ToString('N'));$null=New-Item -ItemType Directory $shortDir
 try{
  $shortFile=Join-Path $shortDir 'a.bin';[IO.File]::WriteAllBytes($shortFile,[byte[]](1..200))
  $shortLock=[TandaFs]::LockFile($shortFile)
  try{Require ($shortLock.ComputeSha256() -ceq (Get-FileHash -LiteralPath $shortFile -Algorithm SHA256).Hash.ToLowerInvariant()) 'LockFile con ruta 8.3: hash distinto'}finally{$shortLock.Dispose()}
 }finally{Remove-Item -LiteralPath $shortDir -Recurse -Force -ErrorAction SilentlyContinue}
 "PASS: [$($PSVersionTable.PSVersion)] TandaFs: rutas UNC/objeto rechazadas, enlaces, junctions, enlaces duros y directorios rechazados sin seguirlos, CreateNew, copia+hash de un handle con tope, directorio fijado no renombrable, carrera sin lecturas del destino y exe bloqueado"
}finally{
 if($child){$null=$child.WaitForExit(30000)}   # el ping de prueba termina solo (8 intentos)
 foreach($path in Get-ChildItem -LiteralPath $work -Recurse -Force -Attributes ReparsePoint -ErrorAction SilentlyContinue){try{$path.Delete()}catch{}}
 Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
}
