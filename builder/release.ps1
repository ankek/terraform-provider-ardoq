#Requires -Version 7
<#
.SYNOPSIS
  Build the Ardoq Terraform provider for all platforms and publish it as a GitHub release.

.EXAMPLE
  ./builder/release.ps1 -Version v1.2.3
  ./builder/release.ps1 -Version v1.3.0-rc.1 -Draft
  ./builder/release.ps1 -Version v1.2.3 -DryRun
  ./builder/release.ps1 -Version v1.2.3 -RequireSignature

.PARAMETER Version
  Semantic version with mandatory leading "v" (e.g. v1.2.3).
.PARAMETER Draft
  Create the GitHub release as a draft.
.PARAMETER DryRun
  Build and package into dist/ only; no tag, no release.
.PARAMETER SkipTests
  Skip "go vet" and "go test".
.PARAMETER RequireSignature
  Fail unless SHA256SUMS can be signed (the Terraform Registry requires it).

.NOTES
  Settings are read from builder/.env (see builder/.env.example); variables
  already set in the environment take precedence. $env:ENV_FILE picks another file.
    GITHUB_TOKEN          Token with "contents: write" on the repo. Falls back to
                          "gh auth token" when the GitHub CLI is installed.
    GPG_FINGERPRINT       Optional. Key used to sign the SHA256SUMS file
                          (required by the Terraform Registry).
    GPG_PRIVATE_KEY_FILE  Optional. Armored secret key to import into a temporary keyring.
    GPG_PASSPHRASE        Optional. Passphrase of the signing key.
  Requirements: git, go (and gpg when signing).
#>
[CmdletBinding()]
param(
    [Parameter(Mandatory, Position = 0)][string]$Version,
    [switch]$Draft,
    [switch]$DryRun,
    [switch]$SkipTests,
    [switch]$RequireSignature
)

$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true

$Name = 'terraform-provider-ardoq'
$Platforms = @('linux/amd64', 'linux/arm64', 'darwin/amd64', 'darwin/arm64', 'windows/amd64', 'windows/arm64')

function Write-Step([string]$Message) { Write-Host "==> $Message" -ForegroundColor Cyan }

# ---------------------------------------------------------------- arguments
if ($Version -cnotmatch '^v\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$') {
    throw "Invalid version '$Version': must be v<major>.<minor>.<patch>[-prerelease], e.g. v1.2.3"
}
$Tag = $Version
$Version = $Version.Substring(1)   # file names and main.version use the bare number
$Prerelease = $Version.Contains('-')

foreach ($tool in 'git', 'go') {
    if (-not (Get-Command $tool -ErrorAction SilentlyContinue)) { throw "$tool is not installed" }
}

$Root = (git rev-parse --show-toplevel).Trim()
Set-Location $Root
$Dist = Join-Path $Root 'dist'

. (Join-Path $Root 'builder/env.ps1')
Import-DotEnv

