#requires -Version 7
# Invoke-TandaSsh REAL (el que usa todo lo elevado por SSH) contra un «ssh» de ensayo: pwsh + fake-ssh.ps1 que hace de sshd
# ejecutando la línea de comandos con cmd.exe /d /c y el stdin recibido. Se comprueba que toda operación entra por el mismo
# arranque verificado que el controlador: literales, lista cerrada de variables del CLR vaciada, Windows PowerShell 5.1,
# código por stdin con SHA-256 (alterado/truncado = 97 sin ejecutar), ASCII, límite de tiempo y error saneado.
# Qué NO demuestra: la sesión SSH real de vantare-qa (token elevado, DefaultShell): paquete 6, solo lectura.
$ErrorActionPreference='Stop'
. "$PSScriptRoot/TANDA.ps1" -SoloFunciones
function Require($Value,[string]$Message){if(-not $Value){throw $Message}}
function Test-Throws([scriptblock]$Block,[string]$Pattern){try{& $Block;return $false}catch{return $_.Exception.Message -like $Pattern}}
$work=Join-Path ([IO.Path]::GetTempPath()) ('vantare-ssh-'+[guid]::NewGuid().ToString('N'))
$null=New-Item -ItemType Directory -Path $work
$fake=Join-Path $work 'fake-ssh.ps1'
@'
# Hace de ssh+sshd: el último argumento es la línea de comandos y el stdin es la carga útil.
$command=$args[-1]
[IO.File]::WriteAllText($env:FAKE_SSH_LOG,(($args|ForEach-Object {[string]$_}) -join "`n"))
$stdin=[Console]::In.ReadToEnd()
switch($env:FAKE_SSH_MODO){
 'altera'{$stdin=$stdin.Replace('Assert-ElevatedEnvironment','Assert-ElevatedEnvironmenT')}
 'trunca'{$stdin=$stdin.Substring(0,$stdin.Length-30)}
 'espera'{Start-Sleep -Seconds 30}
}
$info=[Diagnostics.ProcessStartInfo]::new((Join-Path $env:SystemRoot 'System32\cmd.exe'))
# Como sshd real: cmd /c SIN /d (con /d no correria el AutoRun del HKCU y la prueba no lo veria).
$info.Arguments='/c '+$command
if($env:FAKE_SSH_ENV){$hostile=$env:FAKE_SSH_ENV|ConvertFrom-Json;foreach($property in $hostile.PSObject.Properties){$info.EnvironmentVariables[$property.Name]=[string]$property.Value}}
$info.UseShellExecute=$false;$info.RedirectStandardInput=$true;$info.RedirectStandardOutput=$true;$info.RedirectStandardError=$true
$p=[Diagnostics.Process]::Start($info)
$out=$p.StandardOutput.ReadToEndAsync();$err=$p.StandardError.ReadToEndAsync()
$p.StandardInput.Write($stdin);$p.StandardInput.Close()
$p.WaitForExit()
[Console]::Out.Write($out.Result);[Console]::Error.Write($err.Result)
exit $p.ExitCode
'@|Set-Content -LiteralPath $fake -Encoding utf8
$script:TandaSshExe=Join-Path $PSHOME 'pwsh.exe'
$script:TandaSshPrefix=@('-NoProfile','-NonInteractive','-File',$fake)
$env:FAKE_SSH_LOG=Join-Path $work 'args.txt'
try{
 # Salida y destino: el código devuelve su texto y ssh recibe el destino y las opciones de siempre.
 $out=Invoke-TandaSsh 'vantare-qa@100.83.142.118' "'hola'; 'mundo'"
 Require ($out -ceq "hola`nmundo") "Salida remota: $out"
 $logged=(Get-Content -LiteralPath $env:FAKE_SSH_LOG -Raw) -split "`n"
 Require ($logged -contains '-T' -and $logged -contains 'BatchMode=yes' -and $logged -contains 'StrictHostKeyChecking=yes' -and $logged -contains 'ConnectTimeout=15' -and
  $logged -contains 'ServerAliveInterval=10' -and $logged -contains 'vantare-qa@100.83.142.118') 'ssh sin las opciones o el destino esperados'
 $command=$logged[-1]
 Require ($command.StartsWith('set "SystemRoot=C:\WINDOWS"&') -and $command -match [regex]::Escape('C:\WINDOWS\System32\WindowsPowerShell\v1.0\powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -OutputFormat Text -EncodedCommand') -and
  $command -notmatch '(?i)\bpwsh\b|for\s+/f') 'La línea remota no entra por cmd con rutas literales'
 $secret='SECRETO_SOLO_POR_STDIN_'+[guid]::NewGuid().ToString('N')
 $null=Invoke-TandaSsh 'vantare-qa@100.83.142.118' "'$secret'"
 $bootstrap=[Text.Encoding]::Unicode.GetString([Convert]::FromBase64String(($logged[-1] -split '-EncodedCommand ')[-1]))
 Require (-not (Get-Content -LiteralPath $env:FAKE_SSH_LOG -Raw).Contains($secret) -and -not $bootstrap.Contains($secret)) 'El código remoto viaja en la línea de comandos, no por stdin'
 # El arranque (antes de verificar el hash) no usa cmdlets ni New-Object: el descubrimiento de comandos podría autocargar un
 # módulo de PSModulePath (5.1 añade Documents del usuario) con código ajeno ANTES de la verificación.
 Require ($bootstrap -notmatch '(?i)\b(New-Object|ForEach-Object|Where-Object|Select-Object|Sort-Object|Get-[A-Za-z]+|Set-[A-Za-z]+|Out-[A-Za-z]+|Write-[A-Za-z]+|Join-Path)\b' -and $bootstrap.Contains('ReadAsync') -and $bootstrap.Contains('carga no recibida a tiempo')) 'El arranque usa cmdlets antes de verificar el hash'
 # Entorno: las variables hostiles solo las ve el cmd.exe del «sshd» de ensayo (en el proceso de ensayo romperían al propio pwsh).
 $env:FAKE_SSH_ENV=(@{COR_ENABLE_PROFILING='1';COR_PROFILER='{00000000-0000-0000-0000-000000000000}';CORECLR_PROFILER_PATH='C:\x.dll';COMPLUS_Version='v1.0';
  APPDOMAIN_MANAGER_ASM='x';APPDOMAIN_MANAGER_TYPE='x';DOTNET_STARTUP_HOOKS='C:\x.dll';PSModulePath='C:\hostil';PATHEXT='.CPL;.EXE'}|ConvertTo-Json -Compress)
 $report=Invoke-TandaSsh 'vantare-qa@100.83.142.118' @'
@{SystemRoot=$env:SystemRoot;windir=$env:windir;ComSpec=$env:ComSpec;PATH=$env:PATH;PATHEXT=$env:PATHEXT;PSModulePath=$env:PSModulePath;ps=$PSVersionTable.PSVersion.Major;
  exe=(Get-Process -Id $PID).Path;temp=$env:TEMP;tmp=$env:TMP;
  risk=@(Get-ChildItem env:|Where-Object {$_.Name -match '^(COR_|CORECLR_|COMPLUS_|APPDOMAIN_MANAGER_|DOTNET_STARTUP_HOOKS)'}|ForEach-Object {$_.Name})}|ConvertTo-Json -Compress
'@
 $remote=$report|ConvertFrom-Json
 Require ($remote.temp -ceq 'C:\WINDOWS\Temp\vantare-qa-ssh' -and $remote.tmp -ceq $remote.temp) "TEMP no es la carpeta solo de administradores: $($remote.temp)"
 Require ($remote.ps -eq 5 -and $remote.exe -ieq 'C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe' -and $remote.SystemRoot -ceq 'C:\WINDOWS' -and $remote.windir -ceq 'C:\WINDOWS' -and
  $remote.ComSpec -ceq 'C:\WINDOWS\System32\cmd.exe' -and $remote.PATHEXT -ceq '.COM;.EXE;.BAT;.CMD' -and $remote.PSModulePath -ceq 'C:\WINDOWS\System32\WindowsPowerShell\v1.0\Modules' -and
  $remote.PATH -ceq 'C:\WINDOWS\System32;C:\WINDOWS;C:\WINDOWS\System32\WindowsPowerShell\v1.0' -and @($remote.risk).Count -eq 0) "Entorno remoto no saneado: $report"
 $env:FAKE_SSH_ENV=''
 # Un prefijo de riesgo FUERA de la lista vaciada se detecta y aborta antes de ejecutar nada.
 $env:FAKE_SSH_ENV=(@{COMPLUS_SONDA_PRUEBA='1'}|ConvertTo-Json -Compress)
 $marker=Join-Path $work 'no-debe-existir.txt'
 Require (Test-Throws {$null=Invoke-TandaSsh 'vantare-qa@100.83.142.118' "Set-Content -LiteralPath '$marker' x"} '*SSH falló*ENTORNO: quedan variables con prefijo de riesgo*') 'Una variable COMPLUS_* no abortó'
 Require (-not (Test-Path -LiteralPath $marker)) 'El código remoto se ejecutó con un entorno de riesgo'
 $env:FAKE_SSH_ENV=''
 # TEMP solo de administradores: nace atómica y con su descriptor; si ya existe y la creó un usuario (permisos por defecto), se
 # aborta sin ejecutar el código (un administrador la borra a mano).
 $tempDir='C:\Windows\Temp\vantare-qa-ssh'
 $acl=Get-Acl -LiteralPath $tempDir
 Require ($acl.GetOwner([Security.Principal.SecurityIdentifier]).Value -ceq 'S-1-5-32-544' -and $acl.AreAccessRulesProtected -and @($acl.GetAccessRules($true,$true,[Security.Principal.SecurityIdentifier])).Count -eq 2) 'TEMP elevado sin DACL solo de administradores'
 Remove-Item -LiteralPath $tempDir -Recurse -Force
 $null=New-Item -ItemType Directory -Path $tempDir
 Require (Test-Throws {$null=Invoke-TandaSsh 'vantare-qa@100.83.142.118' "Set-Content -LiteralPath '$marker' x"} '*SSH falló*borrarla a mano*') 'Un TEMP preexistente con permisos de usuario se aceptó'
 Require (-not (Test-Path -LiteralPath $marker)) 'El código remoto se ejecutó con un TEMP de usuario'
 Remove-Item -LiteralPath $tempDir -Recurse -Force
 $null=Invoke-TandaSsh 'vantare-qa@100.83.142.118' "'ok'"
 # La tarea del trabajador se registra con la RUTA ABSOLUTA de pwsh (alias del perfil de isaac) dentro de la carga SANEADA:
 # allí `pwsh` no existe (PATH solo con System32/Windows/WindowsPowerShell), así que Get-Command pwsh fallaría.
 Require ((Invoke-TandaSsh 'vantare-qa@100.83.142.118' '[string](@(Get-Command pwsh -ErrorAction SilentlyContinue).Count)') -ceq '0') 'pwsh sí está en el PATH saneado: la prueba no reproduce el fallo'
 $stubs=@'
function New-ScheduledTaskAction{param($Execute,$Argument) [pscustomobject]@{Execute=$Execute;Arguments=$Argument}}
function New-ScheduledTaskPrincipal{param($UserId,$LogonType,$RunLevel) [pscustomobject]@{UserId=$UserId;LogonType=$LogonType;RunLevel=$RunLevel}}
function Register-ScheduledTask{param($TaskName,$Action,$Principal) $script:registered=@{task=$TaskName;execute=$Action.Execute;args=$Action.Arguments;level=[string]$Principal.RunLevel;user=$Principal.UserId}}
function Start-ScheduledTask{param($TaskName) $script:registered.started=$TaskName;$script:registered|ConvertTo-Json -Compress}
function Set-ScheduledTask{param($TaskName,$Action) $script:registered=@{task=$TaskName;execute=$Action.Execute;args=$Action.Arguments}}
'@
 $alias='C:\Users\isaac\AppData\Local\Microsoft\WindowsApps\pwsh.exe'
 $taskOut=Invoke-TandaSsh 'vantare-qa@100.83.142.118' ($stubs+"`n"+(New-TandaWorkerTaskCode 'Vantare-tanda-20261201T120000Z' '-NoProfile -File C:/VantareQA/x.ps1 -Usuario isaac' 'isaac' $alias))
 $registered=$taskOut|ConvertFrom-Json
 Require ($registered.execute -ceq $alias -and $registered.level -ceq 'Limited' -and $registered.user -ceq 'isaac' -and $registered.started -ceq 'Vantare-tanda-20261201T120000Z') "La tarea del trabajador no se registró con la ruta absoluta de pwsh: $taskOut"
 $finishOut=Invoke-TandaSsh 'vantare-qa@100.83.142.118' ($stubs+"`n"+(New-TandaWorkerFinishCode 'Vantare-tanda-20261201T120000Z' '-NoProfile -Modo Apagar' $alias))
 Require (($finishOut|ConvertFrom-Json).execute -ceq $alias) 'La fase de apagado no usa la ruta absoluta de pwsh'
 foreach($bad in 'pwsh','C:\Program Files\WindowsApps\Microsoft.PowerShell_7.7.0.0_x64__8wekyb3d8bbwe\pwsh.exe',"C:\Users\isaac\AppData\Local\Microsoft\WindowsApps\pwsh.exe' ; calc",'D:\Users\isaac\AppData\Local\Microsoft\WindowsApps\pwsh.exe','C:\Users\..\Windows\System32\cmd.exe'){
  Require (Test-Throws {$null=New-TandaWorkerTaskCode 'Vantare-tanda-20261201T120000Z' '-NoProfile' 'isaac' $bad} 'QA_PWSH: ruta de pwsh del trabajador no autorizada') "Ruta de pwsh no autorizada aceptada: $bad"
 }
 # Descubrimiento por el preflight: perfil por SID, alias existente y un solo usuario.
 $sid='S-1-5-21-1111111111-2222222222-3333333333-1001'
 function New-PwshInfo($Over){$i=@{sids=@($sid);profiles=@('C:\Users\isaac');pwsh_alias=@($true)};foreach($k in $Over.Keys){$i[$k]=$Over[$k]};$i}
 Require ((Get-TandaWorkerPwsh (New-PwshInfo @{}) $sid) -ceq $alias) 'El descubrimiento de pwsh no devolvió el alias del perfil'
 foreach($case in @(@{profiles=@('C:\Windows\System32')},@{profiles=@('D:\Users\isaac')},@{profiles=@('C:\Users\isaac;calc')},@{pwsh_alias=@($false)},@{profiles=@()},@{pwsh_alias=@('True')})){
  Require (Test-Throws {$null=Get-TandaWorkerPwsh (New-PwshInfo $case) $sid} 'QA_PWSH:*') "Un perfil/alias inválido pasó: $($case.Keys -join ',')"
 }
 Require (Test-Throws {$null=Get-TandaWorkerPwsh (New-PwshInfo @{}) 'S-1-5-21-9-9-9-1'} 'QA_PWSH:*') 'Un SID distinto del propietario de explorer.exe pasó'
 # Carga alterada o truncada: se rechaza (97) sin ejecutar y el motivo llega.
 foreach($mode in 'altera','trunca'){
  $env:FAKE_SSH_MODO=$mode
  Require (Test-Throws {$null=Invoke-TandaSsh 'vantare-qa@100.83.142.118' "Set-Content -LiteralPath '$marker' x"} '*SSH falló*carga alterada o truncada*') "La carga $mode se ejecutó"
  Require (-not (Test-Path -LiteralPath $marker)) "El código de la carga $mode se ejecutó"
 }
 $env:FAKE_SSH_MODO=''
 # Errores remotos: SSH falló con el motivo saneado; un error del código aborta con salida distinta de cero.
 $sshError=$null;try{$null=Invoke-TandaSsh 'vantare-qa@100.83.142.118' "throw 'MOTIVO_REMOTO D:\VantareServer\custodia\x.key '+('ab'*32)"}catch{$sshError=$_.Exception.Message}
 Require ($sshError -clike 'SSH falló; nunca apagar sin evidencia verificada: *MOTIVO_REMOTO*' -and $sshError -notmatch '(?i)custodia|\.key\b|[0-9a-f]{64}') "Error remoto sin motivo o sin sanear: $sshError"
 Require (Test-Throws {$null=Invoke-TandaSsh 'vantare-qa@100.83.142.118' "exit 3"} 'SSH falló*') 'Un exit distinto de cero del código remoto no se propagó'
 Require ((Invoke-TandaSsh 'vantare-qa@100.83.142.118' "& 'C:\Windows\System32\cmd.exe' /d /c exit 0;'seguido'") -ceq 'seguido') 'Un exit 0 nativo no deja seguir'
 # Límite de tiempo: la sesión colgada se cierra y se informa.
 $env:FAKE_SSH_MODO='espera'
 Require (Test-Throws {$null=Invoke-TandaSsh 'vantare-qa@100.83.142.118' "'x'" -Seconds 3} 'SSH falló*tiempo agotado') 'Una sesión colgada no venció'
 $env:FAKE_SSH_MODO=''
 # Código no ASCII o con la marca de fin de carga: se rechaza ANTES de lanzar nada.
 Remove-Item -LiteralPath $env:FAKE_SSH_LOG
 Require (Test-Throws {$null=Invoke-TandaSsh 'vantare-qa@100.83.142.118' "'acentuado: sesión'"} '*no es ASCII*') 'Código no ASCII aceptado'
 Require (Test-Throws {$null=Invoke-TandaSsh 'vantare-qa@100.83.142.118' "'x'`n#FIN-CARGA`nSet-Content x y"} '*marca de fin de carga*') 'La marca de fin dentro del código se aceptó'
 Require (-not (Test-Path -LiteralPath $env:FAKE_SSH_LOG)) 'Se lanzó ssh con código rechazado'
 # Todo el código que genera el servidor es ASCII y entra por el mismo camino.
 $generated=@{guarda=(New-TandaTaskGuardCode);preflight=(New-TandaPreflightCode);disposicion=(New-TandaRemoteLayoutCode 'C:/VantareQA/tanda-20261201T120000Z' 'S-1-5-21-1-2-3-1001');
  sellado=(New-TandaSealKitCode 'C:/VantareQA/tanda-20261201T120000Z');fin=(New-TandaControllerEndCheckCode 'C:/VantareQA/tanda-20261201T120000Z')}
 foreach($name in $generated.Keys){$null=New-TandaSshPayload $generated[$name]}
}finally{
 $env:FAKE_SSH_ENV='';$env:FAKE_SSH_MODO=''
 Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
}
'PASS: Invoke-TandaSsh real: cmd con literales, lista cerrada del CLR vaciada, 5.1 por ruta literal, código por stdin con SHA-256 (alterado/truncado = 97), COMPLUS_* rechazado, ASCII, tiempo límite y error saneado; sin PC'
