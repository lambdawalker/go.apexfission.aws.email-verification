# go.apexfission.aws.email-verification

Go library for host-authorized email verification. The host owns eligibility,
accounts, sessions and the action authorized by verification evidence.

**Status: first executable core; not production-ready.** See
[implementation status and decisions](docs/implementation-status.md) for boundaries
and remaining AWS integration work. The [design overview](docs/verification-only-plan.md)
remains the target specification, not a claim that every feature is implemented.

## Run

Go 1.25 or newer:

```sh
go test -race ./...
go vet ./...
go run ./cmd/demo
bash scripts/preflight.sh config/examples/default.json
```

The demo performs an in-memory start, encrypted durable email job, confirmation,
ES256 issuance, host acceptance and acknowledgment. It sends no real email and
makes no AWS calls. It prints no proofs, tokens or assertions.

## Integration

Import the root package as `verification`. Create a `Host` and `Service` with
separate stores. Constructors validate the effective timing configuration.
`storage.Memory` is only for tests/demo. `adapters/dynamodb.Store` implements
strongly consistent reads and conditional aggregate writes; each table needs a
string partition key named `pk` and on-demand capacity.

Trusted host code calls `Prepare`, then `Dispatch` to obtain a one-use permit.
`Service.Start` consumes the permit and persists an encrypted email payload in
the same aggregate as proof state. Call `Host.BindTransaction` before accepting
results. Resume email delivery with `SendMail`; confirm with A plus B or C;
use `Issue` and `Deliver` for signing and the trusted in-process handoff.

The host supplies a `Mailer`, an authenticated authoritative `Trust` provider,
its clock, storage clients, a proof HMAC key and a separate email encryption key.
`adapters/kmssigner.Signer` supplies KMS signing. `LocalSigner` is for local tests.
Trusted configuration must authorize signing key identity and lifetime.

Methods handling `Request`, `Permit`, stores, signing or acceptance are backend
integration APIs, not endpoints that accept arbitrary client JSON. Host HTTP
handlers must enforce caller/session ownership and project only safe DTOs.
Do not expose a complete `Transaction` to a client: it contains internal workflow
state. Status APIs return a deliberately limited `Progress` value.

## Deployment gate

```sh
bash scripts/preflight.sh effective-config.json your-deployment-command args
```

The command is invoked only after validation succeeds. JSON values are integer
seconds and overlay documented defaults; unknown, duplicate and null fields are
rejected. Environment overrides must be materialized into that effective JSON
before this gate. This wrapper itself creates no AWS resources. The optional Composer/Pulumi module
provides verifier storage and signing resources, plus an optional reusable AWS
runtime for secrets and separate email delivery, signing and cleanup Lambdas.
The demo additionally deploys separate start, confirm, status and host acceptance
Lambdas, each with its own permissions.

The pipeline runs tests, race detection, vet and default configuration validation.
Host deployments must use the gate and the same constructor/startup validation.

## Larger-project composition

See [Composer integration](docs/design/composer-integration.md) for the versioned
feature contract, native Pulumi module, host ownership and diagrams.
Run `go run ./examples/composed` for an offline composition plan.
The optional `infrastructure` module requires Go 1.27.3+; the runtime stays on Go 1.25.

See [Reusable AWS feature](docs/design/reusable-feature.md) for public runtime
adapters, worker integration, permissions and migration.

## Isolated test host

The [test-host guide](docs/design/test-host.md) covers an isolated Lambda stack
for operator testing and an authenticated mobile demo API. The deployment wizard
sets up an HTTPS hostname per environment. Applications that embed email
verification continue importing the public library.

## Python scripts

Install [uv](https://docs.astral.sh/uv/getting-started/installation/) and run
these commands from the repository root. The first run selects Python 3.10+
and installs the dependencies in `.venv` using `uv.lock`.

```sh
uv run --locked scripts/testhost-client.py --help
uv run --locked scripts/reset_verifier.py --help
uv run --locked python -m unittest discover -s scripts -p '*_test.py'
```

Read the [one-time reset guide](scripts/RESET-VERIFIER.md) before teardown.

## Deployment wizard

For a new deployment run `./deploy.sh --server` or `deploy.bat --server` with Go 1.27.3+.
Choose a deployment, configure its domain and deploy the shared index before
adding a test environment. Existing `test-*` stacks use the
[legacy checkout instructions](docs/design/deployment-wizard.md#existing-test-stacks). See the
[deployment wizard guide](docs/design/deployment-wizard.md) for SSO, S3 state,
saved settings, previews, reports and manual GitHub Actions setup.
