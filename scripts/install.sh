#!/usr/bin/env bash
# Build and install with the shared chainkit implementation.
set -euo pipefail
root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)
chainkit=${CHAINKIT_DIR:-"$root/../chainkit"}
exec "$chainkit/scripts/install.sh" --root "$root" "$@"
