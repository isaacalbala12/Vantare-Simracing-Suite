param([Parameter(Mandatory)][string]$Bin,[Parameter(Mandatory)][string]$EvidenceDirectory)
# The gate must look at the executables that travel in the package, Go ones
# included. Take the clean package's own executables, swap in ONE deliberately
# contaminated build at a time and require both gates (folder and ZIP) to refuse it.
$ErrorActionPreference='Stop'
. (Join-Path $PSScriptRoot 'no-qa.ps1')
$core=[IO.Path]::GetFullPath((Join-Path $PSScriptRoot '../../core-go'))
$root=[IO.Path]::GetFullPath($EvidenceDirectory)
if(Test-Path -LiteralPath $root){throw 'Contaminated-package evidence folder must be new.'}
$package=Join-Path $root 'payload/bin';$dirty=Join-Path $root 'contaminated'
[IO.Directory]::CreateDirectory($package)|Out-Null;[IO.Directory]::CreateDirectory($dirty)|Out-Null
$commands=[ordered]@{'vantare.exe'='vantare';'vantare-core.exe'='vantare-core';'vantare-services.exe'='vantare-services';'vantare-engineer.exe'='vantare-engineer';'vantare-hub.exe'='vantare-hub-host'}
foreach($name in $commands.Keys) {
    $info=@(& go version -m (Join-Path $Bin $name))
    if($LASTEXITCODE -or -not ($info -match "\spath\s+vantare/core/cmd/$($commands[$name])$").Count){throw "Not the Go executable the package must carry: $name"}
}
Copy-Item -Path (Join-Path $Bin '*.exe') -Destination $package
function Test-Gates {
    $verdicts=@()
    $zip=Join-Path $root 'package.zip'
    if([IO.File]::Exists($zip)){[IO.File]::Delete($zip)}
    [IO.Compression.ZipFile]::CreateFromDirectory((Join-Path $root 'payload'),$zip,[IO.Compression.CompressionLevel]::Fastest,$false)
    foreach($gate in @({Assert-NativeDistributionTree (Join-Path $root 'payload')},{Assert-NativeDistributionArchive $zip})) {
        try {& $gate;$verdicts+='admitted'}
        catch {if($_.Exception.Message -cne 'QA executable in distribution payload.'){throw};$verdicts+='refused'}
    }
    $verdicts -join ','
}
if((Test-Gates) -cne 'admitted,admitted'){throw 'The clean package was refused.'}
'Clean package with its Go executables admitted PASS'
$key='qa-rfc8032:11qYAYKxCrfVS_7TyWQHOg7hcvPapiMlrwIaaPcHURo'
$cases=@()
foreach($name in $commands.Keys){$cases+=,@($name,'qa_license',@('-tags=qa_license'),'')}
$cases+=,@('vantare-hub.exe','hubdev',@('-tags=hubdev'),'')
$cases+=,@('vantare-core.exe','test key',@(),"-X vantare/core/internal/rights.buildPublicKeys=$key")
$cases+=,@('vantare-services.exe','test key',@(),"-X vantare/core/internal/services.LicensePublicKeys=$key")
$before=@{};foreach($name in @('CGO_ENABLED','GOOS','GOARCH','GOFIPS140')){$before[$name]=[Environment]::GetEnvironmentVariable($name,'Process')}
Push-Location $core
try {
    $env:CGO_ENABLED='0';$env:GOOS='windows';$env:GOARCH='amd64';$env:GOFIPS140='v1.0.0'
    foreach($case in $cases) {
        $name,$what,$extra,$values=$case
        $bad=Join-Path $dirty $name
        # The same flags as compilar.sh, plus the contamination.
        & go build -trimpath @extra -ldflags "-s -w -H=windowsgui $values" -o $bad "./cmd/$($commands[$name])"
        if($LASTEXITCODE){throw "Contaminated build failed: $name ($what)"}
        Copy-Item -LiteralPath $bad -Destination (Join-Path $package $name) -Force
        $verdict=Test-Gates
        Copy-Item -LiteralPath (Join-Path $Bin $name) -Destination (Join-Path $package $name) -Force
        if($verdict -cne 'refused,refused'){throw "Contaminated package escaped: $name ($what): $verdict"}
        "Package with $name built with ${what}: folder and ZIP refused PASS"
    }
} finally {
    Pop-Location
    foreach($name in $before.Keys){[Environment]::SetEnvironmentVariable($name,$before[$name],'Process')}
}
if((Test-Gates) -cne 'admitted,admitted'){throw 'The restored package was refused.'}
