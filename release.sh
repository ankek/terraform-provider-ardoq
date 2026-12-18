#!/bin/bash
# Release flow: update Go -> build/test -> (only if OK) tag -> goreleaser release

# Because the script now requires them, export all three before you run it:
# export GITHUB_TOKEN="..."
# export GPG_FINGERPRINT="..."
# export GPG_PASSPHRASE="..."
# ./release.sh v0.0.4 "bug fixes"   # explicit version
# ./release.sh                      # auto: latest tag + 1 patch

set -euo pipefail

cd "$(dirname "$0")"

# Default version: bump the patch number of the latest vX.Y.Z tag (v0.0.3 -> v0.0.4)
if [[ -n "${1:-}" ]]; then
    VERSION="$1"
else
    git fetch -q --tags origin || true
    LATEST="$(git tag -l 'v[0-9]*.[0-9]*.[0-9]*' --sort=-v:refname | head -n1)"
    if [[ -z "${LATEST}" ]]; then
        VERSION="v0.0.1"
    else
        IFS=. read -r MAJ MIN PAT <<<"${LATEST#v}"
        VERSION="v${MAJ}.${MIN}.$((PAT + 1))"
    fi
    echo "==> No version given; using ${VERSION} (latest tag: ${LATEST:-none})"
fi
TAG_MESSAGE="${2:-bug fixes}"

# Refuse to release a commit that is already tagged
if EXISTING="$(git describe --exact-match --tags HEAD 2>/dev/null)"; then
    echo "ERROR: HEAD is already released as ${EXISTING}; commit changes before releasing" >&2
    exit 1
fi


: "${GITHUB_TOKEN:?export GITHUB_TOKEN first}"
: "${GPG_FINGERPRINT:?export GPG_FINGERPRINT first}"
: "${GPG_PASSPHRASE:?export GPG_PASSPHRASE first}"

# Fail early on a wrong passphrase/key (before any tag is created or pushed)
echo "==> Checking GPG key/passphrase"
if ! printf '%s' "${GPG_PASSPHRASE}" | gpg --batch --pinentry-mode loopback --passphrase-fd 0 \
        --local-user "${GPG_FINGERPRINT}" --detach-sign --output /dev/null /dev/null 2>/dev/null; then
    echo "ERROR: GPG signing failed (check GPG_FINGERPRINT / GPG_PASSPHRASE)" >&2
    exit 1
fi

# Fail early if the tag already exists (locally or on GitHub)
if git rev-parse -q --verify "refs/tags/${VERSION}" >/dev/null \
   || git ls-remote --exit-code --tags origin "refs/tags/${VERSION}" >/dev/null 2>&1; then
    echo "ERROR: tag ${VERSION} already exists" >&2
    exit 1
fi

# ---------------------------------------------------------------------------
# 1. Update Go: set go.mod to the installed Go version and refresh dependencies
# ---------------------------------------------------------------------------
GO_VERSION="$(go env GOVERSION | sed 's/^go//')"
echo "==> Updating go.mod to Go ${GO_VERSION}"
go mod edit -go="${GO_VERSION}"
go mod tidy
go mod verify

# ---------------------------------------------------------------------------
# 2. Build & test (script stops here on any failure because of `set -e`)
# ---------------------------------------------------------------------------
echo "==> Building and testing"
go vet ./...
go test ./...

# verify your .goreleaser.yaml is valid and every tool needed is available:
goreleaser check
goreleaser healthcheck

# Build-only mode for all targets (no tag required):
goreleaser build --snapshot --clean

# ---------------------------------------------------------------------------
# 3. Build succeeded -> tag and release
# ---------------------------------------------------------------------------
# goreleaser release requires a clean working tree.
# Step 1 may have changed go.mod/go.sum: build & test passed, so commit them here.
if [[ -n "$(git status --porcelain -- go.mod go.sum)" ]]; then
    echo "==> Committing go.mod/go.sum (Go ${GO_VERSION})"
    git add -- go.mod go.sum
    git commit -m "go: update to Go ${GO_VERSION}" -- go.mod go.sum
fi

# Anything else uncommitted is a manual change: refuse to release it untracked.
if [[ -n "$(git status --porcelain)" ]]; then
    echo "ERROR: working tree is not clean (commit or stash these changes first):" >&2
    git status --short >&2
    exit 1
fi

echo "==> Tagging ${VERSION}"
git tag -a "${VERSION}" -m "${TAG_MESSAGE}"
git push origin HEAD "${VERSION}"

echo "==> Releasing ${VERSION}"
goreleaser release --clean

echo "==> Release ${VERSION} done"
