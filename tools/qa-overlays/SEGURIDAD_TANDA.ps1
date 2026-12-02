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
# La huella de la copia verificada llega como ARGUMENTO de la tarea de apagado que registra el servidor (canal explicito y minimo:
# el trabajador no puede cambiar los argumentos de una tarea de administradores). Antes era un fichero escrito por lo elevado dentro
# de evidence/, que es del trabajador: lo elevado no escribe ahi. NO es una barrera contra un trabajador hostil (puede apagar el PC el
# mismo): solo evita apagar POR ERROR si la copia no se verifico o no es la de esta evidencia.
function Assert-TandaShutdownEvidence([string]$Output,[string]$Verified){
 if($Verified -cnotmatch '\A[A-Fa-f0-9]{64}\z'){throw 'Falta la huella de la copia verificada; no apagar'}
 $state=Read-TandaJson (Join-Path $Output 'estado.json')
 $hash=(Get-FileHash -LiteralPath (Join-Path $Output 'evidence-hashes.json') -Algorithm SHA256).Hash
 if($hash -ine $Verified -or $state.status -ne 'complete' -or -not $state.completed_without_error){throw 'Falta copia verificada/fin correcto; no apagar'}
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
# --- Sampler: el trabajador (Limited) solo PIDE cada ronda con un fichero; lo elevado lo hace el controlador que el servidor
# lanza por SSH (CONTROLADOR_TANDA.ps1 / SAMPLER_CONTROL.ps1). No hay tarea Highest ni nada que registrar. ---
# Una ruta de ejecutable elevado no puede contener enlaces, junctions ni alias.
function Assert-TandaNoReparseChain {
 param([string]$Path)
 # IsPathFullyQualified no existe en .NET Framework (Windows PowerShell 5.1, donde se ejecuta tambien este codigo).
 if(-not $Path -or $Path -notmatch '\A[A-Za-z]:[\\/]' -or -not [IO.File]::Exists($Path)){throw 'QA_SAMPLER_EXE: el ejecutable no existe o no es una ruta absoluta'}
 for($entry=[IO.Path]::GetFullPath($Path);$entry;$entry=[IO.Path]::GetDirectoryName($entry)){
  if([IO.File]::GetAttributes($entry) -band [IO.FileAttributes]::ReparsePoint){throw 'QA_SAMPLER_EXE: enlace, alias o reparse point en la ruta del ejecutable'}
 }
}
# El ejecutable, su carpeta y la superior: solo administradores (Assert-TandaAdminOnlyItem, en DISPOSICION_TANDA.ps1).
function Assert-TandaAdminOnlyWritable {
 param([string]$Path)
 $parent=[IO.Path]::GetDirectoryName($Path)
 foreach($item in @($Path,$parent,[IO.Path]::GetDirectoryName($parent))){Assert-TandaAdminOnlyItem $item}
}
# Salida del proceso elevado de una ronda: <tanda>/salida-elevada/<id> (solo administradores; el trabajador solo lee).
function Get-TandaElevatedOutput([string]$Root,[string]$Name){Join-Path (Split-Path ([IO.Path]::GetFullPath($Root))) ('salida-elevada/'+$Name)}
# El controlador deja controlador.json en salida-elevada al estar listo. Desde el trabajador (Limited) se comprueba que
# es elevado, 5.1 y que ese PID existe con esa hora de inicio: no se puede falsificar (solo administradores escriben ahí).
function Assert-TandaControllerAlive([string]$Session){
 $file=Join-Path $Session 'salida-elevada/controlador.json'
 if(-not (Test-Path -LiteralPath $file -PathType Leaf) -or ([IO.File]::GetAttributes($file) -band [IO.FileAttributes]::ReparsePoint)){throw 'QA_CONTROLADOR: el controlador del sampler no está listo (sin controlador.json)'}
 $info=Read-TandaJson $file
 if($info['elevated'] -isnot [bool] -or -not $info['elevated'] -or $info['ps_major'] -ne 5){throw 'QA_CONTROLADOR: el controlador no es elevado con Windows PowerShell 5.1'}
 # CIM, no Get-Process: abrir el proceso elevado de OTRA cuenta daría «acceso denegado» al trabajador Limited. Esta lectura
 # se prueba de verdad en el PC en el paquete 6 (primer acceso, solo lectura).
 $process=Get-CimInstance Win32_Process -Filter ('ProcessId='+[int]$info['pid']) -Property ProcessId,CreationDate -ErrorAction SilentlyContinue
 $declared=$info['started_utc']
 $declared=if($declared -is [DateTime]){$declared.ToUniversalTime()}else{[DateTime]::Parse([string]$declared,[Globalization.CultureInfo]::InvariantCulture,[Globalization.DateTimeStyles]::AdjustToUniversal)}
 if(-not $process -or -not $process.CreationDate -or [Math]::Abs(($process.CreationDate.ToUniversalTime()-$declared).TotalSeconds) -gt 2){throw 'QA_CONTROLADOR: el controlador del sampler ya no está en ejecución'}
 @{pid=[int]$info['pid'];started_utc=$declared.ToString('o')}
}
# Pide la ronda: un fichero de <256 B con solo el id, escrito atómicamente en la carpeta de la ronda (evidence/perf/<id>).
# Segundos, PresentMon y opciones salen del manifiesto en el controlador, nunca de este fichero.
function Start-TandaSampler([string]$Root,[string]$Round,$Case){
 if($env:VANTARE_SIN_GRAFICOS -eq '1' -or $env:COMPUTERNAME -ieq 'SAPPHIREOS'){throw 'GRAPHICS_DISABLED: no iniciar sampler real en servidor'}
 if([string]$Case.id -cnotmatch '\A[a-z0-9][a-z0-9-]+\z'){throw 'SAMPLER: id de ronda fuera de contrato'}
 $out=Get-TandaElevatedOutput $Root $Case.id
 if(Test-Path -LiteralPath $out){throw 'SAMPLER: la salida elevada de la ronda ya existe'}
 $request=Join-Path $Round 'sampler-pedido.json'
 if(Test-Path -LiteralPath $request){throw 'SAMPLER: el pedido de la ronda ya existe'}
 $null=Assert-TandaControllerAlive (Split-Path ([IO.Path]::GetFullPath($Root)))
 $temporary=$request+'.tmp'
 [IO.File]::WriteAllText($temporary,(ConvertTo-Json -Compress -InputObject @{id=[string]$Case.id}),[Text.UTF8Encoding]::new($false))
 [IO.File]::Move($temporary,$request)
 @{id=$Case.id;round=$Round;out=$out;closed=$false}
}
# Lo que PUBLICA lo elevado (CAPTURA-LISTA.json, sampler-result.json) se lee con una regla unica: «existe pero esta vacio, parcial, es
# ilegible o le falta el campo» = «todavia no» ($null), NUNCA un valor por defecto: ni `[int]$null` (0 = exito) ni `$null.code`. Si tras
# el plazo del que espera sigue igual, es un FALLO.
function Read-TandaPublished([string]$Path,[string]$Field){
 try{
  if(-not (Test-Path -LiteralPath $Path -PathType Leaf)){return $null}
  $text=[IO.File]::ReadAllText($Path)
  if(-not $text.Trim()){return $null}
  # Clave repetida: ambigua (segun el analizador gana la primera o la ultima) -> nunca se acepta.
  if(([regex]::Matches($text,'"'+[regex]::Escape($Field)+'"\s*:')).Count -gt 1){return $null}
  $value=$text|ConvertFrom-Json -AsHashtable -NoEnumerate
  if($value -isnot [Collections.IDictionary] -or -not $value.Contains($Field)){return $null}
  $value
 }catch{$null}
}
function Get-TandaSamplerResult($Handle){
 $result=Read-TandaPublished (Join-Path $Handle.out 'sampler-result.json') 'code'
 if($null -eq $result){return $null}
 $code=$result['code']
 if($code -isnot [int] -and $code -isnot [long]){return $null}
 if($code -lt [int]::MinValue -or $code -gt [int]::MaxValue){return $null}   # fuera de rango: nunca se trunca ni se desborda
 $result
}
function Test-TandaSamplerFinished($Handle){
 $null -ne (Get-TandaSamplerResult $Handle)
}
function Get-TandaSamplerExitCode($Handle){
 $result=Get-TandaSamplerResult $Handle
 if($null -eq $result){throw 'SAMPLER_FAILED: sampler-result.json ausente, vacio, parcial o sin codigo numerico; no apagar'}
 [int]$result['code']
}
# CAPTURA-LISTA.json: $null mientras no este completa y legible.
function Read-TandaSamplerReady($Handle){
 $result=Read-TandaPublished (Join-Path $Handle.out 'muestreo/CAPTURA-LISTA.json') 'ready'
 if($null -eq $result){return $null}
 # `ready` ha de ser el booleano true/false: «true», 1, null o una lista no son una respuesta (todavia no); el que llama exige true.
 if($result['ready'] -isnot [bool]){return $null}
 $result
}
function Close-TandaSampler($Handle,[int]$Seconds=120){
 if(-not $Handle -or $Handle.closed){return}
 $deadline=[DateTime]::UtcNow.AddSeconds($Seconds)
 while(-not(Test-TandaSamplerFinished $Handle)){
  if([DateTime]::UtcNow -ge $deadline){throw 'SAMPLER_NOT_FINISHED: no afirmar cierre ni apagar'}
  Start-Sleep -Milliseconds 250
 }
 $Handle.closed=$true
 if((Get-TandaSamplerExitCode $Handle) -ne 0){throw 'SAMPLER_FAILED: consultar sampler-result.json; no apagar'}
}
# Copia la salida del controlador (solo administradores) a la ronda de la evidencia, también tras un aborto. La identidad
# del host ya está en la evidencia (la escribió el trabajador); la copia validada por el controlador se queda en la salida.
function Copy-TandaSamplerOutput($Handle){
 if(-not $Handle -or -not $Handle.out -or -not (Test-Path -LiteralPath $Handle.out)){return}
 foreach($item in Get-ChildItem -LiteralPath $Handle.out -Force){
  # La identidad validada por el controlador llega APARTE (root-info-controlador.json): la del trabajador (root-info.json,
  # identidad.json) la escribe él y el servidor las coteja contra esta.
  $name=if($item.Name -ceq 'root-info.json'){'root-info-controlador.json'}else{$item.Name}
  Copy-Item -LiteralPath $item.FullName -Destination (Join-Path $Handle.round $name) -Recurse -Force
 }
}
# El archivo de la evidencia lo hace el TRABAJADOR (Limited): lo elevado nunca recorre un árbol que escribe el usuario (un
# junction ahí haría que tar elevado leyera lo que no debe). Queda en diagnostico/ (fuera de evidence) con un marcador que
# solo avisa de que está listo; el servidor calcula su propio hash y lo verifica tras la copia.
$script:TandaMaxEvidenceBytes=[long]2GB
function New-TandaEvidenceArchive([string]$Output){
 $output=[IO.Path]::GetFullPath($Output)
 $diagnostico=Join-Path (Split-Path $output -Parent) 'diagnostico'
 if(-not (Test-Path -LiteralPath $diagnostico -PathType Container)){return $null}
 if(@(Get-ChildItem -LiteralPath $output -Recurse -Force -Attributes ReparsePoint -ErrorAction SilentlyContinue).Count){throw 'QA_EVIDENCIA: enlace en la evidencia; no se archiva'}
 # Tope de tamaño: el archivo se copia al disco D: del servidor. Antes de archivar se suma lo que hay.
 $bytes=[long]0;foreach($file in Get-ChildItem -LiteralPath $output -Recurse -Force -File){$bytes+=$file.Length}
 if($bytes -gt $script:TandaMaxEvidenceBytes){throw "QA_EVIDENCIA: la evidencia ocupa $bytes bytes y excede el tope de $script:TandaMaxEvidenceBytes"}
 $archive=Join-Path $diagnostico 'evidence.tar'
 $marker=Join-Path $diagnostico 'evidence-tar.json'
 if((Test-Path -LiteralPath $archive) -or (Test-Path -LiteralPath $marker)){throw 'QA_EVIDENCIA: el archivo de la evidencia ya existe'}
 $result=Invoke-TandaProcess (Join-Path $env:SystemRoot 'System32\tar.exe') @('-cf',$archive,'-C',$output,'.') (Join-Path $diagnostico 'tar') 300
 if($result.code){throw 'QA_EVIDENCIA: tar de la evidencia falló'}
 Write-TandaJson @{bytes=(Get-Item -LiteralPath $archive).Length;utc=[DateTime]::UtcNow.ToString('o')} ($marker+'.tmp')
 [IO.File]::Move($marker+'.tmp',$marker)
 $archive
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

# --- Lectura/escritura de ficheros del TRABAJADOR desde sesiones elevadas por SSH (TandaFs.cs) ---
# Test-Path, Get-Content, Get-Item, Get-FileHash, Set-Content y scp siguen enlaces simbolicos y junctions (y a traves de ellos rutas
# UNC: trafico SMB con la credencial elevada) y cada uno vuelve a resolver la ruta: el trabajador, dueno de evidence/ y
# diagnostico/, puede cambiarla entre una llamada y la siguiente. Aqui se fija la cadena desde la raiz de la sesion (solo
# administradores), sin seguir enlaces, y cada fichero se abre UNA vez.
function Get-TandaFsSource {
 foreach($candidate in @((Join-Path $PSScriptRoot 'TandaFs.cs'),(Join-Path $PSScriptRoot 'tools/qa-overlays/TandaFs.cs'))){
  if(Test-Path -LiteralPath $candidate -PathType Leaf){return ((Get-Content -LiteralPath $candidate -Raw) -replace "`r`n","`n")}
 }
 throw 'Falta TandaFs.cs'
}
function ConvertTo-TandaRemoteRoot([string]$Remote){
 if($Remote -cnotmatch '\AC:/VantareQA/tanda-\d{8}T\d{6}Z\z'){throw 'QA_RUTA: sesión remota no autorizada'}
 $Remote.Replace('/','\')
}
function New-TandaFsPrelude {
 $source=Get-TandaFsSource
 if($source -cmatch '[^\x00-\x7F]' -or $source -match "(?m)^'@"){throw 'TandaFs.cs debe ser ASCII y no contener el cierre de here-string'}
 "Add-Type -TypeDefinition @'`n$source`n'@`n"
}
function New-TandaFsRemoteCode([string]$Body){"`$ErrorActionPreference='Stop'`n"+(New-TandaFsPrelude)+$Body}
function Format-TandaRemoteLiteral([string]$Text){"'"+$Text.Replace("'","''")+"'"}
# Existe el marcador del archivo de evidencia del trabajador (diagnostico/evidence-tar.json): imprime True/False.
function New-TandaMarkerCode([string]$Root){
 New-TandaFsRemoteCode ("`$pin=[TandaFs]::OpenDirectory($(Format-TandaRemoteLiteral $Root),'diagnostico')`ntry{[TandaFs]::Exists(`$pin,'evidence-tar.json')}finally{`$pin.Dispose()}")
}
# Copia diagnostico/evidence.tar a privado\ (solo administradores, sin acceso para usuarios) desde UN handle: tamano, hash y copia
# del mismo fichero, con el tope aplicado antes y durante la copia. Imprime el SHA-256 en hex minuscula; el scp sale de la copia.
function New-TandaArchiveCopyCode([string]$Root,[long]$Cap){
 New-TandaFsRemoteCode ("`$src=[TandaFs]::OpenDirectory($(Format-TandaRemoteLiteral $Root),'diagnostico')`n`$dst=[TandaFs]::OpenAdminDirectory($(Format-TandaRemoteLiteral $Root),'privado')`ntry{[TandaFs]::CopyWithHash(`$src,'evidence.tar',`$dst,'evidence.tar',$Cap)}finally{`$src.Dispose();`$dst.Dispose()}")
}
# Lee un fichero pequeno que escribio el trabajador (imprime su texto; nada si no existe).
function New-TandaWorkerFileReadCode([string]$Root,[string]$Folder,[string]$Name,[int]$Max){
 if($Folder -cnotin 'evidence','diagnostico'){throw 'QA_RUTA: carpeta del trabajador no autorizada'}
 New-TandaFsRemoteCode ("`$pin=[TandaFs]::OpenDirectory($(Format-TandaRemoteLiteral $Root),$(Format-TandaRemoteLiteral $Folder))`ntry{`$t=[TandaFs]::ReadText(`$pin,$(Format-TandaRemoteLiteral $Name),$Max);if(`$null -ne `$t){`$t}}finally{`$pin.Dispose()}")
}
