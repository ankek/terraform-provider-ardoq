#Requires -Version 7
<#
.SYNOPSIS
  Publish the Ardoq Terraform provider to the public Terraform Registry.

.DESCRIPTION
  The registry has no upload API: it imports signed GitHub releases through a
  webhook that is created when you add the provider at registry.terraform.io
  once. This script therefore
    1. checks everything the registry requires (repo name, public repo,
       manifest, docs, RSA/DSA signing key that actually signs),
    2. runs builder/release.ps1 with a mandatory signature (never a draft),
    3. waits until the new version shows up in the registry.

.EXAMPLE
  ./builder/publish-registry.ps1 -Version v1.2.3 -Check
  ./builder/publish-registry.ps1 -Version v1.2.3

.PARAMETER Version
  Semantic version with mandatory leading "v" (e.g. v1.2.3).
.PARAMETER Check
  Only run the registry checks; build and publish nothing.
.PARAMETER SkipTests
  Skip "go vet" and "go test".
.PARAMETER NoWait
  Do not wait for the version to appear in the registry.

.NOTES
  Settings come from builder/.env (see builder/.env.example):
    GITHUB_TOKEN, GPG_FINGERPRINT (required), GPG_PRIVATE_KEY_FILE, GPG_PASSPHRASE,
    REGISTRY_NAMESPACE (default: GitHub owner), REGISTRY_WAIT_MINUTES (default: 15)
#>
[CmdletBinding()]
param(
    [Parameter(Mandatory, Position = 0)][string]$Version,
    [switch]$Check,
    [switch]$SkipTests,
    [switch]$NoWait
)

$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true

$Name = 'terraform-provider-ardoq'
$ProviderType = $Name -replace '^terraform-provider-', ''
$Registry = 'https://registry.terraform.io'

function Write-Step([string]$Message) { Write-Host "==> $Message" -ForegroundColor Cyan }
function Write-Ok([string]$Message) { Write-Host "    ok: $Message" -ForegroundColor Green }

if ($Version -cnotmatch '^v\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$') {
    throw "Invalid version '$Version': must be v<major>.<minor>.<patch>[-prerelease], e.g. v1.2.3"
}
$Tag = $Version
$Bare = $Version.Substring(1)

foreach ($tool in 'git', 'go') {
    if (-not (Get-Command $tool -ErrorAction SilentlyContinue)) { throw "$tool is not installed" }
}

$Root = (git rev-parse --show-toplevel).Trim()
Set-Location $Root
. (Join-Path $Root 'builder/env.ps1')
Import-DotEnv

function Test-VersionPublished([string]$Url, [string]$V) {
    try { return [bool]((Invoke-RestMethod -Uri "$Url/versions").versions | Where-Object version -eq $V) }
    catch { return $false }
}

