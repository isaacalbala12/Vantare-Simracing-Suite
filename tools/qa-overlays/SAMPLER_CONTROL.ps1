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
#  5. Lanza MUESTREAR.ps1 de la copia con entorno de lista blanca, produce en privado\<id> (y publica en salida-elevada\<id>) una identidad validada de
#     root-info.json, y deja resultados, sampler-result.json y hashes.json en salida-elevada\<id>.
$ErrorActionPreference='Stop'
Set-StrictMode -Version Latest
$script:Code=1
$script:Reason='error'
$script:Out=$null
$script:Private=$null
$script:Arbol=$null
$script:Job=[IntPtr]::Zero
$script:CompiledAssemblies=@{}
$script:Utf8=New-Object Text.UTF8Encoding $false
# <tanda>\privado: propietario Administradores, DACL protegida y EXACTAMENTE SYSTEM + Administradores (nadie mas la lee ni la bloquea).
function Assert-TandaPrivateDirectory([string]$Path){
 Assert-TandaProtectedLayout $Path 'O:BAG:SYD:PAI(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)'
}
function Write-Line([string]$Text){[Console]::Out.WriteLine($Text);[Console]::Out.Flush()}
function Add-Log([string]$Text){
 # <tanda>\privado: solo administradores y SYSTEM, sin lectura para usuarios: el trabajador no puede silenciarlo (bloqueandolo) ni
 # dejar la espera del bucle a merced de un oplock suyo.
 if(-not $script:Private){return}   # solo tras validar privado (propietario, DACL exacta, sin herencia)
 try{[IO.File]::AppendAllText((Join-Path $script:Private 'controlador.log'),([DateTime]::UtcNow.ToString('o')+' '+$Text+"`r`n"))}catch{}
}
# Un rechazo repetido (el fichero sigue igual) se anota una sola vez.
$script:Noted=@{}
function Add-LogOnce([string]$Key,[string]$Text){if(-not $script:Noted.ContainsKey($Key)){$script:Noted[$Key]=$true;Add-Log $Text}}
function Write-Atomic([string]$Path,[string]$Text){
 $temporary=$Path+'.'+[guid]::NewGuid().ToString('N')+'.tmp'
 [IO.File]::WriteAllText($temporary,$Text,$script:Utf8)
 [IO.File]::Move($temporary,$Path)
}
function Get-Sha256([string]$Path){
 # Con plazo (los ficheros de una ronda estan en una carpeta que el trabajador puede leer y, con un oplock, retener).
 $state=0;$digest=[TandaIo]::HashFile($Path,15000,[ref]$state)
 if($state -ne 1){throw ('HASHES: lectura sin completar ('+$state+'): '+[IO.Path]::GetFileName($Path))}
 $digest
}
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
# Lectura de ficheros de EVIDENCIA (del TRABAJADOR) con tiempo limite y SIN seguir enlaces. TandaFs.cs (misma fuente que usan el
# servidor por SSH y MUESTREAR, que la usa para bloquear la imagen medida; una prueba exige que sea identica) fija la cadena <sesion>\evidence\perf\<id> abriendo cada
# componente sin seguir reparse points: un enlace simbolico o junction (incluso a una ruta de red) se rechaza sin tocar su destino.
# Un proceso del usuario puede ademas poner un oplock sobre sampler-pedido.json o root-info.json: abrirlo para leer queda
# bloqueado hasta que el dueno lo libere y, si el bucle principal esperase ahi, dejaria de vigilar el plazo y el EOF de stdin. La
# lectura va en una tarea aparte: si no termina en timeoutMs el bucle sigue (una sola tarea pendiente por ruta, sin acumular
# hilos) y la reutiliza cuando acaba.
$fsSource=@'
using System;
using System.Collections.Generic;
using System.IO;
using System.Runtime.InteropServices;
using System.Security.Cryptography;
using System.Text;
using System.Threading.Tasks;
using Microsoft.Win32.SafeHandles;

// Acceso desde procesos ELEVADOS a carpetas que controla el TRABAJADOR (usuario normal, dueno de evidence/, diagnostico/, qa-core/).
// Reglas:
//  1. Lo elevado NUNCA crea, escribe ni borra nada bajo carpetas del trabajador: aqui solo se LEE de ellas. Lo unico que se crea es
//     una copia dentro de una carpeta de administradores (OpenAdminDirectory), con un nombre nuevo.
//  2. Ninguna ruta del trabajador se resuelve con las API normales (Test-Path, Get-Content, Get-FileHash, scp...): siguen enlaces
//     simbolicos y junctions, y a traves de ellos rutas UNC (SMB con la credencial elevada) o el espacio de objetos, y vuelven a
//     resolver la ruta en cada llamada.
//  3. Se parte de una raiz de CONFIANZA (solo administradores, abierta una vez) y cada componente se abre con NtCreateFile RELATIVA
//     al handle del anterior, con OBJ_DONT_REPARSE + FILE_OPEN_REPARSE_POINT: un reparse point no se sigue jamas y nunca se vuelve a
//     abrir por nombre absoluto, asi que ni un enlace puesto despues de fijar la carpeta (ni convirtiendo en sitio una carpeta vacia
//     en junction) cambia lo que se abre. Si el sistema no admite OBJ_DONT_REPARSE se falla CERRADO, sin camino alternativo.
//  4. Los handles de directorio no comparten borrado: mientras estan abiertos no se pueden renombrar ni borrar.
//  5. Ficheros: de disco, sin reparse point, directorio ni mas de un enlace duro.
public sealed class TandaFsException : IOException {
    public const int Other = 0, NotFound = 1, TooLarge = 2, Link = 3;
    public readonly int Kind;
    public TandaFsException(string message, int kind) : base(message) { Kind = kind; }
}

