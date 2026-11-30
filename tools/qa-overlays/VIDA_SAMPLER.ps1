#requires -Version 5.1
# Prueba de vida de la tarea elevada del sampler (-SoloCadena): solo escribe un fichero y sale.
# No ejecuta PresentMon, Python ni ventanas; lo lanza el Programador de tareas con Windows PowerShell 5.1 del sistema.
param([Parameter(Mandatory)][string]$Salida)
$ErrorActionPreference='Stop'
$path=[IO.Path]::GetFullPath($Salida)
if($path -notmatch '\A[Cc]:\\VantareQA\\tanda-\d{8}T\d{6}Z\\evidence\\cadena\\sampler-vida\.json\z'){throw 'VIDA_SAMPLER: salida fuera de la tanda'}
if(Test-Path -LiteralPath $path){throw 'VIDA_SAMPLER: la prueba ya existe'}
$identity=[Security.Principal.WindowsIdentity]::GetCurrent()
$elevated=([Security.Principal.WindowsPrincipal]$identity).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
$proof=@{utc=[DateTime]::UtcNow.ToString('o');exe=(Get-Process -Id $PID).Path;elevated=$elevated;ps_major=$PSVersionTable.PSVersion.Major}
[IO.File]::WriteAllText($path,($proof|ConvertTo-Json -Compress))
exit 0
