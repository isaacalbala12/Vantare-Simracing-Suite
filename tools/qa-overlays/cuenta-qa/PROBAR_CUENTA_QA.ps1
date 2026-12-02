#requires -Version 7
<#
Prueba de los scripts de la cuenta `vantare-qa` (ISA-2365). NO ejecuta nada de lo que toca el sistema: ni crea la cuenta, ni
lanza secedit, ni abre SSH, ni se conecta al PC de Isaac. Solo:
 1. analiza los dos scripts con el analizador de Windows PowerShell 5.1 (la versión del PC) y exige #requires 5.1, solo ASCII y
    la descripción de la cuenta dentro del límite de 48 caracteres de New-LocalUser;
 2. extrae del propio crear-cuenta-qa.ps1 la expresión que verifica los derechos y la evalúa en 5.1 con líneas de ejemplo en
    el formato de secedit: debe aceptar el SID y el NOMBRE (secedit exporta el nombre) y rechazar lo demás;
 3. comprueba que los hashes del PLAN coinciden con los ficheros.
Mutaciones: una copia del script sin la alternativa del nombre, otra sin la del SID y otra con la descripción larga deben fallar.
#>
$ErrorActionPreference = 'Stop'
$here = $PSScriptRoot
$ps51 = Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe'
function Require([bool]$Condition, [string]$Message) { if (-not $Condition) { throw "FALLO: $Message" } }
$work = Join-Path ([IO.Path]::GetTempPath()) ('prueba-cuenta-qa-' + [guid]::NewGuid().ToString('N'))
$null = New-Item -ItemType Directory -Path $work
try {
    # --- 1) sintaxis 5.1 -----------------------------------------------------------------------------------------------
    $parser = Join-Path $work 'sintaxis.ps1'
    @'
param([string]$Path)
$errors = $null; $tokens = $null
[void][System.Management.Automation.Language.Parser]::ParseFile($Path, [ref]$tokens, [ref]$errors)
if ($PSVersionTable.PSVersion.Major -ne 5) { 'VERSION:' + $PSVersionTable.PSVersion; exit 3 }
foreach ($e in $errors) { 'ERROR:' + $e.Message + '@' + $e.Extent.StartLineNumber }
exit $errors.Count
'@ | Set-Content -LiteralPath $parser -Encoding ASCII
    function Test-Syntax51([string]$Path) {
        $out = & $ps51 -NoProfile -NonInteractive -ExecutionPolicy Bypass -File $parser -Path $Path 2>&1
        [pscustomobject]@{ Ok = ($LASTEXITCODE -eq 0); Output = ($out -join '; ') }
    }
    foreach ($name in 'crear-cuenta-qa.ps1', 'quitar-cuenta-qa.ps1') {
        $path = Join-Path $here $name
        $bytes = [IO.File]::ReadAllBytes($path)
        Require ($bytes.Count -gt 0 -and -not ($bytes | Where-Object { $_ -gt 127 })) "$name no es ASCII (Windows PowerShell 5.1 lee sin BOM con la página ANSI)"
        $text = [Text.Encoding]::ASCII.GetString($bytes)
        Require ($text -cmatch '\A#requires -Version 5\.1') "$name no declara #requires -Version 5.1"
        $syntax = Test-Syntax51 $path
        Require $syntax.Ok "$name no pasa el análisis de Windows PowerShell 5.1: $($syntax.Output)"
    }
    # El analizador detecta un script roto (la prueba no es vacía).
    $broken = Join-Path $work 'roto.ps1'
    Set-Content -LiteralPath $broken -Value 'if(' -Encoding ASCII
    Require (-not (Test-Syntax51 $broken).Ok) 'El análisis 5.1 aceptó un script con sintaxis rota'

    # --- descripción de la cuenta ----------------------------------------------------------------------------------------
    function Get-AccountDescriptionLength([string]$Text) {
        $m = [regex]::Matches($Text, "-Description '([^']*)'")
        Require ($m.Count -eq 1) 'crear-cuenta-qa.ps1 debe pasar una sola -Description'
        $m[0].Groups[1].Value.Length
    }
    $create = [IO.File]::ReadAllText((Join-Path $here 'crear-cuenta-qa.ps1'))
    Require ((Get-AccountDescriptionLength $create) -le 48) 'La descripción de la cuenta pasa de 48 caracteres (New-LocalUser la rechaza)'
    $longDescription = $create.Replace("-Description 'Solo SSH con clave del servidor; sin consola'", "-Description 'Solo SSH con clave del servidor; sin consola de ningun tipo'")
    Require ($longDescription -cne $create -and (Get-AccountDescriptionLength $longDescription) -gt 48) 'La mutación de la descripción no se aplicó'

    # --- 2) verificación de derechos: nombre o SID ----------------------------------------------------------------------
    function Get-RightsPattern([string]$Text) {
        $candidates = @([regex]::Matches($Text, '\$_ -match "([^"]*)"') | ForEach-Object { $_.Groups[1].Value } | Where-Object { $_ -cne '^$right\s*=' })
        Require ($candidates.Count -eq 1) "Debe haber una sola verificación de derechos además de la lectura previa; hay $($candidates.Count)"
        $candidates[0]
    }
    $runner = Join-Path $work 'derechos.ps1'
    @'
param([string]$Pattern)
$name = 'vantare-qa'
$sid = 'S-1-5-21-111-222-333-1005'
function Check([string]$Right, [string]$Line) {
    $expanded = $ExecutionContext.InvokeCommand.ExpandString($Pattern.Replace('"', '`"').Replace('$right', '${right}'))
    [bool]($Line -match $expanded)
}
$right = 'SeDenyInteractiveLogonRight'
$cases = @(
    @('nombre solo',                 'SeDenyInteractiveLogonRight = vantare-qa',                                  $true),
    @('nombre entre otros',          'SeDenyInteractiveLogonRight = Guest,vantare-qa,*S-1-5-32-546',              $true),
    @('SID solo',                    'SeDenyInteractiveLogonRight = *S-1-5-21-111-222-333-1005',                  $true),
    @('SID entre otros',             'SeDenyInteractiveLogonRight = Guest,*S-1-5-21-111-222-333-1005',            $true),
    @('SID con espacios',            'SeDenyInteractiveLogonRight = Guest, *S-1-5-21-111-222-333-1005 , Otro',    $true),
    @('sin la cuenta',               'SeDenyInteractiveLogonRight = Guest,*S-1-5-32-546',                         $false),
    @('derecho vacio',               'SeDenyInteractiveLogonRight = ',                                            $false),
    @('nombre parecido',             'SeDenyInteractiveLogonRight = vantare-qa2',                                 $false),
    @('nombre con prefijo',          'SeDenyInteractiveLogonRight = xvantare-qa',                                 $false),
    @('SID con el mismo prefijo',    'SeDenyInteractiveLogonRight = *S-1-5-21-111-222-333-10055',                 $false),
    @('otro derecho (Remote)',       'SeDenyRemoteInteractiveLogonRight = vantare-qa',                            $false)
)
$failed = @()
foreach ($case in $cases) {
    if ((Check $right $case[1]) -ne $case[2]) { $failed += $case[0] }
}
$right = 'SeDenyRemoteInteractiveLogonRight'
if (-not (Check $right 'SeDenyRemoteInteractiveLogonRight = vantare-qa')) { $failed += 'Remote con nombre' }
if (-not (Check $right 'SeDenyRemoteInteractiveLogonRight = *S-1-5-21-111-222-333-1005')) { $failed += 'Remote con SID' }
if (Check $right 'SeDenyInteractiveLogonRight = vantare-qa') { $failed += 'Remote acepta el otro derecho' }
if ($failed.Count) { 'FALLAN: ' + ($failed -join ' | '); exit 1 }
'OK'
'@ | Set-Content -LiteralPath $runner -Encoding ASCII
    function Test-RightsPattern([string]$Text) {
        $pattern = Get-RightsPattern $Text
        $out = & $ps51 -NoProfile -NonInteractive -ExecutionPolicy Bypass -File $runner -Pattern $pattern 2>&1
        [pscustomobject]@{ Ok = ($LASTEXITCODE -eq 0); Output = ($out -join '; '); Pattern = $pattern }
    }
    $good = Test-RightsPattern $create
    Require $good.Ok "La verificación de derechos de crear-cuenta-qa.ps1 no acepta nombre y SID como debe: $($good.Output) (patrón: $($good.Pattern))"
    # Mutaciones: sin la alternativa del nombre (fallo real al crearla) y sin la del SID.
    $withoutName = $create.Replace('|$name)', ')')
    Require ($withoutName -cne $create) 'La mutación sin nombre no se aplicó'
    Require (-not (Test-RightsPattern $withoutName).Ok) 'Una verificación solo por SID pasó la prueba (el fallo real de creación)'
    $withoutSid = $create.Replace('\*$([regex]::Escape($sid))|', '')
    Require ($withoutSid -cne $create) 'La mutación sin SID no se aplicó'
    Require (-not (Test-RightsPattern $withoutSid).Ok) 'Una verificación solo por nombre pasó la prueba'
    $unanchored = $create.Replace('(,|$)"', '"')
    Require ($unanchored -cne $create) 'La mutación sin ancla final no se aplicó'
    Require (-not (Test-RightsPattern $unanchored).Ok) 'Una verificación sin ancla final aceptó un nombre o SID parecido'

    # --- 2b) comportamiento: clave en administrators_authorized_keys y derechos por nombre o SID ---------------------------
    function Invoke-Scenarios([string]$Crear, [string]$Quitar) {
        $dir = Join-Path $work ('esc-' + [guid]::NewGuid().ToString('N').Substring(0, 8))
        $null = New-Item -ItemType Directory -Path $dir
        $out = & $ps51 -NoProfile -NonInteractive -ExecutionPolicy Bypass -File (Join-Path $here 'ESCENARIOS_CUENTA_QA.ps1') -Crear $Crear -Quitar $Quitar -Trabajo $dir 2>&1
        [pscustomobject]@{ Ok = ($LASTEXITCODE -eq 0 -and ($out -join '') -ceq 'OK'); Output = ($out -join '; ') }
    }
    $quitarPath = Join-Path $here 'quitar-cuenta-qa.ps1'
    $crearPath = Join-Path $here 'crear-cuenta-qa.ps1'
    $res = Invoke-Scenarios $crearPath $quitarPath
    Require $res.Ok "Los escenarios de comportamiento de crear/quitar fallan: $($res.Output)"
    $quitar = [IO.File]::ReadAllText($quitarPath)
    $mutants = @(
        @{ n = 'crear sin salto de linea previo'; file = 'crear'; from = '$lead+$Line'; to = '$Line' },
        @{ n = 'quitar sin proteger la linea pegada y borrando por sufijo'; file = 'quitar'; from = "if(`$marked.Count -ne `$exact.Count){throw"; to = 'if($false){throw'; also = @(@("`$kept=@(`$lines|Where-Object {`$_ -cne `$exact[0]})", "`$kept=@(`$lines|Where-Object {`$_ -notmatch ' vantare-qa-servidor`$'})"), @('if($exact.Count -eq 0){return $false}', '')) },
        @{ n = 'quitar solo por SID'; file = 'quitar'; from = ' -or [string]::Equals($v,$Name,[StringComparison]::OrdinalIgnoreCase)'; to = '' },
        @{ n = 'quitar ignora el codigo de salida del export final'; file = 'quitar'; from = ";if(`$LASTEXITCODE){throw 'secedit export final'}"; to = '' }
    )
    foreach ($m in $mutants) {
        $source = if ($m.file -ceq 'crear') { [IO.File]::ReadAllText($crearPath) } else { $quitar }
        $mutated = $source.Replace($m.from, $m.to)
        foreach ($pair in @($m.also)) { if ($pair) { $mutated = $mutated.Replace($pair[0], $pair[1]) } }
        Require ($mutated -cne $source) "La mutación no se aplicó: $($m.n)"
        $copy = Join-Path $work ('mut-' + [guid]::NewGuid().ToString('N').Substring(0, 8) + '.ps1')
        [IO.File]::WriteAllText($copy, $mutated, [Text.Encoding]::ASCII)
        $r = if ($m.file -ceq 'crear') { Invoke-Scenarios $copy $quitarPath } else { Invoke-Scenarios $crearPath $copy }
        Require (-not $r.Ok) "Los escenarios aceptaron la mutación: $($m.n)"
    }

    # --- 3) hashes del PLAN ---------------------------------------------------------------------------------------------
    $plan = [IO.File]::ReadAllText((Join-Path $here 'PLAN-CUENTA-VANTARE-QA.md'))
    foreach ($name in 'crear-cuenta-qa.ps1', 'quitar-cuenta-qa.ps1') {
        $hash = (Get-FileHash -LiteralPath (Join-Path $here $name) -Algorithm SHA256).Hash.ToLowerInvariant()
        Require ($plan -match [regex]::Escape("``$name`` | ``$hash``")) "El PLAN no documenta el SHA-256 actual de $name ($hash)"
    }
    # La versión de crear que la raíz ejecutó en el PC es la anterior: su hash y que fue la ejecutada deben constar.
    Require ($plan -match [regex]::Escape('d3fdc315833ad99c39323126157d16be3a5bb440ecbf814f311f5aeac727aedb') -and $plan -match 'versi.n ejecutada') 'El PLAN no documenta el hash de la versión de crear ejecutada en el PC (d3fdc315…)'
    Require ($plan -match 'descripci.n de m.s de 48 caracteres' -and $plan -match 'nombre o por SID') 'El PLAN no documenta los dos fallos al crear la cuenta'
    Require ($plan -match 'riesgo residual' -and $plan -match 'regla de la herramienta') 'El PLAN no documenta el riesgo residual de la clave compartida con isaac'
    Require ($plan -match '97 bytes') 'El PLAN no documenta el caso observado de administrators_authorized_keys'
    'PASS: crear/quitar-cuenta-qa.ps1 analizan sin errores en Windows PowerShell 5.1, son ASCII, la descripción cabe en 48 caracteres, la verificación de derechos acepta nombre y SID (y rechaza parecidos), las mutaciones fallan y el PLAN lleva los hashes; nada se ejecutó en el PC'
}
finally {
    Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
}
