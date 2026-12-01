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
$samplerRejected=$false;$env:VANTARE_SIN_GRAFICOS='1'
try { $null=Start-TandaSampler $base $base ([pscustomobject]@{id='ronda-1'}) } catch {$samplerRejected=$_.Exception.Message -like 'GRAPHICS_DISABLED*'}
Require ($samplerRejected -and -not(Test-Path (Join-Path $base 'sampler-pedido.json'))) 'El trabajador pidió una ronda real en el servidor'
function Invoke-TandaProcess {param($Image,$Arguments,$Log,$Timeout=120)
 Require ([IO.Path]::IsPathFullyQualified($Image) -and $Image -ceq $script:PythonExe -and $Arguments[0] -ceq '-I') 'Python uses PATH or non-isolated mode'
 @{code=0;stdout='';stderr=''}
}
$null=Invoke-TandaPython @('-c','print(1)') (Join-Path $base 'python')
# --- Ejecutables elevados: el controlador lanza SOLO Windows PowerShell 5.1 del sistema, sin enlaces ni copias modificables ---
# Qué demuestra: la ruta fija, su cadena sin reparse points y la ACL de administradores se comprueban antes de cada ronda.
# Qué NO demuestra: que la sesión SSH de vantare-qa sea elevada; eso es el paquete 6 (primer acceso, solo lectura).
$shell='C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe'
Assert-TandaNoReparseChain $shell
Assert-TandaAdminOnlyWritable $shell
$copy=Join-Path $base 'otra\powershell.exe';$null=New-Item -ItemType Directory -Path (Split-Path $copy);Copy-Item -LiteralPath $shell -Destination $copy
$linkedShell=Join-Path $base 'v1'
$null=New-Item -ItemType Junction -Path $linkedShell -Target (Split-Path $shell)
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
# Lo elevado es compatible con Windows PowerShell 5.1 (sin #requires 7, ArgumentList ni $IsWindows) y es ASCII (viaja por stdin).
$elevatedScripts=@((Join-Path $PSScriptRoot 'SAMPLER_CONTROL.ps1'))
$sampler=Join-Path $PSScriptRoot '../../vantare-v2/native/pruebas-rune/muestreador'
if(Test-Path -LiteralPath $sampler){$elevatedScripts+=@((Join-Path $sampler 'MUESTREAR.ps1'),(Join-Path $sampler 'FAMILIA.ps1'))}
foreach($script in $elevatedScripts){
 $text=Get-Content -LiteralPath $script -Raw
 Require ($text -notmatch '(?m)^#requires -Version [67]' -and $text -notmatch '\.ArgumentList\.' -and $text -notmatch '\$IsWindows') "Script elevado incompatible con 5.1: $script"
}
Require ((Get-Content -LiteralPath $elevatedScripts[0] -Raw) -notmatch '[^ -]') 'SAMPLER_CONTROL.ps1 no es ASCII: no puede viajar por stdin'
# El código elevado nunca se ejecuta con -File sobre el kit (el kit es lo que se verifica por hash, no lo que se ejecuta).
foreach($file in Get-ChildItem -LiteralPath $PSScriptRoot -Filter '*.ps1'){
 Require ((Get-Content -LiteralPath $file.FullName -Raw) -notmatch '(?i)-File[^
]*SAMPLER_CONTROL') "El controlador se ejecuta con -File en $($file.Name)"
}
if(Test-Path -LiteralPath $shell){
 $parse=& $shell -NoProfile -NonInteractive -Command "`$n=0;foreach(`$f in @('$($elevatedScripts -join "','")')){`$e=`$null;`$null=[System.Management.Automation.Language.Parser]::ParseFile(`$f,[ref]`$null,[ref]`$e);`$n+=`$e.Count};`$n"
 Require ([int]$parse -eq 0) 'Los scripts elevados no se analizan en Windows PowerShell 5.1'
}
'PASS: strict UTC, games, profile hashes, redacted rights, atomic manifest, shutdown cancellation, archive links and isolated Python, controlador elevado solo con Windows PowerShell 5.1 del sistema (sin enlaces ni copias modificables), ACL por SID y scripts elevados compatibles con 5.1 y ASCII; no GPU'
