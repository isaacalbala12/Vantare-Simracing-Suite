# CPU only. All process/input/shutdown actions are supplied as fakes.
$ErrorActionPreference='Stop'
. "$PSScriptRoot/TANDA.ps1" -SoloFunciones
$env:VANTARE_SIN_GRAFICOS='1'
function Require($Value,[string]$Message){if(-not $Value){throw $Message}}
$base=Join-Path ([IO.Path]::GetTempPath()) ('vantare-security-'+[guid]::NewGuid().ToString('N'))
$null=New-Item -ItemType Directory -Path $base
$start=[DateTime]::UtcNow.AddMinutes(-1).ToString('o');$end=[DateTime]::UtcNow.AddMinutes(5).ToString('o')
Assert-TandaWindow $start $end
foreach($bad in @(' '+$start,$start+' ', $start.Replace('Z','+00:00'),$start+"';shutdown /s",'2026-99-01T00:00:00Z')){
 $rejected=$false;try {Assert-TandaWindow $bad $end} catch {$rejected=$true}
 Require $rejected 'Invalid/injectable UTC accepted'
 $rejected=$false;try {Assert-TandaWindow $start $bad} catch {$rejected=$true}
 Require $rejected 'Invalid/injectable deadline accepted'
}
foreach($name in @('iRacingSim64DX11','AC2-Win64-Shipping','AssettoCorsaEVO','AMS2','rFactor2','SimHub','Le Mans Ultimate')){
 Require (@(Find-TandaGameActivity @(@{Name=$name;CommandLine=''})).Count -eq 1) "Game omitted: $name"
}
Require (@(Find-TandaGameActivity @(@{Name='steam';CommandLine='steam.exe -gamepadui'})).Count -eq 1) 'Big Picture omitted'
foreach($flag in @('-bigpicture','--gamepadui','-tenfoot')){
 Require (@(Find-TandaGameActivity @(@{Name='steam';CommandLine="steam.exe $flag"})).Count -eq 1) "Big Picture flag omitted: $flag"
}
Require (@(Find-TandaGameActivity @(@{Name='steam';CommandLine='steam.exe -silent'},@{Name='notepad';CommandLine=''})).Count -eq 0) 'Launcher falsely identified as game'
$definitions=@(Get-TandaSamplerDefinitions 'C:/VantareQA/kit' 'C:/VantareQA/evidence' 'Vantare-tanda-20261117T220000Z' @(@{id='one';state='replay'},@{id='two';state='waiting'}))
Require ($definitions.Count -eq 2 -and @($definitions|Where-Object run_level -ne 'Highest').Count -eq 0) 'Sampler elevation missing'
Require (@($definitions|Where-Object {$_.arguments -notlike '*SAMPLER_TANDA.ps1*' -or $_.arguments -match 'capture-scene|lifecycle|python'}).Count -eq 0) 'Elevated task can launch UI/Python'
$profileDir=Join-Path $base 'profile';$null=New-Item -ItemType Directory -Path (Join-Path $profileDir 'logs') -Force
Set-Content (Join-Path $profileDir 'settings.json') '{"value":1}'
$before=@(Get-TandaProfileSnapshot @($profileDir))
Set-Content (Join-Path $profileDir 'logs/run.txt') 'log only'
Assert-TandaProfileUnchanged $before @(Get-TandaProfileSnapshot @($profileDir))
Set-Content (Join-Path $profileDir 'settings.json') '{"value":2}'
$rejected=$false;try {Assert-TandaProfileUnchanged $before @(Get-TandaProfileSnapshot @($profileDir))} catch {$rejected=$true}
Require $rejected 'Real profile change ignored'
$policy=Convert-TandaPolicyEvidence @{state=@{kind='active';account_id='SECRET-ID'};catalog='founders';subject='SECRET-ID';credential='SECRET-TOKEN'}
$text=ConvertTo-Json -InputObject $policy -Depth 10
Require ($text -notmatch 'SECRET|subject|credential|account') 'Policy evidence contains identifiers'
Require ($policy.state.kind -eq 'active' -and $policy.catalog -eq 'founders') 'Policy status omitted'
$output=Join-Path $base 'evidence';$null=New-Item -ItemType Directory -Path $output
Set-Content (Join-Path $output 'one.txt') 'evidence'
Write-TandaEvidenceHashes $output
Require ((Test-Path (Join-Path $output 'evidence-hashes.json')) -and -not(Test-Path (Join-Path $output 'evidence-hashes.json.tmp'))) 'Non-atomic manifest'
$manifestBefore=(Get-FileHash (Join-Path $output 'evidence-hashes.json')).Hash
$rejected=$false;try {Write-TandaEvidenceHashes $output} catch {$rejected=$true}
Require ($rejected -and (Get-FileHash (Join-Path $output 'evidence-hashes.json')).Hash -eq $manifestBefore) 'Existing manifest overwritten'
$script:realWrite=${function:Write-TandaJson}
function Write-TandaJson {param($Value,$Path) & $script:realWrite $Value $Path;throw 'interrupted write'}
$partial=Join-Path $base 'partial';$null=New-Item -ItemType Directory -Path $partial
try {Write-TandaEvidenceHashes $partial} catch {}
Require (-not(Test-Path (Join-Path $partial 'evidence-hashes.json'))) 'Partial manifest published'
Set-Item Function:Write-TandaJson $script:realWrite
$rejected=$false;try {Invoke-TandaShutdown $base $output} catch {$rejected=$_.Exception.Message -like 'GRAPHICS_DISABLED*'}
Require $rejected 'Shutdown server guard did not throw'
# No real shutdown command is reachable from this sequence test.
$script:time=0.0;$script:requests=@();$script:cancels=0
$request={param($Arguments) $script:requests=@($Arguments)}
$cancel={$script:cancels++}
$check={if($script:time -ge 20){throw 'input changed'}}
$sleep={param($Milliseconds) $script:time+=10}
$clock={$script:time}
$result=Invoke-TandaShutdownCountdown $request $cancel $check $sleep $clock
Require (-not $result.accepted -and $result.cancelled -and $script:cancels -eq 1) 'Input failed to cancel shutdown'
Require (($script:requests -join '|') -eq '/s|/t|60|/c|Tanda QA de Vantare: apagado automático') 'Wrong shutdown arguments'
$script:time=0.0;$script:cancels=0
$result=Invoke-TandaShutdownCountdown $request $cancel {} $sleep $clock
Require ($result.accepted -and -not $result.cancelled -and $script:cancels -eq 0 -and $script:time -ge 60) 'Unattended countdown incomplete'
$script:requests=@();$script:cancels=0
$result=Invoke-TandaShutdownCountdown $request $cancel {throw 'activity before scheduling'} $sleep $clock
Require (-not $result.accepted -and $script:requests.Count -eq 0 -and $script:cancels -eq 0) 'Active session scheduled shutdown'
$script:time=0.0
$result=Invoke-TandaShutdownCountdown $request {throw 'cancel failed'} $check $sleep $clock
Require (-not $result.accepted -and -not $result.cancelled -and $result.cancel_error) 'Failed cancellation reported accepted'
# Reject symlinks AND hardlinks before creating the extraction destination.
foreach($type in @([System.Formats.Tar.TarEntryType]::SymbolicLink,[System.Formats.Tar.TarEntryType]::HardLink)){
 $archive=Join-Path $base ($type.ToString()+'.tar')
 $stream=[IO.File]::Create($archive);$writer=[System.Formats.Tar.TarWriter]::new($stream)
 try {$entry=[System.Formats.Tar.PaxTarEntry]::new($type,'link');$entry.LinkName='outside';$writer.WriteEntry($entry)} finally {$writer.Dispose();$stream.Dispose()}
 $destination=$archive+'.out';$rejected=$false
 try {Expand-TandaEvidence $archive $destination} catch {$rejected=$true}
 Require ($rejected -and -not(Test-Path $destination)) 'Archive link accepted or extracted before validation'
}
$pythonFake=Join-Path $base 'python.exe';Set-Content $pythonFake 'FAKE NEVER EXECUTE'
foreach($invalidPython in @('python','python.exe','./python.exe','C:/python.exe;shutdown.exe','C:/python.exe" -c evil')){
 $rejected=$false;try {Assert-TandaPython $invalidPython -SyntaxOnly} catch {$rejected=$true}
 Require $rejected "Unsafe Python path accepted: $invalidPython"
}
$pythonCandidates=@(Get-Command python.exe -CommandType Application -All|ForEach-Object Source|Where-Object {$_ -notlike '*\WindowsApps\*'})
$script:PythonExe=$pythonCandidates|Where-Object {(Get-TandaPythonVersion $_) -ge [version]'3.11'}|Select-Object -First 1
Require $script:PythonExe 'No Python 3.11+ interpreter for the fake run'
Assert-TandaPython $script:PythonExe
# Same validator Assert-TandaPython applies to the probed interpreter version.
$rejected=$false;try {Assert-TandaPythonVersion ([version]'3.10')} catch {$rejected=$_.Exception.Message -like '*3.11*'}
Require $rejected 'Python 3.10 accepted'
Assert-TandaPythonVersion ([version]'3.11')
# A file that does not answer as Python >=3.11 is rejected before any scan.
$rejected=$false;try {Assert-TandaPython $pythonFake} catch {$rejected=$_.Exception.Message -like '*3.11*'}
Require $rejected 'Non-Python executable accepted'
$samplerRejected=$false
try { & "$PSScriptRoot/SAMPLER_TANDA.ps1" -Kit $base -Round $base -Salida (Join-Path $base 'salida') -Seconds 60 } catch {$samplerRejected=$_.Exception.Message -like 'SAMPLER_RUTA*' -or $_.Exception.Message -like 'GRAPHICS_DISABLED*'}
Require ($samplerRejected -and -not(Test-Path (Join-Path $base 'sampler.log')) -and -not(Test-Path (Join-Path $base 'salida'))) 'Sampler guard reached ETW on server'
function Invoke-TandaProcess {param($Image,$Arguments,$Log,$Timeout=120)
 Require ([IO.Path]::IsPathFullyQualified($Image) -and $Image -ceq $script:PythonExe -and $Arguments[0] -ceq '-I') 'Python uses PATH or non-isolated mode'
 @{code=0;stdout='';stderr=''}
}
$null=Invoke-TandaPython @('-c','print(1)') (Join-Path $base 'python')
# --- Preautorización del sampler elevado (aborto real del 30-nov: Execute era el alias de WindowsApps) ---
# Qué demuestra: lo elevado se registra y se acepta SOLO con Windows PowerShell 5.1 del sistema, sea cual sea el pwsh
# del trabajador (alias de la Store, ruta de paquete o instalación clásica) y lo que resuelva PATH.
# Qué NO demuestra: que el Programador de tareas del PC lance esa ruta; eso lo prueba sampler_lanzable en -SoloCadena.
$shell='C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe'
Require ((Get-TandaElevatedShell) -ceq $shell) 'El ejecutable elevado no es Windows PowerShell 5.1 del sistema'
$definition=@(Get-TandaSamplerDefinitions 'C:/VantareQA/tanda-20261130T150500Z/kit' 'C:/VantareQA/tanda-20261130T150500Z/evidence' 'Vantare-tanda-20261130T150500Z' @(@{id='standings-vantare-replay-gpui';state='replay'}))[0]
Require ($definition.arguments.StartsWith('-NoProfile -NonInteractive -ExecutionPolicy Bypass -WindowStyle Hidden -File C:/VantareQA/')) 'Argumentos elevados fuera del contrato'
function New-FakeTask([string]$Execute,[string]$Arguments=$definition.arguments,[string]$Level='Highest',[int]$Actions=1,
  [string]$UserId=[Environment]::UserName,[string]$LogonType='Interactive',[string]$TaskPath='\',$Triggers=@(),[string]$Limit='PT10M',[string]$Instances='IgnoreNew',[string]$WorkingDirectory=$null){
 [pscustomobject]@{Principal=[pscustomobject]@{RunLevel=$Level;UserId=$UserId;LogonType=$LogonType};TaskPath=$TaskPath;Triggers=$Triggers;
  Settings=[pscustomobject]@{ExecutionTimeLimit=$Limit;MultipleInstances=$Instances}
  Actions=@(1..$Actions|ForEach-Object {[pscustomobject]@{Execute=$Execute;Arguments=$Arguments;WorkingDirectory=$WorkingDirectory}})}
}
function Test-Rejected($Task,[string]$Expected){
 try{Assert-TandaSamplerTask $Task $definition $shell;return $false}catch{return $_.Exception.Message -like "Sampler elevado no corresponde a la acción preautorizada: $Expected*"}
}
Assert-TandaSamplerTask (New-FakeTask $shell) $definition $shell
# Layout de la Store: el alias de WindowsApps (reparse point) va antes en PATH y el trabajador corre desde la ruta de paquete.
$alias=Join-Path $base 'WindowsApps'
$pwshExe=(Get-Process -Id $PID).Path
$null=New-Item -ItemType Junction -Path $alias -Target (Split-Path $pwshExe)
$oldPath=$env:PATH
try{$env:PATH=$alias+[IO.Path]::PathSeparator+$oldPath;$registeredBefore=(Get-Command pwsh -CommandType Application|Select-Object -First 1).Source}finally{$env:PATH=$oldPath}
Require ($registeredBefore -ieq (Join-Path $alias (Split-Path $pwshExe -Leaf))) 'El ensayo no reproduce el alias de PATH'
# Con el código del 30-nov, Execute=(Get-Command pwsh).Source no coincidía con la ruta de paquete del trabajador.
$packagePath='C:\Program Files\WindowsApps\Microsoft.PowerShell_7.5.4.0_x64__8wekyb3d8bbwe\pwsh.exe'
Require ($registeredBefore -ine $packagePath) 'El layout no reproduce el aborto real'
Require (Test-Rejected (New-FakeTask $registeredBefore) 'ejecutable') 'Se aceptó el alias de WindowsApps'
Require (Test-Rejected (New-FakeTask $packagePath) 'ejecutable') 'Se aceptó la ruta de paquete de pwsh'
Require (Test-Rejected (New-FakeTask $pwshExe) 'ejecutable') 'Se aceptó pwsh 7 para lo elevado'
Require (Test-Rejected (New-FakeTask (Join-Path $env:SystemRoot 'System32\cmd.exe')) 'ejecutable') 'Se aceptó un ejecutable ajeno'
Require (Test-Rejected (New-FakeTask $shell.ToUpperInvariant()) 'ejecutable') 'Se aceptó otra grafía de la ruta fija'
$copy=Join-Path $base 'otra\powershell.exe';$null=New-Item -ItemType Directory -Path (Split-Path $copy);Copy-Item -LiteralPath $shell -Destination $copy
Require (Test-Rejected (New-FakeTask $copy) 'ejecutable') 'Se aceptó otra copia de powershell.exe'
$linkedShell=Join-Path $base 'v1'
$null=New-Item -ItemType Junction -Path $linkedShell -Target (Split-Path $shell)
Require (Test-Rejected (New-FakeTask (Join-Path $linkedShell 'powershell.exe')) 'ejecutable') 'Se aceptó powershell.exe tras un junction'
Require (Test-Rejected (New-FakeTask $shell -Level 'Limited') 'nivel') 'Se aceptó un nivel distinto de Highest'
Require (Test-Rejected (New-FakeTask $shell -Actions 2) 'número de acciones') 'Se aceptaron dos acciones'
Require (Test-Rejected (New-FakeTask $shell -Arguments $definition.arguments.ToUpperInvariant()) 'argumentos') 'Se aceptaron argumentos distintos'
# Defensa adicional: un ejecutable o carpeta modificable por no administradores se rechaza aunque coincidiera la ruta.
$writable=$false;try{Assert-TandaAdminOnlyWritable $copy}catch{$writable=$_.Exception.Message -like 'QA_SAMPLER_EXE: * es modificable por *' -or $_.Exception.Message -like 'QA_SAMPLER_EXE: * propietario no confiable *'}
Require $writable 'Se aceptó un ejecutable en carpeta modificable por el usuario'
# ACL exactas por SDDL: árbol de confianza (propietario Administradores, solo BA/SY escriben, usuarios leen).
$trustedTree=Join-Path $base 'acl\WindowsPowerShell\v1.0'
$null=New-Item -ItemType Directory -Path $trustedTree -Force
$trustedExe=Join-Path $trustedTree 'powershell.exe';Copy-Item -LiteralPath $shell -Destination $trustedExe
$dirSddl='O:BAG:SYD:PAI(A;OICI;FA;;;BA)(A;OICI;FA;;;SY)(A;OICI;0x1200a9;;;BU)'
function Set-TestSddl([string]$Path,[string]$Sddl){$acl=Get-Acl -LiteralPath $Path;$acl.SetSecurityDescriptorSddlForm($Sddl);Set-Acl -LiteralPath $Path -AclObject $acl}
foreach($dir in @((Split-Path $trustedTree),$trustedTree)){Set-TestSddl $dir $dirSddl}
Set-TestSddl $trustedExe 'O:BAG:SYD:PAI(A;;FA;;;BA)(A;;FA;;;SY)(A;;0x1200a9;;;BU)'
Assert-TandaAdminOnlyWritable $trustedExe
function Test-AclRejected([string]$Sddl,[string]$Expected){
 Set-TestSddl $trustedExe $Sddl
 try{Assert-TandaAdminOnlyWritable $trustedExe;return $false}catch{return $_.Exception.Message -like $Expected}
 finally{Set-TestSddl $trustedExe 'O:BAG:SYD:PAI(A;;FA;;;BA)(A;;FA;;;SY)(A;;0x1200a9;;;BU)'}
}
# GENERIC_WRITE y GENERIC_ALL para Usuarios (Get-Acl los muestra como números): antes se aceptaban.
Require (Test-AclRejected 'O:BAG:SYD:PAI(A;;FA;;;BA)(A;;FA;;;SY)(A;;GW;;;BU)' '*es modificable por*') 'Se aceptó GENERIC_WRITE para Usuarios'
Require (Test-AclRejected 'O:BAG:SYD:PAI(A;;FA;;;BA)(A;;FA;;;SY)(A;;GA;;;WD)' '*es modificable por*') 'Se aceptó GENERIC_ALL para Todos'
# Lectura y ejecución genéricas (GENERIC_READ|GENERIC_EXECUTE) para Usuarios siguen siendo válidas.
Set-TestSddl $trustedExe 'O:BAG:SYD:PAI(A;;FA;;;BA)(A;;FA;;;SY)(A;;GRGX;;;BU)'
Assert-TandaAdminOnlyWritable $trustedExe
Set-TestSddl $trustedExe 'O:BAG:SYD:PAI(A;;FA;;;BA)(A;;FA;;;SY)(A;;0x1200a9;;;BU)'
# Propietario no confiable (el usuario actual): puede cambiar permisos aunque no tenga ACE de escritura.
$me=[Security.Principal.WindowsIdentity]::GetCurrent().User.Value
Require (Test-AclRejected "O:$($me)G:SYD:PAI(A;;FA;;;BA)(A;;FA;;;SY)(A;;0x1200a9;;;BU)" '*propietario no confiable*') 'Se aceptó un propietario no confiable'
# La carpeta superior (WindowsPowerShell) también se comprueba.
Set-TestSddl (Split-Path $trustedTree) 'O:BAG:SYD:PAI(A;OICI;FA;;;BA)(A;OICI;FA;;;SY)(A;OICI;0x1301bf;;;BU)'
$upper=$false;try{Assert-TandaAdminOnlyWritable $trustedExe}catch{$upper=$_.Exception.Message -like '*WindowsPowerShell*es modificable por*'}
Require $upper 'No se comprobó la carpeta WindowsPowerShell'
Set-TestSddl (Split-Path $trustedTree) $dirSddl
# Derechos genéricos en bruto (Set-Acl los traduce al aplicarlos a un fichero, pero una ACL puede contenerlos tal cual):
# GENERIC_WRITE (0x40000000) y GENERIC_ALL (0x10000000) para Usuarios no caben en la máscara anterior y se aceptaban.
foreach($generic in 0x40000000,0x10000000){
 $rawRejected=& {
  function Get-Acl {param([string]$LiteralPath,$ErrorAction)
   $acl=[pscustomobject]@{Access=@([pscustomobject]@{AccessControlType='Allow';PropagationFlags=[Security.AccessControl.PropagationFlags]::None;
     FileSystemRights=[Enum]::ToObject([Security.AccessControl.FileSystemRights],$generic);IdentityReference=[Security.Principal.SecurityIdentifier]'S-1-5-32-545'})}
   $acl|Add-Member ScriptMethod GetOwner {param($Type) [Security.Principal.SecurityIdentifier]'S-1-5-32-544'};$acl
  }
  try{Assert-TandaAdminOnlyWritable $trustedExe;$false}catch{$_.Exception.Message -like '*es modificable por*'}
 }
 Require $rawRejected ('Se aceptó el derecho genérico 0x{0:X8} para Usuarios' -f $generic)
}
# Get-Acl que no devuelve nada con el llamador en Continue: antes recorría una lista vacía y aceptaba.
$unreadable=& {
 $ErrorActionPreference='Continue'
 function Get-Acl {param([string]$LiteralPath,$ErrorAction) Write-Error 'acceso denegado' -ErrorAction Continue 2>$null}
 try{Assert-TandaAdminOnlyWritable $trustedExe;$false}catch{$_.Exception.Message -like 'QA_SAMPLER_EXE: no se pudo leer la ACL*'}
}
Require $unreadable 'Se aceptó un ejecutable cuya ACL no se pudo leer'
$reparse=$false;try{Assert-TandaNoReparseChain (Join-Path $linkedShell 'powershell.exe')}catch{$reparse=$_.Exception.Message -like '*reparse point*'}
Require $reparse 'Se aceptó una ruta con junction'
# Registro: el código remoto usa la ruta fija aunque PATH apunte al alias, y comprueba ruta y ACL en el propio PC.
$code=New-TandaElevatedTaskCode $definition
Require ($code -notmatch 'Get-Command pwsh' -and $code -match 'RunLevel Highest' -and $code -match 'Assert-TandaAdminOnlyWritable \$exe') 'Registro elevado fuera del contrato'
$probe="function New-ScheduledTaskAction{param(`$Execute,`$Argument) [pscustomobject]@{Execute=`$Execute;Arguments=`$Argument}}`nfunction New-ScheduledTaskPrincipal{param(`$UserId,`$LogonType,`$RunLevel) [pscustomobject]@{RunLevel=`$RunLevel}}`nfunction New-ScheduledTaskSettingsSet{param(`$ExecutionTimeLimit,`$MultipleInstances) [pscustomobject]@{Limit=`$ExecutionTimeLimit;Instances=`$MultipleInstances}}`nfunction Register-ScheduledTask{param(`$TaskName,`$Action,`$Principal,`$Settings) [Console]::Out.WriteLine((@{name=`$TaskName;execute=`$Action.Execute;arguments=`$Action.Arguments;level=`$Principal.RunLevel}|ConvertTo-Json -Compress))}`n"+$code
try{
 $env:PATH=$alias+[IO.Path]::PathSeparator+$oldPath
 $registered=& $pwshExe -NoProfile -NonInteractive -OutputFormat Text -EncodedCommand ([Convert]::ToBase64String([Text.Encoding]::Unicode.GetBytes($probe)))|ConvertFrom-Json
}finally{$env:PATH=$oldPath}
Require ($registered.execute -ceq $shell -and $registered.arguments -ceq $definition.arguments -and $registered.level -ceq 'Highest' -and $registered.name -ceq $definition.name) "El registro no usó Windows PowerShell 5.1: $($registered.execute)"
Assert-TandaSamplerTask (New-FakeTask $registered.execute $registered.arguments $registered.level) $definition $shell
foreach($bad in @(@{name='otra-tarea';run_level='Highest';arguments=$definition.arguments},@{name=$definition.name;run_level='Limited';arguments=$definition.arguments},
                  @{name=$definition.name;run_level='Highest';arguments="$($definition.arguments)'; Remove-Item C:\"},@{name=$definition.name;run_level='Highest';arguments='-File C:/x.ps1'})){
 $rejected=$false;try{$null=New-TandaElevatedTaskCode $bad}catch{$rejected=$_.Exception.Message -ceq 'Tarea elevada fuera del contrato'}
 Require $rejected 'Se generó una tarea elevada fuera del contrato'
}
# Lo elevado es compatible con Windows PowerShell 5.1 (sin #requires 7, ArgumentList ni $IsWindows).
$elevatedScripts=@((Join-Path $PSScriptRoot 'SAMPLER_TANDA.ps1'),(Join-Path $PSScriptRoot 'VIDA_SAMPLER.ps1'))
$sampler=Join-Path $PSScriptRoot '../../vantare-v2/native/pruebas-rune/muestreador'
if(Test-Path -LiteralPath $sampler){$elevatedScripts+=@((Join-Path $sampler 'MUESTREAR.ps1'),(Join-Path $sampler 'FAMILIA.ps1'))}
foreach($script in $elevatedScripts){
 $text=Get-Content -LiteralPath $script -Raw
 Require ($text -notmatch '(?m)^#requires -Version [67]' -and $text -notmatch '\.ArgumentList\.' -and $text -notmatch '\$IsWindows') "Script elevado incompatible con 5.1: $script"
}
if(Test-Path -LiteralPath $shell){
 $parse=& $shell -NoProfile -NonInteractive -Command "`$n=0;foreach(`$f in @('$($elevatedScripts -join "','")')){`$e=`$null;`$null=[System.Management.Automation.Language.Parser]::ParseFile(`$f,[ref]`$null,[ref]`$e);`$n+=`$e.Count};`$n"
 Require ([int]$parse -eq 0) 'Los scripts elevados no se analizan en Windows PowerShell 5.1'
}
# Prueba de vida: arranca de verdad la tarea, exige LastTaskResult=0, elevación, 5.1 y la ruta fija; el fichero está en
# la salida solo de administradores (creado por un administrador) y se copia a la evidencia.
$lifeKit=Join-Path $base 'vida\tanda-20261130T150500Z\kit'
$lifeOutput=Join-Path $base 'vida\tanda-20261130T150500Z\evidence'
$null=New-Item -ItemType Directory -Path $lifeKit,(Join-Path $lifeOutput 'cadena'),(Join-Path $base 'vida\tanda-20261130T150500Z\salida-elevada') -Force
# Árbol y entorno ya tienen sus propios tests: aquí solo la secuencia de arranque y la validación del fichero de vida.
$realTree=${function:Assert-TandaElevatedTree};$realProfiler=${function:Assert-TandaNoProfilerEnvironment}
function Assert-TandaElevatedTree {param($Root)}
function Assert-TandaNoProfilerEnvironment {}
foreach($case in 'ok','acceso-denegado','sin-elevar','otra-ruta','pwsh7','vida-escribible'){
 $script:lifeCase=$case;$script:lifeStarted=$false
 $lifeDefinition=Get-TandaSamplerLifeDefinition $lifeKit $lifeOutput 'Vantare-tanda-20261130T150500Z'
 foreach($old in $lifeDefinition.salida,(Join-Path $lifeOutput 'cadena/sampler-vida.json')){Remove-Item -LiteralPath $old -Force -ErrorAction SilentlyContinue}
 function Get-ScheduledTask {param($TaskName,$ErrorAction)
  if($TaskName -cne $lifeDefinition.name){throw 'Tarea inesperada'}
  $task=New-FakeTask $shell $lifeDefinition.arguments;$task|Add-Member NoteProperty State 'Ready';$task
 }
 function Start-ScheduledTask {param($TaskName)
  $script:lifeStarted=$true
  # Acceso denegado: el Programador no lanza el ejecutable y no aparece el fichero de vida.
  if($script:lifeCase -eq 'acceso-denegado'){return}
  $exe=if($script:lifeCase -eq 'otra-ruta'){$copy}else{$shell}
  @{utc='x';exe=$exe;elevated=($script:lifeCase -ne 'sin-elevar');ps_major=if($script:lifeCase -eq 'pwsh7'){7}else{5}}|ConvertTo-Json|Set-Content -LiteralPath $lifeDefinition.salida
  # Como lo deja el proceso elevado: propietario Administradores y sin escritura para el usuario (salvo el caso falso).
  $user=if($script:lifeCase -eq 'vida-escribible'){"(A;;0x1301bf;;;$([Security.Principal.WindowsIdentity]::GetCurrent().User.Value))"}else{''}
  Set-TestSddl $lifeDefinition.salida "O:BAG:SYD:PAI(A;;FA;;;SY)(A;;FA;;;BA)$user"
 }
 function Get-ScheduledTaskInfo {param($TaskName) [pscustomobject]@{LastTaskResult=if($script:lifeCase -eq 'acceso-denegado'){2147942405}else{0}}}
 function Start-Sleep {param($Milliseconds)}
 $failure=$null;try{$null=Invoke-TandaSamplerLifeCheck $lifeKit $lifeOutput 'Vantare-tanda-20261130T150500Z'}catch{$failure=$_.Exception.Message}
 Require $script:lifeStarted "La prueba de vida no arrancó la tarea ($case)"
 if($case -eq 'ok'){
  Require (-not $failure) "Prueba de vida válida rechazada: $failure"
  Require (Test-Path -LiteralPath (Join-Path $lifeOutput 'cadena/sampler-vida.json')) 'La prueba de vida no se copió a la evidencia'
 }
 elseif($case -eq 'acceso-denegado'){Require ($failure -like 'QA_SAMPLER_LAUNCH: LastTaskResult=2147942405 sin prueba de vida*') "El acceso denegado no muestra LastTaskResult: $failure"}
 elseif($case -eq 'vida-escribible'){Require ($failure -like '*es modificable por*') "Se aceptó un fichero de vida escribible por el usuario: $failure"}
 else{Require ($failure -like 'QA_SAMPLER_LAUNCH*') "Prueba de vida inválida aceptada ($case): $failure"}
}
Set-Item Function:Assert-TandaElevatedTree $realTree;Set-Item Function:Assert-TandaNoProfilerEnvironment $realProfiler
Remove-Item Function:Get-ScheduledTask,Function:Start-ScheduledTask,Function:Get-ScheduledTaskInfo,Function:Start-Sleep
# --- Endurecimiento de la elevación ---
# Tarea con principal, carpeta, disparadores, ajustes o carpeta de trabajo distintos de los registrados: rechazada.
Require (Test-Rejected (New-FakeTask $shell -UserId 'otro') 'principal') 'Se aceptó otro usuario'
Require (Test-Rejected (New-FakeTask $shell -LogonType 'Password') 'principal') 'Se aceptó otro tipo de inicio de sesión'
Require (Test-Rejected (New-FakeTask $shell -TaskPath '\Microsoft\') 'carpeta del programador') 'Se aceptó otra carpeta del programador'
Require (Test-Rejected (New-FakeTask $shell -Triggers @([pscustomobject]@{Enabled=$true})) 'disparadores') 'Se aceptó un disparador'
Require (Test-Rejected (New-FakeTask $shell -Limit 'PT72H') 'ajustes') 'Se aceptaron otros ajustes'
Require (Test-Rejected (New-FakeTask $shell -Instances 'Parallel') 'ajustes') 'Se aceptaron instancias en paralelo'
Require (Test-Rejected (New-FakeTask $shell -WorkingDirectory 'C:\Users\Public') 'carpeta de trabajo') 'Se aceptó una carpeta de trabajo'
# Ninguna ACL ni comprobación de rol por nombre (en el PC de Isaac el grupo es «Administradores»): solo SIDs.
foreach($name in 'SEGURIDAD_TANDA.ps1','TANDA.ps1','SAMPLER_TANDA.ps1','VIDA_SAMPLER.ps1'){
 $text=Get-Content -LiteralPath (Join-Path $PSScriptRoot $name) -Raw
 Require ($text -notmatch "NTAccount|WindowsBuiltInRole|IsInRole\(\s*['""]|BUILTIN\\|NT AUTHORITY\\|'Administrators'|'Administradores'|'Everyone'|'Users'") "ACL o rol por nombre en $name"
}
# Guarda de tareas al inicio (código remoto ejecutado con un programador simulado).
function Invoke-GuardProbe($Tasks,[switch]$Sticky){
 $mock="`$script:tasks=[Collections.Generic.List[object]]::new();foreach(`$t in (ConvertFrom-Json '"+(ConvertTo-Json @($Tasks) -Compress -Depth 4)+"')){`$script:tasks.Add(`$t)}`n"+
  "function Get-ScheduledTask{@(`$script:tasks|ForEach-Object {[pscustomobject]@{TaskName=`$_.n;TaskPath='\';Principal=[pscustomobject]@{RunLevel=`$_.l}}})}`n"+
  "function Unregister-ScheduledTask{param(`$TaskName,`$TaskPath,[switch]`$Confirm) "+$(if($Sticky){''}else{"`$null=`$script:tasks.RemoveAll({param(`$x) `$x.n -ceq `$TaskName})"})+"}`n"
 try{& (Get-Process -Id $PID).Path -NoProfile -NonInteractive -OutputFormat Text -EncodedCommand ([Convert]::ToBase64String([Text.Encoding]::Unicode.GetBytes($mock+(New-TandaTaskGuardCode)))) 2>&1|Out-String}catch{$_.Exception.Message}
}
$stale=@{n='Vantare-tanda-20261129T221126Z-sampler-standings-vantare-replay-gpui';l='Highest'}
Require ((Invoke-GuardProbe @($stale,@{n='Vantare-tanda-20261130T150500Z';l='Limited'},@{n='OneDrive';l='Highest'})) -match '"tareas_huerfanas_borradas":1') 'No se borraron las tareas del sampler de tandas anteriores'
Require ((Invoke-GuardProbe @($stale) -Sticky) -match 'QA_TASK_STALE') 'Una tarea huérfana que sigue registrada no abortó'
Require ((Invoke-GuardProbe @(@{n='Vantare1793-antigua';l='Highest'})) -match 'QA_TASK_FOREIGN') 'Una tarea Vantare elevada ajena no abortó'
# Disposición real (código remoto del servidor sobre una raíz temporal, por SID) y comprobación del trabajador.
$qaBase=Join-Path $base 'VantareQA';$tandaPath="$qaBase/tanda-20261130T150500Z"
$layout=(New-TandaRemoteLayoutCode 'C:/VantareQA/tanda-20261130T150500Z').Replace('C:/VantareQA',$qaBase.Replace('\','/'))
& ([scriptblock]::Create($layout))
$kit=Join-Path $tandaPath 'kit';$null=New-Item -ItemType Directory -Path $kit
$repo=[IO.Path]::GetFullPath((Join-Path $PSScriptRoot '../..'))
$files=@()
foreach($relative in $script:TandaElevatedFiles){
 $target=Join-Path $kit $relative;$null=New-Item -ItemType Directory -Path (Split-Path $target) -Force
 $source=if($relative -like 'bin/*'){$shell}elseif($relative -like 'tools/*'){Join-Path $PSScriptRoot (Split-Path $relative -Leaf)}else{Join-Path $repo $relative}
 Copy-Item -LiteralPath $source -Destination $target
 $files+=@{path=$relative;sha256=(Get-FileHash -LiteralPath $target).Hash.ToLowerInvariant()}
}
Write-TandaJson @{files=$files} (Join-Path $kit 'manifiesto.json')
# Antes de sellar, el kit copiado puede pertenecer al usuario (según la directiva de propietario por defecto): se rechaza.
$unsealed=$false;try{Assert-TandaElevatedTree $kit}catch{$unsealed=$_.Exception.Message -like '*propietario no confiable*' -or $_.Exception.Message -like '*hash*'}
$ownerBefore=(Get-Acl -LiteralPath $kit).GetOwner([Security.Principal.SecurityIdentifier]).Value
# Sellado con el mismo código remoto del servidor (icacls /setowner por SID).
& ([scriptblock]::Create((New-TandaSealKitCode 'C:/VantareQA/tanda-20261130T150500Z').Replace('C:\VantareQA',$qaBase)))
Require ((Get-Acl -LiteralPath $kit).GetOwner([Security.Principal.SecurityIdentifier]).Value -ceq 'S-1-5-32-544') 'El sellado no asignó el kit a Administradores'
if($ownerBefore -cne 'S-1-5-32-544'){Require $unsealed 'Se aceptó un kit cuyo propietario es el usuario'}
$evidence=Join-Path $tandaPath 'evidence'
Assert-TandaWorkspace $kit $evidence
function Test-WorkspaceRejected([string]$Path,[string]$Sddl,[string]$Expected){
 $original=(Get-Acl -LiteralPath $Path).Sddl
 Set-TestSddl $Path $Sddl
 try{Assert-TandaWorkspace $kit $evidence;return $false}catch{return $_.Exception.Message -like $Expected}finally{Set-TestSddl $Path $original}
}
$me=[Security.Principal.WindowsIdentity]::GetCurrent().User.Value
# Carpeta de la tanda o C:/VantareQA escribibles por un usuario medio: antes no se comprobaba nada.
Require (Test-WorkspaceRejected $tandaPath "O:BAG:SYD:PAI(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;0x1301bf;;;BU)" '*es modificable por*') 'Se aceptó una tanda escribible por Usuarios'
Require (Test-WorkspaceRejected $qaBase "O:BAG:SYD:PAI(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;0x1301bf;;;AU)" '*es modificable por*') 'Se aceptó C:/VantareQA escribible por usuarios autenticados'
$muestrear=Join-Path $kit 'vantare-v2/native/pruebas-rune/muestreador/MUESTREAR.ps1'
Require (Test-WorkspaceRejected $muestrear "O:BAG:SYD:PAI(A;;FA;;;SY)(A;;FA;;;BA)(A;;0x1301bf;;;$me)" '*es modificable por*') 'Se aceptó un fichero elevado escribible por el usuario'
Require (Test-WorkspaceRejected $evidence "O:BAG:SYD:PAI(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;0x1200a9;;;$me)" 'QA_WORKSPACE*no es escribible*') 'Se aceptó una evidencia no escribible por el trabajador'
# Hash alterado justo antes de arrancar: ni la comprobación del trabajador ni el arranque lo dejan pasar.
$original=[IO.File]::ReadAllBytes($muestrear)
[IO.File]::AppendAllText($muestrear,"`n# alterado")
$tampered=$false;try{Assert-TandaElevatedTree $kit}catch{$tampered=$_.Exception.Message -like 'QA_ELEVATED_TREE: hash distinto*'}
Require $tampered 'Se aceptó un árbol elevado con un fichero alterado'
$script:started=$false
function Start-ScheduledTask {param($TaskName) $script:started=$true}
function Get-ScheduledTask {param($TaskName,$ErrorAction) New-FakeTask $shell $script:taskArguments}
$script:SamplerTaskPrefix='Vantare-tanda-20261130T150500Z'
$case=@{id='standings-vantare-replay-gpui';state='replay'}
$round=Join-Path $evidence 'perf/standings-vantare-replay-gpui'
$script:taskArguments=@(Get-TandaSamplerDefinitions $kit $evidence $SamplerTaskPrefix @($case))[0].arguments
$blocked=$null;try{$null=Start-TandaSampler $kit $round $case}catch{$blocked=$_.Exception.Message}
Require ($blocked -like 'QA_ELEVATED_TREE: hash distinto*' -and -not $script:started) "El sampler arrancó con el árbol alterado: $blocked"
[IO.File]::WriteAllBytes($muestrear,$original)
$blocked=$null;try{$null=Start-TandaSampler $kit $round $case}catch{$blocked=$_.Exception.Message}
Require ($blocked -like 'GRAPHICS_DISABLED*' -and -not $script:started) "Con el árbol íntegro el servidor no se detuvo en la guarda gráfica: $blocked"
Remove-Item Function:Start-ScheduledTask,Function:Get-ScheduledTask
# Perfiladores del CLR en el entorno del usuario: abortan antes de arrancar.
$env:COR_ENABLE_PROFILING='1'
try{$profiler=$false;try{Assert-TandaNoProfilerEnvironment}catch{$profiler=$_.Exception.Message -like 'QA_ELEVATED_ENV*'}}finally{Remove-Item Env:COR_ENABLE_PROFILING}
Require $profiler 'Se aceptó un perfilador del CLR en el entorno'
# El propio proceso elevado (Windows PowerShell 5.1) re-verifica el hash antes de cargar nada (TOCTOU tras el trabajador).
if((Test-Path -LiteralPath $shell) -and (Test-Path -LiteralPath 'C:\VantareQA' -PathType Container)){
 $probeTanda='C:\VantareQA\tanda-20991231T235959Z'
 if(Test-Path -LiteralPath $probeTanda){throw 'Ya existe la tanda de prueba'}
 try{
  Copy-Item -LiteralPath $kit -Destination (Join-Path $probeTanda 'kit') -Recurse
  $null=New-Item -ItemType Directory -Path (Join-Path $probeTanda 'evidence\perf\x'),(Join-Path $probeTanda 'salida-elevada\temp') -Force
  $probeMuestrear=Join-Path $probeTanda 'kit\vantare-v2\native\pruebas-rune\muestreador\MUESTREAR.ps1'
  [IO.File]::AppendAllText($probeMuestrear,"`n# alterado")
  $samplerArgs=@('-NoProfile','-NonInteractive','-ExecutionPolicy','Bypass','-File',(Join-Path $probeTanda 'kit\tools\qa-overlays\SAMPLER_TANDA.ps1'),'-Kit',(Join-Path $probeTanda 'kit'),'-Round',(Join-Path $probeTanda 'evidence\perf\x'),'-Salida',(Join-Path $probeTanda 'salida-elevada\x'),'-Seconds','65')
  $out=(& $shell @samplerArgs 2>&1|Out-String)
  Require ($out -match 'SAMPLER_HASH' -and -not (Test-Path -LiteralPath (Join-Path $probeTanda 'salida-elevada\x'))) "El sampler 5.1 no rechazó el fichero alterado: $out"
  [IO.File]::WriteAllBytes($probeMuestrear,$original)
  $out=(& $shell @samplerArgs 2>&1|Out-String)
  Require ($out -match 'GRAPHICS_DISABLED' -and -not (Test-Path -LiteralPath (Join-Path $probeTanda 'salida-elevada\x'))) "El sampler 5.1 íntegro no se detuvo en la guarda del servidor: $out"
 }finally{Remove-Item -LiteralPath $probeTanda -Recurse -Force -ErrorAction SilentlyContinue}
}
'PASS: strict UTC, games, profile hashes, redacted rights, atomic manifest, shutdown cancellation, archive links and isolated Python, sampler elevado solo con Windows PowerShell 5.1 del sistema (sin alias, pwsh, copias ni enlaces) y prueba de vida; no GPU'
