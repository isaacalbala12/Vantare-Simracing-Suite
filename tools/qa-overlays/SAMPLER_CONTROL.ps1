# SAMPLER_CONTROL.ps1 -- controlador elevado del sampler de la tanda (ISA-2365). Solo ASCII; Windows PowerShell 5.1.
# NO se ejecuta con -File sobre el kit: el servidor lo manda por stdin (CONTROLADOR_TANDA.ps1), verificado por su SHA-256 en
# el arranque, precedido de $P (parametros de la tanda) y de las funciones de comprobacion de ACL. Vive lo que dura la
# sesion SSH: sale en EOF de stdin, al llegar el plazo (limite_epoch) o ante cualquier error. No hay tarea Highest.
#
# Que hace (y nada mas):
#  1. Comprueba entorno cerrado, token de Administradores, PowerShell 5.1 y las carpetas de la tanda (solo-administradores).
#  2. Crea TEMP solo-administradores, mete este proceso en un Job que cierra todo su arbol al terminar y para las
#     sesiones ETW vantare141-*/vantare-sonda-* huerfanas.
#  3. COPIA los ficheros elevados del kit a salida-elevada\arbol (atomica, solo-administradores), verifica su hash contra el
#     que fijo el servidor y SOLO ejecuta esa copia (hash re-verificado antes de cada ronda; se rechazan sobrantes).
#  4. Atiende el pedido de cada ronda: evidence\perf\<id>\sampler-pedido.json (<= 256 B, solo {"id":"<id>"}), solo el id
#     SIGUIENTE del manifiesto y una sola vez. Segundos y opciones salen de $P, nunca del pedido. No escribe, borra ni renombra
#     nada en evidence (junctions) y rechaza reparse points.
#  5. Lanza MUESTREAR.ps1 de la copia con entorno de lista blanca, copia a salida-elevada\<id> una identidad validada de
#     root-info.json, y deja resultados, sampler-result.json y hashes.json en salida-elevada\<id>.
$ErrorActionPreference='Stop'
Set-StrictMode -Version Latest
$script:Code=1
$script:Reason='error'
$script:Out=$null
$script:Arbol=$null
$script:Job=[IntPtr]::Zero
$script:CompiledAssemblies=@{}
$script:Utf8=New-Object Text.UTF8Encoding $false
function Write-Line([string]$Text){[Console]::Out.WriteLine($Text);[Console]::Out.Flush()}
function Add-Log([string]$Text){
 if(-not $script:Out){return}
 try{[IO.File]::AppendAllText((Join-Path $script:Out 'controlador.log'),([DateTime]::UtcNow.ToString('o')+' '+$Text+"`r`n"))}catch{}
}
# Un rechazo repetido (el fichero sigue igual) se anota una sola vez.
$script:Noted=@{}
function Add-LogOnce([string]$Key,[string]$Text){if(-not $script:Noted.ContainsKey($Key)){$script:Noted[$Key]=$true;Add-Log $Text}}
function Write-Atomic([string]$Path,[string]$Text){
 $temporary=$Path+'.'+[guid]::NewGuid().ToString('N')+'.tmp'
 [IO.File]::WriteAllText($temporary,$Text,$script:Utf8)
 [IO.File]::Move($temporary,$Path)
}
function Get-Sha256([string]$Path){(Get-FileHash -LiteralPath $Path -Algorithm SHA256).Hash.ToLowerInvariant()}
# --- 1) entorno cerrado ($fixed y Assert-ElevatedEnvironment vienen de ENTORNO_ELEVADO.ps1, delante de este codigo) ---
# --- hijos: entorno de LISTA BLANCA (valores fijos + variables benignas de la propia cuenta) ---
$passThrough='ALLUSERSPROFILE','APPDATA','COMPUTERNAME','LOCALAPPDATA','NUMBER_OF_PROCESSORS','OS','PROCESSOR_ARCHITECTURE','ProgramData',
 'ProgramFiles','ProgramFiles(x86)','ProgramW6432','CommonProgramFiles','CommonProgramFiles(x86)','CommonProgramW6432','PUBLIC','SystemDrive','USERDOMAIN','USERNAME','USERPROFILE'
