#!/bin/sh
# Paquete para usuarios: siempre con «paquete», nunca sin derechos.
# uso: ./empaquetar.sh <carpeta de destino>
set -eu
cd "$(dirname "$0")"
destino=${1:?falta la carpeta de destino}
RUSTFLAGS="-C target-feature=+crt-static" cargo build --release --bin vantare-relativo --features paquete "-j${TRABAJOS:-3}"
mkdir -p "$destino"
cp "${CARGO_TARGET_DIR:-target}/release/vantare-relativo.exe" "$destino/"
