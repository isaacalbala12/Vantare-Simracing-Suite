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
function Get-TandaSamplerDefinitions([string]$Root,[string]$Output,[string]$Prefix,$Cases){
 if($Prefix -notmatch '^Vantare-tanda-\d{8}T\d{6}Z$'){throw 'Prefijo de tareas no autorizado'}
 foreach($case in $Cases){
  $round=Join-Path $Output ('perf/'+$case.id)
  $seconds=if($case.state -eq 'replay'){65}else{60}
  @{name=($Prefix+'-sampler-'+$case.id);run_level='Highest';
    arguments="$script:TandaElevatedPrefix $Root/tools/qa-overlays/SAMPLER_TANDA.ps1 -Kit $Root -Round $round -Seconds $seconds"}
 }
}
# Lo elevado se ejecuta SOLO con Windows PowerShell 5.1 del sistema: ruta fija, carpeta solo de administradores,
# ni MSIX ni alias de WindowsApps. El trabajador (Limited) sigue con pwsh 7.
$script:TandaElevatedShell='C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe'
$script:TandaElevatedPrefix='-NoProfile -NonInteractive -ExecutionPolicy Bypass -WindowStyle Hidden -File'
# Tarea elevada de prueba de vida: mismo principal, acción y ejecutable que el sampler, argumentos inocuos (VIDA_SAMPLER.ps1).
function Get-TandaSamplerLifeDefinition([string]$Root,[string]$Output,[string]$Prefix){
 if($Prefix -notmatch '^Vantare-tanda-\d{8}T\d{6}Z$'){throw 'Prefijo de tareas no autorizado'}
 @{name=($Prefix+'-sampler-vida');run_level='Highest';
   arguments="$script:TandaElevatedPrefix $Root/tools/qa-overlays/VIDA_SAMPLER.ps1 -Salida $(Join-Path $Output 'cadena/sampler-vida.json')"}
}
# La ruta del ejecutable de una tarea elevada no puede contener enlaces, junctions ni alias.
function Assert-TandaNoReparseChain {
 param([string]$Path)
 if(-not $Path -or -not [IO.Path]::IsPathFullyQualified($Path) -or -not [IO.File]::Exists($Path)){throw 'QA_SAMPLER_EXE: el ejecutable no existe o no es una ruta absoluta'}
 for($entry=[IO.Path]::GetFullPath($Path);$entry;$entry=[IO.Path]::GetDirectoryName($entry)){
  if([IO.File]::GetAttributes($entry) -band [IO.FileAttributes]::ReparsePoint){throw 'QA_SAMPLER_EXE: enlace, alias o reparse point en la ruta del ejecutable'}
 }
}
# El ejecutable, su carpeta y la superior solo pueden ser modificables por SYSTEM, Administradores o TrustedInstaller,
# que también deben ser sus propietarios. Fuera de lectura/ejecución, cualquier derecho (también GENERIC_WRITE o
# GENERIC_ALL, que Get-Acl muestra como números) exige un SID de confianza. Si no se puede leer la ACL, se rechaza.
function Assert-TandaAdminOnlyWritable {
 param([string]$Path)
 $ErrorActionPreference='Stop'
 $trusted='S-1-5-18','S-1-5-32-544','S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464'
 # ReadAndExecute+Synchronize (0x1200A9), GENERIC_READ (0x80000000) y GENERIC_EXECUTE (0x20000000).
 $readOnly=0x1200A9L -bor 0x80000000L -bor 0x20000000L
 $parent=[IO.Path]::GetDirectoryName($Path)
 foreach($item in @($Path,$parent,[IO.Path]::GetDirectoryName($parent))){
  $acl=Get-Acl -LiteralPath $item -ErrorAction Stop
  if(-not $acl){throw "QA_SAMPLER_EXE: no se pudo leer la ACL de '$item'"}
  $owner=$acl.GetOwner([Security.Principal.SecurityIdentifier]).Value
  if($owner -notin $trusted){throw "QA_SAMPLER_EXE: '$item' tiene un propietario no confiable ($owner)"}
  foreach($rule in $acl.Access){
   if($rule.AccessControlType -ne 'Allow' -or ($rule.PropagationFlags -band [Security.AccessControl.PropagationFlags]::InheritOnly)){continue}
   $rights=[long][int]$rule.FileSystemRights -band 0xFFFFFFFFL
   if(-not ($rights -band (-bnot $readOnly) -band 0xFFFFFFFFL)){continue}
   $sid=try{$rule.IdentityReference.Translate([Security.Principal.SecurityIdentifier]).Value}catch{[string]$rule.IdentityReference}
   if($sid -notin $trusted){throw "QA_SAMPLER_EXE: '$item' es modificable por $($rule.IdentityReference)"}
  }
 }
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
 $acl=(Get-Command Assert-TandaAdminOnlyWritable -CommandType Function).ScriptBlock.ToString()
 @"
`$ErrorActionPreference='Stop'
function Assert-TandaNoReparseChain {$chain}
function Assert-TandaAdminOnlyWritable {$acl}
`$exe='$script:TandaElevatedShell'
Assert-TandaNoReparseChain `$exe
Assert-TandaAdminOnlyWritable `$exe
`$a=New-ScheduledTaskAction -Execute `$exe -Argument '$($Definition.arguments)'
`$p=New-ScheduledTaskPrincipal -UserId 'isaac' -LogonType Interactive -RunLevel Highest
Register-ScheduledTask -TaskName '$($Definition.name)' -Action `$a -Principal `$p|Out-Null
"@
}
# Una sola ruta, constante: Windows PowerShell 5.1 del sistema; ni pwsh, ni alias, ni copias en otra carpeta.
function Assert-TandaSamplerTask($Task,$Definition,[string]$Executable){
 $prefix='Sampler elevado no corresponde a la acción preautorizada: '
 if([string]$Task.Principal.RunLevel -cne 'Highest'){throw ($prefix+'nivel de ejecución')}
 if(@($Task.Actions).Count -ne 1){throw ($prefix+'número de acciones')}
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
function Start-TandaSampler([string]$Root,[string]$Round,$Case){
 if($env:VANTARE_SIN_GRAFICOS -eq '1' -or $env:COMPUTERNAME -ieq 'SAPPHIREOS'){throw 'GRAPHICS_DISABLED: no iniciar sampler real en servidor'}
 $definition=@(Get-TandaSamplerDefinitions $Root (Split-Path (Split-Path $Round)) $SamplerTaskPrefix @($Case))[0]
 $null=Assert-TandaSamplerPreauthorized $definition
 Start-ScheduledTask -TaskName $definition.name
 @{task_name=$definition.name;round=$Round;closed=$false}
}
# Arranca DE VERDAD la tarea elevada de vida: LastTaskResult=0, token elevado y el mismo ejecutable.
function Invoke-TandaSamplerLifeCheck([string]$Root,[string]$Output,[string]$Prefix){
 $definition=Get-TandaSamplerLifeDefinition $Root $Output $Prefix
 $executable=Assert-TandaSamplerPreauthorized $definition
 $life=Join-Path $Output 'cadena/sampler-vida.json'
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
 $proof=Read-TandaJson $life
 if(-not $proof.elevated -or [string]$proof.exe -ine $executable -or [int]$proof.ps_major -ne 5){throw 'QA_SAMPLER_LAUNCH: la tarea no se ejecutó elevada con Windows PowerShell 5.1 del sistema'}
 @{last_task_result=$result;elevated=$true}
}
function Test-TandaSamplerFinished($Handle){
 Test-Path -LiteralPath (Join-Path $Handle.round 'sampler-result.json')
}
function Get-TandaSamplerExitCode($Handle){
 [int](Read-TandaJson (Join-Path $Handle.round 'sampler-result.json')).code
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
