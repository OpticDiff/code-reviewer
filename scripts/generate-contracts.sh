#!/usr/bin/env bash
set -euo pipefail

caller_dir=$(pwd)
cd "$(dirname "${BASH_SOURCE[0]}")/.."

PROTO2TYPE_VERSION="v0.14.0"

tmp_bin=$(mktemp -d)
cleanup() {
  rm -rf "$tmp_bin"
}
trap cleanup EXIT

if [[ -n "${PROTOC_GEN_PROTO2TYPE:-}" ]]; then
  if [[ "$PROTOC_GEN_PROTO2TYPE" == /* ]]; then
    plugin_path="$PROTOC_GEN_PROTO2TYPE"
  else
    plugin_dir="$(dirname "$PROTOC_GEN_PROTO2TYPE")"
    plugin_base="$(basename "$PROTOC_GEN_PROTO2TYPE")"
    if [[ ! -d "$caller_dir/$plugin_dir" ]]; then
      echo "Error: PROTOC_GEN_PROTO2TYPE is not executable: $PROTOC_GEN_PROTO2TYPE" >&2
      exit 1
    fi
    plugin_path="$(cd "$caller_dir/$plugin_dir" && pwd)/$plugin_base"
  fi
  if [[ ! -x "$plugin_path" || -d "$plugin_path" ]]; then
    echo "Error: PROTOC_GEN_PROTO2TYPE is not executable: $PROTOC_GEN_PROTO2TYPE" >&2
    exit 1
  fi
  ln -sf "$plugin_path" "$tmp_bin/protoc-gen-proto2type"
else
  GOWORK=off GOBIN="$tmp_bin" go install "github.com/protocgen/proto2type@${PROTO2TYPE_VERSION}"
  if [[ -x "$tmp_bin/proto2type" && ! -e "$tmp_bin/protoc-gen-proto2type" ]]; then
    ln -sf "$tmp_bin/proto2type" "$tmp_bin/protoc-gen-proto2type"
  fi
fi

export PATH="$tmp_bin:$PATH"

buf lint
buf generate
