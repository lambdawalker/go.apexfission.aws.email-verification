# Implementation decisions

[Design index](README.md) · [Implementation status](../implementation-status.md)

## Default implementation scope

The host imports the Go verifier. In the [AWS demo](aws/topology.md#aws-test-host)
seven Lambdas share a build artifact. Three authenticated operations and four
scheduled tasks resume work from two DynamoDB tables. Each function has its
own permissions. A [remote verifier service](separate-deployment.md) is a
separate design option.

| Decision | Implementation | What survives a retry |
| --- | --- | --- |
| Authorize once | [Host dispatch and transaction creation](../../core.go) | The host records dispatch before granting a one-use permit. Lookup recovers a matching transaction. Missing state after uncertain dispatch requires investigation. |
| Queue mail durably | [Encrypted payload](../../mail.go) | A retry reuses the same proofs and deadline. SES may deliver a duplicate. |
| Confirm once | [Conditional transition](flow/confirmation.md) | One write clears proof material and records the verification time and pending signing work. |
| Preserve evidence | [Issue and Deliver](../../worker.go) | The first signing reservation fixes the claims. Delivery retries reuse the selected signed bytes. |
| Accept once | [Host.Accept](../../assertion.go) | The operation stores the assertion and `WorkPending` together. An identical delivery can recover acknowledgment. |
| Deliver accepted evidence | [Service.Deliver](../../worker.go) | Run the optional verified handler while work is pending, clear the marker on success, then acknowledge. Without a handler the marker stays set. |
| Report progress | [Complete API](../../verificationapi/app.go) | Status reads both tables. A host acceptance can precede the verifier's acknowledgment. |

## Required timing validation

[Configuration](../../config/config.go) supplies defaults, checks JSON overrides
and validates timing relationships. The [Pulumi entry point](../../demo/infrastructure/cmd/testhost/main.go)
loads `policyJSON` before deploying the application. Runtime constructors also
validate policy. Each transaction snapshots its policy. See [retry and retention](flow/retry-retention-validation.md)
for safe cleanup and the difference between proof removal and record deletion.

## Next implementation decisions

- Choose a production work index and reconciliation process for uncertain
  deliveries, exhausted attempts and missing records.
- Define resend, abuse controls, host business actions and credential recovery.
- Implement the [key lifecycle](keys/lifecycle-and-revocation.md) and
  [operational alerts](operations/cache-and-alerts.md) before relying on published trust.
- Establish evidence retention, safe deletion and backup procedures for each owner.

See [security scenarios](security.md) for the limits of mailbox verification.
