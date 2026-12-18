#!/usr/bin/env bash
# Publish the Ardoq Terraform provider to the public Terraform Registry.
#
# The registry has no upload API: it imports signed GitHub releases through a
# webhook that is created when you add the provider at registry.terraform.io
# once. This script therefore
#   1. checks everything the registry requires (repo name, public repo,
#      manifest, docs, RSA/DSA signing key that actually signs),
#   2. runs builder/release.sh with a mandatory signature (never a draft),
#   3. waits until the new version shows up in the registry.
#
# Usage:
#   builder/publish-registry.sh <version> [--check] [--skip-tests] [--no-wait]
#
#   <version>     Semantic version with mandatory leading "v" (v1.2.3)
#   --check       Only run the registry checks; build and publish nothing
#   --skip-tests  Skip "go vet" and "go test"
#   --no-wait     Do not wait for the version to appear in the registry
#
# Settings come from builder/.env (see builder/.env.example):
#   GITHUB_TOKEN, GPG_FINGERPRINT (required), GPG_PRIVATE_KEY_FILE, GPG_PASSPHRASE,
#   REGISTRY_NAMESPACE (default: GitHub owner), REGISTRY_WAIT_MINUTES (default: 15)

set -euo pipefail

NAME="terraform-provider-ardoq"
PROVIDER_TYPE="${NAME#terraform-provider-}"
REGISTRY="https://registry.terraform.io"

die()  { echo "ERROR: $*" >&2; exit 1; }
info() { echo "==> $*"; }
ok()   { echo "    ok: $*"; }
warn() { echo "WARNING: $*" >&2; }

# ---------------------------------------------------------------- arguments
TAG=""; CHECK_ONLY=false; WAIT=true; PASS=()
for arg in "$@"; do
  case "$arg" in
    --check)      CHECK_ONLY=true ;;
    --no-wait)    WAIT=false ;;
    --skip-tests) PASS+=(--skip-tests) ;;
    -h|--help)    sed -n '2,24p' "$0"; exit 0 ;;
    -*)           die "unknown option: $arg" ;;
    *)            [[ -z "$TAG" ]] || die "version given twice"; TAG="$arg" ;;
  esac
done
[[ -n "$TAG" ]] || die "version is required, e.g. builder/publish-registry.sh v1.2.3"
[[ "$TAG" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]] \
  || die "invalid version '$TAG': must be v<major>.<minor>.<patch>[-prerelease], e.g. v1.2.3"
VERSION="${TAG#v}"

for tool in git go curl; do
  command -v "$tool" >/dev/null || die "$tool is not installed"
done

ROOT="$(git rev-parse --show-toplevel)"
cd "$ROOT"
# shellcheck source=builder/env.sh
source "$ROOT/builder/env.sh"
load_env

json_str()  { sed -n "s/.*\"$1\": *\"\\([^\"]*\\)\".*/\\1/p" | head -n1; }
json_bool() { sed -n "s/.*\"$1\": *\\(true\\|false\\).*/\\1/p" | head -n1; }

# ---------------------------------------------------------------- registry checks
info "Terraform Registry checks for $TAG"

# Repository name -> provider name
REMOTE_URL="$(git remote get-url origin)"
REPO_SLUG="$(echo "$REMOTE_URL" | sed -E 's#^(https?://[^/]+/|git@[^:]+:|ssh://git@[^/]+/)##; s#\.git$##')"
[[ "$REPO_SLUG" =~ ^[^/]+/[^/]+$ ]] || die "cannot parse owner/repo from origin URL: $REMOTE_URL"

if [[ -z "${GITHUB_TOKEN:-}" ]] && command -v gh >/dev/null; then
  GITHUB_TOKEN="$(gh auth token 2>/dev/null || true)"; export GITHUB_TOKEN
fi
[[ -n "${GITHUB_TOKEN:-}" ]] || die "GITHUB_TOKEN is not set (put it in builder/.env)"

REPO_JSON="$(curl -fsSL -H "Authorization: Bearer $GITHUB_TOKEN" -H "Accept: application/vnd.github+json" \
  "https://api.github.com/repos/$REPO_SLUG")" || die "cannot read repo $REPO_SLUG from GitHub (check GITHUB_TOKEN)"
FULL_NAME="$(echo "$REPO_JSON" | json_str full_name)"
OWNER="${FULL_NAME%%/*}"; REPO="${FULL_NAME#*/}"
[[ "$FULL_NAME" == "$REPO_SLUG" ]] \
  || die "origin points at $REPO_SLUG but GitHub reports $FULL_NAME (repo renamed?). Run: git remote set-url origin https://github.com/$FULL_NAME.git"
