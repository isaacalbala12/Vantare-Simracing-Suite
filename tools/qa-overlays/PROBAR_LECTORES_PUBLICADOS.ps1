# Lo que PUBLICA lo elevado (sampler-result.json, CAPTURA-LISTA.json) lo lee el trabajador con UNA regla (ISA-2365, revision Opus v3):
# «existe pero esta vacio, parcial, es ilegible o le falta el campo» = «todavia no» y, si tras el plazo sigue igual, FALLO; NUNCA un valor
# por defecto (ni `[int]$null` = 0 = exito, ni `$null.code`). Prueba de comportamiento con ficheros de ronda falsos; sin PC ni SSH.
$ErrorActionPreference='Stop'
. "$PSScriptRoot/TANDA.ps1" -SoloFunciones
function Require([bool]$Condition,[string]$Message){if(-not $Condition){throw "FALLO: $Message"}}
$work=Join-Path ([IO.Path]::GetTempPath()) ('lectores-'+[guid]::NewGuid().ToString('N'));$null=New-Item -ItemType Directory $work
try{
 $handle=@{out=$work;closed=$false}
 $resultFile=Join-Path $work 'sampler-result.json'
 $readyDir=Join-Path $work 'muestreo';$null=New-Item -ItemType Directory $readyDir
 $readyFile=Join-Path $readyDir 'CAPTURA-LISTA.json'
 function Set-Content-Bytes([string]$Path,[string]$Text){[IO.File]::WriteAllText($Path,$Text,(New-Object Text.UTF8Encoding $false))}

 # ---- ausente: todavia no ----
 Require (-not (Test-TandaSamplerFinished $handle)) 'Sin sampler-result.json se dio por terminado'
 Require ($null -eq (Read-TandaSamplerReady $handle)) 'Sin CAPTURA-LISTA.json se dio por lista'

 # ---- existe pero NO es un resultado valido: «todavia no», nunca exito ----
 $invalid=[ordered]@{
  'vacio'='';'solo espacios'="  `r`n ";'llave abierta'='{';'JSON parcial'='{"code":';'sin code'='{}';'code nulo'='{"code":null}';
  'code texto'='{"code":"0"}';'code no numerico'='{"code":"abc"}';'code booleano'='{"code":false}';'code decimal'='{"code":0.5}';
  'es una lista'='[0]';'es un numero'='0';'solo finished'='{"finished":true}';
  'code enorme'='{"code":99999999999999999999}';'code long fuera de int'='{"code":4294967296}';'code negativo fuera de int'='{"code":-4294967296}';
  'clave repetida 0 y 3'='{"code":0,"code":3}';'clave repetida 3 y 0'='{"code":3,"code":0}'
 }
 foreach($name in $invalid.Keys){
  Set-Content-Bytes $resultFile $invalid[$name]
  Require (-not (Test-TandaSamplerFinished $handle)) "sampler-result.json «$name» se dio por terminado"
  $threw=$false;try{$null=Get-TandaSamplerExitCode $handle}catch{$threw=$true}
  Require $threw "Get-TandaSamplerExitCode devolvio un valor (exito por defecto) con sampler-result.json «$name»"
 }
 # Close-TandaSampler: con un resultado invalido, tras el plazo es FALLO (no exito); con code != 0 tambien.
 foreach($name in 'vacio','llave abierta','sin code','code no numerico'){
  Set-Content-Bytes $resultFile $invalid[$name]
  $probe=@{out=$work;closed=$false}
  $clock=[Diagnostics.Stopwatch]::StartNew()
  $threw=$false;try{Close-TandaSampler $probe 2}catch{$threw=$true}
  Require ($threw -and -not $probe.closed) "Close-TandaSampler no fallo tras el plazo con sampler-result.json «$name»"
  Require ($clock.Elapsed.TotalSeconds -lt 60) 'Close-TandaSampler no respeto el plazo (2 s)'
 }
 # ---- resultado valido ----
 Set-Content-Bytes $resultFile '{"code":0,"finished":true,"role":"PresentMon/ETW only"}'
 Require (Test-TandaSamplerFinished $handle) 'Un resultado valido no se dio por terminado'
 Require ((Get-TandaSamplerExitCode $handle) -eq 0) 'El codigo 0 no se leyo'
 $ok=@{out=$work;closed=$false};Close-TandaSampler $ok 2;Require $ok.closed 'Close-TandaSampler no cerro con un resultado valido'
 Set-Content-Bytes $resultFile '{"code":3,"finished":true}'
 Require ((Get-TandaSamplerExitCode $handle) -eq 3) 'El codigo 3 no se leyo'
 $bad=@{out=$work;closed=$false};$threw=$false;try{Close-TandaSampler $bad 2}catch{$threw=$true}
 Require $threw 'Un codigo distinto de 0 no fallo'
 # Un code NEGATIVO dentro de rango es un entero valido y distinto de 0: terminado, pero FALLO (nunca exito).
 Set-Content-Bytes $resultFile '{"code":-1,"finished":true}'
 Require ((Test-TandaSamplerFinished $handle) -and (Get-TandaSamplerExitCode $handle) -eq -1) 'Un code negativo no se leyo como tal'
 $negative=@{out=$work;closed=$false};$threw=$false;try{Close-TandaSampler $negative 2}catch{$threw=$true}
 Require $threw 'Un code negativo no fallo'
 # Un fichero que se completa DESPUES (parcial -> valido) cuenta como «todavia no» y luego como terminado.
 Set-Content-Bytes $resultFile '{"co'
 Require (-not (Test-TandaSamplerFinished $handle)) 'El fichero parcial se dio por terminado'
 Set-Content-Bytes $resultFile '{"code":0}'
 Require (Test-TandaSamplerFinished $handle) 'El fichero completo no se dio por terminado'

 # ---- CAPTURA-LISTA.json ----
 foreach($name in 'vacio','llave abierta','sin code'){
  Set-Content-Bytes $readyFile $(if($name -ceq 'sin code'){'{}'}else{$invalid[$name]})
  Require ($null -eq (Read-TandaSamplerReady $handle)) "CAPTURA-LISTA.json «$name» se dio por lista"
 }
 # `ready` ha de ser el booleano: «true», 1, null, una lista, un objeto o una clave repetida no son una respuesta (todavia no).
 foreach($text in '{"ready":"true"}','{"ready":1}','{"ready":"yes"}','{"ready":null}','{"ready":[true]}','{"ready":{"a":true}}','{"ready":true,"ready":false}','{"ready":false,"ready":true}','{"ready":"True"}','{"ready":2}'){
  Set-Content-Bytes $readyFile $text
  Require ($null -eq (Read-TandaSamplerReady $handle)) "CAPTURA-LISTA.json $text se dio por una respuesta valida"
 }
 Set-Content-Bytes $readyFile '{"ready":false}'
 $r=Read-TandaSamplerReady $handle;Require ($null -ne $r -and $r['ready'] -ne $true) 'ready:false debe leerse como no listo (y no como «todavia no»)'
 Set-Content-Bytes $readyFile '{"ready":true}'
 $r=Read-TandaSamplerReady $handle;Require ($null -ne $r -and $r['ready'] -eq $true) 'ready:true no se leyo'
 'PASS: sampler-result.json y CAPTURA-LISTA.json vacios, parciales, ilegibles, sin campo o con code no numerico cuentan como «todavia no» y, tras el plazo, como FALLO; ningun valor por defecto da exito'
}finally{
 Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
}
