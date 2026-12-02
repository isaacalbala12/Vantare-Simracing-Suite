#requires -Version 5.1
<#
Escenarios de comportamiento de crear/quitar-cuenta-qa.ps1, ejecutados por PROBAR_CUENTA_QA.ps1 en Windows PowerShell 5.1.
Carga SOLO las funciones de los scripts (AST); no ejecuta su cuerpo. Los ficheros y el «secedit» son de prueba en una
carpeta temporal: no toca el sistema, la cuenta ni el PC de Isaac.
Imprime «OK» o «FALLAN: ...» y sale con 0/1.
#>
param([Parameter(Mandatory)][string]$Crear,[Parameter(Mandatory)][string]$Quitar,[Parameter(Mandatory)][string]$Trabajo)
$ErrorActionPreference = 'Stop'
function Get-FunctionTexts([string]$Path) {
    $errors = $null; $tokens = $null
    $ast = [System.Management.Automation.Language.Parser]::ParseFile($Path, [ref]$tokens, [ref]$errors)
    if ($errors.Count) { throw "No se pudo analizar $Path" }
    foreach ($f in $ast.FindAll({ param($n) $n -is [System.Management.Automation.Language.FunctionDefinitionAst] }, $true)) { $f.Extent.Text }
}
foreach ($text in @(Get-FunctionTexts $Crear) + @(Get-FunctionTexts $Quitar)) { Invoke-Expression $text }
$failed = New-Object System.Collections.Generic.List[string]
function Expect([bool]$Condition, [string]$Name) { if (-not $Condition) { $failed.Add($Name) } }
function Throws([scriptblock]$Block) { try { & $Block | Out-Null; $false } catch { $true } }

$isaac = 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIIsaacIsaacIsaacIsaacIsaacIsaacIsaacIsaacIsaac1 isaac@servidor'
$blob = 'AAAAC3NzaC1lZDI1NTE5AAAAIQaQaQaQaQaQaQaQaQaQaQaQaQaQaQaQaQaQaQaQaQaQaQaQaQ'
$ours = "ssh-ed25519 $blob vantare-qa-servidor"
$oursFrom = "from=`"100.64.1.2`" ssh-ed25519 $blob vantare-qa-servidor"
$sid = 'S-1-5-21-111-222-333-1005'
$name = 'vantare-qa'

# --- crear: Add-ServerKeyLine ------------------------------------------------------------------------------------
function New-KeysFile([string]$Name, [string]$Content) {
    $path = Join-Path $Trabajo $Name
    [IO.File]::WriteAllBytes($path, [Text.Encoding]::ASCII.GetBytes($Content))
    $path
}
function Read-Lines([string]$Path) { @([IO.File]::ReadAllText($Path) -split "`r?`n" | Where-Object { $_ -ne '' }) }
$p = New-KeysFile 'sin-salto.txt' $isaac                       # el fichero NO acaba en salto de linea
Add-ServerKeyLine $p $ours
$l = Read-Lines $p
Expect ($l.Count -eq 2 -and $l[0] -ceq $isaac -and $l[1] -ceq $ours) 'crear: sin salto final la clave nueva queda pegada a la de isaac'
$p = New-KeysFile 'con-salto.txt' ($isaac + "`r`n")
Add-ServerKeyLine $p $ours
$raw = [IO.File]::ReadAllText($p)
Expect ($raw -ceq ($isaac + "`r`n" + $ours + "`r`n")) 'crear: con salto final no debe dejar lineas en blanco'
$p = New-KeysFile 'solo-lf.txt' ($isaac + "`n")
Add-ServerKeyLine $p $ours
Expect (@(Read-Lines $p).Count -eq 2) 'crear: con salto LF final'
$p = Join-Path $Trabajo 'inexistente.txt'
Add-ServerKeyLine $p $oursFrom
Expect (@(Read-Lines $p).Count -eq 1 -and @(Read-Lines $p)[0] -ceq $oursFrom) 'crear: fichero inexistente'
$p = New-KeysFile 'vacio.txt' ''
Add-ServerKeyLine $p $ours
Expect ([IO.File]::ReadAllText($p) -ceq ($ours + "`r`n")) 'crear: fichero vacio'

