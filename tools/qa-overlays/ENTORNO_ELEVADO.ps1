# ENTORNO_ELEVADO.ps1 -- preambulo comun de TODO lo que el servidor ejecuta elevado por SSH (ISA-2365). Solo ASCII y
# compatible con Windows PowerShell 5.1: viaja por stdin delante del codigo (controlador del sampler y cada comando).
# Por que: sshd crea la sesion con el perfil del usuario; si algo del entorno llega al CLR (COR_*, COMPLUS_*...) se carga
# una DLL antes de la primera linea. La linea de comandos ya entro por cmd.exe con literales y la lista cerrada vaciada;
# aqui se vuelve a fijar lo que powershell.exe 5.1 cambia al arrancar y se COMPRUEBA, sin confiar en que cmd lo hiciera.
# (No se fija ErrorActionPreference: cada comando remoto decide el suyo; Stop volveria fatal el stderr de un comando nativo.)
# powershell.exe 5.1 anade .CPL a PATHEXT y Documents del usuario a PSModulePath al arrancar: se fijan ANTES de cualquier
# autocarga de modulos.
$fixed=[ordered]@{SystemRoot='C:\WINDOWS';windir='C:\WINDOWS';PATHEXT='.COM;.EXE;.BAT;.CMD';ComSpec='C:\WINDOWS\System32\cmd.exe'
 PSModulePath='C:\WINDOWS\System32\WindowsPowerShell\v1.0\Modules';PATH='C:\WINDOWS\System32;C:\WINDOWS;C:\WINDOWS\System32\WindowsPowerShell\v1.0'}
$ProgressPreference='SilentlyContinue'
$env:PSModulePath=$fixed.PSModulePath
$env:PATHEXT=$fixed.PATHEXT
function Assert-ElevatedEnvironment {
 foreach($name in $fixed.Keys){if([Environment]::GetEnvironmentVariable($name) -cne $fixed[$name]){throw "ENTORNO: $name no es el literal fijado"}}
 $risk=@([Environment]::GetEnvironmentVariables().Keys|Where-Object {$_ -match '^(COR_|CORECLR_|COMPLUS_|APPDOMAIN_MANAGER_)' -or $_ -match '^DOTNET_(STARTUP_HOOKS|ADDITIONAL_DEPS|SHARED_STORE)$'})
 if($risk.Count){throw 'ENTORNO: quedan variables con prefijo de riesgo'}
 $principal=New-Object Security.Principal.WindowsPrincipal ([Security.Principal.WindowsIdentity]::GetCurrent())
 if(-not $principal.IsInRole([Security.Principal.SecurityIdentifier]'S-1-5-32-544')){throw 'ELEVACION: la sesion SSH no tiene el token de Administradores'}
 if($PSVersionTable.PSVersion.Major -ne 5){throw 'ENTORNO: se requiere Windows PowerShell 5.1'}
}
# TEMP/TMP en una carpeta SOLO de administradores (C:\Windows\Temp lo puede escribir cualquier usuario: csc.exe, Add-Type o un
# comando nativo escribirian ahi). Nace atomica con su descriptor; si ya existe y no cumple (la creo un usuario), se aborta y un
# administrador la borra a mano. Se aplica DESPUES de verificar el hash (aqui ya se puede usar New-Object).
# Registro de procesos elevados propios (ISA-2365): <tanda>\privado\procesos\<pid>.json con el PID, la HORA DE CREACION del proceso (no basta el PID: se
# reutiliza), el SID de la cuenta y la tanda. Solo administradores y SYSTEM pueden escribir ahi (privado es suya). Lo lee el barrido de huerfanos de una tanda
# posterior: solo termina procesos que estan aqui, con el mismo PID Y la misma hora de creacion Y el mismo propietario. Nunca por nombre.
function Write-ElevatedProcessRegistration([string]$PrivateDirectory,[string]$Tanda,[string]$Kind){
 if($Tanda -cnotmatch '\Atanda-\d{8}T\d{6}Z\z' -or $Kind -cnotmatch '\A[a-z]{2,16}\z'){return}
 if(-not [IO.Directory]::Exists($PrivateDirectory)){return}
 $folder=Join-Path $PrivateDirectory 'procesos'
 $null=[IO.Directory]::CreateDirectory($folder)
 $me=[Diagnostics.Process]::GetCurrentProcess()
 $entry=[ordered]@{pid=$me.Id;started_utc=$me.StartTime.ToUniversalTime().ToString('o');sid=[Security.Principal.WindowsIdentity]::GetCurrent().User.Value;tanda=$Tanda;kind=$Kind}
 [IO.File]::WriteAllText((Join-Path $folder ([string]$me.Id+'.json')),(ConvertTo-Json -Compress -InputObject $entry))
}
# Mejor esfuerzo: que no se pueda registrar nunca impide la llamada (solo deja el proceso fuera del barrido).
function Register-ElevatedProcess([string]$Tanda,[string]$Kind,[string]$Base='C:\VantareQA'){
 if($Tanda -cnotmatch '\Atanda-\d{8}T\d{6}Z\z'){return}
 try{Write-ElevatedProcessRegistration (Join-Path (Join-Path $Base $Tanda) 'privado') $Tanda $Kind}catch{}
}
function Initialize-ElevatedTemp {
 $path='C:\WINDOWS\Temp\vantare-qa-ssh'
 $sddl='O:BAG:SYD:PAI(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)'
 $security=New-Object Security.AccessControl.DirectorySecurity
 $security.SetSecurityDescriptorSddlForm($sddl)
 $info=New-Object IO.DirectoryInfo $path
 if(-not $info.Exists){$info.Create($security)}
 if([IO.File]::GetAttributes($path) -band [IO.FileAttributes]::ReparsePoint){throw 'ENTORNO: TEMP elevado es un enlace'}
 $acl=Get-Acl -LiteralPath $path
 $rules=@($acl.GetAccessRules($true,$true,[Security.Principal.SecurityIdentifier])|ForEach-Object {$_.IdentityReference.Value+'|'+[int]$_.FileSystemRights+'|'+$_.AccessControlType})
 if($acl.GetOwner([Security.Principal.SecurityIdentifier]).Value -cne 'S-1-5-32-544' -or -not $acl.AreAccessRulesProtected -or
    (($rules|Sort-Object) -join ';') -cne ((@('S-1-5-18|2032127|Allow','S-1-5-32-544|2032127|Allow')|Sort-Object) -join ';')){
  throw 'ENTORNO: C:\Windows\Temp\vantare-qa-ssh existe y no es solo de administradores; borrarla a mano'
 }
 $env:TEMP=$path;$env:TMP=$path
}