public class TandaDir : IDisposable {
    readonly List<SafeFileHandle> handles = new List<SafeFileHandle>();
    internal SafeFileHandle Last;
    internal bool Admin;
    internal void Add(SafeFileHandle handle) { handles.Add(handle); Last = handle; }
    public void Dispose() { foreach (SafeFileHandle handle in handles) handle.Dispose(); handles.Clear(); }
}

public sealed class TandaLocked : IDisposable {
    readonly TandaDir directory;
    readonly FileStream stream;
    public long Length;
    internal TandaLocked(TandaDir directory, FileStream stream) { this.directory = directory; this.stream = stream; Length = stream.Length; }
    // SHA-256 del contenido leido DEL HANDLE bloqueado (no de la ruta): se puede pedir al final de la ronda sin haber leido antes
    // un exe grande durante el arranque que se mide, y no cambia porque nadie puede escribirlo ni renombrarlo mientras dura el bloqueo.
    public string ComputeSha256() {
        stream.Position = 0;
        using (SHA256 sha = SHA256.Create()) { return BitConverter.ToString(sha.ComputeHash(stream)).Replace("-", "").ToLowerInvariant(); }
    }
    public void Dispose() { stream.Dispose(); directory.Dispose(); }
}

public static class TandaFs {
    [StructLayout(LayoutKind.Sequential)]
    struct ByHandleInfo { public uint Attributes; public uint CreatedLow, CreatedHigh, AccessedLow, AccessedHigh, WrittenLow, WrittenHigh; public uint Volume, SizeHigh, SizeLow, Links, IndexHigh, IndexLow; }
    [StructLayout(LayoutKind.Sequential)]
    struct UnicodeString { public ushort Length, MaximumLength; public IntPtr Buffer; }
    [StructLayout(LayoutKind.Sequential)]
    struct ObjectAttributes { public int Length; public IntPtr RootDirectory; public IntPtr ObjectName; public uint Attributes; public IntPtr SecurityDescriptor; public IntPtr SecurityQualityOfService; }
    [StructLayout(LayoutKind.Sequential)]
    struct IoStatusBlock { public IntPtr Status; public IntPtr Information; }

    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    static extern SafeFileHandle CreateFileW(string name, uint access, uint share, IntPtr security, uint disposition, uint flags, IntPtr template);
    [DllImport("kernel32.dll", SetLastError = true)]
    static extern bool GetFileInformationByHandle(SafeFileHandle handle, out ByHandleInfo info);
    [DllImport("kernel32.dll")]
    static extern uint GetFileType(SafeFileHandle handle);
    [DllImport("ntdll.dll")]
    static extern int NtCreateFile(out IntPtr handle, uint access, ref ObjectAttributes attributes, out IoStatusBlock status, IntPtr allocationSize,
        uint fileAttributes, uint share, uint disposition, uint options, IntPtr extendedAttributes, uint extendedLength);
    [DllImport("ntdll.dll")]
    static extern int NtQueryDirectoryFile(SafeFileHandle handle, IntPtr evt, IntPtr apc, IntPtr apcContext, out IoStatusBlock status, IntPtr buffer, uint length,
        int informationClass, [MarshalAs(UnmanagedType.U1)] bool returnSingleEntry, IntPtr fileName, [MarshalAs(UnmanagedType.U1)] bool restartScan);

    // SQOS_PRESENT | IDENTIFICATION (nunca suplantar al abrir) y OPEN_REPARSE_POINT para la raiz de confianza.
    const uint RootFlags = 0x00100000u | 0x00010000u | 0x00200000u | 0x02000000u;
    const uint AttributeDirectory = 0x10u, AttributeReparse = 0x400u;
    // NtCreateFile
    const uint DirectoryAccess = 0x1u | 0x80u | 0x100000u;                 // LIST_DIRECTORY | READ_ATTRIBUTES | SYNCHRONIZE
    const uint FileReadAccess = 0x1u | 0x80u | 0x100000u;                  // READ_DATA | READ_ATTRIBUTES | SYNCHRONIZE
    const uint FileWriteAccess = 0x2u | 0x80u | 0x100000u | 0x100u;        // WRITE_DATA | READ_ATTRIBUTES | SYNCHRONIZE | WRITE_ATTRIBUTES
    const uint ObjCaseInsensitive = 0x40u, ObjDontReparse = 0x1000u;
    const uint OptDirectory = 0x1u, OptNonDirectory = 0x40u, OptSync = 0x20u, OptOpenReparsePoint = 0x200000u;
    const uint DispositionOpen = 1u, DispositionCreate = 2u;
    public const uint ShareReadWrite = 3, ShareRead = 1;
    const int StatusNotFound = unchecked((int)0xC0000034), StatusPathNotFound = unchecked((int)0xC000003A), StatusReparse = unchecked((int)0xC000050B);
    const int StatusReparseNotResolved = unchecked((int)0xC0000280), StatusInvalidParameter = unchecked((int)0xC000000D), StatusNoMoreFiles = unchecked((int)0x80000006);

