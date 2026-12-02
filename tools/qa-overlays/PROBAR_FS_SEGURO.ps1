# Pruebas de comportamiento de TandaFs.cs (lectura de ficheros del TRABAJADOR desde procesos elevados) con el CLR de pwsh 7 y con el de
# Windows PowerShell 5.1 (el de los procesos elevados). Solo carpetas temporales: ningun PC remoto. Las comprobaciones son por el TIPO
# de error (TandaFsException.Kind) y por efectos, no por el texto de los mensajes.
param([string]$Source="$PSScriptRoot/TandaFs.cs",[int]$RaceSeconds=6)
$ErrorActionPreference='Stop'
function Require([bool]$Condition,[string]$Message){if(-not $Condition){throw "FALLO: $Message"}}
# New-Item valida el destino (sondea la red con un UNC): los enlaces a rutas de red se crean con mklink, que no toca el destino.
function New-RawLink([string]$Path,[string]$Target,[switch]$Directory){$flag=if($Directory){'/D'}else{''};$null=& cmd.exe /c "mklink $flag `"$Path`" `"$Target`" >NUL";if($LASTEXITCODE){throw "mklink fallo: $Path"}}
# Tipo del error de TandaFs que lanza el bloque (0 otro, 1 no existe, 2 demasiado grande, 3 enlace/ruta); -1 si no lanza.
function Get-FsKind([scriptblock]$Block){
 try{$null=& $Block;-1}catch{$e=$_.Exception;while($e){if($e.GetType().Name -ceq 'TandaFsException'){return [int]$e.Kind};$e=$e.InnerException};99}
}
Add-Type -TypeDefinition ([IO.File]::ReadAllText($Source))
# Convierte EN SITIO una carpeta vacia en junction y la restituye (FSCTL_SET/DELETE_REPARSE_POINT): no renombra ni borra la carpeta.
Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
using System.Text;
using Microsoft.Win32.SafeHandles;
public static class TandaTestJunction {
    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    static extern SafeFileHandle CreateFileW(string name, uint access, uint share, IntPtr security, uint disposition, uint flags, IntPtr template);
    [DllImport("kernel32.dll", SetLastError = true)]
    static extern bool DeviceIoControl(SafeFileHandle handle, uint code, byte[] input, int inputLength, byte[] output, int outputLength, out int returned, IntPtr overlapped);
    public static bool Set(string directory, string target) {
        using (SafeFileHandle h = CreateFileW(directory, 0x40000000u, 7, IntPtr.Zero, 3, 0x02200000u, IntPtr.Zero)) {
            if (h.IsInvalid) return false;
            string substitute = @"\??\" + target; byte[] sub = Encoding.Unicode.GetBytes(substitute), print = Encoding.Unicode.GetBytes(target);
            int pathLength = sub.Length + 2 + print.Length + 2;
            byte[] data = new byte[8 + 8 + pathLength];
            BitConverter.GetBytes(0xA0000003u).CopyTo(data, 0);
            BitConverter.GetBytes((ushort)(8 + pathLength)).CopyTo(data, 4);
            BitConverter.GetBytes((ushort)0).CopyTo(data, 8);
            BitConverter.GetBytes((ushort)sub.Length).CopyTo(data, 10);
            BitConverter.GetBytes((ushort)(sub.Length + 2)).CopyTo(data, 12);
            BitConverter.GetBytes((ushort)print.Length).CopyTo(data, 14);
            sub.CopyTo(data, 16); print.CopyTo(data, 16 + sub.Length + 2);
            int returned;
            return DeviceIoControl(h, 0x000900A4u, data, data.Length, null, 0, out returned, IntPtr.Zero);
        }
    }
    public static bool Clear(string directory) {
        using (SafeFileHandle h = CreateFileW(directory, 0x40000000u, 7, IntPtr.Zero, 3, 0x02200000u, IntPtr.Zero)) {
            if (h.IsInvalid) return false;
            byte[] data = new byte[24]; BitConverter.GetBytes(0xA0000003u).CopyTo(data, 0);
            int returned;
            return DeviceIoControl(h, 0x000900ACu, data, 24, null, 0, out returned, IntPtr.Zero);
        }
    }
}
'@
$work=Join-Path ([IO.Path]::GetTempPath()) ('tandafs-'+[guid]::NewGuid().ToString('N'));$null=New-Item -ItemType Directory $work
$child=$null
try{
 $trusted=Join-Path $work 'confianza'
 $evidence=Join-Path $trusted 'evidence';$null=New-Item -ItemType Directory $evidence -Force
 $secretDir=Join-Path $work 'secreto';$null=New-Item -ItemType Directory $secretDir
 $secret=Join-Path $secretDir 'privado.json';[IO.File]::WriteAllText($secret,'SECRETO-ADMIN')
 [IO.File]::WriteAllText((Join-Path $evidence 'a.json'),'{"ok":1}')

 # --- rutas que NUNCA se aceptan: UNC, espacio de objetos, relativas, '..' (tipo Link) ---
 foreach($bad in '\\servidor\recurso\x','\\?\C:\x','\??\C:\x','\\.\pipe\x','relativa\x','C:x','C:\a\\b',"C:\a`0b"){
  Require ((Get-FsKind {[TandaFs]::OpenDirectory($bad)}) -eq 3) "Se acepto la ruta: $bad"
 }
 foreach($bad in '..','.','a\b','a/b','a:b','x ','x.',''){
  Require ((Get-FsKind {[TandaFs]::OpenDirectory($trusted,$bad)}) -eq 3) "Se acepto el componente: '$bad'"
 }
 Require ((Get-FsKind {[TandaFs]::OpenDirectory((Join-Path $work 'no-existe'))}) -eq 1) 'Una raiz ausente deberia ser NotFound'

 # --- cadena normal: se lee, se cuenta, el directorio fijado no se renombra ni se borra ---
 $pin=[TandaFs]::OpenDirectory($trusted,'evidence')
 try{
  Require ([TandaFs]::ReadText($pin,'a.json',100) -ceq '{"ok":1}') 'No se leyo un fichero normal'
  Require ($null -eq [TandaFs]::ReadText($pin,'no-existe.json',100)) 'Un fichero ausente debe dar null'
  Require ([TandaFs]::Exists($pin,'a.json') -and -not [TandaFs]::Exists($pin,'no-existe.json')) 'Exists'
  Require ((Get-FsKind {[TandaFs]::ReadText($pin,'a.json',3)}) -eq 2) 'Un fichero mayor que el tope debe ser TooLarge'
  Require ([TandaFs]::CountEntries($pin) -eq 1) 'CountEntries'
  Require ((Get-FsKind {Rename-Item -LiteralPath $evidence -NewName 'evidence2'}) -ne -1) 'Se renombro un directorio fijado'
 }finally{$pin.Dispose()}
 $empty=Join-Path $trusted 'vacio';$null=New-Item -ItemType Directory $empty
 $pinEmpty=[TandaFs]::OpenDirectory($trusted,'vacio')
 try{Require ((Get-FsKind {[IO.Directory]::Delete($empty)}) -ne -1) 'Se borro un directorio fijado';Require ([TandaFs]::CountEntries($pinEmpty) -eq 0) 'CountEntries de un directorio vacio'}finally{$pinEmpty.Dispose()}
 [IO.Directory]::Delete($empty)

 # --- ficheros hostiles: enlace simbolico, colgante, de red, enlace duro, directorio ---
 $pin=[TandaFs]::OpenDirectory($trusted,'evidence')
 try{
  $null=New-Item -ItemType SymbolicLink -Path (Join-Path $evidence 'enlace.json') -Target $secret
  Require ((Get-FsKind {[TandaFs]::ReadText($pin,'enlace.json',100)}) -eq 3) 'Se leyo a traves de un enlace simbolico'
  Require ((Get-FsKind {[TandaFs]::Exists($pin,'enlace.json')}) -eq 3) 'Exists siguio un enlace simbolico'
  New-RawLink (Join-Path $evidence 'colgante.json') (Join-Path $secretDir 'no-existe.json')
  Require ((Get-FsKind {[TandaFs]::ReadText($pin,'colgante.json',100)}) -eq 3) 'Se siguio un enlace colgante'
  New-RawLink (Join-Path $evidence 'enlace-red.json') '\\127.0.0.1\C$\Windows\win.ini'
  Require ((Get-FsKind {[TandaFs]::ReadText($pin,'enlace-red.json',100)}) -eq 3) 'Se siguio un enlace a una ruta de red'
  $null=New-Item -ItemType HardLink -Path (Join-Path $evidence 'duro.json') -Target (Join-Path $evidence 'a.json')
  Require ((Get-FsKind {[TandaFs]::ReadText($pin,'duro.json',100)}) -eq 3) 'Se leyo un fichero con enlaces duros'
  Require ((Get-FsKind {[TandaFs]::ReadText($pin,'a.json',100)}) -eq 3) 'El original con otro enlace duro tampoco es de fiar'
  Remove-Item -LiteralPath (Join-Path $evidence 'duro.json')
  $null=New-Item -ItemType Directory (Join-Path $evidence 'carpeta')
  Require ((Get-FsKind {[TandaFs]::ReadText($pin,'carpeta',100)}) -ne -1) 'Se leyo un directorio como fichero'
 }finally{$pin.Dispose()}

 # --- componentes de la cadena que son enlaces (simbolico, junction, ruta de red) ---
 $linkRoot=Join-Path $work 'cadenas';$null=New-Item -ItemType Directory $linkRoot
 $null=New-Item -ItemType SymbolicLink -Path (Join-Path $linkRoot 'evidence') -Target $secretDir
 Require ((Get-FsKind {[TandaFs]::OpenDirectory($linkRoot,'evidence')}) -eq 3) 'Se siguio un directorio simbolico'
 (Get-Item -LiteralPath (Join-Path $linkRoot 'evidence') -Force).Delete()
 $null=New-Item -ItemType Junction -Path (Join-Path $linkRoot 'evidence') -Target $secretDir
 Require ((Get-FsKind {[TandaFs]::OpenDirectory($linkRoot,'evidence')}) -eq 3) 'Se siguio un junction'
 (Get-Item -LiteralPath (Join-Path $linkRoot 'evidence') -Force).Delete()
 New-RawLink (Join-Path $linkRoot 'evidence') '\\127.0.0.1\C$' -Directory
 Require ((Get-FsKind {[TandaFs]::OpenDirectory($linkRoot,'evidence')}) -eq 3) 'Se siguio un directorio simbolico a una ruta de red'
 (Get-Item -LiteralPath (Join-Path $linkRoot 'evidence') -Force).Delete()
 $null=New-Item -ItemType Junction -Path (Join-Path $work 'raiz-enlace') -Target $trusted
 Require ((Get-FsKind {[TandaFs]::OpenDirectory((Join-Path $work 'raiz-enlace'),'evidence')}) -eq 3) 'Se acepto una raiz de confianza que es un enlace'
 (Get-Item -LiteralPath (Join-Path $work 'raiz-enlace') -Force).Delete()

 # --- lo elevado no escribe bajo carpetas del trabajador: la copia solo va a una carpeta de administradores ---
 $privado=Join-Path $trusted 'privado';$null=New-Item -ItemType Directory $privado
 $bytes=New-Object byte[] 300000;(New-Object Random 7).NextBytes($bytes)
 [IO.File]::WriteAllBytes((Join-Path $evidence 'evidence.tar'),$bytes)
 $expected=(Get-FileHash -LiteralPath (Join-Path $evidence 'evidence.tar') -Algorithm SHA256).Hash.ToLowerInvariant()
 $src=[TandaFs]::OpenDirectory($trusted,'evidence');$dst=[TandaFs]::OpenAdminDirectory($trusted,'privado')
 try{
  Require ([TandaFs]::CopyWithHash($src,'evidence.tar',$dst,'copia.tar',1MB) -ceq $expected) 'El hash devuelto no es el del fichero'
  Require ((Get-FileHash -LiteralPath (Join-Path $privado 'copia.tar') -Algorithm SHA256).Hash.ToLowerInvariant() -ceq $expected) 'La copia no es identica'
  Require ((Get-FsKind {[TandaFs]::CopyWithHash($src,'evidence.tar',$dst,'copia.tar',1MB)}) -ne -1) 'Se sobreescribio una copia existente'
  Require ((Get-FileHash -LiteralPath (Join-Path $privado 'copia.tar') -Algorithm SHA256).Hash.ToLowerInvariant() -ceq $expected) 'Una copia fallida cambio la existente'
  Require ((Get-FsKind {[TandaFs]::CopyWithHash($src,'evidence.tar',$dst,'excede.tar',100000)}) -eq 2) 'No se aplico el tope'
  Require (-not (Test-Path -LiteralPath (Join-Path $privado 'excede.tar'))) 'Quedo una copia tras exceder el tope'
  # El destino NO puede ser una carpeta del trabajador: el tipo solo-lectura no admite crear nada.
  $before=@(Get-ChildItem -LiteralPath $evidence -Force|ForEach-Object Name|Sort-Object)
  Require ((Get-FsKind {[TandaFs]::CopyWithHash($src,'evidence.tar',$src,'escrito.tar',1MB)}) -eq 3) 'Se acepto escribir bajo una carpeta del trabajador'
  Require ((@(Get-ChildItem -LiteralPath $evidence -Force|ForEach-Object Name|Sort-Object) -join '|') -ceq ($before -join '|')) 'Aparecio un fichero bajo la carpeta del trabajador'
  Require (@([TandaFs].GetMethods()|Where-Object {$_.Name -match 'Create|Write|Delete|Set|Move'}).Count -eq 0) 'TandaFs expone una operacion de escritura/borrado sin pasar por la carpeta de administradores'
  # la copia se rechaza si el archivo es un enlace al secreto
  Remove-Item -LiteralPath (Join-Path $evidence 'evidence.tar');New-RawLink (Join-Path $evidence 'evidence.tar') $secret
  Require ((Get-FsKind {[TandaFs]::CopyWithHash($src,'evidence.tar',$dst,'del-enlace.tar',1MB)}) -eq 3 -and -not (Test-Path -LiteralPath (Join-Path $privado 'del-enlace.tar'))) 'Se copio un archivo que es un enlace'
 }finally{$src.Dispose();$dst.Dispose()}

 # --- CARRERA 1: el trabajador alterna fichero real y enlace al secreto mientras se lee ---
 $raceFile=Join-Path $evidence 'carrera.json'
 [IO.File]::WriteAllText($raceFile,'REAL-DEL-TRABAJADOR')
 $stop=[pscustomobject]@{Stop=$false}
 $flip=[powershell]::Create()
 $null=$flip.AddScript({param($path,$secret,$stop)
  while(-not $stop.Stop){
   try{[IO.File]::Delete($path);$null=New-Item -ItemType SymbolicLink -Path $path -Target $secret}catch{}
   [Threading.Thread]::SpinWait(3000)
   try{[IO.File]::Delete($path);[IO.File]::WriteAllText($path,'REAL-DEL-TRABAJADOR')}catch{}
   [Threading.Thread]::SpinWait(3000)
  }}).AddArgument($raceFile).AddArgument($secret).AddArgument($stop)
 $handle=$flip.BeginInvoke()
 $served=0;$secretSeen=0;$until=[DateTime]::UtcNow.AddSeconds($RaceSeconds)
 $pin=[TandaFs]::OpenDirectory($trusted,'evidence')
 try{
  while([DateTime]::UtcNow -lt $until){
   try{$text=[TandaFs]::ReadText($pin,'carrera.json',100);if($text -ceq 'REAL-DEL-TRABAJADOR'){$served++}elseif($text -ceq 'SECRETO-ADMIN'){$secretSeen++}}catch{}
  }
 }finally{$stop.Stop=$true;$null=$flip.EndInvoke($handle);$pin.Dispose()}
 Require ($secretSeen -eq 0) "Se leyo el contenido del destino de un enlace $secretSeen veces en la carrera"
 Require ($served -gt 50) "La carrera apenas leyo ficheros ($served)"

 # --- CARRERA 2: el trabajador convierte EN SITIO la carpeta ya fijada (vacia) en junction hacia otra con el mismo nombre de fichero ---
 # (no la renombra ni la borra: eso el handle ya lo impide). Una apertura por nombre absoluto despues de fijarla seguiria el junction;
 # una apertura relativa al handle fijado no. La lectura debe dar SIEMPRE «no existe» y nada aparece en el destino del junction.
 $victim=Join-Path $work 'destino-junction';$null=New-Item -ItemType Directory $victim
 [IO.File]::WriteAllText((Join-Path $victim 'a.json'),'SECRETO-DEL-JUNCTION')
 $inplace=Join-Path $trusted 'en-sitio';$null=New-Item -ItemType Directory $inplace
 $pinInplace=[TandaFs]::OpenDirectory($trusted,'en-sitio')
 $stop2=[pscustomobject]@{Stop=$false;Set=0}
 $flip2=[powershell]::Create()
 $null=$flip2.AddScript({param($dir,$target,$stop)
  while(-not $stop.Stop){
   if([TandaTestJunction]::Set($dir,$target)){$stop.Set++}
   [Threading.Thread]::SpinWait(4000)
   $null=[TandaTestJunction]::Clear($dir)
   [Threading.Thread]::SpinWait(4000)
  }}).AddArgument($inplace).AddArgument($victim).AddArgument($stop2)
 $handle2=$flip2.BeginInvoke()
 $reads=0;$blocked=0;$leaks=0;$unexpected=0;$until=[DateTime]::UtcNow.AddSeconds($RaceSeconds)
 try{
  while([DateTime]::UtcNow -lt $until){
   try{
    $text=[TandaFs]::ReadText($pinInplace,'a.json',100)
    if($null -ne $text){$leaks++}
    if([TandaFs]::Exists($pinInplace,'a.json')){$leaks++}
    if([TandaFs]::CountEntries($pinInplace) -ne 0){$leaks++}
    $reads++
   }catch{
    # Mientras la carpeta fijada ES un junction, abrir en ella falla CERRADO (reparse punto): es lo correcto, no una fuga.
    $e=$_.Exception;$kind=99;while($e){if($e.GetType().Name -ceq 'TandaFsException'){$kind=[int]$e.Kind;break};$e=$e.InnerException}
    if($kind -eq 3){$blocked++}else{$unexpected++}
   }
  }
 }finally{$stop2.Stop=$true;$null=$flip2.EndInvoke($handle2);$pinInplace.Dispose()}
 Require ($stop2.Set -gt 20) "La prueba no logro convertir la carpeta en junction ($($stop2.Set) veces): no prueba nada"
 Require ($leaks -eq 0) "Tras fijar la carpeta, una apertura siguio el junction puesto en sitio ($leaks veces)"
 Require (($reads+$blocked) -gt 50 -and $unexpected -eq 0) "Lecturas en la carrera 2: $reads, cerradas por reparse: $blocked, errores inesperados: $unexpected"
 Require (@(Get-ChildItem -LiteralPath $victim -Force).Count -eq 1) 'Aparecio algo en el destino del junction'

 # --- LockFile: mientras dura nadie puede escribir, renombrar ni borrar; con un exe en ejecucion; ruta 8.3 ---
 $exeDir=Join-Path $work 'bin';$null=New-Item -ItemType Directory $exeDir
 $exe=Join-Path $exeDir 'medido.exe';Copy-Item -LiteralPath (Join-Path $env:SystemRoot 'System32\PING.EXE') -Destination $exe
 $child=Start-Process -FilePath $exe -ArgumentList '-n','8','127.0.0.1' -PassThru -WindowStyle Hidden
 $exeHash=(Get-FileHash -LiteralPath $exe -Algorithm SHA256).Hash.ToLowerInvariant()
 $lock=[TandaFs]::LockFile($exe)
 try{
  Require ($lock.ComputeSha256() -ceq $exeHash -and $lock.Length -eq (Get-Item -LiteralPath $exe).Length) 'LockFile: hash o tamano distintos'
  Require ((Get-FsKind {Rename-Item -LiteralPath $exe -NewName 'otro.exe'}) -ne -1) 'Se renombro un exe bloqueado'
  Require ((Get-FsKind {Remove-Item -LiteralPath $exe -Force}) -ne -1) 'Se borro un exe bloqueado'
  Require ((Get-FsKind {[IO.File]::OpenWrite($exe)}) -ne -1) 'Se abrio para escribir un exe bloqueado'
  Require ((Get-FsKind {Rename-Item -LiteralPath $exeDir -NewName 'bin2'}) -ne -1) 'Se renombro la carpeta de un exe bloqueado'
 }finally{$lock.Dispose()}
 $null=New-Item -ItemType SymbolicLink -Path (Join-Path $exeDir 'enlace.exe') -Target (Join-Path $env:SystemRoot 'System32\PING.EXE')
 Require ((Get-FsKind {[TandaFs]::LockFile((Join-Path $exeDir 'enlace.exe'))}) -eq 3) 'Se bloqueo un exe que es un enlace'
 $null=New-Item -ItemType Junction -Path (Join-Path $work 'bin-junction') -Target $exeDir
 Require ((Get-FsKind {[TandaFs]::LockFile((Join-Path $work 'bin-junction\medido.exe'))}) -eq 3) 'Se bloqueo un exe con un junction en la ruta'
 (Get-Item -LiteralPath (Join-Path $work 'bin-junction') -Force).Delete()
 $shortDir=Join-Path $env:TEMP ('tandafs-corto-'+[guid]::NewGuid().ToString('N'));$null=New-Item -ItemType Directory $shortDir
 try{
  $shortFile=Join-Path $shortDir 'a.bin';[IO.File]::WriteAllBytes($shortFile,[byte[]](1..200))
  $shortLock=[TandaFs]::LockFile($shortFile)
  try{Require ($shortLock.ComputeSha256() -ceq (Get-FileHash -LiteralPath $shortFile -Algorithm SHA256).Hash.ToLowerInvariant()) 'LockFile con ruta 8.3: hash distinto'}finally{$shortLock.Dispose()}
 }finally{Remove-Item -LiteralPath $shortDir -Recurse -Force -ErrorAction SilentlyContinue}
 "PASS: [$($PSVersionTable.PSVersion)] TandaFs: rutas UNC/objeto rechazadas, enlaces (simbolicos, colgantes, de red), junctions y enlaces duros rechazados por tipo, aperturas relativas al handle sin reabrir por nombre (junction puesto EN SITIO despues de fijar: 0 fugas), lo elevado solo copia a carpetas de administradores, copia+hash de un handle con tope, directorio fijado no renombrable y exe bloqueado"
}finally{
 if($child){$null=$child.WaitForExit(30000)}   # el ping de prueba termina solo (8 intentos)
 foreach($path in Get-ChildItem -LiteralPath $work -Recurse -Force -Attributes ReparsePoint -ErrorAction SilentlyContinue){try{$path.Delete()}catch{}}
 Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
}