try {
    # ------------------------------------------------------------ registry checks
    Write-Step "Terraform Registry checks for $Tag"

    $RemoteUrl = (git remote get-url origin).Trim()
    $RepoSlug = $RemoteUrl -replace '^(https?://[^/]+/|git@[^:]+:|ssh://git@[^/]+/)', '' -replace '\.git$', ''
    if ($RepoSlug -notmatch '^[^/]+/[^/]+$') { throw "Cannot parse owner/repo from origin URL: $RemoteUrl" }

    if (-not $env:GITHUB_TOKEN -and (Get-Command gh -ErrorAction SilentlyContinue)) {
        $env:GITHUB_TOKEN = (gh auth token 2>$null)
    }
    if (-not $env:GITHUB_TOKEN) { throw 'GITHUB_TOKEN is not set (put it in builder/.env)' }

    $headers = @{ Authorization = "Bearer $env:GITHUB_TOKEN"; Accept = 'application/vnd.github+json' }
    try { $repo = Invoke-RestMethod -Uri "https://api.github.com/repos/$RepoSlug" -Headers $headers }
    catch { throw "Cannot read repo $RepoSlug from GitHub (check GITHUB_TOKEN): $($_.Exception.Message)" }
    $owner = $repo.owner.login
    if ($repo.full_name -ne $RepoSlug) {
        throw "origin points at $RepoSlug but GitHub reports $($repo.full_name) (repo renamed?). Run: git remote set-url origin https://github.com/$($repo.full_name).git"
    }
    if ($repo.name -ne $Name) {
        throw "Repo is '$($repo.name)'; the registry would publish it as '$($repo.name -replace '^terraform-provider-', '')'. Rename it to '$Name' on GitHub (Settings > General), then: git remote set-url origin https://github.com/$owner/$Name.git"
    }
    Write-Ok "repository $($repo.full_name) -> provider '$ProviderType'"
    if ($repo.private) { throw "Repo $($repo.full_name) is private; the public registry only accepts public repositories" }
    Write-Ok 'repository is public'

    $Namespace = if ($env:REGISTRY_NAMESPACE) { $env:REGISTRY_NAMESPACE } else { $owner.ToLowerInvariant() }

    $manifest = Join-Path $Root 'terraform-registry-manifest.json'
    if (-not (Test-Path $manifest) -or -not ((Get-Content -Raw $manifest) -match '"6\.0"')) {
        throw 'terraform-registry-manifest.json is missing or does not declare protocol 6.0'
    }
    Write-Ok 'terraform-registry-manifest.json (protocol 6.0)'
    if (-not (Test-Path (Join-Path $Root 'docs/index.md'))) { throw "docs/index.md is missing; run 'make generate'" }
    Write-Ok 'docs/ present'
    if (git ls-files 'LICENSE*' 'LICENCE*') { Write-Ok 'LICENSE present' }
    else { Write-Warning 'No LICENSE file is committed; add one before publishing a public provider' }

    if (-not $env:GPG_FINGERPRINT) { throw 'GPG_FINGERPRINT is not set; the registry requires signed releases' }
    Initialize-GpgKeyring
    $sec = gpg --batch --with-colons --list-secret-keys $env:GPG_FINGERPRINT | Where-Object { $_ -like 'sec:*' } | Select-Object -First 1
    $algo = ($sec -split ':')[3]
    switch ($algo) {
        { $_ -in '1', '2', '3' } { Write-Ok 'signing key is RSA' }
        '17' { Write-Ok 'signing key is DSA' }
        default { throw "Signing key algorithm $algo is not supported; the registry accepts only RSA or DSA keys" }
    }
    $probe = New-TemporaryFile
    try {
        Set-Content -Path $probe -Value 'registry signing probe'
        try { Invoke-GpgSign $probe "$probe.sig" *> $null }
        catch { throw 'Test signature failed; check GPG_PASSPHRASE or gpg-agent' }
    } finally { Remove-Item $probe, "$probe.sig" -ErrorAction SilentlyContinue }
    Write-Ok "test signature with $env:GPG_FINGERPRINT"

    $ProviderUrl = "$Registry/v1/providers/$Namespace/$ProviderType"
    $registered = $false
    try {
        Invoke-RestMethod -Uri $ProviderUrl | Out-Null
        $registered = $true
        Write-Ok "provider $Namespace/$ProviderType exists in the registry"
    } catch {
        $code = $_.Exception.Response.StatusCode.value__
        if ($code -eq 404) {
            Write-Warning "Provider $Namespace/$ProviderType is not in the registry yet. After this release, add it once:"
            Write-Host "      1. Sign in at $Registry with GitHub ($owner)." -ForegroundColor Yellow
            Write-Host "      2. User Settings > Signing Keys: add the output of  gpg --armor --export $env:GPG_FINGERPRINT" -ForegroundColor Yellow
            Write-Host "      3. Publish > Provider: pick $($repo.full_name). The registry imports existing releases." -ForegroundColor Yellow
        } else {
            Write-Warning "Registry answered HTTP $code for $ProviderUrl"
        }
    }
    if ($registered -and (Test-VersionPublished $ProviderUrl $Bare)) {
        throw "Version $Bare is already published in the registry"
    }

    if ($Check) {
        Write-Step 'All registry checks passed. Nothing was built or published.'
        return
    }

    # ------------------------------------------------------------ release
    Write-Step "Building and publishing GitHub release $Tag (signed)"
    $releaseArgs = @{ Version = $Tag; RequireSignature = $true }
    if ($SkipTests) { $releaseArgs.SkipTests = $true }
    & (Join-Path $Root 'builder/release.ps1') @releaseArgs

    # ------------------------------------------------------------ wait
    if (-not $registered) {
        Write-Step "Release $Tag is on GitHub. Finish the one-time registry setup above to publish it."
        return
    }
    if ($NoWait) {
        Write-Step "Release $Tag is on GitHub; the registry imports it through its webhook."
        return
    }

    $minutes = if ($env:REGISTRY_WAIT_MINUTES) { [int]$env:REGISTRY_WAIT_MINUTES } else { 15 }
    $deadline = (Get-Date).AddMinutes($minutes)
    Write-Step "Waiting for $Namespace/$ProviderType $Bare in the registry"
    while (-not (Test-VersionPublished $ProviderUrl $Bare)) {
        if ((Get-Date) -ge $deadline) {
            Write-Warning "Version $Bare is not in the registry yet. Check the provider's settings page at"
            Write-Warning "$Registry/providers/$Namespace/$ProviderType (the webhook may need a manual resync)."
            exit 1
        }
        Start-Sleep -Seconds 30
    }
    Write-Step "Published: $Registry/providers/$Namespace/$ProviderType/$Bare"
} finally {
    Remove-GpgKeyring
}
