#requires -Version 5.1
# Prueba de vida de la tarea elevada del sampler (-SoloCadena): solo escribe un fichero y sale.
# No ejecuta PresentMon, Python ni ventanas; lo lanza el Programador de tareas con Windows PowerShell 5.1 del sistema.
# Escribe SOLO en <tanda>\salida-elevada (carpeta solo de administradores): el usuario no puede falsificar la prueba
# ni redirigir la escritura elevada con un junction en su evidencia.
param([Parameter(Mandatory)][string]$Salida)
$ErrorActionPreference='Stop'
$path=[IO.Path]::GetFullPath($Salida)
if($path -notmatch '\A[Cc]:\\VantareQA\\tanda-\d{8}T\d{6}Z\\salida-elevada\\sampler-vida\.json\z'){throw 'VIDA_SAMPLER: salida fuera de la tanda'}
for($entry=[IO.Path]::GetDirectoryName($path);$entry;$entry=[IO.Path]::GetDirectoryName($entry)){
 if([IO.File]::GetAttributes($entry) -band [IO.FileAttributes]::ReparsePoint){throw "VIDA_SAMPLER: enlace en $entry"}
}
if(Test-Path -LiteralPath $path){throw 'VIDA_SAMPLER: la prueba ya existe'}
$identity=[Security.Principal.WindowsIdentity]::GetCurrent()
# Por SID (S-1-5-32-544): en un Windows en español el grupo se llama «Administradores».
$elevated=(New-Object Security.Principal.WindowsPrincipal $identity).IsInRole([Security.Principal.SecurityIdentifier]'S-1-5-32-544')
$proof=@{utc=[DateTime]::UtcNow.ToString('o');exe=(Get-Process -Id $PID).Path;elevated=$elevated;ps_major=$PSVersionTable.PSVersion.Major}
[IO.File]::WriteAllText($path,($proof|ConvertTo-Json -Compress))
exit 0
