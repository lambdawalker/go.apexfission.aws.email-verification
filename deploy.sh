#!/usr/bin/env sh
set -eu
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
command -v go >/dev/null 2>&1 || { echo "Install Go 1.27.3+ and add it to PATH." >&2; exit 1; }
cd "$ROOT"
if [ -f .deploy/project.json ] && grep -q '"DeploymentRegistry": true' deploy.json; then
  echo "Legacy checkout. Run uv run demo/scripts/testhost_workspace.py legacy for test-* stacks or use a fresh checkout for named deployments." >&2
  exit 1
fi
GOWORK=off exec go run -modfile=demo/tools/deploy/go.mod -mod=readonly github.com/lambdawalker/go.infra.composer/deploycli/cmd/infra-deploy "$@"
