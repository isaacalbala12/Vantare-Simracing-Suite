# Ruta del exe del overlay que lanza el trabajador (ISA-2365): con separadores \ (Get-TandaHostImagePath), sin depender de que Windows normalice
# «bin/x.exe». Se comprueba con un PROCESO REAL: Process.MainModule.FileName no conserva «/» y TandaFs.LockFile (que rechaza «/» en un
# componente) acepta esa ruta. Sin PC remoto ni GPU; el ping que hace de overlay acaba solo.
$ErrorActionPreference='Stop'
. "$PSScriptRoot/TANDA.ps1" -SoloFunciones
function Require([bool]$Condition,[string]$Message){if(-not $Condition){throw "FALLO: $Message"}}
Add-Type -TypeDefinition ([IO.File]::ReadAllText((Join-Path $PSScriptRoot 'TandaFs.cs')))
$work=Join-Path ([IO.Path]::GetTempPath()) ('ruta-host-'+[guid]::NewGuid().ToString('N'));$null=New-Item -ItemType Directory $work
$process=$null
try{
 $kit=Join-Path $work 'kit';$null=New-Item -ItemType Directory (Join-Path $kit 'bin') -Force
 foreach($name in 'vantare-overlays.exe','vantare-overlays-rune.exe'){Copy-Item -LiteralPath (Join-Path $env:SystemRoot 'System32\PING.EXE') -Destination (Join-Path $kit "bin\$name")}
 # Raiz con barras normales (como llega de una linea de comandos o de un manifiesto): la ruta resultante NO las conserva.
 $mixedRoot=$kit.Replace('\','/')
 foreach($image in 'vantare-overlays.exe','vantare-overlays-rune.exe'){
  $path=Get-TandaHostImagePath $mixedRoot $image
  Require ($path -notmatch '/') "La ruta del host conserva «/»: $path"
  Require ($path -ceq (Join-Path $kit "bin\$image")) "La ruta del host no es la esperada: $path"
  Require ([IO.File]::Exists($path)) 'La ruta del host no existe'
 }
 # Proceso real lanzado con la ruta del helper: MainModule.FileName sin «/», y el bloqueo (que valida cada componente) la acepta.
 $process=[Diagnostics.Process]::Start((Get-TandaHostImagePath $mixedRoot 'vantare-overlays.exe'),'-n 6 127.0.0.1')
 Start-Sleep -Milliseconds 400
 $fileName=$process.MainModule.FileName
 Require ($fileName -notmatch '/') "Process.MainModule.FileName conserva «/»: $fileName"
 $lock=[TandaFs]::LockFile($fileName)
 try{Require ($lock.Length -gt 0 -and $lock.ComputeSha256() -ceq (Get-FileHash -LiteralPath $fileName -Algorithm SHA256).Hash.ToLowerInvariant()) 'El bloqueo de la imagen del proceso real no leyo el mismo fichero'}finally{$lock.Dispose()}
 # Solo los dos exes del contrato.
 foreach($bad in 'otro.exe','..\otro.exe','bin/vantare-overlays.exe','vantare-overlays.exe ','','VANTARE-OVERLAYS.EXE'){
  $threw=$false;try{$null=Get-TandaHostImagePath $mixedRoot $bad}catch{$threw=$true}
  Require $threw "Se acepto la imagen fuera de contrato: '$bad'"
 }
 "PASS: [$($PSVersionTable.PSVersion)] el exe del overlay se lanza con ruta con \ (la raiz con / se normaliza), el proceso real no conserva «/» y TandaFs.LockFile acepta su ruta; solo los dos exes del contrato"
}finally{
 if($process){$null=$process.WaitForExit(30000)}
 Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
}
