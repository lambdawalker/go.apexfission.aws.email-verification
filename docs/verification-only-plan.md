# Verification-only email module

Start with the [architecture and AWS diagrams](design/architecture.md#aws-test-host)
or the [implementation status](implementation-status.md). The verifier signs
evidence of access to a mailbox for a specific request. The host owns accounts,
eligibility and sessions. The demo uses Cognito to authenticate testers and
ends at host acceptance.

## Default deployment

The verifier runs as an imported library inside the host process. Trusted internal
calls are the default; no extra host-to-verifier shared secret or network
endpoint is required for these calls. Separate-service deployment is deferred to
[its own design document](design/separate-deployment.md).

Default storage is DynamoDB on-demand with separate verifier and host tables.
See [storage ownership](design/storage-ownership.md) for record responsibilities,
result cleanup boundaries and adapter flexibility.

## Design documents

| Document | Contents |
| --- | --- |
| [Architecture and verification flow](design/architecture.md) | Core design |
| [Storage ownership and default database](design/storage-ownership.md) | Separate DynamoDB tables and retention responsibilities |
| [Retry, retention and timing validation](design/retry-retention-validation.md) | Five attempts, safe cleanup and required deployment checks |
| [Verification initiation](design/initiation.md) | Authorized start, idempotency and delivery diagrams |
| [Confirmation and recoverable issuance](design/confirmation.md) | Atomic proof consumption and signing recovery |
| [Result delivery and acknowledgment](design/result-delivery.md) | Trusted handoff, duplicate delivery and client completion |
| [Client status authorization](design/client-status.md) | Read-only token, lifetime and recovery |
| [Assertions and acceptance timing](design/assertions.md) | Core design |
| [Signing and key distribution](design/keys/signing-and-distribution.md) | Key management |
| [Cache policy and operational alerts](design/operations/cache-and-alerts.md) | Host operations |
| [Rotation and publication](design/keys/rotation.md) | Key management |
| [Public-key archive and signed records](design/keys/archive.md) | Key management |
| [Key lifecycle, revocation and retention](design/keys/lifecycle-and-revocation.md) | Key management |
| [Implementation decisions](design/implementation.md) | Core design |
| [Security and acceptance scenarios](design/security.md) | Core design |

## Deployment guides

- [Composer integration](design/composer-integration.md) and [reusable workers](design/reusable-feature.md)
- [Deployment wizard](design/deployment-wizard.md) and [environment discovery](design/test-host-discovery.md)
- [Test host and operator client](design/test-host.md)

The archive, key publication, rotation and operational alert documents describe
production plans. The demo loads one pinned KMS public key per delivery attempt.

## Separate drafts and references

- [Separate host and verifier deployment](design/separate-deployment.md): deferred elaboration.
- [IP and location signals](ip-location-signals-draft.md) remain an optional, unapproved draft.
- [Related efforts and reading list](related-efforts.md).

## Previous section links

The original sections have moved to the focused documents above. These headings
preserve existing deep links.

### Responsibility boundary

[Read this section](design/architecture.md#responsibility-boundary).

### Proposed verification flow

[Read this section](design/architecture.md#proposed-verification-flow).

### Signed result and request binding

[Read this section](design/architecture.md#signed-result-and-request-binding).

### Replay prevention and crash recovery

[Read this section](design/architecture.md#replay-prevention-and-crash-recovery).

### Assertion schema, signing, and trusted keys

[Read this section](design/assertions.md#assertion-schema-signing-and-trusted-keys).

### Format and initial schema

[Read this section](design/assertions.md#format-and-initial-schema).

### Configurable timing and host acceptance

[Read this section](design/assertions.md#configurable-timing-and-host-acceptance).

### Examples with the default configuration

[Read this section](design/assertions.md#examples-with-the-default-configuration).

### ID encoding and email comparison

[Read this section](design/assertions.md#id-encoding-and-email-comparison).

### Schema evolution

[Read this section](design/assertions.md#schema-evolution).

### Selected signing algorithm: ES256

[Read this section](design/keys/signing-and-distribution.md#selected-signing-algorithm-es256).

### Future TODO: quantum-resistant signatures

[Read this section](design/keys/signing-and-distribution.md#future-todo-quantum-resistant-signatures).

### AWS signing and public-key distribution

[Read this section](design/keys/signing-and-distribution.md#aws-signing-and-public-key-distribution).

### Public-key retrieval: direct AWS access or HTTPS JWKS

[Read this section](design/keys/signing-and-distribution.md#public-key-retrieval-direct-aws-access-or-https-jwks).

### Optional HTTPS publication

[Read this section](design/keys/signing-and-distribution.md#optional-https-publication).

### Cache refresh and outage policy

[Read this section](design/operations/cache-and-alerts.md#cache-refresh-and-outage-policy).

### Infrastructure plan: monitoring and alert delivery

[Read this section](design/operations/cache-and-alerts.md#infrastructure-plan-monitoring-and-alert-delivery).

### Future TODO: dedicated operational signal and incident system

[Read this section](design/operations/cache-and-alerts.md#future-todo-dedicated-operational-signal-and-incident-system).

### Rotation cadence

[Read this section](design/keys/rotation.md#rotation-cadence).

### Publication readiness and consumer responsibility

[Read this section](design/keys/rotation.md#publication-readiness-and-consumer-responsibility).

### First-draft public-key archive and signed records

[Read this section](design/keys/archive.md#first-draft-public-key-archive-and-signed-records).

### Signed public-key record format

[Read this section](design/keys/archive.md#signed-public-key-record-format).

### Explicitly accepted first-draft risks and limits

[Read this section](design/keys/archive.md#explicitly-accepted-first-draft-risks-and-limits).

### Rotation lifecycle

[Read this section](design/keys/lifecycle-and-revocation.md#rotation-lifecycle).

### Emergency revocation distribution and recovery

[Read this section](design/keys/lifecycle-and-revocation.md#emergency-revocation-distribution-and-recovery).

### Host-owned review of previously accepted proofs

[Read this section](design/keys/lifecycle-and-revocation.md#host-owned-review-of-previously-accepted-proofs).

### Retired KMS-key retention

[Read this section](design/keys/lifecycle-and-revocation.md#retired-kms-key-retention).

### Decisions still open for this item

[Read this section](design/keys/lifecycle-and-revocation.md#decisions-still-open-for-this-item).

### Next implementation decisions

[Read this section](design/implementation.md#next-implementation-decisions).

### Signup security, mailbox compromise, and standards

[Read this section](design/security.md#signup-security-mailbox-compromise-and-standards).

### Security decisions and limits

[Read this section](design/security.md#security-decisions-and-limits).

### Separate draft

[Read this section](design/security.md#separate-draft).

### Standards and practices we borrow

[Read this section](design/security.md#standards-and-practices-we-borrow).

### Acceptance scenarios to add before implementation is considered complete

[Read this section](design/security.md#acceptance-scenarios-to-add-before-implementation-is-considered-complete).

## Design diagram

This is the target production design. See the [AWS test host](design/architecture.md#aws-test-host)
for current resources and request paths.

```mermaid
flowchart TD
 V["Verifier: prove mailbox access"] --> A["Signed assertion"]
 A --> H["Host validator"]
 S["Authoritative key status and public keys"] --> H
 H <--> D["Host durable trust history"]
 H --> O["Host operation acceptance"]
 O --> W["Host account or session action"]
```
