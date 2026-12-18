# Integrate the complete verification API

[Design index](../README.md) · [AWS topology](topology.md) · [Permissions](reusable-feature.md#ownership-and-permissions)

Use this integration for an application with an HTTP API and JWT authorizer.
The feature creates seven single-purpose Lambdas. Your app controls who may
verify an address and what happens with the result. For custom transport or
another database, see [other integration levels](reusable-feature.md#choose-an-integration).

## Build the application handler

Pin the root Go module and its `infrastructure` module to the same revision.
The Lambda executable only needs the root module and AWS Lambda Go SDK.
Call [verificationapi.NewHandler](../../../verificationapi/lambda.go) once at startup.

```go
handler, err := verificationapi.NewHandler(verificationapi.Hooks{
    Authorize:  authorizeRequest,
    OnVerified: recordVerifiedAddress,
})
if err != nil {
    log.Fatal("invalid verification configuration")
}
lambda.Start(handler)
```

- Implement `authorizeRequest(context.Context, verificationapi.Access) error`.
  Return nil only for permitted operations. Check eligibility on Start and
  enforce caller policy on Confirm and Status. Access contains the action,
  subject, scoped operation ID and, on Start, email. No proof secrets are passed.
- The JWT authorizer validates the token. By default the handler also requires
  `token_use=access` and a nonempty `sub`. Supply `Hooks.Subject` for a different
  JWT profile. Return an empty string to reject a token. Keep the identity
  mapping stable across retries and unique across trusted issuers.
- Direct IAM requests are disabled by default. The demo explicitly enables
  them for [operators](../../../demo/docs/test-host.md#run-an-email-verification). Restrict
  `lambda:InvokeFunction` to trusted principals. A direct invoker can construct
  an API Gateway event, including its claims.
- The optional `recordVerifiedAddress(context.Context, verification.VerifiedResult) error`
  callback receives the bound email, operation, host, transaction ID and
  assertion ID after durable host acceptance. Deduplicate external writes by
  assertion ID. A crash or concurrent delivery can repeat the callback.
  Returning an error leaves work pending for another eligible delivery attempt.
  Successful completion clears the work marker before acknowledgment. An
  exhausted budget requires reconciliation. The demo omits this callback and
  leaves the marker for the application. The status flag `accepted` reports
  evidence acceptance independently of callback completion.

Build a Linux ARM64 executable named `bootstrap` and zip it at the archive root.
The same archive runs all seven modes. See the [demo entry point](../../../demo/cmd/testhost/main.go)
and [external consumer check](../../../demo/scripts/testhost-import-test.sh).

## Attach to the application's API

Use the verifier backend outputs from [Composer integration](composer-integration.md).
Call the [complete constructor](../../../infrastructure/complete.go) in the
verification ownership scope with the same feature group as the backend.
It calls `NewRuntime` and `NewAcceptance` internally. Skip separate calls to
those constructors for this instance. See the [demo resource groups](topology.md#pulumi-ownership).

```go
complete, err := infrastructure.NewCompleteAPI(ctx, "verification",
    infrastructure.CompleteAPIArgs{
        RuntimeArgs: infrastructure.RuntimeArgs{
            Backend: backend, Policy: policy, Sender: sender,
            HostID: hostID, Issuer: issuer,
            WorkerCode: pulumi.NewFileArchive("verification.zip"),
        },
        Gateway: &infrastructure.Gateway{
            API: api, Authorizer: jwtAuthorizer,
            Stage: "$default", Prefix: "/v1/verification",
        },
    }, group.ChildOptions(awslabels.Option(ctx))...)
if err != nil {
    return err
}
ctx.Export("verificationStart", complete.Start.Function.Name)
```

The gateway, stage, authorizer, identity provider and DNS stay with the
application. The feature attaches three JWT-protected POST routes under the
prefix, each with an integration and a stage- and route-scoped invocation grant.
Omitting `Gateway` skips route creation. For direct IAM calls, also enable
`Hooks.AllowDirect` and authorize direct requests explicitly in `Hooks.Authorize`.
The [request fields](../../../demo/docs/test-host.md#connect-an-android-demo) are unchanged.

Set `HostTable` to a dedicated DynamoDB table with string partition key `pk`
or omit it to provision a protected, encrypted on-demand table with point-in-time
recovery. Keep it separate from the verifier table. Use `NewHostTable` with a
host parent for independent ownership. The [demo stack](../../../demo/infrastructure/internal/teststack/stack.go)
uses this option and supplies migration aliases. New apps should omit `Migration`.

The constructor returns each function, IAM role and log group via its task
runtime. Grant additional business permissions only on the role that uses them.
For example, a callback writing to a separate application table needs a scoped
grant on `complete.Acceptance.Role`. The default workers use bounded scans
and pinned KMS trust. Review [production limits](../../implementation-status.md)
before relying on this integration at scale.
