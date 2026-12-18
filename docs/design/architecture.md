# Architecture and verification flow

[Design index](README.md)

The verifier proves mailbox access for one host operation. The host decides
who may start it and what to do with the signed evidence. The [AWS test host](aws/topology.md#aws-test-host)
stops at durable acceptance. A production application also owns eligibility,
account creation and sessions.

Jump to the [AWS verification sequence](aws/verification-sequence.md#aws-verification-sequence) to trace a request through all seven Lambdas.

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
    W->>W: Acceptance validates, stores evidence and a work marker, then acknowledges
    C->>H: Poll status for this operation
    H-->>C: State and accepted flag
```

**Confirmed** means the proofs passed. **Ready** means a signed result is
stored. **Accepted** is a separate host flag. It can become true before the
verifier records **acknowledged**. A lost response calls for a status check.
See the [exact request fields](../../demo/docs/test-host.md#connect-an-android-demo).

The library supports A with either link proof B or six-digit code C. The
[default SES renderer](../../adapters/sesmailer/mailer.go) sends only C and
the demo exposes only A+C. Proofs expire after ten minutes by default.
Losing A requires starting over. There is no resend endpoint.

## AWS test host

The shared directory supplies connection settings. Verification requests go
directly to the selected environment. The [Complete API](aws/complete-api.md)
provides all seven Lambdas and attaches routes to the demo's gateway. The
[Pulumi groups](aws/topology.md#pulumi-ownership) show which resources move
with the feature. The demo supplies authorization and omits the optional
[verified callback](flow/result-delivery.md#normal-delivery-and-lost-acknowledgment).

- <a name="request-path"></a>[Request path](aws/topology.md#request-path) follows a mobile request from Cognito through API Gateway to the three API Lambdas.
- <a name="background-work"></a>[Background work](aws/topology.md#background-work) shows how four independent workers coordinate through DynamoDB.

## AWS verification sequence

[Trace all seven phases](aws/verification-sequence.md) from initiation to cleanup.
Use the Pulumi lookup tables to find the
<a name="lambda-functions-by-phase"></a>[Lambda for each phase](aws/verification-sequence.md#lambda-functions-by-phase)
and the <a name="shared-aws-resources"></a>[shared resources](aws/verification-sequence.md#shared-aws-resources)
in the deployment report.

## Storage default

Use separate verifier-owned and host-owned DynamoDB on-demand tables in the
default deployment. The host provisions both; each component manages its own
records. The verifier keeps results for reliable handoff and recovery; the host
owns accepted evidence and its longer-term retention. See
[Storage ownership](flow/storage-ownership.md) for the ownership table and diagram.
Other host databases remain possible through compatible storage contracts.

## Signed result and request binding

The [signed fields](flow/acceptance.md#signed-result-and-request-binding) bind evidence to the original host operation.

## Replay prevention and crash recovery

[Host acceptance](flow/acceptance.md#replay-prevention-and-crash-recovery) records work once and can acknowledge an exact duplicate after a crash.

## Host validation and storage boundary

The demo pins one KMS key. The [production trust design](keys/signing-and-distribution.md#host-validation-and-storage-boundary)
describes how a host could use published key history and a durable checkpoint.
