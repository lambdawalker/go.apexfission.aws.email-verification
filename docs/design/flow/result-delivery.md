# Result delivery and host acknowledgment

[Design index](../README.md) · [Confirmation](confirmation.md)

The [acceptance worker](../../../worker/worker.go) uses the trusted in-process
path. [Deliver](../../../worker.go) reserves a delivery attempt, calls
[Host.Accept](../../../assertion.go), runs any pending verified callback and
records acknowledgment in the verifier table. A remote delivery protocol and automatic reconciliation are deferred.

## Durable result and delivery routes

Persist the selected signed assertion and recoverable pending delivery work before
any delivery attempt. Every retry uses the same assertion bytes, assertion ID,
bindings, verification time and original expiration. A crash must not lose an
undelivered result or cause a new assertion to be issued for the same delivery.

| Deployment | Delivery |
| --- | --- |
| Composed host and verifier | Invoke the host acceptance handler directly through trusted code. |
| Separate services or Lambdas | Use an authenticated, encrypted backend call to the destination configured for that host. |

Both routes use the same host acceptance rules. Never accept a client-supplied
callback URL as the delivery destination. Authenticate and authorize the sender
for the intended host and issuer; authenticate the recipient and acknowledgment.
Transport authentication does not replace assertion validation.

## Acceptance and acknowledgment

For a first acceptance, the host checks the signature, current key trust,
schema, issuer, audience, email, transaction, nonce, original operation context
and all applicable deadlines. Atomically consume the matching pending operation
and persist acceptance plus durable follow-up work. Acknowledge only after that
commit succeeds. Receipt of a message alone is not acceptance.

In the [Complete API](../aws/complete-api.md), `Hooks.OnVerified` supplies
application code to the Acceptance Lambda. Library callers can use
`Host.WithVerifiedHandler` and pass the returned host to `Service.Deliver`.
Calling `Host.Accept` alone only records acceptance and the work marker.

## Normal delivery and lost acknowledgment

```mermaid
sequenceDiagram
    participant W as Acceptance Lambda
    participant V as DynamoDB transactions
    participant H as DynamoDB host records
    participant A as Application callback
    W->>V: Reserve attempt for stored assertion
    W->>H: Commit first acceptance and WorkPending together
    alt OnVerified configured
        W->>H: Check accepted ID and pending marker
        W->>A: Pass verified result keyed by assertion ID
        A-->>W: Success
        W->>H: Conditionally clear WorkPending
    else Demo
        Note over W,H: Keep WorkPending set
    end
    W->>V: Record acknowledgment
    opt Acknowledgment write did not commit
        W->>V: Reserve next eligible attempt
        W->>H: Match the exact accepted assertion
        Note over W,H: Skip completed work or absent callback
        W->>V: Retry acknowledgment
    end
```

The callback receives the stored host, operation, email, transaction ID and
assertion ID. For mobile calls, the operation is scoped to the authenticated
subject. Deduplicate business effects by `AssertionID`. Two workers can read
the same pending marker, or a worker can crash after an external write but
before clearing the marker.

| Failure point | What the next eligible delivery does |
| --- | --- |
| Before acceptance commits | Validate the original assertion against current trust and deadlines. |
| Callback returns an error | Match the accepted assertion and retry pending work. |
| Callback succeeds but the marker write fails | Reread the marker. If still pending, the callback can run again. |
| Marker cleared but acknowledgment missing | Skip the callback and retry acknowledgment. |

The [demo policy](../../../demo/internal/testhost/policy.go) installs no callback.
Acknowledgment there confirms durable acceptance. It leaves `WorkPending`
set and creates no account.

## Duplicate delivery and expiration

An authenticated duplicate must match the durable record of the original
accepted assertion and its operation bindings, not merely present a reused
assertion ID. Retain sufficient immutable evidence or a digest of the exact
accepted assertion to detect conflicting content. Reject conflicting reuse.

A matching duplicate returns recorded acceptance without accepting again or
creating new work. This remains valid when the assertion has since expired:
it reports an earlier committed event and does not bypass deadlines for a first
acceptance. Historical acknowledgment also does not restore rights withdrawn
after revocation; host remediation and current operation outcome remain separate.

```mermaid
flowchart TD
    D["Delivery attempt"] --> A{"Caller and route authorized?"}
    A -->|No| R["Reject"]
    A -->|Yes| P{"Matching durable acceptance exists?"}
    P -->|Yes| K["Continue delivery with stored work state"]
    P -->|Conflicting identity| R
    P -->|No| V{"Assertion and pending operation valid now?"}
    V -->|Yes| C["Atomically accept and record work"]
    C --> K
    V -->|Permanent invalidity or expired| R
    V -->|Temporary dependency failure| T["Retryable response"]
```

Concurrent first deliveries must have one acceptance winner. On a conflict,
reread the durable record and apply duplicate/conflict rules. Storage failure
must never be reported as successful acceptance.

## Failure handling and reconciliation

In the demo, binding and KMS trust loading precede reservation. Failures there
can recur on later ticks without consuming a delivery attempt. After reservation,
an acceptance, callback or acknowledgment failure can consume the attempt.
If the result remains ready at the attempt limit, Status reports
`unresolved_delivery` even if the host has accepted it. Reconcile the stored
acceptance, work marker and application effects before retrying business work.
There is no automatic reconciliation or separate permanent-rejection state.

### Production recovery policy

Temporary transport, trust-source or storage failures should use bounded retries with
backoff. Retry scheduling survives process restarts. Invalid assertions and
mismatched bindings are permanent rejections for that result; unavailable trust
information is a retryable availability failure, not an invalid assertion.

If no acceptance occurred within the effective acceptance window, require fresh
verification. A timeout or lost acknowledgment does not prove that acceptance
failed. Once first acceptance is no longer possible, an authenticated retry or
status reconciliation may still obtain historical acknowledgment; it must never
create a new acceptance from expired evidence. While the host is unreachable,
retain an unresolved delivery outcome rather than claim either success or
definitive non-acceptance.

Never extend expiration or re-sign with fresh timestamps to resolve delivery
uncertainty. The host enforces its private operation deadline even when the
verifier does not know that deadline. Persist acknowledgment before retiring
pending delivery work.

## Client completion

The client obtains progress and completion from the host under authorization
bound to its original operation/session. A transaction identifier alone is
insufficient. Use the agreed [client status authorization](client-status.md)
contract: an authorized host session or a read-only operation-scoped token.
Keep these milestones distinct:

| Milestone | Meaning |
| --- | --- |
| Email verified | Required proofs were confirmed. |
| Host accepted | Evidence was durably accepted for the bound operation. |
| Operation complete | The host action finished and its outcome was recorded. |

The host reports action failure or pending work accurately even after accepting
verification. Do not expose assertions in result URLs or logs. The [demo polls Status](../../../demo/docs/test-host.md#connect-an-android-demo). Other hosts
choose their own client transport.

## Acceptance scenarios

Test crash before delivery, host crash before/after acceptance commit, lost
acknowledgment, concurrent deliveries, identical retries after expiration,
conflicting assertion-ID reuse, unavailable dependencies, permanent rejection,
revocation after prior acceptance, and host-action failure after acknowledgment.
Verify retries neither renew evidence nor duplicate durable host work.

## Remaining decisions

Specify service authentication, exact delivery/acknowledgment fields and errors,
remote retry behavior, reconciliation routes, remaining client status credential
and transport details from [Client status authorization](client-status.md), and retention of results, acceptance records and deduplication evidence.
These details must preserve the agreed semantics above.
