#requires -Version 7
# Entrada única del operador. Importar funciones es inerte; nunca crea dispositivos.
[CmdletBinding()]
param(
 [ValidateSet('Validar','Ensayo','VerificarCustodiaQA','FirmarCredencialQA','Servidor','Trabajador','Apagar')][string]$Modo='Validar',
 [string]$Kit=$PSScriptRoot,
 [string]$PythonExe='',
 [string]$Pc='',
 [ValidateSet('vantare-qa')][string]$UsuarioSsh='vantare-qa',
 [string]$Usuario='isaac',
 [int]$Sesion=-1,
 [string]$NoAntesUtc='',
 [string]$LimiteUtc='',
 [string]$Salida='',
 [string]$DestinoServidor='D:/VantareServer/evidence/overlays-rune',
 [string]$ZipQA='',
 [string]$ZipSha256QA='',
 [string]$ReciboPaqueteQA='',
 [string]$CorpusQA='',
 [string]$KeyIdQA='',
 [string]$FingerprintQA='',
 [string]$CliSha256QA='',
 [string]$MedicionAutorizadaHasta='',
 [string]$SesionMedicionQA='',
 [string]$EnsayoMedicionQA='',
 [string]$PythonServidorQA='',
 [string]$RepoEnsayo='C:/VantareServer/Vantare-Overlays',
 [string[]]$LogsQA=@(),
 [switch]$SoloVisual,
 [switch]$SinApagado,
 [switch]$SoloCadena,
 [switch]$CitaProgramada,
 [switch]$ValidarEnlace,
 [string]$CopiaVerificada='',
 [switch]$SoloFunciones
)
$ErrorActionPreference='Stop'
Set-StrictMode -Version Latest
# Errores en texto plano, sin ANSI ni CLIXML, aunque el padre redirija stderr (aborto del 29-nov sin motivo legible).
$ErrorView='NormalView'
if($PSStyle){$PSStyle.OutputRendering='PlainText'}
# SSH/scp entran con la cuenta administradora dedicada (-UsuarioSsh, solo SSH). isaac NO es destino SSH de TANDA: su HKCU/perfil lo escribe un proceso medio. -Usuario es OTRA
# cosa: el usuario de la sesión interactiva del PC y el principal Limited del trabajador.
$script:TandaPcHost='100.83.142.118'
if(-not $Pc){$Pc="$UsuarioSsh@$script:TandaPcHost"}
. (Join-Path $PSScriptRoot 'DISPOSICION_TANDA.ps1')
. (Join-Path $PSScriptRoot 'SEGURIDAD_TANDA.ps1')
. (Join-Path $PSScriptRoot 'CONTROLADOR_TANDA.ps1')
. (Join-Path $PSScriptRoot 'LICENCIA_TANDA.ps1')

