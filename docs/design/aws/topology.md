# AWS test host

[Design index](../README.md)

The [named deployment](../../../demo/docs/deployment-wizard.md#named-deployments) has a shared
discovery stack and one application stack per environment. The directory returns
the API origin and Cognito settings. Verification traffic goes directly to that
environment. The shared index never receives the address, code or assertion.

Trace a single request in the [AWS verification sequence](verification-sequence.md).

## Pulumi ownership

The deployment report shows two top-level groups in each demo environment.
Arrows here show Pulumi parentage. The [request path](#request-path) below
shows how those resources communicate.

```mermaid
flowchart LR
    F["email-verification"] --> B["verification.backend"]
    F --> R["verification.runtime"]
    F --> A["verification.api"]
    F --> W["verification.acceptance"]
    B --> DB["DynamoDB transactions and KMS signing key"]
    R --> Jobs["Email, Signing, Cleanup, SES and Secrets Manager"]
    A --> Routes["Start, Confirm, Status and three HTTP routes"]
    W --> Worker["Acceptance Lambda and EventBridge schedule"]
    H["testhost.app"] --> Records["DynamoDB host records"]
    H --> Gateway["HTTP API, stage and JWT authorizer"]
    H --> Identity["Cognito user pool and app client"]
    H --> Domain["DNS, ACM certificate and domain mapping"]
```

The demo passes its own records table to [NewCompleteAPI](complete-api.md).
If an application omits `HostTable`, the constructor creates the table under
the acceptance group. The application still owns the data and its retention.
The shared index runs in a separate stack.

## Request path

```mermaid
flowchart TD
    Index["Shared index · GET /v1/environments"] -->|API and sign-in settings| App["Android demo"]
    Pool["Cognito user pool and app client"] -->|Tester access token| App
    App -->|HTTPS POST with bearer token| API["API Gateway HTTP API · JWT authorizer"]
    API -->|start| Start["Start Lambda"]
    API -->|confirm| Confirm["Confirm Lambda"]
    API -->|status| Status["Status Lambda"]
    Start -->|Write| H[("DynamoDB · host records")]
    Start --> V[("DynamoDB · transactions")]
    Confirm -->|Read| H
    Confirm -->|Update| V
    Status --> H
    Status -->|Read| V
```

Route 53 or Cloudflare resolves the environment hostname. ACM supplies its
regional certificate. The optional primary hostname maps to the same API stage.
Start stores the encrypted mail job in the transactions table. Status reads both tables.
Each route under `/v1/verification/` has its own Lambda integration and invoke
permission. The [mobile adapter](../../../verificationapi/mobile.go) scopes the
operation to the Cognito subject. The [operator client](../../../demo/docs/test-host.md#run-an-email-verification)
uses IAM to invoke functions directly in a separate operation namespace.

## Background work

```mermaid
flowchart TD
    Tx[("DynamoDB · transactions")]
    subgraph workers["EventBridge · 1 min"]
        Mail["Email Lambda"]
        Sign["Signing Lambda"]
        Accept["Acceptance Lambda"]
        Clean["Cleanup Lambda"]
    end
    Tx <-->|Pending mail| Mail
    Tx <-->|Confirmed| Sign
    Tx <-->|Ready| Accept
    Tx <-->|Spent proofs| Clean
    Mail -->|Send code| SES["SES sender identity"]
    Sign -->|Sign| KMS["KMS · P-256 key"]
    Accept -->|Read public key| KMS
    Accept -->|Commit acceptance| Host[("DynamoDB · host records")]

    SES --> Inbox["Requested inbox"]
```

Each worker scans the **same verifier table** with its own durable cursor.
The rules trigger independent ticks. No function invokes the next phase.
A worker that ran too early can pick up the record on a later tick.

| Pulumi group | Resources to inspect in the topology |
| --- | --- |
| `shared-index` (separate stack) | Composer's API Gateway, directory table and list, begin-change, publish and retire Lambdas. Only discovery is on the client path. |
| `testhost.app` | Shared HTTP API, JWT authorizer, stage, Cognito, DNS, TLS and `testhost.app-records`. |
| `email-verification` → `verification.api` | Start, Confirm, Status, their routes, integrations and invocation grants. |
| `email-verification` → `verification.acceptance` | Scheduled Acceptance Lambda and associated resources. |
| `email-verification` → `verification.backend` | `verification.backend-transactions` and the asymmetric `verification.backend-signing` key. |
| `email-verification` → `verification.runtime` | Email, Signing, Cleanup, the SES identity and a Secrets Manager secret containing separate HMAC and AES keys. Only Start, Confirm and Email can read that secret among the seven functions. |

All seven environment functions use the same ZIP with a fixed mode, separate IAM roles and
CloudWatch log groups. API logs have seven-day retention and scheduled task
logs have fourteen days. The S3 state backend belongs to deployment tooling.
See [permissions by function](reusable-feature.md#ownership-and-permissions),
[stack composition](../../../demo/infrastructure/internal/teststack/stack.go),
[complete API](../../../infrastructure/complete.go), [runtime policies](../../../infrastructure/runtime.go) and [schedules](../../../infrastructure/tasks.go).