    // Solo rutas de unidad (X:\...): nunca UNC (\\servidor\...), ni \\?\ ni \??\ (espacio de objetos), ni dispositivos.
    public static void CheckAbsolute(string path) {
        if (path == null || path.Length < 3 || !((path[0] >= 'A' && path[0] <= 'Z') || (path[0] >= 'a' && path[0] <= 'z')) || path[1] != ':' || path[2] != '\\')
            throw new TandaFsException("ruta no admitida (solo X:\\...)", TandaFsException.Link);
        if (path.IndexOfAny(new char[] { '?', '*', '"', '<', '>', '|', '\0' }) >= 0 || path.IndexOf(':', 2) >= 0 || path.Contains("\\\\"))
            throw new TandaFsException("ruta con caracteres no admitidos", TandaFsException.Link);
        foreach (string segment in path.Substring(3).Split('\\'))
            if (segment == "." || segment == "..") throw new TandaFsException("ruta con segmentos . o ..", TandaFsException.Link);
    }

    static void CheckName(string name) {
        if (string.IsNullOrEmpty(name) || name.Length > 200 || name == "." || name == ".." || name.EndsWith(" ") || name.EndsWith(".")
            || name.IndexOfAny(new char[] { '\\', '/', ':', '?', '*', '"', '<', '>', '|', '\0' }) >= 0)
            throw new TandaFsException("nombre no admitido: " + name, TandaFsException.Link);
    }

    // new FileStream(handle) toma el handle solo si no lanza: si lanza, se cierra aqui (no se fuga).
    static FileStream Stream(SafeFileHandle handle, FileAccess access) {
        try { return new FileStream(handle, access); } catch { handle.Dispose(); throw; }
    }

    static ByHandleInfo Info(SafeFileHandle handle) {
        ByHandleInfo info;
        if (!GetFileInformationByHandle(handle, out info)) throw new IOException("sin informacion del fichero (" + Marshal.GetLastWin32Error() + ")");
        return info;
    }

    // Abre UN componente relativo al handle del directorio anterior, sin seguir reparse points. null si no existe.
    static SafeFileHandle OpenRelative(SafeFileHandle parent, string name, uint access, uint share, uint disposition, uint options) {
        CheckName(name);
        IntPtr text = Marshal.StringToHGlobalUni(name);
        IntPtr unicode = Marshal.AllocHGlobal(Marshal.SizeOf(typeof(UnicodeString)));
        try {
            UnicodeString value; value.Length = (ushort)(name.Length * 2); value.MaximumLength = (ushort)(value.Length + 2); value.Buffer = text;
            Marshal.StructureToPtr(value, unicode, false);
            ObjectAttributes attributes = new ObjectAttributes();
            attributes.Length = Marshal.SizeOf(typeof(ObjectAttributes));
            attributes.RootDirectory = parent.DangerousGetHandle();
            attributes.ObjectName = unicode;
            attributes.Attributes = ObjCaseInsensitive | ObjDontReparse;
            IntPtr raw; IoStatusBlock block;
            int status = NtCreateFile(out raw, access, ref attributes, out block, IntPtr.Zero, 0x80u, share, disposition, options | OptSync | OptOpenReparsePoint, IntPtr.Zero, 0);
            GC.KeepAlive(parent);
            if (status >= 0) return new SafeFileHandle(raw, true);
            if (status == StatusNotFound || status == StatusPathNotFound) return null;
            // 0xC0000280: la carpeta ya fijada es ahora un reparse point (convertida en sitio): se abre CERRADO, sin seguirlo.
            if (status == StatusReparse || status == StatusReparseNotResolved) throw new TandaFsException("enlace en la ruta: " + name, TandaFsException.Link);
            if (status == StatusInvalidParameter) throw new TandaFsException("OBJ_DONT_REPARSE no admitido o parametro invalido (" + name + "): se falla cerrado", TandaFsException.Link);
            throw new IOException("apertura fallida de " + name + " (NTSTATUS 0x" + status.ToString("X8") + ")");
        } finally { Marshal.FreeHGlobal(unicode); Marshal.FreeHGlobal(text); }
    }

    static TandaDir Open(bool admin, string trustedRoot, string[] components) {
        CheckAbsolute(trustedRoot);
        TandaDir pin = new TandaDir(); pin.Admin = admin;
        try {
            string root = trustedRoot.TrimEnd('\\');
            if (root.Length == 2) root += "\\";
            // La raiz de confianza (solo administradores) se abre UNA vez por ruta; es la unica apertura por ruta absoluta.
            SafeFileHandle handle = CreateFileW(root, 0x80000000u, ShareReadWrite, IntPtr.Zero, 3, RootFlags, IntPtr.Zero);
            if (handle.IsInvalid) { int code = Marshal.GetLastWin32Error(); handle.Dispose(); throw new TandaFsException("la raiz de confianza no existe o no se abre (" + code + ")", TandaFsException.NotFound); }
            pin.Add(handle);
            ByHandleInfo info = Info(handle);
            if ((info.Attributes & AttributeReparse) != 0 || (info.Attributes & AttributeDirectory) == 0) throw new TandaFsException("la raiz de confianza es un enlace o no es un directorio", TandaFsException.Link);
            foreach (string component in components) {
                SafeFileHandle next = OpenRelative(handle, component, DirectoryAccess, ShareReadWrite, DispositionOpen, OptDirectory);
                if (next == null) throw new TandaFsException("no existe " + component, TandaFsException.NotFound);
                pin.Add(next);
                info = Info(next);
                if ((info.Attributes & AttributeReparse) != 0) throw new TandaFsException("enlace en la ruta: " + component, TandaFsException.Link);
                if ((info.Attributes & AttributeDirectory) == 0) throw new TandaFsException("no es un directorio: " + component, TandaFsException.Link);
                handle = next;
            }
            return pin;
        } catch { pin.Dispose(); throw; }
    }