function Read-TandaJson([string]$Path){ Get-Content -LiteralPath $Path -Raw | ConvertFrom-Json -AsHashtable -NoEnumerate }
function Write-TandaJson($Value,[string]$Path){ConvertTo-Json -InputObject $Value -Depth 30|Set-Content -LiteralPath $Path -Encoding utf8}
function Assert-TandaMachineRegistry {
 # Solo el servidor coordinador necesita el entorno de compilación. El PC
 # verifica la política real del núcleo, que lleva el registro ya compilado.
 if(-not [Environment]::GetEnvironmentVariable('VANTARE_LICENSE_PUBLIC_KEYS','Machine')){
  throw 'BLOCKED_LICENSE_CONFIG: falta VANTARE_LICENSE_PUBLIC_KEYS en Machine; no se lanza ni apaga el PC'
 }
}
function Resolve-TandaPath([string]$Root,[string]$Relative){
 if([IO.Path]::IsPathRooted($Relative)){throw "Ruta absoluta en manifiesto: $Relative"}
 $base=[IO.Path]::GetFullPath($Root).TrimEnd([IO.Path]::DirectorySeparatorChar)+[IO.Path]::DirectorySeparatorChar
 $path=[IO.Path]::GetFullPath((Join-Path $Root $Relative))
 if(-not $path.StartsWith($base,[StringComparison]::OrdinalIgnoreCase)){throw "Ruta fuera del kit: $Relative"}
 $path
}
function Assert-TandaMeasurementDeadline([string]$Until,[DateTimeOffset]$Now){
 $styles=[Globalization.DateTimeStyles]::AssumeUniversal
 $deadline=[DateTimeOffset]::MinValue
 if($Until -cnotmatch '\A\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ\z' -or
    -not [DateTimeOffset]::TryParseExact($Until,"yyyy-MM-ddTHH:mm:ss'Z'",[Globalization.CultureInfo]::InvariantCulture,$styles,[ref]$deadline) -or
    $deadline -le $Now -or $deadline -gt $Now.AddHours(12)){
  throw 'BLOCKED_MEASUREMENT_AUTHORIZATION: se requiere vencimiento UTC futuro dentro de 12 horas'
 }
 $deadline
}
function Assert-TandaMeasurementPreset($Manifest){
 if($Manifest['scope'] -cne 'measurement-qa' -or $Manifest['measurement_preset'] -cne 'cita-48' -or
    $Manifest.captures.Count -ne 0 -or $Manifest.measurements.Count -ne 48){
  throw 'BLOCKED_MEASUREMENT_AUTHORIZATION: se requiere el kit verificado del subconjunto de 48 rondas'
 }
}
function Get-TandaMeasurementContext([string]$Root){
 $now=[DateTimeOffset]::UtcNow
 $until=Assert-TandaMeasurementDeadline $MedicionAutorizadaHasta $now
 Assert-TandaWindow $NoAntesUtc $LimiteUtc
 if([DateTimeOffset]::Parse($LimiteUtc) -gt $until){throw 'BLOCKED_MEASUREMENT_AUTHORIZATION: la tanda excede la autorización'}
 $manifest=Assert-TandaInputs $Root
 Assert-TandaMeasurementPreset $manifest
 $receipt=Assert-TandaPackageReceipt $Root $manifest $ZipQA $ReciboPaqueteQA $CorpusQA
 if($receipt.qa_license.key_id -cne $KeyIdQA){throw 'QA_KEY_NOT_APPROVED'}
 if(-not $EnsayoMedicionQA){throw 'BLOCKED_MEASUREMENT_AUTHORIZATION: falta el recibo del ensayo'}
 $dry=Read-TandaJson $EnsayoMedicionQA
 if($dry.guard_code -ne 6 -or $dry['gpui_guard_code'] -ne 1 -or $dry['gpui_guard_token'] -cne 'GRAPHICS_DISABLED' -or
    $dry.gpu_executed -isnot [bool] -or $dry.gpu_executed -or $dry.input_hashes -cne 'PASS' -or
    $dry.shutdown_executed -isnot [bool] -or $dry.shutdown_executed -or $dry.measurements -ne 48 -or $dry.zip_sha256 -cne $receipt.zip_sha256 -or
    $dry.license_key_id -cne $KeyIdQA -or $dry.package_receipt_sha256 -ine (Get-FileHash -LiteralPath $ReciboPaqueteQA).Hash){
  throw 'BLOCKED_MEASUREMENT_AUTHORIZATION: el ensayo no corresponde al ZIP autorizado'
 }
 $key=Get-TandaServerQaPrivatePath $KeyIdQA
 $public=Join-Path (Split-Path $key -Parent) 'public-registry.txt'
 Assert-TandaLicensePath $public
 $registry=[IO.File]::ReadAllText($public)
 Assert-TandaApprovedRegistry $registry $KeyIdQA
 if((Get-FileHash -LiteralPath $public -Algorithm SHA256).Hash -ine $receipt.qa_license.registry_sha256){throw 'QA_KEY_NOT_APPROVED: registro distinto del aprobado en CI'}
 $scannerPython=if($PythonServidorQA){$PythonServidorQA}else{$PythonExe}
 Assert-TandaPython $scannerPython
 # Se usa la copia del ZIP que el recibo acaba de cotejar con todo el staging.
 $scanner=Join-Path $Root 'tools/qa-overlays/preflight_privado.py'
 $null=& $scannerPython -I -B $scanner --private-key $key --kit-zip $ZipQA --kit-zip-sha256 $receipt.zip_sha256 $Root $EnsayoMedicionQA $ReciboPaqueteQA
 if($LASTEXITCODE){throw 'QA_PRIVATE_PREFLIGHT_FAILED'}
 @{
  registry=$registry;license=$receipt.qa_license
  authorization=@{valid_to_utc=$MedicionAutorizadaHasta;checked_utc=$now.ToString('o');key_id=$KeyIdQA;zip_sha256=$receipt.zip_sha256}
 }
}
function Assert-TandaPackageReceipt([string]$Root,$Manifest,[string]$Zip,[string]$ReceiptPath,[string]$Corpus){
 if(-not $Zip -or -not $ReceiptPath -or -not $Corpus){throw 'QA_PACKAGE_RECEIPT: faltan ZIP, recibo externo o corpus'}
 $base=[IO.Path]::TrimEndingDirectorySeparator([IO.Path]::GetFullPath($Root))+[IO.Path]::DirectorySeparatorChar
 foreach($path in @($Zip,$ReceiptPath,$Corpus)){
  if([IO.Path]::GetFullPath($path).StartsWith($base,[StringComparison]::OrdinalIgnoreCase)){throw 'QA_PACKAGE_RECEIPT: ZIP, recibo y corpus deben estar fuera del kit'}
 }
 $receipt=Read-TandaJson $ReceiptPath
 if($receipt.schema -ne 1 -or $receipt.source_sha -cne $Manifest.source_sha -or
    [string]$receipt.run_id -cne [string]$Manifest.ci_artifact.run_id -or $receipt.zip -cne [IO.Path]::GetFileName($Zip) -or
    $receipt.ci_receipt_sha256 -cne $Manifest.ci_artifact.receipt_sha256){
  throw 'QA_PACKAGE_RECEIPT: SHA, run o procedencia de CI distintos'
 }
 foreach($key in 'key_id','registry_sha256','core_sha256','cli_sha256'){
  if($receipt.qa_license[$key] -cne $Manifest.qa_license[$key]){throw 'QA_PACKAGE_RECEIPT: licencia distinta'}
 }
 if($receipt.external_corpus.name -cne $Manifest.external_corpus.name -or
    $receipt.external_corpus.sha256 -cne $Manifest.external_corpus.sha256){throw 'QA_PACKAGE_RECEIPT: corpus distinto'}
 foreach($check in @(
  @{path=$Zip;expected=$receipt.zip_sha256},
  @{path=(Join-Path $Root 'manifiesto.json');expected=$receipt.manifest_sha256},
  @{path=(Join-Path $Root 'ci-binarios.json');expected=$receipt.ci_receipt_sha256},
  @{path=$Corpus;expected=$receipt.external_corpus.sha256}
 )){
  if($check.expected -cnotmatch '\A[a-f0-9]{64}\z' -or (Get-FileHash -LiteralPath $check.path -Algorithm SHA256).Hash -ine $check.expected){
   throw 'QA_PACKAGE_RECEIPT: hash del ZIP, manifiesto, recibo CI o corpus distinto'
  }
 }
 $ci=Read-TandaJson (Join-Path $Root 'ci-binarios.json')
 $qa=$receipt.qa_license
 if($ci.source_sha -cne $receipt.source_sha -or [string]$ci.run_id -cne [string]$receipt.run_id -or
    $ci.license_public_keys_configured -isnot [bool] -or -not $ci.license_public_keys_configured -or
    ($ci.core_features -join ',') -cne 'paint-stats,qa-license' -or $ci.license_key_id -cne $qa.key_id -or
    $ci.license_registry_sha256 -cne $qa.registry_sha256 -or $ci.qa_license_cli_sha256 -cne $qa.cli_sha256){
  throw 'QA_PACKAGE_RECEIPT: licencia distinta del recibo CI'
 }
 foreach($pair in @(@('vantare-core.exe',$qa.core_sha256),@('vantare-qa-license.exe',$qa.cli_sha256))){
  $rows=@($ci.files|Where-Object file -ceq $pair[0])
  if($rows.Count -ne 1 -or $pair[1] -cnotmatch '\A[a-f0-9]{64}\z' -or $rows[0].sha256 -cne $pair[1] -or
     (Get-FileHash -LiteralPath (Join-Path $Root "bin/$($pair[0])") -Algorithm SHA256).Hash -ine $pair[1]){
   throw 'QA_PACKAGE_RECEIPT: hash del núcleo o CLI QA distinto de CI'
  }
 }
 $files=[Collections.Generic.Dictionary[string,string]]::new([StringComparer]::Ordinal)
 $pending=[Collections.Generic.Stack[IO.DirectoryInfo]]::new()
 $pending.Push([IO.DirectoryInfo]::new($Root))
 while($pending.Count){
  $directory=$pending.Pop()
  if($directory.Attributes -band [IO.FileAttributes]::ReparsePoint){throw 'QA_PACKAGE_RECEIPT: enlace en staging'}
  foreach($item in $directory.EnumerateFileSystemInfos()){
   if($item.Attributes -band [IO.FileAttributes]::ReparsePoint){throw 'QA_PACKAGE_RECEIPT: enlace en staging'}
   if($item -is [IO.DirectoryInfo]){$pending.Push($item);continue}
   $files.Add([IO.Path]::GetRelativePath($Root,$item.FullName).Replace('\','/'),$item.FullName)
  }
 }
 $archive=[IO.Compression.ZipFile]::OpenRead($Zip)
 try{
  foreach($entry in $archive.Entries){
   if($entry.FullName.EndsWith('/')){continue}
   $path=''
   if(-not $files.Remove($entry.FullName,[ref]$path)){throw 'QA_PACKAGE_RECEIPT: entrada del ZIP ausente o duplicada en staging'}
   $stream=$entry.Open()
   try{$expected=[Convert]::ToHexString([Security.Cryptography.SHA256]::HashData($stream))}finally{$stream.Dispose()}
   $stream=[IO.File]::OpenRead($path)
   try{$actual=[Convert]::ToHexString([Security.Cryptography.SHA256]::HashData($stream))}finally{$stream.Dispose()}
   if($actual -cne $expected){throw 'QA_PACKAGE_RECEIPT: staging distinto del ZIP'}
  }
  if($files.Count){throw 'QA_PACKAGE_RECEIPT: fichero extra en staging'}
 }finally{$archive.Dispose()}
 $receipt
}
function Assert-TandaInputs([string]$Root,[switch]$DryValidation){
 $manifest=Read-TandaJson (Join-Path $Root 'manifiesto.json')
 if($manifest.schema -ne 1 -or $manifest.source_sha -notmatch '^[0-9a-f]{40}$'){throw 'Manifiesto sin schema/SHA válido'}
 $visualManifest=$manifest.ContainsKey('scope') -and $manifest.scope -ceq 'visual-lifecycle'
 if([bool]$SoloVisual -ne $visualManifest){throw 'Modo y alcance del manifiesto no coinciden'}
 if($SoloVisual -and $manifest.measurements.Count -ne 0){throw 'El modo visual no admite rondas de medición'}
 if(-not $SoloVisual -and -not $manifest.production_rights_configured -and -not ($DryValidation -and $env:VANTARE_SIN_GRAFICOS -eq '1')){throw 'BLOCKED_LICENSE_CONFIG: núcleo compilado sin registro público de licencia; no medir overlays ocultos'}
 $seen=@{}
 foreach($file in $manifest.files){
  $path=Resolve-TandaPath $Root $file.path
  if($seen.ContainsKey($path)){throw "Ruta repetida: $path"};$seen[$path]=$true
  if(-not(Test-Path -LiteralPath $path -PathType Leaf)){throw "Falta input: $($file.path)"}
  if((Get-FileHash -LiteralPath $path -Algorithm SHA256).Hash -ine $file.sha256){throw "Hash incorrecto: $($file.path)"}
 }
 $requiredFiles=@('bin/vantare-overlays-rune.exe','bin/vantare-overlays.exe','bin/vantare.exe')
 if($SoloVisual){
  $requiredFiles+=@('bin/lifecycle.exe','ci-binarios.json','binarios.json')
  if([string]$manifest.ci_artifact.run_id -notmatch '\A[1-9][0-9]*\z' -or $manifest.ci_artifact.name -cne ('qa-kit-'+$manifest.source_sha)){throw 'Procedencia CI visual inválida'}
 }else{
  $requiredFiles+=@('bin/vantare-core.exe','bin/vantare-services.exe','bin/PresentMon-2.6.0-x64.exe')
  if($manifest['scope'] -ceq 'measurement-qa'){
   $requiredFiles+=@('bin/lifecycle.exe','bin/vantare-qa-license.exe','ci-binarios.json','binarios.json')
  }else{$requiredFiles+=@('bin/lifecycle-harness.exe','bin/lifecycle-rune-tests.exe')}
 }
 foreach($required in $requiredFiles){
  $path=Resolve-TandaPath $Root $required
  if(-not $seen.ContainsKey($path)){throw "Binario sin hash: $required"}
 }
 if($Manifest.ContainsKey('gpui_probe')){
  foreach($relative in @($manifest.gpui_probe.scene,$manifest.gpui_probe.settings)){
   if(-not $seen.ContainsKey((Resolve-TandaPath $Root $relative))){throw 'Escena de ensayo GPUI sin hash'}
  }
 }
 if(-not $SoloVisual -and ($manifest.presentmon.version -ne '2.6.0' -or $manifest.presentmon.repository -ne 'GameTechDev/PresentMon')){throw 'PresentMon sin procedencia oficial fijada'}
 foreach($case in $manifest.measurements){
  if($case.id -notmatch '^[a-z0-9][a-z0-9-]+$' -or $case.motor -notin @('gpui','rune') -or $case.state -notin @('waiting','replay')){throw 'Caso de medición inválido'}
  $layout=Resolve-TandaPath $Root $case.layout
  if(-not $seen.ContainsKey($layout)){throw 'Layout de medición sin hash'}
 }
 if($manifest['measurement_preset'] -ceq 'cita-48'){Assert-TandaMeasurementPreset $manifest}
 elseif($manifest.captures.Count -eq 0 -or (-not $SoloVisual -and $manifest.measurements.Count -eq 0)){throw 'Tanda sin casos'}
 $outputs=@{}
 foreach($case in $manifest.captures){
  if($case.id -notmatch '^[a-z0-9][a-z0-9-]+$' -or $outputs.ContainsKey($case.id)){throw 'ID de captura inválido/repetido'}
  $outputs[$case.id]=$true
  foreach($relative in @($case.settings,$case.layout,$case.scene,$case.sequence)){
   $path=Resolve-TandaPath $Root $relative
   if(-not $seen.ContainsKey($path)){throw "Input sin hash: $relative"}
  }
  # Rune normaliza Session Alerts (añade «<id>-mini», descarta minis huérfanas):
  # sin --instance falla con «elige una instancia». Siempre se nombra y debe existir.
  if($case['instance'] -isnot [string] -or $case.instance -cnotmatch '\A[a-z0-9][a-z0-9-]*\z' -or
   @((Read-TandaJson (Resolve-TandaPath $Root $case.layout)).instances|ForEach-Object {$_.id}) -cnotcontains $case.instance){throw "Instancia de captura ausente o fuera del layout: $($case.id)"}
  if($case.scale -notin @(1,1.25,1.5) -or $case.at_ms -lt 0 -or $case.at_ms -gt 60000){throw 'Escala/tiempo fuera del contrato'}
  $last=-1;$count=0;$photoBytes=0
  foreach($line in Get-Content -LiteralPath (Resolve-TandaPath $Root $case.sequence)){
   $parts=$line.Split("`t")
   if($parts.Count -ne 2 -or $parts[0] -notmatch '^\d+$' -or [int]$parts[0] -lt $last){throw 'TSV inválido'}
   $last=[int]$parts[0];$count++
   $photo=Resolve-TandaPath (Split-Path (Resolve-TandaPath $Root $case.sequence)) $parts[1]
   if(-not $seen.ContainsKey($photo)){throw 'Foto TSV sin hash'}
   if((Get-Item -LiteralPath $photo).Length -gt 8MB){throw 'Foto excede 8 MiB'}
   $photoBytes+=(Get-Item -LiteralPath $photo).Length
   $null=Read-TandaJson $photo
  }
  if($count -eq 0 -or $count -gt 256 -or $case.at_ms -lt $last -or $photoBytes -gt 64MB){throw 'Prefijo/at-ms/cota de fotos inválido'}
 }
 $manifest
}
# Plazo de las pruebas LOCALES del ensayo (sus propios scripts de regresion): el nominal vale en un servidor libre; el tope real es x4 para que una
# carga ajena (otra compilacion, varias pasadas) no haga fallar el ensayo. Un cuelgue real sigue venciendo. No se usa en lo que corre en la cita.
function Get-TandaTestTimeout([int]$Nominal){
 4*$Nominal
}
function Invoke-TandaProcess([string]$Image,[string[]]$Arguments,[string]$Log,[int]$Timeout=120,[switch]$WatchSession,[hashtable]$Environment=@{},[string]$InputText=$null,[switch]$NoLog,[int]$InputGraceMs=0){
 # ArgumentList conserva rutas con espacios sin construir código de shell.
 $info=[Diagnostics.ProcessStartInfo]::new($Image)
 $info.UseShellExecute=$false;$info.CreateNoWindow=$true
 $info.RedirectStandardError=$true;$info.RedirectStandardOutput=$true
 if($null -ne $InputText){$info.RedirectStandardInput=$true;$info.StandardInputEncoding=[Text.UTF8Encoding]::new($false)}
 foreach($argument in $Arguments){$info.ArgumentList.Add($argument)}
 foreach($key in $Environment.Keys){$info.Environment[$key]=[string]$Environment[$key]}
 $p=[Diagnostics.Process]::new();$p.StartInfo=$info
 $started=$false
 try {
  if($WatchSession){Assert-TandaUnattended}
  if(-not $p.Start()){throw 'No arrancó el proceso'}
  $started=$true
  if($null -ne $InputText){
   $p.StandardInput.Write($InputText);$p.StandardInput.Flush()
   # Gracia opcional antes de cerrar stdin (el cargador remoto no necesita el EOF: lee hasta la marca): si el proceso termina antes, no se espera.
   if($InputGraceMs -gt 0){$null=$p.WaitForExit($InputGraceMs)}
   $p.StandardInput.Close()
  }
  $stderr=$p.StandardError.ReadToEndAsync();$stdout=$p.StandardOutput.ReadToEndAsync()
  $deadline=[DateTime]::UtcNow.AddSeconds($Timeout)
  while(-not $p.WaitForExit(250)){
   if($WatchSession){Assert-TandaUnattended}
   if([DateTime]::UtcNow -ge $deadline){throw "Timeout: $Image"}
  }
  $err=$stderr.GetAwaiter().GetResult();$out=$stdout.GetAwaiter().GetResult()
  if(-not $NoLog){
   [IO.File]::WriteAllText($Log+'.stderr.txt',$err)
   [IO.File]::WriteAllText($Log+'.stdout.txt',$out)
  }
  @{code=$p.ExitCode;stderr=$err;stdout=$out}
 } finally {if($started -and -not $p.HasExited){$p.Kill($true);$p.WaitForExit()};$p.Dispose()}
}
# scp con PLAZO total (un PC o un fichero colgado no deja la tanda esperando para siempre). Devuelve el codigo de salida (124 = plazo).
# Bajo StrictMode una variable de script nunca asignada FALLA al leerla (el aborto del 2-dic en la cita): se inicializa aqui y se resuelve en el primer uso.
$script:TandaScpExe=$null
# ===== Pasos remotos con rastro (ISA-2365) =====
# Cada llamada remota (SSH/scp) escribe ANTES de lanzarse «PASO <nombre> <utc>» y al terminar «PASO_FIN <nombre> <utc> <ms> <ok|error|timeout>» en la
# consola del servidor (TANDA-CADENA.log) y en <destino>.pasos.log; aborto.json recoge el ultimo paso y la lista. El nombre lo fija este script
# (letras minusculas, digitos y guion bajo): nunca se interpola un dato del trabajador.
$script:TandaPasoLog=$null
$script:TandaActual=$null   # «tanda-<stamp>» de la tanda en curso: los procesos remotos que lanza se registran con ella
$script:TandaHuerfanos=[Collections.Generic.List[object]]::new()
$script:TandaPasos=[Collections.Generic.List[string]]::new()
$script:TandaUltimoPaso=$null
function Write-TandaPasoLine([string]$Line){
 $script:TandaPasos.Add($Line)
 if($script:TandaPasos.Count -gt 400){$script:TandaPasos.RemoveAt(0)}
 Write-Host $Line
 if($script:TandaPasoLog){try{[IO.File]::AppendAllText($script:TandaPasoLog,$Line+"`n")}catch{}}
}
function Start-TandaPaso([string]$Nombre){
 if($Nombre -cnotmatch '\A[a-z][a-z0-9_]{1,40}\z'){throw 'PASO: nombre fuera de contrato'}
 $now=[DateTime]::UtcNow
 $script:TandaUltimoPaso=@{nombre=$Nombre;inicio_utc=$now.ToString('yyyy-MM-ddTHH:mm:ss.fffZ');fin_utc=$null;ms=$null;estado='en_curso';reloj=[Diagnostics.Stopwatch]::StartNew()}
 Write-TandaPasoLine "PASO $Nombre $($script:TandaUltimoPaso.inicio_utc)"
}
function Complete-TandaPaso([string]$Estado){
 $paso=$script:TandaUltimoPaso
 if($null -eq $paso -or $paso.estado -cne 'en_curso'){return}
 $paso.ms=[long]$paso.reloj.ElapsedMilliseconds
 $paso.fin_utc=[DateTime]::UtcNow.ToString('yyyy-MM-ddTHH:mm:ss.fffZ')
 $paso.estado=$Estado
 Write-TandaPasoLine "PASO_FIN $($paso.nombre) $($paso.fin_utc) $($paso.ms) $Estado"
}
# Resumen serializable del ultimo paso (sin el cronometro): «en_curso» si no llego a terminar.
# Anota lo que encontro el barrido de huerfanos (JSON de New-TandaOrphanSweepCode): una linea HUERFANO por registro y la lista para aborto.json.
function Add-TandaOrphans([string]$Json,[string]$Momento){
 $rows=@()
 try{$rows=@($Json|ConvertFrom-Json -AsHashtable)}catch{Write-Warning "Barrido de huerfanos: respuesta ilegible"}
 foreach($row in $rows){
  if($row -isnot [Collections.IDictionary] -or -not $row.Contains('accion')){continue}
  $line="HUERFANO momento=$Momento tanda=$($row['tanda']) pid=$($row['pid']) tipo=$($row['kind']) accion=$($row['accion'])"
  Write-TandaPasoLine ($line -replace '[^\x20-\x7E]','?')
  $row['momento']=$Momento
  $script:TandaHuerfanos.Add($row)
 }
}
function Get-TandaPasoResumen {
 $paso=$script:TandaUltimoPaso
 if($null -eq $paso){return $null}
 [ordered]@{nombre=$paso.nombre;inicio_utc=$paso.inicio_utc;fin_utc=$paso.fin_utc;ms=$paso.ms;estado=$paso.estado}
}
function Invoke-TandaScp([string[]]$Arguments,[int]$Seconds=600,[string]$Paso='scp'){
 if(-not $script:TandaScpExe){$script:TandaScpExe=(Get-Command scp -CommandType Application|Select-Object -First 1).Source}
 Start-TandaPaso $Paso
 try{$result=Invoke-TandaProcess $script:TandaScpExe (@('-q','-o','BatchMode=yes','-o','ConnectTimeout=15','-o','StrictHostKeyChecking=yes')+$Arguments) '' $Seconds -NoLog}
 catch{if($_.Exception.Message -like 'Timeout:*'){Complete-TandaPaso 'timeout';return 124};Complete-TandaPaso 'error';throw}
 Complete-TandaPaso $(if($result.code){'error'}else{'ok'})
 [int]$result.code
}
# Ruta del exe del overlay con SEPARADORES \ (nunca «bin/x.exe» mezclado): la comprueba despues MUESTREAR/TandaFs, que rechaza «/» en un
# componente, asi que no se depende de que Windows normalice la ruta al lanzar el proceso.
function Get-TandaHostImagePath([string]$Root,[string]$Image){
 if($Image -cnotin 'vantare-overlays.exe','vantare-overlays-rune.exe'){throw 'HOST: imagen fuera de contrato'}
 [IO.Path]::GetFullPath([IO.Path]::Combine($Root,'bin',$Image))
}
function Read-TandaPngSize([string]$Path){
 $stream=[IO.File]::OpenRead($Path)
 try {$bytes=Read-TandaExact $stream 24} finally {$stream.Dispose()}
 if([BitConverter]::ToString($bytes,0,8) -ne '89-50-4E-47-0D-0A-1A-0A' -or [BitConverter]::ToString($bytes,12,4) -ne '49-48-44-52'){throw 'Salida no es PNG con IHDR'}
 $width=[Net.IPAddress]::NetworkToHostOrder([BitConverter]::ToInt32($bytes,16))
 $height=[Net.IPAddress]::NetworkToHostOrder([BitConverter]::ToInt32($bytes,20))
 if($width -lt 1 -or $height -lt 1 -or $width -gt 4096 -or $height -gt 4096){throw 'Dimensiones PNG fuera de contrato'}
 @($width,$height)
}
function Assert-TandaWindow([string]$Start,[string]$End){
 $pattern='^\d{4}-(?:0[1-9]|1[0-2])-(?:0[1-9]|[12]\d|3[01])T(?:[01]\d|2[0-3]):[0-5]\d:[0-5]\d(?:\.\d{1,7})?Z$'
 if($Start -notmatch $pattern -or $End -notmatch $pattern){throw 'INVALID_WINDOW: usar UTC ISO estricta terminada en Z'}
 if([DateTimeOffset]::Parse($End) -le [DateTimeOffset]::Parse($Start)){throw 'INVALID_WINDOW: fin anterior al inicio'}
 $now=[DateTimeOffset]::UtcNow
 if($now -lt [DateTimeOffset]::Parse($Start) -or $now -ge [DateTimeOffset]::Parse($End)){throw 'Fuera de la ventana autorizada'}
}
function Assert-TandaSession([int]$Expected,[string]$ExpectedUser){
 if($env:VANTARE_SIN_GRAFICOS -eq '1' -or $env:COMPUTERNAME -ieq 'SAPPHIREOS' -or (Test-Path 'C:/VantareServer/orquestador/noche/cabecera-mac.md')){throw 'GRAPHICS_DISABLED: no se permite Trabajador en servidor'}
 $current=[Diagnostics.Process]::GetCurrentProcess().SessionId
 if($Expected -le 0 -or $current -ne $Expected){throw 'Sin sesión interactiva esperada'}
 $computer=Get-CimInstance Win32_ComputerSystem
 if(-not $computer.UserName -or ($computer.UserName -split '\\')[-1] -ine $ExpectedUser){throw 'Usuario inesperado o sesión cerrada'}
 $explorers=@(Get-Process explorer -ErrorAction SilentlyContinue)
 if($explorers.Count -eq 0 -or @($explorers|Where-Object SessionId -ne $Expected).Count){throw 'Sesión adicional o escritorio ausente'}
 Assert-TandaNoGames
 if(@(Get-Process -Name 'vantare','vantare-core','vantare-overlays','vantare-overlays-rune','vantare-hub' -ErrorAction SilentlyContinue).Count){throw 'Vantare de Isaac está abierto; no cerrar ni compartir su núcleo/datos con la tanda'}
 $gpus=@(Get-CimInstance Win32_VideoController|Where-Object {$_.Name -notmatch 'Basic|Virtual|Remote|Meta'})
 if(-not $gpus.Count){throw 'GPU_UNAVAILABLE: sin controlador físico visible'}
 if(-not ('TandaIdle' -as [type])){
  Add-Type @'
using System;
using System.Runtime.InteropServices;
public static class TandaIdle {
 [StructLayout(LayoutKind.Sequential)] struct Info {public uint size;public uint time;}
 [StructLayout(LayoutKind.Sequential)] struct Session {public int id;public IntPtr station;public int state;}
 [DllImport("user32.dll")] static extern bool GetLastInputInfo(ref Info data);
 [DllImport("wtsapi32.dll",EntryPoint="WTSEnumerateSessionsW",SetLastError=true)] static extern bool Enumerate(IntPtr server,int reserved,int version,out IntPtr data,out int count);
 [DllImport("wtsapi32.dll",EntryPoint="WTSQuerySessionInformationW",SetLastError=true)] static extern bool Query(IntPtr server,int session,int field,out IntPtr data,out int count);
 [DllImport("wtsapi32.dll")] static extern void WTSFreeMemory(IntPtr memory);
 public static uint Milliseconds(){var v=new Info{size=(uint)Marshal.SizeOf<Info>()};if(!GetLastInputInfo(ref v))throw new InvalidOperationException("GetLastInputInfo");return unchecked((uint)Environment.TickCount-v.time);}
 public static bool OnlyExpectedSession(int expected,string user){
  IntPtr data;int count;if(!Enumerate(IntPtr.Zero,0,1,out data,out count))throw new InvalidOperationException("WTSEnumerateSessions");
  bool found=false;try{for(int i=0;i<count;i++){
   var s=Marshal.PtrToStructure<Session>(IntPtr.Add(data,i*Marshal.SizeOf<Session>()));if(s.id<=0||s.state>=6)continue;
   IntPtr name;int bytes;if(!Query(IntPtr.Zero,s.id,5,out name,out bytes))throw new InvalidOperationException("WTSQuerySessionInformation");
   try{var actual=Marshal.PtrToStringUni(name);if(String.IsNullOrEmpty(actual))continue;if(s.id!=expected||s.state!=0||!String.Equals(actual,user,StringComparison.OrdinalIgnoreCase))return false;found=true;}finally{if(name!=IntPtr.Zero)WTSFreeMemory(name);}
  }return found;}finally{WTSFreeMemory(data);}
 }
}
'@
 }
 Assert-TandaUnattended
 $principal=[Security.Principal.WindowsPrincipal]::new([Security.Principal.WindowsIdentity]::GetCurrent())
 if($principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)){throw 'Capturas/lifecycle/hosts requieren token limitado; elevar solo el sampler preautorizado'}
}
function Assert-TandaUnattended {
 Assert-TandaWindow $NoAntesUtc $LimiteUtc
 if([TandaIdle]::Milliseconds() -lt 600000){throw 'Actividad de usuario en los últimos diez minutos'}
 if(-not [TandaIdle]::OnlyExpectedSession($Sesion,$Usuario)){throw 'Sesión ausente/adicional o usuario inesperado'}
}
function Assert-TandaGpuiGuardSource([string]$SourceSha){
 # Corte mínimo que coloca el guard delante de la inicialización de GPUI (#2909).
 $firstGuard='06290d96f735fa916c1b5f1ede454a88ab5f46e2'
 if($SourceSha -cnotmatch '\A[0-9a-f]{40}\z'){throw 'GPUI_GUARD_UNVERIFIED: SHA fuente inválido'}
 & git -C $RepoEnsayo merge-base --is-ancestor $firstGuard $SourceSha 2>$null
 if($LASTEXITCODE){throw 'GPUI_GUARD_UNVERIFIED: el SHA no acredita la guarda de GPUI'}
 & git -C $RepoEnsayo merge-base --is-ancestor $SourceSha origin/nightly 2>$null
 if($LASTEXITCODE){throw 'GPUI_GUARD_UNVERIFIED: el SHA no pertenece a nightly'}
}
function Assert-TandaToolsSource($ToolsSha){
 # Las herramientas del kit (TANDA, controlador, sampler) corren elevadas en el PC: su commit debe estar ya en nightly,
 # no solo el de los binarios. Un kit provisional (herramientas de una rama sin fusionar) no se lanza.
 if([string]$ToolsSha -cnotmatch '\A[0-9a-f]{40}\z'){throw 'TOOLS_UNVERIFIED: el manifiesto no declara un tools_sha válido'}
 & git -C $RepoEnsayo merge-base --is-ancestor $ToolsSha origin/nightly 2>$null
 if($LASTEXITCODE){throw 'TOOLS_UNVERIFIED: las herramientas del kit (tools_sha) no pertenecen a nightly: fusionar sus PR y volver a sellar el kit'}
}
function Invoke-TandaGpuiDryRun([string]$Root,[string]$Output,[hashtable]$Manifest){
 if($env:VANTARE_SIN_GRAFICOS -cne '1'){throw 'GPUI_GUARD_UNVERIFIED: falta VANTARE_SIN_GRAFICOS=1'}
 if(-not $Manifest.ContainsKey('ci_artifact') -or -not $Manifest.ContainsKey('gpui_probe')){
  throw 'GPUI_GUARD_UNVERIFIED: el kit requiere recibo de CI y escena de ensayo'
 }
 Assert-TandaGpuiGuardSource $Manifest.source_sha
 $receipt=Join-Path $Root 'ci-binarios.json'
 $image=Get-Item -LiteralPath (Join-Path $Root 'bin/vantare-overlays.exe')
 $ci=Read-TandaJson $receipt
 $binary=@($ci.files|Where-Object file -CEQ 'vantare-overlays.exe')
 if($ci.source_sha -cne $Manifest.source_sha -or [string]$ci.run_id -cne [string]$Manifest.ci_artifact.run_id -or
    (Get-FileHash -LiteralPath $receipt -Algorithm SHA256).Hash -ine $Manifest.ci_artifact.receipt_sha256 -or
    $image.PSIsContainer -or ($image.Attributes -band [IO.FileAttributes]::ReparsePoint) -or
    $binary.Count -ne 1 -or (Get-FileHash -LiteralPath $image.FullName -Algorithm SHA256).Hash -ine $binary[0].sha256){
  throw 'GPUI_GUARD_UNVERIFIED: el ejecutable no coincide con el recibo de CI'
 }
 $probe=$Manifest.gpui_probe
 $batch=Join-Path $Output 'ensayo-gpui-batch.json'
 $png=Join-Path ([IO.Path]::GetFullPath($Output)) 'ensayo-gpui.png'
 Write-TandaJson @(@{scene=(Resolve-TandaPath $Root $probe.scene);output=$png;widget=$probe.kind;
  settings=(Read-TandaJson (Resolve-TandaPath $Root $probe.settings));parameters=@{language='es'}}) $batch
 $environment=@{VANTARE_SIN_GRAFICOS='1'}
 foreach($name in @('VANTARE_NATIVE_DATA_ROOT','LOCALAPPDATA','APPDATA')){
  $environment[$name]=Join-Path ([IO.Path]::GetFullPath($Output)) "gpui-data/$name"
  $null=New-Item -ItemType Directory -Path $environment[$name] -Force
 }
 $result=Invoke-TandaProcess $image.FullName @('--capture-batch',$batch) (Join-Path $Output 'guard-gpui') (Get-TandaTestTimeout 30) -Environment $environment
 if($result.code -ne 1 -or $result.stderr.Trim() -cne 'captura: GRAPHICS_DISABLED' -or
    (Test-Path -LiteralPath $png) -or (Test-Path -LiteralPath ([IO.Path]::ChangeExtension($png,'png.capture.json')))){
  throw 'GPUI_GUARD_FAILED: el lote debe devolver 1 / GRAPHICS_DISABLED antes de pintar; consultar guard-gpui.stderr.txt'
 }
 $result
}
function Invoke-TandaDryRun([string]$Root,[string]$Output){
 $env:VANTARE_SIN_GRAFICOS='1'
 Assert-TandaPython $PythonExe
 $manifest=Assert-TandaInputs $Root -DryValidation
 $qaKit=$manifest['scope'] -ceq 'measurement-qa'
 $receipt=if($qaKit){Assert-TandaPackageReceipt $Root $manifest $ZipQA $ReciboPaqueteQA $CorpusQA}
 if(Test-Path -LiteralPath $Output){throw 'La salida del ensayo debe ser nueva'}
 $null=New-Item -ItemType Directory -Path $Output
 $env:VANTARE_SIN_GRAFICOS='1'
 $guard=Invoke-TandaProcess (Join-Path $Root 'bin/vantare-overlays-rune.exe') @('--capture-scene') (Join-Path $Output 'guard') (Get-TandaTestTimeout 20)
 if($guard.code -ne 6 -or $guard.stderr -notmatch '^GRAPHICS_DISABLED\b'){throw 'El binario no cumple el guard gráfico'}
 $gpuiGuard=Invoke-TandaGpuiDryRun $Root $Output $manifest
 $gpuiTest=Invoke-TandaProcess (Get-Process -Id $PID).Path @('-NoProfile','-File',(Join-Path $Root 'tools/qa-overlays/PROBAR_CAPTURA_GPUI.ps1')) (Join-Path $Output 'gpui-falso') (Get-TandaTestTimeout 30)
 if($gpuiTest.code -ne 0){throw 'Las regresiones del ensayo GPUI fallaron'}
 if(-not $SoloVisual -and -not $qaKit){
  $list=Invoke-TandaProcess (Join-Path $Root 'bin/lifecycle-rune-tests.exe') @('--list','--ignored') (Join-Path $Output 'lifecycle-list') (Get-TandaTestTimeout 20)
  if($list.code -ne 0 -or @($list.stdout -split "`n"|Where-Object {$_ -match '^rune_[a-z_]+: test\s*$'}).Count -ne 4){throw 'No se enumeraron exactamente cuatro tests lifecycle, sin ejecutarlos'}
 }else{
  $import=Invoke-TandaProcess (Get-Process -Id $PID).Path @('-NoProfile','-File',(Join-Path $Root 'tools/qa-overlays/PROBAR_IMPORTAR_TANDA.ps1')) (Join-Path $Output 'importacion-falsa') (Get-TandaTestTimeout 60)
  if($import.code -ne 0){throw 'Las regresiones del importador de CI fallaron'}
 }
 $fake=Invoke-TandaProcess (Get-Process -Id $PID).Path @('-NoProfile','-File',(Join-Path $Root 'tools/qa-overlays/PROBAR_TANDA.ps1')) (Join-Path $Output 'controlador-falso') (Get-TandaTestTimeout 90)
 if($fake.code -ne 0){throw 'El ensayo del controlador falso falló'}
 $round=Invoke-TandaProcess (Get-Process -Id $PID).Path @('-NoProfile','-File',(Join-Path $Root 'tools/qa-overlays/PROBAR_RONDA.ps1')) (Join-Path $Output 'ronda-falsa') (Get-TandaTestTimeout 30)
 if($round.code -ne 0){throw 'El ensayo de la ronda real con procesos falsos falló'}
 if($qaKit -and $manifest['measurement_preset'] -ceq 'cita-48'){
  $transportTests=Join-Path $Root 'tools/qa-overlays/PROBAR_AUTORIZACION_MEDICION.ps1'
  $transport=Invoke-TandaProcess (Get-Process -Id $PID).Path @('-NoProfile','-NonInteractive','-File',$transportTests) (Join-Path $Output 'pc-medicion-simulado') (Get-TandaTestTimeout 120)
  if($transport.code -ne 0){throw 'El ensayo de la coordinación de medición con PC simulado falló'}
 }
 $security=Invoke-TandaProcess (Get-Process -Id $PID).Path @('-NoProfile','-File',(Join-Path $Root 'tools/qa-overlays/PROBAR_SEGURIDAD.ps1')) (Join-Path $Output 'seguridad-falsa') (Get-TandaTestTimeout 60)
 if($security.code -ne 0){throw 'Regresiones de seguridad fallaron'}
 $integrityTests=Invoke-TandaProcess (Get-Process -Id $PID).Path @('-NoProfile','-File',(Join-Path $Root 'tools/qa-overlays/PROBAR_INTEGRIDAD.ps1')) (Join-Path $Output 'integridad-falsa') (Get-TandaTestTimeout 240)
 if($integrityTests.code -ne 0){throw 'Regresiones de la integridad de resultados fallaron'}
 $sshTests=Invoke-TandaProcess (Get-Process -Id $PID).Path @('-NoProfile','-File',(Join-Path $Root 'tools/qa-overlays/PROBAR_SSH.ps1')) (Join-Path $Output 'ssh-falso') (Get-TandaTestTimeout 180)
 if($sshTests.code -ne 0){throw 'Regresiones del arranque verificado de SSH fallaron'}
 # Las rutas que solo corren en la cita (scp, SSH, limpieza, aborto, sampler) bajo StrictMode y con scp/ssh falsos.
 $strictTests=Invoke-TandaProcess (Get-Process -Id $PID).Path @('-NoProfile','-File',(Join-Path $Root 'tools/qa-overlays/PROBAR_ESTRICTO.ps1')) (Join-Path $Output 'estricto-falso') (Get-TandaTestTimeout 90)
 if($strictTests.code -ne 0){throw 'Regresiones de las rutas de la cita bajo StrictMode fallaron'}
 # Cargador remoto con plazo propio y barrido de huerfanos (solo lo registrado, mismo PID + hora de creacion + SID).
 $orphanTests=Invoke-TandaProcess (Get-Process -Id $PID).Path @('-NoProfile','-File',(Join-Path $Root 'tools/qa-overlays/PROBAR_HUERFANOS.ps1')) (Join-Path $Output 'huerfanos-falso') (Get-TandaTestTimeout 120)
 if($orphanTests.code -ne 0){throw 'Regresiones del cargador remoto y del barrido de huerfanos fallaron'}
 # Pasos remotos con rastro y plazos por paso: un ssh falso colgado en un paso concreto aborta nombrandolo.
 $stepTests=Invoke-TandaProcess (Get-Process -Id $PID).Path @('-NoProfile','-File',(Join-Path $Root 'tools/qa-overlays/PROBAR_PASOS.ps1')) (Join-Path $Output 'pasos-falso') (Get-TandaTestTimeout 90)
 if($stepTests.code -ne 0){throw 'Regresiones de los pasos remotos con rastro fallaron'}
 $controllerTests=Invoke-TandaProcess (Get-Process -Id $PID).Path @('-NoProfile','-File',(Join-Path $Root 'tools/qa-overlays/PROBAR_CONTROLADOR.ps1')) (Join-Path $Output 'controlador-falso') (Get-TandaTestTimeout 420)
 if($controllerTests.code -ne 0){throw 'Regresiones del controlador elevado del sampler fallaron'}
 $layoutTests=Invoke-TandaProcess (Get-Process -Id $PID).Path @('-NoProfile','-File',(Join-Path $Root 'tools/qa-overlays/PROBAR_DISPOSICION.ps1')) (Join-Path $Output 'disposicion-falsa') (Get-TandaTestTimeout 240)
 if($layoutTests.code -ne 0){throw 'Regresiones de la disposición por SID fallaron'}
 $credentialTests=Join-Path $Root 'tools/qa-overlays/PROBAR_CREDENCIAL_TANDA.ps1'
 $credential=Invoke-TandaProcess (Get-Process -Id $PID).Path @('-NoProfile','-File',$credentialTests) (Join-Path $Output 'credencial-falsa') (Get-TandaTestTimeout 60)
 if($credential.code -ne 0){throw 'Ensayo de credencial QA falló'}
 $csv=Invoke-TandaPython @('-m','unittest','discover','-s',(Join-Path $Root 'tools/qa-overlays'),'-p','test_*.py') (Join-Path $Output 'csv-falsos') (Get-TandaTestTimeout 180)
 if($csv.code -ne 0){throw 'Las regresiones de CSV falsos fallaron'}
 $result=@{source_sha=$manifest.source_sha;production_rights_configured=$manifest.production_rights_configured;guard_code=6;guard_token='GRAPHICS_DISABLED';input_hashes='PASS';captures=$manifest.captures.Count;measurements=$manifest.measurements.Count;gpu_executed=$false;shutdown_executed=$false;utc=[DateTime]::UtcNow.ToString('o')}
 $result.gpui_guard_code=$gpuiGuard.code
 $result.gpui_guard_token='GRAPHICS_DISABLED'
 if($SoloVisual -or $qaKit){$result.ci_run_id=$manifest.ci_artifact.run_id;$result.lifecycle_executed=$false}
 if($qaKit){
  $result.zip_sha256=$receipt.zip_sha256
  $result.manifest_sha256=$receipt.manifest_sha256
  $result.ci_receipt_sha256=$receipt.ci_receipt_sha256
  $result.license_key_id=$receipt.qa_license.key_id
  $result.corpus_sha256=$receipt.external_corpus.sha256
  $result.package_receipt_sha256=(Get-FileHash -LiteralPath $ReciboPaqueteQA -Algorithm SHA256).Hash.ToLowerInvariant()
 }
 Write-TandaJson $result (Join-Path $Output 'ensayo.json')
}
function Start-TandaOwned([string]$Image,[string[]]$Arguments,[string]$Log,[hashtable]$Environment=@{}){
 $info=[Diagnostics.ProcessStartInfo]::new($Image)
 $info.UseShellExecute=$false;$info.CreateNoWindow=$true
 $info.RedirectStandardInput=$true;$info.RedirectStandardOutput=$true;$info.RedirectStandardError=$true
 foreach($argument in $Arguments){$info.ArgumentList.Add($argument)}
 foreach($key in $Environment.Keys){$info.Environment[$key]=[string]$Environment[$key]}
 $p=[Diagnostics.Process]::new();$p.StartInfo=$info
 if(-not $p.Start()){throw 'No arrancó proceso propio'}
 @{process=$p;log=$Log;stdout=$p.StandardOutput.ReadToEndAsync();stderr=$null;prefix=''}
}
function Close-TandaOwned($Handle){
 if(-not $Handle){return}
 if($Handle.ContainsKey('closed') -and $Handle.closed){return}
 $p=$Handle.process
 try {
  if(-not $Handle.stderr){$Handle.stderr=$p.StandardError.ReadToEndAsync()}
  if(-not $p.HasExited){$p.StandardInput.Close()}
  if(-not $p.WaitForExit(5000)){$p.Kill($true);$p.WaitForExit()}
  [IO.File]::WriteAllText($Handle.log+'.stderr.txt',$Handle.prefix+$Handle.stderr.GetAwaiter().GetResult())
  [IO.File]::WriteAllText($Handle.log+'.stdout.txt',$Handle.stdout.GetAwaiter().GetResult())
 } finally {$p.Dispose();$Handle.closed=$true}
}
function Get-TandaLiveClock($Handle){
 $p=$Handle.process;$lines='';$until=[DateTime]::UtcNow.AddSeconds(15)
 $read=$p.StandardError.ReadLineAsync()
 while([DateTime]::UtcNow -lt $until){
  if($read.IsCompleted){
   $line=$read.GetAwaiter().GetResult()
   if($null -eq $line){throw 'Núcleo cerrado antes de datos Live'}
   $lines+=$line+"`n"
   if($line -match ' core .*->Live '){
    $Handle.prefix=$lines;$Handle.stderr=$p.StandardError.ReadToEndAsync()
    return [Diagnostics.Stopwatch]::GetTimestamp()
   }
   $read=$p.StandardError.ReadLineAsync()
  }
  Start-Sleep -Milliseconds 10
 }
 # Finish the outstanding read before a second reader/close is attempted.
 if(-not $p.HasExited){$p.StandardInput.Close()}
 if(-not $p.WaitForExit(5000)){$p.Kill($true);$p.WaitForExit()}
 $null=$read.GetAwaiter().GetResult()
 $Handle.prefix=$lines;$Handle.stderr=$p.StandardError.ReadToEndAsync()
 throw 'No llegó transición Live del replay; no medir una ventana vacía'
}
function Get-TandaReplayOrigin([string]$Log){
 $lines=@(Get-Content -LiteralPath $Log)
 $headers=@($lines|Where-Object {$_ -match '^trace frequency=\d+ overflow=\d+$'})
 if($headers.Count -ne 1 -or $headers[0] -notmatch '^trace frequency=(\d+) overflow=0$'){throw 'Traza del núcleo ausente/incompleta o desbordada'}
 $frequency=[long]$Matches[1]
 if($frequency -ne [Diagnostics.Stopwatch]::Frequency){throw 'QPC de núcleo distinto del muestreador'}
 $events=@($lines|Where-Object {$_ -match '^trace\t'})
 $ends=@($lines|Where-Object {$_ -match '^trace_end events=\d+$'})
 if($ends.Count -ne 1 -or $ends[0] -notmatch '^trace_end events=(\d+)$' -or [long]$Matches[1] -ne $events.Count){throw 'Traza truncada'}
 $observes=@($events|Where-Object {$_ -match '^trace\tspan\tobserve\t'}|ForEach-Object {[long]($_.Split("`t")[3])})
 if(-not $observes.Count -or @($observes|Where-Object {$_ -le 0}).Count -gt 0){throw 'No existe primera observación QPC válida'}
 ($observes|Measure-Object -Minimum).Minimum -as [long]
}
function Write-TandaFrame($Stream,$Value){
 $bytes=[Text.Encoding]::UTF8.GetBytes((ConvertTo-Json -InputObject $Value -Depth 20 -Compress))
 if($bytes.Length -gt 131072){throw 'Frame Services excede contrato'}
 $prefix=[BitConverter]::GetBytes([uint32]$bytes.Length)
 $Stream.Write($prefix,0,4);$Stream.Write($bytes,0,$bytes.Length);$Stream.Flush()
}
function Read-TandaExact($Stream,[int]$Count){
 $bytes=[byte[]]::new($Count);$offset=0
 $cancel=[Threading.CancellationTokenSource]::new(5000)
 try {
  while($offset -lt $Count){
   $got=$Stream.ReadAsync($bytes,$offset,$Count-$offset,$cancel.Token).GetAwaiter().GetResult()
   if(-not $got){throw 'Frame local incompleto'};$offset+=$got
  }
 } finally {$cancel.Dispose()}
 ,$bytes
}
function Read-TandaFrame($Stream){
 $prefix=Read-TandaExact $Stream 4
 $count=[BitConverter]::ToUInt32($prefix,0)
 if($count -eq 0 -or $count -gt 131072){throw 'Frame local fuera de cota'}
 $bytes=Read-TandaExact $Stream ([int]$count)
 [Text.Encoding]::UTF8.GetString($bytes)|ConvertFrom-Json -AsHashtable -NoEnumerate
}
function Assert-TandaPolicy($Policy){
 $now=[DateTimeOffset]::UtcNow.ToUnixTimeMilliseconds()
 if($Policy.version -ne 7 -or $Policy.revision -le 0 -or $Policy.state.kind -notin @('active','grace') -or $Policy.catalog -notin @('pro','founders')){throw 'Derechos reales no permiten los 19 widgets; no medir vacío'}
 if($now -lt $Policy.checked_at_ms -or $now-$Policy.checked_at_ms -ge 2000){throw 'Política de derechos no vigente'}
 $until=$Policy.grace_until_ms ?? $Policy.signed_until_ms
 if($null -ne $until -and $now -ge $until){throw 'Derechos caducados; no renovar ni simular acceso'}
}
# Contrato de ipc::services_protocol (VERSION y Reply::License); test_contrato_licencia.py falla si cambia.
$script:TandaServicesVersion=21
function Read-TandaPolicy([string]$Root,[string]$PhotoPipe,[string]$Log){
 # Binario REAL de Services, misma base. ÚNICA operación LicenseStatus/Read.
 # No login, renew, mutación, credenciales copiadas ni identidades simuladas.
 $name='vantare-tanda-services-'+[guid]::NewGuid().ToString('N')
 $info=[Diagnostics.ProcessStartInfo]::new((Join-Path $Root 'bin/vantare-services.exe'))
 $info.UseShellExecute=$false;$info.CreateNoWindow=$true
 $info.RedirectStandardInput=$true;$info.RedirectStandardOutput=$true;$info.RedirectStandardError=$true
 # Perfil del AUXILIAR nuevo y vacío: no abrir cola/consentimiento de analítica
 # ni cuenta de Isaac. El núcleo real conserva su autoridad legítima.
 $qa=$Log+'.services-qa'
 $null=New-Item -ItemType Directory -Path $qa
 foreach($key in @('VANTARE_NATIVE_DATA_ROOT','LOCALAPPDATA','APPDATA')){$info.Environment[$key]=$qa}
 foreach($arg in @($name,[string]$PID,(Get-Process -Id $PID).Path,$qa,'--managed')){$info.ArgumentList.Add($arg)}
 $process=[Diagnostics.Process]::new();$process.StartInfo=$info
 $pipe=$null;$stderr=$null;$started=$false
 try {
  if(-not $process.Start()){throw 'No arrancó lector real de derechos'};$started=$true
  $stderr=$process.StandardError.ReadToEndAsync()
  Write-TandaFrame $process.StandardInput.BaseStream @{pipe=($PhotoPipe+'-rights');image=(Join-Path $Root 'bin/vantare-core.exe');nonce=''}
  $nonceTask=$process.StandardOutput.ReadLineAsync()
  if(-not $nonceTask.Wait(5000)){throw 'Timeout de enlace local de Services'}
  $nonce=$nonceTask.GetAwaiter().GetResult()
  if(-not $nonce){throw 'Services no abrió el enlace local'}
  # Nonce efímero solo en memoria. Nunca entra en logs, CLI o evidencia.
  $pipe=[IO.Pipes.NamedPipeClientStream]::new('.',$name,[IO.Pipes.PipeDirection]::InOut,[IO.Pipes.PipeOptions]::Asynchronous)
  $pipe.Connect(5000)
  Write-TandaFrame $pipe @{version=$script:TandaServicesVersion;sequence=1;nonce=$nonce;command=@{command='LicenseStatus'}}
  $response=Read-TandaFrame $pipe
  $nonce=$null
  if($response.version -ne $script:TandaServicesVersion -or $response.sequence -ne 1 -or $response.reply.result -cne 'License'){throw 'Respuesta de Services incompatible; no degradar a lectura de archivos'}
  $policy=$response.reply.policy
  Write-TandaJson (Convert-TandaPolicyEvidence $policy) $Log
  Assert-TandaPolicy $policy
  $policy
 } finally {
  if($pipe){$pipe.Dispose()}
  if($started){
   if(-not $process.HasExited){$process.StandardInput.Close()}
   if(-not $process.WaitForExit(5000)){$process.Kill($true);$process.WaitForExit()}
   if($stderr){[IO.File]::WriteAllText($Log+'.services.stderr.txt',$stderr.GetAwaiter().GetResult())}
  }
  $process.Dispose()
 }
}
function Invoke-TandaMeasurement([string]$Root,[string]$Output,$Case,[hashtable]$License){
 if(-not $License){throw 'QA_MEASUREMENT_LICENSE_MISSING: falta la credencial firmada autorizada'}
 . (Join-Path $Root 'tools/qa-overlays/OBSERVAR.ps1')
 $round=Join-Path $Output ('perf/'+$Case.id)
 $null=New-Item -ItemType Directory -Path $round
 $layout=Join-Path $round 'layout.json'
 Copy-Item -LiteralPath (Resolve-TandaPath $Root $Case.layout) -Destination $layout
 Copy-Item -LiteralPath $layout -Destination (Join-Path $round 'layout-inicial.json')
 $pipe='vantare-tanda-'+[guid]::NewGuid().ToString('N')
 $core=$null;$hostRun=$null;$sampler=$null
 $profileRoots=@(Get-TandaProfileRoots)
 $profileBefore=@(Get-TandaProfileSnapshot $profileRoots)
 Write-TandaJson $profileBefore (Join-Path $round 'perfil-antes.json')
 $hostEnvironment=New-TandaQaEnvironment (Join-Path $round 'qa-host')
 $profileBase=Join-Path (Split-Path $Output -Parent) 'qa-core'
 $coreProfile=Join-Path $profileBase ('round-'+[guid]::NewGuid().ToString('N'))
 if(Test-Path -LiteralPath $coreProfile){throw 'QA_PROFILE_EXISTS: no se reutiliza un perfil'}
 try {
  # This sibling is outside the evidence tree that is archived and copied.
  $coreEnvironment=Install-TandaQaCredential $License.cli $License.credential $License.registry $License.key_id $coreProfile
  $coreEnvironment['VANTARE_PROFILE_PHASES']='1'
  $coreEnvironment['VANTARE_MEASUREMENT_TRACE']='1'
  # Preparar ETW/Add-Type ANTES del replay, sin consumir sus cinco segundos.
  $rootInfo=Join-Path $round 'root-info.json'
  if($Case.state -eq 'replay'){
   $sampler=Start-TandaSampler $Root $round $Case
   $deadline=[DateTime]::UtcNow.AddSeconds(20)
   # «Existe pero vacio/parcial/ilegible» = «todavia no»: se sigue esperando hasta el plazo (entonces es un fallo).
   while($null -eq ($readyData=Read-TandaSamplerReady $sampler)){
    Assert-TandaUnattended
    if((Test-TandaSamplerFinished $sampler) -or [DateTime]::UtcNow -ge $deadline){throw 'Sampler/ETW no está listo; no arrancar replay ni host'}
    Start-Sleep -Milliseconds 50
   }
   if($readyData['ready'] -isnot [bool] -or -not $readyData['ready']){throw 'Sampler no confirmó ETW listo'}
  }
  $argsCore=if($Case.state -eq 'replay'){
   $replay=Join-Path $Root 'inputs/lmu47-high-rate-60s.tar.gz'
   $manifest=Read-TandaJson (Join-Path $Root 'manifiesto.json')
   if($manifest['scope'] -ceq 'measurement-qa'){
    $replay=$CorpusQA
    if(-not $replay -or $manifest.external_corpus.sha256 -cnotmatch '\A[a-f0-9]{64}\z' -or
       (Get-FileHash -LiteralPath $replay -Algorithm SHA256).Hash -ine $manifest.external_corpus.sha256){
     throw 'QA_PACKAGE_RECEIPT: el corpus cambió antes del replay'
    }
   }
   @('--replay',$replay,'--velocidad','1','--pipe',$pipe)
  }else{@('--live','--simulator','lmu','--pipe',$pipe)}
  $launchQpc=[Diagnostics.Stopwatch]::GetTimestamp()
  $core=Start-TandaOwned (Join-Path $Root 'bin/vantare-core.exe') $argsCore (Join-Path $round 'core') $coreEnvironment
  $observed=if($Case.state -eq 'replay'){Get-TandaLiveClock $core}else{0}
  if(-not $core.stderr){$core.stderr=$core.process.StandardError.ReadToEndAsync()}
  $null=Read-TandaPolicy $Root $pipe (Join-Path $round 'rights-before.json')
  Assert-TandaUnattended
  $image=if($Case.motor -eq 'rune'){'vantare-overlays-rune.exe'}else{'vantare-overlays.exe'}
  $hostStartQpc=[Diagnostics.Stopwatch]::GetTimestamp()
  $hostRun=Start-TandaOwned (Get-TandaHostImagePath $Root $image) @('--layout',$layout,'--fuente',('pipe:'+$pipe),'--control-stdin') (Join-Path $round 'overlay') $hostEnvironment
  $hostRun.stderr=$hostRun.process.StandardError.ReadToEndAsync()
  $identity=Get-VantareObservedIdentity $hostRun.process.Id
  Write-TandaJson $identity (Join-Path $round 'identidad.json')
  if($Case.state -eq 'waiting'){
   $sampler=Start-TandaSampler $Root $round $Case
   $deadline=[DateTime]::UtcNow.AddSeconds(20)
   while($null -eq ($waitingReady=Read-TandaSamplerReady $sampler)){
    Assert-TandaUnattended
    if((Test-TandaSamplerFinished $sampler) -or [DateTime]::UtcNow -ge $deadline){throw 'Sampler Waiting no está listo'}
    Start-Sleep -Milliseconds 50
   }
   if($waitingReady['ready'] -isnot [bool] -or -not $waitingReady['ready']){throw 'Sampler Waiting no confirmó ETW listo'}
  }
  $rootData=@{};foreach($key in $identity.Keys){$rootData[$key]=$identity[$key]};$rootData.start_qpc=$hostStartQpc
  Write-TandaJson $rootData ($rootInfo+'.tmp')
  [IO.File]::Move($rootInfo+'.tmp',$rootInfo)
  $until=[DateTime]::UtcNow.AddSeconds(100)
  while(-not(Test-TandaSamplerFinished $sampler)){
   Start-Sleep -Milliseconds 500
   # No lanzar consultas CIM/PDH en cada muestra de rendimiento.
   Assert-TandaUnattended
   if([DateTime]::UtcNow -ge $until){throw 'Timeout sampler'}
  }
  if((Get-TandaSamplerExitCode $sampler) -ne 0){throw 'Sampler inválido; conservar CSV'}
  $after=Get-VantareObservedIdentity $hostRun.process.Id
  Write-TandaJson $after (Join-Path $round 'identidad-despues.json')
  foreach($field in @('process_id','created_utc','image_name','image_sha256')){if($identity[$field] -cne $after[$field]){throw "Cambió identidad: $field"}}
  $null=Read-TandaPolicy $Root $pipe (Join-Path $round 'rights-after.json')
  # La traza existente se vuelca al cerrar, fuera de la ventana medida. El QPC
  # se tomó dentro de Core::observe; no inferirlo de la llegada de stderr.
  Close-TandaOwned $core;$core=$null
  $anchor=if($Case.state -eq 'replay'){Get-TandaReplayOrigin (Join-Path $round 'core.stderr.txt')}else{0}
  Write-TandaJson @{core_launch_qpc=$launchQpc;first_live_log_observed_qpc=$observed;first_core_observe_qpc=$anchor;frequency=[Diagnostics.Stopwatch]::Frequency;
   origin=if($Case.state -eq 'replay'){'Primer span observe del núcleo (paint-stats, idéntico en ambos motores)'}else{'Waiting: CAPTURA-LISTA del sampler, después del arranque del host'};
   core_launch_to_first_observe_s=if($anchor){($anchor-$launchQpc)/[Diagnostics.Stopwatch]::Frequency}else{$null};
   limitations='No es el reloj normalizado del inventario. Traza solo del núcleo, buffered; no se añade instrumentación ni E/S por frame al overlay.'} (Join-Path $round 'origen.json')
 } finally {
  # Retirar ventanas inmediatamente si aparece actividad; no dejarlas visibles
  # mientras PresentMon completa su cierre temporizado y StopOwned.
  $cleanupErrors=[Collections.Generic.List[string]]::new()
  try {
   foreach($owned in @($hostRun,$core)){
    try {Close-TandaOwned $owned} catch {$cleanupErrors.Add($_.Exception.Message)}
   }
   # No omitir el cierre del sampler porque haya fallado el cierre de un host.
   try {Close-TandaSampler $sampler} catch {$cleanupErrors.Add($_.Exception.Message)}
   # La salida del controlador elevado se copia a la evidencia, también tras un aborto, para el análisis y el diagnóstico.
   try {Copy-TandaSamplerOutput $sampler} catch {$cleanupErrors.Add($_.Exception.Message)}
   try {Remove-TandaQaRoundProfile $coreProfile $profileBase} catch {$cleanupErrors.Add($_.Exception.Message)}
  } finally {
   $profileAfter=@(Get-TandaProfileSnapshot $profileRoots)
   Write-TandaJson $profileAfter (Join-Path $round 'perfil-despues.json')
   Assert-TandaProfileUnchanged $profileBefore $profileAfter
  }
  if($cleanupErrors.Count){throw ('ROUND_CLOSE_FAILED: '+($cleanupErrors -join '; '))}
 }
  $analysis=Invoke-TandaPython @((Join-Path $Root 'tools/qa-overlays/medidas.py'),(Join-Path $round 'muestreo'),(Join-Path $round 'identidad.json'),(Join-Path $round 'resultado.json'),[string]$anchor) (Join-Path $round 'analisis') 30
  if($analysis.code -ne 0){throw 'Ventana QPC/CSV inválida; no fabricar números'}
}
# Cadena real de una ronda hasta justo antes de medir: credencial, binding, núcleo QA y política. Sin sampler,
# host ni rondas; limpia el perfil QA y comprueba el perfil personal igual que Invoke-TandaMeasurement.
function Invoke-TandaChainCheck([string]$Root,[string]$Output,[hashtable]$License){
 $steps=[ordered]@{}
 $directory=Join-Path $Output 'cadena'
 $null=New-Item -ItemType Directory -Path $directory
 $profileRoots=@(Get-TandaProfileRoots)
 $profileBefore=@(Get-TandaProfileSnapshot $profileRoots)
 Write-TandaJson $profileBefore (Join-Path $directory 'perfil-antes.json')
 $steps.perfil_personal_antes='ok'
 $profileBase=Join-Path (Split-Path $Output -Parent) 'qa-core'
 $coreProfile=Join-Path $profileBase ('round-'+[guid]::NewGuid().ToString('N'))
 if(Test-Path -LiteralPath $coreProfile){throw 'QA_PROFILE_EXISTS: no se reutiliza un perfil'}
 $core=$null
 try{
  Assert-TandaUnattended
  $coreEnvironment=Install-TandaQaCredential $License.cli $License.credential $License.registry $License.key_id $coreProfile
  $steps.install_credential_binding='ok'
  $manifest=Read-TandaJson (Join-Path $Root 'manifiesto.json')
  if(-not $CorpusQA -or (Get-FileHash -LiteralPath $CorpusQA -Algorithm SHA256).Hash -ine $manifest.external_corpus.sha256){throw 'QA_PACKAGE_RECEIPT: el corpus cambió antes del replay'}
  $steps.corpus='ok'
  Assert-TandaUnattended
  $pipe='vantare-tanda-'+[guid]::NewGuid().ToString('N')
  $core=Start-TandaOwned (Join-Path $Root 'bin/vantare-core.exe') @('--replay',$CorpusQA,'--velocidad','1','--pipe',$pipe) (Join-Path $directory 'core') $coreEnvironment
  $null=Get-TandaLiveClock $core
  $steps.nucleo_qa_live='ok'
  $null=Read-TandaPolicy $Root $pipe (Join-Path $directory 'rights.json')
  $steps.politica_derechos='ok'
  # Sin tarea elevada: el servidor lanzó el controlador por SSH. Desde el trabajador se comprueba que está vivo, elevado,
  # con Windows PowerShell 5.1 y con el PID y la hora de inicio que declaró en salida-elevada (solo administradores).
  $null=Assert-TandaControllerAlive ([IO.Path]::GetDirectoryName([IO.Path]::GetFullPath($Root)))
  $steps.controlador_vivo='ok'
 } finally {
  $cleanupErrors=[Collections.Generic.List[string]]::new()
  try {
   try {Close-TandaOwned $core} catch {$cleanupErrors.Add($_.Exception.Message)}
   try {Remove-TandaQaRoundProfile $coreProfile $profileBase} catch {$cleanupErrors.Add($_.Exception.Message)}
  } finally {
   $profileAfter=@(Get-TandaProfileSnapshot $profileRoots)
   Write-TandaJson $profileAfter (Join-Path $directory 'perfil-despues.json')
   Assert-TandaProfileUnchanged $profileBefore $profileAfter
  }
  if($cleanupErrors.Count){throw ('ROUND_CLOSE_FAILED: '+($cleanupErrors -join '; '))}
 }
 $steps.nucleo_cerrado_perfil_qa_borrado='ok'
 $steps.perfil_personal_sin_cambios='ok'
 Write-TandaJson $steps (Join-Path $directory 'cadena-trabajador.json')
 $steps
}
# Diagnóstico sin secretos: rutas de custodia, claves, credenciales, huellas/hashes completos, registro público
# y asignaciones de variables de entorno se redactan antes de escribir aborto.json o trabajador-error.json.
function Protect-TandaDiagnosticText([string]$Text){
 if(-not $Text){return $Text}
 $text=$Text
 $text=$text -replace '(?i)[A-Za-z]:[\\/](?:[^\s''"<>|]*[\\/])?custodia(?:[\\/][^\s''"<>|]*)?','<ruta-protegida>'
 $text=$text -replace '(?i)[^\s''"<>|]*\.key\b','<clave>'
 $text=$text -replace '(?i)[^\s''"<>|]*credential(?:-signed)?\.json','<credencial>'
 $text=$text -replace '(?i)custodia','<protegido>'
 $text=$text -replace '\bqa-[0-9a-f]{8}:[A-Za-z0-9_-]{43}\b','<registro>'
 $text=$text -replace '(?i)\b[0-9a-f]{64}\b','<hash>'
 $text=$text -replace '\b([A-Z][A-Z0-9_]{2,})=\S+','$1=<redactado>'
 $text
}
function ConvertTo-TandaWorkerFailure($ErrorRecord){
 @{utc=[DateTime]::UtcNow.ToString('o');error=(Protect-TandaDiagnosticText $ErrorRecord.Exception.Message);stack=(Protect-TandaDiagnosticText $ErrorRecord.ScriptStackTrace)}
}
# El trabajador deja su error fuera de evidence para que el servidor lo recoja aunque no haya creado nada.
function Write-TandaWorkerFailure([string]$Root,$ErrorRecord){
 $session=[IO.Path]::GetDirectoryName([IO.Path]::GetFullPath($Root)).Replace('\','/')
 if($session -cnotmatch '\AC:/VantareQA/tanda-\d{8}T\d{6}Z\z'){return}
 try{Write-TandaJson (ConvertTo-TandaWorkerFailure $ErrorRecord) (Join-Path $session 'diagnostico/trabajador-error.json')}
 catch{Write-Warning "No se pudo guardar el error del trabajador: $($_.Exception.Message)"}
}
function Invoke-TandaLifecycle([string]$Root,[string]$Output){
 Assert-TandaUnattended
 $directory=Join-Path $Output 'lifecycle'
 $null=New-Item -ItemType Directory -Path (Join-Path $directory 'tmp') -Force
 $names=@('VANTARE_RUNE_OVERLAYS_EXE','VANTARE_LIFECYCLE_HARNESS','VANTARE_LIFECYCLE_LAUNCHER_EXE','VANTARE_LIFECYCLE_KEEP_ARTIFACTS','TEMP','TMP','PATH','VANTARE_NATIVE_DATA_ROOT','LOCALAPPDATA','APPDATA')
 $prior=@{}
 foreach($name in $names){$prior[$name]=[Environment]::GetEnvironmentVariable($name,'Process')}
 try {
  $env:VANTARE_RUNE_OVERLAYS_EXE=Join-Path $Root 'bin/vantare-overlays-rune.exe'
  $env:VANTARE_LIFECYCLE_HARNESS=Join-Path $Root 'bin/lifecycle-harness.exe'
  $env:VANTARE_LIFECYCLE_LAUNCHER_EXE=Join-Path $Root 'bin/vantare.exe'
  $env:VANTARE_LIFECYCLE_KEEP_ARTIFACTS='1'
  $env:PATH=(Join-Path $Root 'bin')+[IO.Path]::PathSeparator+$env:PATH
  $env:TEMP=Join-Path $directory 'tmp';$env:TMP=$env:TEMP
  foreach($name in @('VANTARE_NATIVE_DATA_ROOT','LOCALAPPDATA','APPDATA')){
   $qa=Join-Path $directory $name;$null=New-Item -ItemType Directory -Path $qa -Force
   [Environment]::SetEnvironmentVariable($name,$qa,'Process')
  }
  if($SoloVisual){
   $scenarios=@()
   foreach($scenario in @('eof','restart','exit-zero','single')){
    Assert-TandaUnattended
    $result=Invoke-TandaProcess (Join-Path $Root 'bin/lifecycle.exe') @('rune-lifecycle',$scenario) (Join-Path $directory $scenario) 150 -WatchSession
    $scenarios+=@{name=$scenario;code=$result.code;stdout=$result.stdout;stderr=$result.stderr}
    Write-TandaJson @{scenarios=$scenarios;selector='--overlays-bin';measurement=$false;scenario_core='synthetic lifecycle fixture'} (Join-Path $directory 'resultado.json')
    if($result.code -ne 0){throw "LIFECYCLE_FAILED: $scenario"}
   }
  }else{
   $result=Invoke-TandaProcess (Join-Path $Root 'bin/lifecycle-rune-tests.exe') @('--ignored','--test-threads=1','--nocapture') (Join-Path $directory 'tests') 600 -WatchSession
   Write-TandaJson @{code=$result.code;stdout=$result.stdout;stderr=$result.stderr;selector='--overlays-bin';measurement=$false;scenario_core='synthetic lifecycle fixture, not LMU performance'} (Join-Path $directory 'resultado.json')
   if($result.code -ne 0 -or $result.stdout -notmatch '4 passed; 0 failed'){throw 'LIFECYCLE_FAILED: consultar lifecycle/tests y resultado.json'}
  }
 } finally {
  foreach($name in $names){[Environment]::SetEnvironmentVariable($name,$prior[$name],'Process')}
 }
}
function Invoke-TandaWorker([string]$Root,[string]$Output,[hashtable]$License){
 Assert-TandaWindow $NoAntesUtc $LimiteUtc
 Assert-TandaSession $Sesion $Usuario
 $manifest=Assert-TandaInputs $Root
 Assert-TandaPython $PythonExe
 # La salida ya existe: la crea el servidor, asegurada y vacía. Con contenido ajeno no se trabaja.
 if(Test-Path -LiteralPath $Output){
  if(@(Get-ChildItem -LiteralPath $Output -Force).Count){throw 'Salida ya existe y no está vacía'}
 }else{$null=New-Item -ItemType Directory -Path $Output}
 foreach($dir in @('logs','gpui','rune','diff','perf','pares','texto')){$null=New-Item -ItemType Directory -Path (Join-Path $Output $dir)}
 Copy-Item -LiteralPath (Join-Path $Root 'manifiesto.json') -Destination (Join-Path $Output 'manifiesto-usado.json')
 $captureEnvironment=@{}
 foreach($name in @('VANTARE_NATIVE_DATA_ROOT','LOCALAPPDATA','APPDATA')){
  $qa=Join-Path $Output ('capture-data/'+$name);$null=New-Item -ItemType Directory -Path $qa -Force
  $captureEnvironment[$name]=$qa
 }
 $state=@{source_sha=$manifest.source_sha;status='running';completed_without_error=$false;captures=@();measurements=@()}
 if($SoloVisual){$state.scope='visual-lifecycle'}
 if($License){$state.scope=if($SoloCadena){'measurement-qa-cadena'}else{'measurement-qa'}}
 try {
  $python=Invoke-TandaPython @('-c','import sys, PIL, numpy; print(sys.version); print(PIL.__version__); print(numpy.__version__)') (Join-Path $Output 'logs/python-preflight') 30
  if($python.code -ne 0){throw 'BLOCKED_PYTHON: faltan Python/Pillow/numpy ya instalados; no instalar durante la tanda'}
  foreach($case in $manifest.captures){
   Assert-TandaWindow $NoAntesUtc $LimiteUtc;Assert-TandaSession $Sesion $Usuario
   $id=$case.id
   $rune=Invoke-TandaProcess (Join-Path $Root 'bin/vantare-overlays-rune.exe') @('--capture-scene','--layout',(Resolve-TandaPath $Root $case.layout),'--instance',$case.instance,'--sequence',(Resolve-TandaPath $Root $case.sequence),'--at-ms',[string]$case.at_ms,'--motion',([string]$case.motion).ToLowerInvariant(),'--wall-ms',[string]$case.wall_ms,'--scale',[string]$case.scale,'--output',(Join-Path $Output "rune/$id.png")) (Join-Path $Output "logs/$id-rune") -WatchSession -Environment $captureEnvironment
   $tokens=@{0='OK';2='INVALID_INPUT';3='NO_DEMO';4='GPU_UNAVAILABLE';5='CAPTURE_FAILED';6='GRAPHICS_DISABLED'}
   $token=if($tokens.ContainsKey([int]$rune.code)){$tokens[[int]$rune.code]}else{'UNEXPECTED_EXIT'}
   $state.captures+=@{id=$id;motor='rune';code=$rune.code;expected_token=$token;stderr=$rune.stderr}
   if($token -eq 'UNEXPECTED_EXIT' -or $rune.stderr -notmatch ('(?m)^'+[regex]::Escape($token)+'\b')){throw 'Código/token de Rune no cumple contrato'}
   if($rune.code -in @(4,6)){throw "${token}: abortar sin apagado"}
   if($rune.code -ne 0){throw "${token}: captura Rune fallida, abortar sin apagado"}
   if($rune.code -eq 0){$state.captures[-1].actual_png_size=Read-TandaPngSize (Join-Path $Output "rune/$id.png")}
   $batch=Join-Path $Output "logs/$id-batch.json"
   Write-TandaJson @(@{scene=(Resolve-TandaPath $Root $case.scene);output=(Join-Path $Output "gpui/$id.png");widget=$case.kind;settings=(Read-TandaJson (Resolve-TandaPath $Root $case.settings));parameters=@{language='es'}}) $batch
   $gpui=Invoke-TandaProcess (Join-Path $Root 'bin/vantare-overlays.exe') @('--capture-batch',$batch) (Join-Path $Output "logs/$id-gpui") -WatchSession -Environment $captureEnvironment
   $state.captures+=@{id=$id;motor='gpui';code=$gpui.code;stderr=$gpui.stderr}
   if($gpui.code -ne 0){throw 'CAPTURE_FAILED: GPUI no produjo la captura, abortar sin apagado'}
   if($gpui.code -eq 0){$state.captures[-1].actual_png_size=Read-TandaPngSize (Join-Path $Output "gpui/$id.png")}
   if($rune.code -eq 0 -and $gpui.code -eq 0){
    $diff=Invoke-TandaPython @((Join-Path $Root 'diff.py'),(Join-Path $Output "rune/$id.png"),(Join-Path $Output "gpui/$id.png"),'--threshold','8','--max-percent','4.9999','--json','--out',(Join-Path $Output "diff/$id.png")) (Join-Path $Output "diff/$id") 90
    $state.captures+=@{id=$id;motor='diff';code=$diff.code;text_review='PENDIENTE revisión humana de PNG/pareja al 100 %; no aprobar solo por porcentaje'}
    $pair=Invoke-TandaPython @((Join-Path $Root 'tools/qa-overlays/pareja_tanda.py'),(Join-Path $Output "gpui/$id.png"),(Join-Path $Output "rune/$id.png"),(Join-Path $Output "pares/$id.png"),(Join-Path $Output "texto/$id.txt")) (Join-Path $Output "logs/$id-pareja") 60
    if($pair.code -ne 0){throw 'No se pudo guardar la pareja/revisión separada de texto'}
   }
  }
  if(-not $License){
   Assert-TandaWindow $NoAntesUtc $LimiteUtc;Assert-TandaSession $Sesion $Usuario
   Invoke-TandaLifecycle $Root $Output
   $state.lifecycle='4 passed; 0 failed'
  }
  if($SoloCadena){
   if(-not $License){throw 'QA_MEASUREMENT_LICENSE_MISSING: la cadena requiere la credencial QA'}
   Assert-TandaWindow $NoAntesUtc $LimiteUtc;Assert-TandaSession $Sesion $Usuario
   $state.cadena=Invoke-TandaChainCheck $Root $Output $License
  }
  $measurementCases=if(-not $SoloVisual -and -not $SoloCadena){$manifest.measurements}
  foreach($case in $measurementCases){
   Assert-TandaWindow $NoAntesUtc $LimiteUtc;Assert-TandaSession $Sesion $Usuario
   try {Invoke-TandaMeasurement $Root $Output $case $License;$state.measurements+=@{id=$case.id;status='complete'}}
   catch {$state.measurements+=@{id=$case.id;status='invalid';error=$_.Exception.Message};throw}
  }
  $state.status='complete'
 } catch {$state.status='aborted';$state.error=$_.Exception.Message}
 finally {
  $state.cleanup_attempted=$true
  $state.completed_without_error=($state.status -eq 'complete')
  $state.text_review='PENDIENTE; ejecución completa no equivale a paridad aprobada'
  @('# Revisión de texto — PENDIENTE','','Revisar parejas a tamaño real: mismo contenido/elipsis, baseline, tracking, sombra y recorte. No excluir texto del diff ni aprobar solo por <5 %.','') + @($manifest.captures|ForEach-Object {"- [ ] $($_.id): [GPUI](../gpui/$($_.id).png) | [Rune](../rune/$($_.id).png) | [pareja](../pares/$($_.id).png). Puede faltar PNG si falló la CLI; consultar estado/logs."}) | Set-Content -LiteralPath (Join-Path $Output 'texto/REVISION.md') -Encoding utf8
  Write-TandaJson $state (Join-Path $Output 'estado.json')
  Write-TandaEvidenceHashes $Output
  # Con la evidencia ya sellada por hashes: archivo hecho por el propio trabajador (no por el servidor elevado).
  $null=New-TandaEvidenceArchive $Output
 }
}
# TODO lo que el servidor ejecuta en el PC entra por el mismo arranque verificado que el controlador del sampler: cmd.exe con
# literales y la lista cerrada de variables del CLR vaciada, Windows PowerShell 5.1 por ruta literal, y el código por stdin
# con su SHA-256 fijado aquí (la carga alterada o truncada sale con 97 sin ejecutar). No hay -EncodedCommand con el código ni
# pwsh de PATH. stderr aparte, en texto, y su comienzo (el motivo) entra saneado en el error.
$script:TandaSshExe=$null
$script:TandaSshPrefix=@()
function Invoke-TandaSsh([string]$Target,[string]$Code,[int]$Seconds=300,[string]$Paso='ssh',[int]$CargaSegundos=60){
 if(-not $script:TandaSshExe){$script:TandaSshExe=(Get-Command ssh -CommandType Application|Select-Object -First 1).Source}
 Start-TandaPaso $Paso
 try{
  $payload=New-TandaSshPayload $Code
  $command=New-TandaElevatedCommand (Get-TandaPayloadSha256 $payload) $CargaSegundos
  $arguments=@($script:TandaSshPrefix)+@(Get-TandaControllerSshArguments $Target $command)
  try{$result=Invoke-TandaProcess $script:TandaSshExe $arguments '' $Seconds -InputText $payload -InputGraceMs 1500 -NoLog}
  catch{if($_.Exception.Message -like 'Timeout:*'){Complete-TandaPaso 'timeout';throw "SSH falló; nunca apagar sin evidencia verificada: el paso '$Paso' no respondió en $Seconds s: tiempo agotado"};throw}
 }catch{Complete-TandaPaso 'error';throw}
 if($result.code){
  Complete-TandaPaso 'error'
  $detail=@($result.stderr -split "`r?`n"|Where-Object {$_ -and $_ -notmatch 'post-quantum|store now, decrypt later|openssh\.com/pq'}) -join ' '
  if($result.stdout -match 'CONTROLADOR_ERROR'){$detail=(@($result.stdout -split "`r?`n"|Where-Object {$_ -match 'CONTROLADOR_ERROR'}) -join ' ')+' '+$detail}
  if($detail.Length -gt 800){$detail=$detail.Substring(0,800)}
  $suffix=if($detail){': '+(Protect-TandaDiagnosticText $detail)}else{''}
  throw ('SSH falló; nunca apagar sin evidencia verificada'+$suffix)
 }
 Complete-TandaPaso 'ok'
 $result.stdout.TrimEnd("`r","`n").Replace("`r`n","`n")
}
function New-TandaRemoteMeasurement([string]$Root,[string]$Remote,$Measurement){
 $cli="$Remote/kit/bin/vantare-qa-license.exe"
 $qa=$Measurement.license
 $fingerprint=(Invoke-TandaSsh $Pc ('$ErrorActionPreference="Stop";if((Get-FileHash -LiteralPath "{0}" -Algorithm SHA256).Hash -ine "{1}"){{throw "QA_SIGN_CLI_UNVERIFIED"}}; & "{0}" fingerprint; if($LASTEXITCODE){{exit $LASTEXITCODE}}' -f $cli,$qa.cli_sha256) 120 'huella_cli').Trim()
 if($fingerprint -cnotmatch '\A[0-9a-f]{64}\z'){throw 'QA_FINGERPRINT_INVALID'}
 $session="$Remote/measurement-qa"
 Assert-TandaApprovedRegistry $Measurement.registry $qa.key_id
 $credential=New-TandaSignedCredential (Join-Path $Root 'bin/vantare-qa-license.exe') $fingerprint $qa.key_id $qa.cli_sha256
 try{
  $null=Invoke-TandaSsh $Pc ('$ErrorActionPreference="Stop"; if(@(Get-ChildItem -LiteralPath "{0}" -Force).Count){{throw "QA_SESSION: measurement-qa no esta vacia"}}; [IO.File]::WriteAllText("{0}/registry.txt","{1}")' -f $session,$Measurement.registry) 120 'sesion_qa_vacia'
  if(Invoke-TandaScp @($credential,"$($Pc):$session/credential.json") 120 'copia_credencial'){throw 'QA_TRANSFER_FAILED: copia de credencial'}
  if(Invoke-TandaScp @($CorpusQA,"$($Pc):$session/corpus.tar.gz") 900 'copia_corpus'){throw 'QA_TRANSFER_FAILED: copia de corpus'}
  # measurement-qa es solo de administradores: lo copiado queda a nombre de Administradores y el trabajador solo lo lee.
  $null=Invoke-TandaSsh $Pc (New-TandaSealKitCode $Remote 'measurement-qa') 600 'sellado_medicion'
 }finally{Remove-Item -LiteralPath $credential -ErrorAction Stop}
 $session
}
function Read-TandaWorkerLicense([string]$Root){
 $absolute=[IO.Path]::GetFullPath($Root).Replace('\','/')
 if($absolute -cnotmatch '\AC:/VantareQA/tanda-\d{8}T\d{6}Z/kit\z' -or
    [IO.Path]::GetFullPath($Salida).Replace('\','/') -cne ($absolute -replace '/kit$','/evidence')){
  throw 'QA_MEASUREMENT_LICENSE_MISSING: rutas de trabajador fuera de QA'
 }
 Assert-TandaLicensePath $absolute
 # Base, tanda, kit y salida-elevada solo de administradores; evidencia y sesiones escribibles por el trabajador (por SID).
 Assert-TandaWorkspace $Root $Salida
 $manifest=Assert-TandaInputs $Root
 Assert-TandaMeasurementPreset $manifest
 $session=Join-Path (Split-Path $Root -Parent) 'measurement-qa'
 if(-not $SesionMedicionQA -or [IO.Path]::GetFullPath($SesionMedicionQA) -ine [IO.Path]::GetFullPath($session)){
  throw 'QA_MEASUREMENT_LICENSE_MISSING: sesión de licencia fuera de la raíz QA'
 }
 $license=Read-TandaMeasurementFiles $Root $session $manifest
 $script:CorpusQA=$license.corpus
 $license
}
function Read-TandaMeasurementFiles([string]$Root,[string]$Session,$Manifest){
 Assert-TandaLicensePath $session
 $qa=$manifest.qa_license
 $public=Join-Path $session 'registry.txt'
 Assert-TandaLicensePath $public
 if((Get-FileHash -LiteralPath $public -Algorithm SHA256).Hash -ine $qa.registry_sha256){throw 'QA_KEY_NOT_APPROVED: registro distinto de CI'}
 $registry=[IO.File]::ReadAllText($public)
 Assert-TandaApprovedRegistry $registry $qa.key_id
 $credential=Join-Path $session 'credential.json'
 Assert-TandaTransferKey $credential $qa.key_id
 $cli=Join-Path $Root 'bin/vantare-qa-license.exe'
 Assert-TandaLicensePath $cli
 if((Get-FileHash -LiteralPath $cli -Algorithm SHA256).Hash -ine $qa.cli_sha256){throw 'QA_SIGN_CLI_UNVERIFIED'}
 $corpus=Join-Path $session 'corpus.tar.gz'
 Assert-TandaLicensePath $corpus
 if((Get-FileHash -LiteralPath $corpus -Algorithm SHA256).Hash -ine $manifest.external_corpus.sha256){throw 'QA_PACKAGE_RECEIPT: corpus remoto distinto'}
 @{cli=$cli;credential=$credential;registry=$registry;key_id=$qa.key_id;corpus=$corpus}
}
# Limpieza ELEVADA (la ejecuta el servidor por SSH): solo donde escribe lo elevado, measurement-qa (carpeta solo de
# administradores: isaac no puede cambiarla por un mount point). qa-core es del trabajador (isaac escribe ahí): lo elevado NO
# recorre ni borra nada en ella; solo comprueba que el trabajador la dejó vacía.
function Clear-TandaMeasurementFiles {
 param([string]$SessionRoot)
 $root=[IO.Path]::GetFullPath($SessionRoot)
 # qa-core NO se toca aqui (es del trabajador): mas abajo se fija y se cuenta sobre el handle, sin Test-Path ni Get-Item.
 foreach($dir in @([IO.Path]::GetDirectoryName($root),$root,(Join-Path $root 'measurement-qa'))){
  if((Test-Path -LiteralPath $dir) -and ((Get-Item -LiteralPath $dir -Force).Attributes -band [IO.FileAttributes]::ReparsePoint)){throw 'QA_PROFILE_CLEANUP: enlace en sesion QA'}
 }
 $session=Join-Path $root 'measurement-qa'
 foreach($name in 'credential.json','registry.txt','corpus.tar.gz'){
  $file=Join-Path $session $name
  if(Test-Path -LiteralPath $file -PathType Leaf){Remove-Item -LiteralPath $file -Force}
 }
 if((Test-Path -LiteralPath $session -PathType Container) -and @(Get-ChildItem -LiteralPath $session -Force).Count){throw 'QA_PROFILE_CLEANUP: quedo material en measurement-qa'}
 # qa-core es del trabajador: se fija la cadena sin seguir enlaces (un junction puesto tras la comprobacion de arriba no se sigue).
 if(-not ('TandaFs' -as [type])){Add-Type -TypeDefinition (Get-TandaFsSource)}
 $pin=$null
 try{$pin=[TandaFs]::OpenDirectory($root,'qa-core')}
 catch{
  # Por TIPO de error, no por su texto: una qa-core inexistente se tolera; un enlace o cualquier otro fallo, no.
  $e=$_.Exception;$kind=0;while($e){if($e.GetType().Name -ceq 'TandaFsException'){$kind=[int]$e.Kind;break};$e=$e.InnerException}
  if($kind -ne 1){throw ('QA_PROFILE_CLEANUP: '+$_.Exception.Message)}
 }
 if($pin){try{if([TandaFs]::CountEntries($pin)){throw 'QA_PROFILE_CLEANUP: qa-core sigue con el perfil del trabajador; lo limpia el propio trabajador'}}finally{$pin.Dispose()}}
}
# Limpieza del TRABAJADOR (Limited, isaac): sus perfiles QA, en una carpeta suya. Rechaza enlaces y no sigue ninguno.
function Clear-TandaWorkerProfiles {
 param([string]$SessionRoot)
 $root=[IO.Path]::GetFullPath($SessionRoot)
 foreach($dir in @([IO.Path]::GetDirectoryName($root),$root,(Join-Path $root 'qa-core'))){
  if((Test-Path -LiteralPath $dir) -and ((Get-Item -LiteralPath $dir -Force).Attributes -band [IO.FileAttributes]::ReparsePoint)){throw 'QA_PROFILE_CLEANUP: enlace en sesión QA'}
 }
 $profiles=Join-Path $root 'qa-core'
 if(Test-Path -LiteralPath $profiles -PathType Container){
  $item=Get-Item -LiteralPath $profiles -Force
  if($item.FullName -ine $profiles -or (Get-ChildItem -LiteralPath $profiles -Force -Recurse -Attributes ReparsePoint)){throw 'QA_PROFILE_CLEANUP: raíz de perfiles no verificable'}
  Get-ChildItem -LiteralPath $profiles -Force|Remove-Item -Recurse -Force
 }
}
# El trabajador borra su propia sesión aunque el servidor haya abortado o perdido el SSH.
function Invoke-TandaMeasurementWorker([string]$Root,[string]$Output,[string]$SessionRoot){
 $workerFailed=$false
 try{
  $license=Read-TandaWorkerLicense $Root
  Invoke-TandaWorker $Root $Output $license
 }catch{$workerFailed=$true;throw}
 finally{
  # El trabajador solo limpia lo suyo (qa-core); las credenciales de measurement-qa las retira el servidor.
  try{Clear-TandaWorkerProfiles $SessionRoot}
  catch{if(-not $workerFailed){throw};Write-Warning "Limpieza del trabajador: $($_.Exception.Message)"}
 }
}
function Remove-TandaRemoteMeasurement([string]$Remote,[string]$Task){
 if($Remote -cnotmatch '\AC:/VantareQA/tanda-\d{8}T\d{6}Z\z' -or $Task -cne ('Vantare-'+[IO.Path]::GetFileName($Remote))){throw 'QA_PROFILE_CLEANUP: sesión o tarea no autorizada'}
 $cleanup=(Get-Command Clear-TandaMeasurementFiles -CommandType Function).ScriptBlock.ToString()
 $null=Invoke-TandaSsh $Pc ((New-TandaFsPrelude)+@'
$ErrorActionPreference='Stop'
$deadline=[DateTime]::UtcNow.AddSeconds(25)
while((Get-ScheduledTask -TaskName '{0}' -ErrorAction SilentlyContinue).State -eq 'Running'){{
 if([DateTime]::UtcNow -ge $deadline){{throw 'QA_PROFILE_CLEANUP: trabajador propio aun activo'}}
 Start-Sleep -Milliseconds 200
}}
& {{ {1} }} '{3}'
if(@(Get-ChildItem -LiteralPath '{3}\measurement-qa' -Force).Count){{throw 'QA_PROFILE_CLEANUP: quedo material QA tras limpiar'}}
$pin=$null
try{{$pin=[TandaFs]::OpenDirectory('{3}','qa-core')}}catch{{$e=$_.Exception;$kind=0;while($e){{if($e.GetType().Name -ceq 'TandaFsException'){{$kind=[int]$e.Kind;break}};$e=$e.InnerException}};if($kind -ne 1){{throw}}}}
if($pin){{try{{if([TandaFs]::CountEntries($pin)){{throw 'QA_PROFILE_CLEANUP: quedo material QA tras limpiar'}}}}finally{{$pin.Dispose()}}}}
'@ -f $Task,$cleanup,$Remote,(ConvertTo-TandaRemoteRoot $Remote)) 180 'limpieza_medicion'
}
# Sonda del aborto (se ejecuta en el PC por SSH): estado de la tarea (sin fallar si no existe: en este PC Get-ScheduledTask devuelve $null sin error y
# `$i.LastRunTime.ToUniversalTime()` daba «No se puede llamar a un método en una expresión con valor NULL»), el error del trabajador y el contenido de la tanda.
function New-TandaAbortProbeCode([string]$Task,[string]$Remote){
 $probe=@'
$ErrorActionPreference='Stop';$r=[ordered]@{{}}
try{{$t=@(Get-ScheduledTask -TaskName '{0}' -ErrorAction SilentlyContinue)|Select-Object -First 1
if(-not $t){{$r.task_info=@{{existe=$false;motivo='la tarea no existe: no llego a registrarse o ya se retiro'}}}}
else{{$i=Get-ScheduledTaskInfo -TaskName '{0}' -ErrorAction SilentlyContinue;$last=$null
if($i -and $i.LastRunTime -is [datetime] -and $i.LastRunTime.Year -gt 2000){{$last=$i.LastRunTime.ToUniversalTime().ToString('o')}}
$r.task_info=@{{existe=$true;state=[string]$t.State;last_result=$(if($i){{$i.LastTaskResult}}else{{$null}});last_run_utc=$last}}}}}}catch{{$r.task_info_error=$_.Exception.Message}}
try{{$pin=[TandaFs]::OpenDirectory('{2}','diagnostico');try{{$t=[TandaFs]::ReadText($pin,'trabajador-error.json',65536);if($null -ne $t){{$r.worker=$t|ConvertFrom-Json}}}}finally{{$pin.Dispose()}}}}catch{{$r.worker_error=$_.Exception.Message}}
try{{if(Test-Path -LiteralPath '{1}'){{$r.remote_entries=@(Get-ChildItem -LiteralPath '{1}' -Force|ForEach-Object {{[IO.Path]::GetFileName($_.FullName)}})
$kit=Join-Path '{1}' 'kit';if(Test-Path -LiteralPath $kit){{$r.kit_items=@(Get-ChildItem -LiteralPath $kit -Recurse -Force -ErrorAction SilentlyContinue).Count}}}}}}catch{{$r.remote_entries_error=$_.Exception.Message}}
$r|ConvertTo-Json -Depth 5 -Compress
'@ -f $Task,$Remote,(ConvertTo-TandaRemoteRoot $Remote)
 (New-TandaFsPrelude)+$probe
}
# El servidor guarda siempre el motivo del aborto en D:, aunque el trabajador no haya creado evidencia.
# Solo mensajes propios, estado de la tarea y el error del trabajador: nunca credenciales ni rutas de custodia.
function Write-TandaServerAbort($ErrorRecord,[string]$Destination,[string]$Remote,[string]$Task){
 $exit=Get-Variable -Name LASTEXITCODE -Scope Global -ValueOnly -ErrorAction Ignore
 $record=[ordered]@{utc=[DateTime]::UtcNow.ToString('o');error=(Protect-TandaDiagnosticText $ErrorRecord.Exception.Message);last_exit_code=$exit;remote=$Remote;task=$Task;solo_cadena=[bool]$SoloCadena}
 # Donde se paro: el ultimo paso remoto (antes de la sonda, que es otro paso) y la lista de pasos.
 $record.ultimo_paso=Get-TandaPasoResumen
 $record.pasos=@($script:TandaPasos)
 # Una sola conexión (ConnectTimeout/ServerAlive acotados) para no retrasar la limpieza con el PC caído.
 $probe=New-TandaAbortProbeCode $Task $Remote
 try{
  $remoteInfo=(Invoke-TandaSsh $Pc $probe 60 'aborto_sonda')|ConvertFrom-Json -AsHashtable
  foreach($key in 'task_info','task_info_error','worker','worker_error','remote_entries','kit_items','remote_entries_error'){if($remoteInfo.Contains($key)){$record[$key]=$remoteInfo[$key]}}
 }catch{$record.task_info_error=$_.Exception.Message}
 # Barrido de huerfanos tambien al abortar (solo tandas ANTERIORES a esta): lo que encuentre y termine queda en aborto.json.
 $currentTanda=[IO.Path]::GetFileName($Remote)
 if($currentTanda -cmatch '\Atanda-\d{8}T\d{6}Z\z'){
  try{Add-TandaOrphans (Invoke-TandaSsh $Pc (New-TandaOrphanSweepCode $currentTanda) 60 'barrido_aborto') 'aborto'}catch{$record.barrido_error=$_.Exception.Message}
 }
 $record.huerfanos=@($script:TandaHuerfanos)
 foreach($key in 'task_info_error','worker_error','remote_entries_error'){if($record.Contains($key)){$record[$key]=Protect-TandaDiagnosticText ([string]$record[$key])}}
 if($record.Contains('worker') -and $record.worker -is [Collections.IDictionary]){
  foreach($key in @($record.worker.Keys)){$record.worker[$key]=Protect-TandaDiagnosticText ([string]$record.worker[$key])}
 }
 try{
  if(-not(Test-Path -LiteralPath $Destination)){$null=New-Item -ItemType Directory -Path $Destination}
  Write-TandaJson $record (Join-Path $Destination 'aborto.json')
  Write-Warning "Motivo del aborto guardado en $(Join-Path $Destination 'aborto.json')"
 }catch{Write-Warning "No se pudo guardar aborto.json: $($_.Exception.Message)"}
}
# Controlador elevado del sampler: lo lanza el servidor por SSH (cuenta dedicada) con su código por stdin y verificado por hash.
function Start-TandaServerController([string]$Root,$Manifest,[string]$Stamp){
 $payload=New-TandaControllerPayload $Root $Manifest "tanda-$Stamp" $LimiteUtc
 $command=New-TandaElevatedCommand (Get-TandaPayloadSha256 $payload)
 $ssh=(Get-Command ssh -CommandType Application|Select-Object -First 1).Source
 Start-TandaController -Payload $payload -Log (Join-Path ([IO.Path]::GetTempPath()) "vantare-controlador-$Stamp") -Ssh $ssh -SshArguments (Get-TandaControllerSshArguments $Pc $command)
}
# Cierra el controlador (EOF en su stdin), comprueba que no deja árbol elevado ni sesiones ETW y guarda su registro de SSH.
function Stop-TandaServerController($Handle,[string]$Remote,[string]$Destination){
 # 1) Parada por fichero (no depende de que sshd propague el EOF); si falla, el EOF de stdin sigue siendo el camino.
 try{$null=Invoke-TandaSsh $Pc (New-TandaControllerStopCode $Remote) 60 'parada_controlador'}
 catch{Write-Warning "No se pudo dejar la parada por fichero (se cierra por EOF): $($_.Exception.Message)"}
 # 2) EOF y espera a que termine (hasta 60 s) antes de matar ssh; 3) comprobacion de fin con el motivo de lo que quede.
 Close-TandaController $Handle 60
 $null=Invoke-TandaSsh $Pc (New-TandaControllerEndCheckCode $Remote 90) 150 'cierre_controlador'
 if(Test-Path -LiteralPath $Destination -PathType Container){
  foreach($stream in 'stdout','stderr'){
   $file=$Handle.log+'.'+$stream+'.txt'
   if(Test-Path -LiteralPath $file){Copy-Item -LiteralPath $file -Destination (Join-Path $Destination "controlador-ssh.$stream.txt")}
  }
 }
}
function Invoke-TandaServer([string]$Root,[hashtable]$Measurement){
 Assert-TandaCitaContinues
 Assert-TandaWindow $NoAntesUtc $LimiteUtc
 if(-not $SoloVisual -and -not $Measurement){Assert-TandaMachineRegistry}
 Assert-TandaPython $PythonExe -SyntaxOnly
 $manifest=Assert-TandaInputs $Root
 Assert-TandaToolsSource $manifest['tools_sha']
 if($UsuarioSsh -cne 'vantare-qa' -or $Pc -cne "vantare-qa@$script:TandaPcHost" -or $Usuario -cne 'isaac'){throw 'Destino/usuario fuera de autorización'}
 $sessionInfo=Invoke-TandaSsh $Pc (New-TandaPreflightCode) 120 'preflight'|ConvertFrom-Json -AsHashtable
 # El SID del trabajador es el del propietario de explorer.exe de la sesión interactiva, nunca el de la cuenta SSH.
 $workerSid=Assert-TandaConsoleSession $sessionInfo $Usuario
 # pwsh del trabajador: ruta absoluta del alias del perfil de isaac (vantare-qa no ve pwsh), validada por el preflight.
 $workerPwsh=Get-TandaWorkerPwsh $sessionInfo $workerSid
 $script:Sesion=[int]$sessionInfo.sessions[0]
 $stamp=[DateTime]::UtcNow.ToString('yyyyMMddTHHmmssZ')
 $remote="C:/VantareQA/tanda-$stamp"
 $remoteRoot=ConvertTo-TandaRemoteRoot $remote
 $destination=Join-Path $DestinoServidor "tanda-pc-$stamp-$($manifest.source_sha.Substring(0,9))"
 if(Test-Path -LiteralPath $destination){throw 'Destino de evidencia ya existe'}
 $script:TandaPasoLog=$destination+'.pasos.log';$script:TandaPasos.Clear();$script:TandaUltimoPaso=$null
 # Higiene: ninguna tarea Vantare* elevada (Highest) ajena; el sampler ya no usa tareas.
 $null=Invoke-TandaSsh $Pc (New-TandaTaskGuardCode) 120 'higiene_tareas'
 # Barrido de huerfanos de tandas ANTERIORES (procesos registrados por nosotros que siguen vivos); lo no registrado no se toca.
 $script:TandaHuerfanos.Clear()
 Add-TandaOrphans (Invoke-TandaSsh $Pc (New-TandaOrphanSweepCode "tanda-$stamp") 90 'barrido_huerfanos') 'inicio'
 $script:TandaActual="tanda-$stamp"
 # Disposición por SID creada ATÓMICA y asegurada ANTES de copiar nada (el kit llega a una carpeta ya solo-administradores).
 $null=Invoke-TandaSsh $Pc (New-TandaRemoteLayoutCode $remote $workerSid) 300 'disposicion'
 $task="Vantare-tanda-$stamp"
 $start=$NoAntesUtc;$end=$LimiteUtc
 $action="-NoProfile -WindowStyle Hidden -File $remote/kit/TANDA.ps1 -Modo Trabajador -Kit $remote/kit -Salida $remote/evidence -Sesion $Sesion -Usuario $Usuario -NoAntesUtc $start -LimiteUtc $end -PythonExe `"$PythonExe`""
 if($SoloVisual){$action+=' -SoloVisual'}
 $registered=@()
 $controller=$null
 $licenseCleaned=$false
 $failed=$false
 # Pasos del servidor registrados solo cuando ocurren de verdad (cadena-ok.json).
 $serverSteps=[ordered]@{sesion_unica='ok'}
 try {
  Assert-TandaCitaContinues
  # El kit se copia DENTRO de la carpeta ya asegurada: los hijos del kit, no el kit mismo.
  $kitEntries=@(Get-ChildItem -LiteralPath $Root -Force|ForEach-Object {$_.FullName})
  if(Invoke-TandaScp (@('-r')+$kitEntries+@("${Pc}:$remote/kit/")) 1800 'copia_kit'){throw 'Copia del kit falló o excedió el plazo; no apagar'}
  $null=Invoke-TandaSsh $Pc (New-TandaSealKitCode $remote) 900 'sellado_kit'
  $serverSteps.kit_copiado='ok'
  if($Measurement){
   $null=Assert-TandaMeasurementDeadline $MedicionAutorizadaHasta ([DateTimeOffset]::UtcNow)
   $session=New-TandaRemoteMeasurement $Root $remote $Measurement
   $serverSteps.huella_firma_transferencia='ok'
   $action+=" -MedicionAutorizadaHasta $MedicionAutorizadaHasta -SesionMedicionQA $session"
   if($SoloCadena){$action+=' -SoloCadena'}
  }
  # Controlador elevado del sampler (medición y cadena): lanzado por SSH, con su árbol copiado y verificado en el PC.
  if(-not $SoloVisual){
   Assert-TandaCitaContinues
   Start-TandaPaso 'arranque_controlador'
   try{$controller=Start-TandaServerController $Root $manifest $stamp}catch{Complete-TandaPaso 'error';throw}
   Complete-TandaPaso 'ok'
   $serverSteps.controlador_listo='ok'
  }
  Assert-TandaCitaContinues
  $null=Invoke-TandaSsh $Pc (New-TandaWorkerTaskCode $task $action $Usuario $workerPwsh) 120 'tarea_trabajador'
  $registered+=$task
  $serverSteps.tarea_trabajador='ok'
  do {
   if([DateTimeOffset]::UtcNow -ge [DateTimeOffset]::Parse($LimiteUtc)){throw 'Fin de ventana: no apagar'}
   Start-Sleep -Seconds 10
   if($controller -and $controller.process.HasExited){throw 'El controlador elevado del sampler terminó antes de tiempo; no apagar'}
   # El trabajador deja el archivo de la evidencia (y su marcador) en diagnostico/ cuando termina, también si abortó.
   $ready=Invoke-TandaSsh $Pc (New-TandaMarkerCode $remoteRoot) 60 'sondeo_evidencia'
   if($ready.Trim() -ne 'True'){
    $taskState=Invoke-TandaSsh $Pc "`$t=Get-ScheduledTask -TaskName '$task';`$i=Get-ScheduledTaskInfo -TaskName '$task';@{state=[string]`$t.State;code=`$i.LastTaskResult}|ConvertTo-Json -Compress" 60 'estado_tarea'|ConvertFrom-Json -AsHashtable
    if($taskState.state -ne 'Running' -and $taskState.code -ne 267009){throw "Trabajador no produjo evidencia: código $($taskState.code); no apagar"}
   }
  } until($ready.Trim() -eq 'True')
  # El archivo lo hizo el trabajador (diagnostico/ es suyo): el servidor lo abre UNA vez sin seguir enlaces y de ese mismo handle
  # saca el tamano (tope), el hash y una copia en privado/ (solo administradores, sin acceso para usuarios); el scp sale de esa copia.
  $archive="$remote/privado/evidence.tar"
  # Plazo explicito: copiar y hashear hasta 2 GB (el tope) puede tardar; 1800 s como maximo.
  $expected=Invoke-TandaSsh $Pc (New-TandaArchiveCopyCode $remoteRoot $script:TandaMaxEvidenceBytes) 1800 'copia_archivo_evidencia'
  if($expected.Trim() -cnotmatch '\A[0-9a-f]{64}\z'){throw 'Copia de evidencia no verificada: hash remoto inesperado; no apagar'}
  $temp=Join-Path $DestinoServidor ('.tanda-'+$stamp+'.tar')
  if(Test-Path -LiteralPath $temp){throw 'Descarga temporal ya existe'}
  $copyFailed=[bool](Invoke-TandaScp @("${Pc}:$archive",$temp) 1800 'descarga_evidencia')
  try{$null=Invoke-TandaSsh $Pc "Remove-Item -LiteralPath '$remoteRoot\privado\evidence.tar' -Force" 60 'retirada_copia_temporal'}catch{Write-Warning "No se pudo retirar la copia temporal del archivo: $($_.Exception.Message)"}
  if($copyFailed -or (Get-Item -LiteralPath $temp).Length -gt $script:TandaMaxEvidenceBytes -or (Get-FileHash -LiteralPath $temp -Algorithm SHA256).Hash -ine $expected.Trim()){throw 'Copia de evidencia no verificada: no apagar'}
  Expand-TandaEvidence $temp $destination
  foreach($file in (Read-TandaJson (Join-Path $destination 'evidence-hashes.json'))){
   $path=Resolve-TandaPath $destination $file.path
   if((Get-FileHash -LiteralPath $path -Algorithm SHA256).Hash -ine $file.sha256){throw 'Hash de evidencia incorrecto: no apagar'}
  }
  $serverSteps.evidencia_copiada_verificada='ok'
  $state=Read-TandaJson (Join-Path $destination 'estado.json')
  if($Measurement){Write-TandaJson $Measurement.authorization (Join-Path $destination 'autorizacion-medicion.json')}
  if($state.status -ne 'complete' -or -not $state.completed_without_error){throw 'Tanda abortada: evidencia copiada, no apagar'}
  if($SoloVisual -and ($state.scope -cne 'visual-lifecycle' -or $state.source_sha -cne $manifest.source_sha -or $state.measurements.Count -ne 0 -or $state.lifecycle -cne '4 passed; 0 failed' -or $state.captures.Count -ne (3*$manifest.captures.Count))){
   throw 'Evidencia visual/lifecycle incompleta o de otra tanda: no apagar'
  }
  # Integridad de resultados: cada fichero que produjo el sampler elevado (hashes.json, solo administradores) debe llegar
  # idéntico en la evidencia; el usuario no puede haber cambiado un CSV entre medias. Cadena y visual no miden rondas.
  if($Measurement -and -not $SoloCadena -and -not $SoloVisual){
   $elevated=Invoke-TandaSsh $Pc (New-TandaElevatedHashesCode $remote) 120 'hashes_elevados'|ConvertFrom-Json -AsHashtable
   Assert-TandaElevatedHashes $destination $elevated @($manifest.measurements|ForEach-Object {[string]$_.id})
   # resultado.json: el servidor lo recalcula desde los CSV verificados y la identidad del controlador, y lo compara.
   $serverPython=if($PythonServidorQA){$PythonServidorQA}else{'C:/Program Files/Python313/python.exe'}
   Assert-TandaPython $serverPython
   Assert-TandaServerAnalysis $destination @($manifest.measurements) $serverPython (Join-Path $Root 'tools/qa-overlays/medidas.py') (Get-TandaExpectedImages $manifest)
  }
  # Evidencia verificada: se cierra el controlador (EOF) y se comprueba que su árbol elevado y su TEMP ya no están en el PC.
  if($controller){Stop-TandaServerController $controller $remote $destination;$controller=$null}
  Assert-TandaCitaContinues
  if($Measurement -and $SoloCadena){
   $chain=$state['cadena']
   $required='install_credential_binding','nucleo_qa_live','politica_derechos','controlador_vivo','perfil_personal_sin_cambios'
   if($state.scope -cne 'measurement-qa-cadena' -or $state.source_sha -cne $manifest.source_sha -or $state.captures.Count -ne 0 -or
      @($state.measurements|Where-Object {$_}).Count -ne 0 -or $chain -isnot [Collections.IDictionary] -or
      @($required|Where-Object {-not $chain.Contains($_)}).Count -or @($chain.Values|Where-Object {$_ -cne 'ok'}).Count){
    throw 'Cadena QA incompleta: ningún paso puede faltar; no medir ni apagar'
   }
  }elseif($Measurement){
   if($state.scope -cne 'measurement-qa' -or $state.source_sha -cne $manifest.source_sha -or $state.captures.Count -ne 0 -or
      ($state.measurements.id -join ',') -cne ($manifest.measurements.id -join ',') -or
      @($state.measurements|Where-Object status -cne 'complete').Count){
    throw 'Evidencia de medición incompleta: no apagar'
   }
  }
  if($Measurement){
   # El trabajador puede estar terminando su propia limpieza: un reintento evita un falso aborto.
   # Si el reintento falla, es un aborto (aborto.json), nunca un paso «ok».
   try{Remove-TandaRemoteMeasurement $remote $task}
   catch{Write-Warning "Limpieza de medición (reintento): $($_.Exception.Message)";Remove-TandaRemoteMeasurement $remote $task}
   $licenseCleaned=$true
   $serverSteps.credencial_y_perfiles_retirados='ok'
  }
  # Cadena: todo hasta antes de medir, con la limpieza ya ejecutada y verificada; nunca ACK ni -Modo Apagar.
  if($SoloCadena){
   if($serverSteps.Count -ne 7){throw 'Cadena QA incompleta en el servidor: no medir ni apagar'}
   Write-TandaJson @{utc=[DateTime]::UtcNow.ToString('o');source_sha=$manifest.source_sha;rondas_medidas=0;apagado=$false;servidor=$serverSteps;trabajador=$state['cadena']} (Join-Path $destination 'cadena-ok.json')
   return 'COMPLETADO_CADENA_SIN_APAGADO'
  }
  # Sin apagado: evidencia copiada y verificada y credencial retirada; nunca ACK ni -Modo Apagar.
  if($SinApagado){return 'COMPLETADO_SIN_APAGADO'}
  # ACK solo tras verificar archivo y hashes de CADA fichero en servidor.
  $hash=(Get-FileHash -LiteralPath (Join-Path $destination 'evidence-hashes.json') -Algorithm SHA256).Hash
  # Sin ACK en disco: lo elevado no escribe bajo evidence/. La huella de la copia verificada va como ARGUMENTO de la tarea de apagado.
  if($hash -cnotmatch '\A[A-Fa-f0-9]{64}\z'){throw 'Huella de la copia inválida; no apagar'}
  $finish=$action.Replace('-Modo Trabajador','-Modo Apagar')+" -CopiaVerificada $hash"
  Assert-TandaCitaContinues
  $null=Invoke-TandaSsh $Pc (New-TandaWorkerFinishCode $task $finish $workerPwsh) 120 'apagado_tarea'
  $until=[DateTime]::UtcNow.AddSeconds(75)
  do {
   Start-Sleep -Seconds 1
   $ack=Invoke-TandaSsh $Pc (New-TandaWorkerFileReadCode $remoteRoot 'evidence' 'apagado.json' 4096) 15 'ack_apagado'   # cada sondeo con su plazo: los 75 s del bucle se cumplen
  } until($ack -or [DateTime]::UtcNow -ge $until)
  if(-not $ack){throw 'No hay confirmación interactiva de apagado; evidencia preservada'}
  $ack|Set-Content -LiteralPath (Join-Path $destination 'apagado.json') -Encoding utf8
  if(-not ($ack|ConvertFrom-Json -AsHashtable).accepted){throw 'Apagado rechazado por la comprobación interactiva'}
 }catch{
  $failed=$true
  Write-TandaServerAbort $_ $destination $remote $task
  throw
 }finally{
  # La limpieza nunca sustituye al error original; se reintenta al final, tras retirar las tareas.
  if($controller){
   try{Stop-TandaServerController $controller $remote $destination;$controller=$null}
   catch{if(-not $failed){throw};Write-Warning "No se pudo cerrar el controlador del sampler: $($_.Exception.Message)"}
  }
  if($Measurement -and -not $licenseCleaned){
   try{Remove-TandaRemoteMeasurement $remote $task;$licenseCleaned=$true}
   catch{Write-Warning "Limpieza de medición aplazada: $($_.Exception.Message)"}
  }
  foreach($name in $registered){
   try{$null=Invoke-TandaSsh $Pc "Unregister-ScheduledTask -TaskName '$name' -Confirm:`$false -ErrorAction SilentlyContinue" 60 'retirada_tarea'}
   catch{if(-not $failed){throw};Write-Warning "No se pudo retirar la tarea propia: $($_.Exception.Message)"}
  }
  if($Measurement -and -not $licenseCleaned){
   try{Remove-TandaRemoteMeasurement $remote $task}
   catch{Write-Warning "Limpieza de medición sin completar; el trabajador borra su sesión al terminar: $($_.Exception.Message)"}
  }
 }
}
function Invoke-TandaShutdown([string]$Root,[string]$Output){
 if($env:VANTARE_SIN_GRAFICOS -eq '1' -or $env:COMPUTERNAME -ieq 'SAPPHIREOS'){throw 'GRAPHICS_DISABLED: nunca apagar el servidor'}
 $result=@{accepted=$false;utc=[DateTime]::UtcNow.ToString('o')}
 try {
  Assert-TandaWindow $NoAntesUtc $LimiteUtc
  Assert-TandaSession $Sesion $Usuario
  Assert-TandaShutdownEvidence $Output $CopiaVerificada
  $result=Invoke-TandaShutdownCountdown {
   param($Arguments) & shutdown @Arguments
   if($LASTEXITCODE){throw 'shutdown rechazado'}
  } {
   & shutdown /a
   if($LASTEXITCODE){throw 'No se pudo cancelar shutdown'}
  } {
   Assert-TandaUnattended
   # No slow CIM query may delay the input watcher near the shutdown deadline.
   Assert-TandaNoGames -NamesOnly
  } {param($Milliseconds) Start-Sleep -Milliseconds $Milliseconds} {
   [Diagnostics.Stopwatch]::GetTimestamp()/[double][Diagnostics.Stopwatch]::Frequency
  }
 } catch {$result.error=$_.Exception.Message}
 Write-TandaJson $result (Join-Path $Output 'apagado.json')
}
function Assert-TandaCitaContinues {
 if(-not $CitaProgramada -and -not $MedicionAutorizadaHasta){return}
 $directory=Get-Item -LiteralPath 'D:/VantareServer/qa' -ErrorAction Stop
 if(-not $directory.PSIsContainer -or ($directory.Attributes -band [IO.FileAttributes]::ReparsePoint)){throw 'No se puede comprobar CITA-CANCELAR'}
 if(@($directory.EnumerateFileSystemInfos('CITA-CANCELAR')).Count){throw 'CITA-CANCELAR activo: no lanzar ni apagar'}
}
# La medición directa también admite dejar el PC encendido; sigue exigiendo su autorización.
if($SinApagado -and ($Modo -cne 'Servidor' -or -not ($SoloVisual -or $MedicionAutorizadaHasta))){throw 'SinApagado requiere Modo Servidor y SoloVisual o MedicionAutorizadaHasta'}
if($SoloCadena -and ($Modo -cnotin @('Servidor','Trabajador') -or $SoloVisual -or $CitaProgramada -or -not $MedicionAutorizadaHasta)){
 throw 'SoloCadena requiere la medición directa (Servidor/Trabajador con MedicionAutorizadaHasta), nunca visual ni cita'
}
if($SoloFunciones -or $ValidarEnlace){return}
if($CitaProgramada -and ($Modo -cne 'Servidor' -or -not $SoloVisual)){throw 'Cita programada requiere Servidor y SoloVisual'}
if($MedicionAutorizadaHasta -and ($SoloVisual -or $CitaProgramada -or $Modo -cnotin @('Servidor','Trabajador','Apagar'))){
 throw 'BLOCKED_MEASUREMENT_AUTHORIZATION: opción exclusiva de la medición directa'
}
if(-not $SoloVisual -and $Modo -in @('Servidor','Trabajador','Apagar')){
 $deadline=Assert-TandaMeasurementDeadline $MedicionAutorizadaHasta ([DateTimeOffset]::UtcNow)
 if([DateTimeOffset]::Parse($LimiteUtc) -gt $deadline){throw 'BLOCKED_MEASUREMENT_AUTHORIZATION: la tanda excede la autorización'}
}
switch($Modo){
 'Validar' {if(-not $SoloVisual){Assert-TandaMachineRegistry};$null=Assert-TandaInputs $Kit; 'PASS: entradas/rutas/hashes/TSV'}
 'Ensayo' {if(-not $Salida){throw 'Falta -Salida nueva'};Invoke-TandaDryRun $Kit $Salida}
 'VerificarCustodiaQA' {
  $manifest=Read-TandaJson (Join-Path $Kit 'manifiesto.json')
  if($manifest['scope'] -ceq 'measurement-qa'){
   $receipt=Assert-TandaPackageReceipt $Kit $manifest $ZipQA $ReciboPaqueteQA $CorpusQA
   if($ZipSha256QA -or $KeyIdQA -cne $receipt.qa_license.key_id){throw 'QA_PACKAGE_RECEIPT: usar solo el recibo externo y el key_id fijado'}
   $ZipSha256QA=$receipt.zip_sha256
  }
  if($SoloVisual -or -not $ZipQA -or $ZipSha256QA -cnotmatch '\A[0-9a-f]{64}\z' -or -not $LogsQA.Count){
   throw 'Se requieren árbol de medición, ZIP, SHA-256 verificado del ZIP y logs del ensayo'
  }
  $key=Get-TandaServerQaPrivatePath $KeyIdQA
  Assert-TandaPython $PythonExe
  # Use the operator's own checked-out script, never code from the package under scan.
  $scanner=Join-Path $PSScriptRoot 'preflight_privado.py'
  & $PythonExe -I $scanner --private-key $key --kit-zip $ZipQA --kit-zip-sha256 $ZipSha256QA $Kit @LogsQA
  if($LASTEXITCODE){throw 'QA_PRIVATE_PREFLIGHT_FAILED'}
 }
 'FirmarCredencialQA' {
  if($SoloVisual -or $env:VANTARE_SIN_GRAFICOS -eq '1'){throw 'QA_SIGN_FORBIDDEN: solo firma explícita, fuera de la tanda visual o del ensayo'}
  $image=Resolve-TandaPath $Kit 'bin/vantare-qa-license.exe'
  New-TandaSignedCredential $image $FingerprintQA $KeyIdQA $CliSha256QA
 }
 'Trabajador' {
  try{
   if(-not $Salida){throw 'Falta -Salida nueva'}
   if($SoloVisual){
    $absolute=[IO.Path]::GetFullPath($Kit).Replace('\','/')
    if($absolute -cnotmatch '\AC:/VantareQA/tanda-\d{8}T\d{6}Z/kit\z'){throw 'QA_WORKSPACE: raíz del trabajador visual fuera de QA'}
    Assert-TandaWorkspace $Kit $Salida
    Invoke-TandaWorker $Kit $Salida
   }else{
    $absolute=[IO.Path]::GetFullPath($Kit).Replace('\','/')
    if($absolute -cnotmatch '\AC:/VantareQA/tanda-\d{8}T\d{6}Z/kit\z'){throw 'QA_PROFILE_CLEANUP: raíz del trabajador fuera de QA'}
    Invoke-TandaMeasurementWorker $Kit $Salida ([IO.Path]::GetDirectoryName($absolute))
   }
  }catch{Write-TandaWorkerFailure $Kit $_;throw}
 }
 'Servidor' {
  $measurement=if(-not $SoloVisual){Get-TandaMeasurementContext $Kit}
  if($measurement){Write-Output ('AUTORIZACION_MEDICION '+($measurement.authorization|ConvertTo-Json -Compress))}
  Invoke-TandaServer $Kit $measurement
 }
 'Apagar' {if(-not $Salida){throw 'Falta salida de evidencia'};Invoke-TandaShutdown $Kit $Salida}
}
