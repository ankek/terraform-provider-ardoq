# Building and releasing the provider

Releases are built and published from your machine with one of two equivalent scripts:

| Platform | Script |
|----------|--------|
| Linux / macOS / Git Bash on Windows | `builder/release.sh` |
| Windows (PowerShell 7+) | `builder/release.ps1` |

Each script builds the provider for every supported platform, sets the release version, packages the files in the layout the Terraform Registry expects, and publishes a GitHub release. There is no CI pipeline. You run the release yourself.

To publish to the public Terraform Registry, use `builder/publish-registry.sh` or `builder/publish-registry.ps1` instead. See [Publishing to the Terraform Registry](#publishing-to-the-terraform-registry).

## Secrets: `builder/.env`

All scripts read their settings from `builder/.env`. That file is git-ignored, and the scripts refuse to use it if git tracks it.

```bash
cp builder/.env.example builder/.env   # then fill in the values
```

| Variable | Used by | Purpose |
|----------|---------|---------|
| `GITHUB_TOKEN` | release, publish | creating the tag, release and uploads |
| `GPG_FINGERPRINT` | release (optional), publish (required) | key that signs `SHA256SUMS` |
| `GPG_PRIVATE_KEY_FILE` | release, publish | optional armored secret key, imported into a temporary keyring that is deleted after the run |
| `GPG_PASSPHRASE` | release, publish | optional passphrase for the key, passed to gpg on stdin |
| `REGISTRY_NAMESPACE` | publish | registry namespace (default: GitHub owner, lowercase) |
| `REGISTRY_WAIT_MINUTES` | publish | how long to wait for the version to appear (default 15) |
| `ARDOQ_API_TOKEN`, `ARDOQ_API_HOST`, `ARDOQ_ORG_LABEL`, `ARDOQ_TEST_*` | local testing, acceptance tests | see `builder/local-build.md` |

Rules:
- Variables already set in your shell override the file.
- `ENV_FILE=<path>` (`$env:ENV_FILE` in PowerShell) reads another file instead.
- Values are not evaluated, and error messages never print them.
- Keep the private key file outside the repo or in `builder/private/`, which is also git-ignored.

## Prerequisites

| Tool | Needed for | Notes |
|------|------------|-------|
| `git` | tagging, pushing | `origin` must point at the GitHub repo (HTTPS or SSH) |
| `go` | building and packaging | the version in `go.mod` or newer |
| `curl` | publishing (`release.sh` only) | `release.ps1` uses `Invoke-RestMethod` |
| PowerShell 7+ | `release.ps1` only | Windows PowerShell 5.1 is not supported |
| `gpg` | signing (required for the registry) | only when `GPG_FINGERPRINT` is set. Git Bash includes one. For the `.ps1` scripts, install Gpg4win or add `C:\Program Files\Git\usr\bin` to `PATH` |
| `gh` | (optional) | used for the token if `GITHUB_TOKEN` is not set |

## Required actions

### Once, before the first release

1. **Create a GitHub token** with write access to the repository's contents:
   - a fine-grained token with **Contents: Read and write** on this repo, or
   - a classic token with the `repo` scope, or
   - run `gh auth login` if you have the GitHub CLI. The scripts then use `gh auth token` automatically.
2. **Set up a GPG signing key** if you plan to publish to the Terraform Registry. The registry rejects releases without a signed `SHA256SUMS` file, and it only accepts **RSA or DSA** keys.
   ```bash
   gpg --full-generate-key                      # choose RSA, 4096 bits
   gpg --list-secret-keys --keyid-format LONG   # copy the fingerprint into GPG_FINGERPRINT
   gpg --armor --export <FINGERPRINT>           # add this public key in the Terraform Registry
   # optional: keep the key as a file and point GPG_PRIVATE_KEY_FILE at it
   gpg --armor --export-secret-keys <FINGERPRINT> > builder/private/signing-key.asc
   ```
   Put the passphrase in `GPG_PASSPHRASE`, or have `gpg-agent` cache it.
3. **Mind the provider name.** The public Terraform Registry derives the provider name from the repository name. `terraform-provider-ardoq-dev` would register as `ardoq-dev`. Rename the repo to `terraform-provider-ardoq` before publishing there. GitHub releases are not affected.
4. **Run the bash script from Git Bash on Windows.** If you type `bash` in PowerShell, it may start WSL bash, which fails with `go is not installed` unless Go is installed in WSL.

### Before every release

1. Commit all changes. The working tree must be clean.
2. Push the commit to `origin`. The script refuses to tag a commit that is not on GitHub.
3. Pick a version tag that does not exist yet, locally or on GitHub.
4. Check that `builder/.env` contains `GITHUB_TOKEN`, plus `GPG_FINGERPRINT` if you sign.

## Usage

The version **must** start with a lowercase `v` and follow semantic versioning: `v<major>.<minor>.<patch>[-prerelease]`.

```bash
builder/release.sh v1.2.3                  # build + publish
builder/release.sh v1.3.0-rc.1 --draft     # publish as a draft (pre-release because of "-rc.1")
builder/release.sh v1.2.3 --dry-run        # build + package only, nothing is tagged or published
builder/release.sh v1.2.3 --skip-tests     # skip go vet / go test
```

```powershell
./builder/release.ps1 -Version v1.2.3
./builder/release.ps1 -Version v1.3.0-rc.1 -Draft
./builder/release.ps1 -Version v1.2.3 -DryRun
./builder/release.ps1 -Version v1.2.3 -SkipTests
```

| Option (sh / ps1) | Effect |
|-------------------|--------|
| `--draft` / `-Draft` | creates the GitHub release as a draft |
| `--dry-run` / `-DryRun` | stops after packaging, leaving the artifacts in `dist/`; skips the token and remote checks |
| `--skip-tests` / `-SkipTests` | skips `go vet ./...` and `go test ./...` |
| `--require-signature` / `-RequireSignature` | fails if `SHA256SUMS` cannot be signed |

Versions with a pre-release suffix (e.g. `-rc.1`) are marked as **pre-release** on GitHub automatically.

## What the scripts do

1. **Validate the version.** A leading `v` is mandatory. The tag and release name use the version exactly as given (`v1.2.3`). The binary and file names use it without the `v` (`1.2.3`).
2. **Preflight:**
   - the working tree is clean
   - the tag is absent locally and on `origin`
   - `HEAD` is pushed
   - a token is available
   - `owner/repo` is derived from the `origin` URL
3. **Checks:** run `go vet ./...` and `go test ./...` (not the `TF_ACC` acceptance tests).
4. **Build:** cross-compile for `linux`, `darwin` and `windows` on `amd64` and `arm64` with `CGO_ENABLED=0`, `-trimpath`, and `-ldflags "-s -w -X main.version=<version>"`.
5. **Package** with `builder/pack` (a small Go helper, so both platforms produce identical output and Unix binaries keep their executable bit):
   - one zip per platform
   - a copy of `terraform-registry-manifest.json`
   - `SHA256SUMS`
   - a binary detached signature `SHA256SUMS.sig` if `GPG_FINGERPRINT` is set
6. **Publish** (skipped with dry run), only after everything has built:
   - create an annotated tag and push it to `origin`
   - create the GitHub release with auto-generated release notes
   - upload all artifacts

## Publishing to the Terraform Registry

The registry has no upload API. It imports signed GitHub releases through a webhook, which is created when you add the provider on registry.terraform.io. `publish-registry` checks the registry requirements, runs the release with a mandatory signature, and then waits for the version to appear.

```bash
builder/publish-registry.sh v1.2.3 --check    # checks only, publishes nothing
builder/publish-registry.sh v1.2.3            # signed release + wait for the registry
```
```powershell
./builder/publish-registry.ps1 -Version v1.2.3 -Check
./builder/publish-registry.ps1 -Version v1.2.3
```

Options: `--check`/`-Check`, `--skip-tests`/`-SkipTests`, `--no-wait`/`-NoWait`. Drafts are not offered, because the registry ignores draft releases.

Checks (any failure stops the script before it builds anything):

| Check | Fails when |
|-------|------------|
| repository name | the repo is not named `terraform-provider-ardoq`, or `origin` still points at the old name after a rename |
| visibility | the repo is private |
| registry files | `terraform-registry-manifest.json` (protocol 6.0) or `docs/index.md` is missing |
| licence | (warning only) no `LICENSE` file is committed |
| signing | `GPG_FINGERPRINT` is unset, the key is not RSA/DSA, or a test signature fails |
| registry | the version is already published |

**One-time setup** (the script prints these steps while the provider is not yet in the registry):
1. Rename the GitHub repo to `terraform-provider-ardoq` and make it public. Then run `git remote set-url origin https://github.com/<owner>/terraform-provider-ardoq.git`.
2. Add a `LICENSE` file.
3. Run `builder/publish-registry.sh v0.1.0`. This creates the signed GitHub release.
4. Sign in at <https://registry.terraform.io> with GitHub. Under **User Settings > Signing Keys**, add the output of `gpg --armor --export <FINGERPRINT>`.
5. Choose **Publish > Provider** and pick the repo. The registry imports the existing releases.

After that, each `publish-registry` run waits until the new version is listed.

## Output (`dist/`, git-ignored)

```
dist/
├── bin/<os>_<arch>/terraform-provider-ardoq_v1.2.3[.exe]   # raw binaries
├── terraform-provider-ardoq_1.2.3_<os>_<arch>.zip          # x6, uploaded
├── terraform-provider-ardoq_1.2.3_manifest.json            # uploaded
├── terraform-provider-ardoq_1.2.3_SHA256SUMS               # uploaded
└── terraform-provider-ardoq_1.2.3_SHA256SUMS.sig           # uploaded, only when signing
```

`dist/` is wiped at the start of every run.

## If a release fails

- **Before the tag is pushed** (preflight, tests, build, packaging): nothing has changed on GitHub. Fix the problem and run again.
- **After the tag is pushed** (release creation or upload): the script prints the rollback commands:
  ```bash
  git push --delete origin v1.2.3
  git tag -d v1.2.3
  ```
  Then delete the (possibly partial) release at `https://github.com/<owner>/<repo>/releases` and run again.

## Common errors

| Message | Fix |
|---------|-----|
| `invalid version '1.2.3'` | add the leading `v`: `v1.2.3` |
| `working tree is not clean` | commit or stash your changes |
| `HEAD is not pushed to origin` | `git push` first |
| `tag vX already exists` | choose a new version |
| `GITHUB_TOKEN is not set` | add it to `builder/.env` or run `gh auth login` |
| `builder/.env line N: expected KEY=VALUE` | fix that line; comments must start with `#` |
| `signing failed: Bad passphrase` | wrong `GPG_PASSPHRASE` |
| `the registry accepts only RSA or DSA keys` | create an RSA key; ECC/ed25519 keys are rejected |
| `repo is '...'; the registry would publish it as '...'` | rename the repo, then update `origin` |
| `go is not installed` (from PowerShell `bash`) | run `release.sh` from Git Bash, or use `release.ps1` |
| HTTP 401/403 from GitHub | the token lacks **Contents: write** on this repo |
