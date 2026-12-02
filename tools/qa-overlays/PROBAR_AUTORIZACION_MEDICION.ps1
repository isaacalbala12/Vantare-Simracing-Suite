#requires -Version 7
$ErrorActionPreference='Stop'
. "$PSScriptRoot/TANDA.ps1" -SoloFunciones
$now=[DateTimeOffset]'2026-11-27T01:45:00Z'
foreach($until in '', '2026-11-27T01:45:00Z', '2026-11-27T01:44:59Z', '2026-11-27T13:45:01Z', '2026-11-27T04:00:00+00:00'){
 $blocked=$false
 try{$null=Assert-TandaMeasurementDeadline $until $now}catch{$blocked=$_.Exception.Message -like 'BLOCKED_MEASUREMENT_AUTHORIZATION*'}
 if(-not $blocked){throw "Autorización inválida aceptada: $until"}
}
$approved=Assert-TandaMeasurementDeadline '2026-11-27T04:00:00Z' $now
if($approved -ne [DateTimeOffset]'2026-11-27T04:00:00Z'){throw 'Vencimiento correcto rechazado'}
foreach($mode in 'Servidor','Trabajador','Apagar'){
 $out=@(& (Join-Path $PSHOME 'pwsh.exe') -NoProfile -NonInteractive -File "$PSScriptRoot/TANDA.ps1" -Modo $mode 2>&1)
 if($LASTEXITCODE -eq 0 -or ($out -join ' ') -notlike '*BLOCKED_MEASUREMENT_AUTHORIZATION*'){throw "Modo $mode sin autorización no rechazado"}
}
if((Get-Content -LiteralPath "$PSScriptRoot/LANZAR-CITA.ps1" -Raw).Contains('MedicionAutorizadaHasta')){
 throw 'El lanzador automático intenta autorizar la medición'
}
$scratch=Join-Path ([IO.Path]::GetTempPath()) ('vantare-autorizacion-'+[guid]::NewGuid().ToString('N'))
$null=New-Item -ItemType Directory $scratch
$script:trace=[Collections.Generic.List[string]]::new()
function Test-Left([string]$Path){(Test-Path -LiteralPath $Path) -and @(Get-ChildItem -LiteralPath $Path -Force).Count -gt 0}
$script:sshTargets=[Collections.Generic.List[string]]::new()
$script:remoteCodes=[Collections.Generic.List[string]]::new()
$script:scpTargets=[Collections.Generic.List[string]]::new()
$script:workerCodes=[Collections.Generic.List[string]]::new()
$script:consoleUser='PC\isaac'
$script:layoutSeen=$false;$script:kitCopied=$false;$script:kitSealed=$false
$script:behavior='valid'
$script:pcSimulado=Join-Path $scratch 'measurement-qa'
$script:CorpusQA=Join-Path $scratch 'corpus.tar.gz'
Set-Content -LiteralPath $CorpusQA 'Replay de prueba'
$cli=Join-Path $scratch 'bin/vantare-qa-license.exe'
$null=New-Item -ItemType Directory (Split-Path $cli -Parent)
Set-Content -LiteralPath $cli 'CLI FALSO'
$cliHash=(Get-FileHash -LiteralPath $cli).Hash.ToLowerInvariant()
$script:signed=Join-Path $scratch 'credential-signed.json'
$context=@{registry=('qa-d0143296:'+('A'*43));license=@{key_id='qa-d0143296';cli_sha256=$cliHash}
 authorization=@{valid_to_utc='vigente';checked_utc='comprobado';key_id='qa-d0143296';zip_sha256='c'*64}}
