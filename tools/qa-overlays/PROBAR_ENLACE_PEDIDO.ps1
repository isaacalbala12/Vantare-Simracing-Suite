param([string]$Controller="$PSScriptRoot/SAMPLER_CONTROL.ps1",[int]$Seconds=6,[int]$Load=4)
# Reproduce el hueco entre comprobar y abrir del pedido: un "trabajador" alterna un fichero normal con un enlace simbolico
# a un pedido valido mientras se llama a Test-RoundRequest del controlador (codigo real, extraido por AST).
$ErrorActionPreference='Stop'
$errors=$null;$tokens=$null
$ast=[Management.Automation.Language.Parser]::ParseFile($Controller,[ref]$tokens,[ref]$errors)
$names='Add-Log','Add-LogOnce','Test-ReparseChain','Read-SmallFile','Test-RoundRequest'
foreach($f in $ast.FindAll({param($n)$n -is [Management.Automation.Language.FunctionDefinitionAst] -and $n.Name -in $names},$true)){Invoke-Expression $f.Extent.Text}
$io=[regex]::Match([IO.File]::ReadAllText($Controller),"(?s)\`$ioSource=@'\r?\n(.*?)\r?\n'@").Groups[1].Value
Add-Type -TypeDefinition $io
$work=Join-Path ([IO.Path]::GetTempPath()) ('carrera-enlace-'+[guid]::NewGuid().ToString('N'));$null=New-Item -ItemType Directory $work
$script:Session=Join-Path $work 'tanda';$script:Evidence=Join-Path $script:Session 'evidence';$script:Out=$null;$script:Noted=@{};$script:ReadState=3
$dir=Join-Path $script:Evidence 'perf\round-1';$null=New-Item -ItemType Directory $dir -Force
$path=Join-Path $dir 'sampler-pedido.json'
$valid=Join-Path $work 'valido.json';[IO.File]::WriteAllText($valid,'{"id":"round-1"}')
# --- Parte determinista: lo que lee TandaIo con ruta esperada (se ejecuta con el CLR de pwsh 7 y con el de Windows PowerShell 5.1) ---
function Require([bool]$Condition,[string]$Message){if(-not $Condition){throw "FALLO: $Message"}}
$hasFinalPath=[bool]([TandaIo].GetMethod('FinalDirectory'))
if(-not $hasFinalPath){Write-Warning 'El controlador no tiene la comprobacion de la ruta final del handle (codigo anterior): se mide la carrera y se falla'}
if($hasFinalPath){
$unit=Join-Path $work 'unidad';$null=New-Item -ItemType Directory -Path (Join-Path $unit 'real') -Force
$unitFinal=[TandaIo]::FinalDirectory($unit)
Require ($unitFinal -like '?:\*' -and $unitFinal -notmatch '~\d') "FinalDirectory no devolvio la ruta canonica: $unitFinal"
$real=Join-Path $unit 'real\pedido.json';[IO.File]::WriteAllText($real,'{"id":"round-1"}')
$state=0
function Read-Expected([string]$Path,[string]$Relative){[TandaIo]::ReadSmall($Path,256,2000,($unitFinal+$Relative),[ref]$script:state)}
Require ((Read-Expected $real '\real\pedido.json') -ceq '{"id":"round-1"}' -and $state -eq 1) 'Un fichero normal en su ruta esperada no se leyo (ruta 8.3 de TEMP incluida)'
$symlink=Join-Path $unit 'enlace.json';$null=New-Item -ItemType SymbolicLink -Path $symlink -Target $real
$text=Read-Expected $symlink '\enlace.json'
Require ($null -eq $text -and $state -eq 4) "Se leyo a traves de un enlace simbolico (estado $state)"
$junction=Join-Path $unit 'union';$null=New-Item -ItemType Junction -Path $junction -Target (Join-Path $unit 'real')
$text=Read-Expected (Join-Path $junction 'pedido.json') '\union\pedido.json'
Require ($null -eq $text -and $state -eq 4) "Se leyo a traves de un junction (estado $state)"
$hard=Join-Path $unit 'duro.json';$null=New-Item -ItemType HardLink -Path $hard -Target $real
$text=Read-Expected $hard '\duro.json'
Require ($null -eq $text -and $state -eq 4) "Se leyo un fichero con dos enlaces duros (estado $state)"
Remove-Item -LiteralPath $hard -Force
$text=Read-Expected $real '\real\pedido.json'
Require ($text -ceq '{"id":"round-1"}' -and $state -eq 1) 'Tras quitar el enlace duro el fichero deberia leerse'
$folder=Join-Path $unit 'real';$text=[TandaIo]::ReadSmall($folder,256,2000,($unitFinal+'\real'),[ref]$state)
Require ($null -eq $text -and $state -ne 1) 'Se leyo un directorio como si fuera un pedido'
# Control de la prueba: con la firma antigua (sin ruta esperada) el enlace SI se sigue; lo que lo impide es la comprobacion.
$text=[TandaIo]::ReadSmall($symlink,256,2000,[ref]$state)
Require ($text -ceq '{"id":"round-1"}' -and $state -eq 1) 'La firma sin ruta esperada deberia seguir el enlace (control de la prueba)'
(Get-Item -LiteralPath $symlink -Force).Delete();(Get-Item -LiteralPath $junction -Force).Delete()
}
$flip=[powershell]::Create()
$null=$flip.AddScript({param($path,$valid,$stop)
 $bad='{"id":"round-1"} ; calc'
 while(-not $stop.Stop){
  [IO.File]::WriteAllText($path,$bad)
  [Threading.Thread]::SpinWait(2000)
  try{[IO.File]::Delete($path);$null=New-Item -ItemType SymbolicLink -Path $path -Target $valid}catch{}
  [Threading.Thread]::SpinWait(2000)
  try{[IO.File]::Delete($path)}catch{}
 }}).AddArgument($path).AddArgument($valid).AddArgument(($stopFlag=[pscustomobject]@{Stop=$false}))
$handle=$flip.BeginInvoke()
$loads=@();for($i=0;$i -lt $Load;$i++){$p=[powershell]::Create();$null=$p.AddScript({$x=0;while(-not $args[0].Stop){$x++}}).AddArgument($stopFlag);$loads+=@{p=$p;h=$p.BeginInvoke()}}
$accepted=0;$calls=0
$until=[DateTime]::UtcNow.AddSeconds($Seconds)
while([DateTime]::UtcNow -lt $until){
 $script:Noted=@{}
 if(Test-RoundRequest 'round-1'){
  # Aceptado: comprobar si en ese instante lo que habia era el enlace (el valor aceptado vino del destino del enlace).
  $accepted++
 }
 $calls++
}
$stopFlag.Stop=$true;$null=$flip.EndInvoke($handle);foreach($l in $loads){$null=$l.p.EndInvoke($l.h)}
Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
if(-not $hasFinalPath){throw "FALLO: el controlador no comprueba la ruta final del handle ($accepted de $calls pedidos de enlace aceptados en la carrera)"}
if($calls -lt 200){throw "FALLO: el ensayo apenas examinó pedidos ($calls)"}
if($accepted){throw "FALLO: el controlador aceptó $accepted de $calls pedidos que eran un enlace simbólico cambiado entre comprobar y abrir"}
"PASS: [$($PSVersionTable.PSVersion)] enlaces simbólicos, junctions y enlaces duros rechazados (estado 4); ningún pedido de enlace simbólico alternado con un fichero normal fue aceptado ($calls lecturas en $Seconds s con $Load hilos de carga)"