function Set-ChildEnvironment($Info){
 $Info.EnvironmentVariables.Clear()
 foreach($name in $fixed.Keys){$Info.EnvironmentVariables[$name]=$fixed[$name]}
 foreach($name in $passThrough){$value=[Environment]::GetEnvironmentVariable($name);if($value){$Info.EnvironmentVariables[$name]=$value}}
 $Info.EnvironmentVariables['TEMP']=$env:TEMP
 $Info.EnvironmentVariables['TMP']=$env:TEMP
}
function Start-Child([string]$Exe,[string]$Arguments){
 $info=New-Object Diagnostics.ProcessStartInfo $Exe
 $info.Arguments=$Arguments;$info.UseShellExecute=$false;$info.CreateNoWindow=$true
 $info.RedirectStandardOutput=$true;$info.RedirectStandardError=$true
 Set-ChildEnvironment $info
 [Diagnostics.Process]::Start($info)
}
function Invoke-Child([string]$Exe,[string]$Arguments,[int]$Milliseconds){
 $process=Start-Child $Exe $Arguments
 $stdout=$process.StandardOutput.ReadToEndAsync();$null=$process.StandardError.ReadToEndAsync()
 # Sin terminacion propia: si no acaba, el Job lo cierra con el controlador.
 if(-not $process.WaitForExit($Milliseconds)){throw ('HIJO: sin terminar '+[IO.Path]::GetFileName($Exe))}
 @{code=$process.ExitCode;out=$stdout.Result}
}
# --- 2) TEMP solo-administradores, Job y sesiones ETW ---
$adminOnlySddl='O:BAG:SYD:PAI(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)'
function Import-ControllerType {
 param([string]$Name,[string]$Source)
 $parameters=New-Object System.CodeDom.Compiler.CompilerParameters
 $parameters.CompilerOptions='/optimize+ /debug-'
 $parameters.GenerateInMemory=$false
 $parameters.OutputAssembly=Join-Path $env:TEMP ('controlador-'+$Name+'-'+[guid]::NewGuid().ToString('N')+'.dll')
 $parameters.ReferencedAssemblies.AddRange([string[]]@('System.dll'))
 $compiled=(New-Object Microsoft.CSharp.CSharpCodeProvider).CompileAssemblyFromSource($parameters,[string[]]@($Source))
 if($compiled.Errors.HasErrors){throw ('JOB: no compila '+$Name)}
 try{
  $bytes=[IO.File]::ReadAllBytes($compiled.PathToAssembly)
  $script:CompiledAssemblies[$Name]=[BitConverter]::ToString([Security.Cryptography.SHA256]::Create().ComputeHash($bytes)).Replace('-','').ToLowerInvariant()
  $null=[Reflection.Assembly]::Load($bytes)
 }finally{Remove-Item -LiteralPath $compiled.PathToAssembly -Force -ErrorAction SilentlyContinue}
}
$jobSource=@'
using System;
using System.Runtime.InteropServices;
public static class TandaJob {
 [StructLayout(LayoutKind.Sequential)] struct BASIC {public long a; public long b; public uint LimitFlags; public UIntPtr c; public UIntPtr d; public uint e; public UIntPtr f; public uint g; public uint h;}
 [StructLayout(LayoutKind.Sequential)] struct IOC {public ulong a; public ulong b; public ulong c; public ulong d; public ulong e; public ulong f;}
 [StructLayout(LayoutKind.Sequential)] struct EXT {public BASIC Basic; public IOC Io; public UIntPtr p; public UIntPtr j; public UIntPtr pp; public UIntPtr pj;}
 [DllImport("kernel32.dll", SetLastError=true)] static extern IntPtr CreateJobObject(IntPtr attributes, string name);
 [DllImport("kernel32.dll", SetLastError=true)] static extern bool SetInformationJobObject(IntPtr job, int kind, ref EXT info, uint length);
 [DllImport("kernel32.dll", SetLastError=true)] static extern bool AssignProcessToJobObject(IntPtr job, IntPtr process);
 [DllImport("kernel32.dll")] static extern IntPtr GetCurrentProcess();
 // Job con cierre del arbol al soltar el ultimo handle: este proceso y todo lo que lance quedan dentro.
 public static IntPtr JoinNewJob() {
  IntPtr job = CreateJobObject(IntPtr.Zero, null);
  if (job == IntPtr.Zero) throw new Exception("job");
  EXT ext = new EXT(); ext.Basic.LimitFlags = 0x2000;
  if (!SetInformationJobObject(job, 9, ref ext, (uint)Marshal.SizeOf(typeof(EXT)))) throw new Exception("job info");
  if (!AssignProcessToJobObject(job, GetCurrentProcess())) throw new Exception("job assign");
  return job;
 }
}
'@
# Lectura de ficheros de EVIDENCIA con tiempo limite. Un proceso del usuario puede poner un oplock (bloqueo oportunista) sobre
# sampler-pedido.json o root-info.json: abrirlo para leer queda bloqueado hasta que el dueno lo libere y, si el bucle principal
# esperase ahi, dejaria de vigilar el plazo y el EOF de stdin. La lectura va en una tarea aparte: si no termina en timeoutMs el
# bucle sigue (una sola tarea pendiente por ruta, sin acumular hilos) y la reutiliza cuando acaba.
$ioSource=@'
using System;
using System.Collections.Generic;
using System.IO;
using System.Runtime.InteropServices;
using System.Text;
using System.Threading.Tasks;
using Microsoft.Win32.SafeHandles;
public sealed class TandaLinkException : IOException { public TandaLinkException(string message) : base(message) {} }
public static class TandaIo {
 [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
 static extern uint GetFinalPathNameByHandleW(SafeFileHandle handle, StringBuilder buffer, uint length, uint flags);
 [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
 static extern SafeFileHandle CreateFileW(string name, uint access, uint share, IntPtr security, uint disposition, uint flags, IntPtr template);
 [StructLayout(LayoutKind.Sequential)]
 struct ByHandleInfo { public uint Attributes; public uint CreatedLow, CreatedHigh, AccessedLow, AccessedHigh, WrittenLow, WrittenHigh; public uint Volume, SizeHigh, SizeLow, Links, IndexHigh, IndexLow; }
 [DllImport("kernel32.dll", SetLastError = true)]
 static extern bool GetFileInformationByHandle(SafeFileHandle handle, out ByHandleInfo info);
 [DllImport("kernel32.dll")]
 static extern uint GetFileType(SafeFileHandle handle);
 static string FinalPath(SafeFileHandle handle) {
  StringBuilder buffer = new StringBuilder(2048);
  uint length = GetFinalPathNameByHandleW(handle, buffer, (uint)buffer.Capacity, 0);
  if (length == 0 || length >= buffer.Capacity) throw new IOException("ruta final no disponible");
  string text = buffer.ToString();
  if (text.StartsWith(@"\\?\UNC\", StringComparison.Ordinal)) return @"\\" + text.Substring(8);
  if (text.StartsWith(@"\\?\", StringComparison.Ordinal)) return text.Substring(4);
  return text;
 }
 // Ruta canonica (sin enlaces ni nombres cortos) de un directorio de confianza: base para calcular la ruta esperada de un fichero.
 public static string FinalDirectory(string directory) {
  using (SafeFileHandle handle = CreateFileW(directory, 0, 7, IntPtr.Zero, 3, 0x02000000, IntPtr.Zero)) {
   if (handle.IsInvalid) throw new IOException("directorio no abrible");
   return FinalPath(handle);
  }
 }
 static readonly Dictionary<string, Task<string>> Pending = new Dictionary<string, Task<string>>(StringComparer.OrdinalIgnoreCase);
 static string Read(string path, int max, string expected) {
  // Apertura propia (nivel de suplantacion solo de identificacion). Se abre PRIMERO y se comprueba DESPUES sobre el handle: un
  // enlace o junction cambiado entre una comprobacion previa y la apertura (el trabajador escribe en evidence) deja otra ruta
  // final; un fichero con mas de un enlace duro o que no es de disco tampoco es el que se esperaba.
  using (SafeFileHandle handle = CreateFileW(path, 0x80000000u, 7, IntPtr.Zero, 3, 0x00000080u | 0x00100000u | 0x00010000u, IntPtr.Zero)) {
   if (handle.IsInvalid) throw new IOException("apertura fallida (" + Marshal.GetLastWin32Error() + ")");
   if (GetFileType(handle) != 1) throw new TandaLinkException("no es un fichero de disco");
   ByHandleInfo info;
   if (!GetFileInformationByHandle(handle, out info)) throw new IOException("sin informacion del fichero");
   if (info.Links != 1 || (info.Attributes & 0x10u) != 0) throw new TandaLinkException("fichero con enlaces duros o directorio");
   if (expected != null && !string.Equals(FinalPath(handle), expected, StringComparison.OrdinalIgnoreCase)) throw new TandaLinkException("la ruta abierta no es la esperada");
   using (FileStream stream = new FileStream(handle, FileAccess.Read)) {
   if (stream.Length > max) return null;
   byte[] buffer = new byte[(int)stream.Length]; int count = 0;
   while (count < buffer.Length) { int read = stream.Read(buffer, count, buffer.Length - count); if (read <= 0) break; count += read; }
   return new UTF8Encoding(false).GetString(buffer, 0, count).TrimStart((char)0xFEFF);
   }
  }
 }
 // state: 0 = sigue pendiente (oplock), 1 = leido, 2 = mayor que max, 3 = error, 4 = la ruta abierta no es la esperada (enlace).
 public static string ReadSmall(string path, int max, int timeoutMs, out int state) { return ReadSmall(path, max, timeoutMs, null, out state); }
 public static string ReadSmall(string path, int max, int timeoutMs, string expected, out int state) {
  Task<string> task;
  lock (Pending) { if (!Pending.TryGetValue(path, out task)) { task = Task.Run(() => Read(path, max, expected)); Pending[path] = task; } }
  bool done;
  try { done = task.Wait(timeoutMs); } catch (AggregateException) { done = true; }
  if (!done) { state = 0; return null; }
  lock (Pending) { Pending.Remove(path); }
  if (task.IsFaulted && task.Exception != null && task.Exception.InnerException is TandaLinkException) { state = 4; return null; }
  if (task.IsFaulted || task.IsCanceled) { state = 3; return null; }
  string text = task.Result;
  if (text == null) { state = 2; return null; }
  state = 1; return text;
 }
}
'@
function Stop-OwnedEtw {
 # Solo las sesiones propias, por nombre exacto: vantare141-<guid> (MUESTREAR) y vantare-sonda-<guid>.
 # La consulta a veces falla un instante si otra sesion ETW se esta creando o parando: se repite antes de rendirse
 # (una lista vacia no es posible: el sistema siempre tiene sesiones propias).
 for($attempt=1;$attempt -le 4;$attempt++){
  $result=Invoke-Child 'C:\WINDOWS\System32\logman.exe' 'query -ets' 20000
  if($result.code -eq 0 -and $result.out.Trim()){break}
  Add-Log ('ETW consulta intento '+$attempt+' codigo '+$result.code)
  if($attempt -eq 4){throw 'ETW: no se pudo consultar las sesiones propias'}
  Start-Sleep -Milliseconds 300
 }
 $stopped=0
 foreach($line in ($result.out -split "`r?`n")){
  $name=($line.Trim() -split '\s+')[0]
  if($name -cmatch '\A(vantare141|vantare-sonda)-[0-9a-f]{32}\z'){
   $stop=Invoke-Child 'C:\WINDOWS\System32\logman.exe' ('stop '+$name+' -ets') 20000
   Add-Log ('ETW parada '+$name+' codigo '+$stop.code)
   $stopped++
  }
 }
 $stopped
}
# --- 3) arbol elevado: copia verificada ---
function Resolve-Relative([string]$Base,[string]$Relative){
 if($Relative -cnotmatch '\A[A-Za-z0-9_][A-Za-z0-9_./-]*\z' -or $Relative.Contains('..') -or $Relative.Contains('//')){throw "ARBOL: ruta no valida $Relative"}
 Join-Path $Base $Relative.Replace('/','\')
}
function Copy-VerifiedTree([string]$Kit,[string]$Arbol){
 foreach($file in @($P.files)){
  $source=Resolve-Relative $Kit $file.path
  for($entry=$source;$entry.Length -gt $Kit.Length;$entry=[IO.Path]::GetDirectoryName($entry)){Assert-TandaAdminOnlyItem $entry}
  $bytes=[IO.File]::ReadAllBytes($source)
  $digest=[BitConverter]::ToString([Security.Cryptography.SHA256]::Create().ComputeHash($bytes)).Replace('-','').ToLowerInvariant()
  if($digest -cne $file.sha256){throw "ARBOL: hash distinto en el kit para $($file.path)"}
  $target=Resolve-Relative $Arbol $file.path
  $null=New-Item -ItemType Directory -Path ([IO.Path]::GetDirectoryName($target)) -Force
  $stream=[IO.File]::Open($target,[IO.FileMode]::CreateNew,[IO.FileAccess]::Write)
  try{$stream.Write($bytes,0,$bytes.Length)}finally{$stream.Dispose()}
 }
}
# Lo que crea esta sesion queda a nombre de la cuenta: propietario Administradores (por SID, icacls por ruta literal).
function Set-AdminOwner([string]$Path){
 $result=Invoke-Child 'C:\WINDOWS\System32\icacls.exe' ('"'+$Path+'" /setowner *S-1-5-32-544 /T /C /Q') 60000
 if($result.code){throw 'ARBOL: no se pudo asignar el propietario Administradores'}
}
# Antes de cada ronda: solo-administradores, ningun sobrante y todos los hashes del servidor.
function Assert-Arbol {
 $expected=@{}
 foreach($file in @($P.files)){$expected[(Resolve-Relative $script:Arbol $file.path).ToLowerInvariant()]=$file.sha256}
 foreach($directory in @(Get-ChildItem -LiteralPath $script:Arbol -Directory -Recurse -Force)){Assert-TandaAdminOnlyItem $directory.FullName}
 $seen=0
 foreach($item in @(Get-ChildItem -LiteralPath $script:Arbol -File -Recurse -Force)){
  $key=$item.FullName.ToLowerInvariant()
  if(-not $expected.ContainsKey($key)){throw 'ARBOL: fichero sobrante'}
  Assert-TandaAdminOnlyItem $item.FullName
  if((Get-Sha256 $item.FullName) -cne $expected[$key]){throw ('ARBOL: hash distinto en la copia: '+$item.Name)}
  $seen++
 }
 if($seen -ne @($P.files).Count){throw 'ARBOL: faltan ficheros'}
}
# --- 4) pedido y root-info, siempre de solo lectura sobre evidence ---
function Test-ReparseChain([string]$Path,[string]$Stop){
 for($entry=$Path;$entry -and $entry.Length -ge $Stop.Length;$entry=[IO.Path]::GetDirectoryName($entry)){
  if([IO.File]::Exists($entry) -or [IO.Directory]::Exists($entry)){
   if([IO.File]::GetAttributes($entry) -band [IO.FileAttributes]::ReparsePoint){return $true}
  }
 }
 $false
}
$script:ReadState=3
$script:Cycles=0
$script:SessionFinal=$null
function Read-SmallFile([string]$Path,[int]$Max){
 # Ruta final esperada = ruta canonica del directorio de sesion (solo administradores) + el resto: se comprueba sobre el
 # handle ya abierto, no antes (un enlace cambiado entre comprobar y abrir no se sigue).
 if(-not $script:SessionFinal){$script:SessionFinal=[TandaIo]::FinalDirectory($script:Session)}
 if(-not $Path.StartsWith($script:Session+'\',[StringComparison]::OrdinalIgnoreCase)){throw 'fichero fuera de la sesion'}
 $expected=$script:SessionFinal+$Path.Substring($script:Session.Length)
 $state=0
 $text=[TandaIo]::ReadSmall($Path,$Max,1000,$expected,[ref]$state)
 $script:ReadState=$state
 if($state -eq 0){Add-LogOnce ('o'+$Path) ('lectura de evidencia sin completar (oplock?): '+[IO.Path]::GetFileName($Path))}
 $text
}
function Test-RoundRequest([string]$Id){
 $path=Join-Path $script:Evidence ('perf\'+$Id+'\sampler-pedido.json')
 try{
  if(-not [IO.File]::Exists($path)){return $false}
  if(Test-ReparseChain $path $script:Session){Add-LogOnce ('p'+$Id+'enlace') "pedido rechazado (enlace) $Id";return $false}
  $text=Read-SmallFile $path 256
  if($script:ReadState -eq 2){Add-LogOnce ('p'+$Id+'grande') "pedido rechazado (>256 B) $Id";return $false}
  if($script:ReadState -eq 4){Add-LogOnce ('p'+$Id+'ruta') "pedido rechazado (la ruta abierta no es la esperada) $Id";return $false}
  if($script:ReadState -ne 1){return $false}
  if($text -cmatch ('\A\s*\{\s*"id"\s*:\s*"'+[regex]::Escape($Id)+'"\s*\}\s*\z')){return $true}
  Add-LogOnce ('p'+$Id+'contenido') "pedido rechazado (contenido) $Id"
 }catch{Add-Log ('pedido no legible '+$Id+': '+$_.Exception.Message)}
 $false
}
# Identidad del host medido: solo estos campos y con este formato; la copia validada es la que lee MUESTREAR.
function Get-RootIdentity([string]$Id){
 $path=Join-Path $script:Evidence ('perf\'+$Id+'\root-info.json')
 try{
  if(-not [IO.File]::Exists($path) -or (Test-ReparseChain $path $script:Session)){return $null}
  $text=Read-SmallFile $path 4096
  if($script:ReadState -ne 1){return $null}
  $data=$text|ConvertFrom-Json
  if($data.process_id -isnot [int] -or $data.process_id -le 0 -or [string]$data.created_utc -cnotmatch '\A[0-9TZ:.+\-]{10,40}\z' -or
     [string]$data.image_name -cnotmatch '\A[A-Za-z0-9._-]{1,64}\z' -or [string]$data.image_sha256 -cnotmatch '\A[0-9a-fA-F]{64}\z' -or
     (-not ($data.start_qpc -is [int] -or $data.start_qpc -is [long]))){Add-LogOnce ('r'+$Id) "root-info rechazado $Id";return $null}
  $created=[DateTime]::Parse([string]$data.created_utc,[Globalization.CultureInfo]::InvariantCulture,[Globalization.DateTimeStyles]::AdjustToUniversal)
  [ordered]@{process_id=[int]$data.process_id;created_utc=$created.ToString('o');image_name=[string]$data.image_name;image_sha256=([string]$data.image_sha256).ToLowerInvariant();start_qpc=[long]$data.start_qpc}
 }catch{$null}
}
# hashes.json lista todos los ficheros de la ronda (SHA-256). sampler-result.json es la senal de 'terminado': se escribe
# DESPUES y su hash entra en la lista desde su texto (mismos bytes), asi quien lo ve ya encuentra hashes.json completo.
function Write-RoundResult([string]$Directory,[int]$Code){
 $text=ConvertTo-Json -Compress -InputObject @{code=$Code;finished=$true;role='PresentMon/ETW only'}
 $digest=[BitConverter]::ToString([Security.Cryptography.SHA256]::Create().ComputeHash($script:Utf8.GetBytes($text))).Replace('-','').ToLowerInvariant()
 Write-Hashes $Directory @{'sampler-result.json'=$digest}
 Write-Atomic (Join-Path ([IO.Path]::GetFullPath($Directory)) 'sampler-result.json') $text
}
function Write-Hashes([string]$Directory,[hashtable]$Extra=@{}){
 $root=[IO.Path]::GetFullPath($Directory)
 $rows=@()
 foreach($item in @(Get-ChildItem -LiteralPath $root -File -Recurse -Force)){
  if($item.Attributes -band [IO.FileAttributes]::ReparsePoint){throw 'HASHES: enlace en la salida'}
  if($item.Name -ceq 'hashes.json' -and $item.DirectoryName -ceq $root){continue}
  $rows+=,[ordered]@{path=$item.FullName.Substring($root.Length+1).Replace('\','/');sha256=(Get-Sha256 $item.FullName)}
 }
 foreach($key in $Extra.Keys){$rows+=,[ordered]@{path=$key;sha256=[string]$Extra[$key]}}
 Write-Atomic (Join-Path $root 'hashes.json') (ConvertTo-Json -InputObject @($rows) -Compress)
}
function Start-Round($Round){
 Assert-Arbol
 Assert-TandaNoReparseChain 'C:\WINDOWS\System32\WindowsPowerShell\v1.0\powershell.exe'
 Assert-TandaAdminOnlyWritable 'C:\WINDOWS\System32\WindowsPowerShell\v1.0\powershell.exe'
 $roundOut=Join-Path $script:Out $Round.id
 $null=New-Item -ItemType Directory -Path $roundOut
 Set-AdminOwner $roundOut
 Assert-TandaAdminOnlyItem $roundOut
 $sampler=Join-Path $script:Arbol 'vantare-v2\native\pruebas-rune\muestreador\MUESTREAR.ps1'
 $presentMon=Join-Path $script:Arbol 'bin\PresentMon-2.6.0-x64.exe'
 $arguments='-NoProfile -NonInteractive -ExecutionPolicy Bypass -File "'+$sampler+'" -RootInfoFile "'+(Join-Path $roundOut 'root-info.json')+
  '" -PresentMon "'+$presentMon+'" -OutputDirectory "'+(Join-Path $roundOut 'muestreo')+'" -Seconds '+[int]$Round.seconds+' -ProcessOnly'
 if($arguments.Contains("'")){throw 'RONDA: ruta con comilla'}
 $process=Start-Child 'C:\WINDOWS\System32\WindowsPowerShell\v1.0\powershell.exe' $arguments
 @{id=$Round.id;dir=$roundOut;process=$process;stdout=$process.StandardOutput.ReadToEndAsync();stderr=$process.StandardError.ReadToEndAsync()
   started=[DateTime]::UtcNow;seconds=[int]$Round.seconds;identity=$false}
}
function Complete-Round($Active,[int]$Code){
 try{
  # Un nieto que aun tiene las tuberias abiertas no puede dejar colgado el cierre: espera acotada.
  $out=if($Active.stdout.Wait(3000)){$Active.stdout.Result}else{'(salida sin cerrar)'}
  $err=if($Active.stderr.Wait(3000)){$Active.stderr.Result}else{'(error sin cerrar)'}
  [IO.File]::WriteAllText((Join-Path $Active.dir 'sampler.log'),($out+"`r`n"+$err),$script:Utf8)
 }catch{Add-Log ('sampler.log: '+$_.Exception.Message)}
 $null=Stop-OwnedEtw
 Write-RoundResult $Active.dir $Code
 Write-Line ('RONDA_FIN '+$Active.id+' '+$Code)
 Add-Log ('ronda fin '+$Active.id+' codigo '+$Code)
}
# --- ejecucion ---
$active=$null;$pending=$null
try{
 Assert-ElevatedEnvironment
 if($P.modo -ceq 'real' -and ($env:VANTARE_SIN_GRAFICOS -eq '1' -or $env:COMPUTERNAME -ieq 'SAPPHIREOS')){throw 'GRAPHICS_DISABLED: sampler real prohibido en servidor'}
 $baseText=([string]$P.base).Replace('/','\').TrimEnd('\')
 if($baseText -cnotmatch '\A[A-Za-z]:\\[A-Za-z0-9_ .\\()-]+\z' -or [string]$P.tanda -cnotmatch '\Atanda-\d{8}T\d{6}Z\z' -or $P.modo -cnotin @('real','prueba')){throw 'TANDA: parametros fuera de contrato'}
 $script:Session=Join-Path ([IO.Path]::GetFullPath($baseText)) ([string]$P.tanda)
 $kit=Join-Path $script:Session 'kit'
 $script:Evidence=Join-Path $script:Session 'evidence'
 $script:Out=Join-Path $script:Session 'salida-elevada'
 foreach($directory in @([IO.Path]::GetDirectoryName($script:Session),$script:Session,$kit,$script:Out)){Assert-TandaAdminOnlyItem $directory}
 $rounds=@($P.rounds)
 # Segundos: 60/65 en real (los que fija el manifiesto); en las pruebas del propio controlador, rondas cortas.
 foreach($round in $rounds){
  $seconds=[int]$round.seconds
  if([string]$round.id -cnotmatch '\A[a-z0-9][a-z0-9-]+\z' -or ($P.modo -ceq 'real' -and $seconds -notin @(60,65)) -or $seconds -lt 1 -or $seconds -gt 120){throw 'TANDA: ronda fuera de contrato'}
 }
 $grace=[int]$P.grace_seconds
 if($grace -lt 1 -or $grace -gt 60 -or ($P.modo -ceq 'real' -and $grace -ne 40)){throw 'TANDA: margen de ronda fuera de contrato'}
 $deadline=[DateTimeOffset]::FromUnixTimeSeconds([long]$P.limite_epoch).UtcDateTime
 if([DateTime]::UtcNow -ge $deadline){throw 'PLAZO: la ventana ya termino'}
 # TEMP solo-administradores ANTES de compilar nada (csc.exe escribe ahi).
 $temp=Join-Path $script:Out 'temp'
 New-TandaSecureDirectory $temp $adminOnlySddl
 $env:TEMP=$temp;$env:TMP=$temp
 Import-ControllerType 'job' $jobSource
 Import-ControllerType 'io' $ioSource
 $script:Job=[TandaJob]::JoinNewJob()
 $null=Stop-OwnedEtw
 $script:Arbol=Join-Path $script:Out 'arbol'
 New-TandaSecureDirectory $script:Arbol $adminOnlySddl
 Copy-VerifiedTree $kit $script:Arbol
 Set-AdminOwner $script:Arbol
 Assert-Arbol
 $me=[Diagnostics.Process]::GetCurrentProcess()
 $ready=[ordered]@{pid=$PID;started_utc=$me.StartTime.ToUniversalTime().ToString('o');elevated=$true;ps_major=$PSVersionTable.PSVersion.Major
  exe=$me.MainModule.FileName;session_id=$me.SessionId;deadline_utc=$deadline.ToString('o');rounds=$rounds.Count;job=$true;tree_files=@($P.files).Count
  assemblies=$script:CompiledAssemblies}
 Write-Atomic (Join-Path $script:Out 'controlador.json') (ConvertTo-Json -Compress -Depth 4 -InputObject $ready)
 Add-Log 'controlador listo'
 Write-Line ('CONTROLADOR_LISTO '+(ConvertTo-Json -Compress -Depth 4 -InputObject $ready))
 # EOF de stdin = salir. Console.In.ReadLineAsync bloquea (lectura sincrona): se lee el flujo crudo con ReadAsync.
 $stdinStream=[Console]::OpenStandardInput()
 $stdinBuffer=New-Object byte[] 256
 $stdin=$stdinStream.ReadAsync($stdinBuffer,0,$stdinBuffer.Length)
 $index=0
 while($true){
  if([DateTime]::UtcNow -ge $deadline){$script:Reason='plazo';break}
  if($stdin.IsCompleted){
   $count=0;$eof=$false
   try{$count=$stdin.Result}catch{$eof=$true}
   if($eof -or $count -le 0){$script:Reason='eof';break}
   $stdin=$stdinStream.ReadAsync($stdinBuffer,0,$stdinBuffer.Length)   # nada que leer por aqui: se ignora cualquier dato
  }
  if($active){
   if(-not $active.identity){
    $identity=Get-RootIdentity $active.id
    if($identity){
     Write-Atomic (Join-Path $active.dir 'root-info.json') (ConvertTo-Json -Compress -InputObject $identity)
     $active.identity=$true
     Add-Log ('identidad copiada '+$active.id)
    }
   }
   if($active.process.HasExited){
    Complete-Round $active $active.process.ExitCode
    $active=$null;$index++
   }elseif(([DateTime]::UtcNow-$active.started).TotalSeconds -gt ($active.seconds+$grace)){
    # Ronda excedida: se cierra TODO (el Job se lleva al hijo) en lugar de dejar una medicion colgada.
    Complete-Round $active 124
    $script:Reason='ronda-excedida';break
   }
  }elseif($index -lt $rounds.Count){
   if(Test-RoundRequest ([string]$rounds[$index].id)){
    Add-Log ('ronda aceptada '+$rounds[$index].id)
    Write-Line ('RONDA_ACEPTADA '+$rounds[$index].id)
    $pending=$rounds[$index]
    $active=Start-Round $rounds[$index]
    $pending=$null
   }
  }
  # Senal SOLO del modo prueba (en produccion el trabajador la leeria y se escribiria 20 veces por segundo): vueltas completas del bucle. Lo que se ponga en evidence antes de leer el contador
  # ha sido examinado por una vuelta entera cuando el contador sube dos.
  if($P.modo -ceq 'prueba'){
   $script:Cycles++
   try{[IO.File]::WriteAllText((Join-Path $script:Out 'ciclos.txt'),[string]$script:Cycles)}catch{}
  }
  Start-Sleep -Milliseconds 50
 }
 $script:Code=$(if($script:Reason -ceq 'ronda-excedida'){1}else{0})
}catch{
 $script:Reason='error'
 if($active){try{Complete-Round $active 125}catch{}}
 elseif($pending){
  # La ronda se acepto pero no llego a arrancar (arbol alterado, carpeta ocupada...): resultado de fallo para que el trabajador no espere.
  try{
   $failedDir=Join-Path $script:Out $pending.id
   if(-not [IO.Directory]::Exists($failedDir)){$null=New-Item -ItemType Directory -Path $failedDir}
   Write-RoundResult $failedDir 126
  }catch{}
 }
 $message=($_.Exception.Message -replace '[^\x20-\x7E]','?' -replace '[A-Za-z]:\\[^\s"]*','<ruta>')
 Add-Log ('ERROR '+$message)
 Write-Line ('CONTROLADOR_ERROR '+$message)
}finally{
 try{$null=Stop-OwnedEtw}catch{Add-Log 'ETW final: no se pudo consultar'}
 foreach($path in @($script:Arbol,$(if($script:Out){Join-Path $script:Out 'temp'}))){
  if($path -and [IO.Directory]::Exists($path)){
   try{Remove-Item -LiteralPath $path -Recurse -Force}catch{Add-Log ('limpieza: '+$_.Exception.Message)}
  }
 }
 $leftover=@($script:Arbol|Where-Object {$_ -and [IO.Directory]::Exists($_)})
 if($leftover.Count){$script:Code=1;Write-Line 'CONTROLADOR_ERROR arbol elevado sin borrar'}
 Add-Log ('fin '+$script:Reason)
 Write-Line ('CONTROLADOR_FIN '+$script:Reason)
}
exit $script:Code
