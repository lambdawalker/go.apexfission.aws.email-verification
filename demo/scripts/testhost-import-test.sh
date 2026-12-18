#!/usr/bin/env bash
# Build an external Go consumer in a temporary module. Check that the demo
# policy stays private and that the public handler and workers work
# independently.

set -euo pipefail
root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
cd "$dir"
go mod init example.com/external-host >/dev/null
go mod edit -go=1.25.0 -require=github.com/lambdawalker/go.apexfission.aws.email-verification@v0.0.0 -replace="github.com/lambdawalker/go.apexfission.aws.email-verification=$root"
cat > main.go <<'GO'
package main
import _ "github.com/lambdawalker/go.apexfission.aws.email-verification/demo/internal/testhost"
func main() {}
GO
if go build -mod=mod . >result.txt 2>&1; then echo 'External import unexpectedly succeeded' >&2; exit 1; fi
if ! grep -q 'use of internal package .* not allowed' result.txt; then cat result.txt >&2; exit 1; fi
echo 'External test-host import rejected as expected.'

# A separate app can build all seven modes with its own policy.
cat > main.go <<'GO'
package main

import (
    "context"
    "github.com/aws/aws-lambda-go/lambda"
    verification "github.com/lambdawalker/go.apexfission.aws.email-verification"
    "github.com/lambdawalker/go.apexfission.aws.email-verification/verificationapi"
)

func main() {
    handler, err := verificationapi.NewHandler(verificationapi.Hooks{
        Authorize: func(ctx context.Context, access verificationapi.Access) error {
            if access.Subject != "example-tester" { return verification.ErrInvalid }
            return nil
        },
    })
    if err != nil { panic(err) }
    lambda.Start(handler)
}
GO
go build -mod=mod .
echo 'External complete API handler compiled.'

# Compile and execute a real consumer outside this module. Only public packages
# may participate; this guards against accidentally depending on demo internals.
cp "$root/examples/consumer/main.go" main.go
go run -mod=mod .
echo 'External consumer completed verification through the separate reusable workers.'
