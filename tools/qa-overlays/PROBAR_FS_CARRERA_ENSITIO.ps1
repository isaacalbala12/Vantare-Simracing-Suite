# Carrera EN SITIO (ISA-2365, revision Opus): el trabajador convierte la carpeta YA FIJADA (vacia) en junction, sin renombrarla ni
# borrarla, hacia otra con un fichero del mismo nombre. Solo usa OpenDirectory/ReadText/Exists/CountEntries (existen en cualquier
# version de TandaFs.cs), de modo que sobre un TandaFs anterior (que reabre por nombre) FALLA POR LA FUGA y no por la API.
# La carrera dura al menos $RaceSeconds s y hasta lograr un minimo de vueltas y de conversiones a junction, con un tope generoso ($MaxSeconds s):
# no depende de lo ocupado que este el servidor. Solo si agota el tope sin llegar al minimo, el ensayo es INSUFICIENTE.
param([string]$Source="$PSScriptRoot/TandaFs.cs",[int]$RaceSeconds=6,[int]$MaxSeconds=300)
$ErrorActionPreference='Stop'
function Require([bool]$Condition,[string]$Message){if(-not $Condition){throw "FALLO: $Message"}}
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
$work=Join-Path ([IO.Path]::GetTempPath()) ('tandafs-ensitio-'+[guid]::NewGuid().ToString('N'));$null=New-Item -ItemType Directory $work
$trusted=Join-Path $work 'confianza';$null=New-Item -ItemType Directory $trusted
try{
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
 $reads=0;$blocked=0;$leaks=0;$unexpected=0;$clock=[Diagnostics.Stopwatch]::StartNew()
 try{
  while($clock.Elapsed.TotalSeconds -lt $MaxSeconds -and ($clock.Elapsed.TotalSeconds -lt $RaceSeconds -or ($reads+$blocked) -le 50 -or $stop2.Set -le 20)){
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
 Require ($leaks -eq 0) "Tras fijar la carpeta, una apertura siguio el junction puesto en sitio ($leaks veces)"
 Require ($unexpected -eq 0) "Lecturas en la carrera 2: $reads, cerradas por reparse: $blocked, errores inesperados: $unexpected"
 Require ($stop2.Set -gt 20) "ENSAYO_INSUFICIENTE: la prueba no logro convertir la carpeta en junction ($($stop2.Set) veces en $([math]::Round($clock.Elapsed.TotalSeconds,1)) s): no prueba nada"
 Require (($reads+$blocked) -gt 50) "ENSAYO_INSUFICIENTE: lecturas en la carrera 2: $reads, cerradas por reparse: $blocked en $([math]::Round($clock.Elapsed.TotalSeconds,1)) s"
 Require (@(Get-ChildItem -LiteralPath $victim -Force).Count -eq 1) 'Aparecio algo en el destino del junction'

 "PASS: [$($PSVersionTable.PSVersion)] carpeta fijada convertida EN SITIO en junction: 0 fugas ($reads lecturas, $blocked cerradas por reparse, $($stop2.Set) conversiones en $([math]::Round($clock.Elapsed.TotalSeconds,1)) s)"
}finally{
 foreach($path in Get-ChildItem -LiteralPath $work -Recurse -Force -Attributes ReparsePoint -ErrorAction SilentlyContinue){try{$path.Delete()}catch{}}
 Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
}
