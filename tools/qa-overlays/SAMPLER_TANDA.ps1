# Only this fixed task is elevated (Windows PowerShell 5.1 del sistema). Never invokes captures, lifecycle or Python.
[CmdletBinding()]
param([Parameter(Mandatory)][string]$Kit,[Parameter(Mandatory)][string]$Round,[Parameter(Mandatory)][string]$Salida,[ValidateSet(60,65)][int]$Seconds)
$ErrorActionPreference='Stop'
# 1) Entorno del proceso elevado: módulos solo del sistema (no Documents\WindowsPowerShell\Modules ni PSModulePath de
#    HKCU) y ninguna variable de perfilador/arranque del CLR (si existe, el proceso ya está comprometido: abortar).
$env:PSModulePath=Join-Path $PSHOME 'Modules'
foreach($name in 'COR_ENABLE_PROFILING','COR_PROFILER','COR_PROFILER_PATH','COR_PROFILER_PATH_32','COR_PROFILER_PATH_64','CORECLR_ENABLE_PROFILING','DOTNET_STARTUP_HOOKS'){
 if([Environment]::GetEnvironmentVariable($name)){throw "SAMPLER_ENTORNO: $name definido; no ejecutar elevado"}
}
# 2) Rutas: kit, ronda (solo lectura de root-info.json) y salida dentro de la misma tanda, sin enlaces.
function Assert-SamplerPath([string]$Path,[string]$Pattern){
 $full=[IO.Path]::GetFullPath($Path)
 if($full -notmatch $Pattern){throw "SAMPLER_RUTA: $full fuera de la tanda"}
 for($entry=$full;$entry;$entry=[IO.Path]::GetDirectoryName($entry)){
  if((Test-Path -LiteralPath $entry) -and ([IO.File]::GetAttributes($entry) -band [IO.FileAttributes]::ReparsePoint)){throw "SAMPLER_RUTA: enlace en $entry"}
 }
 $full
}
$tanda='\A[Cc]:\\VantareQA\\tanda-\d{8}T\d{6}Z'
$Kit=Assert-SamplerPath $Kit ($tanda+'\\kit\z')
$session=[IO.Path]::GetDirectoryName($Kit)
$Round=Assert-SamplerPath $Round ($tanda+'\\evidence\\perf\\[a-z0-9-]+\z')
$Salida=Assert-SamplerPath $Salida ($tanda+'\\salida-elevada\\[a-z0-9-]+\z')
if(-not $Round.StartsWith($session+'\',[StringComparison]::OrdinalIgnoreCase) -or -not $Salida.StartsWith($session+'\',[StringComparison]::OrdinalIgnoreCase)){throw 'SAMPLER_RUTA: ronda o salida de otra tanda'}
# 3) Hash del manifiesto (carpeta solo de administradores) de TODO lo que este proceso ejecuta o compila, justo antes.
$manifest=Get-Content -LiteralPath (Join-Path $Kit 'manifiesto.json') -Raw|ConvertFrom-Json
$hashes=@{};foreach($row in $manifest.files){$hashes[[string]$row.path]=[string]$row.sha256}
$sampler='vantare-v2/native/pruebas-rune/muestreador'
foreach($relative in @("$sampler/MUESTREAR.ps1","$sampler/FAMILIA.ps1","$sampler/Captura.cs","$sampler/Contadores.cs","$sampler/Temperatura.cs",'bin/PresentMon-2.6.0-x64.exe')){
 $file=Join-Path $Kit $relative
 if(-not $hashes.ContainsKey($relative) -or (Get-FileHash -LiteralPath $file -Algorithm SHA256).Hash -ine $hashes[$relative]){throw "SAMPLER_HASH: $relative no coincide con el manifiesto"}
}
if($env:VANTARE_SIN_GRAFICOS -eq '1' -or $env:COMPUTERNAME -ieq 'SAPPHIREOS'){throw 'GRAPHICS_DISABLED: sampler real prohibido en servidor'}
$principal=New-Object Security.Principal.WindowsPrincipal ([Security.Principal.WindowsIdentity]::GetCurrent())
if(-not $principal.IsInRole([Security.Principal.SecurityIdentifier]'S-1-5-32-544')){throw 'Sampler ETW necesita token elevado'}
# 4) Temporales del compilador (csc.exe en 5.1) en una carpeta solo de administradores, no en %TEMP% del usuario.
$temp=Assert-SamplerPath (Join-Path $session 'salida-elevada\temp') ($tanda+'\\salida-elevada\\temp\z')
$env:TEMP=$temp;$env:TMP=$temp
$null=New-Item -ItemType Directory -Path $Salida
$code=1
try {
 # Existing sampler owns/cleans its GUID session in finally, including errors.
 & (Join-Path $Kit "$sampler/MUESTREAR.ps1") -RootInfoFile (Join-Path $Round 'root-info.json') -PresentMon (Join-Path $Kit 'bin/PresentMon-2.6.0-x64.exe') -OutputDirectory (Join-Path $Salida 'muestreo') -Seconds $Seconds -ProcessOnly *> (Join-Path $Salida 'sampler.log')
 $code=0
} catch {
 $_.Exception.Message|Add-Content -LiteralPath (Join-Path $Salida 'sampler.log')
} finally {
 $final=Join-Path $Salida 'sampler-result.json'
 @{code=$code;finished=$true;role='PresentMon/ETW only'}|ConvertTo-Json|Set-Content -LiteralPath ($final+'.tmp') -Encoding utf8
 [IO.File]::Move($final+'.tmp',$final)
}
exit $code
