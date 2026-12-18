# Email verification demo

Start here to find the demo code, run a verification offline or reopen an
existing AWS stack.

The demo is a consumer of the [verification library](../README.md) and its
[Complete API](../docs/design/aws/complete-api.md). Start with
[Deploy](infrastructure/internal/teststack/stack.go) to see how the application
declares `testhost.app` and connects it to the verification feature.

| What to change | Where to start |
| --- | --- |
| Offline example with ephemeral keys and in-memory storage | [cmd/offline](cmd/offline/main.go) |
| Lambda startup and the demo's authorization policy | [cmd/testhost](cmd/testhost/main.go) and [internal/testhost](internal/testhost/policy.go) |
| Environment settings and Pulumi entry point | [infrastructure/cmd/testhost](infrastructure/cmd/testhost/main.go) |
| Host records, API Gateway, Cognito, certificates and DNS | [infrastructure/internal/teststack](infrastructure/internal/teststack) |
| Legacy discovery stack | [infrastructure/cmd/discovery](infrastructure/cmd/discovery) |
| Operator client, workspace setup and build helpers | [scripts](scripts) |
| Composer CLI version and report tests | [tools/deploy](tools/deploy) |

The [public handler](../verificationapi) and [Pulumi constructors](../infrastructure)
implement all seven Lambda roles. The demo supplies its gateway, host table
and access policy. It accepts verified evidence without creating accounts.

## Files that require a strict format

| File | Purpose |
| --- | --- |
| [scripts/legacy-testhost.json](scripts/legacy-testhost.json) | Supplies the older discovery project, DNS inputs and sender template that the workspace helper merges into the root manifest in legacy mode. |
| [infrastructure/go.sum](infrastructure/go.sum) | Records Go dependency checksums for the demo Pulumi programs and discovery builder. |
| [tools/deploy/go.sum](tools/deploy/go.sum) | Records Go dependency checksums for the deployment CLI and report tests. |

## Run from the repository root

Run `go run ./demo/cmd/offline` to exercise verification locally without AWS.
Use `./deploy.sh --action build` to build the Lambda ZIP. Launch the
[deployment wizard](docs/deployment-wizard.md) with `./deploy.sh --server`
or `deploy.bat --server`. See the [operator and mobile guide](docs/test-host.md)
and [environment discovery](docs/test-host-discovery.md) for live testing.

Composer reads [deploy.json](../deploy.json) at the repository root. The launchers
stay there to preserve checkout bindings and build paths. GitHub Actions remain
under [workflows](../.github/workflows). The demo Pulumi module uses local
replacements for the two public modules, so it tests the current checkout.

## Existing checkouts

Git leaves ignored stack settings behind when directories move. Before opening
an existing stack, check the old `infrastructure/cmd/testhost/` and
`infrastructure/cmd/discovery/` directories for local `Pulumi.<stack>.yaml` or
`Pulumi.<stack>.json` files. Move each into the matching directory under
`demo/infrastructure/cmd/` if absent there. Compare any existing copies before
overwriting them. Keep these files private. Leave `.deploy/`, `.testhost/`,
the Composer home directory and remote state in place. Review a fresh preview
against the same backend and stack before applying changes.
