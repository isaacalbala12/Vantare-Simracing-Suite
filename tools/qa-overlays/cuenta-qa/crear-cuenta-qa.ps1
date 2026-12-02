#requires -Version 5.1
<#
CREA la cuenta administradora DEDICADA SOLO PARA SSH `vantare-qa` en el PC de Isaac. NO EJECUTAR sin el OK de Isaac
y de la raiz. Se ejecuta EN EL PC en una consola elevada (o por la sesion SSH elevada actual de isaac):
  powershell.exe -NoProfile -ExecutionPolicy Bypass -File crear-cuenta-qa.ps1 -ClavePublica '<linea .pub del servidor>' [-DesdeIp <IP Tailscale del servidor>] [-Seco]
-Seco: solo comprobaciones de lectura e impresion del plan; no cambia nada.

Que hace (todo por SID; nunca nombres de grupo, Windows en espanol):
 1. Requisitos: token de Administradores (S-1-5-32-544); sshd en C:\WINDOWS\System32\OpenSSH; sshd_config con
    `Match Group administrators` y `AuthorizedKeysFile __PROGRAMDATA__/ssh/administrators_authorized_keys`; la cuenta no existe.
 2. Cuenta local `vantare-qa` con contrasena aleatoria de 64 bytes que NO se guarda ni se imprime (inutilizable: el acceso
    es solo por clave SSH, que sshd resuelve con S4U), sin caducidad y sin poder cambiarla.
 3. Miembro de Administradores por SID.
 4. Derechos: SeDenyInteractiveLogonRight y SeDenyRemoteInteractiveLogonRight (no entra en consola ni por Escritorio
    remoto). La red (SSH) sigue permitida.
 5. Oculta en la pantalla de inicio: HKLM\...\Winlogon\SpecialAccounts\UserList\vantare-qa = 0.
 6. Clave del servidor en C:\ProgramData\ssh\administrators_authorized_keys (opcion from="IP" si se da -DesdeIp) con ACL
    por SID: sin herencia, SYSTEM y Administradores con control total, propietario Administradores.
 7. Estado en C:\ProgramData\VantareQA-cuenta\estado.json (solo administradores) para que quitar-cuenta-qa.ps1 deshaga
    exactamente lo anadido. No imprime contrasena, SID completo ni rutas de perfil.
