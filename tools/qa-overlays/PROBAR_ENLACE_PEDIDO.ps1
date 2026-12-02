# La carrera dura HASTA examinar un minimo de pedidos (y al menos $Seconds s) o hasta un tope generoso ($MaxSeconds s): no depende de lo
# ocupado que este el servidor. Solo si agota el tope sin llegar al minimo el ensayo es INSUFICIENTE (ENSAYO_INSUFICIENTE, que no es una
# aceptacion del controlador); `accepted` sigue exigiendose 0 sin relajar.
param([string]$Controller="$PSScriptRoot/SAMPLER_CONTROL.ps1",[int]$Seconds=6,[int]$Load=4,[int]$MinReads=300,[int]$MaxSeconds=300)
# Pedido de ronda y root-info: el controlador elevado NO debe seguir enlaces que el trabajador (dueno de evidence) cambie entre una
# comprobacion y la apertura. Se prueba con el codigo REAL del controlador (extraido por AST/regex) con el CLR de pwsh 7 y con el de
# Windows PowerShell 5.1. Sobre un controlador anterior (sin TandaFs) mide la carrera y FALLA.
$ErrorActionPreference='Stop'
function Require([bool]$Condition,[string]$Message){if(-not $Condition){throw "FALLO: $Message"}}
$errors=$null;$tokens=$null
$ast=[Management.Automation.Language.Parser]::ParseFile($Controller,[ref]$tokens,[ref]$errors)
$names='Add-Log','Add-LogOnce','Test-ReparseChain','Read-SmallFile','Test-RoundRequest'
foreach($f in $ast.FindAll({param($n)$n -is [Management.Automation.Language.FunctionDefinitionAst] -and $n.Name -in $names},$true)){Invoke-Expression $f.Extent.Text}
$text=[IO.File]::ReadAllText($Controller)
$fsPart=[regex]::Match($text,"(?s)\`$fsSource=@'\r?\n(.*?)\r?\n'@").Groups[1].Value
if($fsPart){
 $ioPart=[regex]::Match($text,"(?s)\`$ioSource=\`$fsSource\+@'\r?\n(.*?)\r?\n'@").Groups[1].Value
 Add-Type -TypeDefinition ($fsPart+"`n"+$ioPart)
}else{
 Add-Type -TypeDefinition ([regex]::Match($text,"(?s)\`$ioSource=@'\r?\n(.*?)\r?\n'@").Groups[1].Value)
}
$hasFs=[bool]('TandaFs' -as [type])
$work=Join-Path ([IO.Path]::GetTempPath()) ('carrera-enlace-'+[guid]::NewGuid().ToString('N'));$null=New-Item -ItemType Directory $work
$script:Session=Join-Path $work 'tanda';$script:Evidence=Join-Path $script:Session 'evidence';$script:Out=$null;$script:Noted=@{};$script:ReadState=3
function New-RawLink([string]$Path,[string]$Target,[switch]$Directory){$flag=if($Directory){'/D'}else{''};$null=& cmd.exe /c "mklink $flag `"$Path`" `"$Target`" >NUL";if($LASTEXITCODE){throw "mklink fallo: $Path"}}
try{
 # --- Parte determinista (solo si el controlador tiene TandaFs): estado 4 = enlace/ruta no admitida, 5 = no existe ---
 if(-not $hasFs){Write-Warning 'El controlador no tiene la lectura sin seguir enlaces (codigo anterior): se mide la carrera y se falla'}
 else{
  $unit=Join-Path $work 'unidad';$null=New-Item -ItemType Directory -Path (Join-Path $unit 'real') -Force
  $real=Join-Path $unit 'real\pedido.json';[IO.File]::WriteAllText($real,'{"id":"round-1"}')
  $script:state=0
  function Read-Unit([string[]]$Components,[string]$Name,[int]$Max=256){[TandaIo]::ReadSmall($unit,[string[]]$Components,$Name,$Max,2000,[ref]$script:state)}
  Require ((Read-Unit @('real') 'pedido.json') -ceq '{"id":"round-1"}' -and $state -eq 1) 'Un fichero normal no se leyo (ruta 8.3 de TEMP incluida)'
  $null=Read-Unit @('real') 'no-existe.json';Require ($state -eq 5) "Un fichero ausente deberia dar estado 5 ($state)"
  $null=Read-Unit @('real-no-existe') 'pedido.json';Require ($state -eq 5) "Una carpeta ausente deberia dar estado 5 ($state)"
  [IO.File]::WriteAllText((Join-Path $unit 'real\grande.json'),('x'*300))
  $null=Read-Unit @('real') 'grande.json';Require ($state -eq 2) "Un fichero grande deberia dar estado 2 ($state)"
  $symlink=Join-Path $unit 'real\enlace.json';$null=New-Item -ItemType SymbolicLink -Path $symlink -Target $real
  $text=Read-Unit @('real') 'enlace.json';Require ($null -eq $text -and $state -eq 4) "Se leyo a traves de un enlace simbolico (estado $state)"
  $junction=Join-Path $unit 'union';$null=New-Item -ItemType Junction -Path $junction -Target (Join-Path $unit 'real')
  $text=Read-Unit @('union') 'pedido.json';Require ($null -eq $text -and $state -eq 4) "Se leyo a traves de un junction (estado $state)"
  New-RawLink (Join-Path $unit 'red') '\\127.0.0.1\C$' -Directory
  $text=Read-Unit @('red') 'x.json';Require ($null -eq $text -and $state -eq 4) "Se siguio un enlace a una ruta de red (estado $state)"
  $hard=Join-Path $unit 'real\duro.json';$null=New-Item -ItemType HardLink -Path $hard -Target $real
  $text=Read-Unit @('real') 'duro.json';Require ($null -eq $text -and $state -eq 4) "Se leyo un fichero con dos enlaces duros (estado $state)"
  Remove-Item -LiteralPath $hard -Force
  $text=Read-Unit @('real') 'pedido.json';Require ($text -ceq '{"id":"round-1"}' -and $state -eq 1) 'Tras quitar el enlace duro el fichero deberia leerse'
  $text=Read-Unit @() 'real';Require ($null -eq $text -and $state -ne 1) 'Se leyo un directorio como si fuera un pedido'
  (Get-Item -LiteralPath $symlink -Force).Delete();(Get-Item -LiteralPath $junction -Force).Delete();(Get-Item -LiteralPath (Join-Path $unit 'red') -Force).Delete()
 }

 # --- Carrera: un "trabajador" alterna un fichero normal (nunca valido) con un enlace simbolico a un pedido valido ---
 $dir=Join-Path $script:Evidence 'perf\round-1';$null=New-Item -ItemType Directory $dir -Force
 $path=Join-Path $dir 'sampler-pedido.json'
 $valid=Join-Path $work 'valido.json';[IO.File]::WriteAllText($valid,'{"id":"round-1"}')
 $stopFlag=[pscustomobject]@{Stop=$false}
 $flip=[powershell]::Create()
 $null=$flip.AddScript({param($path,$valid,$stop)
  $bad='{"id":"round-1"} ; calc'
  while(-not $stop.Stop){
   [IO.File]::WriteAllText($path,$bad)
   [Threading.Thread]::SpinWait(2000)
   try{[IO.File]::Delete($path);$null=New-Item -ItemType SymbolicLink -Path $path -Target $valid}catch{}
   [Threading.Thread]::SpinWait(2000)
   try{[IO.File]::Delete($path)}catch{}
  }}).AddArgument($path).AddArgument($valid).AddArgument($stopFlag)
 $handle=$flip.BeginInvoke()
 $loads=@();for($i=0;$i -lt $Load;$i++){$p=[powershell]::Create();$null=$p.AddScript({$x=0;while(-not $args[0].Stop){$x++}}).AddArgument($stopFlag);$loads+=@{p=$p;h=$p.BeginInvoke()}}
 $accepted=0;$calls=0
 $clock=[Diagnostics.Stopwatch]::StartNew()
 while($clock.Elapsed.TotalSeconds -lt $MaxSeconds -and ($clock.Elapsed.TotalSeconds -lt $Seconds -or $calls -lt $MinReads)){
  $script:Noted=@{}
  if(Test-RoundRequest 'round-1'){$accepted++}
  $calls++
 }
 $elapsed=[math]::Round($clock.Elapsed.TotalSeconds,1)
 $stopFlag.Stop=$true;$null=$flip.EndInvoke($handle);foreach($l in $loads){$null=$l.p.EndInvoke($l.h)}
 if(-not $hasFs){throw "FALLO: el controlador no abre sin seguir enlaces ($accepted de $calls pedidos de enlace aceptados en la carrera)"}
 if($accepted){throw "FALLO: el controlador acepto $accepted de $calls pedidos que eran un enlace simbolico cambiado entre comprobar y abrir"}
 if($calls -lt $MinReads){throw "ENSAYO_INSUFICIENTE: el ensayo apenas examino pedidos ($calls de al menos $MinReads en $elapsed s con $Load hilos de carga): el servidor esta demasiado ocupado; no es una aceptacion del controlador"}
 "PASS: [$($PSVersionTable.PSVersion)] enlaces simbolicos, junctions, rutas de red y enlaces duros rechazados; ningun pedido de enlace alternado con un fichero normal fue aceptado ($calls lecturas en $elapsed s con $Load hilos de carga)"
}finally{
 foreach($path in Get-ChildItem -LiteralPath $work -Recurse -Force -Attributes ReparsePoint -ErrorAction SilentlyContinue){try{$path.Delete()}catch{}}
 Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
}
