using System;
using System.Collections.Generic;
using System.IO;
using System.Runtime.InteropServices;
using System.Security.Cryptography;
using System.Text;
using System.Threading.Tasks;
using Microsoft.Win32.SafeHandles;

// Acceso a ficheros del TRABAJADOR (usuario normal, dueno de evidence/, diagnostico/, qa-core/) desde procesos ELEVADOS.
// Regla: ninguna ruta del trabajador se resuelve con las API normales (Test-Path, Get-Content, Get-FileHash, scp...), que siguen
// enlaces simbolicos, junctions y, a traves de ellos, rutas UNC (trafico SMB con la credencial elevada) o el espacio de objetos.
// Aqui se parte de una raiz de CONFIANZA (solo administradores) y se abre cada componente SIN seguir reparse points y SIN
// FILE_SHARE_DELETE: mientras el handle esta abierto el directorio no se puede renombrar ni borrar, asi que la ruta ya no se
// puede cambiar por debajo. Ficheros: un solo enlace duro, de disco, sin reparse point y con la ruta final esperada.
public sealed class TandaFsException : IOException { public TandaFsException(string message) : base(message) {} }

public sealed class TandaDir : IDisposable {
    readonly List<SafeFileHandle> handles = new List<SafeFileHandle>();
    public string Path;
    internal void Add(SafeFileHandle handle) { handles.Add(handle); }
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
    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    static extern SafeFileHandle CreateFileW(string name, uint access, uint share, IntPtr security, uint disposition, uint flags, IntPtr template);
    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    static extern uint GetFinalPathNameByHandleW(SafeFileHandle handle, StringBuilder buffer, uint length, uint flags);
    [DllImport("kernel32.dll", SetLastError = true)]
    static extern bool GetFileInformationByHandle(SafeFileHandle handle, out ByHandleInfo info);
    [DllImport("kernel32.dll")]
    static extern uint GetFileType(SafeFileHandle handle);

    const uint GenericRead = 0x80000000u, GenericWrite = 0x40000000u;
    const uint CreateNew = 1, OpenExisting = 3;
    // SQOS_PRESENT | IDENTIFICATION: nunca suplantar al abrir. OPEN_REPARSE_POINT: abrir el propio enlace, no su destino.
    const uint Common = 0x00100000u | 0x00010000u | 0x00200000u;
    const uint BackupSemantics = 0x02000000u, Normal = 0x00000080u;
    const uint AttributeDirectory = 0x10u, AttributeReparse = 0x400u;
    public const uint ShareReadWrite = 3, ShareRead = 1;

    static string Error(string what, int code) { return what + " (" + code + ")"; }

    // Solo rutas de unidad (X:\...): nunca UNC (\\servidor\...), ni \\?\ ni \??\ (espacio de objetos), ni dispositivos.
    public static void CheckAbsolute(string path) {
        if (path == null || path.Length < 3 || !((path[0] >= 'A' && path[0] <= 'Z') || (path[0] >= 'a' && path[0] <= 'z')) || path[1] != ':' || path[2] != '\\')
            throw new TandaFsException("ruta no admitida (solo X:\\...)");
        if (path.IndexOfAny(new char[] { '?', '*', '"', '<', '>', '|', '\0' }) >= 0 || path.IndexOf(':', 2) >= 0 || path.Contains("\\\\"))
            throw new TandaFsException("ruta con caracteres no admitidos");
    }

    static void CheckName(string name) {
        if (string.IsNullOrEmpty(name) || name.Length > 200 || name == "." || name == ".." || name.EndsWith(" ") || name.EndsWith(".")
            || name.IndexOfAny(new char[] { '\\', '/', ':', '?', '*', '"', '<', '>', '|', '\0' }) >= 0)
            throw new TandaFsException("nombre no admitido: " + name);
    }

