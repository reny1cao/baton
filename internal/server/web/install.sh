#!/bin/sh
# Puts Baton in ~/.baton. With BATON_INVITE set, it also joins the team.
set -eu

main() {
  base='@BASE@'
  team='@TEAM@'
  ext=''
  case "$(uname -s)" in
    Darwin) os=darwin ;;
    Linux) os=linux ;;
    MINGW* | MSYS* | CYGWIN*) os=windows ext=.exe ;;
    *) fail "there is no version for $(uname -s)." ;;
  esac
  case "$(uname -m)" in
    x86_64 | amd64) arch=amd64 ;;
    arm64 | aarch64) arch=arm64 ;;
    *) fail "there is no version for $(uname -m)." ;;
  esac
  # A terminal under Rosetta says x86_64 on an Apple chip.
  if [ "$os" = darwin ] && [ "$(sysctl -n sysctl.proc_translated 2>/dev/null || true)" = 1 ]; then arch=arm64; fi
  file="baton-$os-$arch$ext"

  dir="${BATON_HOME:-$HOME/.baton}/bin"
  mkdir -p "$dir"
  new="$dir/new-$$$ext"
  trap 'rm -f "$new"' EXIT
  trap 'exit 1' INT TERM HUP
  echo "Getting Baton from $team"
  get "$base/$file" >"$new"
  want=$(get "$base/SHA256SUMS" | awk -v f="$file" '$2 == f || $2 == "*" f { print $1 }')
  have=$(sha "$new")
  if [ -z "$want" ] || [ "$want" != "$have" ]; then fail "the download is damaged: its checksum is wrong. Nothing was installed."; fi
  chmod 700 "$new"
  "$new" --version >/dev/null || fail "it does not start on this computer. Nothing was installed."

  # It copies itself into place.
  if [ -n "${BATON_INVITE:-}" ]; then
    "$new" join "$team" "$@"
  else
    "$new" setup
  fi
}

fail() {
  echo "Baton: $*" >&2
  exit 1
}

get() {
  if command -v curl >/dev/null; then
    curl -fsSL --retry 3 "$1"
  elif command -v wget >/dev/null; then
    wget -qO- "$1"
  else
    fail "curl or wget is needed."
  fi
}

sha() {
  if command -v sha256sum >/dev/null; then
    sha256sum <"$1"
  elif command -v shasum >/dev/null; then
    shasum -a 256 <"$1"
  elif command -v openssl >/dev/null; then
    openssl dgst -sha256 -r <"$1"
  fi | cut -d ' ' -f 1
}

# On the last line, so half a download does nothing.
main "$@"
