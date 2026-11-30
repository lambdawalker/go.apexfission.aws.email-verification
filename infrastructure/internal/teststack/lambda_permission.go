package teststack

import (
	"strings"

	"github.com/lambdawalker/go.infra.composer/adapters/pulumi/awsnames"
	"github.com/pulumi/pulumi-aws/sdk/v6/go/aws/lambda"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

func newDemoAPIPermission(ctx *pulumi.Context, base, action string, args *lambda.PermissionArgs, opts ...pulumi.ResourceOption) (*lambda.Permission, error) {
	logical := base + "-demo-" + action + "-permission"
	if action == "start" {
		// Start adopts the old API Lambda, so its existing grant can follow it.
		logical = base + "-demo-permission-start"
		opts = append(append([]pulumi.ResourceOption{}, opts...), pulumi.Aliases([]pulumi.Alias{{Name: pulumi.String(logical)}}))
	}
	name := strings.ReplaceAll(logical, ".", "-")
	if err := awsnames.ValidateLambdaStatementID(name); err != nil {
		return nil, err
	}
	if action != "start" {
		// The old confirm/status grants belong to the shared API Lambda.
		args.StatementId = pulumi.String(name)
	}
	return lambda.NewPermission(ctx, name, args, opts...)
}
