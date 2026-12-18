#!/usr/bin/env bash
# Preview or update a dedicated test-* stack on the selected Pulumi backend.
# This manual helper validates the policy and builds the handler before
# configuring the stack. The default action is preview.

set -euo pipefail
if [ "$#" -lt 4 ] || [ "$#" -gt 5 ]; then
  echo 'usage: testhost-deploy.sh test-STACK AWS_REGION DOMAIN SENDER [preview|up]' >&2
  exit 2
fi
stack=$1; region=$2; domain=$3; sender=$4; action=${5:-preview}
case "$stack" in test-*) ;; *) echo 'Use a dedicated test-* stack.' >&2; exit 2;; esac
case "$action" in preview|up) ;; *) echo 'Choose preview or up.' >&2; exit 2;; esac
root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)
cd "$root"
# Validate before stack/config mutation or any cloud deployment.
go run ./cmd/verify-config config/examples/default.json
bash demo/scripts/testhost-build.sh
cd demo/infrastructure/cmd/testhost
pulumi stack select "$stack" --create
pulumi config set aws:region "$region"
pulumi config set domain "$domain"
pulumi config set sender "$sender"
pulumi config set archive "$root/build/testhost.zip"
# Preserve explicit custom timing policy on repeated deployments.
if ! pulumi config get policyJSON >/dev/null 2>&1; then
  pulumi config set policyJSON "$(cat "$root/config/examples/default.json")"
fi
# The native entry point validates the actual stack policy again before registration.
pulumi "$action"
