#!/usr/bin/env bash
# check-oss-boundary.sh — Verify a repository tree contains no proprietary/internal
# references, symlinks, or binary blobs before publishing open-source releases.
#
# Usage: ./scripts/check-oss-boundary.sh [target_dir]
#   target_dir defaults to "."
#
# Supports optional <target_dir>/.oss-allowlist (one relative path or glob per
# line; blank lines and "#" comments are ignored).

set -euo pipefail

TARGET_DIR="${1:-.}"
if [ ! -d "${TARGET_DIR}" ]; then
  echo "error: target directory does not exist: ${TARGET_DIR}" >&2
  exit 2
fi

TARGET_DIR="$(cd "${TARGET_DIR}" && pwd)"
SELF_REL="scripts/check-oss-boundary.sh"
ALLOWLIST_FILE="${TARGET_DIR}/.oss-allowlist"

DENYLIST=(
  "azra"
  "invenero"
  "oneleet"
  "openwiki"
  "harbor.gbl"
  "zitadel"
  "graphify"
  "platform-sdk-go"
  "candela"
  "candelahq"
  "opticdiff.dev"
  "azra-ai.com"
  "azra.internal"
  "group_137449061_bot"
  "cip-1054"
  "cip-1087"
  "@azra/"
  "~/.azra"
  "azradlp"
  "azraauth"
  "podpolicy"
  "code-review:prepare"
  "%2Finvenero%2F"
)

ALLOW_PATTERNS=()
if [ -f "${ALLOWLIST_FILE}" ]; then
  while IFS= read -r line || [ -n "${line}" ]; do
    line="${line%%#*}"
    line="$(printf '%s' "${line}" | sed 's/^[[:space:]]*//;s/[[:space:]]*$//')"
    if [ -n "${line}" ]; then
      ALLOW_PATTERNS+=("${line}")
    fi
  done < "${ALLOWLIST_FILE}"
fi

is_allowed() {
  local rel="$1"
  if [ "${rel}" = "${SELF_REL}" ] || [ "${rel}" = ".oss-allowlist" ]; then
    return 0
  fi
  local pat
  for pat in "${ALLOW_PATTERNS[@]+"${ALLOW_PATTERNS[@]}"}"; do
    # shellcheck disable=SC2053
    if [[ "${rel}" == ${pat} ]]; then
      return 0
    fi
  done
  return 1
}

PAT_FILE="$(mktemp)"
trap 'rm -f "${PAT_FILE}"' EXIT
printf '%s\n' "${DENYLIST[@]}" > "${PAT_FILE}"

FAILURES=0

# 1. Reject symlinks outside .git/
while IFS= read -r -d '' link; do
  rel="${link#${TARGET_DIR}/}"
  if is_allowed "${rel}"; then
    continue
  fi
  echo "SYMLINK: ${rel}"
  FAILURES=$((FAILURES + 1))
done < <(find "${TARGET_DIR}" -path "${TARGET_DIR}/.git" -prune -o -type l -print0)

# 2. Check regular files outside .git/ for binary content and denylist substrings
while IFS= read -r -d '' file; do
  rel="${file#${TARGET_DIR}/}"
  if is_allowed "${rel}"; then
    continue
  fi

  # Reject non-empty binary files (containing NUL byte)
  if [ -s "${file}" ] && LC_ALL=C grep -q -P '\x00' "${file}" 2>/dev/null; then
    echo "BINARY: ${rel}"
    FAILURES=$((FAILURES + 1))
    continue
  fi
  if [ -s "${file}" ] && ! grep -Iq '' "${file}" 2>/dev/null; then
    echo "BINARY: ${rel}"
    FAILURES=$((FAILURES + 1))
    continue
  fi

  # Case-insensitive fixed-string substring match (no word boundaries)
  if matches="$(LC_ALL=C grep -inF -f "${PAT_FILE}" "${file}" || true)" && [ -n "${matches}" ]; then
    while IFS= read -r m; do
      echo "LEAK: ${rel}:${m}"
      FAILURES=$((FAILURES + 1))
    done <<< "${matches}"
  fi
done < <(find "${TARGET_DIR}" -path "${TARGET_DIR}/.git" -prune -o -type f -print0)

if [ "${FAILURES}" -gt 0 ]; then
  echo "OSS boundary check FAILED with ${FAILURES} finding(s) in ${TARGET_DIR}." >&2
  exit 1
fi

echo "OSS boundary check PASSED for ${TARGET_DIR}."
