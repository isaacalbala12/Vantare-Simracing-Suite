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
