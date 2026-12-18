#!/usr/bin/env bash
# Build the Ardoq Terraform provider for all platforms and publish it as a
# GitHub release.
#
# Usage:
#   builder/release.sh <version> [--draft] [--dry-run] [--skip-tests] [--require-signature]
#
#   <version>            Semantic version with mandatory leading "v" (v1.2.3, v1.2.3-rc.1)
#   --draft              Create the GitHub release as a draft
#   --dry-run            Build and package into dist/ only; no tag, no release
#   --skip-tests         Skip "go vet" and "go test"
#   --require-signature  Fail unless SHA256SUMS can be signed (Terraform Registry)
#
# Settings are read from builder/.env (see builder/.env.example); variables
# already set in the environment take precedence. ENV_FILE=<path> picks another file.
#   GITHUB_TOKEN          Token with "contents: write" on the repo. Falls back to
#                         "gh auth token" when the GitHub CLI is installed.
#   GPG_FINGERPRINT       Optional. Key used to sign the SHA256SUMS file
#                         (required by the Terraform Registry).
#   GPG_PRIVATE_KEY_FILE  Optional. Armored secret key to import into a temporary keyring.
#   GPG_PASSPHRASE        Optional. Passphrase of the signing key.
#
# Requirements: git, go, curl (and gpg when signing).

set -euo pipefail

NAME="terraform-provider-ardoq"
PLATFORMS=(linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64)

die()  { echo "ERROR: $*" >&2; exit 1; }
info() { echo "==> $*"; }

# ---------------------------------------------------------------- arguments
VERSION=""
DRAFT=false
DRY_RUN=false
SKIP_TESTS=false
REQUIRE_SIGNATURE=false
for arg in "$@"; do
  case "$arg" in
    --draft)      DRAFT=true ;;
    --dry-run)    DRY_RUN=true ;;
    --skip-tests) SKIP_TESTS=true ;;
    --require-signature) REQUIRE_SIGNATURE=true ;;
    -h|--help)    sed -n '2,26p' "$0"; exit 0 ;;
    -*)           die "unknown option: $arg" ;;
    *)            [[ -z "$VERSION" ]] || die "version given twice"; VERSION="$arg" ;;
  esac
done
[[ -n "$VERSION" ]] || die "version is required, e.g. builder/release.sh v1.2.3"
[[ "$VERSION" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]] \
  || die "invalid version '$VERSION': must be v<major>.<minor>.<patch>[-prerelease], e.g. v1.2.3"
TAG="$VERSION"
VERSION="${VERSION#v}"   # file names and main.version use the bare number
PRERELEASE=false
[[ "$VERSION" == *-* ]] && PRERELEASE=true

for tool in git go curl; do
  command -v "$tool" >/dev/null || die "$tool is not installed"
done

ROOT="$(git rev-parse --show-toplevel)"
cd "$ROOT"
DIST="$ROOT/dist"

# shellcheck source=builder/env.sh
source "$ROOT/builder/env.sh"
load_env

# ---------------------------------------------------------------- preflight
info "Preflight checks for $TAG"
[[ -z "$(git status --porcelain)" ]] || die "working tree is not clean; commit or stash changes first"
git rev-parse -q --verify "refs/tags/$TAG" >/dev/null && die "tag $TAG already exists locally"

REMOTE_URL="$(git remote get-url origin)"
REPO_SLUG="$(echo "$REMOTE_URL" | sed -E 's#^(https?://[^/]+/|git@[^:]+:|ssh://git@[^/]+/)##; s#\.git$##')"
[[ "$REPO_SLUG" =~ ^[^/]+/[^/]+$ ]] || die "cannot parse owner/repo from origin URL: $REMOTE_URL"

if ! $DRY_RUN; then
  git fetch --quiet origin
  [[ -z "$(git ls-remote --tags origin "refs/tags/$TAG")" ]] || die "tag $TAG already exists on origin"
  [[ -n "$(git branch -r --contains HEAD)" ]] || die "HEAD is not pushed to origin; push your commit first"

  if [[ -z "${GITHUB_TOKEN:-}" ]] && command -v gh >/dev/null; then
    GITHUB_TOKEN="$(gh auth token 2>/dev/null || true)"
  fi
  [[ -n "${GITHUB_TOKEN:-}" ]] || die "GITHUB_TOKEN is not set (and no 'gh auth token' available)"
