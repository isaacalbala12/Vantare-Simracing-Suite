#requires -Version 7
# Disposición de la tanda por SID, EJECUTADA DE VERDAD en una carpeta temporal del servidor (ACL, propietario, enlaces),
# con el mismo código que el servidor manda por SSH, en pwsh 7 y en Windows PowerShell 5.1. Sin GPU, sin PC, sin tareas.
# Qué NO demuestra: que la sesión SSH de vantare-qa reciba el token elevado ni que el PC tenga el mismo Windows; eso es el
# paquete 6 (primer acceso, solo lectura).
$ErrorActionPreference='Stop'
. "$PSScriptRoot/TANDA.ps1" -SoloFunciones
function Require($Value,[string]$Message){if(-not $Value){throw $Message}}
function Test-Throws([scriptblock]$Block,[string]$Pattern){
 try{& $Block;return $false}catch{return $_.Exception.Message -like $Pattern}
}
$worker='S-1-5-21-1111111111-2222222222-3333333333-1001'
$base=Join-Path ([IO.Path]::GetTempPath()) ('vantare-disposicion-'+[guid]::NewGuid().ToString('N'))
$null=New-Item -ItemType Directory -Path $base
$shells=@{pwsh=(Join-Path $PSHOME 'pwsh.exe');ps51=(Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe')}
function Invoke-Remote([string]$Shell,[string]$Code,[string]$QaRoot){
 # Lo que hace el servidor: la ruta fija de QA se sustituye solo aquí, por una carpeta temporal.
 $code=$Code.Replace('C:/VantareQA',$QaRoot.Replace('\','/')).Replace('C:\VantareQA',$QaRoot)
 $encoded=[Convert]::ToBase64String([Text.Encoding]::Unicode.GetBytes($code))
 $out=& $Shell -NoProfile -NonInteractive -ExecutionPolicy Bypass -EncodedCommand $encoded 2>&1
 @{code=$LASTEXITCODE;out=($out -join "`n")}
}
# Raíz previa: 'ninguna' (nace atómica), 'buena' (ya cumple la disposición: se reutiliza) o 'ancha' (permisos por defecto:
# NO se arregla, se aborta; la raíz se recrea a mano una sola vez).
function New-RootCode([string]$Sddl){
 $functions=foreach($name in 'Assert-TandaProtectedLayout','New-TandaSecureDirectory'){"function $name {$((Get-Command $name -CommandType Function).ScriptBlock.ToString())}"}
 ($functions -join "`n")+"`nNew-TandaSecureDirectory 'C:/VantareQA' '$Sddl'"
}
function New-Layout([string]$Shell,[string]$Name,[ValidateSet('ninguna','buena','ancha')][string]$Root='ninguna',[switch]$AllowFailure){
 $qa=Join-Path $base $Name
 if($Root -ceq 'ancha'){$null=New-Item -ItemType Directory -Path $qa}
 if($Root -ceq 'buena'){$made=Invoke-Remote $Shell (New-RootCode (Get-TandaLayoutSddl $worker admin)) $qa;Require ($made.code -eq 0) "Raíz previa buena: $($made.out)"}
 $remote='C:/VantareQA/tanda-20261201T120000Z'
 $result=Invoke-Remote $Shell (New-TandaRemoteLayoutCode $remote $worker) $qa
 if($AllowFailure){return @{qa=$qa;session=Join-Path $qa 'tanda-20261201T120000Z';result=$result}}
 Require ($result.code -eq 0) "La disposición remota falló en $Name : $($result.out)"
 @{qa=$qa;session=Join-Path $qa 'tanda-20261201T120000Z'}
}
# --- Preflight: el SID del trabajador sale del propietario de explorer.exe y solo con una sesión y un SID ---
function New-Info($Over){$info=@{user='PC\isaac';sessions=@(1);sids=@($worker);accounts=@('PC\isaac')};foreach($k in $Over.Keys){$info[$k]=$Over[$k]};$info}
Require ((Assert-TandaConsoleSession (New-Info @{}) 'isaac') -ceq $worker) 'El SID del propietario de explorer.exe no se devolvió'
foreach($case in @(
 @{n='consola de otro usuario';o=@{user='PC\vantare-qa';accounts=@('PC\vantare-qa')}},
 @{n='sin consola';o=@{user=$null}},
 @{n='dos sesiones';o=@{sessions=@(1,2)}},
 @{n='dos SID';o=@{sids=@($worker,'S-1-5-21-1111111111-2222222222-3333333333-1002');accounts=@('PC\isaac','PC\otro')}},
 @{n='explorer de Administradores';o=@{sids=@('S-1-5-32-544');accounts=@('BUILTIN\Administrators')}},
 @{n='explorer de SYSTEM';o=@{sids=@('S-1-5-18');accounts=@('NT AUTHORITY\SYSTEM')}},
 @{n='SID con inyección SDDL';o=@{sids=@('S-1-5-21-1-2-3-4)(A;;FA;;;WD')}},
 @{n='cuenta del SID distinta de -Usuario';o=@{accounts=@('PC\vantare-qa')}},
 @{n='sin propietario';o=@{sids=@();accounts=@()}})){
 Require (Test-Throws {$null=Assert-TandaConsoleSession (New-Info $case.o) 'isaac'} 'Sin sesión única legítima*') "Preflight aceptó: $($case.n)"
}
foreach($badSid in 'S-1-5-32-544','S-1-1-0','S-1-5-18','S-1-5-21-1-2-3-4)(A;;FA;;;WD',"$worker;x",''){
 Require (Test-Throws {$null=Get-TandaLayoutSddl $badSid admin} 'QA_LAYOUT: SID del trabajador inválido') "SDDL aceptó el SID $badSid"
}
# --- Disposición real: pwsh 7 y Windows PowerShell 5.1, con raíz inexistente (atómica) o ya correcta ---
$adminSddl=Get-TandaLayoutSddl $worker admin;$userSddl=Get-TandaLayoutSddl $worker user
foreach($name in $shells.Keys){
 foreach($pre in 'ninguna','buena'){
  $layout=New-Layout $shells[$name] "$name-$pre" $pre
  $kit=Join-Path $layout.session 'kit'
  Assert-TandaProtectedLayout $layout.qa $adminSddl
  foreach($dir in @($layout.session,$kit,(Join-Path $layout.session 'salida-elevada'))){Assert-TandaProtectedLayout $dir $adminSddl}
  foreach($dir in 'evidence','qa-core','diagnostico'){Assert-TandaProtectedLayout (Join-Path $layout.session $dir) $userSddl}
  # measurement-qa es SOLO de administradores (el servidor escribe y borra ahí; isaac solo lee): si fuera del usuario podría
  # cambiarla por un mount point tras la comprobación y hacer que lo elevado escribiera o borrara en otro árbol.
  Assert-TandaProtectedLayout (Join-Path $layout.session 'measurement-qa') $adminSddl
  # privado: SOLO SYSTEM y Administradores, SIN lectura para el trabajador (registro y senales del controlador, copia del archivo de
  # evidencia): nada del trabajador puede leerla ni bloquearla.
  $privateSddl='O:BAG:SYD:PAI(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)'
  Assert-TandaProtectedLayout (Join-Path $layout.session 'privado') $privateSddl
  $privateAcl=Get-Acl -LiteralPath (Join-Path $layout.session 'privado')
  Require (@($privateAcl.GetAccessRules($true,$true,[Security.Principal.SecurityIdentifier])|Where-Object {$_.IdentityReference.Value -notin 'S-1-5-18','S-1-5-32-544'}).Count -eq 0) 'privado tiene acceso para alguien que no es SYSTEM ni Administradores'
  Assert-TandaWorkspace $kit (Join-Path $layout.session 'evidence') $worker
  # Un fichero que crea la sesión administradora dentro del kit (como el scp) hereda solo lo permitido; su propietario
  # por defecto es la cuenta (no Administradores), así que el sellado es obligatorio.
  [IO.File]::WriteAllText((Join-Path $kit 'a.txt'),'x')
  $sealed=Invoke-Remote $shells[$name] (New-TandaSealKitCode 'C:/VantareQA/tanda-20261201T120000Z') $layout.qa
  Require ($sealed.code -eq 0) "El sellado falló ($name/$pre): $($sealed.out)"
  Assert-TandaAdminOnlyTree $kit
  Assert-TandaWorkspace $kit (Join-Path $layout.session 'evidence') $worker
  # Nunca se reaprovecha una carpeta existente: ni la tanda ni sus hijas.
  $again=Invoke-Remote $shells[$name] (New-TandaRemoteLayoutCode 'C:/VantareQA/tanda-20261201T120000Z' $worker) $layout.qa
  Require ($again.code -ne 0 -and $again.out -like '*QA_LAYOUT*ya existe*') "La tanda existente se reaprovechó ($name/$pre): $($again.out)"
 }
}
# --- Raíz previa con permisos amplios (propietario isaac/Administrator, herencia): NO se corrige con Set-Acl (un proceso medio
# podría cambiarla por un junction entre la comprobación y el cambio y redirigir el Set-Acl): se aborta sin tocarla ---
foreach($name in $shells.Keys){
 $wide=New-Layout $shells[$name] "ancha-$name" 'ancha' -AllowFailure
 Require ($wide.result.code -ne 0 -and $wide.result.out -like '*QA_LAYOUT*raiz*recrear*') "Una raíz con permisos amplios no abortó en ${name}: $($wide.result.out)"
 Require (-not (Test-Path -LiteralPath $wide.session)) "Se creó la tanda sobre una raíz con permisos amplios en $name"
 $aclAfter=(Get-Acl -LiteralPath $wide.qa).Sddl
 Require ($aclAfter -cnotmatch 'S-1-5-21-1111111111' -and (Get-Acl -LiteralPath $wide.qa).AreAccessRulesProtected -eq $false) "La raíz con permisos amplios se modificó en $name"
}
# --- Mutaciones: cada permiso amplio o enlace se rechaza (cada caso sobre una disposición nueva) ---
$n=0
function New-Mutated([string]$Label,[string]$Expected,[scriptblock]$Mutate){
 $script:n++
 $layout=New-Layout $shells.pwsh "mut-$script:n"
 $kit=Join-Path $layout.session 'kit';$evidence=Join-Path $layout.session 'evidence'
 & $Mutate $layout $kit $evidence
 $result=Test-Throws {Assert-TandaWorkspace $kit $evidence $worker} $Expected
 Require $result "Permiso amplio aceptado: $Label"
}
function Grant([string]$Path,[string]$Sid,[string]$Rights){
 # Por SID con .NET (icacls no admite SID sin cuenta, como el del trabajador de prueba).
 $acl=Get-Acl -LiteralPath $Path
 $acl.AddAccessRule([Security.AccessControl.FileSystemAccessRule]::new([Security.Principal.SecurityIdentifier]$Sid,
  @{M='Modify';W='Write';F='FullControl';RX='ReadAndExecute'}[$Rights],'ContainerInherit,ObjectInherit','None','Allow'))
 Set-Acl -LiteralPath $Path -AclObject $acl
}
New-Mutated 'Authenticated Users modifica el kit' '*es modificable por*' {param($l,$k,$e) Grant $k 'S-1-5-11' 'M'}
New-Mutated 'Usuarios modifica el kit' '*es modificable por*' {param($l,$k,$e) Grant $k 'S-1-5-32-545' 'M'}
New-Mutated 'Todos escribe el kit' '*es modificable por*' {param($l,$k,$e) Grant $k 'S-1-1-0' 'W'}
New-Mutated 'Interactive controla la tanda' '*es modificable por*' {param($l,$k,$e) Grant $l.session 'S-1-5-4' 'F'}
New-Mutated 'el trabajador modifica el kit' '*es modificable por*' {param($l,$k,$e) Grant $k $worker 'M'}
New-Mutated 'el trabajador escribe salida-elevada' '*es modificable por*' {param($l,$k,$e) Grant (Join-Path $l.session 'salida-elevada') $worker 'W'}
New-Mutated 'el trabajador escribe measurement-qa' '*es modificable por*' {param($l,$k,$e) Grant (Join-Path $l.session 'measurement-qa') $worker 'W'}
New-Mutated 'measurement-qa es un enlace' '*enlace o reparse point*' {param($l,$k,$e) $m=Join-Path $l.session 'measurement-qa';Remove-Item -LiteralPath $m -Recurse -Force;$null=New-Item -ItemType Junction -Path $m -Target $base}
New-Mutated 'Todos escribe la base' '*es modificable por*' {param($l,$k,$e) Grant $l.qa 'S-1-1-0' 'M'}
New-Mutated 'propietario no administrador en el kit' '*propietario no confiable*' {param($l,$k,$e) $null=& icacls.exe $k /setowner $env:USERNAME /Q}
New-Mutated 'fichero del kit de otro propietario' '*propietario no confiable*' {param($l,$k,$e)
 $f=Join-Path $k 'x.dll';[IO.File]::WriteAllText($f,'x');$null=& icacls.exe $f /setowner $env:USERNAME /Q}
New-Mutated 'enlace dentro del kit' '*enlace o reparse point*' {param($l,$k,$e) $null=New-Item -ItemType Junction -Path (Join-Path $k 'enlace') -Target $base}
New-Mutated 'la evidencia es un enlace' '*enlace o reparse point*' {param($l,$k,$e)
 Remove-Item -LiteralPath $e -Recurse -Force;$null=New-Item -ItemType Junction -Path $e -Target $base}
New-Mutated 'el trabajador no puede escribir su evidencia' '*no es escribible por el trabajador*' {param($l,$k,$e)
 $acl=Get-Acl -LiteralPath $e;$acl.PurgeAccessRules([Security.Principal.SecurityIdentifier]$worker);Set-Acl -LiteralPath $e -AclObject $acl}
foreach($path in Get-ChildItem -LiteralPath $base -Recurse -Force -Attributes ReparsePoint -ErrorAction SilentlyContinue){$path.Delete()}
# --- Sellado: un kit con propietario ajeno solo pasa tras el código de sellado (icacls /setowner por SID, ruta fija) ---
$sealLayout=New-Layout $shells.pwsh 'sellado'
$sealKit=Join-Path $sealLayout.session 'kit'
$file=Join-Path $sealKit 'bin.dll';[IO.File]::WriteAllText($file,'x')
$null=& icacls.exe $file /setowner $env:USERNAME /Q
Require (Test-Throws {Assert-TandaAdminOnlyTree $sealKit} '*propietario no confiable*') 'El propietario ajeno pasó sin sellar'
$sealCode=New-TandaSealKitCode 'C:/VantareQA/tanda-20261201T120000Z'
Require ($sealCode -match "icacls\.exe' \`$kit /setowner '\*S-1-5-32-544'" -and $sealCode -notmatch '(?im)^\s*&\s*icacls') 'El sellado no usa icacls por ruta fija y SID'
foreach($name in $shells.Keys){
 $null=& icacls.exe $file /setowner $env:USERNAME /Q
 $sealed=Invoke-Remote $shells[$name] $sealCode $sealLayout.qa
 Require ($sealed.code -eq 0) "El sellado falló en $name : $($sealed.out)"
 Assert-TandaAdminOnlyTree $sealKit
}
# --- Atomicidad: crear sobre una carpeta existente falla y no toca su ACL; la raíz no sigue enlaces ---
$existing=Join-Path $base 'existente';$null=New-Item -ItemType Directory -Path $existing
$before=(Get-Acl -LiteralPath $existing).Sddl
Require (Test-Throws {New-TandaSecureDirectory $existing $adminSddl} 'QA_LAYOUT:*ya existe') 'New-TandaSecureDirectory aceptó una carpeta existente'
Require ((Get-Acl -LiteralPath $existing).Sddl -ceq $before) 'La creación fallida cambió la ACL existente'
$target=Join-Path $base 'destino';$null=New-Item -ItemType Directory -Path $target
$link=Join-Path $base 'raiz-enlace';$null=New-Item -ItemType Junction -Path $link -Target $target
Require (Test-Throws {Set-TandaSecureRoot $link $adminSddl} 'QA_LAYOUT:*no es una carpeta ordinaria') 'La raíz siguió un enlace'
(Get-Item -LiteralPath $link -Force).Delete()
# Una ACL con herencia o con una ACE de más no es la disposición, aunque el propietario sea Administradores.
$extra=New-Layout $shells.pwsh 'extra'
$null=& icacls.exe $extra.session /inheritance:e /Q
Require (Test-Throws {Assert-TandaProtectedLayout $extra.session $adminSddl} '*hereda permisos*') 'Una DACL no protegida pasó'
$null=& icacls.exe $extra.session /inheritance:r /Q
Grant $extra.session 'S-1-1-0' 'RX'
Require (Test-Throws {Assert-TandaProtectedLayout $extra.session $adminSddl} '*no es la de la disposicion*') 'Una ACE de más pasó'
# La disposición es por SID: la ACL que deja el código remoto es exactamente la de los SID pedidos (no hay nombres que
# traducir en un Windows en español), comprobado arriba con Assert-TandaProtectedLayout en 5.1 y 7.
Require (Test-Throws {$null=New-TandaRemoteLayoutCode 'C:/Users/isaac/tanda' $worker} 'QA_LAYOUT: ruta de tanda no autorizada') 'Ruta de tanda libre aceptada'
Require (Test-Throws {$null=New-TandaSealKitCode 'C:/VantareQA/../x'} 'QA_LAYOUT: ruta de tanda no autorizada') 'Ruta de sellado libre aceptada'
# El trabajador (visual y medición) comprueba la disposición antes de nada: fuera de C:/VantareQA/tanda-*/kit no arranca.
$visual=@(& $shells.pwsh -NoProfile -NonInteractive -File "$PSScriptRoot/TANDA.ps1" -Modo Trabajador -SoloVisual -Kit $base -Salida (Join-Path $base 'e') 2>&1)
Require ($LASTEXITCODE -ne 0 -and ($visual -join ' ') -like '*QA_WORKSPACE: raíz del trabajador visual fuera de QA*') "El trabajador visual no exige la disposición: $($visual -join ' ')"
# El trabajador de MEDICIÓN comprueba la disposición ANTES de leer ninguna licencia (comportamiento, no texto del código).
function Assert-TandaLicensePath {param($Path)}
function Assert-TandaWorkspace {param($Root,$Output,$UserSid) throw 'WORKSPACE_COMPROBADO'}
$script:Salida='C:/VantareQA/tanda-20261201T120000Z/evidence'
Require (Test-Throws {$null=Read-TandaWorkerLicense 'C:/VantareQA/tanda-20261201T120000Z/kit'} 'WORKSPACE_COMPROBADO') 'El trabajador de medición no comprueba la disposición antes de leer la licencia'
# --- Limpieza: lo ELEVADO solo borra en measurement-qa (solo administradores) y NUNCA recorre qa-core (la escribe el usuario);
# el TRABAJADOR limpia su qa-core y rechaza enlaces. Un mount point en qa-core no hace que se borre fuera. ---
$victim=Join-Path $base 'victima';$null=New-Item -ItemType Directory -Path $victim
Set-Content -LiteralPath (Join-Path $victim 'importante.txt') 'no borrar'
$clean=New-Layout $shells.pwsh 'limpieza'
foreach($name in 'credential.json','registry.txt','corpus.tar.gz'){Set-Content -LiteralPath (Join-Path $clean.session "measurement-qa\$name") 'x'}
$null=New-Item -ItemType Junction -Path (Join-Path $clean.session 'qa-core\round-x') -Target $victim
Require (Test-Throws {Clear-TandaMeasurementFiles $clean.session} '*qa-core sigue con el perfil del trabajador*') 'La limpieza elevada no avisó de qa-core ocupada'
Require (@(Get-ChildItem -LiteralPath (Join-Path $clean.session 'measurement-qa') -Force).Count -eq 0) 'La limpieza elevada no retiró las credenciales de measurement-qa'
Require (Test-Path -LiteralPath (Join-Path $victim 'importante.txt')) 'La limpieza elevada borró a través de un mount point de qa-core'
Require (Test-Throws {Clear-TandaWorkerProfiles $clean.session} '*raíz de perfiles no verificable*') 'El trabajador siguió un enlace en qa-core'
Require (Test-Path -LiteralPath (Join-Path $victim 'importante.txt')) 'El trabajador borró a través de un enlace'
(Get-Item -LiteralPath (Join-Path $clean.session 'qa-core\round-x') -Force).Delete()
$null=New-Item -ItemType Directory -Path (Join-Path $clean.session 'qa-core\round-y');Set-Content -LiteralPath (Join-Path $clean.session 'qa-core\round-y\binding.dpapi') 'x'
Clear-TandaWorkerProfiles $clean.session
Require (@(Get-ChildItem -LiteralPath (Join-Path $clean.session 'qa-core') -Force).Count -eq 0 -and (Test-Path -LiteralPath (Join-Path $clean.session 'qa-core'))) 'El trabajador no limpió su perfil o borró la carpeta de la disposición'
Clear-TandaMeasurementFiles $clean.session
$m=Join-Path $clean.session 'measurement-qa';Remove-Item -LiteralPath $m -Recurse -Force;$null=New-Item -ItemType Junction -Path $m -Target $victim
Require (Test-Throws {Clear-TandaMeasurementFiles $clean.session} '*enlace en sesion QA*') 'La limpieza elevada siguió un enlace en measurement-qa'
Require (Test-Path -LiteralPath (Join-Path $victim 'importante.txt')) 'La limpieza elevada borró a través de measurement-qa convertida en enlace'
(Get-Item -LiteralPath $m -Force).Delete()
Remove-Item -LiteralPath $base -Recurse -Force
'PASS: disposición por SID ejecutada en pwsh 7 y Windows PowerShell 5.1: creación atómica, propietario Administradores, DACL protegida exacta, kit sellado, permisos amplios/enlaces rechazados, raíz ancha abortada y preflight por propietario de explorer.exe; sin GPU ni PC'
