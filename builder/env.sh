# Shared helpers for the builder scripts. Source it; do not run it.
#
#   source builder/env.sh
#   load_env       # read builder/.env (or $ENV_FILE) into the environment
#   setup_gpg      # optional: import GPG_PRIVATE_KEY_FILE into a temporary keyring
#
# .env format: one KEY=VALUE per line. Blank lines and lines starting with #
# are ignored, an optional leading "export " is allowed, and values may be
# wrapped in single or double quotes. Nothing is evaluated: $VAR and $(...)
# are kept literally. Variables already set in the environment win over the
# file, so a one-off `GITHUB_TOKEN=... builder/release.sh` still works.

type die  >/dev/null 2>&1 || die()  { echo "ERROR: $*" >&2; exit 1; }
type info >/dev/null 2>&1 || info() { echo "==> $*"; }

_builder_root() { git rev-parse --show-toplevel 2>/dev/null || pwd; }

load_env() {
  local root file explicit=false
  root="${ROOT:-$(_builder_root)}"
  if [[ -n "${ENV_FILE:-}" ]]; then
    file="$ENV_FILE"; explicit=true
  else
    file="$root/builder/.env"
  fi
  if [[ ! -f "$file" ]]; then
    $explicit && die "ENV_FILE '$file' does not exist"
    return 0
  fi

  # Refuse to use a secrets file that git tracks.
  if git -C "$root" ls-files --error-unmatch -- "$file" >/dev/null 2>&1; then
    die "$file is tracked by git; remove it from the index (git rm --cached) before storing secrets in it"
  fi

  local line key val n=0 loaded=0
  while IFS= read -r line || [[ -n "$line" ]]; do
    n=$((n + 1))
    line="${line%$'\r'}"
    [[ "$line" =~ ^[[:space:]]*(#|$) ]] && continue
    if [[ ! "$line" =~ ^[[:space:]]*(export[[:space:]]+)?([A-Za-z_][A-Za-z0-9_]*)[[:space:]]*=[[:space:]]*(.*)$ ]]; then
      die "$file line $n: expected KEY=VALUE"   # never echo the line: it may hold a secret
    fi
    key="${BASH_REMATCH[2]}"
    val="${BASH_REMATCH[3]}"
    if [[ "$val" =~ ^\"(.*)\"[[:space:]]*$ || "$val" =~ ^\'(.*)\'[[:space:]]*$ ]]; then
      val="${BASH_REMATCH[1]}"
    else
      val="${val%%[[:space:]]#*}"                       # drop " # comment"
      val="${val%"${val##*[![:space:]]}"}"              # trim trailing blanks
    fi
    if [[ -z "${!key:-}" ]]; then
      export "$key=$val"
      loaded=$((loaded + 1))
    fi
  done < "$file"
  info "Loaded $loaded variable(s) from ${file#"$root"/}"
}

# Import GPG_PRIVATE_KEY_FILE (an ASCII-armored secret key) into a temporary
# GNUPGHOME that is deleted when the script exits. Without GPG_PRIVATE_KEY_FILE
# the key must already be in your normal keyring. Child scripts inherit the
# temporary keyring through GNUPGHOME.
setup_gpg() {
  [[ -n "${GPG_FINGERPRINT:-}" ]] || return 0
  command -v gpg >/dev/null || die "GPG_FINGERPRINT is set but gpg is not installed"
  [[ "${BUILDER_GPG_READY:-}" == 1 ]] && return 0

  if [[ -n "${GPG_PRIVATE_KEY_FILE:-}" ]]; then
    local root keyfile
    root="${ROOT:-$(_builder_root)}"
    keyfile="$GPG_PRIVATE_KEY_FILE"
    [[ "$keyfile" = /* || "$keyfile" =~ ^[A-Za-z]: ]] || keyfile="$root/$keyfile"
    [[ -f "$keyfile" ]] || die "GPG_PRIVATE_KEY_FILE '$GPG_PRIVATE_KEY_FILE' does not exist"
    if git -C "$root" ls-files --error-unmatch -- "$keyfile" >/dev/null 2>&1; then
      die "GPG_PRIVATE_KEY_FILE is tracked by git; never commit a private key"
    fi

    BUILDER_GNUPGHOME="$(mktemp -d)"
    chmod 700 "$BUILDER_GNUPGHOME"
    export GNUPGHOME="$BUILDER_GNUPGHOME"
    trap '_cleanup_gpg' EXIT
    info "Importing signing key into a temporary keyring"
    if [[ -n "${GPG_PASSPHRASE:-}" ]]; then
      gpg --batch --quiet --pinentry-mode loopback --passphrase-fd 0 --import "$keyfile" <<<"$GPG_PASSPHRASE" \
        || die "could not import GPG_PRIVATE_KEY_FILE"
    else
      gpg --batch --quiet --import "$keyfile" || die "could not import GPG_PRIVATE_KEY_FILE"
    fi
  fi

  gpg --batch --list-secret-keys "$GPG_FINGERPRINT" >/dev/null 2>&1 \
    || die "no secret key for GPG_FINGERPRINT in the keyring (set GPG_PRIVATE_KEY_FILE or import the key)"
  export BUILDER_GPG_READY=1
}

_cleanup_gpg() {
  if [[ -n "${BUILDER_GNUPGHOME:-}" && -d "$BUILDER_GNUPGHOME" ]]; then
    gpgconf --kill gpg-agent >/dev/null 2>&1 || true
    rm -rf "$BUILDER_GNUPGHOME"
  fi
}

# gpg_sign <file> <signature-out>: binary detached signature, as the Terraform
# Registry requires. Uses GPG_PASSPHRASE (loopback pinentry) when set.
gpg_sign() {
  local args=(--batch --yes --local-user "$GPG_FINGERPRINT" --output "$2" --detach-sign)
  if [[ -n "${GPG_PASSPHRASE:-}" ]]; then
    gpg "${args[@]}" --pinentry-mode loopback --passphrase-fd 0 "$1" <<<"$GPG_PASSPHRASE"
  else
    gpg "${args[@]}" "$1"
  fi
  gpg --batch --quiet --verify "$2" "$1" 2>/dev/null || die "signature check failed for $1"
}
