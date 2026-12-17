# Architecture and verification flow

[Design overview](../verification-only-plan.md)

The verifier proves mailbox access for one host operation. The host decides
who may start it and what to do with the signed evidence. The [AWS test host](#aws-test-host)
stops at durable acceptance. A production application also owns eligibility,
account creation and sessions.

Jump to the [AWS verification sequence](#aws-verification-sequence) to trace a request through all seven Lambdas.

## Default: imported library inside the host

Host code imports the verifier. Trusted calls such as `Service.Start` and
`Host.Accept` run inside the calling process. The boxes below describe roles.
Different Lambda invocations can resume the same operation from durable records.

```mermaid
flowchart TD
    C["Client"] --> R["Host routes and authorization"]
    subgraph H["Host process"]
        R --> V["Imported verifier library"]
        V --> A["Host assertion validator and acceptance"]
        A --> W["Durable host work"]
    end
    V --> P["Proof and result storage"]
    V --> K["KMS and email adapters"]
    A --> T["Host trust-state store"]
```

An application can import the library from another repository. A remote
verifier would require a separate [transport contract](separate-deployment.md).

## AWS test host

The [named deployment](deployment-wizard.md#named-deployments) has a shared
discovery stack and one application stack per environment. The directory returns
the API origin and Cognito settings. Verification traffic goes directly to that
environment. The shared index never receives the address, code or assertion.

### Request path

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
permission. The [mobile adapter](../../internal/testhost/mobile.go) scopes the
operation to the Cognito subject. The [operator client](test-host.md#run-an-email-verification)
uses IAM to invoke functions directly in a separate operation namespace.

### Background work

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
| `testhost.app` | Mobile API, Cognito, DNS and TLS, `testhost.app-records`, Start, Confirm, Status and Acceptance. |
| `email-verification` → `verification.backend` | `verification.backend-transactions` and the asymmetric `verification.backend-signing` key. |
| `email-verification` → `verification.runtime` | Email, Signing, Cleanup, the SES identity and a Secrets Manager secret containing separate HMAC and AES keys. Only Start, Confirm and Email can read that secret among the seven functions. |

All seven environment functions use the same ZIP with a fixed mode, separate IAM roles and
CloudWatch log groups. API logs have seven-day retention and scheduled task
logs have fourteen days. The S3 state backend belongs to deployment tooling.
See [permissions by function](reusable-feature.md#ownership-and-permissions),
[stack composition](../../infrastructure/internal/teststack/stack.go),
[runtime policies](../../infrastructure/runtime.go) and [schedules](../../infrastructure/tasks.go).

## Storage default

Use separate verifier-owned and host-owned DynamoDB on-demand tables in the
default deployment. The host provisions both; each component manages its own
records. The verifier keeps results for reliable handoff and recovery; the host
owns accepted evidence and its longer-term retention. See
[Storage ownership](storage-ownership.md) for the ownership table and diagram.
Other host databases remain possible through compatible storage contracts.

## Responsibility boundary

```mermaid
flowchart TD
    Client["Client app"] --> Host["Host orchestration"]
    Host --> Pending["Host pending operations"]
    Host --> Verifier["Email verifier"]
    Verifier --> Proofs["Verifier proof storage"]
    Verifier --> Mail["SES email delivery"]
    Verifier --> Signer["Assertion signer"]
    Signer --> Host
    Host --> Identity["Host identity system"]
```

The host imports and deploys the module. These boxes are responsibility boundaries,
not a requirement for separate services. A composed handler can call the library
directly; separate Lambdas require authenticated, encrypted communication.
A signature does not make evidence independent of the host that controls the
verifier code and signing permissions.

In the demo, Cognito authenticates invited testers. The address they verify
can differ from their login address. Each new operation can target a different
inbox. Retrying an operation cannot redirect the original code.

## Proposed verification flow

This sequence traces one successful demo request. The client keeps
secret A locally until confirmation. The host looks up the internal transaction
ID using the caller's operation ID.

```mermaid
sequenceDiagram
    participant C as Client
    participant H as Host API
    participant V as Verifier library
    participant W as Scheduled workers
    participant M as Mailbox
    C->>C: Generate operation ID and secret A
    C->>H: Start with email, challenge of A and authorized_at
    H->>H: Bind request and nonce, prepare and dispatch once
    H->>V: Start with authorized permit
    V->>V: Commit transaction, proof hashes and encrypted mail
    V-->>H: Transaction ID
    H->>H: Bind transaction to host operation
    H-->>C: Pending
    W->>M: Email worker sends code C through SES
    M-->>C: Tester enters C
    C->>H: Confirm with operation, A and C
    H->>V: Check proofs and consume once
    V-->>H: Confirmed
    H-->>C: Confirmed, acceptance pending
    W->>W: Signing stores the KMS-signed assertion
    W->>W: Acceptance validates, commits host work and acknowledges
    C->>H: Poll status for this operation
    H-->>C: State and accepted flag
```

**Confirmed** means the proofs passed. **Ready** means a signed result is
stored. **Accepted** is a separate host flag. It can become true before the
verifier records **acknowledged**. A lost response calls for a status check.
See the [exact request fields](test-host.md#connect-an-android-demo).

The library supports A with either link proof B or six-digit code C. The
[default SES renderer](../../adapters/sesmailer/mailer.go) sends only C and
the demo exposes only A+C. Proofs expire after ten minutes by default.
Losing A requires starting over. There is no resend endpoint.

## AWS verification sequence

This expands the [general flow](#proposed-verification-flow) for the authenticated
mobile demo. The verifier library runs inside the calling Lambda. Each of the
four workers has its own one-minute EventBridge rule and scans the transactions
table independently. The numbered phases show one successful run. Polling can
begin after Start, and cleanup can run as soon as proofs are spent or expired.

```mermaid
sequenceDiagram
    autonumber
    participant C as Client
    participant H as Host API
    participant V as Verifier library
    participant W as Scheduled workers
    participant M as Mailbox

    rect rgba(70,130,200,0.12)
    Note over C,H: 1. Authentication and initiation
    C->>C: Generate operation ID and secret A
    C->>H: Email, SHA-256 challenge of A and authorized_at
    Note over H: API Gateway HTTP API<br/>Cognito JWT authorizer<br/>Start Lambda
    H->>H: Validate request and generate nonce
    Note over H: DynamoDB — Host records<br/>Persist request and dispatch authorization
    H->>V: Start with authorized permit
    Note over V: Secrets Manager<br/>Load HMAC and AES keys
    V->>V: Generate transaction ID and proofs B and C
    Note over V: DynamoDB — Transactions<br/>Store proof hashes, encrypted mail and deadlines
    V-->>H: Transaction ID
    H->>H: Bind transaction to host operation
    Note over H: DynamoDB — Host records
    H-->>C: Pending
    end

    rect rgba(220,150,40,0.12)
    Note over W,M: 2. Email delivery
    Note over W: EventBridge — Every minute<br/>Email Lambda
    W->>W: Find pending email jobs
    Note over W: DynamoDB — Transactions<br/>Secrets Manager — AES key
    W->>W: Decrypt queued email
    W->>M: Amazon SES sends six-digit code C
    Note over W: DynamoDB — Transactions<br/>Record send and clear encrypted payload
    M-->>C: Tester enters code C
    end

    rect rgba(70,170,110,0.12)
    Note over C,V: 3. Proof confirmation
    C->>H: Operation ID, secret A and code C
    Note over H: API Gateway HTTP API<br/>Cognito JWT authorizer<br/>Confirm Lambda
    H->>H: Retrieve original request bindings
    Note over H: DynamoDB — Host records
    H->>V: Validate A and C
    Note over V: Secrets Manager — HMAC key<br/>DynamoDB — Transactions
    V->>V: Check expiry, attempts and proof hashes
    V->>V: Atomically consume proofs
    Note over V: DynamoDB — Transactions<br/>State = confirmed
    V-->>H: Confirmed
    H-->>C: Confirmed, acceptance pending
    end

    rect rgba(155,95,210,0.12)
    Note over V,W: 4. Assertion signing
    Note over W: EventBridge — Every minute<br/>Signing Lambda
    W->>W: Find confirmed transactions
    Note over W: DynamoDB — Transactions<br/>Reserve assertion ID and timestamps
    W->>W: Sign JWT assertion
    Note over W: AWS KMS — ES256 signing<br/>Asymmetric P-256 key
    W->>W: Persist signed assertion
    Note over W: DynamoDB — Transactions<br/>State = ready
    end

    rect rgba(50,180,180,0.12)
    Note over H,W: 5. Host acceptance
    Note over W: EventBridge — Every minute<br/>Acceptance Lambda
    W->>W: Retrieve signed assertion
    Note over W: DynamoDB — Transactions<br/>KMS — DescribeKey and GetPublicKey
    W->>W: Validate signature, issuer, audience and bindings
    W->>W: Atomically accept verification
    Note over W: DynamoDB — Host records<br/>Accepted assertion ID and WorkPending = true
    W->>W: Acknowledge result delivery
    Note over W: DynamoDB — Transactions<br/>State = acknowledged
    end

    rect rgba(70,130,200,0.12)
    Note over C,H: 6. Client status
    loop Until accepted or terminal failure
        C->>H: Poll status with operation ID
        Note over H: API Gateway HTTP API<br/>Cognito JWT authorizer<br/>Status Lambda
        H->>H: Read verification and acceptance state
        Note over H: DynamoDB — Host records<br/>DynamoDB — Transactions
        H-->>C: State and accepted flag
    end
    end

    rect rgba(150,150,150,0.12)
    Note over V,W: 7. Independent cleanup
    Note over W: EventBridge — Every minute<br/>Cleanup Lambda
    W->>W: Find expired or consumed proofs
    Note over W: DynamoDB — Transactions<br/>Clear residual proof material<br/>Preserve durable records
    end
```

### Lambda functions by phase

Match the phase headings above to these Pulumi logical names in the
[deployment topology](deployment-wizard.md#api-and-worker-resources).
Each Lambda has a dedicated IAM role and CloudWatch log group. For the exact
permissions, see [ownership and permissions](reusable-feature.md#ownership-and-permissions).

| Phase | Lambda | Pulumi logical name |
| --- | --- | --- |
| 1 | Start | `testhost-app-start-lambda` |
| 2 | Email | `verification-runtime-email-lambda` |
| 3 | Confirm | `testhost-app-confirm-lambda` |
| 4 | Signing | `verification-runtime-signing-lambda` |
| 5 | Acceptance | `testhost-app-acceptance-lambda` |
| 6 | Status | `testhost-app-status-lambda` |
| 7 | Cleanup | `verification-runtime-cleanup-lambda` |

### Shared AWS resources

| Resource in the environment | Pulumi logical name |
| --- | --- |
| API Gateway HTTP API | `testhost.app-demo-api` |
| API Gateway JWT authorizer | `testhost.app-demo-auth` |
| Cognito user pool | `testhost.app-demo-users` |
| DynamoDB host records | `testhost.app-records` |
| DynamoDB verifier transactions | `verification.backend-transactions` |
| KMS signing key | `verification.backend-signing` |
| Secrets Manager proof and encryption keys | `verification.runtime-secrets` |
| SES sender identity | `verification.runtime-sender` |

## Signed result and request binding

The host generates a cryptographically random nonce (32 bytes) and
binds it to the email, operation, challenge, audience and deadlines. A signup
host must also retain the original session and account context. The verifier creates its own
transaction ID. Keep the two identifiers separate; neither is an authorization
credential by itself.

| Signed field | Purpose |
| --- | --- |
| Issuer and audience | Identify the trusted verifier and intended host |
| Email and successful verification result | State what was verified |
| Host nonce | Bind evidence to the host's pending operation |
| Verifier transaction ID | Identify this verification transaction |
| Verification time, issuance time and expiration | Bound freshness and acceptance |
| Assertion ID | Identify the result for deduplication |

This is evidence of mailbox access, not an access token or proof of legal identity.
Operation names can remain private to the host through the nonce mapping.

## Replay prevention and crash recovery

```mermaid
flowchart TD
    Result["Trusted delivery"] --> State{"Already accepted?"}
    State -->|Yes| Same{"Exact stored assertion?"}
    Same -->|Yes| Prior["Historical acknowledgment"]
    Same -->|No| Reject["Reject"]
    State -->|No| Valid{"Pending, bound, trusted and fresh?"}
    Valid -->|No| Reject
    Valid -->|Yes| Commit["Atomically accept and record durable work"]

    Commit -.-> Work["Execute host action idempotently"]
    Work --> Done["Record outcome"]
    Work -->|Transient failure| Retry["Retry same operation"]
    Retry --> Work
```

A signature prevents tampering; it does not prevent replay or a thief submitting
first. Host acceptance must check the trusted key and allowed algorithm, issuer,
audience, time bounds, email, nonce, transaction, and original operation context.
Concurrent acceptance must have one winner. Atomically record acceptance and
durable follow-up work, then make external actions retry-safe. Do not claim a
distributed exactly-once guarantee.

After [confirmation](confirmation.md), the signing worker fixes the assertion
ID and timestamps before calling KMS. [Delivery retries](result-delivery.md)
reuse the stored assertion. If the host committed acceptance before a crash,
an exact duplicate can recover acknowledgment even after expiry. The demo
stops at the durable work marker. Executing the business action and recording
its outcome are responsibilities of the embedding application.

## Host validation and storage boundary

The [demo acceptance adapter](../../internal/testhost/aws.go) loads the configured
KMS key directly. The diagram below describes the **planned production trust
distribution** for hosts that need published key history. The demo provisions
neither a key archive nor a JWKS endpoint.

```mermaid
flowchart TD
 subgraph Publisher["Verifier and publishing infrastructure"]
 S["Current S3 key-status document"]
 E["HTTPS status endpoint"]
 S --> E
 end
 subgraph Host["Host runtime"]
 V["Validation library"]
 I["CommitTrust via storage.Store"]
 D["DynamoDB adapter"]
 C["In-memory key and status cache"]
 V --> I
 I --> D
 V <--> C
 end
 S -->|AWS SDK| V
 E -->|HTTPS| V
 D <--> T["Host-owned durable trust checkpoint"]
```

The store interface and adapter run inside the host. The verifier service has no access to the host database. The checkpoint is not a copy of the public-key archive.
