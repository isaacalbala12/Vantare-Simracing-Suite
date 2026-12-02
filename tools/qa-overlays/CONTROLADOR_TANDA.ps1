# Lado servidor del controlador elevado del sampler (ISA-2365). Sin tarea Highest: el servidor lanza por SSH, con la
# cuenta administradora dedicada (vantare-qa), UN controlador por tanda (SAMPLER_CONTROL.ps1) cuyo código viaja por STDIN
# y se verifica por su SHA-256 antes de ejecutarse. Vive lo que dura esa sesión SSH: si el servidor cierra stdin, cae SSH
# o llega el plazo, el controlador sale y su Job cierra todo lo que lanzó.
$script:TandaElevatedPowerShell='C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe'
# Lo único que ejecuta el controlador elevado, copiado del kit sellado y con el hash que fija el manifiesto.
$script:TandaElevatedFiles='vantare-v2/native/pruebas-rune/muestreador/MUESTREAR.ps1','vantare-v2/native/pruebas-rune/muestreador/FAMILIA.ps1',
 'vantare-v2/native/pruebas-rune/muestreador/Captura.cs','vantare-v2/native/pruebas-rune/muestreador/Contadores.cs',
 'vantare-v2/native/pruebas-rune/muestreador/Temperatura.cs','bin/PresentMon-2.6.0-x64.exe'
# Variables del CLR que cargarían código antes de la primera línea: se vacían una a una, sin `for /f` (que lanza otro cmd
# y reabriría AutoRun). El controlador comprueba además que no quede ninguna con prefijo de riesgo.
$script:TandaClearedVariables='COR_ENABLE_PROFILING','COR_PROFILER','COR_PROFILER_PATH','COR_PROFILER_PATH_32','COR_PROFILER_PATH_64',
 'CORECLR_ENABLE_PROFILING','CORECLR_PROFILER','CORECLR_PROFILER_PATH','CORECLR_PROFILER_PATH_32','CORECLR_PROFILER_PATH_64',
 'COMPLUS_ENABLE_PROFILING','COMPLUS_PROFAPI_PROFILERCOMPATIBILITYSETTING','COMPLUS_ETWENABLED','COMPLUS_VERSION','COMPLUS_INSTALLROOT',
 'APPDOMAIN_MANAGER_ASM','APPDOMAIN_MANAGER_TYPE','DOTNET_STARTUP_HOOKS','DOTNET_ADDITIONAL_DEPS','DOTNET_SHARED_STORE'
