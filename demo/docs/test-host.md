# Isolated test host

Use this guide to send a verification code, confirm it and check acceptance
through the IAM operator client or the authenticated mobile API.

[Design index](../../docs/design/README.md)

The repository now contains an executable host for testing the same public Go
library and Composer feature in a dedicated AWS stack. It is an operator tool,
not a public signup application. Other applications import the public library;
Go prevents unrelated modules from importing `demo/internal/testhost` or
`demo/infrastructure/internal/teststack`. The Lambda and Pulumi [entry points](../README.md) are separate executables.
The source remains visible in the repository.

[AWS request and worker diagrams](../../docs/design/aws/topology.md#aws-test-host) · [Deployment wizard](deployment-wizard.md)

## Stack boundary

| Artifact | Purpose |
| --- | --- |
| Verifier DynamoDB table and ES256 KMS key | Created through the existing Composer verification feature. Stores transactions and signs assertions. |
| Separate host DynamoDB table | Stores fixed requests, preparation markers, dispatch and acceptance state. Never shares the real application's records. |
| Start, confirm and status Lambdas | Three fixed API operations, each with its own IAM role and log group. The same authenticated URLs and request formats are retained. |
| Email, signing and cleanup Lambdas | Three reusable feature workers, each scheduled independently with only its task's permissions. |
| Acceptance Lambda | Feature worker verifies and accepts signed results, then acknowledges them. It has its own schedule and host storage access. |
| Mobile demo API | The deployment wizard configures a Regional API Gateway, validated ACM certificate, and public DNS for the selected environment. A dedicated Cognito user pool authenticates invited testers. |
| SES sender identity | IAM limits sending to the configured sender identity. The request supplies the destination for the six-digit code. |
| Secrets Manager secret | Two independently generated 32-byte keys for proof HMAC and recoverable email encryption. Pulumi protects secret state; Lambda gets only the secret ARN in its environment. |
| Four EventBridge rules | Each runs one background responsibility every minute, with its own durable scan cursor. |
| Separate IAM roles and CloudWatch logs | Status is read-only. Only signing gets KMS Sign; only email gets SES. Start and Acceptance can write host records. Confirm and Status only read them. Errors are sanitized and no proofs, assertions, secret A or request bodies are logged. |

The reusable feature's three workers live under `email-verification` →
`verification.runtime`. Start, Confirm and Status live under `verification.api`.
Acceptance lives under `verification.acceptance`. The demo supplies
[application policy](../internal/testhost/policy.go) to the [complete API](../../docs/design/aws/complete-api.md).
See the [responsibility and permission table](../../docs/design/aws/reusable-feature.md#ownership-and-permissions).

The host ID and audience are `<Pulumi project>-<stack>`. The issuer is
`urn:email-verification:test:<host ID>`. Each start request
accepts a single plain email address. Retries must keep the original address.
Use a new operation for a different inbox. Grant `lambda:InvokeFunction` only to test
operators. Mobile operations are scoped to the authenticated Cognito user.
The supplied client never returns an assertion or uses verification to log in.
Host acceptance is the final tested result; `WorkPending` remains the library's
business-work marker, and this host creates no account.

## Build and deploy

Prefer the root `deploy.sh` / `deploy.bat` [guided wizard](deployment-wizard.md).
The explicit commands below remain the low-level helper for an already selected
Pulumi backend; do not switch backends when moving an existing stack to the wizard.

Prerequisites: Go 1.25+ for the Lambda build, Go 1.27.3+ for the infrastructure
module, uv with Python 3, AWS CLI, Pulumi CLI, a Pulumi backend and an AWS deployment
profile. Go can download the newer infrastructure toolchain automatically.
Use a dedicated test account or profile.

From the repository root:

```sh
export AWS_PROFILE=my-test-profile
export AWS_REGION=us-east-1
bash demo/scripts/testhost-deploy.sh test-email us-east-1 example.test sender@example.com preview
# Review the preview, then create the same isolated stack:
bash demo/scripts/testhost-deploy.sh test-email us-east-1 example.test sender@example.com up
```

The helper builds a Linux ARM64 bootstrap ZIP, selects/creates a `test-*` stack,
sets the nonsecret configuration and invokes Pulumi. `preview` is the default;
`up` uses Pulumi's normal approval prompt. The program also enforces the `test-*`
prefix when called directly. The domain is ownership metadata, not a hosted URL.
Use a dedicated sender address not already managed by another stack.

SES sends a sender-verification message when the identity is created. Complete
that verification before testing. In the SES sandbox, use a verified address or an address
under a verified domain in the sending region. To test arbitrary aliases,
verify a domain with a catch-all mailbox you control. This code does not request production SES access.

The helper seeds `policyJSON` only if absent. To customize timings, edit that
stack property. The actual effective policy is validated inside the Pulumi entry
point before resource registration and inside Lambda initialization. Invalid
combinations stop deployment/startup. The test host additionally caps each external
call timeout at 30 seconds to fit its 120-second Lambda budget. Do not edit keys in Secrets Manager during
a pending verification: those keys are needed to recover queued mail/proofs.

Export the function names for the operator client:

```sh
cd demo/infrastructure/cmd/testhost
mkdir -p ../../../../.testhost
pulumi stack output --json > ../../../../.testhost/outputs.json
cd ../../../..
```

The operator needs `lambda:InvokeFunction` for the exported
`testHost{Start,Confirm,Status,Email,Signing,Acceptance,Cleanup}FunctionArn` values
for the operations they run; the deployment does not modify your human IAM principal.
AWS credentials and region come from the normal AWS CLI profile/environment.

## Connect an Android demo

For [named deployments](deployment-wizard.md#named-deployments), read
`testHostMobileURL` or use the shared directory. The API origin is
`https://<environment>.<domain>`. The optional primary environment also exports
`testHostMobilePrimaryURL` for `https://<domain>`. Both URLs share the same
routes, API stage and Cognito authorizer. DNS settings come from the
deployment. The following naming examples and overrides apply to legacy stacks.

The legacy stack defaults the mobile base domain to
`components.email-verification.<ownership-domain>`. The stack name supplies
the leading environment label. With `apexfission.com` as the ownership domain:

| Stack | Android API base URL |
| --- | --- |
| `test-dev` | `https://dev.components.email-verification.apexfission.com` |
| `test-qa` | `https://qa.components.email-verification.apexfission.com` |

Preview and Deploy include the endpoint resources. The wizard's
**Public DNS provider** selection supplies the default for the mobile API.
The program looks up the public Route 53 zone or the active Cloudflare zone
for the ownership domain before registering test-host resources.

For Cloudflare, enter the API token in the wizard's **Credentials** panel.
The token needs DNS write access and Zone Read for automatic zone lookup.
You can also provide `CLOUDFLARE_API_TOKEN` in the launcher's environment
or use Pulumi's secret configuration for the provider. Set `mobileDNSZoneID`
in Pulumi configuration to use a known zone ID and skip the lookup.
For GitHub deployment, supply the token as a protected environment secret.

Set `mobileDNSProviderOverride` in Pulumi configuration to use a different
provider for the mobile API. Existing `mobileBaseDomain` and `mobileDNSZone`
values still select a custom hostname and zone. The wizard used to seed
`mobileDNSProvider=route53` automatically. When there is no custom mobile
DNS configuration, the saved wizard choice takes precedence over that
legacy value.

The deployment role needs access to manage the demo's API Gateway, certificate,
Cognito resources, and selected Route 53 zone if applicable. Inviting users to
the demo pool is a separate operator action.

The test host exports per-environment connection details through Pulumi. To
configure the demo manually, use `testHostMobileURL` and the Cognito outputs
`testHostMobileUserPoolID`, `testHostMobileClientID`, and `testHostMobileIssuer`.
Invite testers in the selected environment's Cognito pool. The demo uses a
Cognito **access token** in the authorization header. Testers enter the recipient address in the demo. Use a mailbox you can access to read the code.

For environment selection in the demo, deploy the
[shared discovery directory](test-host-discovery.md). Manual configuration
continues to use the same Pulumi outputs.

Send JSON with `Content-Type: application/json` and
`Authorization: Bearer <access_token>`.

| Endpoint | JSON fields |
| --- | --- |
| `POST /v1/verification/start` | `operation`, `email`, `challenge`, `authorized_at` |
| `POST /v1/verification/confirm` | `operation`, `secret`, `code` |
| `POST /v1/verification/status` | `operation` |

Generate a random 32-byte operation ID and secret A on the client. Encode both
as unpadded base64url. Hash the UTF-8 bytes of the encoded secret with SHA-256
and encode the digest as unpadded base64url for `challenge`. Use an RFC 3339 timestamp for `authorized_at` and keep all
start fields identical when retrying. Retain the operation ID and secret A
until the session finishes. A successful confirmation can precede final host
acceptance. Poll status for `accepted: true`, or stop on a terminal state
such as `expired` or `attempts_exhausted`.

## Run an email verification

Use the exported outputs file so each action invokes its dedicated Lambda:

```sh
uv run demo/scripts/testhost-client.py start --outputs .testhost/outputs.json --email tester@example.com
uv run demo/scripts/testhost-client.py email --outputs .testhost/outputs.json
# Read the email. The code is prompted without echoing it:
uv run demo/scripts/testhost-client.py confirm --outputs .testhost/outputs.json
uv run demo/scripts/testhost-client.py signing --outputs .testhost/outputs.json
uv run demo/scripts/testhost-client.py acceptance --outputs .testhost/outputs.json
uv run demo/scripts/testhost-client.py cleanup --outputs .testhost/outputs.json
uv run demo/scripts/testhost-client.py status --outputs .testhost/outputs.json
```

Manual invocations accelerate the test; independent minute schedules also advance
these phases. Cleanup removes consumed/expired proofs, retaining durable evidence.
After successful delivery, Status returns `"accepted": true` and `"state": "acknowledged"`.
An exhausted retry budget, expiry or unresolved operation is reported separately.
A lost confirmation response should be followed by `status`, not a new request.

The private `.testhost/session.json` file retains A, the operation ID and its fixed
start timestamp. Repeating `start` with that file retries the original request
without extending deadlines. Use `--session .testhost/another.json` to authorize a
new test. The client rejects mismatched deployment/recipient reuse and permissive
POSIX file permissions. Payloads go through private temporary files, not command
line arguments. On Windows, restrict the session directory ACL to your user.
Delete the session file after the test when you no longer need retry/recovery.

```mermaid
sequenceDiagram
    participant C as Local client
    participant H as IAM test host
    participant V as Verification library
    participant M as Mailbox
    C->>C: Keep secret A and fixed request
    C->>H: Start with challenge of A
    H->>V: Persist authorized transaction
    H-->>C: Pending progress
    H->>V: Scheduled email attempt
    V->>M: Send code C
    C->>H: Confirm with A and code C
    H->>V: Consume proofs atomically
    H->>V: Scheduled signing attempt
    H->>V: Scheduled result delivery
    V->>H: Signed result
    H->>H: Persist acceptance
    H-->>V: Acknowledge
    C->>H: Read status
    H-->>C: Accepted and acknowledged
```

## Recovery and deliberate limits

- Request and preparation markers are durable before dispatch. A lost verifier
  record after dispatch is unresolved. A missing host operation after preparation
  is never recreated by retry. A crash between preparation and its marker can
  also be unresolved; use a new explicitly authorized test rather than guessing.
- Library CAS writes and stored attempt/deadline values arbitrate concurrent
  workers. A crash around SES delivery can still produce duplicate emails.
- The verifier-owned cursor survives restarts and revisits transient failures. This scanner is
  intentionally for low-volume testing. It is not a production queue/index
  implementation; accumulated terminal rows or high active volume increase the
  scan cycle and can delay work past expiry. Each invocation checkpoints completed
  pages and stops before its remaining time cannot cover another external phase.
- Every delivery refreshes the exact stack key from KMS and requires an enabled
  P-256 signing key. This test trust adapter does not implement the production
  signed key archive, permanent revocation history, publication or rotation. It
  cannot establish production trust-protocol readiness.
- No TTL or automatic record deletion is enabled. Expired email secrets are
  purged by the worker; operational tombstone cleanup and uncertain-outcome
  investigation are still separate production work. Host acceptance remains stored.
- The tables, signing key and proof secret are protected during deployment.
  [Remove this environment](test-host-discovery.md#publish-test-hosts) clears
  that protection after the typed confirmation and destroys the managed
  resources. AWS schedules Secrets Manager and KMS deletion according to their
  configured recovery and deletion windows.

## Evidence

Root tests exercise start/retry, changed bindings, missing records, proof A,
per-request recipient binding, email, signing and acceptance across host recreation.
AWS adapter tests use SDK fakes. Native Pulumi mocks check separate tables, native
key bindings, secret marking, scoped IAM, scheduled work, per-environment DNS,
and JWT authorization on the mobile routes. `demo/scripts/testhost-import-test.sh` compiles an external module and verifies
that Go refuses its import of the internal host. CI also builds the deployable ZIP.
These checks are local/mocked; actual SES delivery and AWS permissions require a
live run in your selected test account.

## Reusable runtime boundary

See [Reusable AWS feature](../../docs/design/aws/reusable-feature.md) for seven-function
deployment, resource adoption aliases, consumer examples and limitations.
