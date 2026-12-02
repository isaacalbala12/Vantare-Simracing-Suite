#requires -Version 5.1
<#
QUITA la cuenta `vantare-qa` y TODO lo que anadio crear-cuenta-qa.ps1. NO EJECUTAR sin el OK de la raiz.
En el PC, consola elevada:  powershell.exe -NoProfile -ExecutionPolicy Bypass -File quitar-cuenta-qa.ps1 [-Seco]
Deshace, en este orden y verificando cada paso: linea de clave anadida (solo si la anadio crear; si la clave ya estaba,
no se toca porque la usa isaac), derechos de denegacion del SID, valor UserList, perfil (C:\Users\vantare-qa via
Win32_UserProfile; aborta si esta cargado), la cuenta y el estado. -Seco solo lee e imprime el plan.
#>
param([switch]$Seco)
$ErrorActionPreference='Stop'
$name='vantare-qa'
$keys='C:\ProgramData\ssh\administrators_authorized_keys'
$stateDir='C:\ProgramData\VantareQA-cuenta'
function Say([string]$Text){'CUENTA-QA: '+$Text}
function Test-RightValueIsAccount([string]$Value,[string]$Sid,[string]$Name){
 # secedit exporta el NOMBRE mientras la cuenta existe y el SID (*S-...) cuando ya no: se compara por SID en los dos casos.
 $v=$Value.Trim()
 if([string]::Equals($v,"*$Sid",[StringComparison]::Ordinal) -or [string]::Equals($v,$Name,[StringComparison]::OrdinalIgnoreCase)){return $true}
 if($v.StartsWith('*')){return $false}
 try{return [string]::Equals((New-Object Security.Principal.NTAccount $v).Translate([Security.Principal.SecurityIdentifier]).Value,$Sid,[StringComparison]::Ordinal)}catch{return $false}
}
function Get-RightsWithoutAccount([string[]]$Current,[string]$Sid,[string]$Name){
 foreach($right in 'SeDenyInteractiveLogonRight','SeDenyRemoteInteractiveLogonRight'){
  $line=@($Current|Where-Object {$_ -match "^$right\s*="})[0]
  $values=if($line){@(($line -split '=',2)[1].Split(',')|ForEach-Object {$_.Trim()}|Where-Object {$_})}else{@()}
  $kept=@($values|Where-Object {-not (Test-RightValueIsAccount $_ $Sid $Name)})
  "$right = "+($kept -join ',')
 }
}
function Test-RightsHaveAccount([string[]]$Current,[string]$Sid,[string]$Name){
 foreach($right in 'SeDenyInteractiveLogonRight','SeDenyRemoteInteractiveLogonRight'){
  $line=@($Current|Where-Object {$_ -match "^$right\s*="})[0]
  if($line){foreach($v in @(($line -split '=',2)[1].Split(',')|ForEach-Object {$_.Trim()}|Where-Object {$_})){if(Test-RightValueIsAccount $v $Sid $Name){return $true}}}
 }
 $false
}
function Remove-AccountRights([string]$Dir,[string]$Sid,[string]$Name){
 $secedit="$env:SystemRoot\System32\secedit.exe"
 & $secedit /export /cfg "$Dir\antes.inf" /areas USER_RIGHTS /quiet;if($LASTEXITCODE){throw 'secedit export'}
 $lines=@(Get-RightsWithoutAccount @(Get-Content -LiteralPath "$Dir\antes.inf") $Sid $Name)
 @('[Unicode]','Unicode=yes','[Version]','signature="$CHICAGO$"','Revision=1','[Privilege Rights]')+$lines|Set-Content -LiteralPath "$Dir\nuevo.inf" -Encoding Unicode
 & $secedit /configure /db "$Dir\qa.sdb" /cfg "$Dir\nuevo.inf" /areas USER_RIGHTS /quiet;if($LASTEXITCODE){throw 'secedit configure'}
 & $secedit /export /cfg "$Dir\despues.inf" /areas USER_RIGHTS /quiet;if($LASTEXITCODE){throw 'secedit export final'}
 if(Test-RightsHaveAccount @(Get-Content -LiteralPath "$Dir\despues.inf") $Sid $Name){throw 'La cuenta sigue en algun derecho'}
}
function Remove-ServerKeyLine([string]$Path,[string]$ExactLine){
 # Solo la linea EXACTA que anadio crear: nunca por sufijo (una linea pegada a la de isaac la borraria entera).
 $lines=@(Get-Content -LiteralPath $Path)
 $marked=@($lines|Where-Object {$_ -match ' vantare-qa-servidor\s*$'})
 $shape='\A(from="100\.\d{1,3}\.\d{1,3}\.\d{1,3}" )?(ssh-ed25519|ecdsa-sha2-nistp256|ssh-rsa) [A-Za-z0-9+/=]{60,} vantare-qa-servidor\z'
 $exact=@($marked|Where-Object {if($ExactLine){$_ -ceq $ExactLine}else{$_ -cmatch $shape}})
 if($marked.Count -ne $exact.Count){throw 'Hay una linea con la marca vantare-qa-servidor que no es exactamente la que anadio crear (pegada a otra clave?): revisar a mano, no se toca nada'}
 if($exact.Count -gt 1){throw 'Hay mas de una linea con la clave de vantare-qa: revisar a mano'}
 if($exact.Count -eq 0){return $false}
 $kept=@($lines|Where-Object {$_ -cne $exact[0]})
 Set-Content -LiteralPath $Path -Value $kept -Encoding ASCII
 if(@(Get-Content -LiteralPath $Path|Where-Object {$_ -cmatch ' vantare-qa-servidor\s*$'}).Count){throw 'No se quito la clave'}
 $true
}
if(-not (New-Object Security.Principal.WindowsPrincipal ([Security.Principal.WindowsIdentity]::GetCurrent())).IsInRole((New-Object Security.Principal.SecurityIdentifier 'S-1-5-32-544'))){throw 'Hace falta el token de Administradores'}
$statePath=Join-Path $stateDir 'estado.json'
if(-not (Test-Path -LiteralPath $statePath)){throw 'Sin estado de crear-cuenta-qa.ps1: no se adivina que quitar'}
$state=Get-Content -LiteralPath $statePath -Raw|ConvertFrom-Json
$sid=[string]$state.sid
$user=Get-LocalUser -SID $sid -ErrorAction SilentlyContinue
if($user -and $user.Name -cne $name){throw 'El SID del estado no es la cuenta vantare-qa'}
$profile=Get-CimInstance Win32_UserProfile -Filter "SID='$sid'" -ErrorAction SilentlyContinue
Say ('cuenta_existe='+[bool]$user+' perfil_existe='+[bool]$profile+' clave_anadida='+$state.clave_anadida)
if($Seco){Say 'modo seco: no se cambia nada';exit 0}
if($profile -and $profile.Loaded){throw 'El perfil de vantare-qa esta cargado (sesion SSH abierta): cerrarla antes'}
# 1) clave: solo la linea marcada que anadio crear
if($state.clave_anadida){
 $exactLine=if($state.PSObject.Properties['linea_clave']){[string]$state.linea_clave}else{''}
 $null=Remove-ServerKeyLine $keys $exactLine
 Say 'clave=quitada'
}
# 2) derechos de denegacion: por SID, con la cuenta todavia presente (secedit exporta el nombre)
$tmp=Join-Path $stateDir ('secedit-'+[guid]::NewGuid().ToString('N'))
$ds=New-Object Security.AccessControl.DirectorySecurity;$ds.SetSecurityDescriptorSddlForm('O:BAG:SYD:PAI(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)')
$null=[IO.Directory]::CreateDirectory($tmp,$ds)
try{Remove-AccountRights $tmp $sid $name}finally{Remove-Item -LiteralPath $tmp -Recurse -Force -ErrorAction SilentlyContinue}
Say 'derechos=quitados'
# 3) UserList
Remove-ItemProperty -LiteralPath 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Winlogon\SpecialAccounts\UserList' -Name $name -ErrorAction SilentlyContinue
if((Get-ItemProperty -LiteralPath 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Winlogon\SpecialAccounts\UserList' -ErrorAction SilentlyContinue).PSObject.Properties[$name]){throw 'UserList sigue con vantare-qa'}
Say 'oculta_en_inicio=quitada'
# 4) perfil y cuenta
if($profile){$profile|Remove-CimInstance;if(Get-CimInstance Win32_UserProfile -Filter "SID='$sid'" -ErrorAction SilentlyContinue){throw 'El perfil sigue'}}
if($user){Remove-LocalUser -SID $sid;if(Get-LocalUser -SID $sid -ErrorAction SilentlyContinue){throw 'La cuenta sigue'}}
Say 'perfil_y_cuenta=quitados'
# 5) con la cuenta ya borrada secedit exporta el SID huerfano (*S-...): se comprueba y se quita tambien
$tmp=Join-Path $stateDir ('secedit-'+[guid]::NewGuid().ToString('N'))
$null=[IO.Directory]::CreateDirectory($tmp,$ds)
try{Remove-AccountRights $tmp $sid $name}finally{Remove-Item -LiteralPath $tmp -Recurse -Force -ErrorAction SilentlyContinue}
Say 'derechos_huerfanos=ninguno'
Remove-Item -LiteralPath $stateDir -Recurse -Force
if(Test-Path -LiteralPath $stateDir){throw 'El estado sigue'}
Say 'listo: no queda nada de vantare-qa'
