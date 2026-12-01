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
function New-Layout([string]$Shell,[string]$Name,[switch]$PreExistingRoot){
 $qa=Join-Path $base $Name
 if($PreExistingRoot){$null=New-Item -ItemType Directory -Path $qa}
 $remote='C:/VantareQA/tanda-20261201T120000Z'
 $result=Invoke-Remote $Shell (New-TandaRemoteLayoutCode $remote $worker) $qa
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
# --- Disposición real: pwsh 7 y Windows PowerShell 5.1, con raíz inexistente (atómica) y raíz previa con permisos amplios ---
$adminSddl=Get-TandaLayoutSddl $worker admin;$userSddl=Get-TandaLayoutSddl $worker user
foreach($name in $shells.Keys){
 foreach($pre in $false,$true){
  $layout=New-Layout $shells[$name] "$name-$pre" -PreExistingRoot:$pre
  $kit=Join-Path $layout.session 'kit'
  Assert-TandaProtectedLayout $layout.qa $adminSddl
  foreach($dir in @($layout.session,$kit,(Join-Path $layout.session 'salida-elevada'))){Assert-TandaProtectedLayout $dir $adminSddl}
  foreach($dir in 'evidence','qa-core','measurement-qa','diagnostico'){Assert-TandaProtectedLayout (Join-Path $layout.session $dir) $userSddl}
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
# El código remoto no depende de PATH ni de nombres de grupo.
$layoutCode=New-TandaRemoteLayoutCode 'C:/VantareQA/tanda-20261201T120000Z' $worker
Require ($layoutCode -notmatch '(?i)NTAccount|isaac|vantare-qa' -and $layoutCode -match 'S-1-5-32-544' -and $layoutCode -match [regex]::Escape($worker)) 'La disposición usa nombres en vez de SID'
Require (Test-Throws {$null=New-TandaRemoteLayoutCode 'C:/Users/isaac/tanda' $worker} 'QA_LAYOUT: ruta de tanda no autorizada') 'Ruta de tanda libre aceptada'
Require (Test-Throws {$null=New-TandaSealKitCode 'C:/VantareQA/../x'} 'QA_LAYOUT: ruta de tanda no autorizada') 'Ruta de sellado libre aceptada'
# El trabajador (visual y medición) comprueba la disposición antes de nada: fuera de C:/VantareQA/tanda-*/kit no arranca.
$visual=@(& $shells.pwsh -NoProfile -NonInteractive -File "$PSScriptRoot/TANDA.ps1" -Modo Trabajador -SoloVisual -Kit $base -Salida (Join-Path $base 'e') 2>&1)
Require ($LASTEXITCODE -ne 0 -and ($visual -join ' ') -like '*QA_WORKSPACE: raíz del trabajador visual fuera de QA*') "El trabajador visual no exige la disposición: $($visual -join ' ')"
$source=Get-Content -LiteralPath "$PSScriptRoot/TANDA.ps1" -Raw
Require ($source -match 'Assert-TandaWorkspace \$Root \$Salida' -and $source -match 'Assert-TandaWorkspace \$Kit \$Salida') 'El trabajador no llama a Assert-TandaWorkspace'
Remove-Item -LiteralPath $base -Recurse -Force
'PASS: disposición por SID ejecutada en pwsh 7 y Windows PowerShell 5.1: creación atómica, propietario Administradores, DACL protegida exacta, kit sellado, 12 permisos amplios/enlaces rechazados y preflight por propietario de explorer.exe; sin GPU ni PC'