# --- quitar: Remove-ServerKeyLine --------------------------------------------------------------------------------
$p = New-KeysFile 'q1.txt' ($isaac + "`r`n" + $ours + "`r`n")
Expect ((Remove-ServerKeyLine $p $ours) -eq $true -and @(Read-Lines $p).Count -eq 1 -and @(Read-Lines $p)[0] -ceq $isaac) 'quitar: linea exacta'
$p = New-KeysFile 'q2.txt' ($isaac + "`r`n" + $oursFrom + "`r`n")
Expect ((Remove-ServerKeyLine $p '') -eq $true -and @(Read-Lines $p).Count -eq 1 -and @(Read-Lines $p)[0] -ceq $isaac) 'quitar: sin linea exacta en el estado (version anterior de crear) por forma, con from='
$p = New-KeysFile 'q3.txt' ($isaac + "`r`n")
Expect ((Remove-ServerKeyLine $p $ours) -eq $false -and @(Read-Lines $p)[0] -ceq $isaac) 'quitar: sin la clave no cambia nada'
# Clave de QA pegada a la de isaac (el fichero no acababa en salto): NO se borra la linea de isaac.
$glued = $isaac + $ours
$p = New-KeysFile 'q4.txt' ($glued + "`r`n")
Expect (Throws { Remove-ServerKeyLine $p $ours }) 'quitar: una linea pegada debe abortar'
Expect ([IO.File]::ReadAllText($p) -ceq ($glued + "`r`n")) 'quitar: la linea pegada (con la clave de isaac) no se debe modificar'
$p = New-KeysFile 'q5.txt' ($glued + "`r`n")
Expect (Throws { Remove-ServerKeyLine $p '' }) 'quitar: una linea pegada debe abortar tambien sin linea exacta'
Expect ([IO.File]::ReadAllText($p) -ceq ($glued + "`r`n")) 'quitar: sin linea exacta, la linea pegada no se modifica'
$p = New-KeysFile 'q6.txt' ($ours + "`r`n" + $oursFrom + "`r`n" + $isaac + "`r`n")
Expect (Throws { Remove-ServerKeyLine $p '' }) 'quitar: dos lineas de QA deben abortar'
$p = New-KeysFile 'q7.txt' ($isaac + "`r`n" + $ours)             # la de QA es la ultima y sin salto
Expect ((Remove-ServerKeyLine $p $ours) -eq $true -and @(Read-Lines $p).Count -eq 1 -and @(Read-Lines $p)[0] -ceq $isaac) 'quitar: ultima linea sin salto'
$p = New-KeysFile 'q8.txt' ($isaac + "`r`n" + $ours.Replace('vantare-qa-servidor', 'vantare-qa-servidor-otra') + "`r`n")
Expect ((Remove-ServerKeyLine $p '') -eq $false) 'quitar: una marca distinta no es la nuestra'

# --- quitar: derechos por nombre o SID ---------------------------------------------------------------------------
Expect (Test-RightValueIsAccount 'vantare-qa' $sid $name) 'derechos: el nombre es la cuenta'
Expect (Test-RightValueIsAccount "*$sid" $sid $name) 'derechos: el SID es la cuenta'
Expect (-not (Test-RightValueIsAccount 'vantare-qa2' $sid $name)) 'derechos: un nombre parecido no es la cuenta'
Expect (-not (Test-RightValueIsAccount "*$sid`0" $sid $name)) 'derechos: SID con sufijo'
Expect (-not (Test-RightValueIsAccount '*S-1-5-21-111-222-333-10055' $sid $name)) 'derechos: otro SID con el mismo prefijo'
Expect (-not (Test-RightValueIsAccount 'NoExisteEstaCuenta9' $sid $name)) 'derechos: nombre irresoluble no es la cuenta'
$current = @('[Privilege Rights]',
    "SeDenyInteractiveLogonRight = Guest,$name,*S-1-5-32-546",
    "SeDenyRemoteInteractiveLogonRight = *$sid,Guest",
    'SeDenyNetworkLogonRight = *S-1-5-32-546')
$out = @(Get-RightsWithoutAccount $current $sid $name)
Expect ($out.Count -eq 2 -and $out[0] -ceq 'SeDenyInteractiveLogonRight = Guest,*S-1-5-32-546' -and $out[1] -ceq 'SeDenyRemoteInteractiveLogonRight = Guest') 'derechos: quita nombre y SID y conserva el resto'
Expect (Test-RightsHaveAccount $current $sid $name) 'derechos: detecta la cuenta'
Expect (-not (Test-RightsHaveAccount @("SeDenyInteractiveLogonRight = Guest", 'SeDenyRemoteInteractiveLogonRight = ') $sid $name)) 'derechos: sin la cuenta'
Expect (Test-RightsHaveAccount @("SeDenyInteractiveLogonRight = Guest", "SeDenyRemoteInteractiveLogonRight = $name") $sid $name) 'derechos: nombre en el segundo derecho'