function Invoke-TandaSsh {param($Target,$Code,$Seconds,$Paso)
 $script:sshTargets.Add([string]$Target)
 # Todo lo que el servidor manda al PC viaja por el arranque verificado: ASCII, sin la marca de fin y analizable por Windows PowerShell 5.1.
 $null=New-TandaSshPayload $Code;$script:remoteCodes.Add($Code)
 if($Code -like '* fingerprint*'){
  $script:trace.Add('huella')
  if($script:behavior -eq 'bad-fingerprint'){return 'incorrecta'}
  return 'a'*64
 }
 if($Code -match 'registry\.txt'){$script:trace.Add('registro');return ''}
 if($Code -like '*privado\procesos*'){$null=[scriptblock]::Create($Code);return '[]'}   # barrido de huerfanos (sin registros)
 if($Code -like '*QA_LAYOUT*'){$null=[scriptblock]::Create($Code);return ''}
 throw 'Transporte inesperado'
}
function New-TandaSignedCredential {param($Image,$Fingerprint,$ApprovedKeyId,$CliSha256)
 if($Fingerprint -cne ('a'*64) -or $CliSha256 -cne $cliHash -or $ApprovedKeyId -cne 'qa-d0143296'){
  throw 'Firma recibió datos inválidos'
 }
 $script:trace.Add('firma')
 if($script:behavior -eq 'bad-sign'){throw 'Fallo de firma simulado'}
 Set-Content -LiteralPath $script:signed '{"key_id":"qa-d0143296"}'
 $script:signed
}
function Invoke-TandaScp {param([string[]]$Arguments,[int]$Seconds=600,[string]$Paso="")
 $args=$Arguments
 if($Seconds -lt 1 -or $Seconds -gt 3600){throw 'scp sin plazo acotado'}
 $script:scpTargets.Add([string]($args|Where-Object {$_ -match '^[^@\s]+@[^:\s]+:'}|Select-Object -First 1))
 if($args -contains '-r'){
  # El kit va DENTRO de la carpeta ya asegurada (destino con barra final, hijos del kit, no la raíz) y tras crear la disposición.
  if($args[-1] -notmatch ('^'+[regex]::Escape($script:UsuarioSsh)+'@100\.83\.142\.118:C:/VantareQA/tanda-\d{8}T\d{6}Z/kit/$') -or $args -contains $scratch -or -not $script:layoutSeen){throw 'El kit no se copia dentro de la carpeta ya asegurada'}
  $script:kitCopied=$true
  $script:trace.Add('kit')
 }
 elseif($args[-2] -eq $script:signed){
  $script:trace.Add('credencial')
  if(Test-Path -LiteralPath $script:pcSimulado){Copy-Item -LiteralPath $script:signed -Destination (Join-Path $script:pcSimulado 'credential.json')}
 }
 elseif($args[-2] -eq $script:CorpusQA){
  $script:trace.Add('corpus')
  if(Test-Path -LiteralPath $script:pcSimulado){Copy-Item -LiteralPath $script:CorpusQA -Destination (Join-Path $script:pcSimulado 'corpus.tar.gz')}
 }
 elseif($args[-2] -like '*evidence.tar'){
  $script:trace.Add('evidencia')
  if($script:behavior -eq 'bad-copy'){return 1}
  Copy-Item -LiteralPath $script:fakeTar -Destination $args[-1]
 }
 else{throw 'Se intentó transferir un fichero fuera del contrato de medición'}
 return 0
}
$remote='C:/VantareQA/tanda-20261127T014500Z'
foreach($case in 'bad-fingerprint','bad-sign','valid'){
 $script:behavior=$case;$script:trace.Clear()
 $failure=$null
 try{$licenseArgs=New-TandaRemoteMeasurement $scratch $remote $context}catch{$failure=$_.Exception.Message}
 if($case -eq 'valid'){
  if($failure -or $licenseArgs -cne "$remote/measurement-qa" -or
     ($script:trace -join ',') -cne 'huella,firma,registro,credencial,corpus'){throw "Flujo de licencia incompleto: $failure"}
 }elseif(-not $failure -or $script:trace.Contains('credencial') -or $script:trace.Contains('corpus')){
  throw 'Se transfirió material tras una huella o firma inválida'
 }
 if(Test-Path -LiteralPath $script:signed){throw 'Quedó la credencial temporal del servidor'}
}
$script:behavior='valid'
$manifest=@{source_sha='a'*40;measurements=@(1..48|ForEach-Object {@{id="round-$_"}});qa_license=$context.license;
 external_corpus=@{sha256=(Get-FileHash -LiteralPath $CorpusQA).Hash.ToLowerInvariant()}}