#>
param([Parameter(Mandatory)][string]$ClavePublica,[string]$DesdeIp,[switch]$Seco)
$ErrorActionPreference='Stop'
$name='vantare-qa'
$admins=New-Object Security.Principal.SecurityIdentifier 'S-1-5-32-544'
$keys='C:\ProgramData\ssh\administrators_authorized_keys'
$config='C:\ProgramData\ssh\sshd_config'
$stateDir='C:\ProgramData\VantareQA-cuenta'
function Say([string]$Text){'CUENTA-QA: '+$Text}
function Add-ServerKeyLine([string]$Path,[string]$Line){
 # Si el fichero no acaba en salto de linea, Add-Content pegaria la clave nueva a la ultima linea (la de isaac).
 $raw=if(Test-Path -LiteralPath $Path){[IO.File]::ReadAllText($Path)}else{''}
 $lead=if($raw.Length -and -not $raw.EndsWith("`n")){"`r`n"}else{''}
 [IO.File]::AppendAllText($Path,$lead+$Line+"`r`n",[Text.Encoding]::ASCII)
}
function New-AdminOnlyDirectory([string]$Path){
 $ds=New-Object Security.AccessControl.DirectorySecurity
 $ds.SetSecurityDescriptorSddlForm('O:BAG:SYD:PAI(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)')
 $null=[IO.Directory]::CreateDirectory($Path,$ds)
}
# 1) requisitos (lectura)
if(-not (New-Object Security.Principal.WindowsPrincipal ([Security.Principal.WindowsIdentity]::GetCurrent())).IsInRole($admins)){throw 'Hace falta el token de Administradores'}
if(-not (Test-Path -LiteralPath 'C:\WINDOWS\System32\OpenSSH\sshd.exe')){throw 'sshd no esta en C:\WINDOWS\System32\OpenSSH'}
$cfg=Get-Content -LiteralPath $config -Raw
if($cfg -notmatch '(?m)^\s*Match\s+Group\s+administrators\s*$' -or $cfg -notmatch '(?m)^\s*AuthorizedKeysFile\s+__PROGRAMDATA__/ssh/administrators_authorized_keys\s*$'){throw 'sshd_config no tiene Match Group administrators con administrators_authorized_keys'}
Say 'sshd_config=OK (Match Group administrators -> administrators_authorized_keys)'
if(Get-LocalUser -Name $name -ErrorAction SilentlyContinue){throw 'La cuenta vantare-qa ya existe: no se reutiliza'}
if($ClavePublica -notmatch '^(ssh-ed25519|ecdsa-sha2-nistp256|ssh-rsa) [A-Za-z0-9+/=]{60,} ?[^\r\n]*$'){throw 'Clave publica con formato inesperado'}
if($DesdeIp -and $DesdeIp -notmatch '^100\.\d{1,3}\.\d{1,3}\.\d{1,3}$'){throw 'DesdeIp debe ser una IP de Tailscale 100.x.y.z'}
$blob=($ClavePublica -split ' ')[1]
$existing=if(Test-Path -LiteralPath $keys){@(Get-Content -LiteralPath $keys)}else{@()}
$present=@($existing|Where-Object {$_ -match [regex]::Escape($blob)}).Count -gt 0
Say ('clave_del_servidor_ya_presente='+$present+' (si ya esta, la usan TODAS las cuentas administradoras, tambien isaac, y NO se le aplica from="IP")')
if($Seco){Say 'modo seco: no se cambia nada';Say 'plan: cuenta, Administradores por SID, denegar consola/RDP, oculta en inicio, clave y ACL, estado';exit 0}
# 2) cuenta con contrasena aleatoria inutilizable (no se guarda)
$random=New-Object byte[] 64;(New-Object Security.Cryptography.RNGCryptoServiceProvider).GetBytes($random)
$secret=New-Object Security.SecureString;foreach($c in [Convert]::ToBase64String($random).ToCharArray()){$secret.AppendChar($c)};$secret.MakeReadOnly()
[Array]::Clear($random,0,$random.Length)
$user=New-LocalUser -Name $name -Password $secret -PasswordNeverExpires -UserMayNotChangePassword -AccountNeverExpires -FullName 'Vantare QA (solo SSH)' -Description 'Solo SSH con clave del servidor; sin consola'
$secret.Dispose()
$sid=$user.SID.Value
New-AdminOnlyDirectory $stateDir
$prefix=if($DesdeIp){'from="'+$DesdeIp+'" '}else{''}
$keyLine=$prefix+(($ClavePublica -split ' ')[0..1] -join ' ')+' vantare-qa-servidor'
$state=@{sid=$sid;creada=[DateTime]::UtcNow.ToString('o');clave_anadida=$false;huella_clave=$blob.Substring(0,16);linea_clave=$keyLine}
$state|ConvertTo-Json|Set-Content -LiteralPath (Join-Path $stateDir 'estado.json') -Encoding ASCII
Say 'cuenta=creada (contrasena aleatoria descartada)'
# 3) Administradores por SID
Add-LocalGroupMember -SID $admins.Value -Member $sid
Say 'administradores=OK (S-1-5-32-544)'
# 4) derechos: denegar consola y Escritorio remoto (secedit con SIDs)
$tmp=Join-Path $stateDir ('secedit-'+[guid]::NewGuid().ToString('N'));New-AdminOnlyDirectory $tmp
try{
 & "$env:SystemRoot\System32\secedit.exe" /export /cfg "$tmp\antes.inf" /areas USER_RIGHTS /quiet;if($LASTEXITCODE){throw 'secedit export'}
 $current=Get-Content -LiteralPath "$tmp\antes.inf"
 $lines=foreach($right in 'SeDenyInteractiveLogonRight','SeDenyRemoteInteractiveLogonRight'){
  $line=@($current|Where-Object {$_ -match "^$right\s*="})[0]
  $values=if($line){@(($line -split '=',2)[1].Split(',')|ForEach-Object {$_.Trim()}|Where-Object {$_})}else{@()}
  "$right = "+((@($values)+"*$sid"|Select-Object -Unique) -join ',')
 }
 @('[Unicode]','Unicode=yes','[Version]','signature="$CHICAGO$"','Revision=1','[Privilege Rights]')+$lines|Set-Content -LiteralPath "$tmp\nuevo.inf" -Encoding Unicode
 & "$env:SystemRoot\System32\secedit.exe" /configure /db "$tmp\qa.sdb" /cfg "$tmp\nuevo.inf" /areas USER_RIGHTS /quiet;if($LASTEXITCODE){throw 'secedit configure'}
 & "$env:SystemRoot\System32\secedit.exe" /export /cfg "$tmp\despues.inf" /areas USER_RIGHTS /quiet;if($LASTEXITCODE){throw 'secedit export final'}
 foreach($right in 'SeDenyInteractiveLogonRight','SeDenyRemoteInteractiveLogonRight'){
  if(-not (@(Get-Content -LiteralPath "$tmp\despues.inf")|Where-Object {$_ -match "^$right\s*=(.*,)?\s*(\*$([regex]::Escape($sid))|$name)\s*(,|$)"})){throw "derecho $right sin aplicar"}
 }
}finally{Remove-Item -LiteralPath $tmp -Recurse -Force -ErrorAction SilentlyContinue}
Say 'derechos=OK (sin consola ni Escritorio remoto)'
# 5) oculta en la pantalla de inicio de sesion
$list='HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Winlogon\SpecialAccounts\UserList'
if(-not (Test-Path -LiteralPath $list)){$null=New-Item -Path $list -Force}
$null=New-ItemProperty -LiteralPath $list -Name $name -Value 0 -PropertyType DWord -Force
Say 'oculta_en_inicio=OK'
# 6) clave del servidor y ACL del fichero por SID
if(-not $present){
 Add-ServerKeyLine $keys $keyLine
 $state.clave_anadida=$true;$state|ConvertTo-Json|Set-Content -LiteralPath (Join-Path $stateDir 'estado.json') -Encoding ASCII
}
& "$env:SystemRoot\System32\icacls.exe" $keys /inheritance:r /grant '*S-1-5-18:F' '*S-1-5-32-544:F' /Q|Out-Null;if($LASTEXITCODE){throw 'icacls claves'}
& "$env:SystemRoot\System32\icacls.exe" $keys /setowner '*S-1-5-32-544' /Q|Out-Null;if($LASTEXITCODE){throw 'icacls propietario claves'}
$acl=Get-Acl -LiteralPath $keys
foreach($r in $acl.GetAccessRules($true,$true,[Security.Principal.SecurityIdentifier])){if($r.AccessControlType -eq 'Allow' -and $r.IdentityReference.Value -notin 'S-1-5-18','S-1-5-32-544'){throw 'ACL de administrators_authorized_keys con otra identidad'}}
Say ('clave=OK (anadida='+$state.clave_anadida+'; ACL solo SYSTEM y Administradores)')
Say 'listo: el perfil C:\Users\vantare-qa se crea en el primer acceso SSH; comprobar despues con whoami /groups (nivel alto)'
