# go.apexfission.aws.email-verification

Go library for host-authorized email verification. The host owns eligibility,
accounts, sessions and the action authorized by verification evidence.

The [demo application](demo/README.md) consumes the public Go library and
[reusable AWS components](infrastructure). Its policy, Pulumi programs,
operator scripts and deployment guides live under `demo/`.
Start with the [architecture](docs/design/architecture.md), explore the
[AWS topology](docs/design/aws/topology.md) or trace a request through the
[seven Lambdas](docs/design/aws/verification-sequence.md). The [design overview](docs/design/README.md)
and [implementation status](docs/implementation-status.md) distinguish working
features from the remaining production requirements.

## Run

Go 1.25 or newer:

```sh
go test -race ./...
go vet ./...
go run ./demo/cmd/offline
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
The [complete API](docs/design/aws/complete-api.md) adds Start, Confirm, Status
and Acceptance, including authenticated routes on an existing HTTP API.
The demo supplies the gateway, identity provider, host records and authorization
policy. See the [Pulumi groups](docs/design/aws/topology.md#pulumi-ownership)
to locate each resource and [callback recovery](docs/design/flow/result-delivery.md#normal-delivery-and-lost-acknowledgment)
to connect an application action to successful verification.

The pipeline runs tests, race detection, vet and default configuration validation.
Host deployments must use the gate and the same constructor/startup validation.

## Larger-project composition

See [Composer integration](docs/design/aws/composer-integration.md) for the versioned
feature contract, native Pulumi module, host ownership and diagrams.
Run `go run ./examples/composed` for an offline composition plan.
The optional `infrastructure` module requires Go 1.27.3+; the runtime stays on Go 1.25.

See [Reusable AWS feature](docs/design/aws/reusable-feature.md) for public runtime
adapters, worker integration, permissions and migration.

## Isolated test host

The [test-host guide](demo/docs/test-host.md) covers an isolated Lambda stack
for operator testing and an authenticated mobile demo API. The deployment wizard
sets up an HTTPS hostname per environment. Applications that embed email
verification continue importing the public library.

## Deployment wizard

For a new deployment run `./deploy.sh --server` or `deploy.bat --server` with Go 1.27.3+.
The wizard remembers its local port across launches. Run the same command again in the same checkout to reopen an active session.

Choose a deployment, configure its domain and deploy the shared index before
adding a test environment. Existing `test-*` stacks use the
[legacy checkout instructions](demo/docs/deployment-wizard.md#existing-test-stacks). See the
[deployment wizard guide](demo/docs/deployment-wizard.md) for SSO, S3 state,
saved settings, previews, reports and manual GitHub Actions setup.
