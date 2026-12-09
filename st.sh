#!/bin/bash
set -e

# 1. Install Rust (rustc) if missing
if ! command -v rustc &> /dev/null; then
  RUST_HOST="sh.rustup.rs"
  curl --proto '=https' --tlsv1.2 -sSf "https://${RUST_HOST}" | sh -s -- -y
fi

# 2. Add Rust to PATH
export PATH="$HOME/.cargo/bin:$PATH"

# 3. Rebuild gonext and launch demo-app
go build -o ./gonext ./cmd/gonext
cd demo-app && ../gonext dev
