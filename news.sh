#!/usr/bin/env bash
set -e

# Install Rust (rustc) if missing
if ! command -v rustc &> /dev/null; then
  curl --proto '=https' --tlsv1.2 -sSf https://rustup.rs | sh -s -- -y
  source "$HOME/.cargo/env"
fi

# Make sure cargo/rustc is in PATH for this session
export PATH="$HOME/.cargo/bin:$PATH"

# Rebuild gonext and launch demo-app
go build -o ./gonext ./cmd/gonext
cd demo-app && ../gonext dev
