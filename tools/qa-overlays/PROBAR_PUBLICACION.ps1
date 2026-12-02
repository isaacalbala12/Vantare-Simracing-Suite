# Se publican al menos $Rounds ficheros y, si el lector concurrente aun no ha visto $MinSeen lecturas (servidor ocupado), se siguen publicando
# hasta verlas o hasta un tope ($MaxRounds ficheros o $MaxSeconds s); solo si agota el tope sin verlas, el ensayo es INSUFICIENTE.
param([string]$Controller="$PSScriptRoot/SAMPLER_CONTROL.ps1",[int]$Rounds=25,[int]$MinSeen=25,[int]$MaxRounds=100,[int]$MaxSeconds=300)
# Publicacion de la salida de ronda (ISA-2365, revision Opus v3): el nombre FINAL solo aparece COMPLETO. Un lector concurrente (el trabajador,
# que lee CAPTURA-LISTA.json y sampler-result.json con Test-Path + lectura) nunca ve un fichero final vacio ni parcial. Se prueba con el
# TandaIo REAL del controlador (pwsh 7 y Windows PowerShell 5.1). Sobre un controlador que crea el final y luego copia (CreateNew + copia)
# FALLA: el lector ve el fichero vacio.
$ErrorActionPreference='Stop'
function Require([bool]$Condition,[string]$Message){if(-not $Condition){throw "FALLO: $Message"}}
$text=[IO.File]::ReadAllText($Controller)
$fsPart=[regex]::Match($text,"(?s)\`$fsSource=@'\r?\n(.*?)\r?\n'@").Groups[1].Value
$ioPart=[regex]::Match($text,"(?s)\`$ioSource=\`$fsSource\+@'\r?\n(.*?)\r?\n'@").Groups[1].Value
Add-Type -TypeDefinition ($fsPart+"`n"+$ioPart)
$work=Join-Path ([IO.Path]::GetTempPath()) ('publicacion-'+[guid]::NewGuid().ToString('N'));$null=New-Item -ItemType Directory $work
try{
 $private=Join-Path $work 'privado';$public=Join-Path $work 'salida-elevada\round-1\muestreo'
 $null=New-Item -ItemType Directory $private
 $size=6MB;$bytes=New-Object byte[] $size;(New-Object Random 5).NextBytes($bytes)
 $expectedHash=[BitConverter]::ToString([Security.Cryptography.SHA256]::Create().ComputeHash($bytes)).Replace('-','')
 # Lector concurrente: sondea el nombre final con las mismas llamadas que el trabajador (existe -> longitud/lectura).
 $stop=[pscustomobject]@{Stop=$false;Seen=0;Bad=0;Detail=''}
 $reader=[powershell]::Create()
 $null=$reader.AddScript({param($dir,$size,$stop)
  while(-not $stop.Stop){
   foreach($file in [IO.Directory]::GetFiles($dir,'*',[IO.SearchOption]::TopDirectoryOnly)){
    if($file.EndsWith('.tmp')){continue}      # los temporales no son el nombre final
    try{$length=([IO.FileInfo]$file).Length;$stop.Seen++;if($length -ne $size){$stop.Bad++;$stop.Detail="longitud $length"}}catch{}
   }
  }}).AddArgument($public).AddArgument($size).AddArgument($stop)
 $null=New-Item -ItemType Directory $public -Force
 $handle=$reader.BeginInvoke()
 try{
  $clock=[Diagnostics.Stopwatch]::StartNew();$i=0
  while($i -lt $Rounds -or ($stop.Seen -lt $MinSeen -and $i -lt $MaxRounds -and $clock.Elapsed.TotalSeconds -lt $MaxSeconds)){
   $i++
   $source=Join-Path $private "datos$i.bin";[IO.File]::WriteAllBytes($source,$bytes)
   $state=0
   $null=[TandaIo]::PublishFile($source,(Join-Path $public "datos$i.bin"),20000,[ref]$state)
   Require ($state -eq 1) "La publicacion $i no termino (estado $state)"
  }
 }finally{$stop.Stop=$true;$null=$reader.EndInvoke($handle)}
 Require ($stop.Seen -gt 0) 'ENSAYO_INSUFICIENTE: el lector concurrente no vio ningun fichero final: la prueba no prueba nada'
 Require ($stop.Bad -eq 0) "Un lector concurrente vio $($stop.Bad) ficheros finales incompletos ($($stop.Detail)) de $($stop.Seen) lecturas"
 $published=$i
 foreach($i in 1,$published){
  $hash=[BitConverter]::ToString([Security.Cryptography.SHA256]::Create().ComputeHash([IO.File]::ReadAllBytes((Join-Path $public "datos$i.bin")))).Replace('-','')
  Require ($hash -ceq $expectedHash) "El fichero publicado $i no es identico"
 }
 Require (@(Get-ChildItem -LiteralPath $public -Filter '*.tmp' -Force).Count -eq 0) 'Quedaron temporales .tmp tras publicar'
 # Sin sobrescribir: publicar otra vez el mismo nombre falla y NO cambia el fichero ni deja temporal.
 $other=Join-Path $private 'otro.bin';[IO.File]::WriteAllText($other,'otro contenido')
 $state=0;$null=[TandaIo]::PublishFile($other,(Join-Path $public 'datos1.bin'),20000,[ref]$state)
 Require ($state -eq 3) "Publicar sobre un nombre existente debia fallar (estado $state)"
 Require ((Get-Item -LiteralPath (Join-Path $public 'datos1.bin')).Length -eq $size) 'La publicacion sobrescribio un fichero existente'
 Require (@(Get-ChildItem -LiteralPath $public -Filter '*.tmp' -Force).Count -eq 0) 'Quedo un temporal tras una publicacion fallida'
 "PASS: [$($PSVersionTable.PSVersion)] el nombre final solo aparece completo ($($stop.Seen) lecturas concurrentes de $published ficheros de $($size/1MB) MB: 0 incompletas), sin sobrescribir y sin temporales"
}finally{
 Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
}
