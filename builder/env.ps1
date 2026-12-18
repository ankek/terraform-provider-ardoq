# Shared helpers for the builder scripts. Dot-source it; do not run it.
#
#   . ./builder/env.ps1
#   Import-DotEnv            # read builder/.env (or $env:ENV_FILE) into the environment
#   Initialize-GpgKeyring    # optional: import GPG_PRIVATE_KEY_FILE into a temporary keyring
#   Remove-GpgKeyring        # call in a finally block after Initialize-GpgKeyring
#
# .env format: one KEY=VALUE per line. Blank lines and lines starting with #
# are ignored, an optional leading "export " is allowed, and values may be
# wrapped in single or double quotes. Nothing is evaluated. Variables already
# set in the environment win over the file.

function Get-BuilderRoot {
    $r = git rev-parse --show-toplevel 2>$null
    if ($LASTEXITCODE -eq 0 -and $r) { return $r.Trim() }
    return (Get-Location).Path
}

function Test-GitTracked([string]$Root, [string]$Path) {
    $saved = $PSNativeCommandUseErrorActionPreference
    $PSNativeCommandUseErrorActionPreference = $false
    try {
        git -C $Root ls-files --error-unmatch -- $Path *> $null
        return $LASTEXITCODE -eq 0
    } finally { $PSNativeCommandUseErrorActionPreference = $saved }
}

function Import-DotEnv {
    $root = Get-BuilderRoot
    $explicit = [bool]$env:ENV_FILE
    $file = if ($explicit) { $env:ENV_FILE } else { Join-Path $root 'builder/.env' }
    if (-not (Test-Path -LiteralPath $file -PathType Leaf)) {
        if ($explicit) { throw "ENV_FILE '$file' does not exist" }
        return
    }
    if (Test-GitTracked $root $file) {
        throw "$file is tracked by git; remove it from the index (git rm --cached) before storing secrets in it"
    }

    $n = 0; $loaded = 0
    foreach ($line in Get-Content -LiteralPath $file) {
        $n++
        if ($line -match '^\s*(#|$)') { continue }
        if ($line -notmatch '^\s*(export\s+)?([A-Za-z_][A-Za-z0-9_]*)\s*=\s*(.*)$') {
            throw "$file line ${n}: expected KEY=VALUE"   # never echo the line: it may hold a secret
        }
        $key = $Matches[2]; $val = $Matches[3]
        if ($val -match '^"(.*)"\s*$' -or $val -match "^'(.*)'\s*$") {
            $val = $Matches[1]
        } else {
            $val = ($val -replace '\s+#.*$', '').TrimEnd()
        }
        if (-not [Environment]::GetEnvironmentVariable($key)) {
            [Environment]::SetEnvironmentVariable($key, $val)
            $loaded++
        }
    }
    Write-Host "==> Loaded $loaded variable(s) from $([IO.Path]::GetRelativePath($root, $file))" -ForegroundColor Cyan
}

function Invoke-Gpg {
    # Runs gpg, feeding GPG_PASSPHRASE on stdin via loopback pinentry when set.
    # The passphrase is written to stdin directly: a PowerShell pipe would end it
    # with CRLF, which gpg would read as part of the passphrase.
    param([Parameter(ValueFromRemainingArguments)][string[]]$GpgArgs)
    if (-not $env:GPG_PASSPHRASE) { gpg @GpgArgs; return }

    $psi = [Diagnostics.ProcessStartInfo]::new((Get-Command gpg).Source)
    foreach ($a in @('--pinentry-mode', 'loopback', '--passphrase-fd', '0') + $GpgArgs) { $psi.ArgumentList.Add($a) }
    $psi.RedirectStandardInput = $true
    $psi.UseShellExecute = $false
    $p = [Diagnostics.Process]::Start($psi)
    $p.StandardInput.NewLine = "`n"
    $p.StandardInput.WriteLine($env:GPG_PASSPHRASE)
    $p.StandardInput.Close()
    $p.WaitForExit()
    if ($p.ExitCode -ne 0) { throw "gpg exited with code $($p.ExitCode)" }
}

function Initialize-GpgKeyring {
    if (-not $env:GPG_FINGERPRINT) { return }
    if (-not (Get-Command gpg -ErrorAction SilentlyContinue)) { throw 'GPG_FINGERPRINT is set but gpg is not installed' }
    if ($env:BUILDER_GPG_READY -eq '1') { return }

    if ($env:GPG_PRIVATE_KEY_FILE) {
        $root = Get-BuilderRoot
        $keyFile = if ([IO.Path]::IsPathRooted($env:GPG_PRIVATE_KEY_FILE)) { $env:GPG_PRIVATE_KEY_FILE } else { Join-Path $root $env:GPG_PRIVATE_KEY_FILE }
        if (-not (Test-Path -LiteralPath $keyFile -PathType Leaf)) { throw "GPG_PRIVATE_KEY_FILE '$env:GPG_PRIVATE_KEY_FILE' does not exist" }
        if (Test-GitTracked $root $keyFile) { throw 'GPG_PRIVATE_KEY_FILE is tracked by git; never commit a private key' }

        $script:BuilderGnupgHome = Join-Path ([IO.Path]::GetTempPath()) ("gnupg-" + [guid]::NewGuid().ToString('N'))
        New-Item -ItemType Directory -Path $script:BuilderGnupgHome | Out-Null
        # Git for Windows ships an MSYS gpg (...\usr\bin\gpg.exe) that only works with a
        # POSIX-style GNUPGHOME (/c/Users/...); Gpg4win needs the Windows path.
        $env:GNUPGHOME = if ((Get-Command gpg).Source -match '\\usr\\bin\\gpg(\.exe)?$') {
            $script:BuilderGnupgHome -replace '^([A-Za-z]):', { '/' + $_.Groups[1].Value.ToLower() } -replace '\\', '/'
        } else { $script:BuilderGnupgHome }
        Write-Host '==> Importing signing key into a temporary keyring' -ForegroundColor Cyan
        Invoke-Gpg --batch --quiet --import $keyFile
    }

    $saved = $PSNativeCommandUseErrorActionPreference
    $PSNativeCommandUseErrorActionPreference = $false
    gpg --batch --list-secret-keys $env:GPG_FINGERPRINT *> $null
    $found = $LASTEXITCODE -eq 0
    $PSNativeCommandUseErrorActionPreference = $saved
    if (-not $found) { throw 'No secret key for GPG_FINGERPRINT in the keyring (set GPG_PRIVATE_KEY_FILE or import the key)' }
    $env:BUILDER_GPG_READY = '1'
}

function Remove-GpgKeyring {
    if ($script:BuilderGnupgHome -and (Test-Path $script:BuilderGnupgHome)) {
        gpgconf --kill gpg-agent *> $null
        Remove-Item -Recurse -Force $script:BuilderGnupgHome -ErrorAction SilentlyContinue
        Remove-Item env:GNUPGHOME, env:BUILDER_GPG_READY -ErrorAction SilentlyContinue
        $script:BuilderGnupgHome = $null
    }
}

function Invoke-GpgSign([string]$File, [string]$Signature) {
    # Binary detached signature, as the Terraform Registry requires.
    Invoke-Gpg --batch --yes --local-user $env:GPG_FINGERPRINT --output $Signature --detach-sign $File
    $saved = $PSNativeCommandUseErrorActionPreference
    $PSNativeCommandUseErrorActionPreference = $false
    gpg --batch --quiet --verify $Signature $File *> $null
    $ok = $LASTEXITCODE -eq 0
    $PSNativeCommandUseErrorActionPreference = $saved
    if (-not $ok) { throw "Signature check failed for $File" }
}