fi

if [[ -n "${GPG_FINGERPRINT:-}" ]]; then
  setup_gpg
elif $REQUIRE_SIGNATURE; then
  die "GPG_FINGERPRINT is not set; the Terraform Registry requires a signed SHA256SUMS"
else
  echo "WARNING: GPG_FINGERPRINT not set; SHA256SUMS will not be signed (Terraform Registry requires a signature)." >&2
fi

# ---------------------------------------------------------------- checks
if ! $SKIP_TESTS; then
  info "go vet / go test"
  go vet ./...
  TF_ACC= go test ./...   # never run acceptance tests (they write to Ardoq) during a release
fi

# ---------------------------------------------------------------- build
info "Building $NAME $VERSION"
rm -rf "$DIST"
mkdir -p "$DIST/bin"
COMMIT_TS="$(git log -1 --format=%ct)"
for p in "${PLATFORMS[@]}"; do
  os="${p%/*}"; arch="${p#*/}"
  ext=""; [[ "$os" == "windows" ]] && ext=".exe"
  out="$DIST/bin/${os}_${arch}/${NAME}_v${VERSION}${ext}"
  echo "    $os/$arch"
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath \
    -ldflags "-s -w -X main.version=$VERSION" -o "$out" .
  touch -d "@$COMMIT_TS" "$out" 2>/dev/null || true
done

# ---------------------------------------------------------------- package
info "Packaging"
mapfile -t ASSETS < <(go run ./builder/pack -name "$NAME" -version "$VERSION" -bin dist/bin -out dist)
SUMS="$DIST/${NAME}_${VERSION}_SHA256SUMS"

if [[ -n "${GPG_FINGERPRINT:-}" ]]; then
  info "Signing SHA256SUMS with $GPG_FINGERPRINT"
  gpg_sign "$SUMS" "$SUMS.sig"
  ASSETS+=("$SUMS.sig")
fi

printf '    %s\n' "${ASSETS[@]}"

if $DRY_RUN; then
  info "Dry run complete; artifacts are in dist/. Nothing was tagged or published."
  exit 0
fi

# ---------------------------------------------------------------- publish
API="https://api.github.com/repos/$REPO_SLUG"
AUTH=(-H "Authorization: Bearer $GITHUB_TOKEN" -H "Accept: application/vnd.github+json" -H "X-GitHub-Api-Version: 2022-11-28")

info "Tagging $TAG and pushing to origin"
git tag -a "$TAG" -m "Release $TAG"
git push origin "refs/tags/$TAG"

cleanup_hint() {
  echo "Release failed after the tag was pushed. To roll back:" >&2
  echo "  git push --delete origin $TAG && git tag -d $TAG" >&2
  echo "  (and delete the release on https://github.com/$REPO_SLUG/releases if it was created)" >&2
}
trap cleanup_hint ERR

info "Creating GitHub release $TAG on $REPO_SLUG"
BODY=$(printf '{"tag_name":"%s","name":"%s","draft":%s,"prerelease":%s,"generate_release_notes":true}' \
  "$TAG" "$TAG" "$DRAFT" "$PRERELEASE")
RESPONSE="$(curl -fsS "${AUTH[@]}" -X POST "$API/releases" -d "$BODY")"
UPLOAD_URL="$(echo "$RESPONSE" | sed -n 's/.*"upload_url": *"\([^"{]*\).*/\1/p' | head -n1)"
HTML_URL="$(echo "$RESPONSE" | sed -n 's/.*"html_url": *"\([^"]*\/releases\/[^"]*\)".*/\1/p' | head -n1)"
[[ -n "$UPLOAD_URL" ]] || die "could not read upload_url from GitHub response"

for f in "${ASSETS[@]}"; do
  name="$(basename "$f")"
  echo "    uploading $name"
  curl -fsS "${AUTH[@]}" -H "Content-Type: application/octet-stream" \
    --data-binary "@$f" "$UPLOAD_URL?name=$name" >/dev/null
done

trap - ERR
info "Released $TAG: ${HTML_URL:-https://github.com/$REPO_SLUG/releases/tag/$TAG}"