    // Carpeta del TRABAJADOR (o cualquiera): solo lectura. No hay ninguna operacion de escritura que acepte un TandaDir de este tipo.
    public static TandaDir OpenDirectory(string trustedRoot, params string[] components) { return Open(false, trustedRoot, components); }
    // Carpeta de ADMINISTRADORES (p. ej. <tanda>\privado, sin acceso para usuarios): ahi y solo ahi se pueden crear ficheros nuevos.
    public static TandaDir OpenAdminDirectory(string trustedRoot, params string[] components) { return Open(true, trustedRoot, components); }

    // Abre un fichero del directorio fijado. null si no existe. Un enlace, un directorio, un fichero con otro enlace duro o que
    // no es de disco se rechaza.
    static SafeFileHandle OpenFile(TandaDir directory, string name, uint access, uint share, uint disposition) {
        SafeFileHandle handle = OpenRelative(directory.Last, name, access, share, disposition, OptNonDirectory);
        if (handle == null) return null;
        try {
            if (GetFileType(handle) != 1) throw new TandaFsException("no es un fichero de disco: " + name, TandaFsException.Link);
            ByHandleInfo info = Info(handle);
            if ((info.Attributes & (AttributeReparse | AttributeDirectory)) != 0) throw new TandaFsException("enlace o directorio: " + name, TandaFsException.Link);
            if (info.Links != 1) throw new TandaFsException("fichero con enlaces duros: " + name, TandaFsException.Link);
            return handle;
        } catch { handle.Dispose(); throw; }
    }

    public static bool Exists(TandaDir directory, string name) {
        using (SafeFileHandle handle = OpenFile(directory, name, FileReadAccess, ShareReadWrite, DispositionOpen)) { return handle != null; }
    }

    // Texto UTF-8 de un fichero pequeno (null si no existe; error TooLarge si pasa de max).
    public static string ReadText(TandaDir directory, string name, int max) {
        using (SafeFileHandle handle = OpenFile(directory, name, FileReadAccess, ShareReadWrite, DispositionOpen)) {
            if (handle == null) return null;
            using (FileStream stream = Stream(handle, FileAccess.Read)) {
                if (stream.Length > max) throw new TandaFsException("fichero mayor que " + max + " bytes: " + name, TandaFsException.TooLarge);
                byte[] buffer = new byte[(int)stream.Length]; int count = 0;
                while (count < buffer.Length) { int read = stream.Read(buffer, count, buffer.Length - count); if (read <= 0) break; count += read; }
                return new UTF8Encoding(false).GetString(buffer, 0, count).TrimStart((char)0xFEFF);
            }
        }
    }

    // Tamano, hash y copia del MISMO handle (sin dejar escribir al trabajador mientras se lee). La copia es un fichero NUEVO dentro
    // de una carpeta de administradores (hereda su descriptor: sin acceso para usuarios). El tope se aplica antes y DURANTE la copia.
    // Devuelve el SHA-256 en hex minuscula.
    public static string CopyWithHash(TandaDir source, string sourceName, TandaDir adminTarget, string targetName, long cap) {
        if (!adminTarget.Admin) throw new TandaFsException("la copia solo puede crearse en una carpeta de administradores", TandaFsException.Link);
        using (SafeFileHandle input = OpenFile(source, sourceName, FileReadAccess, ShareRead, DispositionOpen)) {
            if (input == null) throw new TandaFsException("no existe " + sourceName, TandaFsException.NotFound);
            using (FileStream reader = Stream(input, FileAccess.Read)) {
                if (reader.Length > cap) throw new TandaFsException("el archivo excede el tope", TandaFsException.TooLarge);
                SafeFileHandle output = OpenRelative(adminTarget.Last, targetName, FileWriteAccess, 0, DispositionCreate, OptNonDirectory);
                if (output == null) throw new TandaFsException("no se pudo crear " + targetName, TandaFsException.Other);
                bool complete = false;
                try {
                    string hash;
                    using (FileStream writer = Stream(output, FileAccess.Write))
                    using (SHA256 sha = SHA256.Create()) {
                        byte[] buffer = new byte[1 << 16]; long total = 0; int read;
                        while ((read = reader.Read(buffer, 0, buffer.Length)) > 0) {
                            total += read;
                            if (total > cap) throw new TandaFsException("el archivo excede el tope", TandaFsException.TooLarge);
                            sha.TransformBlock(buffer, 0, read, null, 0);
                            writer.Write(buffer, 0, read);
                        }
                        sha.TransformFinalBlock(new byte[0], 0, 0);
                        hash = BitConverter.ToString(sha.Hash).Replace("-", "").ToLowerInvariant();
                    }
                    complete = true;
                    return hash;
                } finally {
                    // La copia incompleta se borra por NOMBRE dentro de la carpeta de administradores (nadie mas escribe ahi).
                    if (!complete) { try { using (SafeFileHandle gone = OpenRelative(adminTarget.Last, targetName, 0x10000u | 0x100000u, ShareReadWrite | 4, DispositionOpen, OptNonDirectory | 0x1000u)) { } } catch { } }
                }
            }
        }
    }

