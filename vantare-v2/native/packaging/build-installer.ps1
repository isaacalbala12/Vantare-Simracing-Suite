#requires -Version 5.1
[CmdletBinding(PositionalBinding=$false)]
param(
    [Parameter(Position=0,Mandatory)][string]$Version,
    [Parameter(Position=1,Mandatory)][string]$OutputDirectory,
    [Parameter(Position=2)][ValidateSet('Debug','Release')][string]$BuildProfile = 'Release',
    [ValidateSet('Rust','Go')][string]$Runtime='Rust',
    [switch]$TestInstaller,
    [Parameter(Position=3)][string]$ConfigFile,
    [Parameter(Position=4,Mandatory)][ValidateSet('nightly','testers','master','beta',IgnoreCase=$false)][string]$Channel,
    [Parameter(Position=5,ValueFromRemainingArguments)][string[]]$Defines = @()
)
Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'
$installerVersion=$Version; $installerOutput=$OutputDirectory; $installerProfile=$BuildProfile
. (Join-Path $PSScriptRoot 'build-tooling.ps1')
. (Join-Path $PSScriptRoot 'build-config.ps1')
. (Join-Path $PSScriptRoot 'no-qa.ps1')
$Version=$installerVersion; $OutputDirectory=$installerOutput; $BuildProfile=$installerProfile
foreach ($define in $Defines) { if ($define -ceq '/DTEST_INSTALLER') { $TestInstaller=$true } else { throw 'Define de instalador desconocido.' } }
if ($Version -cnotmatch '^(0|[1-9][0-9]{0,4})\.(0|[1-9][0-9]{0,4})\.(0|[1-9][0-9]{0,4})$' -or @($Version.Split('.') | Where-Object { [int]$_ -gt 65535 }).Count) { throw 'Versión inválida.' }
Assert-NativeDistributionConfigFile $Channel $ConfigFile
$output=Assert-BuildPath $OutputDirectory
$inBuildSlot=$env:VANTARE_INTERNAL_SETUP_STAGE -ceq $output
Remove-Item Env:VANTARE_INTERNAL_SETUP_STAGE -ErrorAction SilentlyContinue
if ($TestInstaller) {
    . (Join-Path $PSScriptRoot 'matrix/guard.ps1')
    $null=Assert-MatrixRoot $output
}
$archive=Join-Path $output 'vantare-native-amd64-package.zip'
if ($null -ne (Get-Item -LiteralPath (Join-Path $output 'VantareSetup.exe') -ErrorAction SilentlyContinue)) { throw 'No sobrescribir un Setup existente.' }
$oldLocal=$env:LOCALAPPDATA;$oldRoaming=$env:APPDATA
$oldTarget=$env:CARGO_TARGET_DIR
$previousConfig=Import-NativeBuildConfig $ConfigFile
try {
if($Channel -ieq 'beta'){Assert-NativeDistributionLicenseRegistry $env:VANTARE_LICENSE_PUBLIC_KEYS -Required}
# El canal del Setup es el del paquete (#2812): un ConfigFile de otro canal se rechaza.
if($env:VANTARE_BUILD_CHANNEL -and $env:VANTARE_BUILD_CHANNEL -cne $Channel){throw 'El ConfigFile es de otro canal.'}

if(-not $InBuildSlot){
    $forward=@('-Version',$Version,'-OutputDirectory',$output,'-BuildProfile',$BuildProfile,'-Channel',$Channel,'-Runtime',$Runtime)
    if($ConfigFile){$forward+=@('-ConfigFile',([IO.Path]::GetFullPath($ConfigFile)))}
    if($TestInstaller){$forward+='-TestInstaller'}
    $priorStage=$env:VANTARE_INTERNAL_SETUP_STAGE
    try{
        $env:VANTARE_INTERNAL_SETUP_STAGE=$output
        if($env:VANTARE_CARGO_QUEUE_OWNER){& $PSCommandPath -Version $Version -OutputDirectory $output -BuildProfile $BuildProfile -Channel $Channel -Runtime $Runtime -ConfigFile $ConfigFile -TestInstaller:$TestInstaller}
        else{
            & pwsh -NoProfile -File (Join-Path $PSScriptRoot '../scripts/compilar.ps1') pwsh -NoProfile -File $PSCommandPath @forward
            if($LASTEXITCODE){throw 'Falló Setup dentro del slot'}
        }
    }finally{$env:VANTARE_INTERNAL_SETUP_STAGE=$priorStage}
    return
}
if(-not $env:VANTARE_CARGO_QUEUE_OWNER -or -not $env:CARGO_TARGET_DIR){throw 'Setup exige el slot de compilación'}
$null=Test-BuildPackage $archive $Version $Channel
Assert-NativeDistributionArchive $archive -Registry $env:VANTARE_LICENSE_PUBLIC_KEYS
if($Runtime -eq 'Go'){
    $zip=[IO.Compression.ZipFile]::OpenRead($archive)
    try{
        if($null -eq $zip.GetEntry('bin/vantare-motor.exe')){throw 'Falta vantare-motor.exe en el paquete Go.'}
    }finally{$zip.Dispose()}
}
foreach($pair in @(@('VANTARE_NATIVE_DATA_ROOT','native'),@('LOCALAPPDATA','local'),@('APPDATA','roaming'))){
    $data=Join-Path $output ('.build-data/'+$pair[1])
    [IO.Directory]::CreateDirectory($data)|Out-Null
    [Environment]::SetEnvironmentVariable($pair[0],$data,'Process')
}
$native=Split-Path $PSScriptRoot
$saved=@{}
$names=@('VANTARE_VERSION','VANTARE_BUILD_CHANNEL','VANTARE_INSTALLER_ARCHIVE','VANTARE_INSTALLER_UNINSTALLER','VANTARE_INSTALLER_SHA256','VANTARE_INSTALLER_QA_OWNER_SID','CARGO_ENCODED_RUSTFLAGS','CARGO_TARGET_DIR')
foreach($name in $names){$saved[$name]=[Environment]::GetEnvironmentVariable($name,'Process')}
Push-Location $native
try {

    $env:VANTARE_VERSION=$Version
    # Test-BuildPackage ya comprobó que el manifiesto del ZIP declara este canal.
    $env:VANTARE_BUILD_CHANNEL=$Channel
    # Setup debe abrirse antes de instalar el payload, también sin VC Redist.
    # CRT estático del toolchain ya existente; no redistribuye otra dependencia.
    $staticFlags='-C'+[char]31+'target-feature=+crt-static'
    if($env:CARGO_ENCODED_RUSTFLAGS){$env:CARGO_ENCODED_RUSTFLAGS+=[char]31+$staticFlags}
    else{$env:CARGO_ENCODED_RUSTFLAGS=$staticFlags}
    if($TestInstaller){$env:VANTARE_INSTALLER_QA_OWNER_SID=[Security.Principal.WindowsIdentity]::GetCurrent().User.Value}
    else{Remove-Item Env:VANTARE_INSTALLER_QA_OWNER_SID -ErrorAction SilentlyContinue}
    $features=if($TestInstaller){'test-installer'}else{''}
    $base=@('build','-p','vantare-installer','--target','x86_64-pc-windows-msvc','--locked','--offline')
    if($BuildProfile -ceq 'Release'){$base+='--release'}
    $uninstallArgs=$base+@('--bin','vantare-uninstall')
    if($features){$uninstallArgs+=@('--features',$features)}
    & pwsh -NoProfile -File scripts/compilar.ps1 cargo @uninstallArgs
    if($LASTEXITCODE){throw 'Falló build del desinstalador.'}
    $target=Join-Path ([IO.Path]::GetFullPath($env:CARGO_TARGET_DIR)) 'x86_64-pc-windows-msvc'
    $dumpbin=Get-NativeDumpbin
    $uninstaller=Join-Path $output 'Uninstall.exe'
    Copy-Item -LiteralPath (Join-Path $target ($BuildProfile.ToLowerInvariant()+'/vantare-uninstall.exe')) -Destination $uninstaller
    Assert-NativeStaticCrt $uninstaller $dumpbin
    $env:VANTARE_INSTALLER_ARCHIVE=$archive
    $env:VANTARE_INSTALLER_UNINSTALLER=$uninstaller
    $env:VANTARE_INSTALLER_SHA256=Get-NativeHash $archive
    $setupFeatures='setup-payload'+$(if($features){','+$features}else{''})
    & pwsh -NoProfile -File scripts/compilar.ps1 cargo @base --bin vantare-setup --features $setupFeatures
    if($LASTEXITCODE){throw 'Falló build del Setup con payload.'}
    $setup=Join-Path $output 'VantareSetup.exe'
    Copy-Item -LiteralPath (Join-Path $target ($BuildProfile.ToLowerInvariant()+'/vantare-setup.exe')) -Destination $setup
    foreach($exe in @($setup,$uninstaller)){
        Assert-NativeDistributionBinary $exe
        Assert-NativeStaticCrt $exe $dumpbin
        $metadata=[Diagnostics.FileVersionInfo]::GetVersionInfo($exe)
        if($metadata.ProductName -cne 'Vantare' -or $metadata.ProductVersion -cne $Version){throw 'Metadatos PE del instalador incorrectos.'}
        [IO.File]::WriteAllText("$exe.sha256", "$(Get-NativeHash $exe)  $([IO.Path]::GetFileName($exe))`n",[Text.UTF8Encoding]::new($false))
    }
    Write-Output "Setup propio preparado: $setup"
} finally {
    Pop-Location
    foreach($name in $names){[Environment]::SetEnvironmentVariable($name,$saved[$name],'Process')}
}
} finally {
    Restore-NativeBuildConfig $previousConfig
    $env:CARGO_TARGET_DIR=$oldTarget
    $env:LOCALAPPDATA=$oldLocal;$env:APPDATA=$oldRoaming
}
