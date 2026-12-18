# Email verification design

Start with the [architecture and general sequence](architecture.md). For a deployed
environment, open the [AWS topology](aws/topology.md) or the
[step-by-step AWS sequence](aws/verification-sequence.md).

## Verification flow

| Question | Guide |
| --- | --- |
| How does the host start a request and retry it safely? | [Initiation](flow/initiation.md) |
| What happens when the user enters a code? | [Confirmation](flow/confirmation.md) |
| What does the verifier sign? | [Assertion schema and timing](flow/assertions.md) |
| How does the host accept a result once? | [Acceptance and recovery](flow/acceptance.md) · [Delivery and acknowledgment](flow/result-delivery.md) |
| How can a client check progress? | [Status authorization](flow/client-status.md) |
| Who owns each record and how long does it live? | [Storage](flow/storage-ownership.md) · [Retries and retention](flow/retry-retention-validation.md) |

## AWS and deployment

- **Inspect a deployment** — [Pulumi groups](aws/topology.md#pulumi-ownership) · [Existing stack migration](aws/reusable-feature.md#existing-demo-migration)
- **Deploy the demo** — [Wizard setup](../../demo/docs/deployment-wizard.md) · [Environment discovery](../../demo/docs/test-host-discovery.md)
- **Run a test** — [Android requests and operator client](../../demo/docs/test-host.md) · [Lambda names by phase](aws/verification-sequence.md#lambda-functions-by-phase)
- **Embed the feature** — [Complete API](aws/complete-api.md) · [Composer integration](aws/composer-integration.md) · [Worker responsibilities and permissions](aws/reusable-feature.md)

## Security and key management

The demo reads its [signing key](keys/signing-and-distribution.md) directly from KMS.
Review [security scenarios](security.md) for what a successful verification proves.
The production plans cover [rotation](keys/rotation.md), [revocation](keys/lifecycle-and-revocation.md),
[archival](keys/archive.md) and [cache policy and alerts](operations/cache-and-alerts.md).

## Implementation and proposals

- [Implementation status](../implementation-status.md) · [Implementation decisions](implementation.md)
- [Separate services](separate-deployment.md) · [Optional IP and location signals](../ip-location-signals-draft.md)
- [Original design plan](../verification-only-plan.md) · [Related work](../related-efforts.md)