try {

    # ---------------------------------------------------------------- preflight
    Write-Step "Preflight checks for $Tag"
    if (git status --porcelain) { throw 'Working tree is not clean; commit or stash changes first' }
    $PSNativeCommandUseErrorActionPreference = $false
    git rev-parse -q --verify "refs/tags/$Tag" *> $null
    $tagExists = $LASTEXITCODE -eq 0
    $PSNativeCommandUseErrorActionPreference = $true
    if ($tagExists) { throw "Tag $Tag already exists locally" }

    $RemoteUrl = (git remote get-url origin).Trim()
    $RepoSlug = $RemoteUrl -replace '^(https?://[^/]+/|git@[^:]+:|ssh://git@[^/]+/)', '' -replace '\.git$', ''
    if ($RepoSlug -notmatch '^[^/]+/[^/]+$') { throw "Cannot parse owner/repo from origin URL: $RemoteUrl" }

    $Token = $env:GITHUB_TOKEN
    if (-not $DryRun) {
        git fetch --quiet origin
        if (git ls-remote --tags origin "refs/tags/$Tag") { throw "Tag $Tag already exists on origin" }
        if (-not (git branch -r --contains HEAD)) { throw 'HEAD is not pushed to origin; push your commit first' }

        if (-not $Token -and (Get-Command gh -ErrorAction SilentlyContinue)) {
            $Token = (gh auth token 2>$null)
        }
        if (-not $Token) { throw "GITHUB_TOKEN is not set (and no 'gh auth token' available)" }
    }

    if ($env:GPG_FINGERPRINT) {
        Initialize-GpgKeyring
    } elseif ($RequireSignature) {
        throw 'GPG_FINGERPRINT is not set; the Terraform Registry requires a signed SHA256SUMS'
    } else {
        Write-Warning 'GPG_FINGERPRINT not set; SHA256SUMS will not be signed (Terraform Registry requires a signature).'
    }

    # ---------------------------------------------------------------- checks
    if (-not $SkipTests) {
        Write-Step 'go vet / go test'
        go vet ./...
        Remove-Item env:TF_ACC -ErrorAction SilentlyContinue   # never run acceptance tests (they write to Ardoq) during a release
        go test ./...
    }

    # ---------------------------------------------------------------- build
    Write-Step "Building $Name $Version"
    if (Test-Path $Dist) { Remove-Item -Recurse -Force $Dist }
    New-Item -ItemType Directory -Force (Join-Path $Dist 'bin') | Out-Null
    $commitTime = [DateTimeOffset]::FromUnixTimeSeconds([long](git log -1 --format=%ct)).UtcDateTime

    $savedEnv = @{ CGO_ENABLED = $env:CGO_ENABLED; GOOS = $env:GOOS; GOARCH = $env:GOARCH }
    try {
        foreach ($p in $Platforms) {
            $os, $arch = $p -split '/'
            $ext = if ($os -eq 'windows') { '.exe' } else { '' }
            $out = Join-Path $Dist "bin/${os}_${arch}/${Name}_v${Version}${ext}"
            Write-Host "    $os/$arch"
            $env:CGO_ENABLED = '0'; $env:GOOS = $os; $env:GOARCH = $arch
            go build -trimpath -ldflags "-s -w -X main.version=$Version" -o $out .
            (Get-Item $out).LastWriteTimeUtc = $commitTime
        }
    } finally {
        foreach ($k in $savedEnv.Keys) { Set-Item "env:$k" $savedEnv[$k] }
    }

    # ---------------------------------------------------------------- package
    Write-Step 'Packaging'
    $Assets = @(go run ./builder/pack -name $Name -version $Version -bin (Join-Path $Dist 'bin') -out $Dist)
    $Sums = Join-Path $Dist "${Name}_${Version}_SHA256SUMS"

    if ($env:GPG_FINGERPRINT) {
        Write-Step "Signing SHA256SUMS with $env:GPG_FINGERPRINT"
        Invoke-GpgSign $Sums "$Sums.sig"
        $Assets += "$Sums.sig"
    }

    $Assets | ForEach-Object { Write-Host "    $([IO.Path]::GetRelativePath($Root, $_))" }

    if ($DryRun) {
        Write-Step 'Dry run complete; artifacts are in dist/. Nothing was tagged or published.'
        return
    }

    # ---------------------------------------------------------------- publish
    $Api = "https://api.github.com/repos/$RepoSlug"
    $Headers = @{
        Authorization          = "Bearer $Token"
        Accept                 = 'application/vnd.github+json'
        'X-GitHub-Api-Version' = '2022-11-28'
    }

    Write-Step "Tagging $Tag and pushing to origin"
    git tag -a $Tag -m "Release $Tag"
    git push origin "refs/tags/$Tag"

    try {
        Write-Step "Creating GitHub release $Tag on $RepoSlug"
        $body = @{
            tag_name               = $Tag
            name                   = $Tag
            draft                  = [bool]$Draft
            prerelease             = $Prerelease
            generate_release_notes = $true
        } | ConvertTo-Json
        $release = Invoke-RestMethod -Method Post -Uri "$Api/releases" -Headers $Headers -Body $body -ContentType 'application/json'
        $uploadUrl = $release.upload_url -replace '\{.*\}$', ''

        foreach ($f in $Assets) {
            $fileName = Split-Path $f -Leaf
            Write-Host "    uploading $fileName"
            Invoke-RestMethod -Method Post -Uri "${uploadUrl}?name=$([uri]::EscapeDataString($fileName))" `
                -Headers $Headers -InFile $f -ContentType 'application/octet-stream' | Out-Null
        }
    } catch {
        Write-Host "Release failed after the tag was pushed. To roll back:" -ForegroundColor Red
        Write-Host "  git push --delete origin $Tag; git tag -d $Tag" -ForegroundColor Red
        Write-Host "  (and delete the release on https://github.com/$RepoSlug/releases if it was created)" -ForegroundColor Red
        throw
    }

    Write-Step "Released ${Tag}: $($release.html_url)"
} finally {
    Remove-GpgKeyring
}
