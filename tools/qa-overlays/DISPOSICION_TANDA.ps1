# Disposición de la tanda en el PC por SID (nunca por nombre: Windows en español llama «Administradores» al grupo).
# Todo lo que ejecuta o carga lo elevado vive en carpetas SOLO de administradores; el usuario de la sesión (isaac) solo lee.
# Lo crea el servidor por SSH con la cuenta administradora dedicada (vantare-qa) y lo comprueba el trabajador al arrancar.
#   S-1-5-32-544 Administradores · S-1-5-18 SYSTEM · S-1-5-80-… TrustedInstaller · S-1-3-4 OWNER RIGHTS
$script:TandaTrustedSids='S-1-5-18','S-1-5-32-544','S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464'
# SID del usuario de la sesión interactiva: cuenta local de usuario, nunca un SID bien conocido ni de servicio.
$script:TandaWorkerSidPattern='\AS-1-5-21(-\d{1,10}){4}\z'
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
# Una carpeta y TODO lo que contiene: ni enlaces ni nada modificable por quien no sea administrador.
function Assert-TandaAdminOnlyTree([string]$Path) {
 Assert-TandaAdminOnlyItem $Path
 $pending=[Collections.Generic.Stack[IO.DirectoryInfo]]::new()
 $pending.Push([IO.DirectoryInfo]::new($Path))
 while($pending.Count){
  foreach($child in $pending.Pop().EnumerateFileSystemInfos()){
   Assert-TandaAdminOnlyItem $child.FullName
   if($child -is [IO.DirectoryInfo]){$pending.Push($child)}
  }
 }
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
# Lo que comprueba el trabajador al arrancar: base, tanda, kit, salida-elevada y measurement-qa solo de administradores (el
# kit y measurement-qa enteros, sin enlaces ni propietarios ajenos: el servidor escribe y borra ahí); evidencia, qa-core y
# diagnostico escribibles por él.
function Assert-TandaWorkspace([string]$Root,[string]$Output,[string]$UserSid=[Security.Principal.WindowsIdentity]::GetCurrent().User.Value){
 $kit=[IO.Path]::GetFullPath($Root)
 $session=[IO.Path]::GetDirectoryName($kit)
 foreach($dir in @([IO.Path]::GetDirectoryName($session),$session,(Join-Path $session 'salida-elevada'))){Assert-TandaAdminOnlyItem $dir}
 Assert-TandaAdminOnlyTree $kit
 Assert-TandaAdminOnlyTree (Join-Path $session 'measurement-qa')
 foreach($dir in @($Output,(Join-Path $session 'qa-core'),(Join-Path $session 'diagnostico'))){Assert-TandaUserWritable $dir $UserSid}
}
# Propietario Administradores, DACL protegida y exactamente las ACE del SDDL pedido (nada heredado, nada extra).
function Assert-TandaProtectedLayout {
 param([string]$Path,[string]$Sddl)
 $ErrorActionPreference='Stop'
 if([IO.File]::GetAttributes($Path) -band [IO.FileAttributes]::ReparsePoint){throw "QA_LAYOUT: '$Path' es un enlace o reparse point"}
 $acl=Get-Acl -LiteralPath $Path -ErrorAction Stop
 if(-not $acl){throw "QA_LAYOUT: no se pudo leer la ACL de '$Path'"}
 if($acl.GetOwner([Security.Principal.SecurityIdentifier]).Value -cne 'S-1-5-32-544'){throw "QA_LAYOUT: '$Path' no es propiedad de Administradores"}
 if(-not $acl.AreAccessRulesProtected){throw "QA_LAYOUT: '$Path' hereda permisos del padre"}
 $want=New-Object Security.AccessControl.DirectorySecurity
 $want.SetSecurityDescriptorSddlForm($Sddl)
 $shape={param($Security) @($Security.GetAccessRules($true,$true,[Security.Principal.SecurityIdentifier])|ForEach-Object {
  '{0}|{1}|{2}|{3}|{4}|{5}' -f $_.IdentityReference.Value,[int]$_.FileSystemRights,$_.AccessControlType,[int]$_.InheritanceFlags,[int]$_.PropagationFlags,$_.IsInherited}|Sort-Object)}
 if(((& $shape $acl) -join ';') -cne ((& $shape $want) -join ';')){throw "QA_LAYOUT: la ACL de '$Path' no es la de la disposicion"}
}
# Creación ATÓMICA: el directorio nace con su descriptor (propietario BA, DACL protegida). Si existe, se falla: nunca se
# reaprovecha una carpeta que otro pudo preparar.
function New-TandaSecureDirectory {
 param([string]$Path,[string]$Sddl)
 $ErrorActionPreference='Stop'
 $info=New-Object IO.DirectoryInfo $Path
 if($info.Exists -or (Test-Path -LiteralPath $Path)){throw "QA_LAYOUT: '$Path' ya existe"}
 $security=New-Object Security.AccessControl.DirectorySecurity
 $security.SetSecurityDescriptorSddlForm($Sddl)
 if($PSVersionTable.PSVersion.Major -ge 6){[IO.FileSystemAclExtensions]::Create($info,$security)}else{$info.Create($security)}
 Assert-TandaProtectedLayout $Path $Sddl
}
# La raíz común (C:/VantareQA) la comparten todas las tandas: si no existe nace atómica; si ya existe SOLO se acepta si ya
# cumple la disposición (propietario Administradores, DACL protegida exacta). NUNCA se arregla con Set-Acl: si la creó el
# usuario, un proceso medio podría cambiarla por un junction entre la comprobación y el cambio y redirigir el cambio de dueño
# o de ACL a cualquier árbol. Si no cumple, se aborta y la raíz se recrea a mano UNA vez (borrar y dejar que TANDA la cree).
function Set-TandaSecureRoot {
 param([string]$Path,[string]$Sddl)
 $ErrorActionPreference='Stop'
 if(-not (Test-Path -LiteralPath $Path)){New-TandaSecureDirectory $Path $Sddl;return}
 $item=Get-Item -LiteralPath $Path -Force
 if(-not $item.PSIsContainer -or ($item.Attributes -band [IO.FileAttributes]::ReparsePoint)){throw "QA_LAYOUT: '$Path' no es una carpeta ordinaria"}
 try{Assert-TandaProtectedLayout $Path $Sddl}
 catch{throw "QA_LAYOUT: la raiz '$Path' ya existe y no cumple la disposicion ($($_.Exception.Message)); no se corrige: recrear a mano una sola vez (borrarla y dejar que TANDA la cree)"}
}
function Get-TandaLayoutSddl([string]$UserSid,[ValidateSet('admin','user')][string]$Kind){
 if($UserSid -cnotmatch $script:TandaWorkerSidPattern){throw 'QA_LAYOUT: SID del trabajador inválido'}
 # OW (OWNER RIGHTS) solo lectura: ni el propietario implícito escribe más de lo que da la DACL.
 if($Kind -ceq 'admin'){"O:BAG:SYD:PAI(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;0x1200a9;;;OW)(A;OICI;0x1200a9;;;$UserSid)"}
 else{"O:BAG:SYD:PAI(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;0x1301bf;;;$UserSid)"}
}
# Código remoto (lo ejecuta la sesión SSH ya elevada de vantare-qa): raíz, tanda, kit VACÍO y ya asegurado (el scp copia
# dentro de él, sin ventana entre copiar y sellar), salida-elevada, privado y las tres carpetas del trabajador.
function New-TandaRemoteLayoutCode([string]$Remote,[string]$UserSid){
 if($Remote -cnotmatch '\AC:/VantareQA/tanda-\d{8}T\d{6}Z\z'){throw 'QA_LAYOUT: ruta de tanda no autorizada'}
 $admin=Get-TandaLayoutSddl $UserSid admin
 $user=Get-TandaLayoutSddl $UserSid user
 $functions=foreach($name in 'Assert-TandaProtectedLayout','New-TandaSecureDirectory','Set-TandaSecureRoot'){
  "function $name {$((Get-Command $name -CommandType Function).ScriptBlock.ToString())}"
 }
 @"
`$ErrorActionPreference='Stop'
$($functions -join "`n")
`$identity=[Security.Principal.WindowsIdentity]::GetCurrent()
if(-not (New-Object Security.Principal.WindowsPrincipal `$identity).IsInRole([Security.Principal.SecurityIdentifier]'S-1-5-32-544')){throw 'QA_LAYOUT: la sesion SSH no tiene el token de Administradores'}
Set-TandaSecureRoot 'C:/VantareQA' '$admin'
New-TandaSecureDirectory '$Remote' '$admin'
foreach(`$name in 'kit','salida-elevada','measurement-qa'){New-TandaSecureDirectory ('$Remote/'+`$name) '$admin'}
# privado: SOLO SYSTEM y Administradores (sin lectura para el trabajador): registro y senales del controlador y la copia del archivo de evidencia.
New-TandaSecureDirectory ('$Remote/privado') 'O:BAG:SYD:PAI(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)'
foreach(`$name in 'evidence','qa-core','diagnostico'){New-TandaSecureDirectory ('$Remote/'+`$name) '$user'}
"@
}
# Tras copiar el kit (dentro de la carpeta ya asegurada): propietario Administradores en todo el árbol y comprobación
# de que nada es modificable por un no administrador ni es un enlace. Rutas literales: sin PATH.
function New-TandaSealKitCode([string]$Remote,[ValidateSet('kit','measurement-qa')][string]$Carpeta='kit'){
 if($Remote -cnotmatch '\AC:/VantareQA/tanda-\d{8}T\d{6}Z\z'){throw 'QA_LAYOUT: ruta de tanda no autorizada'}
 $functions=foreach($name in 'Assert-TandaAdminOnlyItem','Assert-TandaAdminOnlyTree'){
  "function $name {$((Get-Command $name -CommandType Function).ScriptBlock.ToString())}"
 }
 @"
`$ErrorActionPreference='Stop'
$($functions -join "`n")
`$kit='$($Remote.Replace('/','\'))\$Carpeta'
`$null=& 'C:\Windows\System32\icacls.exe' `$kit /setowner '*S-1-5-32-544' /T /C /Q
if(`$LASTEXITCODE){throw 'QA_LAYOUT: no se pudo asignar el kit a Administradores'}
Assert-TandaAdminOnlyTree `$kit
"@
}
# Preflight: consola y explorer.exe de la sesión interactiva; el SID del trabajador es el PROPIETARIO de explorer.exe
# (GetOwnerSid), nunca el de la cuenta SSH ni uno deducido de un nombre. El nombre solo se contrasta con -Usuario.
function New-TandaPreflightCode {
 @'
$ErrorActionPreference="Stop"
$u=(Get-CimInstance Win32_ComputerSystem).UserName
$p=@(Get-CimInstance Win32_Process -Filter "Name='explorer.exe'")
$s=@($p|ForEach-Object {$_.SessionId}|Sort-Object -Unique)
$o=@($p|ForEach-Object {[string](Invoke-CimMethod -InputObject $_ -MethodName GetOwnerSid).Sid}|Sort-Object -Unique)
$n=@($o|ForEach-Object {try{(New-Object Security.Principal.SecurityIdentifier $_).Translate([Security.Principal.NTAccount]).Value}catch{''}})
# Perfil del usuario de la sesion (ProfileList, por SID, nunca por nombre) y si existe su alias de pwsh (reparse point de la
# Store: 0 bytes, por usuario). vantare-qa NO ve pwsh (su PATH no lo tiene y el paquete de la Store no se lanza como otra
# cuenta); el trabajador es Limited y es isaac quien lo lanza, asi que el alias de SU perfil es aceptable aqui.
$f=@($o|ForEach-Object {try{[string](Get-ItemProperty -LiteralPath ('HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\ProfileList\'+$_) -ErrorAction Stop).ProfileImagePath}catch{''}})
$a=@($f|ForEach-Object {if($_){[IO.File]::Exists((Join-Path $_ 'AppData\Local\Microsoft\WindowsApps\pwsh.exe'))}else{$false}})
@{user=$u;sessions=$s;sids=$o;accounts=$n;profiles=$f;pwsh_alias=$a}|ConvertTo-Json -Compress
'@
}
# Ruta ABSOLUTA del pwsh con el que se registra la tarea del trabajador (Limited, de isaac): el alias del PERFIL de isaac,
# obtenido por el SID del propietario de explorer.exe. Nunca Get-Command (vantare-qa no ve pwsh y la carga entra con PATH
# saneado) ni la ruta del paquete (no se puede lanzar como otra cuenta: acceso denegado). Lo elevado sigue siendo solo
# powershell.exe 5.1 por ruta literal.
function Get-TandaWorkerPwsh($Info,[string]$Sid){
 $sids=@($Info.sids);$profiles=@($Info.profiles);$alias=@($Info.pwsh_alias)
 $index=[Array]::IndexOf($sids,$Sid)
 if($index -lt 0 -or $profiles.Count -ne $sids.Count -or $alias.Count -ne $sids.Count){throw 'QA_PWSH: el preflight no devolvió el perfil del usuario de la sesión'}
 $profile=[string]$profiles[$index]
 if($profile -cnotmatch '\AC:\\Users\\[A-Za-z0-9._-]+\z'){throw 'QA_PWSH: perfil del usuario fuera de C:\Users'}
 if($alias[$index] -isnot [bool] -or -not $alias[$index]){throw 'QA_PWSH: no existe el alias de pwsh del perfil del usuario de la sesión; instalar PowerShell 7 para ese usuario'}
 $profile+'\AppData\Local\Microsoft\WindowsApps\pwsh.exe'
}
# Código remoto que registra e inicia la tarea del trabajador (Limited, Interactive) con la ruta ABSOLUTA de pwsh.
function Assert-TandaPwshPath([string]$Pwsh){
 if($Pwsh -cnotmatch '\AC:\\Users\\[A-Za-z0-9._-]+\\AppData\\Local\\Microsoft\\WindowsApps\\pwsh\.exe\z'){throw 'QA_PWSH: ruta de pwsh del trabajador no autorizada'}
}
function New-TandaWorkerTaskCode([string]$Task,[string]$Action,[string]$Usuario,[string]$Pwsh){
 Assert-TandaPwshPath $Pwsh
 if($Task -cnotmatch '\AVantare-tanda-\d{8}T\d{6}Z\z' -or $Usuario -cnotmatch '\A[A-Za-z0-9._-]+\z' -or $Action.Contains("'")){throw 'QA_PWSH: tarea del trabajador fuera de contrato'}
@"
`$ErrorActionPreference='Stop'
`$a=New-ScheduledTaskAction -Execute '$Pwsh' -Argument '$Action'
`$p=New-ScheduledTaskPrincipal -UserId '$Usuario' -LogonType Interactive -RunLevel Limited
Register-ScheduledTask -TaskName '$Task' -Action `$a -Principal `$p|Out-Null;Start-ScheduledTask -TaskName '$Task'
"@
}
function New-TandaWorkerFinishCode([string]$Task,[string]$Action,[string]$Pwsh){
 Assert-TandaPwshPath $Pwsh
 if($Task -cnotmatch '\AVantare-tanda-\d{8}T\d{6}Z\z' -or $Action.Contains("'")){throw 'QA_PWSH: tarea del trabajador fuera de contrato'}
@"
`$a=New-ScheduledTaskAction -Execute '$Pwsh' -Argument '$Action'
Set-ScheduledTask -TaskName '$Task' -Action `$a|Out-Null;Start-ScheduledTask -TaskName '$Task'
"@
}
function Assert-TandaConsoleSession($Info,[string]$ExpectedUser){
 if(-not $Info.user -or ($Info.user -split '\\')[-1] -ine $ExpectedUser -or @($Info.sessions).Count -ne 1){throw 'Sin sesión única legítima: abortar sin copiar/lanzar/apagar'}
 $sids=@($Info.sids);$accounts=@($Info.accounts)
 if($sids.Count -ne 1 -or $accounts.Count -ne 1 -or [string]$sids[0] -cnotmatch $script:TandaWorkerSidPattern -or
    ([string]$accounts[0] -split '\\')[-1] -ine $ExpectedUser){
  throw 'Sin sesión única legítima: el propietario de explorer.exe no es el usuario esperado'
 }
 [string]$sids[0]
}
