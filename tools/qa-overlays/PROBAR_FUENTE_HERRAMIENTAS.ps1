# Las herramientas del kit (tools_sha) deben estar en nightly antes de lanzar la tanda (ISA-2365, revisión Opus P1-a).
# Repositorio git de prueba con una rama origin/nightly: ningún PC remoto, ningún SSH.
$ErrorActionPreference = 'Stop'
. "$PSScriptRoot/TANDA.ps1" -SoloFunciones
function Require([bool]$Condition, [string]$Message) { if (-not $Condition) { throw "FALLO: $Message" } }
function Test-Throws([scriptblock]$Block, [string]$Pattern) {
    try { & $Block | Out-Null; $false } catch { $_.Exception.Message -like $Pattern }
}
$sandbox = Join-Path ([IO.Path]::GetTempPath()) ('vantare-fuente-' + [guid]::NewGuid().ToString('N'))
$null = New-Item -ItemType Directory -Path $sandbox
try {
    $repo = Join-Path $sandbox 'repo'
    $null = New-Item -ItemType Directory -Path $repo
    function Invoke-Git { & git -C $repo -c user.name=prueba -c user.email=prueba@example.invalid @args 2>&1 | Out-Null; if ($LASTEXITCODE) { throw "git $($args -join ' ') falló" } }
    Invoke-Git init -q -b nightly
    Set-Content -LiteralPath (Join-Path $repo 'a.txt') 'a'
    Invoke-Git add -A; Invoke-Git commit -q -m a
    $inNightly = (& git -C $repo rev-parse HEAD).Trim()
    Invoke-Git update-ref refs/remotes/origin/nightly HEAD
    Invoke-Git switch -q -c provisional
    Set-Content -LiteralPath (Join-Path $repo 'a.txt') 'b'
    Invoke-Git add -A; Invoke-Git commit -q -m b
    $notMerged = (& git -C $repo rev-parse HEAD).Trim()
    $script:RepoEnsayo = $repo

    # Comportamiento: un tools_sha en nightly pasa; uno de una rama sin fusionar, inexistente o mal formado no.
    Assert-TandaToolsSource $inNightly
    Require (Test-Throws { Assert-TandaToolsSource $notMerged } 'TOOLS_UNVERIFIED*no pertenecen a nightly*') 'Un tools_sha de una rama sin fusionar se aceptó'
    Require (Test-Throws { Assert-TandaToolsSource ('f' * 40) } 'TOOLS_UNVERIFIED*') 'Un tools_sha inexistente se aceptó'
    foreach ($bad in @($null, '', 'abc', ('A' * 40), ($inNightly + 'x'), $inNightly.Substring(0, 39))) {
        Require (Test-Throws { Assert-TandaToolsSource $bad } 'TOOLS_UNVERIFIED*tools_sha válido*') "Un tools_sha mal formado se aceptó: '$bad'"
    }
    # Fusionada la rama en nightly, ya pasa (tras fusionar los PR, el kit resellado se puede lanzar).
    Invoke-Git update-ref refs/remotes/origin/nightly $notMerged
    Assert-TandaToolsSource $notMerged

    # Orden: el servidor lo comprueba antes del primer SSH/scp de Invoke-TandaServer.
    $errors = $null; $tokens = $null
    $ast = [System.Management.Automation.Language.Parser]::ParseFile("$PSScriptRoot/TANDA.ps1", [ref]$tokens, [ref]$errors)
    $function = $ast.FindAll({ param($n) $n -is [System.Management.Automation.Language.FunctionDefinitionAst] -and $n.Name -ceq 'Invoke-TandaServer' }, $true)[0]
    $commands = @($function.FindAll({ param($n) $n -is [System.Management.Automation.Language.CommandAst] }, $true))
    $guard = @($commands | Where-Object { $_.GetCommandName() -ceq 'Assert-TandaToolsSource' })
    $firstRemote = @($commands | Where-Object { $_.GetCommandName() -in 'Invoke-TandaSsh', 'scp' } | Sort-Object { $_.Extent.StartOffset })[0]
    Require ($guard.Count -eq 1 -and $guard[0].Extent.StartOffset -lt $firstRemote.Extent.StartOffset) 'Invoke-TandaServer debe comprobar tools_sha antes del primer SSH'
    'PASS: tools_sha debe estar en nightly (rama sin fusionar, inexistente o mal formado se rechazan; tras fusionarla pasa) y se comprueba antes del primer SSH'
}
finally {
    Remove-Item -LiteralPath $sandbox -Recurse -Force -ErrorAction SilentlyContinue
}