function Get-TandaControllerRounds($Manifest){
 # Segundos del manifiesto, nunca del pedido: 65 en replay (incluye la espera de Live) y 60 en Waiting.
 foreach($case in @($Manifest.measurements)){@{id=[string]$case.id;seconds=$(if($case.state -ceq 'replay'){65}else{60})}}
}
# Carga útil completa (ASCII, LF, termina en #FIN-CARGA): parámetros + funciones de comprobación + controlador.
function New-TandaControllerPayload {
 param([Parameter(Mandatory)][string]$Root,[Parameter(Mandatory)]$Manifest,[Parameter(Mandatory)][string]$Tanda,
  [Parameter(Mandatory)][string]$LimiteUtc,[ValidateSet('real','prueba')][string]$Modo='real',[string]$Base='C:/VantareQA',[int]$GraceSeconds=40,[int[]]$RoundSeconds=@())
 if($Tanda -cnotmatch '\Atanda-\d{8}T\d{6}Z\z'){throw 'QA_CONTROLADOR: tanda no autorizada'}
 $rows=@{};foreach($row in @($Manifest.files)){$rows[[string]$row.path]=[string]$row.sha256}
 $files=foreach($relative in $script:TandaElevatedFiles){
  if(-not $rows.ContainsKey($relative) -or $rows[$relative] -cnotmatch '\A[0-9a-fA-F]{64}\z'){throw "QA_CONTROLADOR: $relative no está en el manifiesto"}
  if((Get-FileHash -LiteralPath (Resolve-TandaPath $Root $relative) -Algorithm SHA256).Hash -ine $rows[$relative]){throw "QA_CONTROLADOR: hash distinto en $relative"}
  @{path=$relative;sha256=$rows[$relative].ToLowerInvariant()}
 }
 $rounds=@(Get-TandaControllerRounds $Manifest)
 # Solo la prueba del propio controlador acorta las rondas y el margen; el servidor real usa los del manifiesto (60/65 y 40 s).
 if($Modo -ceq 'prueba' -and $RoundSeconds.Count){for($i=0;$i -lt $rounds.Count;$i++){$rounds[$i].seconds=$RoundSeconds[[Math]::Min($i,$RoundSeconds.Count-1)]}}
 $parameters=@{modo=$Modo;base=$Base;tanda=$Tanda;limite_epoch=[DateTimeOffset]::Parse($LimiteUtc).ToUnixTimeSeconds();grace_seconds=$GraceSeconds;rounds=$rounds;files=@($files)}
 $functions=foreach($name in 'Assert-TandaAdminOnlyItem','Assert-TandaProtectedLayout','New-TandaSecureDirectory','Assert-TandaNoReparseChain','Assert-TandaAdminOnlyWritable'){
  "function $name {$((Get-Command $name -CommandType Function).ScriptBlock.ToString())}"
 }
 $body=(Get-Content -LiteralPath (Join-Path $PSScriptRoot 'ENTORNO_ELEVADO.ps1') -Raw)+"`n"+(Get-Content -LiteralPath (Join-Path $PSScriptRoot 'SAMPLER_CONTROL.ps1') -Raw)
 $json=ConvertTo-Json -InputObject $parameters -Compress -Depth 6
 if($json.Contains("'")){throw 'QA_CONTROLADOR: comilla en los parámetros de la carga'}
 $payload="`$P=ConvertFrom-Json @'`n$json`n'@`n$($functions -join "`n")`n$body"
 $payload=$payload.Replace("`r`n","`n").TrimEnd("`n")+"`n#FIN-CARGA`n"
 if($payload -match '[^\x00-\x7F]'){throw 'QA_CONTROLADOR: la carga útil no es ASCII'}
 $payload
}
# Carga util de un comando SSH cualquiera: el mismo preambulo y comprobacion de entorno que el controlador (Windows PowerShell
# 5.1, token de Administradores, variables del CLR fuera) y despues el codigo, todo ASCII y terminado en la marca.
function New-TandaSshPayload([string]$Code){
 $prologue=(Get-Content -LiteralPath (Join-Path $PSScriptRoot 'ENTORNO_ELEVADO.ps1') -Raw).Replace("`r`n","`n").TrimEnd("`n")
 $body=$Code.Replace("`r`n","`n").Trim("`n")
 if(@($body -split "`n"|Where-Object {$_.Trim() -ceq '#FIN-CARGA'}).Count){throw 'QA_SSH: el codigo remoto contiene la marca de fin de carga'}
 # Registro del proceso (tanda actual, si ya hay): el barrido de huerfanos de una tanda posterior solo termina lo registrado.
 $register=if($script:TandaActual -and $script:TandaActual -cmatch '\Atanda-\d{8}T\d{6}Z\z'){"`nRegister-ElevatedProcess '$($script:TandaActual)' 'ssh'"}else{''}
 $payload=$prologue+"`nAssert-ElevatedEnvironment`nInitialize-ElevatedTemp$register`n"+$body+"`n#FIN-CARGA`n"
 if($payload -match '[^\x00-\x7F]'){throw 'QA_SSH: el codigo remoto no es ASCII (viaja por stdin verificado)'}
 $payload
}
function Get-TandaPayloadSha256([string]$Payload){
 [Convert]::ToHexString([Security.Cryptography.SHA256]::HashData([Text.Encoding]::ASCII.GetBytes($Payload))).ToLowerInvariant()
}
# Línea de comandos SSH: entra por cmd.exe (nativo, sin CLR), fija LITERALES y vacía la lista cerrada de variables del CLR
# antes de arrancar Windows PowerShell 5.1 por ruta literal. El arranque -EncodedCommand lee stdin HASTA la marca
# #FIN-CARGA, verifica el SHA-256 fijado por el servidor y solo entonces ejecuta; el resto de stdin queda para el
# controlador (EOF = salir). Truncada o alterada: sale con 97 sin ejecutar nada. Un error del código sale con 1 y su mensaje en TEXTO
# por stderr (con -EncodedCommand, 5.1 los emitiría como CLIXML).
function New-TandaElevatedCommand([string]$PayloadSha256,[int]$LoadSeconds=60){
 if($PayloadSha256 -cnotmatch '\A[0-9a-f]{64}\z'){throw 'QA_CONTROLADOR: hash de carga inválido'}
 if($LoadSeconds -lt 5 -or $LoadSeconds -gt 600){throw 'QA_CONTROLADOR: plazo de carga fuera de contrato'}
 # El arranque NO usa cmdlets ni New-Object: el descubrimiento de comandos puede autocargar un módulo de PSModulePath (5.1 añade
 # Documents del usuario al arrancar) ANTES de verificar el hash. Solo tipos de .NET y operadores.
 # El cargador lee stdin HASTA la marca con PLAZO PROPIO (LoadSeconds): ReadLine bloqueante dejo un powershell.exe huerfano 2,5 h esperando una carga que no llegaba entera
 # (2-dic). Lectura asincrona del flujo crudo (solo tipos): si no llega la marca a tiempo sale con 98 y lo dice; EOF antes de la marca = carga truncada (97).
 $boot='$i=[Console]::OpenStandardInput();$u=[byte[]]::new(8192);$m=[IO.MemoryStream]::new();$w=[Diagnostics.Stopwatch]::StartNew();$k=[string][char]10+''#FIN-CARGA''+[char]10;$s=$null;'+
  'while($null -eq $s){$r=$i.ReadAsync($u,0,$u.Length);$t='+($LoadSeconds*1000)+'-$w.ElapsedMilliseconds;if($t -lt 1 -or -not $r.Wait([int]$t)){[Console]::Out.WriteLine(''CONTROLADOR_ERROR carga no recibida a tiempo (''+'+$LoadSeconds+'+'' s)'');[Environment]::Exit(98)};$n=$r.Result;if($n -le 0){break};$m.Write($u,0,$n);$a=[Text.Encoding]::ASCII.GetString($m.ToArray());$x=$a.IndexOf($k,[StringComparison]::Ordinal);if($x -ge 0){$s=$a.Substring(0,$x+$k.Length)}};'+
  'if($null -eq $s){$s=[Text.Encoding]::ASCII.GetString($m.ToArray())};'+
  '$h=[BitConverter]::ToString([Security.Cryptography.SHA256]::Create().ComputeHash([Text.Encoding]::ASCII.GetBytes($s))).Replace(''-'','''').ToLowerInvariant();'+
  'if($h -cne '''+$PayloadSha256+'''){[Console]::Out.WriteLine(''CONTROLADOR_ERROR carga alterada o truncada'');exit 97};try{& ([scriptblock]::Create($s))}catch{[Console]::Error.WriteLine($_.Exception.Message);exit 1}'
 $bootstrap=[Convert]::ToBase64String([Text.Encoding]::Unicode.GetBytes($boot))
 $clear=($script:TandaClearedVariables|ForEach-Object {'set "'+$_+'="'}) -join '& '
 $command='set "SystemRoot=C:\WINDOWS"& set "windir=C:\WINDOWS"& set "ComSpec=C:\WINDOWS\System32\cmd.exe"& '+
  'set "PATH=C:\WINDOWS\System32;C:\WINDOWS;C:\WINDOWS\System32\WindowsPowerShell\v1.0"& set "PATHEXT=.COM;.EXE;.BAT;.CMD"& '+
  'set "PSModulePath=C:\WINDOWS\System32\WindowsPowerShell\v1.0\Modules"& set "TEMP=C:\WINDOWS\Temp"& set "TMP=C:\WINDOWS\Temp"& '+
  $clear+'& C:\WINDOWS\System32\WindowsPowerShell\v1.0\powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -OutputFormat Text -EncodedCommand '+$bootstrap
 if($command.Length -gt 8000){throw 'QA_CONTROLADOR: comando demasiado largo para cmd.exe'}
 $command
}
function Assert-TandaControllerReady([string]$Line){
 if($Line -cnotlike 'CONTROLADOR_LISTO {*'){throw 'QA_CONTROLADOR: respuesta de arranque inesperada'}
 $ready=$Line.Substring('CONTROLADOR_LISTO '.Length)|ConvertFrom-Json -AsHashtable
 $processId=$ready['pid']
 if(-not ($processId -is [int] -or $processId -is [long]) -or $processId -le 0 -or $ready['elevated'] -isnot [bool] -or -not $ready['elevated'] -or
    $ready['ps_major'] -ne 5 -or [string]$ready['exe'] -ine $script:TandaElevatedPowerShell -or $ready['job'] -isnot [bool] -or -not $ready['job']){
  throw 'QA_CONTROLADOR: el controlador no corre elevado con Windows PowerShell 5.1 del sistema y su Job'
 }
 $ready
}
# Lanza el controlador y espera su «listo» (copia verificada del árbol, ETW limpio, Job). Devuelve un asa compatible con Close-TandaOwned.
function Start-TandaController {
 param([Parameter(Mandatory)][string]$Payload,[Parameter(Mandatory)][string]$Log,[int]$ReadySeconds=90,[string]$Ssh='ssh',[string[]]$SshArguments=@(),[string]$RawArguments='',[hashtable]$Environment=@{})
 $info=[Diagnostics.ProcessStartInfo]::new($Ssh)
 $info.UseShellExecute=$false;$info.CreateNoWindow=$true
 $info.RedirectStandardInput=$true;$info.RedirectStandardOutput=$true;$info.RedirectStandardError=$true
 $info.StandardInputEncoding=[Text.UTF8Encoding]::new($false)
 # RawArguments solo lo usa el ensayo del controlador (cmd.exe hace de sshd); ssh entra siempre por ArgumentList.
 if($RawArguments){$info.Arguments=$RawArguments}else{foreach($argument in $SshArguments){$info.ArgumentList.Add($argument)}}
 foreach($key in $Environment.Keys){$info.Environment[$key]=[string]$Environment[$key]}
 $process=[Diagnostics.Process]::new();$process.StartInfo=$info
 if(-not $process.Start()){throw 'QA_CONTROLADOR: no arrancó SSH'}
 $handle=@{process=$process;log=$Log;stdout=$null;stderr=$process.StandardError.ReadToEndAsync();prefix='';ready=$null}
 $lines=''
 try{
  $process.StandardInput.Write($Payload);$process.StandardInput.Flush()
  $deadline=[DateTime]::UtcNow.AddSeconds($ReadySeconds)
  $read=$process.StandardOutput.ReadLineAsync()
  while($true){
   if($read.IsCompleted){
    $line=$read.GetAwaiter().GetResult()
    if($null -eq $line){throw 'QA_CONTROLADOR: SSH cerró antes de que el controlador estuviera listo'}
    $lines+=$line+"`n"
    if($line -clike 'CONTROLADOR_ERROR*'){throw ('QA_CONTROLADOR: '+(Protect-TandaDiagnosticText $line))}
    if($line -clike 'CONTROLADOR_LISTO *'){$handle.ready=Assert-TandaControllerReady $line;break}
    $read=$process.StandardOutput.ReadLineAsync()
    continue
   }
   if([DateTime]::UtcNow -ge $deadline){throw 'QA_CONTROLADOR: el controlador no estuvo listo a tiempo'}
   Start-Sleep -Milliseconds 20
  }
  $handle.prefix=$lines;$handle.stdout=$process.StandardOutput.ReadToEndAsync()
  $handle
 }catch{
  # El error original se conserva; el cierre usa la misma función propia que cualquier proceso lanzado por TANDA.
  $handle.prefix=$lines
  if(-not $handle.stdout){$handle.stdout=[Threading.Tasks.Task]::FromResult('')}
  try{Close-TandaOwned $handle}catch{}
  throw
 }
}
# Argumentos de ssh para el controlador: sin tty, mismas opciones que Invoke-TandaSsh.
function Get-TandaControllerSshArguments([string]$Target,[string]$Command){
 @('-T','-o','BatchMode=yes','-o','ConnectTimeout=15','-o','ServerAliveInterval=10','-o','ServerAliveCountMax=2','-o','StrictHostKeyChecking=yes',$Target,$Command)
}
# Higiene previa: ninguna tarea Vantare* con RunLevel Highest (de tandas antiguas o ajenas). No se borra nada: se aborta.
function New-TandaTaskGuardCode {
@'
$ErrorActionPreference='Stop'
$foreign=@(Get-ScheduledTask|Where-Object {$_.TaskName -like 'Vantare*' -and [string]$_.Principal.RunLevel -eq 'Highest'})
if($foreign.Count){throw ('QA_TASK_FOREIGN: tareas Vantare elevadas (Highest) ajenas a la tanda: '+(($foreign|ForEach-Object {$_.TaskPath+$_.TaskName}) -join ', '))}
'ok'
'@
}
# Tras cerrar el controlador: el árbol elevado y su TEMP ya no existen y no queda ninguna sesión ETW propia.
# Barrido de huerfanos (ISA-2365): termina los procesos REGISTRADOS por tandas ANTERIORES (ver Write-ElevatedProcessRegistration), solo si siguen siendo EL MISMO
# proceso: mismo PID, misma hora de creacion (+-2 s), mismo SID de propietario que la sesion que barre (vantare-qa) y no es el propio. Nunca por nombre ni por
# linea de comandos; un proceso sin registro NO se toca. Devuelve un JSON con lo que encontro y la accion tomada. Unica funcion de este fichero autorizada a terminar
# un proceso (test_native_gate_scope.py). Todas las lineas del codigo remoto van con sangria: la guarda delimita las funciones por su llave de cierre en columna 0.
function New-TandaOrphanSweepCode([string]$Current){
 if($Current -cnotmatch '\Atanda-\d{8}T\d{6}Z\z'){throw 'QA_BARRIDO: tanda actual no autorizada'}
@'
 $ErrorActionPreference='Stop'
 $current='__ACTUAL__'
 $mySid=[Security.Principal.WindowsIdentity]::GetCurrent().User.Value
 $myPid=[Diagnostics.Process]::GetCurrentProcess().Id
 $result=@()
 $root='C:\VantareQA'
 if([IO.Directory]::Exists($root)){
  foreach($dir in [IO.Directory]::GetDirectories($root,'tanda-*')){
   $name=[IO.Path]::GetFileName($dir)
   if($name -cnotmatch '\Atanda-\d{8}T\d{6}Z\z' -or $name -ceq $current){continue}
   $folder=Join-Path $dir 'privado\procesos'
   if(-not [IO.Directory]::Exists($folder)){continue}
   foreach($file in [IO.Directory]::GetFiles($folder,'*.json')){
    $row=[ordered]@{tanda=$name;archivo=[IO.Path]::GetFileName($file);accion='ignorado'}
    try{
     if((New-Object IO.FileInfo $file).Length -gt 4096){throw 'registro demasiado grande'}
     $e=[IO.File]::ReadAllText($file)|ConvertFrom-Json
     $entryPid=[int]$e.pid
     $started=[DateTime]::Parse([string]$e.started_utc,[Globalization.CultureInfo]::InvariantCulture,[Globalization.DateTimeStyles]::RoundtripKind).ToUniversalTime()
     if($entryPid -le 0 -or [string]$e.tanda -cne $name -or [string]$e.sid -cnotmatch '\AS-1-5-[0-9-]+\z' -or [IO.Path]::GetFileName($file) -cne ([string]$entryPid+'.json')){throw 'registro fuera de contrato'}
     $row.pid=$entryPid;$row.kind=[string]$e.kind;$row.started_utc=$started.ToString('o')
     if($entryPid -eq $myPid){$row.accion='propio';$result+=,$row;continue}
     if([string]$e.sid -cne $mySid){$row.accion='sid-distinto';$result+=,$row;continue}
     $p=$null
     try{$p=[Diagnostics.Process]::GetProcessById($entryPid)}catch{}
     if($null -eq $p){$row.accion='sin-proceso';[IO.File]::Delete($file);$result+=,$row;continue}
     $created=$p.StartTime.ToUniversalTime()
     if([Math]::Abs(($created-$started).TotalSeconds) -gt 2){$row.accion='otro-proceso';[IO.File]::Delete($file);$result+=,$row;continue}
     $cim=Get-CimInstance Win32_Process -Filter ('ProcessId='+$entryPid)
     $owner=$null
     if($cim){$owner=[string](Invoke-CimMethod -InputObject $cim -MethodName GetOwnerSid).Sid}
     if($owner -cne $mySid){$row.accion='propietario-distinto';$result+=,$row;continue}
     if([Math]::Abs(($p.StartTime.ToUniversalTime()-$started).TotalSeconds) -gt 2){throw 'el PID cambio de proceso'}
     $p.Kill()
     $null=$p.WaitForExit(10000)
     $row.accion=$(if($p.HasExited){'terminado'}else{'no-termino'})
     if($p.HasExited){[IO.File]::Delete($file)}
    }catch{$row.accion='error';$row.motivo=$_.Exception.Message}
    $result+=,$row
   }
  }
 }
 ConvertTo-Json -Compress -InputObject @($result)
'@.Replace('__ACTUAL__',$Current)
}
# Parada del controlador POR FICHERO (ademas del EOF de stdin, que depende de que sshd lo propague): <tanda>\privado\parar. Solo administradores y SYSTEM
# pueden crearlo (privado es suya); el controlador lo mira en cada vuelta y sale con motivo «parada», borrando su arbol y TEMP.
function New-TandaControllerStopCode([string]$Remote){
 if($Remote -cnotmatch '\AC:/VantareQA/tanda-\d{8}T\d{6}Z\z'){throw 'QA_CONTROLADOR: ruta de tanda no autorizada'}
@"
`$ErrorActionPreference='Stop'
`$file='$($Remote.Replace('/','\'))\privado\parar'
`$stream=[IO.File]::Open(`$file,[IO.FileMode]::OpenOrCreate,[IO.FileAccess]::Write,[IO.FileShare]::ReadWrite)
try{`$bytes=[Text.Encoding]::ASCII.GetBytes('1');`$stream.Write(`$bytes,0,`$bytes.Length)}finally{`$stream.Dispose()}
'ok'
"@
}
# Cierra el controlador: EOF en su stdin y ESPERA a que termine (hasta $Seconds) antes de matar ssh. Matarlo a los 5 s (Close-TandaOwned) cortaba la
# sesion del PC con el controlador a medias y dejaba su arbol elevado sin borrar.
function Close-TandaController($Handle,[int]$Seconds=60){
 if(-not $Handle){return}
 $p=$Handle.process
 try{if(-not $p.HasExited){$p.StandardInput.Close()}}catch{}
 $null=$p.WaitForExit($Seconds*1000)
 # Close-TandaOwned libera el proceso: el codigo de salida se guarda antes en el handle.
 $Handle.exit_code=$(if($p.HasExited){$p.ExitCode}else{$null})
 Close-TandaOwned $Handle
}
# Comprobacion de fin (en el PC, por SSH): ni el arbol elevado ni TEMP, ni sesiones ETW propias. Si algo queda, el mensaje dice QUE queda y las ultimas
# lineas de controlador.log (privado, solo administradores) para saber por que.
function New-TandaControllerEndCheckCode([string]$Remote,[int]$Seconds=90){
 if($Remote -cnotmatch '\AC:/VantareQA/tanda-\d{8}T\d{6}Z\z'){throw 'QA_CONTROLADOR: ruta de tanda no autorizada'}
 if($Seconds -lt 5 -or $Seconds -gt 600){throw 'QA_CONTROLADOR: plazo de la comprobacion fuera de contrato'}
@"
`$ErrorActionPreference='Stop'
`$arbol='$Remote/salida-elevada/arbol';`$temp='$Remote/salida-elevada/temp';`$log='$Remote/privado/controlador.log'
`$deadline=[DateTime]::UtcNow.AddSeconds($Seconds)
while((Test-Path -LiteralPath `$arbol) -or (Test-Path -LiteralPath `$temp)){
 if([DateTime]::UtcNow -ge `$deadline){
  `$left=@(`$arbol,`$temp|Where-Object {Test-Path -LiteralPath `$_}|ForEach-Object {Split-Path `$_ -Leaf})
  `$tail=if(Test-Path -LiteralPath `$log){@(Get-Content -LiteralPath `$log -Tail 4|ForEach-Object {`$_.Substring(0,[Math]::Min(220,`$_.Length))}) -join ' | '}else{'sin controlador.log'}
  throw ('QA_CONTROLADOR: sigue en el PC tras cerrar el controlador: '+(`$left -join ', ')+' (esperado '+$Seconds+' s); controlador.log: '+`$tail)
 }
 Start-Sleep -Milliseconds 250
}
`$sessions=@(& 'C:\Windows\System32\logman.exe' query -ets|Where-Object {(`$_.Trim() -split '\s+')[0] -match '^(vantare141|vantare-sonda)-[0-9a-f]{32}`$'})
if(`$sessions.Count){throw 'QA_CONTROLADOR: quedan sesiones ETW propias tras cerrar el controlador'}
'ok'
"@
}
# Integridad de resultados: lo que produjo el controlador (salida-elevada/<id>/hashes.json, solo administradores) es la
# referencia; el servidor la lee por SSH y la compara con lo que llegó en la evidencia (que pasó por manos del usuario).
function New-TandaElevatedHashesCode([string]$Remote){
 if($Remote -cnotmatch '\AC:/VantareQA/tanda-\d{8}T\d{6}Z\z'){throw 'QA_INTEGRIDAD: ruta de tanda no autorizada'}
@"
`$ErrorActionPreference='Stop'
`$rounds=@()
foreach(`$directory in Get-ChildItem -LiteralPath '$Remote/salida-elevada' -Directory -Force){
 if(`$directory.Name -ceq 'arbol' -or `$directory.Name -ceq 'temp'){continue}
 `$file=Join-Path `$directory.FullName 'hashes.json'
 if(-not (Test-Path -LiteralPath `$file -PathType Leaf)){`$rounds+=,@{id=`$directory.Name;missing=`$true};continue}
 # Windows PowerShell 5.1 no desenrolla el array de ConvertFrom-Json por la tuberia: se asigna antes de envolverlo.
 `$parsed=Get-Content -LiteralPath `$file -Raw|ConvertFrom-Json
 `$rows=@(`$parsed)
 `$rounds+=,@{id=`$directory.Name;missing=`$false;hashes_sha256=(Get-FileHash -LiteralPath `$file -Algorithm SHA256).Hash.ToLowerInvariant();rows=@(foreach(`$row in `$rows){@{path=[string]`$row.path;sha256=[string]`$row.sha256}})}
}
@{rounds=`$rounds}|ConvertTo-Json -Compress -Depth 6
"@
}
# Compara, ronda a ronda, cada fichero que el controlador hasheó con el que llegó en la evidencia. Falla si falta una
# ronda, si un fichero distinto/ausente, si hay ficheros de muestreo que el controlador no produjo o si faltan los
# imprescindibles. root-info.json del controlador (copia validada) se coteja como root-info-controlador.json.
function Assert-TandaElevatedHashes([string]$Destination,$Info,[string[]]$Ids){
 $rounds=@{}
 foreach($round in @($Info['rounds'])){$rounds[[string]$round['id']]=$round}
 foreach($id in $Ids){
  if($id -cnotmatch '\A[a-z0-9][a-z0-9-]+\z'){throw "QA_INTEGRIDAD: id de ronda inválido: $id"}
  if(-not $rounds.ContainsKey($id) -or $rounds[$id]['missing']){throw "QA_INTEGRIDAD: la ronda $id no tiene hashes.json del sampler elevado"}
  $round=$rounds[$id]
  $perf=Join-Path $Destination "perf/$id"
  $listed=@{}
  foreach($row in @($round['rows'])){
   $path=[string]$row['path'];$expected=[string]$row['sha256']
   if($path -cnotmatch '\A[A-Za-z0-9._-]+(/[A-Za-z0-9._-]+)*\z' -or $path.Split('/') -contains '..' -or $expected -cnotmatch '\A[0-9a-f]{64}\z'){throw "QA_INTEGRIDAD: fila de hashes inválida en $id"}
   if($listed.ContainsKey($path)){throw "QA_INTEGRIDAD: fila duplicada en $id"}
   $listed[$path]=$expected
   # La identidad del controlador llega como root-info-controlador.json (root-info.json es la que escribe el trabajador).
   $local=Resolve-TandaPath $perf $(if($path -ceq 'root-info.json'){'root-info-controlador.json'}else{$path})
   if(-not (Test-Path -LiteralPath $local -PathType Leaf)){throw "QA_INTEGRIDAD: falta $id/$path, producido por el sampler elevado"}
   if((Get-FileHash -LiteralPath $local -Algorithm SHA256).Hash -ine $expected){throw "QA_INTEGRIDAD: $id/$path es distinto de lo que produjo el sampler elevado"}
  }
  foreach($required in 'sampler-result.json','muestreo/completo.json','root-info.json'){if(-not $listed.ContainsKey($required)){throw "QA_INTEGRIDAD: $id no tiene $required del sampler elevado"}}
  $own=Join-Path $perf 'muestreo'
  if(Test-Path -LiteralPath $own){
   foreach($file in Get-ChildItem -LiteralPath $own -File -Recurse -Force){
    $relative='muestreo/'+[IO.Path]::GetRelativePath($own,$file.FullName).Replace('\','/')
    if(-not $listed.ContainsKey($relative)){throw "QA_INTEGRIDAD: $id/$relative no lo produjo el sampler elevado"}
   }
  }
  $hashesFile=Join-Path $perf 'hashes.json'
  if(-not (Test-Path -LiteralPath $hashesFile) -or (Get-FileHash -LiteralPath $hashesFile -Algorithm SHA256).Hash -ine [string]$round['hashes_sha256']){throw "QA_INTEGRIDAD: $id/hashes.json no coincide con el del sampler elevado"}
 }
}

# El servidor NO se fía del resultado.json del trabajador: lo recalcula con medidas.py sobre los CSV YA verificados contra el
# hashes.json elevado, usando la identidad del CONTROLADOR (root-info-controlador.json) y no la que escribe el trabajador, y lo
# compara. Cotejos: identidad del trabajador = identidad del controlador; ancla de QPC del replay plausible respecto de
# CAPTURA-LISTA (el trabajador la deriva de la traza de su núcleo: no hay otra fuente, pero no puede salirse de la ventana).
# ConvertFrom-Json (pwsh 7) convierte las fechas en DateTime con formato local: el texto original se lee en crudo.
function Get-TandaJsonText([string]$Path,[string]$Key){
 $m=[regex]::Match((Get-Content -LiteralPath $Path -Raw),'"'+[regex]::Escape($Key)+'"\s*:\s*"([^"]*)"')
 if(-not $m.Success){throw "QA_INTEGRIDAD: falta $Key en $([IO.Path]::GetFileName($Path))"}
 $m.Groups[1].Value
}
# Exes de overlay del KIT por motor, con el SHA-256 que el MANIFIESTO del kit declara (el servidor lo verifico al cargar el kit): contra
# esto se coteja la imagen que el trabajador declaro haber medido; el trabajador no decide cual es la imagen buena.
$script:TandaMotorImages=[ordered]@{gpui='vantare-overlays.exe';rune='vantare-overlays-rune.exe'}
function Get-TandaExpectedImages($Manifest){
 $images=@{}
 foreach($motor in $script:TandaMotorImages.Keys){
  $name=$script:TandaMotorImages[$motor]
  $entry=@(@($Manifest['files'])|Where-Object {$_ -and [string]$_['path'] -ceq "bin/$name"})
  if($entry.Count -eq 1 -and [string]$entry[0]['sha256'] -cmatch '\A[A-Fa-f0-9]{64}\z'){$images[$motor]=@{name=$name;sha256=([string]$entry[0]['sha256']).ToLowerInvariant()}}
 }
 $images
}
# La imagen medida (identidad validada por el controlador) tiene que SER el exe del motor de la ronda en el kit: nombre y SHA-256.
# Ausente, distinta o de otro motor => la ronda es INVALIDA (QA_IMAGEN, fallo cerrado).
function Assert-TandaMeasuredImage([string]$Id,$Case,$Identity,$ExpectedImages){
 $motor=[string]$Case['motor']
 if(-not $ExpectedImages -or -not $ExpectedImages.ContainsKey($motor)){throw "QA_IMAGEN: ${Id}: el manifiesto del kit no declara el exe del motor '$motor'"}
 $expected=$ExpectedImages[$motor]
 $declared=[string]$Identity['image_sha256']
 if($declared -cnotmatch '\A[A-Fa-f0-9]{64}\z'){throw "QA_IMAGEN: ${Id}: la identidad medida no declara un image_sha256 válido"}
 if([string]$Identity['image_name'] -cne $expected.name){throw "QA_IMAGEN: ${Id}: la imagen medida ($([string]$Identity['image_name'])) no es la del motor '$motor' ($($expected.name))"}
 if($declared.ToLowerInvariant() -cne $expected.sha256){throw "QA_IMAGEN: ${Id}: la imagen medida no tiene el SHA-256 del exe del kit (motor '$motor')"}
}
function Assert-TandaServerAnalysis([string]$Destination,$Cases,[string]$Python,[string]$Script,$ExpectedImages){
 $fields='start_qpc','end_qpc','seconds','cpu_ms_s','cpu_one_core_percent','private_median_mib','private_max_mib','working_set_median_mib','working_set_max_mib','presents','presents_s'
 foreach($case in @($Cases)){
  $id=[string]$case['id']
  if($id -cnotmatch '\A[a-z0-9][a-z0-9-]+\z'){throw "QA_INTEGRIDAD: id de ronda inválido: $id"}
  $perf=Join-Path $Destination "perf/$id"
  foreach($required in 'root-info-controlador.json','identidad.json','resultado.json'){if(-not (Test-Path -LiteralPath (Join-Path $perf $required) -PathType Leaf)){throw "QA_INTEGRIDAD: $id no tiene $required"}}
  $controller=Read-TandaJson (Join-Path $perf 'root-info-controlador.json')
  $worker=Read-TandaJson (Join-Path $perf 'identidad.json')
  $createdController=[DateTimeOffset]::Parse((Get-TandaJsonText (Join-Path $perf 'root-info-controlador.json') 'created_utc'),[Globalization.CultureInfo]::InvariantCulture,[Globalization.DateTimeStyles]::AssumeUniversal)
  $createdWorker=[DateTimeOffset]::Parse((Get-TandaJsonText (Join-Path $perf 'identidad.json') 'created_utc'),[Globalization.CultureInfo]::InvariantCulture,[Globalization.DateTimeStyles]::AssumeUniversal)
  if([int]$controller['process_id'] -ne [int]$worker['process_id'] -or [Math]::Abs(($createdController-$createdWorker).TotalMilliseconds) -gt 1){
   throw "QA_INTEGRIDAD: $id midió un proceso distinto del que validó el controlador (PID/fecha de identidad.json)"
  }
  Assert-TandaMeasuredImage $id $case $controller $ExpectedImages
  $anchor=[long]0
  if([string]$case['state'] -ceq 'replay'){
   $ready=Read-TandaJson (Join-Path $perf 'muestreo/CAPTURA-LISTA.json')
   $origin=Read-TandaJson (Join-Path $perf 'origen.json')
   $anchor=[long]$origin['first_core_observe_qpc']
   $delta=$anchor-[long]$ready['qpc']
   if($delta -lt 0 -or $delta -gt 60*[long]$ready['frequency']){throw "QA_INTEGRIDAD: $id tiene un ancla de QPC fuera de la ventana del sampler"}
  }
  $identity=Join-Path $perf 'identidad-servidor.json'
  Write-TandaJson ([ordered]@{process_id=[int]$controller['process_id'];created_utc=(Get-TandaJsonText (Join-Path $perf 'root-info-controlador.json') 'created_utc');image_name=[string]$controller['image_name'];image_sha256=[string]$controller['image_sha256']}) $identity
  $mine=Join-Path $perf 'resultado-servidor.json'
  $run=Invoke-TandaProcess $Python @('-I','-B',$Script,(Join-Path $perf 'muestreo'),$identity,$mine,[string]$anchor) (Join-Path $perf 'recalculo') 120
  if($run.code){throw "QA_INTEGRIDAD: el servidor no pudo recalcular $id desde los CSV verificados: $((Protect-TandaDiagnosticText (@($run.stderr -split "`r?`n"|Where-Object {$_})[-1])))"}
  $theirs=Read-TandaJson (Join-Path $perf 'resultado.json')
  $recomputed=Read-TandaJson $mine
  foreach($field in $fields){
   if(-not $theirs.ContainsKey($field) -or [double]$theirs[$field] -ne [double]$recomputed[$field]){throw "QA_INTEGRIDAD: el resultado.json del trabajador en $id no coincide con el recalculado ($field)"}
  }
 }
}
