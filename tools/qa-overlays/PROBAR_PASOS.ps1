#requires -Version 7
# Pasos remotos con rastro (ISA-2365): el aborto de la cita del 2-dic («SSH falló: tiempo agotado», 300 s) no decia QUE llamada remota se quedo
# colgada. Aqui, con scp/ssh FALSOS que se cuelgan en una llamada concreta y bajo Set-StrictMode -Version Latest: el plazo vencido nombra el paso,
# el log tiene «PASO <nombre> <utc>» y «PASO_FIN <nombre> <utc> <ms> <estado>», aborto.json lleva el ultimo paso y la lista, y la sonda del aborto
# (codigo que corre en el PC, probado con Windows PowerShell 5.1 real) no falla cuando la tarea no existe. Sin PC.
$ErrorActionPreference='Stop'
. "$PSScriptRoot/TANDA.ps1" -SoloFunciones
Set-StrictMode -Version Latest
function Require([bool]$Condition,[string]$Message){if(-not $Condition){throw "FALLO: $Message"}}
function Test-Throws([scriptblock]$Block,[string]$Pattern){try{& $Block;return $false}catch{return $_.Exception.Message -like $Pattern}}
$work=Join-Path ([IO.Path]::GetTempPath()) ('pasos-'+[guid]::NewGuid().ToString('N'));$null=New-Item -ItemType Directory $work
$oldPath=$env:PATH
$fakeNames='FAKE_EXIT','FAKE_OUT','FAKE_ERR','FAKE_HANG_AT','FAKE_COUNT','FAKE_STDIN'
try{
 # ===== 1. La sonda del aborto, en Windows PowerShell 5.1 real, con la tarea inexistente =====
 $temp=Join-Path $work 'tanda';$null=New-Item -ItemType Directory (Join-Path $temp 'kit\sub'),(Join-Path $temp 'privado')
 foreach($f in 'kit\a.txt','kit\sub\b.txt','kit\sub\c.txt'){[IO.File]::WriteAllText((Join-Path $temp $f),'x')}
 $task='Vantare-tanda-20261202T000000Z';$remote='C:/VantareQA/tanda-20261202T000000Z'
 $probe=New-TandaAbortProbeCode $task $remote
 Require ($probe -match [regex]::Escape($task)) 'La sonda no lleva el nombre de la tarea'
 $probe=$probe.Replace('C:/VantareQA/tanda-20261202T000000Z',$temp.Replace('\','/')).Replace('C:\VantareQA\tanda-20261202T000000Z',$temp)
 $probeFile=Join-Path $work 'sonda.ps1';[IO.File]::WriteAllText($probeFile,$probe)
 $out=& (Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe') -NoProfile -NonInteractive -ExecutionPolicy Bypass -File $probeFile 2>&1
 $json=($out|ForEach-Object {[string]$_}) -join "`n"
 $info=$json|ConvertFrom-Json -AsHashtable
 Require ($info.task_info.existe -eq $false -and $info.task_info.motivo) "La sonda no dijo que la tarea no existe: $json"
 Require (-not $info.Contains('task_info_error')) "La sonda fallo con una tarea inexistente (task_info_error: $($info['task_info_error']))"
 Require (@($info.remote_entries|Sort-Object) -join ',' -ceq 'kit,privado') "remote_entries no son los nombres de las carpetas: $json"
 Require ($json -notmatch 'PSPath|PSDrive|PSChildName') 'remote_entries arrastra propiedades de PowerShell (aborto.json de 2,7 MB)'
 Require ($info.kit_items -eq 3 + 1) "kit_items no cuenta los elementos del kit: $($info.kit_items)"
 Require ($json.Length -lt 2000) "La sonda devuelve demasiado texto ($($json.Length))"

 # ===== 2. scp/ssh falsos que se cuelgan en la llamada N (contador global) =====
 $bin=Join-Path $work 'bin';$null=New-Item -ItemType Directory $bin
 $common=@'
if exist "%FAKE_COUNT%" (set /p N=<"%FAKE_COUNT%") else set N=0
set /a N+=1
>"%FAKE_COUNT%" echo %N%
if "%N%"=="%FAKE_HANG_AT%" ping -n 40 127.0.0.1 >nul
if not defined FAKE_EXIT set FAKE_EXIT=0
if defined FAKE_ERR >&2 echo %FAKE_ERR%
if defined FAKE_OUT echo %FAKE_OUT%
exit /b %FAKE_EXIT%
'@ -replace "`r?`n","`r`n"
 [IO.File]::WriteAllText((Join-Path $bin 'scp.cmd'),"@echo off`r`n$common`r`n")
 [IO.File]::WriteAllText((Join-Path $bin 'ssh.cmd'),"@echo off`r`nfindstr `"^`" > `"%FAKE_STDIN%`"`r`n$common`r`n")
 $env:PATH="$bin;$oldPath"
 foreach($n in $fakeNames){Remove-Item "Env:$n" -ErrorAction SilentlyContinue}
 $env:FAKE_COUNT=Join-Path $work 'count.txt';$env:FAKE_STDIN=Join-Path $work 'stdin.txt';$env:FAKE_HANG_AT='3'
 $script:TandaPasoLog=Join-Path $work 'pasos.log';$script:TandaPasos.Clear();$script:TandaUltimoPaso=$null
 $null=Invoke-TandaSsh $Pc 'x' 30 'preflight'
 Require ((Invoke-TandaScp @('a','b') 30 'copia_kit') -eq 0) 'El scp falso no devolvio 0'
 $clock=[Diagnostics.Stopwatch]::StartNew()
 $message='';try{$null=Invoke-TandaSsh $Pc 'y' 2 'sellado_kit'}catch{$message=$_.Exception.Message}
 Require ($message -like "SSH falló*'sellado_kit'*2 s*tiempo agotado") "El plazo vencido no nombra el paso: [$message]"
 Require ($clock.Elapsed.TotalSeconds -lt 30) 'El plazo por paso no se respeto'
 $last=Get-TandaPasoResumen
 Require ($last.nombre -ceq 'sellado_kit' -and $last.estado -ceq 'timeout' -and $last.fin_utc -and $last.ms -ge 1900) "Resumen del ultimo paso incorrecto: $($last|ConvertTo-Json -Compress)"

 # ===== 3. aborto.json: ultimo paso y lista, y la sonda (cuarta llamada, ya sin colgarse) =====
 $env:FAKE_OUT='{"task_info":{"existe":false,"motivo":"la tarea no existe"},"remote_entries":["kit"],"kit_items":1051}'
 $destination=Join-Path $work 'aborto'
 Write-TandaServerAbort ([Management.Automation.ErrorRecord]::new([Exception]::new($message),'x',[Management.Automation.ErrorCategory]::NotSpecified,$null)) $destination $remote $task
 $abort=Get-Content -LiteralPath (Join-Path $destination 'aborto.json') -Raw|ConvertFrom-Json -AsHashtable
 Require ($abort.ultimo_paso.nombre -ceq 'sellado_kit' -and $abort.ultimo_paso.estado -ceq 'timeout') "aborto.json no dice donde se paro: $($abort.ultimo_paso|ConvertTo-Json -Compress)"
 Require ($abort.error -match "sellado_kit") 'aborto.json no nombra el paso en el error'
 $lines=@($abort.pasos)
 Require ($lines -match '^PASO preflight \d{4}-\d\d-\d\dT' -and $lines -match '^PASO_FIN preflight \S+ \d+ ok$') 'Falta PASO/PASO_FIN de preflight en aborto.json'
 Require ($lines -match '^PASO copia_kit ' -and $lines -match '^PASO_FIN copia_kit \S+ \d+ ok$') 'Falta PASO/PASO_FIN de copia_kit'
 Require ($lines -match '^PASO sellado_kit ' -and $lines -match '^PASO_FIN sellado_kit \S+ \d+ timeout$') 'Falta el PASO colgado (sellado_kit) con su timeout'
 Require (-not ($lines -match 'aborto_sonda')) 'La sonda del aborto aparece en la lista (el ultimo paso debe ser el que se colgo)'
 Require ($abort.kit_items -eq 1051 -and $abort.task_info.existe -eq $false) 'aborto.json no recogio la sonda'
 $fileLines=@(Get-Content -LiteralPath $script:TandaPasoLog)
 Require ($fileLines.Count -ge 8 -and ($fileLines -match '^PASO_FIN sellado_kit ')) "El log de pasos del servidor no tiene los pasos ($($fileLines.Count) lineas)"
 Require (($fileLines -join "`n") -match '(?m)^PASO aborto_sonda .*\n^PASO_FIN aborto_sonda .*\n^PASO barrido_aborto .*\n^PASO_FIN barrido_aborto ') 'La sonda y el barrido del aborto no quedaron anotados en el log como sus propios pasos'
 Require ($abort.ContainsKey('huerfanos')) 'aborto.json no lleva la lista de huerfanos'

 # ===== 4. Nombres de paso: solo los que fija el script =====
 foreach($bad in @('Mal Nombre','a;b','','x','../x','paso-con-guion','AAAAA',('a'*60))){
  Require (Test-Throws {Start-TandaPaso $bad} 'PASO: nombre fuera de contrato') "Se acepto el nombre de paso '$bad'"
 }

 # ===== 5. Ninguna llamada remota de la cita sin paso ni plazo explicitos =====
 $tokens=$null;$errors=$null
 $ast=[Management.Automation.Language.Parser]::ParseFile((Join-Path $PSScriptRoot 'TANDA.ps1'),[ref]$tokens,[ref]$errors)
 $bare=@()
 foreach($call in $ast.FindAll({param($n) $n -is [Management.Automation.Language.CommandAst] -and $n.GetCommandName() -in 'Invoke-TandaSsh','Invoke-TandaScp'},$true)){
  $positional=@($call.CommandElements|Select-Object -Skip 1|Where-Object {$_ -isnot [Management.Automation.Language.CommandParameterAst]}).Count
  $needed=if($call.GetCommandName() -ceq 'Invoke-TandaSsh'){4}else{3}
  if($positional -lt $needed){$bare+="línea $($call.Extent.StartLineNumber)"}
 }
 Require ($bare.Count -eq 0) "Llamadas remotas sin paso y plazo explicitos: $($bare -join ', ')"

 "PASS: [$($PSVersionTable.PSVersion)] la sonda del aborto (5.1 real) no falla con la tarea inexistente y no arrastra propiedades; un ssh falso colgado en 'sellado_kit' aborta nombrando el paso, con PASO/PASO_FIN en el log y ultimo_paso en aborto.json; nombres de paso cerrados; ninguna llamada remota sin paso y plazo"
}finally{
 $env:PATH=$oldPath
 foreach($n in $fakeNames){Remove-Item "Env:$n" -ErrorAction SilentlyContinue}
 Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
}