    static string FinalPath(SafeFileHandle handle) {
        StringBuilder buffer = new StringBuilder(2048);
        uint length = GetFinalPathNameByHandleW(handle, buffer, (uint)buffer.Capacity, 0);
        if (length == 0 || length >= buffer.Capacity) throw new TandaFsException("ruta final no disponible");
        string text = buffer.ToString();
        if (text.StartsWith(@"\\?\UNC\", StringComparison.Ordinal)) throw new TandaFsException("ruta de red");
        if (text.StartsWith(@"\\?\", StringComparison.Ordinal)) return text.Substring(4);
        return text;
    }

    static SafeFileHandle Open(string path, uint access, uint share, uint disposition, uint flags) {
        SafeFileHandle handle = CreateFileW(path, access, share, IntPtr.Zero, disposition, flags | Common, IntPtr.Zero);
        if (handle.IsInvalid) { int code = Marshal.GetLastWin32Error(); handle.Dispose(); if (code == 2 || code == 3) return null; throw new IOException(Error("apertura fallida", code)); }
        return handle;
    }

    static ByHandleInfo Info(SafeFileHandle handle) {
        ByHandleInfo info;
        if (!GetFileInformationByHandle(handle, out info)) throw new IOException(Error("sin informacion del fichero", Marshal.GetLastWin32Error()));
        return info;
    }

    // Fija la cadena raiz\componentes. La raiz es de confianza (solo administradores); cada componente se abre sin seguir enlaces.
    public static TandaDir OpenDirectory(string trustedRoot, params string[] components) {
        CheckAbsolute(trustedRoot);
        TandaDir pin = new TandaDir();
        try {
            string current = trustedRoot.TrimEnd('\\');
            if (current.Length == 2) current += "\\";
            SafeFileHandle handle = Open(current, GenericRead, ShareReadWrite, OpenExisting, BackupSemantics);
            if (handle == null) throw new TandaFsException("la raiz de confianza no existe");
            pin.Add(handle);
            ByHandleInfo info = Info(handle);
            if ((info.Attributes & AttributeReparse) != 0 || (info.Attributes & AttributeDirectory) == 0) throw new TandaFsException("la raiz de confianza es un enlace o no es un directorio");
            current = FinalPath(handle).TrimEnd('\\');
            foreach (string component in components) {
                CheckName(component);
                string next = current + "\\" + component;
                handle = Open(next, GenericRead, ShareReadWrite, OpenExisting, BackupSemantics);
                if (handle == null) throw new TandaFsException("no existe " + component);
                pin.Add(handle);
                info = Info(handle);
                if ((info.Attributes & AttributeReparse) != 0) throw new TandaFsException("enlace en la ruta: " + component);
                if ((info.Attributes & AttributeDirectory) == 0) throw new TandaFsException("no es un directorio: " + component);
                string final = FinalPath(handle);
                // Un nombre corto 8.3 (ADMINI~1) es otro nombre del MISMO directorio: se acepta si cuelga del mismo padre fijado.
                // Cualquier otra ruta final (un enlace seguido) se rechaza.
                if (!string.Equals(final, next, StringComparison.OrdinalIgnoreCase)
                    && !string.Equals(Path.GetDirectoryName(final), Path.GetDirectoryName(next), StringComparison.OrdinalIgnoreCase))
                    throw new TandaFsException("la ruta abierta no es la esperada: " + component);
                current = final;
            }
            pin.Path = current;
            return pin;
        } catch { pin.Dispose(); throw; }
    }

    // Abre un fichero del directorio fijado. null si no existe. Un enlace, un directorio, un fichero con otro enlace duro o que
    // no es de disco se rechaza.
    static SafeFileHandle OpenFile(TandaDir directory, string name, uint access, uint share, uint disposition) {
        CheckName(name);
        string path = directory.Path + "\\" + name;
        SafeFileHandle handle = Open(path, access, share, disposition, Normal);
        if (handle == null) return null;
        try {
            if (GetFileType(handle) != 1) throw new TandaFsException("no es un fichero de disco: " + name);
            ByHandleInfo info = Info(handle);
            if ((info.Attributes & (AttributeReparse | AttributeDirectory)) != 0) throw new TandaFsException("enlace o directorio: " + name);
            if (info.Links != 1) throw new TandaFsException("fichero con enlaces duros: " + name);
            if (!string.Equals(FinalPath(handle), path, StringComparison.OrdinalIgnoreCase)) throw new TandaFsException("la ruta abierta no es la esperada: " + name);
            return handle;
        } catch { handle.Dispose(); throw; }
    }

    public static bool Exists(TandaDir directory, string name) {
        using (SafeFileHandle handle = OpenFile(directory, name, GenericRead, ShareReadWrite, OpenExisting)) { return handle != null; }
    }

    // Texto UTF-8 de un fichero pequeno (null si no existe; error si pasa de max).
    public static string ReadText(TandaDir directory, string name, int max) {
        using (SafeFileHandle handle = OpenFile(directory, name, GenericRead, ShareReadWrite, OpenExisting)) {
            if (handle == null) return null;
            using (FileStream stream = new FileStream(handle, FileAccess.Read)) {
                if (stream.Length > max) throw new TandaFsException("fichero mayor que " + max + " bytes: " + name);
                byte[] buffer = new byte[(int)stream.Length]; int count = 0;
                while (count < buffer.Length) { int read = stream.Read(buffer, count, buffer.Length - count); if (read <= 0) break; count += read; }
                return new UTF8Encoding(false).GetString(buffer, 0, count).TrimStart((char)0xFEFF);
            }
        }
    }

    // Crea un fichero NUEVO (falla si existe, aunque sea un enlace). No sigue nada.
    public static void CreateText(TandaDir directory, string name, string text) {
        using (SafeFileHandle handle = OpenFile(directory, name, GenericWrite, 0, CreateNew)) {
            if (handle == null) throw new TandaFsException("no se pudo crear " + name);
            using (FileStream stream = new FileStream(handle, FileAccess.Write)) {
                byte[] bytes = new UTF8Encoding(false).GetBytes(text);
                stream.Write(bytes, 0, bytes.Length);
            }
        }
    }

    // Tamano, hash y copia del MISMO handle (sin dejar escribir al trabajador mientras se lee). La copia va a una ruta nueva
    // (carpeta solo-administradores). El tope se aplica antes y DURANTE la copia. Devuelve el SHA-256 en hex minuscula.
    public static string CopyWithHash(TandaDir directory, string name, string destination, long cap) {
        CheckAbsolute(destination);
        using (SafeFileHandle handle = OpenFile(directory, name, GenericRead, ShareRead, OpenExisting)) {
            if (handle == null) throw new TandaFsException("no existe " + name);
            using (FileStream source = new FileStream(handle, FileAccess.Read)) {
                if (source.Length > cap) throw new TandaFsException("el archivo excede el tope");
                bool complete = false, created = false;
                try {
                    string hash;
                    using (FileStream target = new FileStream(destination, FileMode.CreateNew, FileAccess.Write, FileShare.None))
                    using (SHA256 sha = SHA256.Create()) {
                        created = true;
                        byte[] buffer = new byte[1 << 16]; long total = 0; int read;
                        while ((read = source.Read(buffer, 0, buffer.Length)) > 0) {
                            total += read;
                            if (total > cap) throw new TandaFsException("el archivo excede el tope");
                            sha.TransformBlock(buffer, 0, read, null, 0);
                            target.Write(buffer, 0, read);
                        }
                        sha.TransformFinalBlock(new byte[0], 0, 0);
                        hash = BitConverter.ToString(sha.Hash).Replace("-", "").ToLowerInvariant();
                    }
                    complete = true;
                    return hash;
                } finally {
                    if (created && !complete) { try { File.Delete(destination); } catch { } }
                }
            }
        }
    }

    // Numero de entradas de un directorio fijado (sin recursion).
    public static int CountEntries(TandaDir directory) {
        return Directory.GetFileSystemEntries(directory.Path).Length;
    }

    // Fichero cualquiera por ruta completa (p. ej. el exe medido): cada componente sin seguir enlaces; el handle queda abierto SIN
    // compartir escritura ni borrado mientras dure el objeto (no se puede cambiar ni renombrar). No lee nada al bloquear.
    public static TandaLocked LockFile(string fullPath) {
        CheckAbsolute(fullPath);
        string[] parts = fullPath.Substring(3).Split('\\');
        string[] folders = new string[parts.Length - 1];
        Array.Copy(parts, folders, folders.Length);
        TandaDir directory = OpenDirectory(fullPath.Substring(0, 3), folders);
        try {
            SafeFileHandle handle = OpenFile(directory, parts[parts.Length - 1], GenericRead, ShareRead, OpenExisting);
            if (handle == null) throw new TandaFsException("no existe " + parts[parts.Length - 1]);
            FileStream stream = new FileStream(handle, FileAccess.Read);
            try { return new TandaLocked(directory, stream); } catch { stream.Dispose(); throw; }
        } catch { directory.Dispose(); throw; }
    }
}
