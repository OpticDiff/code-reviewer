#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."

PROTO2TYPE_VERSION="v0.14.0"

tmp_bin=$(mktemp -d)
cleanup() {
  rm -rf "$tmp_bin"
}
trap cleanup EXIT

if [[ -n "${PROTOC_GEN_PROTO2TYPE:-}" ]]; then
  if [[ ! -x "$PROTOC_GEN_PROTO2TYPE" ]]; then
    echo "Error: PROTOC_GEN_PROTO2TYPE is not executable: $PROTOC_GEN_PROTO2TYPE" >&2
    exit 1
  fi
  ln -sf "$PROTOC_GEN_PROTO2TYPE" "$tmp_bin/protoc-gen-proto2type"
else
  GOWORK=off GOBIN="$tmp_bin" go install "github.com/protocgen/proto2type@${PROTO2TYPE_VERSION}"
  if [[ -x "$tmp_bin/proto2type" && ! -e "$tmp_bin/protoc-gen-proto2type" ]]; then
    ln -sf "$tmp_bin/proto2type" "$tmp_bin/protoc-gen-proto2type"
  fi
fi

export PATH="$tmp_bin:$PATH"

buf lint
buf generate