# --- quitar: Remove-AccountRights con un «secedit» de prueba -----------------------------------------------------
$fake = Join-Path $Trabajo 'falso'
$system32 = Join-Path $fake 'System32'
$null = New-Item -ItemType Directory -Path $system32 -Force
Add-Type -OutputAssembly (Join-Path $system32 'secedit.exe') -OutputType ConsoleApplication -TypeDefinition @'
using System;using System.IO;using System.Linq;
public static class P{public static int Main(string[] a){
 string dir=Environment.GetEnvironmentVariable("FAKE_SECEDIT_DIR");string st=Path.Combine(dir,"state.inf");
 string cfg=null;for(int i=0;i<a.Length-1;i++)if(a[i]=="/cfg")cfg=a[i+1];
 if(a[0]=="/export"){int n=0;string cf=Path.Combine(dir,"count.txt");if(File.Exists(cf))n=int.Parse(File.ReadAllText(cf));n++;File.WriteAllText(cf,n.ToString());
  string fail=Environment.GetEnvironmentVariable("FAKE_FAIL_EXPORT");File.Copy(st,cfg,true);if(!string.IsNullOrEmpty(fail)&&int.Parse(fail)==n)return 1;return 0;}
 if(a[0]=="/configure"){var lines=File.ReadAllLines(cfg,System.Text.Encoding.Unicode).Where(l=>l.StartsWith("Se")).ToList();var cur=File.ReadAllLines(st).ToList();
  foreach(var l in lines){string r=l.Split('=')[0].Trim();cur.RemoveAll(x=>x.StartsWith(r));cur.Add(l);}File.WriteAllLines(st,cur);return 0;}
 return 2;}}
'@
function Invoke-FakeRemove([string[]]$State, [string]$FailExport) {
    $dir = Join-Path $Trabajo ('r' + [guid]::NewGuid().ToString('N').Substring(0, 8))
    $null = New-Item -ItemType Directory -Path $dir
    Set-Content -LiteralPath (Join-Path $dir 'state.inf') -Value $State -Encoding ASCII
    $savedRoot = $env:SystemRoot
    $env:SystemRoot = $fake; $env:FAKE_SECEDIT_DIR = $dir; $env:FAKE_FAIL_EXPORT = $FailExport
    try {
        $work = Join-Path $dir 'w'; $null = New-Item -ItemType Directory -Path $work
        $threw = $false
        try { Remove-AccountRights $work $sid $name } catch { $threw = $true }
        [pscustomobject]@{ Threw = $threw; State = @(Get-Content -LiteralPath (Join-Path $dir 'state.inf')) }
    } finally { $env:SystemRoot = $savedRoot; $env:FAKE_SECEDIT_DIR = $null; $env:FAKE_FAIL_EXPORT = $null }
}
$byName = @("SeDenyInteractiveLogonRight = Guest,$name", "SeDenyRemoteInteractiveLogonRight = $name,Guest")
$r = Invoke-FakeRemove $byName ''
Expect ((-not $r.Threw) -and -not ($r.State | Where-Object { $_ -match [regex]::Escape($name) })) 'Remove-AccountRights: la cuenta exportada por NOMBRE se quita (antes quedaba huérfana)'
Expect (($r.State | Where-Object { $_ -match 'Guest' }).Count -eq 2) 'Remove-AccountRights: conserva a los demas'
$orphan = @("SeDenyInteractiveLogonRight = Guest,*$sid", "SeDenyRemoteInteractiveLogonRight = *$sid")
$r = Invoke-FakeRemove $orphan ''
Expect ((-not $r.Threw) -and -not ($r.State | Where-Object { $_ -match [regex]::Escape($sid) })) 'Remove-AccountRights: el SID huerfano (cuenta ya borrada) se quita'
$r = Invoke-FakeRemove $byName '2'                                  # falla el export final
Expect $r.Threw 'Remove-AccountRights: un fallo del export final debe abortar (antes daba «quitados» en falso)'
$r = Invoke-FakeRemove $byName '1'
Expect $r.Threw 'Remove-AccountRights: un fallo del primer export debe abortar'

# --- orden en el script: derechos antes Y despues de borrar la cuenta ---------------------------------------------
$errors = $null; $tokens = $null
$ast = [System.Management.Automation.Language.Parser]::ParseFile($Quitar, [ref]$tokens, [ref]$errors)
$calls = @($ast.FindAll({ param($n) $n -is [System.Management.Automation.Language.CommandAst] -and $n.GetCommandName() -ceq 'Remove-AccountRights' }, $true))
$removeUser = @($ast.FindAll({ param($n) $n -is [System.Management.Automation.Language.CommandAst] -and $n.GetCommandName() -ceq 'Remove-LocalUser' }, $true))
Expect ($calls.Count -eq 2 -and $removeUser.Count -eq 1 -and $calls[0].Extent.StartOffset -lt $removeUser[0].Extent.StartOffset -and $calls[1].Extent.StartOffset -gt $removeUser[0].Extent.StartOffset) 'quitar: los derechos se quitan antes y se comprueban despues de borrar la cuenta'

if ($failed.Count) { 'FALLAN: ' + ($failed -join ' | '); exit 1 }
'OK'