[[ "$REPO" == "$NAME" ]] \
  || die "repo is '$REPO'; the registry would publish it as '${REPO#terraform-provider-}'. Rename it to '$NAME' on GitHub (Settings > General), then: git remote set-url origin https://github.com/$OWNER/$NAME.git"
ok "repository $FULL_NAME -> provider '$PROVIDER_TYPE'"

[[ "$(echo "$REPO_JSON" | json_bool private)" == false ]] \
  || die "repo $FULL_NAME is private; the public registry only accepts public repositories"
ok "repository is public"

NAMESPACE="${REGISTRY_NAMESPACE:-$(echo "$OWNER" | tr '[:upper:]' '[:lower:]')}"

# Files the registry reads from the tagged commit
grep -q '"6.0"' terraform-registry-manifest.json 2>/dev/null \
  || die "terraform-registry-manifest.json is missing or does not declare protocol 6.0"
ok "terraform-registry-manifest.json (protocol 6.0)"
[[ -f docs/index.md ]] || die "docs/index.md is missing; run 'make generate'"
ok "docs/ present"
if [[ -n "$(git ls-files 'LICENSE*' 'LICENCE*')" ]]; then
  ok "LICENSE present"
else
  warn "no LICENSE file is committed; add one before publishing a public provider"
fi

# Signing key
[[ -n "${GPG_FINGERPRINT:-}" ]] || die "GPG_FINGERPRINT is not set; the registry requires signed releases"
setup_gpg
KEY_ALGO="$(gpg --batch --with-colons --list-secret-keys "$GPG_FINGERPRINT" | awk -F: '$1=="sec"{print $4; exit}')"
case "$KEY_ALGO" in
  1|2|3) ok "signing key is RSA" ;;
  17)    ok "signing key is DSA" ;;
  *)     die "signing key algorithm $KEY_ALGO is not supported; the registry accepts only RSA or DSA keys" ;;
esac
PROBE="$(mktemp)"
echo "registry signing probe" >"$PROBE"
gpg_sign "$PROBE" "$PROBE.sig" >/dev/null 2>&1 \
  || { rm -f "$PROBE" "$PROBE.sig"; die "test signature failed; check GPG_PASSPHRASE or gpg-agent"; }
rm -f "$PROBE" "$PROBE.sig"
ok "test signature with $GPG_FINGERPRINT"

# Registry state
PROVIDER_URL="$REGISTRY/v1/providers/$NAMESPACE/$PROVIDER_TYPE"
REGISTERED=false
CODE="$(curl -sS -o /dev/null -w '%{http_code}' "$PROVIDER_URL")"
case "$CODE" in
  200)
    REGISTERED=true
    ok "provider $NAMESPACE/$PROVIDER_TYPE exists in the registry"
    if curl -fsS "$PROVIDER_URL/versions" | grep -q "\"version\": *\"$VERSION\""; then
      die "version $VERSION is already published in the registry"
    fi ;;
  404)
    warn "provider $NAMESPACE/$PROVIDER_TYPE is not in the registry yet. After this release, add it once:"
    echo "      1. Sign in at $REGISTRY with GitHub ($OWNER)." >&2
    echo "      2. User Settings > Signing Keys: add the output of  gpg --armor --export $GPG_FINGERPRINT" >&2
    echo "      3. Publish > Provider: pick $FULL_NAME. The registry imports existing releases." >&2 ;;
  *) warn "registry answered HTTP $CODE for $PROVIDER_URL" ;;
esac

if $CHECK_ONLY; then
  info "All registry checks passed. Nothing was built or published."
  exit 0
fi

# ---------------------------------------------------------------- release
info "Building and publishing GitHub release $TAG (signed)"
bash "$ROOT/builder/release.sh" "$TAG" --require-signature "${PASS[@]}"

# ---------------------------------------------------------------- wait
if ! $REGISTERED; then
  info "Release $TAG is on GitHub. Finish the one-time registry setup above to publish it."
  exit 0
fi
if ! $WAIT; then
  info "Release $TAG is on GitHub; the registry imports it through its webhook."
  exit 0
fi

DEADLINE=$(( $(date +%s) + ${REGISTRY_WAIT_MINUTES:-15} * 60 ))
info "Waiting for $NAMESPACE/$PROVIDER_TYPE $VERSION in the registry"
until curl -fsS "$PROVIDER_URL/versions" 2>/dev/null | grep -q "\"version\": *\"$VERSION\""; do
  if (( $(date +%s) >= DEADLINE )); then
    warn "version $VERSION is not in the registry yet. Check the provider's settings page at"
    warn "$REGISTRY/providers/$NAMESPACE/$PROVIDER_TYPE (the webhook may need a manual resync)."
    exit 1
  fi
  sleep 30
done
info "Published: $REGISTRY/providers/$NAMESPACE/$PROVIDER_TYPE/$VERSION"
