#requires -Version 7
# Controlador elevado del sampler (sin tarea Highest) EJECUTADO DE VERDAD en el servidor: el SAMPLER_CONTROL.ps1 real, en
# Windows PowerShell 5.1, lanzado por la misma línea de comandos y el mismo arranque verificado por hash que usa SSH (aquí
# cmd.exe hace de sshd), con una MUESTREAR.ps1 simulada y una disposición real por SID en una carpeta temporal. Sin GPU, sin
# PresentMon real, sin PC. Qué NO demuestra: que PresentMon lanzado desde la sesión SSH vea la sesión 1 ni que la sesión SSH de
# vantare-qa sea elevada (paquete 6, solo lectura); aquí el token es el del propio servidor.
$ErrorActionPreference='Stop'
. "$PSScriptRoot/TANDA.ps1" -SoloFunciones
function Require($Value,[string]$Message){if(-not $Value){throw $Message}}
# Resultado de una prueba hija: PASS, ENSAYO_INSUFICIENTE (el servidor ocupado impidio medir: NO es un fallo del controlador) o fallo real.
# El mensaje solo afirma el significado de seguridad ($Meaning) si la salida de la hija lo respalda ($Pattern); si no, dice que fallo sin interpretarlo.
function Assert-ChildPass($Output,[int]$Code,[string]$Runtime,[string]$Name,[string]$Pattern,[string]$Meaning){
 $text=($Output -join ' ')
 if($Code -eq 0 -and ($Output|Select-Object -Last 1) -like 'PASS*'){return}
 $why=if($text -match 'ENSAYO_INSUFICIENTE'){"$Name fue un ensayo INSUFICIENTE (servidor ocupado): no demuestra nada, no es una aceptacion"}elseif($text -match $Pattern){$Meaning}else{"$Name fallo sin que su salida lo explique como un rechazo de seguridad"}
 throw "$why ($Runtime): $text"
}
function Test-Throws([scriptblock]$Block,[string]$Pattern){try{& $Block;return $false}catch{return $_.Exception.Message -like $Pattern}}
$script:SlowestStart=0   # arranque mas lento del controlador visto en esta ejecucion (s): dimensiona los plazos absolutos de las cargas
# El plazo que se pasa es el NOMINAL en un servidor libre; el tope real es generoso (x4, minimo 60 s) para no fallar por una carga ajena.
function Wait-Until([scriptblock]$Condition,[int]$Seconds,[string]$What){
 $until=[DateTime]::UtcNow.AddSeconds([Math]::Max(4*$Seconds,60))
 while(-not (& $Condition)){if([DateTime]::UtcNow -ge $until){throw "Tiempo agotado esperando: $What"};Start-Sleep -Milliseconds 100}
}
# El falso escribe fake.json y nieto.pid DESPUES de crear el fichero: existir no es estar completo. Se reintenta (acotado)
# hasta poder abrirlo y leerlo entero; no se relaja ninguna comprobacion sobre su contenido.
function Read-CompleteFile([string]$Path,[scriptblock]$Parse,[int]$Seconds=90){
 $until=[DateTime]::UtcNow.AddSeconds($Seconds);$last=$null
 while($true){
  try{$text=[IO.File]::ReadAllText($Path);$value=& $Parse $text;if($null -ne $value){return $value}}catch{$last=$_.Exception.Message}
  if([DateTime]::UtcNow -ge $until){throw "Tiempo agotado leyendo el fichero completo $Path ($last)"}
  Start-Sleep -Milliseconds 100
 }
}
# El controlador fija (sin FILE_SHARE_DELETE) perf\<id> mientras lee el pedido: borrar o renombrar esas carpetas justo entonces falla
# un instante. Es el efecto buscado frente a un trabajador hostil; la prueba lo reintenta (acotado).
function Invoke-Retry([scriptblock]$Block,[int]$Seconds=90){
 $until=[DateTime]::UtcNow.AddSeconds($Seconds)
 while($true){try{& $Block;return}catch{if([DateTime]::UtcNow -ge $until){throw}};Start-Sleep -Milliseconds 50}
}
function Read-CompleteJson([string]$Path){Read-CompleteFile $Path {param($t) if($t.Trim()){$t|ConvertFrom-Json -AsHashtable -NoEnumerate}else{$null}}}
# Senal del controlador: ciclos.txt sube una vez por vuelta completa del bucle. Lo que se ponga en evidence ANTES de leer el
# contador ya ha sido examinado por una vuelta entera cuando el contador sube dos (sin dormir a ciegas).
function Get-ControllerCycles($Fixture){$f=Join-Path $Fixture.session 'privado\ciclos.txt';if(Test-Path -LiteralPath $f){Read-CompletePid $f}else{0}}
function Wait-ControllerExamined($Fixture,[string]$What){
 $before=Get-ControllerCycles $Fixture
 Wait-Until {(Get-ControllerCycles $Fixture) -ge ($before+2)} 30 "El controlador no completó dos vueltas del bucle ($What)"
}
# La ronda existe si aparece en privado\<id> (se produce ahi desde que se acepta el pedido) O en salida-elevada\<id> (solo al publicar):
# las pruebas negativas miran las DOS rutas; mirar solo salida-elevada no probaria nada, porque ahi no aparece hasta publicar CAPTURA-LISTA.
function Test-RoundPresent($Fixture,[string]$Id){
 (Test-Path -LiteralPath (Join-Path $Fixture.session ('privado\'+$Id))) -or (Test-Path -LiteralPath (Join-Path $Fixture.out $Id))
}
function Get-ControllerLog($Fixture){$f=Join-Path $Fixture.session 'privado\controlador.log';if(Test-Path -LiteralPath $f){Read-CompleteFile $f {param($t) $t}}else{''}}
function Read-CompletePid([string]$Path){Read-CompleteFile $Path {param($t) if($t.Trim() -cmatch '\A[0-9]+\z'){[int]$t.Trim()}else{$null}}}
$worker='S-1-5-21-1111111111-2222222222-3333333333-1001'
$work=Join-Path ([IO.Path]::GetTempPath()) ('vantare-controlador-'+[guid]::NewGuid().ToString('N'))
$null=New-Item -ItemType Directory -Path $work
$cmd=Join-Path $env:SystemRoot 'System32\cmd.exe'
$stamp='20261201T120000Z'
$remote="C:/VantareQA/tanda-$stamp"
$script:handles=[Collections.Generic.List[object]]::new()
# --- MUESTREAR simulada: misma interfaz que la real, sin ETW ni PresentMon; modo por fichero en la evidencia ---
$fakeSampler=@'
param([string]$RootInfoFile,[string]$PresentMon,[string]$OutputDirectory,[int]$Seconds,[switch]$ProcessOnly)
$ErrorActionPreference='Stop'
$id=Split-Path (Split-Path $RootInfoFile) -Leaf
$session=Split-Path (Split-Path (Split-Path $RootInfoFile))
$modeFile=Join-Path $session ('evidence\perf\'+$id+'\fake-modo.txt')
$mode=if(Test-Path -LiteralPath $modeFile){(Get-Content -LiteralPath $modeFile -Raw).Trim()}else{'normal'}
$null=New-Item -ItemType Directory -Path $OutputDirectory
@{pid=$PID;env=@([Environment]::GetEnvironmentVariables().Keys|Sort-Object);seconds=$Seconds;process_only=[bool]$ProcessOnly;presentmon=(Split-Path $PresentMon -Leaf);ps=$PSVersionTable.PSVersion.Major;
  temp=$env:TEMP;script=$PSCommandPath}|ConvertTo-Json -Compress|Set-Content -LiteralPath (Join-Path $OutputDirectory 'fake.json') -Encoding ASCII
[IO.File]::WriteAllText((Join-Path $OutputDirectory 'CAPTURA-LISTA.json'),'{"ready":true}')
if($mode -eq 'falla'){exit 3}
$until=[DateTime]::UtcNow.AddSeconds(15)
while(-not (Test-Path -LiteralPath $RootInfoFile)){if([DateTime]::UtcNow -ge $until){throw 'sin identidad'};Start-Sleep -Milliseconds 100}
Copy-Item -LiteralPath $RootInfoFile -Destination (Join-Path $OutputDirectory 'identidad-vista.json')
if($mode -eq 'cuelga'){
 # Un nieto con su PROPIA consola (como PresentMon): solo el Job lo cierra cuando el controlador termina.
 $grandchild=Start-Process -FilePath (Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe') -ArgumentList '-NoProfile','-NonInteractive','-Command','Start-Sleep -Seconds 120' -PassThru -WindowStyle Hidden
 Set-Content -LiteralPath (Join-Path $OutputDirectory 'nieto.pid') -Value $grandchild.Id -Encoding ASCII
 Start-Sleep -Seconds 300
}
Start-Sleep -Seconds $Seconds
Set-Content -LiteralPath (Join-Path $OutputDirectory 'presentmon.csv') 'Application,ProcessID' -Encoding ASCII
'@
function New-Fixture([string]$Name,$Rounds=@(@{id='round-1';state='replay'},@{id='round-2';state='waiting'})){
 $qa=Join-Path $work $Name
 $layoutCode=(New-TandaRemoteLayoutCode $remote $worker).Replace('C:/VantareQA',$qa.Replace('\','/'))
 $out=& (Join-Path $PSHOME 'pwsh.exe') -NoProfile -NonInteractive -EncodedCommand ([Convert]::ToBase64String([Text.Encoding]::Unicode.GetBytes($layoutCode))) 2>&1
 Require ($LASTEXITCODE -eq 0) "Disposición del ensayo: $out"
 $session=Join-Path $qa "tanda-$stamp"
 $kit=Join-Path $session 'kit'
 $files=@()
 $muestreador='vantare-v2/native/pruebas-rune/muestreador'
 foreach($entry in @("$muestreador/MUESTREAR.ps1","$muestreador/FAMILIA.ps1","$muestreador/Captura.cs","$muestreador/Contadores.cs","$muestreador/Temperatura.cs",'bin/PresentMon-2.6.0-x64.exe')){
  $path=Join-Path $kit $entry.Replace('/','\')
  $null=New-Item -ItemType Directory -Path (Split-Path $path) -Force
  $text=if($entry -like '*MUESTREAR.ps1'){$fakeSampler}else{"contenido de $entry"}
  [IO.File]::WriteAllText($path,$text)
 }
 $seal=(New-TandaSealKitCode $remote).Replace('C:\VantareQA',$qa)
 $sealOut=& (Join-Path $PSHOME 'pwsh.exe') -NoProfile -NonInteractive -EncodedCommand ([Convert]::ToBase64String([Text.Encoding]::Unicode.GetBytes($seal))) 2>&1
 Require ($LASTEXITCODE -eq 0) "Sellado del ensayo: $sealOut"
 foreach($entry in $script:TandaElevatedFiles){
  $files+=@{path=$entry;sha256=(Get-FileHash -LiteralPath (Join-Path $kit $entry.Replace('/','\')) -Algorithm SHA256).Hash.ToLowerInvariant()}
 }
 @{qa=$qa;session=$session;kit=$kit;evidence=(Join-Path $session 'evidence');out=(Join-Path $session 'salida-elevada');
   manifest=@{files=$files;measurements=@($Rounds)}}
}
function New-TestPayload($Fixture,[int]$Seconds=3,[int]$Window=120,[int]$Grace=40,[string]$Mode='prueba'){
 if(-not $PSBoundParameters.ContainsKey('Window')){$Window=[Math]::Max(120,[int][Math]::Ceiling(3*$script:SlowestStart)+60)}   # plazo absoluto: holgado frente al arranque mas lento visto
 $limit=[DateTimeOffset]::UtcNow.AddSeconds($Window).ToString("yyyy-MM-ddTHH:mm:ss'Z'")
 New-TandaControllerPayload -Root $Fixture.kit -Manifest $Fixture.manifest -Tanda "tanda-$stamp" -LimiteUtc $limit -Modo $Mode -Base ($Fixture.qa.Replace('\','/')) -GraceSeconds $Grace -RoundSeconds @($Seconds)
}
function Start-TestController($Fixture,[string]$Payload,[hashtable]$Environment=@{},[string]$Hash,[int]$Ready=90){
 if(-not $Hash){$Hash=Get-TandaPayloadSha256 $Payload}
 $command=New-TandaElevatedCommand $Hash
 $clock=[Diagnostics.Stopwatch]::StartNew()
 $h=Start-TandaController -Payload $Payload -Log (Join-Path $work ('log-'+[guid]::NewGuid().ToString('N'))) -ReadySeconds $Ready -Ssh $cmd -RawArguments ('/d /c '+$command) -Environment $Environment
 # Lo que tarda el arranque depende de la carga del servidor: se anota el peor visto para dimensionar el plazo de la prueba de plazo.
 $script:SlowestStart=[Math]::Max([double]$script:SlowestStart,$clock.Elapsed.TotalSeconds)
 $script:handles.Add($h);$h
}
function Stop-TestController($Handle,[int]$Seconds=60){
 $Handle.process.StandardInput.Close()
 if(-not $Handle.process.WaitForExit($Seconds*1000)){throw 'El controlador no salió al cerrar stdin'}
 $code=$Handle.process.ExitCode
 Close-TandaOwned $Handle
 @{code=$code;out=[IO.File]::ReadAllText($Handle.log+'.stdout.txt')}
}
# Payload con el gancho SOLO de modo prueba que hace que cada creacion publicada en salida-elevada se quede esperando (simula un lease/oplock del
# trabajador sobre la carpeta publica, que en este Windows no se ha podido reproducir de verdad).
function New-StalledPayload($Fixture,[int]$StallMs){
 $payload=New-TestPayload $Fixture -Seconds 3
 $patched=[regex]::Replace($payload,'("modo"\s*:\s*"prueba")',('$1,"retraso_publicacion_ms":'+$StallMs),1)
 Require ($patched -cne $payload) 'No se pudo añadir el retraso de publicación al payload'
 $patched
}
function Request-Round($Fixture,[string]$Id,[string]$Content='',[switch]$Mode){
 $round=Join-Path $Fixture.evidence "perf\$Id"
 $null=New-Item -ItemType Directory -Path $round -Force
 if(-not $Content){$Content=ConvertTo-Json -Compress -InputObject @{id=$Id}}
 $file=Join-Path $round 'sampler-pedido.json'
 [IO.File]::WriteAllText($file+'.tmp',$Content);[IO.File]::Move($file+'.tmp',$file,$true)
}
function Get-EvidenceSnapshot($Fixture){
 @(Get-ChildItem -LiteralPath $Fixture.evidence -Recurse -Force|ForEach-Object {$_.FullName.Substring($Fixture.evidence.Length)+'|'+$_.Attributes+'|'+$(if(-not $_.PSIsContainer){(Get-FileHash -LiteralPath $_.FullName).Hash}else{''})}|Sort-Object)
}
function Get-EtwSessions{@(& logman.exe query -ets|ForEach-Object {($_.Trim() -split '\s+')[0]}|Where-Object {$_ -match '^(vantare141|vantare-sonda|otra-sesion-qa)'})}
$stale=$null;$foreign=$null   # el finally limpia aunque la prueba falle antes de crearlas (si no, su error tapa el real)
try{
 # ===== Unidad: carga útil, línea de comandos y respuesta de arranque =====
 $fixture=New-Fixture 'unidad'
 $payload=New-TestPayload $fixture
 Require ($payload -notmatch '[^\x00-\x7F]' -and $payload.EndsWith("`n#FIN-CARGA`n") -and -not $payload.Contains("`r")) 'La carga útil no es ASCII/LF/marcada'
 Require ((Get-TandaPayloadSha256 $payload) -ceq (Get-TandaPayloadSha256 $payload) -and (Get-TandaPayloadSha256 ($payload+' ')) -cne (Get-TandaPayloadSha256 $payload)) 'El hash de la carga no cambia con ella'
 Require ($payload -match '"modo":"prueba"' -and (New-TestPayload $fixture -Mode real -Grace 40 -Seconds 65) -match '"modo":"real"') 'El modo de la carga no es el pedido'
 $real=New-TandaControllerPayload -Root $fixture.kit -Manifest $fixture.manifest -Tanda "tanda-$stamp" -LimiteUtc ([DateTimeOffset]::UtcNow.AddMinutes(5).ToString("yyyy-MM-ddTHH:mm:ss'Z'"))
 Require ($real -match '"modo":"real"' -and $real -match '"base":"C:/VantareQA"' -and $real -match '"grace_seconds":40' -and $real -match '"seconds":65' -and $real -match '"seconds":60') 'La carga real no usa C:/VantareQA, 40 s y 65/60 s del manifiesto'
 Require (Test-Throws {$null=New-TandaControllerPayload -Root $fixture.kit -Manifest $fixture.manifest -Tanda 'tanda-x' -LimiteUtc '2026-12-01T12:00:00Z'} 'QA_CONTROLADOR: tanda no autorizada') 'Tanda libre aceptada'
 $badManifest=@{files=@($fixture.manifest.files|Select-Object -SkipLast 1);measurements=$fixture.manifest.measurements}
 Require (Test-Throws {$null=New-TandaControllerPayload -Root $fixture.kit -Manifest $badManifest -Tanda "tanda-$stamp" -LimiteUtc '2026-12-01T12:00:00Z'} '*no está en el manifiesto*') 'Fichero elevado fuera del manifiesto aceptado'
 $command=New-TandaElevatedCommand (Get-TandaPayloadSha256 $payload)
 Require ($command.StartsWith('set "SystemRoot=C:\WINDOWS"&') -and $command -notmatch '(?i)for\s+/f' -and $command -notmatch '(?i)\bpwsh\b' -and $command.Length -lt 8000 -and
  $command -match [regex]::Escape('C:\WINDOWS\System32\WindowsPowerShell\v1.0\powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -OutputFormat Text -EncodedCommand')) 'La línea de comandos no entra por cmd con rutas literales'
 foreach($name in $script:TandaClearedVariables){Require ($command.Contains('set "'+$name+'="')) "No se vacía $name"}
 foreach($name in 'COR_ENABLE_PROFILING','COR_PROFILER','CORECLR_ENABLE_PROFILING','COMPLUS_VERSION','APPDOMAIN_MANAGER_ASM','APPDOMAIN_MANAGER_TYPE','DOTNET_STARTUP_HOOKS'){
  Require ($script:TandaClearedVariables -contains $name) "La lista cerrada no incluye $name"
 }
 $sshArguments=Get-TandaControllerSshArguments 'vantare-qa@100.83.142.118' $command
 Require ($sshArguments[0] -ceq '-T' -and $sshArguments -contains 'BatchMode=yes' -and $sshArguments -contains 'StrictHostKeyChecking=yes' -and $sshArguments[-2] -ceq 'vantare-qa@100.83.142.118' -and $sshArguments[-1] -ceq $command) 'Argumentos de ssh del controlador'
 $validReady='CONTROLADOR_LISTO {"pid":4242,"started_utc":"2026-12-01T12:00:00.0000000Z","elevated":true,"ps_major":5,"exe":"C:\\Windows\\System32\\WindowsPowerShell\\v1.0\\powershell.exe","job":true}'
 $null=Assert-TandaControllerReady $validReady
 foreach($mutation in @(@('"elevated":true','"elevated":false'),@('"ps_major":5','"ps_major":7'),@('"job":true','"job":false'),@('WindowsPowerShell\\v1.0\\powershell.exe','PowerShell\\7\\pwsh.exe'),@('"pid":4242','"pid":0'))){
  Require (Test-Throws {$null=Assert-TandaControllerReady $validReady.Replace($mutation[0],$mutation[1])} 'QA_CONTROLADOR:*') "Respuesta de arranque aceptada con $($mutation[1])"
 }
 Require (Test-Throws {$null=Assert-TandaControllerReady 'CONTROLADOR_LISTO no-json'} '*') 'Respuesta de arranque rota aceptada'
 # El trabajador (Limited) no puede abrir el proceso elevado de OTRA cuenta (Get-Process/StartTime darían «acceso denegado»):
# la vida del controlador se comprueba por CIM (Win32_Process.CreationDate), que lee cualquier usuario. Con un proceso vivo
# cuya hora de inicio coincide pasa; con otro PID, otra hora o sin proceso, no.
$aliveSession=Join-Path $work 'vida\tanda-20261201T120000Z'
$null=New-Item -ItemType Directory -Path (Join-Path $aliveSession 'salida-elevada') -Force
$me=[Diagnostics.Process]::GetCurrentProcess()
function Write-Alive($ProcessId,[DateTime]$Started){
 [IO.File]::WriteAllText((Join-Path $aliveSession 'salida-elevada\controlador.json'),(ConvertTo-Json -Compress -InputObject @{pid=$ProcessId;started_utc=$Started.ToUniversalTime().ToString('o');elevated=$true;ps_major=5}))
}
function Get-Process {throw 'Assert-TandaControllerAlive no debe usar Get-Process (acceso denegado a procesos elevados de otra cuenta)'}
Write-Alive $me.Id $me.StartTime
Require ((Assert-TandaControllerAlive $aliveSession).pid -eq $me.Id) 'El controlador vivo no se reconoció por CIM'
Write-Alive $me.Id $me.StartTime.AddMinutes(-5)
Require (Test-Throws {$null=Assert-TandaControllerAlive $aliveSession} '*ya no está en ejecución*') 'Una hora de inicio distinta pasó (PID reutilizado)'
Write-Alive 2999999 $me.StartTime
Require (Test-Throws {$null=Assert-TandaControllerAlive $aliveSession} '*ya no está en ejecución*') 'Un PID inexistente pasó'
Remove-Item Function:Get-Process
 # --- Oplock: un proceso del usuario bloquea un fichero de la evidencia con un oplock batch. La lectura del controlador debe
# vencer (no bloquear el bucle) y la salida por EOF/plazo seguir funcionando. ---
Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
public static class OplockHolder {
 [DllImport("kernel32.dll", SetLastError=true, CharSet=CharSet.Unicode)] static extern IntPtr CreateFileW(string file, uint access, uint share, IntPtr security, uint disposition, uint flags, IntPtr template);
 [DllImport("kernel32.dll", SetLastError=true)] static extern bool DeviceIoControl(IntPtr handle, uint code, IntPtr inBuffer, uint inSize, IntPtr outBuffer, uint outSize, out uint returned, IntPtr overlapped);
 [DllImport("kernel32.dll", SetLastError=true)] public static extern bool CloseHandle(IntPtr handle);
 public static IntPtr Hold(string path) {
  IntPtr h = CreateFileW(path, 0x80000000, 7, IntPtr.Zero, 3, 0x40000000, IntPtr.Zero);
  if (h == new IntPtr(-1)) throw new Exception("CreateFile " + Marshal.GetLastWin32Error());
  IntPtr overlapped = Marshal.AllocHGlobal(32); for (int i = 0; i < 32; i++) Marshal.WriteByte(overlapped, i, 0);
  uint returned; bool ok = DeviceIoControl(h, 0x00090008, IntPtr.Zero, 0, IntPtr.Zero, 0, out returned, overlapped);
  int error = Marshal.GetLastWin32Error();
  if (ok || error != 997) { CloseHandle(h); throw new Exception("oplock no concedido: " + error); }
  return h;
 }
}
'@
$fsText=[regex]::Match((Get-Content -LiteralPath "$PSScriptRoot/SAMPLER_CONTROL.ps1" -Raw),"(?s)\`$fsSource=@'\r?\n(.*?)\r?\n'@").Groups[1].Value
$ioPart=[regex]::Match((Get-Content -LiteralPath "$PSScriptRoot/SAMPLER_CONTROL.ps1" -Raw),"(?s)\`$ioSource=\`$fsSource\+@'\r?\n(.*?)\r?\n'@").Groups[1].Value
Require ($ioPart.Contains('class TandaIo') -and $fsText.Contains('class TandaFs')) 'No se encontró TandaFs/TandaIo en SAMPLER_CONTROL.ps1'
# La copia embebida en el controlador es idéntica a TandaFs.cs (la usan también el servidor por SSH y MUESTREAR).
Require (($fsText.Replace("`r`n","`n").TrimEnd()) -ceq ((Get-Content -LiteralPath "$PSScriptRoot/TandaFs.cs" -Raw).Replace("`r`n","`n").TrimEnd())) 'El TandaFs embebido en SAMPLER_CONTROL.ps1 no es idéntico a TandaFs.cs'
Add-Type -TypeDefinition ($fsText+"`n"+$ioPart)
# El controlador corre en Windows PowerShell 5.1: la lectura sin seguir enlaces (estado 4: enlace simbólico, junction, ruta de red,
# enlace duro) y la carrera entre comprobar y abrir se ejercitan con el CLR de 5.1 y con el de pwsh 7.
foreach($runtime in @((Join-Path $PSHOME 'pwsh.exe'),(Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe'))){
 $raceOut=& $runtime -NoProfile -NonInteractive -ExecutionPolicy Bypass -File (Join-Path $PSScriptRoot 'PROBAR_ENLACE_PEDIDO.ps1') 2>&1
 Assert-ChildPass $raceOut $LASTEXITCODE (Split-Path $runtime -Leaf) 'PROBAR_ENLACE_PEDIDO' 'FALLO: el controlador (acepto|no abre sin seguir enlaces)' 'El controlador aceptó un pedido cambiado a enlace entre comprobar y abrir'
}
# El nombre final de lo que se publica solo aparece COMPLETO (CAPTURA-LISTA.json y sampler-result.json los lee el trabajador).
foreach($runtime in @((Join-Path $PSHOME 'pwsh.exe'),(Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe'))){
 $publishOut=& $runtime -NoProfile -NonInteractive -ExecutionPolicy Bypass -File (Join-Path $PSScriptRoot 'PROBAR_PUBLICACION.ps1') 2>&1
 Assert-ChildPass $publishOut $LASTEXITCODE (Split-Path $runtime -Leaf) 'PROBAR_PUBLICACION' 'incompletos|no termino|sobrescribio|temporal' 'La publicación dejó ver un fichero final incompleto o falló al publicar'
}
# Lo que el trabajador lee de lo publicado (sampler-result.json, CAPTURA-LISTA.json): vacío, parcial, ilegible, sin campo, code/ready de otro tipo o
# claves repetidas es «todavía no» y, pasado el plazo, FALLO; nunca éxito por defecto.
$readersOut=& (Join-Path $PSHOME 'pwsh.exe') -NoProfile -NonInteractive -ExecutionPolicy Bypass -File (Join-Path $PSScriptRoot 'PROBAR_LECTORES_PUBLICADOS.ps1') 2>&1
Require ($LASTEXITCODE -eq 0 -and ($readersOut|Select-Object -Last 1) -like 'PASS*') "Los lectores del trabajador aceptaron un fichero publicado vacío, parcial o malformado: $($readersOut -join ' ')"
$oplockFile=Join-Path $work 'con-oplock.json';[IO.File]::WriteAllText($oplockFile,'{"id":"x"}')
$state=0
Require (([TandaIo]::ReadSmall($work,[string[]]@(),'con-oplock.json',256,1000,[ref]$state)) -ceq '{"id":"x"}' -and $state -eq 1) 'ReadSmall no lee un fichero libre'
$handle=[OplockHolder]::Hold($oplockFile)
try{
 $clock=[Diagnostics.Stopwatch]::StartNew()
 $text=[TandaIo]::ReadSmall($work,[string[]]@(),'con-oplock.json',256,800,[ref]$state)
 Require ($state -eq 0 -and $null -eq $text -and $clock.ElapsedMilliseconds -lt 30000) "La lectura con oplock no venció a tiempo (estado $state, $($clock.ElapsedMilliseconds) ms)"
 $clock.Restart()
 $null=[TandaIo]::ReadSmall($work,[string[]]@(),'con-oplock.json',256,800,[ref]$state)
 Require ($state -eq 0 -and $clock.ElapsedMilliseconds -lt 30000) 'Una segunda lectura pendiente no reutilizó la primera'
}finally{$null=[OplockHolder]::CloseHandle($handle)}
$deadlineRead=[DateTime]::UtcNow.AddSeconds(10);$state=0;$text=$null
while($state -ne 1 -and [DateTime]::UtcNow -lt $deadlineRead){$text=[TandaIo]::ReadSmall($work,[string[]]@(),'con-oplock.json',256,500,[ref]$state)}
Require ($state -eq 1 -and $text -ceq '{"id":"x"}') 'Al soltar el oplock la lectura no se completó'
# El hash de los ficheros de una ronda tiene PLAZO: un oplock del trabajador sobre un CSV no deja el bucle esperando para siempre.
$hashFile=Join-Path $work 'ronda-hash.csv';[IO.File]::WriteAllText($hashFile,'a,b')
$state=0
Require (([TandaIo]::HashFile($hashFile,2000,[ref]$state)) -ceq (Get-FileHash -LiteralPath $hashFile -Algorithm SHA256).Hash.ToLowerInvariant() -and $state -eq 1) 'HashFile no calcula el SHA-256 de un fichero libre'
$handle=[OplockHolder]::Hold($hashFile)
try{
 $clock=[Diagnostics.Stopwatch]::StartNew()
 $text=[TandaIo]::HashFile($hashFile,800,[ref]$state)
 Require ($state -eq 0 -and $null -eq $text -and $clock.ElapsedMilliseconds -lt 30000) "El hash con oplock no venció a tiempo (estado $state, $($clock.ElapsedMilliseconds) ms)"
}finally{$null=[OplockHolder]::CloseHandle($handle)}
$state=0;$until=[DateTime]::UtcNow.AddSeconds(10)
while($state -ne 1 -and [DateTime]::UtcNow -lt $until){$text=[TandaIo]::HashFile($hashFile,500,[ref]$state)}
Require ($state -eq 1) 'Al soltar el oplock el hash no se completó'
# <tanda>\privado: protegida y con SOLO SYSTEM y Administradores (el controlador no arranca si alguien mas puede leerla o bloquearla).
$privateFn=[Management.Automation.Language.Parser]::ParseFile("$PSScriptRoot/SAMPLER_CONTROL.ps1",[ref]$null,[ref]$null).Find({param($n) $n -is [Management.Automation.Language.FunctionDefinitionAst] -and $n.Name -ceq 'Assert-TandaPrivateDirectory'},$true)
Require ($null -ne $privateFn) 'SAMPLER_CONTROL.ps1 no define Assert-TandaPrivateDirectory'
Invoke-Expression $privateFn.Extent.Text
$adminOnly='O:BAG:SYD:PAI(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)'
$okDir=Join-Path $work 'privado-ok';New-TandaSecureDirectory $okDir $adminOnly
Assert-TandaPrivateDirectory $okDir
$readableDir=Join-Path $work 'privado-lectura';New-TandaSecureDirectory $readableDir 'O:BAG:SYD:PAI(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;0x1200a9;;;S-1-5-21-1111111111-2222222222-3333333333-1001)'
Require (Test-Throws {Assert-TandaPrivateDirectory $readableDir} '*') 'Una carpeta privada legible por el trabajador se acepto'
$everyoneDir=Join-Path $work 'privado-todos';New-TandaSecureDirectory $everyoneDir 'O:BAG:SYD:PAI(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;0x1200a9;;;WD)'
Require (Test-Throws {Assert-TandaPrivateDirectory $everyoneDir} '*') 'Una carpeta privada legible por todos se acepto'
$inheritDir=Join-Path $work 'privado-hereda';$null=New-Item -ItemType Directory $inheritDir
Require (Test-Throws {Assert-TandaPrivateDirectory $inheritDir} '*') 'Una carpeta privada que hereda permisos se acepto'
 # La guarda de higiene aborta con CUALQUIER tarea Vantare* elevada (Highest) y no borra nada.
 foreach($case in @(@{tasks=@(@{n='Otra';l='Highest'},@{n='VantareX';l='Limited'},@{n='Vantare1793-a';l='Limited'},@{n='Vantare LMU Calendar Discord Reader';l='Limited'},@{n='Vantare Supabase Production Backup';l='Limited'},@{n='Vantare-PullServerBackups';l='Limited'});ok=$true},@{tasks=@(@{n='Vantare-tanda-20261130T150500Z-sampler-r1';l='Highest'});ok=$false},@{tasks=@(@{n='Vantare1793-a';l='Highest'});ok=$false})){
  $stub='function Get-ScheduledTask{@('+(($case.tasks|ForEach-Object {"[pscustomobject]@{TaskName='$($_.n)';TaskPath='\';Principal=[pscustomobject]@{RunLevel='$($_.l)'}}"}) -join ',')+')}'+"`nfunction Unregister-ScheduledTask{throw 'no se borra nada'}`n"+(New-TandaTaskGuardCode)
  $guardOut=& (Join-Path $PSHOME 'pwsh.exe') -NoProfile -NonInteractive -EncodedCommand ([Convert]::ToBase64String([Text.Encoding]::Unicode.GetBytes($stub))) 2>&1
  if($case.ok){Require ($LASTEXITCODE -eq 0 -and ($guardOut -join '') -ceq 'ok') "La guarda rechazó tareas normales: $guardOut"}
  else{Require ($LASTEXITCODE -ne 0 -and ($guardOut -join ' ') -match 'QA_TASK_FOREIGN' -and ($guardOut -join ' ') -notmatch 'no se borra nada') "La guarda aceptó una tarea Highest: $guardOut"}
 }
 # ===== Controlador real: ronda a ronda =====
 # Nombres únicos por ejecución: otra ejecución (o un resto de una interrumpida) no interfiere con estas comprobaciones.
 $stale='vantare141-'+[guid]::NewGuid().ToString('N');$foreign='otra-sesion-qa-'+[guid]::NewGuid().ToString('N').Substring(0,8)
 foreach($name in $stale,$foreign){$null=& logman.exe create trace $name -ets -rt -p 'Microsoft-Windows-Kernel-Process' 2>&1;Require ($LASTEXITCODE -eq 0) "No se pudo crear la sesión ETW $name"}
 $fixture=New-Fixture 'normal'
 $payload=New-TestPayload $fixture -Seconds 3
 $before=Get-EvidenceSnapshot $fixture
 # El entorno hostil del llamador no llega a los hijos ni al controlador: COR_* se vacía en cmd, el resto no pasa la lista blanca.
 $hostile=@{COR_ENABLE_PROFILING='1';COR_PROFILER='{00000000-0000-0000-0000-000000000000}';DOTNET_STARTUP_HOOKS='C:\x.dll';TESTVAR_HOSTIL='1';VANTARE_LICENSE_PUBLIC_KEYS='x'}
 $controller=Start-TestController $fixture $payload $hostile
 Require ($controller.ready.elevated -and $controller.ready.ps_major -eq 5 -and $controller.ready.job -and $controller.ready.tree_files -eq 6) 'El «listo» del controlador no describe su estado'
 $info=Read-CompleteJson (Join-Path $fixture.out 'controlador.json')
 Require ($info.pid -eq $controller.ready.pid -and $info.elevated -and $info.ps_major -eq 5) 'controlador.json no coincide con el «listo»'
 $alive=Assert-TandaControllerAlive $fixture.session
 Require ($alive.pid -eq $controller.ready.pid) 'El trabajador no ve al controlador vivo'
 # La consulta de ETW puede fallar un instante mientras otra sesión nace o muere: se muestrea hasta 10 s, no una vez.
 Wait-Until {$names=@(Get-EtwSessions);($names -notcontains $stale) -and ($names -contains $foreign)} 20 'ETW: la sesión propia huérfana se para y la ajena queda'
 $arbol=Join-Path $fixture.out 'arbol'
 Assert-TandaAdminOnlyTree $arbol
 Require (@(Get-ChildItem -LiteralPath $arbol -File -Recurse).Count -eq 6 -and (Test-Path -LiteralPath (Join-Path $fixture.out 'temp'))) 'El árbol elevado no tiene los seis ficheros o falta TEMP'
 Assert-TandaProtectedLayout $arbol 'O:BAG:SYD:PAI(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)'
 # Pedidos que NO se aceptan: fuera de orden, >256 B, campos de más, otro id, enlaces.
 Request-Round $fixture 'round-2'
 Wait-ControllerExamined $fixture 'pedido fuera de orden'
 Require (-not (Test-RoundPresent $fixture 'round-2') -and -not (Test-RoundPresent $fixture 'round-1')) 'Se aceptó un pedido fuera de orden'
 Invoke-Retry {Remove-Item -LiteralPath (Join-Path $fixture.evidence 'perf\round-2') -Recurse -Force}
 $bad=@{grande=('{"id":"round-1","x":"'+('a'*300)+'"}');campos='{"id":"round-1","segundos":1}';otroid='{"id":"round-2"}';rotura='{"id":"round-1"';programa='{"id":"round-1"} ; calc'}
 foreach($key in $bad.Keys){
  Request-Round $fixture 'round-1' $bad[$key]
  Wait-ControllerExamined $fixture "pedido inválido $key"
  Require (-not (Test-RoundPresent $fixture 'round-1')) "Se aceptó el pedido inválido: $key"
  Remove-Item -LiteralPath (Join-Path $fixture.evidence 'perf\round-1\sampler-pedido.json')
 }
 $elsewhere=Join-Path $work 'pedido-valido.json';[IO.File]::WriteAllText($elsewhere,'{"id":"round-1"}')
 $link=Join-Path $fixture.evidence 'perf\round-1\sampler-pedido.json'
 $null=New-Item -ItemType SymbolicLink -Path $link -Target $elsewhere
 Wait-ControllerExamined $fixture 'pedido enlace simbólico'
 Require (-not (Test-RoundPresent $fixture 'round-1')) 'Se aceptó un pedido que es un enlace simbólico'
 $log=Get-ControllerLog $fixture
 Require ($log -match 'pedido rechazado \(>256 B\) round-1' -and $log -match 'pedido rechazado \(contenido\) round-1' -and $log -match 'pedido rechazado \((enlace|la ruta abierta no es la esperada)\) round-1') 'El controlador no anotó el rechazo de los pedidos inválidos y del enlace'
 (Get-Item -LiteralPath $link -Force).Delete()
 Invoke-Retry {Remove-Item -LiteralPath (Join-Path $fixture.evidence 'perf\round-1') -Recurse -Force}
 $null=New-Item -ItemType Directory -Path (Join-Path $work 'destino-junction')
 $null=New-Item -ItemType Junction -Path (Join-Path $fixture.evidence 'perf\round-1') -Target (Join-Path $work 'destino-junction')
 [IO.File]::WriteAllText((Join-Path $work 'destino-junction\sampler-pedido.json'),'{"id":"round-1"}')
 Wait-ControllerExamined $fixture 'pedido tras un junction'
 Require (-not (Test-RoundPresent $fixture 'round-1')) 'Se aceptó un pedido tras un junction'
 Invoke-Retry {(Get-Item -LiteralPath (Join-Path $fixture.evidence 'perf\round-1') -Force).Delete()}
 # El pedido válido de la ronda siguiente se atiende; la identidad dudosa se ignora y la válida se copia limpia.
 Request-Round $fixture 'round-1'
 $roundOut=Join-Path $fixture.out 'round-1'
 Wait-Until {Test-Path -LiteralPath (Join-Path $roundOut 'muestreo\CAPTURA-LISTA.json')} 30 'CAPTURA-LISTA de round-1'
 $perf1=Join-Path $fixture.evidence 'perf\round-1'
 foreach($junk in @('x',('{"process_id":1,"padding":"'+('a'*5000)+'"}'),'{"process_id":-3,"created_utc":"2026-12-01T12:00:00Z","image_name":"a.exe","image_sha256":"zz","start_qpc":1}',
  '{"process_id":12,"created_utc":"2026-12-01T12:00:00Z","image_name":"..\\a.exe","image_sha256":"'+('a'*64)+'","start_qpc":1}')){
  [IO.File]::WriteAllText((Join-Path $perf1 'root-info.json'),$junk)
  Wait-ControllerExamined $fixture 'identidad dudosa'
  Require (-not (Test-Path -LiteralPath (Join-Path $roundOut 'root-info.json'))) 'Se copió una identidad inválida'
 }
 $identity='{"process_id":4321,"created_utc":"2026-12-01T12:00:00.5Z","image_name":"vantare-overlays-rune.exe","image_sha256":"'+('A'*64)+'","start_qpc":123456789,"extra":"no pasa","command_line":"secreto"}'
 [IO.File]::WriteAllText((Join-Path $perf1 'root-info.json'),$identity)
 Wait-Until {Test-Path -LiteralPath (Join-Path $roundOut 'sampler-result.json')} 40 'sampler-result de round-1'
 $copied=Read-CompleteJson (Join-Path $roundOut 'root-info.json')
 Require (($copied.Keys|Sort-Object) -join ',' -ceq 'created_utc,image_name,image_sha256,process_id,start_qpc' -and $copied.process_id -eq 4321 -and $copied.image_sha256 -ceq ('a'*64)) "La identidad copiada no está acotada: $($copied.Keys -join ',')"
 Require ((Read-CompleteJson (Join-Path $roundOut 'muestreo\identidad-vista.json')).process_id -eq 4321) 'MUESTREAR no leyó la copia validada'
 $result=Read-CompleteJson (Join-Path $roundOut 'sampler-result.json')
 Require ($result.code -eq 0 -and $result.finished) 'La ronda no terminó con código 0'
 $fake=Read-CompleteJson (Join-Path $roundOut 'muestreo\fake.json')
 Require ($fake.seconds -eq 3 -and $fake.process_only -and $fake.presentmon -ceq 'PresentMon-2.6.0-x64.exe' -and $fake.ps -eq 5 -and $fake.script -like "$($fixture.out)\arbol\*") 'MUESTREAR no se lanzó desde la copia del árbol con las opciones del manifiesto'
 foreach($variable in 'TESTVAR_HOSTIL','COR_ENABLE_PROFILING','COR_PROFILER','DOTNET_STARTUP_HOOKS','VANTARE_LICENSE_PUBLIC_KEYS'){
  Require ($fake.env -notcontains $variable) "El hijo heredó $variable"
 }
 Require ($fake.temp -like "$($fixture.out)\temp") 'El hijo no usa el TEMP solo-administradores'
 $hashes=Read-CompleteJson (Join-Path $roundOut 'hashes.json')
 $listed=@($hashes|ForEach-Object {$_.path})
 $actual=@(Get-ChildItem -LiteralPath $roundOut -File -Recurse|Where-Object {$_.Name -cne 'hashes.json'}|ForEach-Object {$_.FullName.Substring($roundOut.Length+1).Replace('\','/')})
 Require (($listed|Sort-Object) -join '|' -ceq (($actual|Sort-Object) -join '|') -and $listed -contains 'muestreo/presentmon.csv' -and $listed -contains 'sampler-result.json') 'hashes.json no lista todos los ficheros'
 foreach($row in $hashes){Require ((Get-FileHash -LiteralPath (Join-Path $roundOut $row.path.Replace('/','\')) -Algorithm SHA256).Hash -ieq $row.sha256) "hashes.json: hash incorrecto en $($row.path)"}
 # Un segundo pedido de la misma ronda no repite nada; la siguiente (round-2) sí.
 $runBefore=(Read-CompleteJson (Join-Path $roundOut 'muestreo\fake.json')).pid
 Request-Round $fixture 'round-1'
 Wait-ControllerExamined $fixture 'segundo pedido de la misma ronda'
 Require ((Read-CompleteJson (Join-Path $roundOut 'muestreo\fake.json')).pid -eq $runBefore -and @(Get-ChildItem -LiteralPath $fixture.out -Directory|Where-Object Name -like 'round-*').Count -eq 1) 'Se repitió la ronda con un segundo pedido'
 # La ronda 2 la pide el código REAL del trabajador (Start-TandaSampler), que además comprueba que el controlador sigue vivo.
 $perf2=Join-Path $fixture.evidence 'perf\round-2'
 $round2=Join-Path $fixture.out 'round-2'
 $null=New-Item -ItemType Directory -Path $perf2 -Force
 $savedName=$env:COMPUTERNAME;$savedGraphics=$env:VANTARE_SIN_GRAFICOS
 try{
  $env:COMPUTERNAME='PC-DE-PRUEBA';$env:VANTARE_SIN_GRAFICOS=$null
  Require (Test-Throws {$null=Start-TandaSampler $fixture.kit $perf2 ([pscustomobject]@{id='Ronda 2; calc'})} 'SAMPLER: id de ronda fuera de contrato') 'El trabajador pidió un id fuera de contrato'
  $worker2=Start-TandaSampler $fixture.kit $perf2 ([pscustomobject]@{id='round-2'})
 }finally{$env:COMPUTERNAME=$savedName;$env:VANTARE_SIN_GRAFICOS=$savedGraphics}
 $pedido2=Join-Path $perf2 'sampler-pedido.json'
 Require ((Get-Content -LiteralPath $pedido2 -Raw).Trim() -ceq '{"id":"round-2"}' -and (Get-Item -LiteralPath $pedido2).Length -lt 256 -and -not (Test-Path -LiteralPath ($pedido2+'.tmp')) -and $worker2.out -ceq $round2) 'El pedido del trabajador no es solo el id, atómico'
 Wait-Until {Test-Path -LiteralPath (Join-Path $round2 'muestreo\CAPTURA-LISTA.json')} 30 'CAPTURA-LISTA de round-2'
 [IO.File]::WriteAllText((Join-Path $perf2 'root-info.json'),$identity.Replace('4321','8765'))
 Wait-Until {Test-Path -LiteralPath (Join-Path $round2 'hashes.json')} 40 'hashes de round-2'
 # evidence: el controlador no escribió, borró ni renombró nada (solo lo que puso este ensayo).
 $mine=@('\perf\round-1\sampler-pedido.json','\perf\round-1\root-info.json','\perf\round-2\sampler-pedido.json','\perf\round-2\root-info.json','\perf','\perf\round-1','\perf\round-2')
 $after=Get-EvidenceSnapshot $fixture
 $unexpected=@($after|Where-Object {$entry=$_;-not (@($mine|Where-Object {$entry.StartsWith($_+'|')}).Count)})
 Require ($unexpected.Count -eq 0) "El controlador tocó la evidencia: $($unexpected -join ';')"
 Close-TandaSampler $worker2
 Copy-TandaSamplerOutput $worker2
 Require ((Test-Path -LiteralPath (Join-Path $perf2 'muestreo\presentmon.csv')) -and (Test-Path -LiteralPath (Join-Path $perf2 'hashes.json')) -and (Read-CompleteJson (Join-Path $perf2 'root-info.json')).process_id -eq 8765) 'La copia a la evidencia perdió ficheros o pisó la identidad original'
 $stop=Stop-TestController $controller
 Require ($stop.code -eq 0 -and $stop.out -match 'CONTROLADOR_FIN eof' -and $stop.out -match 'RONDA_FIN round-1 0' -and $stop.out -match 'RONDA_FIN round-2 0') "Salida del controlador: $($stop.code) / $($stop.out)"
 Require (-not (Test-Path -LiteralPath $arbol) -and -not (Test-Path -LiteralPath (Join-Path $fixture.out 'temp'))) 'El árbol elevado o su TEMP siguen tras EOF'
 Require ((Test-Path -LiteralPath (Join-Path $roundOut 'hashes.json')) -and (Test-Path -LiteralPath (Join-Path $fixture.session 'privado\controlador.log'))) 'El cierre borró resultados'
 $end=Invoke-Expression ((New-TandaControllerEndCheckCode $remote).Replace('C:/VantareQA',$fixture.qa.Replace('\','/')))
 Require ($end -ceq 'ok') 'La comprobación de fin falló'
 Wait-Until {$n=@(Get-EtwSessions);($n -contains $foreign) -and ($n -notcontains $stale)} 20 'ETW al terminar: solo la sesión ajena de este ensayo sigue'
 # ===== Oplock sobre el pedido: el controlador sigue vigilando EOF =====
 $fixture=New-Fixture 'oplock'
 $controller=Start-TestController $fixture (New-TestPayload $fixture -Seconds 3)
 Request-Round $fixture 'round-1'
 $handle=[OplockHolder]::Hold((Join-Path $fixture.evidence 'perf\round-1\sampler-pedido.json'))
 try{
  Start-Sleep -Seconds 3
  Require (-not $controller.process.HasExited) 'El controlador terminó con el pedido bloqueado'
  $clock=[Diagnostics.Stopwatch]::StartNew()
  $stop=Stop-TestController $controller 60
  Require ($stop.code -eq 0 -and $stop.out -match 'CONTROLADOR_FIN eof' -and $clock.Elapsed.TotalSeconds -lt 60) "Con un oplock sobre el pedido el controlador no salió por EOF a tiempo: $($stop.out)"
 }finally{$null=[OplockHolder]::CloseHandle($handle)}
 # ===== Una creacion que se queda esperando al publicar NO congela el bucle: sigue vigilando plazo y EOF =====
 # La ronda se produce en privado\<id> y se publica con ficheros NUEVOS desde una tarea con plazo (nunca en el hilo del bucle).
 $fixture=New-Fixture 'publicacion-bloqueada'
 $controller=Start-TestController $fixture (New-StalledPayload $fixture 600000)
 Request-Round $fixture 'round-1'
 [IO.File]::WriteAllText((Join-Path $fixture.evidence 'perf\round-1\root-info.json'),$identity)
 Wait-Until {Test-Path -LiteralPath (Join-Path $fixture.session 'privado\round-1\sampler-result.json')} 60 'resultado de la ronda en privado'
 $before=Get-ControllerCycles $fixture
 Wait-Until {(Get-ControllerCycles $fixture) -ge ($before+20)} 20 'el bucle sigue dando vueltas con la publicacion bloqueada'
 Require (-not (Test-Path -LiteralPath (Join-Path $fixture.out 'round-1\sampler-result.json'))) 'Se publico la salida a pesar de la creacion bloqueada'
 Require (-not $controller.process.HasExited) 'El controlador salio con la publicacion bloqueada'
 $clock=[Diagnostics.Stopwatch]::StartNew()
 $stop=Stop-TestController $controller 60
 Require ($stop.code -eq 0 -and $stop.out -match 'CONTROLADOR_FIN eof' -and $clock.Elapsed.TotalSeconds -lt 60) "Con la publicacion bloqueada el controlador no salio por EOF a tiempo: $($stop.out)"
 Require (-not (Test-Path -LiteralPath (Join-Path $fixture.out 'arbol'))) 'El arbol elevado sigue tras EOF con la publicacion bloqueada'
 # ===== EOF en mitad de una ronda: el Job se lleva a MUESTREAR =====
 $fixture=New-Fixture 'eof-ronda'
 $controller=Start-TestController $fixture (New-TestPayload $fixture -Seconds 3)
 Request-Round $fixture 'round-1'
 [IO.File]::WriteAllText((Join-Path $fixture.evidence 'perf\round-1\fake-modo.txt'),'cuelga')
 [IO.File]::WriteAllText((Join-Path $fixture.evidence 'perf\round-1\root-info.json'),$identity)
 Wait-Until {Test-Path -LiteralPath (Join-Path $fixture.session 'privado\round-1\muestreo\fake.json')} 30 'MUESTREAR colgada'
 $hung=(Read-CompleteJson (Join-Path $fixture.session 'privado\round-1\muestreo\fake.json')).pid
 Wait-Until {Test-Path -LiteralPath (Join-Path $fixture.session 'privado\round-1\muestreo\nieto.pid')} 20 'nieto de MUESTREAR'
 $grandchild=Read-CompletePid (Join-Path $fixture.session 'privado\round-1\muestreo\nieto.pid')
 Require (($null -ne (Get-Process -Id $hung -ErrorAction SilentlyContinue)) -and ($null -ne (Get-Process -Id $grandchild -ErrorAction SilentlyContinue))) 'La MUESTREAR de prueba o su nieto no están vivos'
 $stop=Stop-TestController $controller
 Wait-Until {$null -eq (Get-Process -Id $hung -ErrorAction SilentlyContinue)} 15 'cierre de MUESTREAR por el Job'
 Wait-Until {$null -eq (Get-Process -Id $grandchild -ErrorAction SilentlyContinue)} 15 'cierre del nieto con consola propia por el Job'
 Require ($stop.code -eq 0 -and $stop.out -match 'CONTROLADOR_FIN eof' -and -not (Test-Path -LiteralPath (Join-Path $fixture.out 'arbol'))) 'EOF en ronda: salida o árbol'
 # ===== Plazo: el controlador sale solo y lo cierra todo =====
 $fixture=New-Fixture 'plazo'
 # El plazo del controlador es ABSOLUTO (se fija al crear la carga): con el servidor ocupado el arranque puede tardar mas que 25 s y el controlador
 # saldria por plazo antes de lanzar la ronda. Se dimensiona con el arranque mas lento visto (minimo 25 s: servidor libre).
 $plazoWindow=[Math]::Max(25,[int][Math]::Ceiling(3*$script:SlowestStart)+20)
 # La ronda colgada no puede agotar su margen ANTES que el plazo (saldria por «ronda excedida», codigo 124, y no por plazo): se usan el maximo de segundos
 # (120) y de margen (60) que admite el CONTRATO del controlador (SAMPLER_CONTROL.ps1: 1..120 y 1..60); nunca valores fuera de contrato.
 $controller=Start-TestController $fixture (New-TestPayload $fixture -Seconds 120 -Window $plazoWindow -Grace 60)
 Request-Round $fixture 'round-1'
 [IO.File]::WriteAllText((Join-Path $fixture.evidence 'perf\round-1\fake-modo.txt'),'cuelga')
 [IO.File]::WriteAllText((Join-Path $fixture.evidence 'perf\round-1\root-info.json'),$identity)
 Wait-Until {Test-Path -LiteralPath (Join-Path $fixture.session 'privado\round-1\muestreo\fake.json')} 30 'MUESTREAR colgada (plazo)'
 $hung=(Read-CompleteJson (Join-Path $fixture.session 'privado\round-1\muestreo\fake.json')).pid
 Wait-Until {Test-Path -LiteralPath (Join-Path $fixture.session 'privado\round-1\muestreo\nieto.pid')} 20 'nieto de MUESTREAR (plazo)'
 $grandchild=Read-CompletePid (Join-Path $fixture.session 'privado\round-1\muestreo\nieto.pid')
 Wait-Until {$controller.process.HasExited} 40 'salida por plazo'
 Wait-Until {$null -eq (Get-Process -Id $hung -ErrorAction SilentlyContinue)} 15 'cierre de MUESTREAR por el plazo'
 Wait-Until {$null -eq (Get-Process -Id $grandchild -ErrorAction SilentlyContinue)} 15 'cierre del nieto por el plazo'
 $code=$controller.process.ExitCode
 Close-TandaOwned $controller
 Require ($code -eq 0 -and ([IO.File]::ReadAllText($controller.log+'.stdout.txt')) -match 'CONTROLADOR_FIN plazo' -and -not (Test-Path -LiteralPath (Join-Path $fixture.out 'arbol'))) 'El plazo no cerró el controlador'
 # ===== Ronda excedida: resultado de fallo y salida con error =====
 $fixture=New-Fixture 'excedida'
 $controller=Start-TestController $fixture (New-TestPayload $fixture -Seconds 1 -Grace 2)
 Request-Round $fixture 'round-1'
 [IO.File]::WriteAllText((Join-Path $fixture.evidence 'perf\round-1\fake-modo.txt'),'cuelga')
 [IO.File]::WriteAllText((Join-Path $fixture.evidence 'perf\round-1\root-info.json'),$identity)
 Wait-Until {$controller.process.HasExited} 40 'salida por ronda excedida'
 $code=$controller.process.ExitCode;Close-TandaOwned $controller
 $result=Read-CompleteJson (Join-Path $fixture.out 'round-1\sampler-result.json')
 Require ($code -eq 1 -and $result.code -eq 124 -and (Test-Path -LiteralPath (Join-Path $fixture.out 'round-1\hashes.json'))) 'La ronda excedida no dejó resultado de fallo'
 # ===== MUESTREAR que falla: su código llega a sampler-result.json =====
 $fixture=New-Fixture 'falla'
 $controller=Start-TestController $fixture (New-TestPayload $fixture -Seconds 1)
 Request-Round $fixture 'round-1'
 [IO.File]::WriteAllText((Join-Path $fixture.evidence 'perf\round-1\fake-modo.txt'),'falla')
 Wait-Until {Test-Path -LiteralPath (Join-Path $fixture.out 'round-1\hashes.json')} 30 'fin de la ronda fallida'
 Require ((Read-CompleteJson (Join-Path $fixture.out 'round-1\sampler-result.json')).code -eq 3) 'El código de MUESTREAR no llegó a sampler-result.json'
 $null=Stop-TestController $controller
 # ===== Carga alterada o truncada: no se ejecuta nada =====
 $fixture=New-Fixture 'alterada'
 $payload=New-TestPayload $fixture
 $hash=Get-TandaPayloadSha256 $payload
 $tampered=$payload.Replace('GRAPHICS_DISABLED','GRAPHICS_ENABLED')
 Require ($tampered -cne $payload) 'La alteración de prueba no cambió la carga'
 Require (Test-Throws {$null=Start-TestController $fixture $tampered -Hash $hash} '*carga alterada o truncada*') 'Una carga alterada se ejecutó'
 Require (Test-Throws {$null=Start-TestController $fixture $payload.Substring(0,$payload.Length-30) -Hash $hash -Ready 6} '*') 'Una carga truncada se ejecutó'
 Start-Sleep -Seconds 2
 Require (-not (Test-Path -LiteralPath (Join-Path $fixture.out 'controlador.json')) -and -not (Test-Path -LiteralPath (Join-Path $fixture.out 'arbol')) -and -not (Test-Path -LiteralPath (Join-Path $fixture.out 'temp'))) 'Una carga rechazada dejó rastro'
 # ===== Kit alterado tras fijar el hash: el controlador no copia =====
 $fixture=New-Fixture 'kit-alterado'
 $payload=New-TestPayload $fixture
 $target=Join-Path $fixture.kit 'vantare-v2\native\pruebas-rune\muestreador\FAMILIA.ps1'
 [IO.File]::AppendAllText($target,'# alterado')
 Require (Test-Throws {$null=Start-TestController $fixture $payload} '*ARBOL: hash distinto en el kit*') 'El kit alterado se copió'
 Require (-not (Test-Path -LiteralPath (Join-Path $fixture.out 'arbol'))) 'El árbol de un arranque fallido quedó en el PC'
 # ===== Árbol alterado después del «listo»: la ronda no arranca =====
 $fixture=New-Fixture 'arbol-alterado'
 $controller=Start-TestController $fixture (New-TestPayload $fixture -Seconds 1)
 [IO.File]::AppendAllText((Join-Path $fixture.out 'arbol\vantare-v2\native\pruebas-rune\muestreador\Captura.cs'),'// alterado')
 Request-Round $fixture 'round-1'
 Wait-Until {$controller.process.HasExited} 30 'salida por árbol alterado'
 $code=$controller.process.ExitCode;Close-TandaOwned $controller
 Require ($code -eq 1 -and -not (Test-Path -LiteralPath (Join-Path $fixture.out 'round-1\muestreo')) -and (Read-CompleteJson (Join-Path $fixture.out 'round-1\sampler-result.json')).code -eq 126) 'El árbol alterado no abortó la ronda con resultado de fallo'
 # ===== Fichero sobrante en el árbol =====
 $fixture=New-Fixture 'arbol-sobrante'
 $controller=Start-TestController $fixture (New-TestPayload $fixture -Seconds 1)
 [IO.File]::WriteAllText((Join-Path $fixture.out 'arbol\bin\extra.dll'),'x')
 Request-Round $fixture 'round-1'
 Wait-Until {$controller.process.HasExited} 30 'salida por fichero sobrante'
 $code=$controller.process.ExitCode;Close-TandaOwned $controller
 Require ($code -eq 1 -and ([IO.File]::ReadAllText($controller.log+'.stdout.txt')) -match 'fichero sobrante') 'Un fichero sobrante en el árbol no abortó'
 # ===== Cierre SIN rondas (-SoloCadena real): el controlador borra su arbol y TEMP (cierre del 2-dic: «el arbol elevado sigue en el PC») =====
 # Con el cierre de PRODUCCION (Close-TandaController: EOF y espera) y la comprobacion de fin real del servidor.
 function Test-TreeGone($Fixture){-not (Test-Path -LiteralPath (Join-Path $Fixture.out 'arbol')) -and -not (Test-Path -LiteralPath (Join-Path $Fixture.out 'temp'))}
 function Get-LocalEndCheck($Fixture,[int]$Seconds){(New-TandaControllerEndCheckCode $remote $Seconds).Replace('C:/VantareQA',$Fixture.qa.Replace('\','/'))}
 $fixture=New-Fixture 'sin-rondas'
 $controller=Start-TestController $fixture (New-TestPayload $fixture -Seconds 3)
 Require ((Test-Path -LiteralPath (Join-Path $fixture.out 'arbol')) -and (Test-Path -LiteralPath (Join-Path $fixture.out 'temp'))) 'Sin rondas: el arbol o TEMP no existen antes de cerrar'
 # El controlador se registra (PID + hora de creacion + SID + tanda) para el barrido de huerfanos, y retira su registro al salir.
 $registration=Join-Path $fixture.session ('privado\procesos\'+$controller.ready.pid+'.json')
 Require (Test-Path -LiteralPath $registration) 'El controlador no se registro para el barrido de huerfanos'
 $entry=Get-Content -LiteralPath $registration -Raw|ConvertFrom-Json -AsHashtable
 Require ($entry.pid -eq $controller.ready.pid -and $entry.kind -ceq 'controlador' -and $entry.tanda -ceq "tanda-$stamp" -and $entry.sid -match '^S-1-5-' -and ([DateTime]::Parse($entry.started_utc).ToUniversalTime()-[DateTime]::Parse($controller.ready.started_utc).ToUniversalTime()).TotalSeconds -lt 2) "El registro del controlador no es el esperado: $($entry|ConvertTo-Json -Compress)"
 $clock=[Diagnostics.Stopwatch]::StartNew()
 Close-TandaController $controller 60
 Require (-not (Test-Path -LiteralPath $registration)) 'El controlador no retiro su registro al salir'
 Require ($controller.exit_code -eq 0 -and ([IO.File]::ReadAllText($controller.log+'.stdout.txt')) -match 'CONTROLADOR_FIN eof' -and (Test-TreeGone $fixture)) 'Sin rondas: el controlador no borro su arbol y TEMP al cerrar'
 Require ((Invoke-Expression (Get-LocalEndCheck $fixture 20)) -ceq 'ok') 'Sin rondas: la comprobacion de fin no dio ok'
 # Parada POR FICHERO (privado\parar, la que deja el servidor por SSH): no depende de que sshd propague el EOF de stdin.
 $fixture=New-Fixture 'parada-fichero'
 $controller=Start-TestController $fixture (New-TestPayload $fixture -Seconds 3)
 $stopCode=(New-TandaControllerStopCode $remote).Replace('C:\VantareQA',$fixture.qa)
 Require ((Invoke-Expression $stopCode) -ceq 'ok' -and (Test-Path -LiteralPath (Join-Path $fixture.session 'privado\parar'))) 'La parada por fichero no se dejo'
 Wait-Until {$controller.process.HasExited} 20 'salida por parada por fichero (con stdin abierto)'
 $stoppedCode=$controller.process.ExitCode;Close-TandaOwned $controller
 Require ($stoppedCode -eq 0 -and ([IO.File]::ReadAllText($controller.log+'.stdout.txt')) -match 'CONTROLADOR_FIN parada' -and (Test-TreeGone $fixture)) 'La parada por fichero no cerro y limpio el controlador'
 Require (Test-Throws {$null=New-TandaControllerStopCode 'C:/VantareQA/otra'} 'QA_CONTROLADOR: ruta de tanda no autorizada') 'La parada acepto una ruta no autorizada'
 # Atributos solo-lectura/oculto/sistema (lo que deja un sellado o un antivirus): se limpian antes de borrar.
 $fixture=New-Fixture 'atributos'
 $controller=Start-TestController $fixture (New-TestPayload $fixture -Seconds 3)
 foreach($item in Get-ChildItem -LiteralPath (Join-Path $fixture.out 'arbol') -Recurse -File -Force){$item.Attributes=[IO.FileAttributes]'ReadOnly,Hidden,System'}
 Close-TandaController $controller 60
 Require ($controller.exit_code -eq 0 -and (Test-TreeGone $fixture)) 'Con atributos ReadOnly/Hidden/System el controlador no borro su arbol'
 # Un fichero abierto un instante (antivirus, compilador): el reintento acotado lo borra.
 $fixture=New-Fixture 'fichero-abierto'
 $controller=Start-TestController $fixture (New-TestPayload $fixture -Seconds 3)
 $locked=[IO.File]::Open((Join-Path $fixture.out 'temp\bloqueado.tmp'),[IO.FileMode]::Create,[IO.FileAccess]::ReadWrite,[IO.FileShare]::None)
 try{
  $controller.process.StandardInput.Close()
  Start-Sleep -Seconds 2
 }finally{$locked.Dispose()}
 Wait-Until {$controller.process.HasExited} 30 'salida con un fichero abierto un instante'
 $retryCode=$controller.process.ExitCode;Close-TandaOwned $controller
 $retryLog=Get-ControllerLog $fixture
 Require ($retryCode -eq 0 -and (Test-TreeGone $fixture) -and $retryLog -match 'limpieza intento 1') "Un fichero abierto un instante no se reintento hasta borrarlo (codigo $retryCode)"
 # Un fichero que NO se suelta: el controlador sale con 1 y dice QUE ruta y POR QUE (stdout, controlador.log y la comprobacion del servidor).
 $fixture=New-Fixture 'fichero-bloqueado'
 $controller=Start-TestController $fixture (New-TestPayload $fixture -Seconds 3)
 $locked=[IO.File]::Open((Join-Path $fixture.out 'temp\bloqueado.tmp'),[IO.FileMode]::Create,[IO.FileAccess]::ReadWrite,[IO.FileShare]::None)
 try{
  Close-TandaController $controller 60
  $blockedOut=[IO.File]::ReadAllText($controller.log+'.stdout.txt')
  $blockedLog=Get-ControllerLog $fixture
  Require ($controller.exit_code -eq 1 -and $blockedOut -match 'CONTROLADOR_ERROR arbol elevado sin borrar: temp: .*\(quedan: \.\\temp\\bloqueado\.tmp' -and $blockedOut -match 'CONTROLADOR_FIN eof') "Un fichero bloqueado no se informo con ruta y motivo: [$blockedOut]"
  Require ($blockedLog -match 'arbol/temp sin borrar: temp: .*\(quedan: \.\\temp\\bloqueado\.tmp' -and $blockedLog -match 'limpieza intento 8') 'controlador.log no recoge la ruta ni los 8 intentos'
  $endMessage='';try{$null=Invoke-Expression (Get-LocalEndCheck $fixture 5)}catch{$endMessage=$_.Exception.Message}
  Require ($endMessage -match 'QA_CONTROLADOR: sigue en el PC tras cerrar el controlador: temp' -and $endMessage -match 'controlador\.log: .*limpieza intento') "La comprobacion de fin no dijo que queda ni por que: [$endMessage]"
 }finally{$locked.Dispose()}
 Require (Test-Throws {$null=New-TandaControllerEndCheckCode $remote 1} 'QA_CONTROLADOR: plazo de la comprobacion fuera de contrato') 'La comprobacion de fin acepto un plazo fuera de contrato'
 # ===== Entorno con prefijo de riesgo fuera de la lista vaciada =====
 $fixture=New-Fixture 'entorno'
 Require (Test-Throws {$null=Start-TestController $fixture (New-TestPayload $fixture) @{COMPLUS_SONDA_PRUEBA='1'}} '*ENTORNO: quedan variables con prefijo de riesgo*') 'Una variable COMPLUS_* pasó la comprobación de entorno'
 Require (-not (Test-Path -LiteralPath (Join-Path $fixture.out 'controlador.json'))) 'El entorno rechazado dejó controlador.json'
 # ===== Modo real en el servidor: GRAPHICS_DISABLED =====
 if($env:COMPUTERNAME -ieq 'SAPPHIREOS' -or $env:VANTARE_SIN_GRAFICOS -eq '1'){
  $fixture=New-Fixture 'real'
  Require (Test-Throws {$null=Start-TestController $fixture (New-TestPayload $fixture -Mode real -Seconds 65 -Grace 40)} '*GRAPHICS_DISABLED*') 'El modo real arrancó en el servidor'
 }
 Require (@(Get-EtwSessions) -notcontains $stale) 'Quedó la sesión ETW huérfana de este ensayo'
}finally{
 foreach($h in $script:handles){try{if(-not $h.process.HasExited){Close-TandaOwned $h}}catch{}}
 foreach($name in @($foreign)){if($name){$null=& logman.exe stop $name -ets 2>&1}}
 foreach($path in Get-ChildItem -LiteralPath $work -Recurse -Force -Attributes ReparsePoint -ErrorAction SilentlyContinue){try{$path.Delete()}catch{}}
 if($env:PROBAR_CONSERVAR){Write-Warning "Ensayo conservado en $work"}else{Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue}
}
'PASS: controlador elevado real (5.1, arranque por hash, Job, árbol verificado, pedidos acotados, evidencia intacta, hashes.json, EOF/plazo/ronda excedida, carga/kit/árbol alterados, entorno hostil); sin GPU ni PC'