$context.license.registry_sha256=[Convert]::ToHexString([Security.Cryptography.SHA256]::HashData([Text.Encoding]::ASCII.GetBytes($context.registry))).ToLowerInvariant()
function Assert-TandaInputs {param($Root) $manifest}
function Assert-TandaToolsSource {param($ToolsSha)}
function Assert-TandaPython {param($Path,[switch]$SyntaxOnly)}
function Assert-TandaWindow {param($From,$Until)}
# Controlador elevado: lo lanza el servidor por SSH (sin tarea Highest); el ensayo anota su arranque y su cierre.
function Assert-TandaServerAnalysis {param($Destination,$Cases,$Python,$Script,$ExpectedImages) $script:trace.Add('analisis');if($script:behavior -eq 'analisis-falla'){throw 'QA_INTEGRIDAD: el resultado.json del trabajador no coincide con el recalculado (simulado)'}}
function Assert-TandaElevatedHashes {param($Destination,$Info,$Ids) $script:trace.Add('integridad');if($script:behavior -eq 'integridad-falla'){throw 'QA_INTEGRIDAD: CSV distinto del producido por el sampler elevado (simulado)'}}
function Start-TandaServerController {param($Root,$Manifest,$Stamp) $script:trace.Add('controlador');@{process=[pscustomobject]@{HasExited=$false}}}
function Stop-TandaServerController {param($Handle,$Remote,$Destination) $script:trace.Add('controlador-fin')}
function Start-Sleep {param($Seconds)}
$now=[DateTimeOffset]::UtcNow
$format="yyyy-MM-ddTHH:mm:ss'Z'"
$script:MedicionAutorizadaHasta=$now.AddHours(1).ToString($format)
$script:NoAntesUtc=$now.AddMinutes(-10).ToString($format)
$script:LimiteUtc=$now.AddMinutes(45).ToString($format)
$script:fakeTar=Join-Path $scratch 'result.tar'
function Invoke-TandaSsh {param($Target,$Code,$Seconds,$Paso)
 $script:sshTargets.Add([string]$Target)
 # Todo lo que el servidor manda al PC viaja por el arranque verificado: ASCII, sin la marca de fin y analizable por Windows PowerShell 5.1.
 $null=New-TandaSshPayload $Code;$script:remoteCodes.Add($Code)
 # Sin apagado, cualquier ACK, -Modo Apagar o shutdown es un fallo duro del test.
 if(($script:SinApagado -or $script:SoloCadena) -and $Code -match 'copia-servidor|apagado\.json|Set-ScheduledTask|Modo Apagar|shutdown'){
  $script:trace.Add('APAGADO-PROHIBIDO');throw 'SIN_APAGADO_VIOLADO'
 }
 if($Code -like '*Win32_ComputerSystem*'){return (@{user=$script:consoleUser;sessions=@(1);sids=@('S-1-5-21-1111111111-2222222222-3333333333-1001');accounts=@($script:consoleUser);profiles=@('C:\Users\isaac');pwsh_alias=@($true)}|ConvertTo-Json -Compress)}
 if($Code -like '*privado\procesos*'){$null=[scriptblock]::Create($Code);return '[]'}   # barrido de huerfanos (sin registros)
 if($Code -like '*trabajador-error.json*'){
  $null=[scriptblock]::Create($Code)
  return '{"task_info_error":"sin tarea en D:\\VantareServer\\custodia\\qa-license-cred\\a.json","worker":{"utc":"2026-11-29T22:30:00Z","error":"MOTIVO_DEL_TRABAJADOR","stack":"at C:/VantareQA/t/measurement-qa/credential.json y D:/VantareServer/custodia/qa-license/qa-d0143296/qa-license.key"},"remote_entries":["kit"]}'
 }
 if($Code -like '* fingerprint*'){
  $script:trace.Add('huella')
  if($script:behavior -eq 'bad-fingerprint'){return 'incorrecta'}
  return 'a'*64
 }
 if($Code -like '*QA_PROFILE_CLEANUP*'){
  $null=[scriptblock]::Create($Code)
  # El ayudante TandaFs (antepuesto) nombra evidence/ en sus comentarios; lo que se comprueba es el resto del código.
  $cleanupBody=$Code.Substring($Code.LastIndexOf("`n'@`n")+4)
  if($cleanupBody -match 'evidence'){throw 'El descarte intenta borrar la evidencia original'}
  if($script:behavior -eq 'cleanup-down'){$script:trace.Add('limpieza-fallida');throw 'SSH falló; nunca apagar sin evidencia verificada'}
  if($script:behavior -eq 'limpieza-cadena-falla'){$script:trace.Add('limpieza-fallida');throw 'QA_PROFILE_CLEANUP: limpieza simulada fallida'}
  if($script:behavior -in @('active-worker','worker-finishing') -and -not $script:trace.Contains('limpieza-aplazada')){
   $script:trace.Add('limpieza-aplazada')
   throw 'QA_PROFILE_CLEANUP: trabajador propio aún activo'
  }
  Clear-TandaMeasurementFiles $scratch
  if($script:behavior -eq 'active-worker'){$script:trace.Add('limpieza-trabajador')}
  $script:trace.Add('limpiar');return ''
 }
 if($Code -like '*registry.txt*'){
  $null=New-Item -ItemType Directory $script:pcSimulado -Force
  [IO.File]::WriteAllText((Join-Path $script:pcSimulado 'registry.txt'),$context.registry)
  $script:trace.Add('registro');return ''
 }
 if($Code -like '*Unregister-ScheduledTask*'){$script:trace.Add('retirar');return ''}
 if($Code -like '*Register-ScheduledTask*' -and ($Code -like '*RunLevel Highest*' -or $Code -like '*-sampler-*')){throw 'Se registró una tarea elevada del sampler'}
 if($Code -like '*QA_TASK_FOREIGN*'){$null=[scriptblock]::Create($Code);$script:guardSeen=$true;return 'ok'}
 if($Code -like '*Register-ScheduledTask*'){
  $script:workerCodes.Add($Code)
  if(-not $script:trace.Contains('credencial') -or -not $script:trace.Contains('corpus') -or
     $Code -notlike '*-MedicionAutorizadaHasta*' -or $Code -notlike '*-SesionMedicionQA*'){throw 'Trabajador sin autorización, credencial o corpus'}
  $license=Read-TandaMeasurementFiles $scratch $script:pcSimulado $manifest
  if($license.key_id -cne 'qa-d0143296' -or $license.credential -cne (Join-Path $script:pcSimulado 'credential.json')){
   throw 'El trabajador no recibió la credencial QA transferida'
  }
  $script:trace.Add('trabajador')
  $profile=Join-Path $scratch 'qa-core/round-test'
  $null=New-Item -ItemType Directory -Path $profile -Force
  Set-Content -LiteralPath (Join-Path $profile 'binding.dpapi') 'perfil QA simulado'
  # El trabajador (no el servidor elevado) limpia su perfil QA al terminar.
  Clear-TandaWorkerProfiles $scratch
  $script:remoteEvidence=Join-Path $scratch ([guid]::NewGuid().ToString('N'))
  $null=New-Item -ItemType Directory $remoteEvidence
  $complete=$script:behavior -in @('valid','bad-copy','active-worker','worker-finishing','cleanup-down','cadena-incompleta','limpieza-cadena-falla','integridad-falla','analisis-falla')
  if($script:SoloCadena -ne ($Code -like '*-SoloCadena*')){throw 'El modo cadena no llegó igual al trabajador'}
  $state=@{scope=if($script:SoloCadena){'measurement-qa-cadena'}else{'measurement-qa'};source_sha=$manifest.source_sha;completed_without_error=$complete;
   status=if($complete){'complete'}else{'aborted'};captures=@();measurements=if($complete -and -not $script:SoloCadena){@($manifest.measurements|ForEach-Object {@{id=$_.id;status='complete'}})}else{@()}}
  if($script:SoloCadena -and $complete){
   $state.cadena=@{install_credential_binding='ok';nucleo_qa_live='ok';controlador_vivo='ok';perfil_personal_sin_cambios='ok';politica_derechos=if($script:behavior -eq 'cadena-incompleta'){'fallo'}else{'ok'}}
  }
  Write-TandaJson $state (Join-Path $remoteEvidence 'estado.json')
  Write-TandaEvidenceHashes $remoteEvidence
  & tar -cf $script:fakeTar -C $remoteEvidence .
  if($LASTEXITCODE){throw 'Falló el tar del PC simulado'}
  return ''
 }
 if($Code -like '*[[]TandaFs[]]::Exists*evidence-tar.json*'){
  if($script:behavior -in @('active-worker','cleanup-down')){throw 'Fin de ventana simulado'}
  return 'True'
 }
 if($Code -like '*CopyWithHash*evidence.tar*'){return (Get-FileHash -LiteralPath $script:fakeTar).Hash.ToLowerInvariant()}
 if($Code -like '*Remove-Item*privado*evidence.tar*'){return ''}
 if($Code -like '*salida-elevada*hashes.json*'){return '{"rounds":[]}'}
 if($Code -like '*Set-ScheduledTask*'){
  # Nada se escribe bajo evidence/: la huella de la copia verificada va como argumento de la tarea de apagado.
  if($Code -cnotmatch '-Modo Apagar [^\r\n]*-CopiaVerificada [A-Fa-f0-9]{64}\b'){throw 'Apagar sin la huella de la copia verificada'}
  if(-not $script:trace.Contains('limpiar')){throw 'ACK antes de retirar la credencial'}
  $script:trace.Add('ack');$script:trace.Add('apagar');return ''
 }
 if($Code -like '*apagado.json*'){return '{"accepted":true}'}
 if($Code -like '*QA_LAYOUT*'){
  $null=[scriptblock]::Create($Code)
  if($Code -like '*Set-TandaSecureRoot*'){$script:layoutSeen=$true;$script:kitCopied=$false}
  elseif($Code -like '*icacls.exe*'){if(-not $script:kitCopied){throw 'Sellado antes de copiar el kit'};$script:kitSealed=$true}
  else{throw 'Código QA_LAYOUT inesperado'}
  return ''
 }
 throw 'Transporte inesperado en coordinador'
}
function shutdown {$script:trace.Add('APAGADO-PROHIBIDO');throw 'shutdown invocado en el coordinador'}
# Todo aborto del coordinador deja en el servidor aborto.json con el motivo exacto; una tanda completa no.
function Assert-AbortoRegistrado([string]$Destino,$Failure,[string]$Case){
 $abort=@(Get-ChildItem -LiteralPath $Destino -Recurse -Filter 'aborto.json')
 if($Failure){
  if($abort.Count -ne 1){throw "Aborto sin aborto.json en el servidor: $Case"}
  $record=Get-Content -LiteralPath $abort[0].FullName -Raw|ConvertFrom-Json -AsHashtable
  if($record.error -cne (Protect-TandaDiagnosticText $Failure) -or -not $record.utc -or -not $record.ContainsKey('task_info_error') -or -not $record.task -or
     $record.worker.error -cne 'MOTIVO_DEL_TRABAJADOR' -or ($record.remote_entries -join ',') -cne 'kit'){throw "aborto.json incompleto en $Case"}
  if((Get-Content -LiteralPath $abort[0].FullName -Raw) -match '(?i)custodia|credential\.json|\.key\b|[0-9a-f]{64}'){throw "aborto.json con rutas de custodia, credenciales o huellas: $Case"}
 }elseif($abort.Count){throw "aborto.json en una tanda completa: $Case"}
}
$script:SoloCadena=$false
foreach($sinApagado in $false,$true){
$script:SinApagado=$sinApagado
foreach($case in 'valid','bad-fingerprint','bad-sign','bad-install','missing-binding','changed-profile','bad-copy','active-worker','worker-finishing','cleanup-down','integridad-falla','analisis-falla'){
 $script:behavior=$case;$script:trace.Clear()
 $script:DestinoServidor=Join-Path $scratch "$case-$sinApagado"
 $null=New-Item -ItemType Directory $DestinoServidor
 $failure=$null;$outcome=$null
 try{$outcome=Invoke-TandaServer $scratch $context}catch{$failure=$_.Exception.Message}
 if($script:trace.Contains('APAGADO-PROHIBIDO')){throw "Se intentó apagar en modo sin apagado ($case): $($script:trace -join ',')"}
 Assert-AbortoRegistrado $DestinoServidor $failure $case
 if($case -eq 'cleanup-down'){
  # SSH caído durante la limpieza: se conserva la causa original y se reintenta tras retirar las tareas.
  if($failure -cne 'Fin de ventana simulado' -or ($script:trace -join ',') -cne 'kit,huella,firma,registro,credencial,corpus,controlador,trabajador,controlador-fin,limpieza-fallida,retirar,limpieza-fallida'){
   throw "La limpieza fallida ocultó la causa o no se reintentó: $($script:trace -join ',') / $failure"
  }
  Clear-TandaMeasurementFiles $scratch
 }elseif($case -in @('valid','worker-finishing')){
  $expected=if($sinApagado){'kit,huella,firma,registro,credencial,corpus,controlador,trabajador,evidencia,integridad,analisis,controlador-fin,limpiar,retirar'}
   else{'kit,huella,firma,registro,credencial,corpus,controlador,trabajador,evidencia,integridad,analisis,controlador-fin,limpiar,ack,apagar,retirar'}
  if($case -eq 'worker-finishing'){$expected=$expected.Replace('controlador-fin,limpiar','controlador-fin,limpieza-aplazada,limpiar')}
  if($failure -or ($script:trace -join ',') -cne $expected){throw "Coordinación incompleta: $($script:trace -join ',') / $failure"}
  if($sinApagado -and $outcome -cne 'COMPLETADO_SIN_APAGADO'){throw "La medición sin apagado no devolvió COMPLETADO_SIN_APAGADO: $outcome"}
  if(-not $sinApagado -and $outcome){throw "La medición con apagado devolvió un resultado inesperado: $outcome"}
  $audit=Get-ChildItem -LiteralPath $DestinoServidor -Recurse -Filter 'autorizacion-medicion.json'|Get-Content -Raw|ConvertFrom-Json
  if($audit.zip_sha256 -cne $context.authorization.zip_sha256 -or $audit.key_id -cne 'qa-d0143296'){throw 'Falta auditoría de autorización'}
  # La evidencia queda copiada y verificada fichero a fichero en el servidor.
  $copied=@(Get-ChildItem -LiteralPath $DestinoServidor -Directory)
  if($copied.Count -ne 1){throw 'Falta la copia de evidencia en el servidor'}
  foreach($file in (Read-TandaJson (Join-Path $copied[0].FullName 'evidence-hashes.json'))){
   if((Get-FileHash -LiteralPath (Resolve-TandaPath $copied[0].FullName $file.path)).Hash -ine $file.sha256){throw 'Evidencia copiada sin verificar'}
  }
  if($sinApagado -eq (Test-Path -LiteralPath (Join-Path $copied[0].FullName 'apagado.json'))){throw 'apagado.json no corresponde al modo'}
 }elseif(-not $failure -or -not $script:trace.Contains('limpiar') -or $script:trace.Contains('ack') -or $script:trace.Contains('apagar')){
  throw "Aborto sin limpieza o con apagado para $case : $($script:trace -join ',') / $failure"
 }
 if((Test-Left $script:pcSimulado) -or (Test-Path -LiteralPath $script:signed) -or (Test-Left (Join-Path $scratch 'qa-core'))){throw 'Quedó material de sesión tras terminar'}
 if($case -in @('bad-copy','active-worker') -and (-not(Test-Path -LiteralPath (Join-Path $script:remoteEvidence 'estado.json')) -or -not(Test-Path -LiteralPath $script:fakeTar))){
  throw 'Se perdió evidencia del PC tras abortar'
 }
 if($case -eq 'active-worker' -and ($failure -cne 'Fin de ventana simulado' -or ($script:trace -join ',') -cnotlike '*,limpieza-aplazada,retirar,limpieza-trabajador,limpiar')){
  throw 'La limpieza ocultó el fallo original o no llegó a completarse'
 }
}
}
$script:SinApagado=$false
# Usuario SSH distinto del usuario de la sesión: SSH, scp y preflight entran con la cuenta administradora dedicada
# (vantare-qa); la sesión interactiva y la tarea Limited del trabajador siguen siendo de isaac.
if(-not $script:guardSeen){throw 'Faltó la guarda de tareas Vantare elevadas ajenas antes de crear nada'}
if(-not ($script:layoutSeen -and $script:kitCopied -and $script:kitSealed)){throw 'Faltó la disposición, la copia dentro del kit o el sellado'}
$expectedPc='vantare-qa@100.83.142.118'
$badTargets=@($script:sshTargets|Where-Object {$_ -cne $expectedPc}|Select-Object -Unique)
if($script:sshTargets.Count -lt 50 -or $badTargets.Count){throw "SSH fuera de la cuenta dedicada ($($script:sshTargets.Count) llamadas): $($badTargets -join ',')"}
$badScp=@($script:scpTargets|Where-Object {-not $_.StartsWith($expectedPc+':',[StringComparison]::Ordinal)}|Select-Object -Unique)
if($script:scpTargets.Count -lt 20 -or $badScp.Count){throw "scp fuera de la cuenta dedicada ($($script:scpTargets.Count) llamadas): $($badScp -join ',')"}
if($script:workerCodes.Count -lt 10){throw 'No se registró la tarea del trabajador'}
foreach($code in $script:workerCodes){
 if($code -notlike "*-Execute 'C:\Users\isaac\AppData\Local\Microsoft\WindowsApps\pwsh.exe'*" -or $code -like '*Get-Command*' -or $code -notlike "*-UserId 'isaac' -LogonType Interactive -RunLevel Limited*" -or $code -notlike '*-Usuario isaac *' -or $code -like '*vantare-qa*'){
  throw 'La tarea del trabajador no es Limited/Interactive de isaac con -Usuario isaac'
 }
}
# El preflight sigue exigiendo la sesión única de isaac: si la consola fuera de vantare-qa se aborta sin tocar el PC.
$script:consoleUser='PC\vantare-qa'
$script:trace.Clear();$script:sshTargets.Clear();$script:scpTargets.Clear()
$script:DestinoServidor=Join-Path $scratch 'consola-ajena';$null=New-Item -ItemType Directory $DestinoServidor
$rejected=$null;try{$null=Invoke-TandaServer $scratch $context}catch{$rejected=$_.Exception.Message}
if($rejected -cne 'Sin sesión única legítima: abortar sin copiar/lanzar/apagar' -or $script:scpTargets.Count -or $script:trace.Count){throw "La sesión de otro usuario no se rechazó antes de copiar: $rejected"}
$script:consoleUser='PC\isaac'
# Destino SSH que no es la cuenta dedicada (ni su respaldo declarado) = fuera de autorización, antes de cualquier SSH.
foreach($bad in 'isaac@100.83.142.118','vantare-qa@100.83.142.119','root@100.83.142.118','vantare-qa@100.83.142.118 -oProxyCommand=x'){
 $script:Pc=$bad;$script:sshTargets.Clear()
 $rejected=$null;try{$null=Invoke-TandaServer $scratch $context}catch{$rejected=$_.Exception.Message}
 if($rejected -cne 'Destino/usuario fuera de autorización' -or $script:sshTargets.Count){throw "Destino SSH no autorizado aceptado: $bad / $rejected"}
}
# Con isaac por SSH volverían el AutoRun de cmd de su HKCU (sshd usa cmd /c sin /d), COMPlus_* y los módulos de Documents:
# -UsuarioSsh isaac queda PROHIBIDO para todo lo que ejecuta el servidor (preflight, disposición, controlador, medición).
# El parámetro real ya no admite isaac (ValidateSet): se retira su atributo para probar también la guarda interna.
Remove-Variable -Name UsuarioSsh -Scope Script -Force
$script:UsuarioSsh='isaac';$script:Pc='isaac@100.83.142.118';$script:sshTargets.Clear()
$script:DestinoServidor=Join-Path $scratch 'respaldo';$null=New-Item -ItemType Directory $DestinoServidor
$script:behavior='valid';$script:trace.Clear()
$rejected=$null;try{$null=Invoke-TandaServer $scratch $context}catch{$rejected=$_.Exception.Message}
if($rejected -cne 'Destino/usuario fuera de autorización' -or $script:sshTargets.Count -or $script:trace.Count){throw "-UsuarioSsh isaac se aceptó para la medición: $rejected"}
$script:UsuarioSsh='vantare-qa';$script:Pc=$expectedPc
# Parámetros reales: defecto vantare-qa; la lista cerrada solo admite vantare-qa y no cambia -Usuario.
$pwshExe=Join-Path $PSHOME 'pwsh.exe'
$defaults=@(& $pwshExe -NoProfile -NonInteractive -Command ". '$PSScriptRoot/TANDA.ps1' -SoloFunciones; `$Pc; `$UsuarioSsh; `$Usuario")
if(($defaults -join '|') -cne 'vantare-qa@100.83.142.118|vantare-qa|isaac'){throw "Parámetros por defecto incorrectos: $($defaults -join '|')"}
foreach($other in 'isaac','otro'){
 $null=& $pwshExe -NoProfile -NonInteractive -Command ". '$PSScriptRoot/TANDA.ps1' -SoloFunciones -UsuarioSsh $other" 2>&1
 if($LASTEXITCODE -eq 0){throw "-UsuarioSsh $other aceptado: solo vantare-qa"}
}
# Trabajador vacío: toda la cadena hasta antes de medir, cero rondas, nunca ACK ni apagado.
$script:SoloCadena=$true
foreach($case in 'valid','bad-install','cadena-incompleta','bad-copy','limpieza-cadena-falla'){
 $script:behavior=$case;$script:trace.Clear()
 $script:DestinoServidor=Join-Path $scratch "cadena-$case"
 $null=New-Item -ItemType Directory $DestinoServidor
 $failure=$null;$outcome=$null
 try{$outcome=Invoke-TandaServer $scratch $context}catch{$failure=$_.Exception.Message}
 if($script:trace.Contains('APAGADO-PROHIBIDO') -or $script:trace.Contains('ack') -or $script:trace.Contains('apagar')){throw "La cadena intentó apagar ($case): $($script:trace -join ',')"}
 Assert-AbortoRegistrado $DestinoServidor $failure "cadena-$case"
 if($case -eq 'valid'){
  if($failure -or $outcome -cne 'COMPLETADO_CADENA_SIN_APAGADO' -or ($script:trace -join ',') -cne 'kit,huella,firma,registro,credencial,corpus,controlador,trabajador,evidencia,controlador-fin,limpiar,retirar'){
   throw "Cadena incompleta: $($script:trace -join ',') / $outcome / $failure"
  }
  $ok=Get-ChildItem -LiteralPath $DestinoServidor -Recurse -Filter 'cadena-ok.json'|Get-Content -Raw|ConvertFrom-Json -AsHashtable
  if($ok.rondas_medidas -ne 0 -or $ok.apagado -or $ok.trabajador.politica_derechos -cne 'ok' -or $ok.servidor.Count -ne 7 -or $ok.servidor.controlador_listo -cne 'ok' -or $ok.trabajador.controlador_vivo -cne 'ok' -or
     $ok.servidor.credencial_y_perfiles_retirados -cne 'ok' -or @($ok.servidor.Values|Where-Object {$_ -cne 'ok'}).Count){throw 'cadena-ok.json incompleto'}
 }elseif($case -eq 'limpieza-cadena-falla'){
  # La limpieza fallida es un aborto: nunca cadena-ok.json ni un «ok» de limpieza.
  if(-not $failure -or $outcome -or @(Get-ChildItem -LiteralPath $DestinoServidor -Recurse -Filter 'cadena-ok.json').Count -or
     ($script:trace -join ',') -cne 'kit,huella,firma,registro,credencial,corpus,controlador,trabajador,evidencia,controlador-fin,limpieza-fallida,limpieza-fallida,limpieza-fallida,retirar,limpieza-fallida'){
   throw "Una limpieza fallida dio la cadena por completada: $($script:trace -join ',') / $outcome / $failure"
  }
  Clear-TandaMeasurementFiles $scratch
 }elseif(-not $failure -or $outcome -or -not $script:trace.Contains('limpiar')){
  throw "La cadena aceptó un paso fallido o no limpió ($case): $($script:trace -join ',') / $failure"
 }
 if($case -eq 'cadena-incompleta' -and $failure -cnotlike 'Cadena QA incompleta*'){throw "Paso fallido de la cadena no detectado: $failure"}
 if((Test-Left $script:pcSimulado) -or (Test-Path -LiteralPath $script:signed) -or (Test-Left (Join-Path $scratch 'qa-core'))){throw 'La cadena dejó material de sesión'}
}
$script:SoloCadena=$false
# Todo el código remoto que generó el servidor (incluido el inline) se analiza con Windows PowerShell 5.1 real: sin sintaxis de 7.
$unique=@($script:remoteCodes|Sort-Object -Unique)
if($unique.Count -lt 15){throw "Pocos códigos remotos distintos observados: $($unique.Count)"}
$parseDir=Join-Path $scratch 'parse51';$null=New-Item -ItemType Directory $parseDir
for($i=0;$i -lt $unique.Count;$i++){[IO.File]::WriteAllText((Join-Path $parseDir "codigo-$i.ps1"),(New-TandaSshPayload $unique[$i]))}
$parsed=& (Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe') -NoProfile -NonInteractive -Command "`$n=0;foreach(`$f in Get-ChildItem -LiteralPath '$parseDir' -Filter *.ps1){`$e=`$null;`$null=[System.Management.Automation.Language.Parser]::ParseFile(`$f.FullName,[ref]`$null,[ref]`$e);`$n+=`$e.Count};`$n"
if([int]$parsed -ne 0){throw "Código remoto que Windows PowerShell 5.1 no analiza: $parsed errores"}
# Guardas: sin apagado solo en Servidor, con SoloVisual o con la autorización de medición.
$guard=@{MedicionAutorizadaHasta=$script:MedicionAutorizadaHasta;SinApagado=$true;ValidarEnlace=$true}
& "$PSScriptRoot/TANDA.ps1" -Modo Servidor @guard
foreach($mode in 'Trabajador','Apagar','Ensayo'){
 $rejected=$false
 try{& "$PSScriptRoot/TANDA.ps1" -Modo $mode @guard}catch{$rejected=$_.Exception.Message -like 'SinApagado requiere*'}
 if(-not $rejected){throw "SinApagado aceptado en modo $mode"}
}
$rejected=$false
try{& "$PSScriptRoot/TANDA.ps1" -Modo Servidor -SinApagado -ValidarEnlace}catch{$rejected=$_.Exception.Message -like 'SinApagado requiere*'}
if(-not $rejected){throw 'SinApagado aceptado en Servidor sin autorización de medición ni SoloVisual'}
# El trabajador borra su propia sesión (credencial, registro, corpus y perfiles QA) y conserva la evidencia.
function Read-TandaWorkerLicense {param($Root)
 if($script:behavior -eq 'license-fail'){throw 'QA_KEY_NOT_APPROVED: registro simulado distinto'}
 @{}
}
function Invoke-TandaWorker {param($Root,$Output,$License)
 Set-Content -LiteralPath (Join-Path $Output 'estado.json') 'evidencia del trabajador'
 if($script:behavior -eq 'worker-abort'){throw 'Fin de ventana del trabajador'}
}
foreach($case in 'worker-ok','worker-abort','license-fail'){
 $script:behavior=$case
 $session=Join-Path $scratch "trabajador-$case"
 $evidence=Join-Path $session 'evidence'
 $null=New-Item -ItemType Directory -Path (Join-Path $session 'measurement-qa'),(Join-Path $session 'qa-core/round-x'),$evidence -Force
 foreach($name in 'credential.json','registry.txt','corpus.tar.gz'){Set-Content -LiteralPath (Join-Path $session "measurement-qa/$name") 'sesión'}
 Set-Content -LiteralPath (Join-Path $session 'qa-core/round-x/binding.dpapi') 'perfil'
 $failure=$null
 try{Invoke-TandaMeasurementWorker (Join-Path $session 'kit') $evidence $session}catch{$failure=$_.Exception.Message}
 $expected=@{'worker-ok'=$null;'worker-abort'='Fin de ventana del trabajador';'license-fail'='QA_KEY_NOT_APPROVED: registro simulado distinto'}[$case]
 if($failure -cne $expected){throw "El trabajador ocultó la causa en $case : $failure"}
 # El trabajador limpia SU perfil (qa-core) y NO toca measurement-qa (solo de administradores: la limpia el servidor).
 if(Test-Left (Join-Path $session 'qa-core')){throw "El trabajador dejó su perfil QA en $case"}
 if(@(Get-ChildItem -LiteralPath (Join-Path $session 'measurement-qa') -Force).Count -ne 3){throw "El trabajador borró material de measurement-qa en $case"}
 if(-not (Test-Path -LiteralPath $evidence)){throw "El trabajador borró la evidencia en $case"}
}
# Trabajador en modo cadena con el Invoke-TandaWorker real: ninguna ronda, sampler, host ni apagado.
. "$PSScriptRoot/TANDA.ps1" -SoloFunciones
$script:SoloCadena=$true
$script:events=[Collections.Generic.List[string]]::new()
$chainRoot=Join-Path $scratch 'cadena-kit'
$null=New-Item -ItemType Directory $chainRoot
$script:CorpusQA=Join-Path $scratch 'corpus.tar.gz'
$chainManifest=@{source_sha=('a'*40);measurements=@(1..48|ForEach-Object {@{id="round-$_";state='replay'}});captures=@();
 external_corpus=@{sha256=(Get-FileHash -LiteralPath $CorpusQA).Hash.ToLowerInvariant()}}
Write-TandaJson $chainManifest (Join-Path $chainRoot 'manifiesto.json')
$script:fakeProfile=Join-Path $scratch 'perfil-personal'
$null=New-Item -ItemType Directory $fakeProfile
Set-Content -LiteralPath (Join-Path $fakeProfile 'ajustes.json') 'perfil real'
function Assert-TandaInputs {param($Root) $chainManifest}
function Assert-TandaToolsSource {param($ToolsSha)}
function Assert-TandaPython {param($Path,[switch]$SyntaxOnly)}
function Assert-TandaWindow {param($From,$Until)}
function Assert-TandaSession {param($Expected,$User) $script:events.Add('sesion')}
function Assert-TandaUnattended {$script:events.Add('actividad')}
function Invoke-TandaPython {param($Arguments,$Log,$Timeout) @{code=0;stdout='';stderr=''}}
function Get-TandaProfileRoots {@($script:fakeProfile)}
function Invoke-TandaMeasurement {$script:events.Add('MEDIDA');throw 'Se midió una ronda en modo cadena'}
function Start-TandaSampler {$script:events.Add('SAMPLER');throw 'Sampler en modo cadena'}
function Invoke-TandaShutdown {$script:events.Add('APAGADO');throw 'Apagado en modo cadena'}
function Install-TandaQaCredential {param($Image,$Credential,$Registry,$KeyId,$Directory)
 $null=New-Item -ItemType Directory -Path $Directory -Force
 $script:events.Add('install');@{VANTARE_NATIVE_DATA_ROOT=$Directory;LOCALAPPDATA=$Directory;APPDATA=$Directory}
}
function Start-TandaOwned {param($Image,$Arguments,$Log,$Environment)
 if((Split-Path $Image -Leaf) -cne 'vantare-core.exe' -or $Arguments[0] -cne '--replay' -or $Arguments[1] -cne $script:CorpusQA){throw "Proceso no permitido en la cadena: $Image"}
 $script:events.Add('nucleo');@{process=$null;log=$Log}
}
function Get-TandaLiveClock {param($Handle) $script:events.Add('live');1}
function Read-TandaPolicy {param($Root,$Pipe,$Log) $script:events.Add('politica');@{}}
function Assert-TandaControllerAlive {param($Session) $script:events.Add('controlador-vivo');@{pid=1}}
function Close-TandaOwned {param($Handle) if($Handle){$script:events.Add('cerrar')}}
foreach($case in 'ok','politica-falla'){
 $script:events.Clear()
 if($case -eq 'politica-falla'){function Read-TandaPolicy {param($Root,$Pipe,$Log) $script:events.Add('politica');throw 'Derechos reales no permiten los 19 widgets; no medir vacío'}}
 $chainOutput=Join-Path $scratch "cadena-trabajador-$case/evidence"
 $null=New-Item -ItemType Directory (Split-Path $chainOutput -Parent)
 Invoke-TandaWorker $chainRoot $chainOutput @{cli='cli';credential='cred';registry='reg';key_id='qa-d0143296'}
 $state=Read-TandaJson (Join-Path $chainOutput 'estado.json')
 if($script:events.Contains('MEDIDA') -or $script:events.Contains('SAMPLER') -or $script:events.Contains('APAGADO')){throw "La cadena midió, muestreó o apagó: $($script:events -join ',')"}
 if(@(Get-ChildItem -LiteralPath (Join-Path (Split-Path $chainOutput -Parent) 'qa-core') -Force -ErrorAction SilentlyContinue).Count){throw 'La cadena dejó el perfil QA'}
 if($case -eq 'ok'){
  if($state.status -cne 'complete' -or $state.scope -cne 'measurement-qa-cadena' -or @($state.measurements).Count -ne 0 -or
     @($state.cadena.Values|Where-Object {$_ -cne 'ok'}).Count -or ($script:events -join ',') -cne 'sesion,sesion,actividad,install,actividad,nucleo,live,politica,controlador-vivo,cerrar'){
   throw "Cadena del trabajador incompleta: $($script:events -join ',')"
  }
 }elseif($state.status -cne 'aborted' -or $state.error -cnotlike 'Derechos reales*' -or -not $script:events.Contains('cerrar')){
  throw 'La cadena no abortó cerrado con la política rechazada'
 }
}
$script:SoloCadena=$false
# Saneado: ni el error del trabajador ni el de SSH sacan custodia, claves, credenciales, huellas ni variables.
$secret='Remove-Item: D:\VantareServer\custodia\qa-license-cred\0a1b.json; D:/VantareServer/custodia/qa-license/qa-d0143296/qa-license.key; C:/VantareQA/x/measurement-qa/credential.json; '+('ab'*32)+' VANTARE_LICENSE_PUBLIC_KEYS=qa-d0143296:'+('A'*43)
try{throw $secret}catch{$secretError=$_}
$failureJson=ConvertTo-TandaWorkerFailure $secretError|ConvertTo-Json -Compress
if($failureJson -match '(?i)custodia|credential\.json|\.key\b|[0-9a-f]{64}|qa-d0143296:A'){throw "trabajador-error.json sin sanear: $failureJson"}
# El error de SSH (stderr aparte, motivo saneado) y el arranque verificado se prueban con el Invoke-TandaSsh real en PROBAR_SSH.ps1.
$hasta=[DateTimeOffset]::UtcNow.AddHours(1).ToString("yyyy-MM-ddTHH:mm:ss'Z'")
foreach($invalid in @(@{Modo='Servidor';SoloVisual=$true},@{Modo='Apagar'},@{Modo='Ensayo'},@{Modo='Servidor'})){
 $rejected=$false
 $extra=if($invalid.Modo -ceq 'Servidor' -and -not $invalid['SoloVisual']){@{}}else{@{MedicionAutorizadaHasta=$hasta}}
 try{& "$PSScriptRoot/TANDA.ps1" @invalid @extra -SoloCadena -ValidarEnlace}catch{$rejected=$_.Exception.Message -like 'SoloCadena requiere*'}
 if(-not $rejected){throw "SoloCadena aceptado fuera de la medición directa: $($invalid.Modo)"}
}
& "$PSScriptRoot/TANDA.ps1" -Modo Servidor -MedicionAutorizadaHasta $hasta -SoloCadena -ValidarEnlace
if((Get-Content -LiteralPath "$PSScriptRoot/LANZAR-CITA.ps1" -Raw).Contains('SoloCadena')){throw 'La ruta automática intenta usar el modo cadena'}
'PASS: autorización UTC, ruta automática bloqueada, coordinación con PC simulado, abortos sin ACK ni apagado y con aborto.json, medición sin apagado, cadena sin rondas ni apagado y autolimpieza del trabajador.'
