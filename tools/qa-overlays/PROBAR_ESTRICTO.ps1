#requires -Version 7
# Rutas que SOLO corren en la cita (scp, SSH, limpieza remota, aborto, sampler, archivo de evidencia) ejecutadas de verdad bajo
# Set-StrictMode -Version Latest (como TANDA.ps1) con ejecutables FALSOS de scp y ssh que devuelven codigos y salidas controlados.
# Las otras pruebas sustituyen estas funciones por mocks y nunca las ejecutan bajo StrictMode: «$script:TandaScpExe cannot be retrieved
# because it has not been set» llego a la cita sin que ninguna prueba lo viera. Sin PC, sin SSH real, sin GPU.
$ErrorActionPreference='Stop'
. "$PSScriptRoot/TANDA.ps1" -SoloFunciones
Set-StrictMode -Version Latest
function Require([bool]$Condition,[string]$Message){if(-not $Condition){throw "FALLO: $Message"}}
function Test-Throws([scriptblock]$Block,[string]$Pattern){try{& $Block;return $false}catch{return $_.Exception.Message -like $Pattern}}
$work=Join-Path ([IO.Path]::GetTempPath()) ('estricto-'+[guid]::NewGuid().ToString('N'));$null=New-Item -ItemType Directory $work
$oldPath=$env:PATH;$oldComputer=$env:COMPUTERNAME
$fakeNames='FAKE_EXIT','FAKE_OUT','FAKE_ERR','FAKE_SLEEP','FAKE_LOG','FAKE_STDIN'
try{
 # --- scp.cmd y ssh.cmd falsos al principio del PATH (Get-Command -CommandType Application los encuentra) ---
 $bin=Join-Path $work 'bin';$null=New-Item -ItemType Directory $bin
 $common=@'
if not defined FAKE_EXIT set FAKE_EXIT=0
if defined FAKE_SLEEP ping -n %FAKE_SLEEP% 127.0.0.1 >nul
if defined FAKE_ERR >&2 echo %FAKE_ERR%
if defined FAKE_OUT echo %FAKE_OUT%
exit /b %FAKE_EXIT%
'@
 [IO.File]::WriteAllText((Join-Path $bin 'scp.cmd'),"@echo off`r`n>> `"%FAKE_LOG%`" echo %*`r`n$($common -replace "`r?`n","`r`n")`r`n")
 [IO.File]::WriteAllText((Join-Path $bin 'ssh.cmd'),"@echo off`r`nfindstr `"^`" > `"%FAKE_STDIN%`"`r`n$($common -replace "`r?`n","`r`n")`r`n")
 $env:PATH="$bin;$oldPath"
 Require ((Get-Command scp -CommandType Application|Select-Object -First 1).Source -ieq (Join-Path $bin 'scp.cmd')) 'El scp falso no es el primero del PATH'
 Require ((Get-Command ssh -CommandType Application|Select-Object -First 1).Source -ieq (Join-Path $bin 'ssh.cmd')) 'El ssh falso no es el primero del PATH'
 function Set-Fake([int]$Exit=0,[string]$Out='',[string]$Err='',[int]$Sleep=0){
  foreach($n in $fakeNames){Remove-Item "Env:$n" -ErrorAction SilentlyContinue}
  $env:FAKE_EXIT=[string]$Exit;$env:FAKE_LOG=Join-Path $work 'scp.log';$env:FAKE_STDIN=Join-Path $work 'ssh-stdin.txt'
  if($Out){$env:FAKE_OUT=$Out};if($Err){$env:FAKE_ERR=$Err};if($Sleep){$env:FAKE_SLEEP=[string]$Sleep}
  Remove-Item $env:FAKE_LOG,$env:FAKE_STDIN -ErrorAction SilentlyContinue
 }

 # ===== Invoke-TandaScp (el que fallo en la cita: $script:TandaScpExe sin asignar) =====
 Set-Fake
 $code=Invoke-TandaScp @('origen','100.83.142.118:C:/destino') 30
 Require ($code -eq 0) "Invoke-TandaScp no devolvio 0 con un scp que sale con 0 ($code)"
 $logged=[IO.File]::ReadAllText($env:FAKE_LOG)
 Require ($logged -match 'BatchMode=yes' -and $logged -match 'StrictHostKeyChecking=yes' -and $logged -match 'origen') "Invoke-TandaScp no paso las opciones esperadas: $logged"
 Set-Fake -Exit 7
 Require ((Invoke-TandaScp @('a','b') 30) -eq 7) 'Invoke-TandaScp no devolvio el codigo de salida de scp'
 Set-Fake -Sleep 40
 $clock=[Diagnostics.Stopwatch]::StartNew()
 Require ((Invoke-TandaScp @('a','b') 2) -eq 124) 'Invoke-TandaScp no devolvio 124 al vencer el plazo total'
 Require ($clock.Elapsed.TotalSeconds -lt 30) 'Invoke-TandaScp no respeto el plazo total'

 # ===== Invoke-TandaSsh =====
 Set-Fake -Out 'hola'
 Require ((Invoke-TandaSsh 'vantare-qa@100.83.142.118' '$x=1' 30) -ceq 'hola') 'Invoke-TandaSsh no devolvio la salida'
 Require ([IO.File]::ReadAllText($env:FAKE_STDIN) -match 'x=1') 'El codigo no llego por stdin al ssh falso'
 Set-Fake -Exit 255 -Err 'Permission denied'
 Require (Test-Throws {$null=Invoke-TandaSsh 'vantare-qa@100.83.142.118' '$x=1' 30} 'SSH falló*Permission denied*') 'Invoke-TandaSsh no informo del motivo del fallo'
 Set-Fake -Exit 1 -Out 'CONTROLADOR_ERROR TANDA: x'
 Require (Test-Throws {$null=Invoke-TandaSsh 'vantare-qa@100.83.142.118' '$x=1' 30} 'SSH falló*CONTROLADOR_ERROR*') 'Invoke-TandaSsh no recogio CONTROLADOR_ERROR'
 Set-Fake -Sleep 40
 Require (Test-Throws {$null=Invoke-TandaSsh 'vantare-qa@100.83.142.118' '$x=1' 2} '*tiempo agotado*') 'Invoke-TandaSsh no fallo al vencer el plazo'

 # ===== Limpieza remota: Remove-TandaRemoteMeasurement =====
 $remote='C:/VantareQA/tanda-20261202T123740Z';$task='Vantare-tanda-20261202T123740Z'
 Set-Fake -Out 'ok'
 Remove-TandaRemoteMeasurement $remote $task
 $sent=[IO.File]::ReadAllText($env:FAKE_STDIN)
 Require ($sent -match 'Get-ScheduledTask' -and $sent -match [regex]::Escape($task) -and $sent -match 'QA_PROFILE_CLEANUP') 'La limpieza remota no envio lo esperado'
 Require (Test-Throws {Remove-TandaRemoteMeasurement 'C:/VantareQA/otra' $task} 'QA_PROFILE_CLEANUP*') 'La limpieza acepto una sesion no autorizada'
 Set-Fake -Exit 1 -Err 'fallo remoto'
 Require (Test-Throws {Remove-TandaRemoteMeasurement $remote $task} 'SSH falló*') 'La limpieza remota no propago el fallo de SSH'

 # ===== Aborto: Write-TandaServerAbort (con el probe por ssh y con ssh caido) =====
 $dest=Join-Path $work 'aborto-ok'
 Set-Fake -Out '{"task_info":{"state":"Ready","last_result":0},"remote_entries":["kit"]}'
 Write-TandaServerAbort ([Management.Automation.ErrorRecord]::new([Exception]::new('prueba de aborto'),'x',[Management.Automation.ErrorCategory]::NotSpecified,$null)) $dest $remote $task
 $abort=Get-Content -LiteralPath (Join-Path $dest 'aborto.json') -Raw|ConvertFrom-Json -AsHashtable
 Require ($abort.error -match 'prueba de aborto' -and $abort.task_info.state -ceq 'Ready') 'aborto.json no recogio el error y el estado de la tarea'
 $dest2=Join-Path $work 'aborto-ssh-caido'
 Set-Fake -Exit 255 -Err 'No route to host'
 Write-TandaServerAbort ([Management.Automation.ErrorRecord]::new([Exception]::new('otro aborto'),'x',[Management.Automation.ErrorCategory]::NotSpecified,$null)) $dest2 $remote $task
 $abort2=Get-Content -LiteralPath (Join-Path $dest2 'aborto.json') -Raw|ConvertFrom-Json -AsHashtable
 Require ($abort2.error -match 'otro aborto' -and $abort2.task_info_error) 'Con el PC caido aborto.json no registro el fallo del probe'

 # ===== Sampler: Start/Close/lecturas bajo StrictMode =====
 $session=Join-Path $work 'tanda';$round=Join-Path $session 'evidence\perf\ronda-a';$elevated=Join-Path $session 'salida-elevada'
 $null=New-Item -ItemType Directory $round,$elevated
 $started=(Get-CimInstance Win32_Process -Filter "ProcessId=$PID" -Property CreationDate).CreationDate.ToUniversalTime().ToString('o')
 [IO.File]::WriteAllText((Join-Path $elevated 'controlador.json'),(@{pid=$PID;started_utc=$started;elevated=$true;ps_major=5}|ConvertTo-Json -Compress))
 $env:COMPUTERNAME='PC-DE-PRUEBA';$env:VANTARE_SIN_GRAFICOS=$null
 $handle=Start-TandaSampler (Join-Path $session 'evidence') $round @{id='ronda-a'}
 Require ([IO.File]::Exists((Join-Path $round 'sampler-pedido.json')) -and -not $handle.closed) 'Start-TandaSampler no dejo el pedido'
 Require ($null -eq (Read-TandaSamplerReady $handle) -and -not (Test-TandaSamplerFinished $handle)) 'Un sampler sin publicar se dio por listo o terminado'
 $null=New-Item -ItemType Directory $handle.out -Force
 Require (Test-Throws {Get-TandaSamplerExitCode $handle} 'SAMPLER_FAILED*') 'Get-TandaSamplerExitCode no fallo sin resultado'
 $null=New-Item -ItemType Directory (Join-Path $handle.out 'muestreo') -Force
 [IO.File]::WriteAllText((Join-Path $handle.out 'muestreo\CAPTURA-LISTA.json'),'{"ready":true}')
 Require ((Read-TandaSamplerReady $handle)['ready'] -eq $true) 'CAPTURA-LISTA.json valido no se leyo'
 [IO.File]::WriteAllText((Join-Path $handle.out 'sampler-result.json'),'{"code":0,"finished":true}')
 Close-TandaSampler $handle 5
 Require $handle.closed 'Close-TandaSampler no cerro con code 0'
 $handle2=@{id='ronda-b';round=$round;out=(Join-Path $elevated 'ronda-b');closed=$false}
 $null=New-Item -ItemType Directory $handle2.out
 [IO.File]::WriteAllText((Join-Path $handle2.out 'sampler-result.json'),'{"code":3}')
 Require (Test-Throws {Close-TandaSampler $handle2 5} 'SAMPLER_FAILED*') 'Close-TandaSampler acepto un code distinto de 0'
 Copy-TandaSamplerOutput $handle
 Require ([IO.File]::Exists((Join-Path $round 'sampler-result.json'))) 'Copy-TandaSamplerOutput no copio la salida'

 # ===== Archivo de la evidencia (tar real) y su copia por scp =====
 $session2=Join-Path $work 'tanda2';$evidence=Join-Path $session2 'evidence';$null=New-Item -ItemType Directory $evidence,(Join-Path $session2 'diagnostico')
 [IO.File]::WriteAllText((Join-Path $evidence 'dato.txt'),'x')
 $archive=New-TandaEvidenceArchive $evidence
 Require ($archive -and [IO.File]::Exists($archive) -and [IO.File]::Exists((Join-Path $session2 'diagnostico\evidence-tar.json'))) 'New-TandaEvidenceArchive no creo el archivo y su marcador'
 Set-Fake
 Require ((Invoke-TandaScp @("100.83.142.118:C:/VantareQA/x/privado/evidence.tar",(Join-Path $work 'copia.tar')) 30) -eq 0) 'La copia de evidence.tar por scp fallo'


 # ===== Analisis estatico: ninguna $script:X se lee sin asignacion a nivel de script (o Set-Variable) en los scripts de produccion =====
 # Es la misma clase de fallo del aborto: bajo StrictMode leer una variable de script nunca asignada es un error. Se leen todos los scripts
 # de produccion (no PROBAR_*) como un solo conjunto, porque se cargan unos desde otros.
 $assigned=@{};$reads=@{}
 foreach($file in Get-ChildItem -LiteralPath $PSScriptRoot -Filter '*.ps1'|Where-Object {$_.Name -notlike 'PROBAR_*'}){
  $tokens=$null;$parseErrors=$null
  $ast=[Management.Automation.Language.Parser]::ParseFile($file.FullName,[ref]$tokens,[ref]$parseErrors)
  foreach($setVariable in [regex]::Matches([IO.File]::ReadAllText($file.FullName),'(?i)Set-Variable[^\r\n]*?-Name\s+[''"]?(\w+)')){$assigned[$setVariable.Groups[1].Value]=$true}
  foreach($v in $ast.FindAll({param($n) $n -is [Management.Automation.Language.VariableExpressionAst] -and $n.VariablePath.IsScript},$true)){
   $name=$v.VariablePath.UserPath.Substring(7)
   $inFunction=$false;$p=$v.Parent
   while($null -ne $p){if($p -is [Management.Automation.Language.FunctionDefinitionAst]){$inFunction=$true;break};$p=$p.Parent}
   $parent=$v.Parent
   $isAssign=($parent -is [Management.Automation.Language.AssignmentStatementAst] -and [object]::ReferenceEquals($parent.Left,$v)) -or
    ($parent -is [Management.Automation.Language.ConvertExpressionAst] -and $parent.Parent -is [Management.Automation.Language.AssignmentStatementAst] -and [object]::ReferenceEquals($parent.Parent.Left,$parent))
   if($isAssign -and -not $inFunction){$assigned[$name]=$true}
   elseif(-not $isAssign){if(-not $reads.ContainsKey($name)){$reads[$name]=@()};$reads[$name]+="$($file.Name):$($v.Extent.StartLineNumber)"}
  }
 }
 $uninitialised=@($reads.Keys|Where-Object {-not $assigned.ContainsKey($_)}|Sort-Object|ForEach-Object {"`$script:$_ ($($reads[$_][0]))"})
 Require ($uninitialised.Count -eq 0) "Variables de script leidas sin inicializar a nivel de script (fallan bajo StrictMode): $($uninitialised -join ', ')"
 "PASS: [$($PSVersionTable.PSVersion)] bajo StrictMode Latest: Invoke-TandaScp (0, codigo, plazo 124), Invoke-TandaSsh (salida, fallo, CONTROLADOR_ERROR, plazo), limpieza remota, aborto.json (con y sin PC), sampler (pedido, lecturas, cierre) y archivo de evidencia con scp/ssh falsos; y ninguna variable de script leida sin inicializar en los scripts de produccion"
}finally{
 $env:PATH=$oldPath;$env:COMPUTERNAME=$oldComputer
 foreach($n in $fakeNames){Remove-Item "Env:$n" -ErrorAction SilentlyContinue}
 Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
}
