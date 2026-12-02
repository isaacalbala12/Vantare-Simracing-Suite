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
if($calls -lt 200){throw "FALLO: el ensayo apenas examinó pedidos ($calls)"}
if($accepted){throw "FALLO: el controlador aceptó $accepted de $calls pedidos que eran un enlace simbólico cambiado entre comprobar y abrir"}
"PASS: ningún pedido de enlace simbólico alternado con un fichero normal fue aceptado ($calls lecturas en $Seconds s con $Load hilos de carga)"
