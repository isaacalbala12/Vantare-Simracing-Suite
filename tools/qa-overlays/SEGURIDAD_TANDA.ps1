# Helpers without graphics. Shutdown actions are injected; none is a default.
if(-not(Get-Variable TandaGameProcesses -Scope Script -ErrorAction SilentlyContinue)){
 Set-Variable -Scope Script -Option ReadOnly -Name TandaGameProcesses -Value @(
  'Le Mans Ultimate','LeMansUltimate','LMU','rFactor2','rF2','iRacingSim64DX11','iRacingSim64',
  'AC2-Win64-Shipping','AssettoCorsaEVO','AssettoCorsaEVO-Win64-Shipping','ACE-Win64-Shipping','ACEVO','AC EVO',
  'Automobilista2','Automobilista2AVX','AMS2','acs','acs_x86','SimHub','SimHubWPF',
  'RRRE','RaceRoomRacingExperience','Rennsport','Rennsport-Win64-Shipping',
  'F1_23','F1_24','F1_25','ForzaHorizon5','ForzaMotorsport','steam-big-picture')
}
function Find-TandaGameActivity($Processes){
 foreach($process in $Processes){
  if($process.Name -in $script:TandaGameProcesses -or
   ($process.Name -in @('steam','steamwebhelper') -and $process.CommandLine -match '(?i)(?:^|\s)--?(?:gamepadui|bigpicture|tenfoot)(?:\s|$)')){$process.Name}
 }
}
function Assert-TandaNoGames([switch]$NamesOnly){
 $processes=@(Get-Process|ForEach-Object {@{Name=$_.ProcessName;CommandLine=''}})
 if(-not $NamesOnly -and @($processes|Where-Object Name -in @('steam','steamwebhelper')).Count){
  $processes+=@(Get-CimInstance Win32_Process -Filter "Name='steam.exe' OR Name='steamwebhelper.exe'"|ForEach-Object {@{Name=[IO.Path]::GetFileNameWithoutExtension($_.Name);CommandLine=$_.CommandLine}})
 }
 if(@(Find-TandaGameActivity $processes).Count){throw 'Juego/SimHub/Steam Big Picture en uso; no cerrar procesos de Isaac'}
}
function Get-TandaProfileRoots {
 $native=if($env:VANTARE_NATIVE_DATA_ROOT){$env:VANTARE_NATIVE_DATA_ROOT}else{$env:LOCALAPPDATA}
 @($native,$env:LOCALAPPDATA,$env:APPDATA)|Where-Object {$_}|ForEach-Object {
  Join-Path $_ 'Vantare';Join-Path $_ 'VantareNative'
 }|Sort-Object -Unique
}
function Get-TandaProfileSnapshot([string[]]$Roots){
 foreach($root in ($Roots|Sort-Object -Unique)){
  $root=[IO.Path]::GetFullPath($root)
  $exists=Test-Path -LiteralPath $root
  @{root=$root;path='';exists=[bool]$exists;sha256=$null}
  if(-not $exists){continue}
  if((Get-Item -LiteralPath $root -Force).Attributes -band [IO.FileAttributes]::ReparsePoint){throw 'Perfil con enlace: no seguirlo'}
  foreach($file in Get-ChildItem -LiteralPath $root -Force -Recurse){
   $relative=[IO.Path]::GetRelativePath($root,$file.FullName)
   if(($relative -split '[/\\]') -icontains 'logs'){continue}
   if($file.Attributes -band [IO.FileAttributes]::ReparsePoint){throw 'Perfil con enlace: no seguirlo'}
   if(-not $file.PSIsContainer){@{root=$root;path=$relative;exists=$true;sha256=(Get-FileHash -LiteralPath $file.FullName -Algorithm SHA256).Hash}}
  }
 }
}
function Assert-TandaProfileUnchanged($Before,$After){
 $a=ConvertTo-Json -InputObject @($Before|Sort-Object root,path) -Depth 8 -Compress
 $b=ConvertTo-Json -InputObject @($After|Sort-Object root,path) -Depth 8 -Compress
 if($a -cne $b){throw 'PROFILE_CHANGED: perfil real cambió fuera de logs; abortar sin apagar'}
}
function Convert-TandaPolicyEvidence($Policy){
 @{state=@{kind=[string]$Policy.state.kind};catalog=[string]$Policy.catalog}
}
function Write-TandaEvidenceHashes([string]$Output){
 $final=Join-Path $Output 'evidence-hashes.json';$temp=$final+'.tmp'
 if((Test-Path -LiteralPath $final) -or (Test-Path -LiteralPath $temp)){throw 'Manifiesto de evidencia ya existe'}
 $files=@(Get-ChildItem -LiteralPath $Output -File -Recurse|ForEach-Object {
  if($_.Attributes -band [IO.FileAttributes]::ReparsePoint){throw 'Enlace en evidencia'}
  @{path=[IO.Path]::GetRelativePath($Output,$_.FullName);sha256=(Get-FileHash -LiteralPath $_.FullName -Algorithm SHA256).Hash}
 })
 Write-TandaJson $files $temp
 [IO.File]::Move($temp,$final)
}
function Get-TandaPythonVersion([string]$Path){
 try {$text=[string](& $Path -I -c "import sys;print('%d.%d'%sys.version_info[:2])" 2>$null)} catch {return $null}
 if($LASTEXITCODE -ne 0 -or $text -notmatch '^\s*(\d+)\.(\d+)\s*$'){return $null}
 [version]::new([int]$Matches[1],[int]$Matches[2])
}
function Assert-TandaPythonVersion($Version){
 if(-not $Version -or $Version -lt [version]'3.11'){throw 'PythonExe debe ser Python 3.11 o superior; no se ejecuta python'}
}
function Assert-TandaPython([string]$Path,[switch]$SyntaxOnly){
 if(-not [IO.Path]::IsPathFullyQualified($Path) -or $Path -notmatch '^[A-Za-z]:[/\\][A-Za-z0-9_ .\\/()-]+\.exe$'){throw 'PythonExe debe ser ruta absoluta a python.exe, sin código de shell'}
 if($SyntaxOnly){return}
 if(-not(Test-Path -LiteralPath $Path -PathType Leaf)){throw 'Falta PythonExe absoluto; no instalar en el PC'}
 if((Get-Item -LiteralPath $Path).Attributes -band [IO.FileAttributes]::ReparsePoint){throw 'PythonExe no puede ser enlace'}
 Assert-TandaPythonVersion (Get-TandaPythonVersion $Path)
}
function Invoke-TandaPython([string[]]$Arguments,[string]$Log,[int]$Timeout=120){
 Assert-TandaPython $PythonExe
 Invoke-TandaProcess $PythonExe (@('-I','-B')+$Arguments) $Log $Timeout
}
function Invoke-TandaShutdownCountdown([scriptblock]$Request,[scriptblock]$Cancel,[scriptblock]$Check,[scriptblock]$Sleep,[scriptblock]$Clock){
 $state=@{accepted=$false;cancelled=$false;delay_s=60};$scheduled=$false
 try {
  & $Check
  & $Request @('/s','/t','60','/c','Tanda QA de Vantare: apagado automático')
  $scheduled=$true;$start=& $Clock
  while((& $Clock)-$start -lt 60){& $Check;& $Sleep 100}
  & $Check
  $state.accepted=$true
 } catch {
  $state.error=$_.Exception.Message
  if($scheduled){try {& $Cancel;$state.cancelled=$true} catch {$state.cancel_error=$_.Exception.Message}}
 }
 $state
}
function Assert-TandaShutdownEvidence([string]$Output){
 $ack=Read-TandaJson (Join-Path $Output 'copia-servidor.json')
 $state=Read-TandaJson (Join-Path $Output 'estado.json')
 $hash=(Get-FileHash -LiteralPath (Join-Path $Output 'evidence-hashes.json') -Algorithm SHA256).Hash
 if(-not $ack.verified -or $ack.hash_manifest -ine $hash -or $state.status -ne 'complete' -or -not $state.completed_without_error){throw 'Falta copia verificada/fin correcto; no apagar'}
}
function New-TandaQaEnvironment([string]$Directory){
 $environment=@{}
 foreach($name in @('VANTARE_NATIVE_DATA_ROOT','LOCALAPPDATA','APPDATA')){
  $path=Join-Path $Directory $name
  $null=New-Item -ItemType Directory -Path $path -Force
  $environment[$name]=$path
 }
 $environment
}
# Lo elevado se ejecuta SOLO con Windows PowerShell 5.1 del sistema: ruta fija, carpeta solo de administradores,
# ni MSIX ni alias de WindowsApps. El trabajador (Limited) sigue con pwsh 7.
$script:TandaElevatedShell='C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe'
$script:TandaElevatedPrefix='-NoProfile -NonInteractive -ExecutionPolicy Bypass -WindowStyle Hidden -File'
# SIDs bien conocidos (nunca nombres: en el PC de Isaac el grupo se llama «Administradores»).
$script:TandaTrustedSids='S-1-5-18','S-1-5-32-544','S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464'
# Árbol que ejecuta o carga el proceso elevado: carpeta solo de administradores y hash del manifiesto antes de cada arranque.
$script:TandaElevatedFiles='tools/qa-overlays/SAMPLER_TANDA.ps1','tools/qa-overlays/VIDA_SAMPLER.ps1',
 'vantare-v2/native/pruebas-rune/muestreador/MUESTREAR.ps1','vantare-v2/native/pruebas-rune/muestreador/FAMILIA.ps1',
 'vantare-v2/native/pruebas-rune/muestreador/Captura.cs','vantare-v2/native/pruebas-rune/muestreador/Contadores.cs',
 'vantare-v2/native/pruebas-rune/muestreador/Temperatura.cs','bin/PresentMon-2.6.0-x64.exe'