    // Numero de entradas de un directorio fijado (sin recursion), enumerado sobre el handle (NtQueryDirectoryFile), no por ruta.
    public static int CountEntries(TandaDir directory) {
        IntPtr buffer = Marshal.AllocHGlobal(1 << 16);
        try {
            int count = 0; bool restart = true;
            while (true) {
                IoStatusBlock block;
                int status = NtQueryDirectoryFile(directory.Last, IntPtr.Zero, IntPtr.Zero, IntPtr.Zero, out block, buffer, 1u << 16, 12, false, IntPtr.Zero, restart);
                restart = false;
                if (status == StatusNoMoreFiles) break;
                if (status < 0) throw new IOException("enumeracion fallida (NTSTATUS 0x" + status.ToString("X8") + ")");
                int offset = 0;
                while (true) {
                    int next = Marshal.ReadInt32(buffer, offset);
                    int length = Marshal.ReadInt32(buffer, offset + 8);
                    string name = Marshal.PtrToStringUni(new IntPtr(buffer.ToInt64() + offset + 12), length / 2);
                    if (name != "." && name != "..") count++;
                    if (next == 0) break;
                    offset += next;
                }
            }
            return count;
        } finally { Marshal.FreeHGlobal(buffer); }
    }

    // Fichero cualquiera por ruta completa (p. ej. el exe medido; lo usara MUESTREAR en un PR aparte, hoy nada de produccion lo llama):
    // cada componente sin seguir enlaces; el handle queda abierto SIN
    // compartir escritura ni borrado mientras dure el objeto (no se puede cambiar ni renombrar). No lee nada al bloquear.
    public static TandaLocked LockFile(string fullPath) {
        CheckAbsolute(fullPath);
        string[] parts = fullPath.Substring(3).Split('\\');
        string[] folders = new string[parts.Length - 1];
        Array.Copy(parts, folders, folders.Length);
        TandaDir directory = OpenDirectory(fullPath.Substring(0, 3), folders);
        try {
            SafeFileHandle handle = OpenFile(directory, parts[parts.Length - 1], FileReadAccess, ShareRead, DispositionOpen);
            if (handle == null) throw new TandaFsException("no existe " + parts[parts.Length - 1], TandaFsException.NotFound);
            FileStream stream = Stream(handle, FileAccess.Read);
            try { return new TandaLocked(directory, stream); } catch { stream.Dispose(); throw; }
        } catch { directory.Dispose(); throw; }
    }
}
'@
$ioSource=$fsSource+@'
public static class TandaIo {
 static readonly Dictionary<string, Task<string>> Pending = new Dictionary<string, Task<string>>(StringComparer.OrdinalIgnoreCase);
 static string Read(string root, string[] components, string name, int max) {
  using (TandaDir pin = TandaFs.OpenDirectory(root, components)) {
   string text = TandaFs.ReadText(pin, name, max);
   if (text == null) throw new TandaFsException("no existe " + name, TandaFsException.NotFound);
   return text;
  }
 }
 // state: 0 = sigue pendiente (oplock), 1 = leido, 2 = mayor que max, 3 = error, 4 = enlace o ruta no admitida, 5 = no existe.
 static string Wait(string key, Func<string> work, int timeoutMs, out int state) {
  Task<string> task;
  lock (Pending) { if (!Pending.TryGetValue(key, out task)) { task = Task.Run(work); Pending[key] = task; } }
  bool done;
  try { done = task.Wait(timeoutMs); } catch (AggregateException) { done = true; }
  if (!done) { state = 0; return null; }
  lock (Pending) { Pending.Remove(key); }
  if (task.IsFaulted) {
   TandaFsException fs = task.Exception == null ? null : task.Exception.InnerException as TandaFsException;
   if (fs == null) { state = 3; return null; }
   state = fs.Kind == TandaFsException.NotFound ? 5 : fs.Kind == TandaFsException.TooLarge ? 2 : fs.Kind == TandaFsException.Link ? 4 : 3;
   return null;
  }
  if (task.IsCanceled) { state = 3; return null; }
  state = 1; return task.Result;
 }
 // SOLO modo prueba: simula una creacion que se queda esperando (p. ej. un lease/oplock del trabajador sobre la carpeta publica).
 public static int TestStallMs;
 // Publica source en destination con PLAZO, de modo que el nombre final solo aparece COMPLETO: se escribe <destino>.<guid>.tmp entero y
 // se mueve al nombre final SIN sobrescribir (File.Move falla si ya existe; nunca existe un fichero final vacio o parcial que el
 // trabajador pueda leer). Crea las carpetas que falten. Crear en una carpeta que el trabajador puede leer puede quedarse esperando a
 // una ruptura de lease que el no reconozca: va en una tarea, nunca en el hilo del bucle, y el bucle sigue vigilando plazo y EOF.
 public static string PublishFile(string source, string destination, int timeoutMs, out int state) {
  return Wait("P|" + destination, () => {
   if (TestStallMs > 0) System.Threading.Thread.Sleep(TestStallMs);
   Directory.CreateDirectory(Path.GetDirectoryName(destination));
   string temporary = destination + "." + Guid.NewGuid().ToString("N") + ".tmp";
   bool moved = false;
   try {
    using (FileStream input = new FileStream(source, FileMode.Open, FileAccess.Read, FileShare.ReadWrite | FileShare.Delete))
    using (FileStream output = new FileStream(temporary, FileMode.CreateNew, FileAccess.Write, FileShare.Read)) { input.CopyTo(output); }
    File.Move(temporary, destination);   // sin sobrescribir: lanza si destination ya existe
    moved = true;
   } finally {
    if (!moved) { try { File.Delete(temporary); } catch { } }
   }
   return "ok";
  }, timeoutMs, out state);
 }
 public static string ReadSmall(string root, string[] components, string name, int max, int timeoutMs, out int state) {
  string key = "R|" + root + "|" + string.Join("\\", components) + "|" + name;
  return Wait(key, () => Read(root, components, name, max), timeoutMs, out state);
 }
 // SHA-256 con PLAZO: un proceso del usuario puede tener el fichero abierto (oplock o sin compartir) y dejar el bucle esperando.
 public static string HashFile(string path, int timeoutMs, out int state) {
  return Wait("H|" + path, () => {
   using (FileStream stream = new FileStream(path, FileMode.Open, FileAccess.Read, FileShare.ReadWrite | FileShare.Delete))
   using (SHA256 sha = SHA256.Create()) { return BitConverter.ToString(sha.ComputeHash(stream)).Replace("-", "").ToLowerInvariant(); }
  }, timeoutMs, out state);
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
# Borra un arbol propio con REINTENTO ACOTADO (8 intentos, ~7 s) y verificacion: quita los atributos solo-lectura/oculto/sistema antes (sin tocar enlaces) y
# devuelve $null si ya no existe o "<carpeta>: <ruta relativa>: <error>" con el motivo concreto del ultimo intento. Un antivirus o el compilador pueden
# tener un fichero abierto un instante: un solo Remove-Item sin reintento dejaba el arbol en el PC (cierre del -SoloCadena real del 2-dic).
function Remove-ControllerTree([string]$Path){
 $reason=$null
 for($attempt=1;$attempt -le 8;$attempt++){
  if(-not [IO.Directory]::Exists($Path)){return $null}
  try{
   foreach($item in @(Get-ChildItem -LiteralPath $Path -Recurse -Force -ErrorAction SilentlyContinue)){
    if($item.Attributes -band [IO.FileAttributes]::ReparsePoint){continue}
    if($item.Attributes -band 7){try{$item.Attributes=[IO.FileAttributes]::Normal}catch{}}
   }
   Remove-Item -LiteralPath $Path -Recurse -Force -ErrorAction Stop
  }catch{
   $target=if($_.TargetObject -is [string]){[string]$_.TargetObject}else{$Path}
   if($script:Out){$target=$target.Replace($script:Out,'.')}
   $message=$_.Exception.Message
   # Remove-Item da como objetivo la carpeta: lo que SIGUE existiendo (hasta 3 rutas relativas) dice cual fichero no se solto.
   $remaining=@(Get-ChildItem -LiteralPath $Path -Recurse -Force -ErrorAction SilentlyContinue|Select-Object -First 3|ForEach-Object {if($script:Out){$_.FullName.Replace($script:Out,'.')}else{$_.Name}})
   $reason=(Split-Path $Path -Leaf)+': '+$target+': '+$message+$(if($remaining.Count){' (quedan: '+($remaining -join ', ')+')'}else{''})
   Add-Log ('limpieza intento '+$attempt+': '+$reason)
  }
  if(-not [IO.Directory]::Exists($Path)){return $null}
  Start-Sleep -Milliseconds (150*$attempt)
 }
 $reason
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
$script:ReadState=3
$script:Cycles=0
function Read-SmallFile([string]$Id,[string]$Name,[int]$Max){
 $state=0
 $text=[TandaIo]::ReadSmall($script:Session,[string[]]@('evidence','perf',$Id),$Name,$Max,1000,[ref]$state)
 $script:ReadState=$state
 if($state -eq 0){Add-LogOnce ('o'+$Id+$Name) ('lectura de evidencia sin completar (oplock?): '+$Name)}
 $text
}
function Test-RoundRequest([string]$Id){
 try{
  $text=Read-SmallFile $Id 'sampler-pedido.json' 256
  if($script:ReadState -eq 4){Add-LogOnce ('p'+$Id+'enlace') "pedido rechazado (enlace) $Id";return $false}
  if($script:ReadState -eq 2){Add-LogOnce ('p'+$Id+'grande') "pedido rechazado (>256 B) $Id";return $false}
  if($script:ReadState -ne 1){return $false}
  if($text -cmatch ('\A\s*\{\s*"id"\s*:\s*"'+[regex]::Escape($Id)+'"\s*\}\s*\z')){return $true}
  Add-LogOnce ('p'+$Id+'contenido') "pedido rechazado (contenido) $Id"
 }catch{Add-Log ('pedido no legible '+$Id+': '+$_.Exception.Message)}
 $false
}
# Identidad del host medido: solo estos campos y con este formato; la copia validada es la que lee MUESTREAR.
function Get-RootIdentity([string]$Id){
 try{
  $text=Read-SmallFile $Id 'root-info.json' 4096
  if($script:ReadState -eq 4){Add-LogOnce ('r'+$Id+'enlace') "root-info rechazado (enlace) $Id";return $null}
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
 # Toda la salida se produce en privado\<id> (el trabajador no lo lee ni lo bloquea) y se PUBLICA en salida-elevada\<id> con ficheros nuevos.
 $roundOut=Join-Path $script:Private $Round.id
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
   started=[DateTime]::UtcNow;seconds=[int]$Round.seconds;identity=$false;ready=$false;published=@{}}
}
# Publicacion: privado\<id> -> salida-elevada\<id>, ficheros NUEVOS (CreateNew), CAPTURA-LISTA al ver que existe, y al cerrar la ronda el
# resto con hashes.json y, el ULTIMO, sampler-result.json. Cada creacion va en una tarea con plazo (TandaIo.PublishFile): el bucle sigue
# vigilando plazo y EOF aunque una creacion se quede esperando; si no termina en $script:PublishBudgetSeconds la ronda se da por fallida.
$script:Publish=$null
$script:PublishBudgetSeconds=30
function Publish-One($Active,[string]$Relative,[int]$WaitMs){
 $state=0
 $null=[TandaIo]::PublishFile((Join-Path $Active.dir $Relative.Replace('/','\')),(Join-Path (Join-Path $script:Out $Active.id) $Relative.Replace('/','\')),$WaitMs,[ref]$state)
 if($state -eq 0){return $false}
 if($state -ne 1){throw ('PUBLICACION: no se pudo crear '+$Relative+' (estado '+$state+')')}
 $Active.published[$Relative]=$true
 $true
}
function Publish-Ready($Active){
 if($Active.ready){return}
 $relative='muestreo/CAPTURA-LISTA.json'
 if(-not [IO.File]::Exists((Join-Path $Active.dir 'muestreo\CAPTURA-LISTA.json'))){return}
 if(Publish-One $Active $relative 50){$Active.ready=$true}
}
function Start-Publish($Active,[int]$Code){
 $root=[IO.Path]::GetFullPath($Active.dir)
 $all=@(Get-ChildItem -LiteralPath $root -File -Recurse -Force|ForEach-Object {$_.FullName.Substring($root.Length+1).Replace('\','/')})
 $last=@('hashes.json','sampler-result.json')
 $queue=New-Object 'System.Collections.Generic.Queue[string]'
 foreach($relative in ($all|Where-Object {$_ -cnotin $last -and -not $Active.published.ContainsKey($_)}|Sort-Object)){$queue.Enqueue($relative)}
 foreach($relative in $last){if($all -ccontains $relative){$queue.Enqueue($relative)}}
 $script:Publish=@{active=$Active;queue=$queue;code=$Code;started=[DateTime]::UtcNow}
}
# Avanza la publicacion sin bloquear mas de $WaitMs. true = terminada.
function Step-Publish([int]$WaitMs){
 $job=$script:Publish
 if(-not $job){return $true}
 while($job.queue.Count){
  if(([DateTime]::UtcNow-$job.started).TotalSeconds -gt $script:PublishBudgetSeconds){throw 'PUBLICACION: la salida de la ronda no se pudo crear a tiempo'}
  if(-not (Publish-One $job.active $job.queue.Peek() $WaitMs)){return $false}
  $null=$job.queue.Dequeue()
 }
 Write-Line ('RONDA_FIN '+$job.active.id+' '+$job.code)
 Add-Log ('ronda fin '+$job.active.id+' codigo '+$job.code)
 $script:Publish=$null
 $true
}
# Cierre (plazo/EOF/error): intenta terminar la publicacion en un tiempo acotado y sigue.
function Complete-Publish([int]$Milliseconds){
 $until=[DateTime]::UtcNow.AddMilliseconds($Milliseconds)
 while($script:Publish -and [DateTime]::UtcNow -lt $until){if(Step-Publish 200){break}}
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
 Start-Publish $Active $Code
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
 $privatePath=Join-Path $script:Session 'privado'
 Assert-TandaPrivateDirectory $privatePath
 $script:Private=$privatePath   # el registro y la senal solo se activan DESPUES de validar la carpeta
 # Registro del proceso (PID + hora de creacion + SID): si la sesion SSH muere sin cerrarlo, el barrido de huerfanos de la tanda siguiente lo encuentra.
 try{Write-ElevatedProcessRegistration $script:Private ([string]$P.tanda) 'controlador'}catch{Add-Log 'registro del proceso: no se pudo escribir'}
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
 [IO.File]::WriteAllText((Join-Path $script:Private 'controlador.json'),(ConvertTo-Json -Compress -Depth 4 -InputObject $ready),$script:Utf8)
 $state=0
 $null=[TandaIo]::PublishFile((Join-Path $script:Private 'controlador.json'),(Join-Path $script:Out 'controlador.json'),15000,[ref]$state)
 if($state -ne 1){throw 'PUBLICACION: no se pudo publicar controlador.json'}
 Add-Log 'controlador listo'
 Write-Line ('CONTROLADOR_LISTO '+(ConvertTo-Json -Compress -Depth 4 -InputObject $ready))
 # EOF de stdin = salir. Console.In.ReadLineAsync bloquea (lectura sincrona): se lee el flujo crudo con ReadAsync.
 $stdinStream=[Console]::OpenStandardInput()
 $stdinBuffer=New-Object byte[] 256
 $stdin=$stdinStream.ReadAsync($stdinBuffer,0,$stdinBuffer.Length)
 # Gancho SOLO de modo prueba, activado DESPUES de publicar controlador.json: cada creacion posterior se queda esperando.
 if($P.modo -ceq 'prueba' -and $null -ne $P.PSObject.Properties['retraso_publicacion_ms']){[TandaIo]::TestStallMs=[int]$P.retraso_publicacion_ms}
 $index=0
 $stopFile=Join-Path $script:Private 'parar'
 while($true){
  if([DateTime]::UtcNow -ge $deadline){$script:Reason='plazo';break}
  # Parada por fichero: <tanda>\privado\parar (solo administradores y SYSTEM pueden crearlo). No depende de que sshd propague el EOF de stdin.
  if([IO.File]::Exists($stopFile)){$script:Reason='parada';break}
  if($stdin.IsCompleted){
   $count=0;$eof=$false
   try{$count=$stdin.Result}catch{$eof=$true}
   if($eof -or $count -le 0){$script:Reason='eof';break}
   $stdin=$stdinStream.ReadAsync($stdinBuffer,0,$stdinBuffer.Length)   # nada que leer por aqui: se ignora cualquier dato
  }
  if($script:Publish){
   # La ronda ya termino: se publica su salida sin bloquear el bucle (plazo y EOF se siguen vigilando).
   if(Step-Publish 50){$active=$null;$index++}
  }elseif($active){
   if(-not $active.identity){
    $identity=Get-RootIdentity $active.id
    if($identity){
     Write-Atomic (Join-Path $active.dir 'root-info.json') (ConvertTo-Json -Compress -InputObject $identity)
     $active.identity=$true
     Add-Log ('identidad copiada '+$active.id)
    }
   }
   Publish-Ready $active
   if($active.process.HasExited){
    Complete-Round $active $active.process.ExitCode
   }elseif(([DateTime]::UtcNow-$active.started).TotalSeconds -gt ($active.seconds+$grace)){
    # Ronda excedida: se cierra TODO (el Job se lleva al hijo) en lugar de dejar una medicion colgada.
    Complete-Round $active 124
    $script:Reason='ronda-excedida';Complete-Publish 8000;break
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
   try{[IO.File]::WriteAllText((Join-Path $script:Private 'ciclos.txt'),[string]$script:Cycles)}catch{}
  }
  Start-Sleep -Milliseconds 50
 }
 $script:Code=$(if($script:Reason -ceq 'ronda-excedida'){1}else{0})
}catch{
 $script:Reason='error'
 if($script:Publish){try{Complete-Publish 5000}catch{}}
 elseif($active){try{Complete-Round $active 125;Complete-Publish 8000}catch{}}
 elseif($pending){
  # La ronda se acepto pero no llego a arrancar (arbol alterado, carpeta ocupada...): resultado de fallo para que el trabajador no espere.
  try{
   $failedDir=Join-Path $script:Private $pending.id
   if(-not [IO.Directory]::Exists($failedDir)){$null=New-Item -ItemType Directory -Path $failedDir}
   Write-RoundResult $failedDir 126
   Start-Publish @{id=$pending.id;dir=$failedDir;published=@{}} 126
   Complete-Publish 8000
  }catch{}
 }
 $message=($_.Exception.Message -replace '[^\x20-\x7E]','?' -replace '[A-Za-z]:\\[^\s"]*','<ruta>')
 Add-Log ('ERROR '+$message)
 Write-Line ('CONTROLADOR_ERROR '+$message)
}finally{
 if($script:Publish){try{Complete-Publish 3000}catch{}}
 # Primero el arbol y TEMP (reintento acotado, verificado, con el motivo concreto): la consulta de ETW puede tardar (hasta 4 x 20 s) y el cierre del
 # PC no espera tanto; si el borrado fuese detras, un cierre impaciente dejaria el arbol elevado en el PC.
 # Retira su propio registro (si no lo hace, el barrido lo borra por 'sin proceso').
 if($script:Private){try{[IO.File]::Delete((Join-Path $script:Private ('procesos\'+[string][Diagnostics.Process]::GetCurrentProcess().Id+'.json')))}catch{}}
 $problems=@()
 foreach($path in @($script:Arbol,$(if($script:Out){Join-Path $script:Out 'temp'}))){
  if($path){$problem=Remove-ControllerTree $path;if($problem){$problems+=$problem}}
 }
 if($problems.Count){
  $script:Code=1
  Add-Log ('arbol/temp sin borrar: '+($problems -join ' ; '))
  $text=(($problems -join ' ; ') -replace '[^\x20-\x7E]','?' -replace '[A-Za-z]:\\[^\s"]*','<ruta>')
  Write-Line ('CONTROLADOR_ERROR arbol elevado sin borrar: '+$text)
 }
 try{$null=Stop-OwnedEtw}catch{Add-Log 'ETW final: no se pudo consultar'}
 Add-Log ('fin '+$script:Reason)
 Write-Line ('CONTROLADOR_FIN '+$script:Reason)
}
exit $script:Code
