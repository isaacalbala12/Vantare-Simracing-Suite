# La imagen del proceso medido la elige el TRABAJADOR (ISA-2365). MUESTREAR la bloquea al recibir su identidad (Lock-RootImage, TandaFs.LockFile)
# y comprueba su SHA-256 AL FINAL desde ese mismo handle (Assert-RootImageHash). Prueba de comportamiento con las funciones REALES de MUESTREAR.ps1
# (por AST) y TandaFs.cs, con el CLR de pwsh 7 y con el de Windows PowerShell 5.1 (test_compilar_tipos.ps1 la lanza con los dos). Sin ETW, sin
# PresentMon ni GPU. El ping que hace de «exe medido» acaba solo (8 intentos); no se termina ningun proceso.
$ErrorActionPreference='Stop'
function Require([bool]$Condition,[string]$Message){if(-not $Condition){throw "FALLO: $Message"}}
function Throws([scriptblock]$Block){try{$null=& $Block;$false}catch{$true}}
function New-RawLink([string]$Path,[string]$Target,[switch]$Directory){$flag=if($Directory){'/D'}else{''};$null=& cmd.exe /c "mklink $flag `"$Path`" `"$Target`" >NUL";if($LASTEXITCODE){throw "mklink fallo: $Path"}}
Add-Type -TypeDefinition ([IO.File]::ReadAllText((Join-Path $PSScriptRoot 'TandaFs.cs')))
$ast=[Management.Automation.Language.Parser]::ParseFile((Join-Path $PSScriptRoot 'MUESTREAR.ps1'),[ref]$null,[ref]$null)
foreach($name in 'Lock-RootImage','Assert-RootImageHash'){
 $function=$ast.Find({param($node) $node -is [Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -ceq $name},$true)
 Require ($null -ne $function) "MUESTREAR.ps1 no define $name"
 Invoke-Expression $function.Extent.Text
}
$work=Join-Path ([IO.Path]::GetTempPath()) ('imagen-raiz-'+[guid]::NewGuid().ToString('N'));$null=New-Item -ItemType Directory $work
$child=$null
try{
 $bin=Join-Path $work 'bin';$null=New-Item -ItemType Directory $bin
 $ping=Join-Path $env:SystemRoot 'System32\PING.EXE'
 # «bueno.exe»: el exe con el hash que declara el trabajador; distinto del medido (un byte mas; no se ejecuta nunca).
 $good=Join-Path $bin 'bueno.exe';Copy-Item -LiteralPath $ping -Destination $good
 $appender=[IO.File]::Open($good,'Append');$appender.WriteByte(0);$appender.Dispose()
 $goodHash=(Get-FileHash -LiteralPath $good -Algorithm SHA256).Hash.ToLowerInvariant()
 # El exe «medido»: una copia en ejecucion (como el overlay que lanza el trabajador).
 $measured=Join-Path $bin 'medido.exe';Copy-Item -LiteralPath $ping -Destination $measured
 $measuredHash=(Get-FileHash -LiteralPath $measured -Algorithm SHA256).Hash.ToLowerInvariant()
 $child=Start-Process -FilePath $measured -ArgumentList '-n','8','127.0.0.1' -PassThru -WindowStyle Hidden

 # --- bloqueo y comprobacion final desde el MISMO handle ---
 $lock=Lock-RootImage $measured
 try{
  # Durante la ronda no se puede renombrar, borrar ni sobrescribir la imagen, ni renombrar su carpeta (lo que haria el trabajador para
  # dejar otro exe con el hash declarado): cada intento FALLA.
  Require (Throws {Rename-Item -LiteralPath $measured -NewName 'aparte.exe'}) 'Se renombro la imagen bloqueada'
  Require (Throws {Remove-Item -LiteralPath $measured -Force}) 'Se borro la imagen bloqueada'
  Require (Throws {Copy-Item -LiteralPath $good -Destination $measured -Force}) 'Se sobrescribio la imagen bloqueada'
  Require (Throws {[IO.File]::OpenWrite($measured).Dispose()}) 'Se abrio para escribir la imagen bloqueada'
  Require (Throws {Rename-Item -LiteralPath $bin -NewName 'bin2'}) 'Se renombro la carpeta de la imagen bloqueada'
  Require (Test-Path -LiteralPath $measured) 'La imagen desaparecio'
  Assert-RootImageHash $lock $measuredHash                       # coincide: no lanza
  Assert-RootImageHash $lock $measuredHash.ToUpperInvariant()    # el hash declarado puede venir en mayusculas
  Require (Throws {Assert-RootImageHash $lock $goodHash}) 'Se acepto un hash distinto del declarado'
  Require (Throws {Assert-RootImageHash $lock ('0'*64)}) 'Se acepto un hash inventado'
 }finally{$lock.Dispose()}

 # --- control: SIN bloqueo el trabajador SI puede hacer el cambiazo, y la comprobacion antigua (Get-FileHash por ruta al final) lo daba por bueno ---
 $swap=Join-Path $work 'control';$null=New-Item -ItemType Directory $swap
 $evil=Join-Path $swap 'overlay.exe';Copy-Item -LiteralPath $ping -Destination $evil
 $evilRun=Start-Process -FilePath $evil -ArgumentList '-n','5','127.0.0.1' -PassThru -WindowStyle Hidden   # lo que se mide: este exe
 Rename-Item -LiteralPath $evil -NewName 'overlay-medido.exe'                                              # el trabajador lo aparta (se puede renombrar un exe en marcha)
 Copy-Item -LiteralPath $good -Destination $evil                                                           # y deja otro con el hash declarado
 $oldCheck=(Get-FileHash -LiteralPath $evil -Algorithm SHA256).Hash.ToLowerInvariant() -ceq $goodHash
 Require $oldCheck 'Control de la prueba: la comprobacion antigua (hash por ruta al final) deberia aceptar el cambiazo'
 $null=$evilRun.WaitForExit(30000)
 # Con el bloqueo, el cambiazo hecho DESPUES de bloquear falla (el hecho ANTES del bloqueo queda fuera de alcance: ver el comentario de Lock-RootImage).
 $locked=Join-Path $swap 'bloqueado.exe';Copy-Item -LiteralPath $ping -Destination $locked
 $lockedRun=Start-Process -FilePath $locked -ArgumentList '-n','5','127.0.0.1' -PassThru -WindowStyle Hidden
 $guard=Lock-RootImage $locked
 try{
  Require (Throws {Rename-Item -LiteralPath $locked -NewName 'apartado.exe'}) 'El bloqueo no impidio apartar la imagen medida'
  Require (Throws {Copy-Item -LiteralPath $good -Destination $locked -Force}) 'El bloqueo no impidio dejar otro exe en su sitio'
 }finally{$guard.Dispose()}
 $null=$lockedRun.WaitForExit(30000)

 # --- enlaces: la imagen o su ruta no pueden ser un enlace (no se sigue nada) ---
 New-RawLink (Join-Path $bin 'enlace.exe') $good
 Require (Throws {Lock-RootImage (Join-Path $bin 'enlace.exe')}) 'Se bloqueo una imagen que es un enlace simbolico'
 New-RawLink (Join-Path $work 'bin-red') '\\127.0.0.1\C$' -Directory
 Require (Throws {Lock-RootImage (Join-Path $work 'bin-red\x.exe')}) 'Se siguio un enlace a una ruta de red'
 $null=New-Item -ItemType Junction -Path (Join-Path $work 'bin-junction') -Target $bin
 Require (Throws {Lock-RootImage (Join-Path $work 'bin-junction\bueno.exe')}) 'Se siguio un junction'
 Require (Throws {Lock-RootImage '\\127.0.0.1\C$\Windows\System32\cmd.exe'}) 'Se acepto una ruta UNC'
 Require (Throws {Lock-RootImage '\\?\C:\Windows\System32\cmd.exe'}) 'Se acepto una ruta del espacio de objetos'
 Require (Throws {Lock-RootImage (Join-Path $bin '..\bin\bueno.exe')}) 'Se acepto una ruta con ..'
 (Get-Item -LiteralPath (Join-Path $work 'bin-junction') -Force).Delete();(Get-Item -LiteralPath (Join-Path $work 'bin-red') -Force).Delete()

 # --- si el trabajador YA tenia la imagen abierta con escritura, el bloqueo falla: la ronda es invalida, no se mide una imagen cambiable ---
 $open=Join-Path $bin 'abierto.exe';Copy-Item -LiteralPath $ping -Destination $open
 $worker=[IO.File]::Open($open,'Open','ReadWrite','ReadWrite')
 try{Require (Throws {Lock-RootImage $open}) 'Se bloqueo una imagen que el trabajador tenia abierta con escritura'}finally{$worker.Dispose()}
 $other=Lock-RootImage $open;$other.Dispose()
 # una imagen inexistente tambien falla
 Require (Throws {Lock-RootImage (Join-Path $bin 'no-existe.exe')}) 'Se bloqueo una imagen inexistente'
 "PASS: [$($PSVersionTable.PSVersion)] la imagen medida se bloquea sin seguir enlaces (no se puede renombrar, borrar ni sobrescribir durante la ronda), el hash se comprueba desde el mismo handle, y el cambiazo hecho despues de bloquear (el que aceptaba el hash por ruta al final) falla"
}finally{
 if($child){$null=$child.WaitForExit(30000)}
 foreach($path in Get-ChildItem -LiteralPath $work -Recurse -Force -Attributes ReparsePoint -ErrorAction SilentlyContinue){try{$path.Delete()}catch{}}
 Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
}
