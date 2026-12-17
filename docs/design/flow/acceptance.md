# Host acceptance and recovery

[Design index](../README.md)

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

See the [assertion schema](assertions.md) for field types and acceptance windows.
