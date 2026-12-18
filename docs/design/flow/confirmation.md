# Confirmation and recoverable assertion issuance

[Design index](../README.md) · [Initiation](initiation.md)

[Service.Confirm](../../../core.go) accepts A plus exactly one of B or C.
The [demo API](../../../demo/docs/test-host.md#connect-an-android-demo) takes `operation`, `secret`
and `code`. Its host looks up the transaction ID. The diagram below shows
the library boundary including the optional link path.

## Confirmation inputs and validation

The host supplies the transaction ID, secret A, and either link proof B or
code C. A is mandatory; B alone, C alone, and B+C cannot confirm. Validate A against
the stored challenge and validate the chosen email proof against the current
transaction and proof generation. Preserve expiry, attempt budgets, resend
invalidation and request bindings from the existing design. Do not accept new
email, audience or nonce bindings supplied during confirmation.

Use protected transport; do not log proof secrets. Opening an email link alone
must not consume verification. The transaction ID identifies a record and is
never sufficient authorization to confirm or retrieve its status.

## Atomic confirmation boundary

A single atomic conditional transition must:

1. Confirm the transaction only while its current proofs are valid and usable.
2. Consume its email proofs, preventing either proof from producing another success.
3. Persist the original successful verification time and immutable request bindings.
4. Create durable pending work to issue the assertion.

The condition must protect against concurrent confirmation, expiry, exhausted
attempt limits and resend changes occurring after an initial read. Only one
confirmation wins. Storage failure must not leave consumed proofs without
recoverable issuance work, or report successful confirmation before commit.

```mermaid
sequenceDiagram
    participant C as Client
    participant V as Verifier
    participant D as Verifier durable storage
    participant W as Issuance worker
    participant K as KMS
    C->>V: Transaction ID, A, and B or C
    V->>V: Validate proofs, bindings, expiry and limits
    V->>D: Atomically confirm, consume proofs and record issuance work
    D-->>V: Commit succeeds
    V-->>C: Proof confirmed, result pending
    W->>D: Resume durable issuance work
    W->>K: Sign assertion with authorized key
    alt Signing succeeds
        K-->>W: Signature
        W->>D: Persist selected signed result before release
    else Temporary signing failure
        K-->>W: Failure
        W->>D: Preserve work for bounded retry
    end
```

The worker is a logical responsibility; this does not require a new Lambda.
Proof confirmation, result readiness, and host acceptance are distinct milestones.
A confirmation response is not itself the signed evidence authorizing host action.

## Recovery and retries

- Before confirmation commit: no successful confirmation exists; a retry must
  satisfy the current proof checks.
- After commit but before the response, poll Status. A duplicate Confirm with
  matching A returns `ErrState` (HTTP 409, `retry_later` in the demo).
- After commit but before signing: resume durable issuance work after a crash
  or temporary KMS outage. Do not ask the user to repeat proof validation while
  the original evidence remains usable.
- After a result is durably selected: reuse that result for delivery retries.
  Never release an unpersisted candidate that could be replaced after a crash.
- Concurrent issuance workers must select one durable result. Signing may be
  retried; this is not a guarantee of exactly one KMS invocation.

Preserve the original verification time throughout recovery. Preserve the
assertion identity, bindings and original expiration once assigned; retries must
not renew an acceptance window. Issuance time and expiration must be fixed
durably for the issuance attempt before retryable signing, rather than recalculated
after each failure. `ReserveIssue` persists the claims, attempt count and next eligible time.
`SaveResult` conditionally selects one result for that assertion ID.

```mermaid
flowchart TD
    P["Pending proof"] --> V{"Proofs and current transaction valid?"}
    V -->|No| R["Reject attempt under existing limits"]
    V -->|Yes| C["Atomic confirmation and durable issuance work"]
    C --> W["Confirmed; result pending"]
    W --> S{"Signing and result persistence succeed?"}
    S -->|Yes| D["Result ready for trusted delivery"]
    S -->|Temporary failure| T{"Original acceptance window still usable?"}
    T -->|Yes| W
    T -->|No| E["Fresh verification required"]
    D --> H["Host independently validates and accepts once"]
```

The maximum verification age and all assertion, key and host deadlines still
apply. Recovery cannot guarantee eventual acceptance after an unlimited outage.
The verifier need not know a private host-operation deadline: the host enforces
that deadline independently and may reject a result the verifier has produced.
Never restore consumed proofs or rewrite verification time to bypass expiration.

## Authorization of repeated requests

Every repeated confirmation or status request must establish authorization for
the original transaction. Transaction ID alone is insufficient. Do not interpret
consumed email proofs as a new confirmation. The demo requires a Cognito access token or IAM invocation permission.
See [status credentials](client-status.md) for other hosts.

## Acceptance scenarios

- Valid A+B or A+C confirms only its bound transaction.
- Missing or incorrect A fails, including valid B+C without A.
- Expired, superseded or exhausted proofs cannot win a confirmation race.
- Concurrent confirmations produce one successful durable transition.
- An authorized Status request recovers progress after a lost response.
- Crash or storage failure cannot strand consumed proofs without issuance work.
- KMS recovery preserves the original verification time and fixed issuance claims.
- Concurrent signing and crashes around result persistence expose one selected result.
- Long outages do not extend acceptance; the host still checks every deadline.
- Confirmation status never substitutes for signed evidence or host acceptance.

## Remaining decisions

Resend generations, production worker coordination and recovery after exhaustion
remain application work. See [result delivery](result-delivery.md) and
[assertion timing](assertions.md).