# Salida del proceso elevado: <tanda>/salida-elevada (solo administradores), nunca la evidencia escribible por el usuario.
function Get-TandaElevatedOutput([string]$Root,[string]$Name){Join-Path (Split-Path $Root) ('salida-elevada/'+$Name)}
function Get-TandaSamplerDefinitions([string]$Root,[string]$Output,[string]$Prefix,$Cases){
 if($Prefix -notmatch '^Vantare-tanda-\d{8}T\d{6}Z$'){throw 'Prefijo de tareas no autorizado'}
 foreach($case in $Cases){
  $round=Join-Path $Output ('perf/'+$case.id)
  $salida=Get-TandaElevatedOutput $Root $case.id
  $seconds=if($case.state -eq 'replay'){65}else{60}
  @{name=($Prefix+'-sampler-'+$case.id);run_level='Highest';round=$round;salida=$salida;
    arguments="$script:TandaElevatedPrefix $Root/tools/qa-overlays/SAMPLER_TANDA.ps1 -Kit $Root -Round $round -Salida $salida -Seconds $seconds"}
 }
}
# Tarea elevada de prueba de vida: mismo principal, acción y ejecutable que el sampler, argumentos inocuos (VIDA_SAMPLER.ps1).
function Get-TandaSamplerLifeDefinition([string]$Root,[string]$Output,[string]$Prefix){
 if($Prefix -notmatch '^Vantare-tanda-\d{8}T\d{6}Z$'){throw 'Prefijo de tareas no autorizado'}
 $salida=Get-TandaElevatedOutput $Root 'sampler-vida.json'
 @{name=($Prefix+'-sampler-vida');run_level='Highest';salida=$salida;
   arguments="$script:TandaElevatedPrefix $Root/tools/qa-overlays/VIDA_SAMPLER.ps1 -Salida $salida"}
}
# La ruta del ejecutable de una tarea elevada no puede contener enlaces, junctions ni alias.
function Assert-TandaNoReparseChain {
 param([string]$Path)
 if(-not $Path -or -not [IO.Path]::IsPathFullyQualified($Path) -or -not [IO.File]::Exists($Path)){throw 'QA_SAMPLER_EXE: el ejecutable no existe o no es una ruta absoluta'}
 for($entry=[IO.Path]::GetFullPath($Path);$entry;$entry=[IO.Path]::GetDirectoryName($entry)){
  if([IO.File]::GetAttributes($entry) -band [IO.FileAttributes]::ReparsePoint){throw 'QA_SAMPLER_EXE: enlace, alias o reparse point en la ruta del ejecutable'}
 }
}
# Un fichero o carpeta solo modificable por SYSTEM, Administradores o TrustedInstaller (por SID), que también deben
# ser sus propietarios. Fuera de lectura/ejecución, cualquier derecho (también GENERIC_WRITE o GENERIC_ALL, que Get-Acl
# muestra como números) exige un SID de confianza. Si no se puede leer la ACL o es un enlace, se rechaza.
function Assert-TandaAdminOnlyItem {
 param([string]$Item)
 $ErrorActionPreference='Stop'
 $trusted='S-1-5-18','S-1-5-32-544','S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464'
 # ReadAndExecute+Synchronize (0x1200A9), GENERIC_READ (0x80000000) y GENERIC_EXECUTE (0x20000000).
 $readOnly=0x1200A9L -bor 0x80000000L -bor 0x20000000L
 if([IO.File]::GetAttributes($Item) -band [IO.FileAttributes]::ReparsePoint){throw "QA_SAMPLER_EXE: '$Item' es un enlace o reparse point"}
 $acl=Get-Acl -LiteralPath $Item -ErrorAction Stop
 if(-not $acl){throw "QA_SAMPLER_EXE: no se pudo leer la ACL de '$Item'"}
 $owner=$acl.GetOwner([Security.Principal.SecurityIdentifier]).Value
 if($owner -notin $trusted){throw "QA_SAMPLER_EXE: '$Item' tiene un propietario no confiable ($owner)"}
 foreach($rule in $acl.Access){
  if($rule.AccessControlType -ne 'Allow' -or ($rule.PropagationFlags -band [Security.AccessControl.PropagationFlags]::InheritOnly)){continue}
  $rights=[long][int]$rule.FileSystemRights -band 0xFFFFFFFFL
  if(-not ($rights -band (-bnot $readOnly) -band 0xFFFFFFFFL)){continue}
  $sid=try{$rule.IdentityReference.Translate([Security.Principal.SecurityIdentifier]).Value}catch{[string]$rule.IdentityReference}
  if($sid -notin $trusted){throw "QA_SAMPLER_EXE: '$Item' es modificable por $($rule.IdentityReference)"}
 }
}
# El ejecutable, su carpeta y la superior: solo administradores.
function Assert-TandaAdminOnlyWritable {
 param([string]$Path)
 $parent=[IO.Path]::GetDirectoryName($Path)
 foreach($item in @($Path,$parent,[IO.Path]::GetDirectoryName($parent))){Assert-TandaAdminOnlyItem $item}
}
# La evidencia y las sesiones del trabajador: escribibles por el propio usuario (por SID) y sin enlaces.
function Assert-TandaUserWritable([string]$Path,[string]$UserSid=[Security.Principal.WindowsIdentity]::GetCurrent().User.Value){
 $ErrorActionPreference='Stop'
 if([IO.File]::GetAttributes($Path) -band [IO.FileAttributes]::ReparsePoint){throw "QA_WORKSPACE: '$Path' es un enlace o reparse point"}
 $modify=0x1301BFL
 $granted=@((Get-Acl -LiteralPath $Path -ErrorAction Stop).Access|Where-Object {
  $_.AccessControlType -eq 'Allow' -and -not ($_.PropagationFlags -band [Security.AccessControl.PropagationFlags]::InheritOnly) -and
  $(try{$_.IdentityReference.Translate([Security.Principal.SecurityIdentifier]).Value}catch{[string]$_.IdentityReference}) -ceq $UserSid -and
  ((([long][int]$_.FileSystemRights -band 0xFFFFFFFFL) -band $modify) -eq $modify)
 })
 if(-not $granted.Count){throw "QA_WORKSPACE: '$Path' no es escribible por el trabajador"}
}
# Árbol elevado: cada fichero y sus carpetas hasta C:/VantareQA solo de administradores, sin enlaces y con el hash del
# manifiesto (también solo de administradores). Se comprueba justo antes de cada Start-ScheduledTask.
function Assert-TandaElevatedTree([string]$Root){
 $root=[IO.Path]::GetFullPath($Root)
 $session=[IO.Path]::GetDirectoryName($root)
 $base=[IO.Path]::GetDirectoryName($session)
 foreach($dir in @($base,$session,$root,(Join-Path $session 'salida-elevada'),(Join-Path $session 'salida-elevada/temp'))){Assert-TandaAdminOnlyItem $dir}
 $manifestPath=Join-Path $root 'manifiesto.json'
 Assert-TandaAdminOnlyItem $manifestPath
 $hashes=@{};foreach($row in (Read-TandaJson $manifestPath).files){$hashes[[string]$row.path]=[string]$row.sha256}
 foreach($relative in $script:TandaElevatedFiles){
  $file=[IO.Path]::GetFullPath((Join-Path $root $relative))
  if(-not $hashes.ContainsKey($relative)){throw "QA_ELEVATED_TREE: $relative no está en el manifiesto"}
  for($entry=$file;$entry -and $entry.Length -gt $root.Length;$entry=[IO.Path]::GetDirectoryName($entry)){Assert-TandaAdminOnlyItem $entry}
  if((Get-FileHash -LiteralPath $file -Algorithm SHA256).Hash -ine $hashes[$relative]){throw "QA_ELEVATED_TREE: hash distinto en $relative"}
 }
}
# Variables que inyectarían código al arrancar el CLR del proceso elevado (perfiladores y ganchos de inicio).
function Assert-TandaNoProfilerEnvironment {
 $names='COR_ENABLE_PROFILING','COR_PROFILER','COR_PROFILER_PATH','COR_PROFILER_PATH_32','COR_PROFILER_PATH_64',
  'CORECLR_ENABLE_PROFILING','CORECLR_PROFILER','CORECLR_PROFILER_PATH','DOTNET_STARTUP_HOOKS','COMPLUS_ETWEnabled'
 $user=Get-ItemProperty -LiteralPath 'HKCU:\Environment' -ErrorAction SilentlyContinue
 foreach($name in $names){
  if([Environment]::GetEnvironmentVariable($name) -or ($user -and $user.PSObject.Properties[$name])){throw "QA_ELEVATED_ENV: $name definido para el usuario"}
 }
}
# Disposición de la tanda en el PC (la crea el servidor por SSH elevado): base y tanda solo de administradores,
# evidencia/qa-core/measurement-qa/diagnostico escribibles por el trabajador.
function Assert-TandaWorkspace([string]$Root,[string]$Output){
 $session=[IO.Path]::GetDirectoryName([IO.Path]::GetFullPath($Root))
 foreach($dir in @([IO.Path]::GetDirectoryName($session),$session,[IO.Path]::GetFullPath($Root))){Assert-TandaAdminOnlyItem $dir}
 foreach($dir in @($Output,(Join-Path $session 'qa-core'),(Join-Path $session 'measurement-qa'),(Join-Path $session 'diagnostico'))){Assert-TandaUserWritable $dir}
 Assert-TandaElevatedTree $Root
}
function Get-TandaElevatedShell {
 $exe=$script:TandaElevatedShell
 Assert-TandaNoReparseChain $exe
 Assert-TandaAdminOnlyWritable $exe
 $exe
}
# Código remoto que registra una tarea elevada con el ejecutable fijo, verificado en el propio PC.
function New-TandaElevatedTaskCode($Definition){
 if($Definition.run_level -cne 'Highest' -or $Definition.name -notmatch '^Vantare-tanda-\d{8}T\d{6}Z-sampler-[a-z0-9-]+$' -or $Definition.arguments -match "'" -or
    -not $Definition.arguments.StartsWith($script:TandaElevatedPrefix+' ',[StringComparison]::Ordinal)){throw 'Tarea elevada fuera del contrato'}
 $chain=(Get-Command Assert-TandaNoReparseChain -CommandType Function).ScriptBlock.ToString()
 $item=(Get-Command Assert-TandaAdminOnlyItem -CommandType Function).ScriptBlock.ToString()
 $acl=(Get-Command Assert-TandaAdminOnlyWritable -CommandType Function).ScriptBlock.ToString()
 @"
`$ErrorActionPreference='Stop'
function Assert-TandaNoReparseChain {$chain}
function Assert-TandaAdminOnlyItem {$item}
function Assert-TandaAdminOnlyWritable {$acl}
`$exe='$script:TandaElevatedShell'
Assert-TandaNoReparseChain `$exe
Assert-TandaAdminOnlyWritable `$exe
`$a=New-ScheduledTaskAction -Execute `$exe -Argument '$($Definition.arguments)'
`$p=New-ScheduledTaskPrincipal -UserId 'isaac' -LogonType Interactive -RunLevel Highest
`$s=New-ScheduledTaskSettingsSet -ExecutionTimeLimit (New-TimeSpan -Minutes 10) -MultipleInstances IgnoreNew
Register-ScheduledTask -TaskName '$($Definition.name)' -Action `$a -Principal `$p -Settings `$s|Out-Null
"@
}
# Una sola ruta, constante: Windows PowerShell 5.1 del sistema. Además: principal propio e interactivo, sin disparadores,
# sin carpeta de trabajo, en la raíz del programador y con los ajustes fijados al registrar.
function Assert-TandaSamplerTask($Task,$Definition,[string]$Executable,[string]$UserName=[Environment]::UserName){
 $prefix='Sampler elevado no corresponde a la acción preautorizada: '
 if([string]$Task.Principal.RunLevel -cne 'Highest'){throw ($prefix+'nivel de ejecución')}
 if((([string]$Task.Principal.UserId) -split '\\')[-1] -ine $UserName -or [string]$Task.Principal.LogonType -cne 'Interactive'){throw ($prefix+'principal')}
 if([string]$Task.TaskPath -cne '\'){throw ($prefix+'carpeta del programador')}
 if(@($Task.Triggers|Where-Object {$_}).Count){throw ($prefix+'disparadores')}
 if([string]$Task.Settings.ExecutionTimeLimit -cne 'PT10M' -or [string]$Task.Settings.MultipleInstances -cne 'IgnoreNew'){throw ($prefix+'ajustes')}
 if(@($Task.Actions).Count -ne 1){throw ($prefix+'número de acciones')}
 if([string]$Task.Actions[0].WorkingDirectory){throw ($prefix+'carpeta de trabajo')}
 if([string]$Task.Actions[0].Arguments -cne $Definition.arguments){throw ($prefix+'argumentos')}
 $execute=[string]$Task.Actions[0].Execute
 if($execute -cne $Executable){throw ($prefix+'ejecutable distinto de Windows PowerShell 5.1 del sistema')}
 try{Assert-TandaNoReparseChain $execute;Assert-TandaAdminOnlyWritable $execute}catch{throw ($prefix+$_.Exception.Message)}
}
function Assert-TandaSamplerPreauthorized($Definition){
 $executable=Get-TandaElevatedShell
 $task=Get-ScheduledTask -TaskName $Definition.name -ErrorAction Stop
 Assert-TandaSamplerTask $task $Definition $executable
 $executable
}
# Justo antes de arrancar: árbol elevado (ACL+hash), entorno sin perfiladores y tarea preautorizada.
function Start-TandaSampler([string]$Root,[string]$Round,$Case){
 $definition=@(Get-TandaSamplerDefinitions $Root (Split-Path (Split-Path $Round)) $SamplerTaskPrefix @($Case))[0]
 Assert-TandaElevatedTree $Root
 Assert-TandaNoProfilerEnvironment
 $null=Assert-TandaSamplerPreauthorized $definition
 if($env:VANTARE_SIN_GRAFICOS -eq '1' -or $env:COMPUTERNAME -ieq 'SAPPHIREOS'){throw 'GRAPHICS_DISABLED: no iniciar sampler real en servidor'}
 Start-ScheduledTask -TaskName $definition.name
 @{task_name=$definition.name;round=$Round;out=$definition.salida;closed=$false}
}
# Arranca DE VERDAD la tarea elevada de vida: LastTaskResult=0, token elevado, el mismo ejecutable y fichero en la
# salida solo de administradores (no lo puede escribir el usuario); se copia después a la evidencia.
function Invoke-TandaSamplerLifeCheck([string]$Root,[string]$Output,[string]$Prefix){
 $definition=Get-TandaSamplerLifeDefinition $Root $Output $Prefix
 Assert-TandaElevatedTree $Root
 Assert-TandaNoProfilerEnvironment
 $executable=Assert-TandaSamplerPreauthorized $definition
 $life=$definition.salida
 if(Test-Path -LiteralPath $life){throw 'QA_SAMPLER_LAUNCH: prueba de vida ya existente'}
 Start-ScheduledTask -TaskName $definition.name
 $deadline=[DateTime]::UtcNow.AddSeconds(45)
 # 267009=en ejecución, 267011=aún no ejecutada, 267045=en cola: cualquier otro resultado ya es definitivo.
 $pending=267009,267011,267045
 do{
  Start-Sleep -Milliseconds 250
  $running=[string](Get-ScheduledTask -TaskName $definition.name).State -ceq 'Running'
  $result=(Get-ScheduledTaskInfo -TaskName $definition.name).LastTaskResult
  $written=Test-Path -LiteralPath $life
  if(-not $running -and -not $written -and $result -notin $pending){throw "QA_SAMPLER_LAUNCH: LastTaskResult=$result sin prueba de vida al lanzar $executable"}
  if([DateTime]::UtcNow -ge $deadline){throw "QA_SAMPLER_LAUNCH: la tarea elevada de vida no terminó a tiempo (LastTaskResult=$result)"}
 }while($running -or -not $written)
 if($result -ne 0){throw "QA_SAMPLER_LAUNCH: LastTaskResult=$result al lanzar $executable"}
 # El fichero de vida vale solo si está en la salida solo de administradores y lo creó un administrador.
 Assert-TandaAdminOnlyItem $life
 $proof=Read-TandaJson $life
 if(-not $proof.elevated -or [string]$proof.exe -ine $executable -or [int]$proof.ps_major -ne 5){throw 'QA_SAMPLER_LAUNCH: la tarea no se ejecutó elevada con Windows PowerShell 5.1 del sistema'}
 $copy=Join-Path $Output 'cadena/sampler-vida.json'
 $null=New-Item -ItemType Directory -Path (Split-Path $copy) -Force
 Copy-Item -LiteralPath $life -Destination $copy
 @{last_task_result=$result;elevated=$true}
}
function Test-TandaSamplerFinished($Handle){
 Test-Path -LiteralPath (Join-Path $Handle.out 'sampler-result.json')
}
function Get-TandaSamplerExitCode($Handle){
 [int](Read-TandaJson (Join-Path $Handle.out 'sampler-result.json')).code
}
function Close-TandaSampler($Handle){
 if(-not $Handle -or $Handle.closed){return}
 $deadline=[DateTime]::UtcNow.AddSeconds(120)
 while(-not(Test-TandaSamplerFinished $Handle)){
  if([DateTime]::UtcNow -ge $deadline){throw 'SAMPLER_NOT_FINISHED: no afirmar cierre ni apagar'}
  Start-Sleep -Milliseconds 250
 }
 $Handle.closed=$true
 if((Get-TandaSamplerExitCode $Handle) -ne 0){throw 'SAMPLER_FAILED: consultar sampler-result.json; no apagar'}
}
# Copia la salida del sampler (solo administradores) a la ronda de la evidencia, también tras un aborto.
function Copy-TandaSamplerOutput($Handle){
 if(-not $Handle -or -not $Handle.out -or -not (Test-Path -LiteralPath $Handle.out)){return}
 if([IO.Path]::GetFullPath($Handle.out) -ieq [IO.Path]::GetFullPath($Handle.round)){return}
 foreach($item in Get-ChildItem -LiteralPath $Handle.out -Force){
  Copy-Item -LiteralPath $item.FullName -Destination (Join-Path $Handle.round $item.Name) -Recurse -Force
 }
}
function Expand-TandaEvidence([string]$Archive,[string]$Destination){
 if(Test-Path -LiteralPath $Destination){throw 'Destino de extracción ya existe'}
 $names=@{}
 # First pass validates EVERY header before creating any output directory.
 $stream=[IO.File]::OpenRead($Archive);$reader=[System.Formats.Tar.TarReader]::new($stream)
 try {
  while($entry=$reader.GetNextEntry()){
   if($entry.EntryType -notin @([System.Formats.Tar.TarEntryType]::RegularFile,[System.Formats.Tar.TarEntryType]::V7RegularFile,[System.Formats.Tar.TarEntryType]::Directory)){throw 'Enlace o tipo tar no admitido'}
   if($entry.Name -in @('.','./')){continue}
   if($entry.Name -match ':'){throw 'Ruta tar insegura'}
   $path=Resolve-TandaPath $Destination $entry.Name
   if($names.ContainsKey($path)){throw 'Ruta tar duplicada'};$names[$path]=$true
  }
 } finally {$reader.Dispose();$stream.Dispose()}
 $null=New-Item -ItemType Directory -Path $Destination
 $stream=[IO.File]::OpenRead($Archive);$reader=[System.Formats.Tar.TarReader]::new($stream)
 try {
  while($entry=$reader.GetNextEntry()){
   if($entry.Name -in @('.','./')){continue}
   $path=Resolve-TandaPath $Destination $entry.Name
   if($entry.EntryType -eq [System.Formats.Tar.TarEntryType]::Directory){$null=New-Item -ItemType Directory -Path $path -Force;continue}
   $null=New-Item -ItemType Directory -Path (Split-Path $path) -Force
   $file=[IO.File]::Open($path,[IO.FileMode]::CreateNew,[IO.FileAccess]::Write)
   try {if($entry.DataStream){$entry.DataStream.CopyTo($file)}} finally {$file.Dispose()}
  }
 } finally {$reader.Dispose();$stream.Dispose()}
}
