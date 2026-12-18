# AWS verification sequence

[Design index](../README.md)

This expands the [general flow](../architecture.md#proposed-verification-flow) for the authenticated
mobile demo. The verifier library runs inside the calling Lambda. Each of the
four workers has its own one-minute EventBridge rule and scans the transactions
table independently. The numbered phases show one successful run. Polling can
begin after Start, and cleanup can run as soon as proofs are spent or expired.

Phase 5 shows the demo with no business callback. Applications that configure
`Hooks.OnVerified` run it inside Acceptance before acknowledgment. See the
[callback and retry sequence](../flow/result-delivery.md#normal-delivery-and-lost-acknowledgment).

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

## Lambda functions by phase

The demo preserves historical `testhost` names for migrated resources under
`verification.api` and `verification.acceptance`. New consumers choose their own prefix.
Match the phase headings above to these Pulumi logical names in the
[deployment topology](../../../demo/docs/deployment-wizard.md#api-and-worker-resources).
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

## Shared AWS resources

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

See the [AWS topology](topology.md) for the connections between resources.
