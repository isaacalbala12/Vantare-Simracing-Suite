#requires -Version 7
# Cargador remoto con plazo propio y barrido de huerfanos (ISA-2365). El 2-dic un powershell.exe de vantare-qa quedo 2,5 h bloqueado en ReadLine esperando una carga
# por stdin que no llego entera (el servidor mato ssh, pero el proceso remoto siguio vivo), y un controlador sin EOF siguio vivo y elevado hasta su plazo.
#  1. el cargador (el arranque -EncodedCommand que lee stdin hasta #FIN-CARGA) tiene PLAZO PROPIO: sin la marca sale con 98 y lo dice; con la carga entera ejecuta SIN
#     necesitar el EOF de stdin; EOF antes de la marca = 97.
#  2. el barrido de huerfanos (codigo que corre en el PC, probado con Windows PowerShell 5.1 real) termina SOLO procesos registrados por una tanda anterior, con el mismo
#     PID y la misma hora de creacion y el mismo SID; un proceso sin registro, un PID reutilizado (otra hora de creacion), otro SID y la tanda actual NO se tocan.
#  3. el registro lo escribe cada proceso elevado propio (hora de creacion REAL) y solo con tanda valida.
# Sin PC. Los procesos de prueba son pings que acaban solos (la guarda prohibe terminar procesos aqui).
$ErrorActionPreference='Stop'
. "$PSScriptRoot/TANDA.ps1" -SoloFunciones
Set-StrictMode -Version Latest
function Require([bool]$Condition,[string]$Message){if(-not $Condition){throw "FALLO: $Message"}}
function Test-Throws([scriptblock]$Block,[string]$Pattern){try{& $Block;return $false}catch{return $_.Exception.Message -like $Pattern}}
$ps51=Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe'
$work=Join-Path ([IO.Path]::GetTempPath()) ('huerfanos-'+[guid]::NewGuid().ToString('N'));$null=New-Item -ItemType Directory $work
$pings=@()
function Start-Pinger([int]$Count=25){
 $info=[Diagnostics.ProcessStartInfo]::new((Join-Path $env:SystemRoot 'System32\PING.EXE'),"-n $Count 127.0.0.1")
 $info.UseShellExecute=$false;$info.CreateNoWindow=$true;$info.RedirectStandardOutput=$true
 $p=[Diagnostics.Process]::Start($info)
 $null=$p.StandardOutput.ReadToEndAsync()
 $script:pings+=$p
 $p
}
function Start-Loader([string]$Command){
 $info=[Diagnostics.ProcessStartInfo]::new((Join-Path $env:SystemRoot 'System32\cmd.exe'),'/d /c '+$Command)
 $info.UseShellExecute=$false;$info.CreateNoWindow=$true
 $info.RedirectStandardInput=$true;$info.RedirectStandardOutput=$true;$info.RedirectStandardError=$true
 $p=[Diagnostics.Process]::Start($info)
 @{process=$p;stdout=$p.StandardOutput.ReadToEndAsync();stderr=$p.StandardError.ReadToEndAsync()}
}
try{
 # ===== 1. El cargador remoto =====
 Require (Test-Throws {$null=New-TandaElevatedCommand ('a'*64) 1} 'QA_CONTROLADOR: plazo de carga fuera de contrato') 'El cargador acepto un plazo fuera de contrato'
 # 1a. Sin la marca y con stdin ABIERTO: sale por su plazo (98) y lo dice; antes quedaba bloqueado para siempre.
 $text="Write-Output 'x'`n#FIN-CARGA`n"
 $loader=Start-Loader (New-TandaElevatedCommand (Get-TandaPayloadSha256 $text) 6)
 $loader.process.StandardInput.Write("Write-Output 'x'`n");$loader.process.StandardInput.Flush()
 $clock=[Diagnostics.Stopwatch]::StartNew()
 $exited=$loader.process.WaitForExit(40000)
 if(-not $exited){$loader.process.StandardInput.Close();$null=$loader.process.WaitForExit(20000)}
 Require ($exited -and $loader.process.ExitCode -eq 98) "El cargador no salio con 98 por su plazo (salio=$exited, codigo=$(if($loader.process.HasExited){$loader.process.ExitCode}))"
 Require ($loader.stdout.GetAwaiter().GetResult() -match 'CONTROLADOR_ERROR carga no recibida a tiempo \(6 s\)') 'El cargador no dijo por que salio'
 Require ($clock.Elapsed.TotalSeconds -ge 5 -and $clock.Elapsed.TotalSeconds -lt 35) "El cargador no respeto su plazo de 6 s ($([math]::Round($clock.Elapsed.TotalSeconds,1)) s)"
 # 1b. Carga entera llegando a trozos con stdin ABIERTO: se ejecuta sin necesitar el EOF.
 $text="[Console]::Out.WriteLine('OK-CARGA')`n#FIN-CARGA`n"
 $loader=Start-Loader (New-TandaElevatedCommand (Get-TandaPayloadSha256 $text) 30)
 $loader.process.StandardInput.Write($text.Substring(0,10));$loader.process.StandardInput.Flush()
 Start-Sleep -Seconds 2
 $loader.process.StandardInput.Write($text.Substring(10));$loader.process.StandardInput.Flush()
 $exited=$loader.process.WaitForExit(40000)
 if(-not $exited){$loader.process.StandardInput.Close();$null=$loader.process.WaitForExit(20000)}
 Require ($exited -and $loader.process.ExitCode -eq 0 -and $loader.stdout.GetAwaiter().GetResult() -match 'OK-CARGA') 'La carga entera a trozos no se ejecuto con stdin abierto'
 # 1c. EOF antes de la marca = carga truncada (97), sin ejecutar nada.
 $text="[Console]::Out.WriteLine('NO-DEBE-EJECUTARSE')`n#FIN-CARGA`n"
 $loader=Start-Loader (New-TandaElevatedCommand (Get-TandaPayloadSha256 $text) 30)
 $loader.process.StandardInput.Write($text.Substring(0,20));$loader.process.StandardInput.Close()
 Require ($loader.process.WaitForExit(40000) -and $loader.process.ExitCode -eq 97 -and $loader.stdout.GetAwaiter().GetResult() -notmatch 'NO-DEBE') 'Una carga truncada por EOF no salio con 97 sin ejecutar'

 # ===== 2. El barrido de huerfanos (Windows PowerShell 5.1 real) =====
 $base=Join-Path $work 'VantareQA'
 $current='tanda-20261202T150000Z';$older='tanda-20261201T100000Z'
 foreach($t in $current,$older){$null=New-Item -ItemType Directory (Join-Path $base "$t\privado\procesos") -Force}
 $mySid=[Security.Principal.WindowsIdentity]::GetCurrent().User.Value
 function Register($Process,[string]$Tanda,[string]$Sid=$mySid,[double]$ShiftSeconds=0){
  $entry=[ordered]@{pid=$Process.Id;started_utc=$Process.StartTime.ToUniversalTime().AddSeconds($ShiftSeconds).ToString('o');sid=$Sid;tanda=$Tanda;kind='ssh'}
  $file=Join-Path $base "$Tanda\privado\procesos\$($Process.Id).json"
  [IO.File]::WriteAllText($file,(ConvertTo-Json -Compress -InputObject $entry));$file
 }
 $registered=Start-Pinger;$unregistered=Start-Pinger;$reused=Start-Pinger;$otherSid=Start-Pinger;$inCurrent=Start-Pinger
 $gone=Start-Pinger 1;$null=$gone.WaitForExit(15000)
 Start-Sleep -Milliseconds 300
 $fRegistered=Register $registered $older
 $fReused=Register $reused $older -ShiftSeconds -3600          # mismo PID, otra hora de creacion: PID reutilizado
 $fOtherSid=Register $otherSid $older 'S-1-5-21-1111111111-2222222222-3333333333-1001'
 $fCurrent=Register $inCurrent $current
 $fGone=Register $gone $older -ShiftSeconds 0
 [IO.File]::WriteAllText((Join-Path $base "$older\privado\procesos\9999.json"),'{"pid":9999,"started_utc":"mal","sid":"x","tanda":"otra","kind":"ssh"}')   # fuera de contrato
 $code=(New-TandaOrphanSweepCode $current).Replace("'C:\VantareQA'","'$base'")
 Require ($code.Contains($base)) 'El codigo del barrido no usa la raiz de prueba'
 $sweepFile=Join-Path $work 'barrido.ps1';[IO.File]::WriteAllText($sweepFile,$code)
 $json=(& $ps51 -NoProfile -NonInteractive -ExecutionPolicy Bypass -File $sweepFile 2>&1|ForEach-Object {[string]$_}) -join "`n"
 $rows=@($json|ConvertFrom-Json -AsHashtable)
 function Get-Row([string]$File){@($rows|Where-Object {$_['archivo'] -ceq (Split-Path $File -Leaf) -and $_['tanda'] -ceq $older})|Select-Object -First 1}
 Require ((Get-Row $fRegistered)['accion'] -ceq 'terminado' -and $registered.WaitForExit(15000) -and -not (Test-Path -LiteralPath $fRegistered)) "El huerfano registrado no se termino y se retiro de la lista: $json"
 Require ((Get-Row $fReused)['accion'] -ceq 'otro-proceso' -and -not $reused.HasExited -and -not (Test-Path -LiteralPath $fReused)) "Un PID reutilizado (otra hora de creacion) se toco o no se anoto: $json"
 Require ((Get-Row $fOtherSid)['accion'] -ceq 'sid-distinto' -and -not $otherSid.HasExited -and (Test-Path -LiteralPath $fOtherSid)) "Un registro de otro SID se toco: $json"
 Require ((Get-Row $fGone)['accion'] -ceq 'sin-proceso' -and -not (Test-Path -LiteralPath $fGone)) "Un registro sin proceso no se retiro: $json"
 Require (-not $unregistered.HasExited) 'Un proceso SIN registro fue terminado'
 Require (-not $inCurrent.HasExited -and (Test-Path -LiteralPath $fCurrent) -and -not @($rows|Where-Object {$_['tanda'] -ceq $current}).Count) 'El barrido toco la tanda actual'
 $bad=@($rows|Where-Object {$_['archivo'] -ceq '9999.json'})|Select-Object -First 1
 Require ($bad -and $bad['accion'] -ceq 'error') "Un registro fuera de contrato no se rechazo: $json"
 Require (@($rows|Where-Object {$_['accion'] -ceq 'terminado'}).Count -eq 1) 'El barrido termino mas de un proceso'
 Require (Test-Throws {$null=New-TandaOrphanSweepCode 'tanda-mala'} 'QA_BARRIDO: tanda actual no autorizada') 'El barrido acepto una tanda actual no autorizada'

 # ===== 3. El registro lo escribe cada proceso elevado (hora de creacion REAL) =====
 $regBase=Join-Path $work 'Registro';$tandaReg='tanda-20261203T090000Z'
 $null=New-Item -ItemType Directory (Join-Path $regBase "$tandaReg\privado") -Force
 $child=Join-Path $work 'registrar.ps1'
 [IO.File]::WriteAllText($child,@"
`$ErrorActionPreference='Stop'
. '$PSScriptRoot\ENTORNO_ELEVADO.ps1'
Register-ElevatedProcess '$tandaReg' 'ssh' '$regBase'
Register-ElevatedProcess 'tanda-mala' 'ssh' '$regBase'
Register-ElevatedProcess 'tanda-20261203T090001Z' 'ssh' '$regBase'
[Diagnostics.Process]::GetCurrentProcess().Id.ToString()+'|'+[Diagnostics.Process]::GetCurrentProcess().StartTime.ToUniversalTime().ToString('o')
"@)
 $line=(& $ps51 -NoProfile -NonInteractive -ExecutionPolicy Bypass -File $child 2>&1|ForEach-Object {[string]$_}|Select-Object -Last 1)
 $childPid,$childStart=$line -split '\|'
 $entryFile=Join-Path $regBase "$tandaReg\privado\procesos\$childPid.json"
 Require (Test-Path -LiteralPath $entryFile) "El proceso no se registro ($line)"
 $entry=Get-Content -LiteralPath $entryFile -Raw|ConvertFrom-Json -AsHashtable
 Require ($entry.pid -eq [int]$childPid -and $entry.tanda -ceq $tandaReg -and $entry.sid -ceq $mySid -and $entry.kind -ceq 'ssh' -and ([DateTime]::Parse($entry.started_utc).ToUniversalTime()-[DateTime]::Parse($childStart).ToUniversalTime()).TotalSeconds -lt 1) "El registro no tiene PID, hora de creacion, SID y tanda reales: $($entry|ConvertTo-Json -Compress)"
 Require (@(Get-ChildItem -LiteralPath $regBase -Recurse -File).Count -eq 1) 'Se registro con una tanda no valida o sin carpeta privado'
 # El codigo que viaja por SSH solo registra con una tanda actual valida.
 $script:TandaActual=$null
 Require ((New-TandaSshPayload '$x=1') -notmatch "(?m)^Register-ElevatedProcess '") 'El payload registra sin tanda actual'
 $script:TandaActual='tanda-20261202T150000Z'
 Require ((New-TandaSshPayload '$x=1') -match "(?m)^Register-ElevatedProcess 'tanda-20261202T150000Z' 'ssh'") 'El payload no registra con la tanda actual'
 $script:TandaActual="tanda-x'; calc"
 Require ((New-TandaSshPayload '$x=1') -notmatch "(?m)^Register-ElevatedProcess '") 'El payload interpolo una tanda no valida'
 $script:TandaActual=$null

 "PASS: [$($PSVersionTable.PSVersion)] el cargador remoto sale por su plazo (98) sin la marca, ejecuta con stdin abierto y rechaza EOF antes de la marca (97); el barrido termina solo el proceso REGISTRADO de una tanda anterior (mismo PID, hora de creacion y SID) y no toca sin registro, PID reutilizado, otro SID ni la tanda actual; el registro lleva la hora de creacion real"
}finally{
 foreach($p in $pings){try{$null=$p.WaitForExit(40000)}catch{}}
 Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
}
