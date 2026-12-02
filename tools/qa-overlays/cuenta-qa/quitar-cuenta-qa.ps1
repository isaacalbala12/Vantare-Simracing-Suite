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
 $kept=@(Get-Content -LiteralPath $keys|Where-Object {$_ -notmatch ' vantare-qa-servidor$'})
 Set-Content -LiteralPath $keys -Value $kept -Encoding ASCII
 if(@(Get-Content -LiteralPath $keys|Where-Object {$_ -match ' vantare-qa-servidor$'}).Count){throw 'No se quito la clave'}
 Say 'clave=quitada'
}
# 2) derechos de denegacion del SID
$tmp=Join-Path $stateDir ('secedit-'+[guid]::NewGuid().ToString('N'))
$ds=New-Object Security.AccessControl.DirectorySecurity;$ds.SetSecurityDescriptorSddlForm('O:BAG:SYD:PAI(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)')
$null=[IO.Directory]::CreateDirectory($tmp,$ds)
try{
 & "$env:SystemRoot\System32\secedit.exe" /export /cfg "$tmp\antes.inf" /areas USER_RIGHTS /quiet;if($LASTEXITCODE){throw 'secedit export'}
 $current=Get-Content -LiteralPath "$tmp\antes.inf"
 $lines=foreach($right in 'SeDenyInteractiveLogonRight','SeDenyRemoteInteractiveLogonRight'){
  $line=@($current|Where-Object {$_ -match "^$right\s*="})[0]
  $values=if($line){@(($line -split '=',2)[1].Split(',')|ForEach-Object {$_.Trim()}|Where-Object {$_ -and $_ -cne "*$sid"})}else{@()}
  "$right = "+($values -join ',')
 }
 @('[Unicode]','Unicode=yes','[Version]','signature="$CHICAGO$"','Revision=1','[Privilege Rights]')+$lines|Set-Content -LiteralPath "$tmp\nuevo.inf" -Encoding Unicode
 & "$env:SystemRoot\System32\secedit.exe" /configure /db "$tmp\qa.sdb" /cfg "$tmp\nuevo.inf" /areas USER_RIGHTS /quiet;if($LASTEXITCODE){throw 'secedit configure'}
 & "$env:SystemRoot\System32\secedit.exe" /export /cfg "$tmp\despues.inf" /areas USER_RIGHTS /quiet
 if(@(Get-Content -LiteralPath "$tmp\despues.inf"|Where-Object {$_ -match [regex]::Escape("*$sid")}).Count){throw 'El SID sigue en algun derecho'}
}finally{Remove-Item -LiteralPath $tmp -Recurse -Force -ErrorAction SilentlyContinue}
Say 'derechos=quitados'
# 3) UserList
Remove-ItemProperty -LiteralPath 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Winlogon\SpecialAccounts\UserList' -Name $name -ErrorAction SilentlyContinue
if((Get-ItemProperty -LiteralPath 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Winlogon\SpecialAccounts\UserList' -ErrorAction SilentlyContinue).PSObject.Properties[$name]){throw 'UserList sigue con vantare-qa'}
Say 'oculta_en_inicio=quitada'
# 4) perfil y cuenta
if($profile){$profile|Remove-CimInstance;if(Get-CimInstance Win32_UserProfile -Filter "SID='$sid'" -ErrorAction SilentlyContinue){throw 'El perfil sigue'}}
if($user){Remove-LocalUser -SID $sid;if(Get-LocalUser -SID $sid -ErrorAction SilentlyContinue){throw 'La cuenta sigue'}}
Say 'perfil_y_cuenta=quitados'
Remove-Item -LiteralPath $stateDir -Recurse -Force
if(Test-Path -LiteralPath $stateDir){throw 'El estado sigue'}
Say 'listo: no queda nada de vantare-qa'
