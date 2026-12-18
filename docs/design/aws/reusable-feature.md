# Reusable AWS verification feature

[Design index](../README.md)

The feature supplies verification runtime and infrastructure through public Go
packages. Consumers do not copy the demo's internal host or Pulumi factory.
Each deployed Lambda has one fixed responsibility, its own role and log group.

See the [AWS diagrams](topology.md#aws-test-host) for the demo wiring.
The table describes the full composition. Storage-only consumers provision
just the verifier table and signing key.

## Choose an integration

| Level | Entry point | Application supplies |
| --- | --- | --- |
| Embedded | Go library | Storage adapters, transport and scheduling |
| Managed runtime | `infrastructure.NewRuntime` | API and acceptance handlers |
| Complete API | `infrastructure.NewCompleteAPI` | Application policy, Lambda archive, optional gateway and host table |

For a new AWS app, start with the [complete API guide](complete-api.md).
The lower-level constructors below remain available for custom transports.

## Ownership and permissions

| Lambda | Owner | Responsibility | Data and service access, besides its logs |
| --- | --- | --- | --- |
| Email | Feature | Deliver queued verification mail | Verifier Get/Put/Scan, proof secret, sender-scoped SES |
| Signing | Feature | Sign confirmed verification evidence | Verifier Get/Put/Scan, KMS Sign |
| Cleanup | Feature | Remove expired or consumed email proofs | Verifier Get/Put/Scan |
| Acceptance | Feature | Verify and durably accept signed evidence, then acknowledge it | Verifier Get/Put/Scan, trusted KMS public key, application-specific host storage |
| Start | Feature | Authorize, create and bind a verification transaction | Verifier and host Get/Put, proof secret |
| Confirm | Feature | Validate the proof for an existing operation | Verifier Get/Put, host Get, proof secret |
| Status | Feature | Return safe verification progress | Verifier and host Get only |

In the complete API all seven functions are feature resources. The host
chooses caller authorization and any business action after acceptance.

## Feature hierarchy

Under `email-verification`, the demo registers `verification.backend` for
storage and signing, `verification.runtime` for the three core workers,
`verification.api` for Start, Confirm and Status, and `verification.acceptance`
for the scheduled acceptance worker. The sibling `testhost.app` retains host
records, Cognito, the shared HTTP API, authorizer, stage, certificates and DNS.
The deployment-state bucket remains a separate root.

Pass `group.ChildOptions()` to `infrastructure.Deploy` and
`group.ChildOptions(otherOptions...)` to `NewCompleteAPI` or `NewRuntime`. Native parent relationships
carry through the preview tree, topology and report. A group is a Pulumi component,
not another AWS service. Previously saved reports remain historical snapshots.

The version-1 `feature.Declare` / `infrastructure.Deploy` storage/signing contract
is unchanged. Storage-only consumers are unaffected by this runtime API change.

## Runtime integration

For start and confirm, construct a service with `awsruntime.NewAWS` and the
appropriate `awsruntime.Settings`. The trusted initiation sequence remains
`Host.Prepare`, `Host.Dispatch`, `Service.Start`, `Host.BindTransaction`.
Project safe DTOs to callers; never expose complete transactions or assertions.

`verification.NewProcessor(store, policy, clock)` operates on existing transactions
without proof-generation keys. It supports lookup, email, signing, delivery and
proof cleanup; it deliberately has no start/confirm methods. Status can use this
reader without loading a secret. Each worker receives only its task's external
clients and capabilities.

`worker.New` now requires an explicit `Task`: `worker.Email`, `worker.Signing`,
`worker.Acceptance` or `worker.Cleanup`. Its `Step` only performs that task, even
when given a transaction ready for another phase. Each task has a separate durable
pagination cursor scoped by host, issuer and task. `Handle` accepts only
`{"action":"tick"}`; an event cannot select another task.

Use `awsruntime.NewAWSWorker(ctx, awsConfig, settings)` for AWS initialization.
`WorkerSettings` contains a fixed `Task`, verifier table, host ID, issuer and policy.
Email additionally uses the proof secret and SES sender; signing uses the signing
key ARN/ID. Acceptance supplies a callback factory:

```go
settings.Task = worker.Acceptance
settings.Acceptance = func(processor *verification.Processor) worker.Delivery {
    return worker.InProcess(processor, host, settings.Issuer, trustLoader)
}
w, err := awsruntime.NewAWSWorker(ctx, awsConfig, settings)
if err != nil { return err }
lambda.Start(w.Handle)
```

The host chooses `host` and its authoritative `trustLoader`. Acceptance and
acknowledgment are durable before delivery completes. There is no client-supplied
callback URL or public verifier endpoint. `kmstrust.Load` validates one explicitly
trusted KMS key; consumers select rotation/revocation policies for their context.

`sesmailer.Mailer` supports custom subject/text/HTML rendering. A nonempty
`AllowedRecipients` list restricts delivery. The demo leaves it empty and
accepts one address per operation. Sender and SES account limits still apply. `WorkerFromEnvironment` handles the three feature-owned tasks only.

## Infrastructure integration

Call `infrastructure.NewRuntime` in the feature ownership scope with:

- `Backend`: native verifier table name/ARN and signing key ID/ARN outputs.
- `Policy`: the effective policy used by the storage/signing declaration.
- `HostID` and `Issuer`: stable bindings for this integration.
- `WorkerCode`: a Linux ARM64 ZIP for email/signing/cleanup entry points.
- `Sender`, optionally `SenderARN` and `SecretARN` to reuse existing resources.
- `AllowedRecipients`: optional SES recipient restriction.

The returned `Email`, `Signing` and `Cleanup` task runtimes each expose `Function`,
`Role` and `Logs`. Each task has its own EventBridge schedule, permission and target.
Use `APIEnvironmentFor(action)` and `GrantAPI(ctx, name, action, role, options...)`
for each API Lambda. Status receives no secret ARN and no write permissions.
Host-table and logging permissions remain separate.

Call `infrastructure.NewAcceptance` under the application parent with `Backend`,
`Policy`, `HostID`, `Issuer`, application `Code`, `HostEnvironment` and scoped
`HostPolicy`. Reserved bindings and mail/proof-secret environment variables cannot
be overridden. This helper supplies the dedicated function, role, logs, schedule
and verification grants; the application supplies its acceptance adapter.

Externally supplied sender identities and secrets are not managed/deleted by the
component. Secrets contain independent base64-encoded 32-byte `hmac` and
`encryption` keys. Preserve these while pending work needs them. Custom-encrypted
secrets may require a scoped decrypt policy on email/start/confirm roles.

The demo packages one ZIP for seven separate Lambda deployments. A fixed
`VERIFICATION_MODE` selects exactly one task at startup; incoming payloads cannot
change it. Generic `api` and `worker` modes are rejected. IAM roles also enforce
the task boundary. Reusing the archive does not give a function the permissions
or request handling of another function.

Other projects can build the feature-only entry point without importing the demo:

```sh
mkdir -p dist/verification-worker
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -o dist/verification-worker/bootstrap ./cmd/verification-worker
(cd dist/verification-worker && zip worker.zip bootstrap)
```

Supply that archive to `NewRuntime`; build your own host acceptance executable for
`NewAcceptance`. The public example demonstrates each task separately:

```sh
go run ./examples/consumer
bash demo/scripts/testhost-import-test.sh
```

The external-module test executes start → email → confirm → sign → accept using
public packages and verifies that demo internal imports remain forbidden.

## Existing demo migration

For the seven-function demo, the complete API preserves the existing logical
names, invocation grants, exported outputs and request keys. The 24 API resources
and nine Acceptance resources carry aliases for their former `testhost.app`
parent. Existing stacks keep their host table under that parent. The aliases have been tested with Pulumi mocks.
Before applying an upgrade to an existing environment, review a fresh preview.

1. Find the new [API and Acceptance groups](topology.md#pulumi-ownership)
   under `email-verification`. Existing `testhost-app-*` Lambda names are
   intentional. Use the parent to identify ownership.
2. Check that the routes and functions are adopted without delete/create
   pairs. Stop and investigate unexpected replacements, especially either
   DynamoDB table, the Secrets Manager secret or the KMS key.
3. After deployment, use the [operator client](../../../demo/docs/test-host.md#run-an-email-verification)
   or the authenticated mobile demo to start, confirm and poll a new operation.
   Check both `accepted` and the verifier state.

### Earlier combined API and worker stacks

Start adopts the old API function, role, logs and policies through aliases. Email
adopts the old combined worker function, role, logs and schedule. Confirm, status,
signing, cleanup and acceptance are new functions. The old worker's host-storage
policy is removed. API Gateway routes retain their URLs, Cognito authorization and
payload formats, and each now targets its dedicated function/invocation permission.

The saved plan may show new email, confirm and status invocation grants and
deletions of the obsolete grants. The EventBridge target and API routes wait for
their dedicated grants before switching. If a previous saved plan failed on
`verification-runtime-email-permission`, generate a fresh preview with the updated
code so the plan records the separate creates and deletes.

Host/verifier tables, signing key, sender and proof-secret resources keep their
identities. Existing aliases from older host-owned resources remain supported.
Review the saved preview against the existing stack: durable storage/key/secret
replacement is not expected. Mock tests verify alias declarations; an actual
Pulumi preview remains the authority for resource adoption. No live deployment is
performed by the tests.

Outputs now use `testHost{Start,Confirm,Status,Email,Signing,Cleanup,Acceptance}`
with `Function`, `FunctionArn` and `Logs` suffixes. The previous combined API/worker
outputs are removed. The operator client accepts `--outputs` from
`pulumi stack output --json` and selects the function for each action. It upgrades
legacy local sessions only when their old API name matches the adopted start
function, preserving the original operation, challenge and authorization deadline.

Public source migration is explicit: replace `runtime.NewWorker` with
`awsruntime.NewAWSWorker`, add `Task` to worker settings, replace
`RuntimeArgs.WorkerEnvironment` with `HostID`/`Issuer`, and move the host adapter,
environment and policy to `NewAcceptance`. Replace `Runtime.Worker/Role/Logs` with
the individual task runtimes, and supply an action to `GrantAPI`.

## Operational limits

The default source performs a bounded scan intended for low-volume deployments.
Four independent scheduled workers now scan the verifier table once per minute,
with separate checkpoints, rather than sharing one scan. Each invocation attempts
up to 20 pages of five records within its time budget. Steps may need another
scheduled tick when a later phase's worker ran first. Large workloads should use
an indexed `worker.Source` and validate throughput and latency.

Stored CAS reservations, retry deadlines and attempt limits arbitrate concurrent
invocations. An ambiguous email response can still duplicate mail. Cleanup only
removes expired/consumed proof material; unresolved records and replay evidence
remain retained. This change adds no destructive TTL or automatic key rotation.
See [implementation status](../../implementation-status.md) for remaining archive,
revocation, reconciliation and safe-deletion work.
