package infrastructure

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/lambdawalker/go.infra.composer/adapters/pulumi/awsnames"
	names "github.com/lambdawalker/go.infra.composer/awsnames"
	"github.com/pulumi/pulumi-aws/sdk/v6/go/aws/apigatewayv2"
	"github.com/pulumi/pulumi-aws/sdk/v6/go/aws/cloudwatch"
	"github.com/pulumi/pulumi-aws/sdk/v6/go/aws/dynamodb"
	"github.com/pulumi/pulumi-aws/sdk/v6/go/aws/iam"
	"github.com/pulumi/pulumi-aws/sdk/v6/go/aws/lambda"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

// Gateway attaches authenticated HTTP API v2 routes to an existing application.
// Stage defaults to $default. Prefix defaults to /v1/verification.
type Gateway struct {
	API           *apigatewayv2.Api
	Authorizer    *apigatewayv2.Authorizer
	Stage, Prefix string
}

// CompleteAPIArgs uses one archive built with verificationapi.NewHandler.
// Leave Gateway nil for direct IAM invocation only. HostTable must be dedicated
// to this host and distinct from the verifier transaction table.
type CompleteAPIArgs struct {
	RuntimeArgs
	Gateway   *Gateway
	HostTable *dynamodb.Table
}

type CompleteAPI struct {
	Runtime                            *Runtime
	Start, Confirm, Status, Acceptance *TaskRuntime
	HostTable                          *dynamodb.Table
}

var routePrefix = regexp.MustCompile(`^(/[A-Za-z0-9_-]+)+$`)
var stageName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// NewHostTable provisions protected host storage. Pass a host parent to keep
// application records outside the feature's lifetime.
func NewHostTable(ctx *pulumi.Context, name string, opts ...pulumi.ResourceOption) (*dynamodb.Table, error) {
	return awsnames.NewAutoNamed(ctx, names.DynamoDBTable, dynamodb.NewTable, name, &dynamodb.TableArgs{BillingMode: pulumi.String("PAY_PER_REQUEST"), HashKey: pulumi.String("pk"), Attributes: dynamodb.TableAttributeArray{&dynamodb.TableAttributeArgs{Name: pulumi.String("pk"), Type: pulumi.String("S")}}, PointInTimeRecovery: &dynamodb.TablePointInTimeRecoveryArgs{Enabled: pulumi.Bool(true)}, ServerSideEncryption: &dynamodb.TableServerSideEncryptionArgs{Enabled: pulumi.Bool(true)}}, append(opts, pulumi.Protect(true))...)
}

// NewCompleteAPI adds the runtime, three API functions, optional routes and
// scheduled acceptance to an existing storage/signing contract.
func NewCompleteAPI(ctx *pulumi.Context, name string, a CompleteAPIArgs, opts ...pulumi.ResourceOption) (*CompleteAPI, error) {
	if err := a.RuntimeArgs.validate(); err != nil {
		return nil, err
	}
	if name == "" {
		return nil, fmt.Errorf("feature name required")
	}
	var g Gateway
	if a.Gateway != nil {
		g = *a.Gateway
		if g.Stage == "" {
			g.Stage = "$default"
		}
		if g.Prefix == "" {
			g.Prefix = "/v1/verification"
		}
		if g.API == nil || g.Authorizer == nil || !routePrefix.MatchString(g.Prefix) || (g.Stage != "$default" && !stageName.MatchString(g.Stage)) {
			return nil, fmt.Errorf("HTTP API, JWT authorizer, valid stage and literal route prefix required")
		}
		for _, action := range []string{"start", "confirm", "status"} {
			if err := names.Validate(names.APIGatewayRoute, "POST "+g.Prefix+"/"+action); err != nil {
				return nil, err
			}
		}
	}
	runtime, err := NewRuntime(ctx, name+".runtime", a.RuntimeArgs, opts...)
	if err != nil {
		return nil, err
	}
	out := &CompleteAPI{Runtime: runtime, HostTable: a.HostTable}
	apiGroup, acceptGroup := &pulumi.ResourceState{}, &pulumi.ResourceState{}
	if err = ctx.RegisterComponentResource("apexfission:email-verification:API", name+".api", apiGroup, opts...); err != nil {
		return nil, err
	}
	if err = ctx.RegisterComponentResource("apexfission:email-verification:Acceptance", name+".acceptance", acceptGroup, opts...); err != nil {
		return nil, err
	}
	if out.HostTable == nil {
		out.HostTable, err = NewHostTable(ctx, name+"-records", pulumi.Parent(acceptGroup))
		if err != nil {
			return nil, err
		}
	}
	table := out.HostTable
	apiName, acceptName, routeName := name+".api", name+".acceptance", name+".api"
	apiOpts := []pulumi.ResourceOption{pulumi.Parent(apiGroup)}
	acceptOpts := []pulumi.ResourceOption{pulumi.Parent(acceptGroup)}
	// Keep old logical names (including Lambda statement IDs) when adopting
	// a test-host stack. All children also need the old parent in their alias.
	if old := a.Migration; old != nil {
		apiName, acceptName, routeName = old.Prefix, old.Prefix+"-acceptance", old.Prefix+"-demo"
		former := pulumi.Aliases([]pulumi.Alias{{Parent: old.Parent}})
		apiOpts = append(apiOpts, former)
		acceptOpts = append(acceptOpts, former)
	}
	hostPolicy := table.Arn.ApplyT(func(arn string) (string, error) {
		raw, err := json.Marshal(map[string]any{"Version": "2012-10-17", "Statement": []any{map[string]any{"Effect": "Allow", "Action": []string{"dynamodb:GetItem", "dynamodb:PutItem"}, "Resource": []string{arn}}}})
		return string(raw), err
	}).(pulumi.StringOutput)

	out.Acceptance, err = NewAcceptance(ctx, acceptName, AcceptanceArgs{Backend: a.Backend, Policy: a.Policy, HostID: a.HostID, Issuer: a.Issuer, Code: a.WorkerCode, HostEnvironment: pulumi.StringMap{"HOST_TABLE": table.Name}, HostPolicy: hostPolicy}, acceptOpts...)
	if err != nil {
		return nil, err
	}
	for _, action := range []string{"start", "confirm", "status"} {
		task, e := deployAPIAction(ctx, apiName, action, a, g.Prefix, table, runtime, apiOpts)
		if e != nil {
			return nil, e
		}
		switch action {
		case "start":
			out.Start = task
		case "confirm":
			out.Confirm = task
		case "status":
			out.Status = task
		}
		if a.Gateway != nil {
			if e = attachRoute(ctx, routeName, action, g, task.Function, a.Migration, apiOpts); e != nil {
				return nil, e
			}
		}
	}
	if err = ctx.RegisterResourceOutputs(apiGroup, pulumi.Map{"start": out.Start.Function.Name, "confirm": out.Confirm.Function.Name, "status": out.Status.Function.Name}); err != nil {
		return nil, err
	}
	if err = ctx.RegisterResourceOutputs(acceptGroup, pulumi.Map{"acceptance": out.Acceptance.Function.Name}); err != nil {
		return nil, err
	}
	return out, nil
}

func deployAPIAction(ctx *pulumi.Context, name, action string, a CompleteAPIArgs, prefix string, table *dynamodb.Table, runtime *Runtime, child []pulumi.ResourceOption) (*TaskRuntime, error) {
	base := name + "-" + action
	options := func(suffix string, sanitized bool) []pulumi.ResourceOption {
		out := append([]pulumi.ResourceOption{}, child...)
		if action == "start" && a.Migration != nil {
			previous := name + suffix
			aliases := []pulumi.Alias{{Parent: a.Migration.Parent, Name: pulumi.String(previous)}}
			if sanitized {
				aliases = append(aliases, pulumi.Alias{Parent: a.Migration.Parent, Name: pulumi.String(strings.ReplaceAll(previous, ".", "-"))})
			}
			out = append(out, pulumi.Aliases(aliases))
		}
		return out
	}
	role, err := awsnames.NewAutoNamed(ctx, names.IAMRole, iam.NewRole, base+"-role", &iam.RoleArgs{AssumeRolePolicy: pulumi.String(`{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"Service":"lambda.amazonaws.com"},"Action":"sts:AssumeRole"}]}`)}, options("-role", false)...)
	if err != nil {
		return nil, err
	}
	logs, err := awsnames.NewAutoNamed(ctx, names.CloudWatchLogGroup, cloudwatch.NewLogGroup, base+"-logs", &cloudwatch.LogGroupArgs{RetentionInDays: pulumi.Int(7)}, options("-logs", false)...)
	if err != nil {
		return nil, err
	}
	access, err := runtime.GrantAPI(ctx, base+"-verification-access", action, role.ID(), options("-verification-access", false)...)
	if err != nil {
		return nil, err
	}
	policy := pulumi.All(table.Arn, logs.Arn).ApplyT(func(x []any) (string, error) {
		actions := []string{"dynamodb:GetItem"}
		if action == "start" {
			actions = append(actions, "dynamodb:PutItem")
		}
		raw, err := json.Marshal(map[string]any{"Version": "2012-10-17", "Statement": []any{
			map[string]any{"Effect": "Allow", "Action": actions, "Resource": []string{x[0].(string)}},
			map[string]any{"Effect": "Allow", "Action": []string{"logs:CreateLogStream", "logs:PutLogEvents"}, "Resource": []string{x[1].(string) + ":*"}},
		}})
		return string(raw), err
	}).(pulumi.StringOutput)
	permissions, err := awsnames.NewAutoNamed(ctx, names.IAMInlinePolicy, iam.NewRolePolicy, base+"-permissions", &iam.RolePolicyArgs{Role: role.ID(), Policy: policy}, options("-permissions", false)...)
	if err != nil {
		return nil, err
	}
	env, err := runtime.APIEnvironmentFor(action)
	if err != nil {
		return nil, err
	}
	env["HOST_TABLE"], env["HOST_ID"] = table.Name, pulumi.String(a.HostID)
	if prefix != "" {
		env["VERIFICATION_ROUTE_PREFIX"] = pulumi.String(prefix)
	}
	logical := strings.ReplaceAll(base+"-lambda", ".", "-")
	physical, err := awsnames.LambdaFunctionName(logical, nil)
	if err != nil {
		return nil, err
	}
	function, err := lambda.NewFunction(ctx, logical, &lambda.FunctionArgs{Name: physical, Role: role.Arn, Runtime: pulumi.String("provided.al2023"), Handler: pulumi.String("bootstrap"), Architectures: pulumi.StringArray{pulumi.String("arm64")}, MemorySize: pulumi.Int(256), Timeout: pulumi.Int(30), Code: a.WorkerCode, Environment: &lambda.FunctionEnvironmentArgs{Variables: env}, LoggingConfig: &lambda.FunctionLoggingConfigArgs{LogFormat: pulumi.String("Text"), LogGroup: logs.Name}}, append(options("-lambda", true), pulumi.DependsOn([]pulumi.Resource{permissions, access}))...)
	if err != nil {
		return nil, err
	}
	return &TaskRuntime{Function: function, Role: role, Logs: logs}, nil
}

func attachRoute(ctx *pulumi.Context, name, action string, g Gateway, function *lambda.Function, migration *Migration, opts []pulumi.ResourceOption) error {
	integrationOptions := append([]pulumi.ResourceOption{}, opts...)
	if action == "start" && migration != nil {
		integrationOptions = append(integrationOptions, pulumi.Aliases([]pulumi.Alias{{Parent: migration.Parent, Name: pulumi.String(name + "-invoke")}}))
	}
	integration, err := apigatewayv2.NewIntegration(ctx, name+"-invoke-"+action, &apigatewayv2.IntegrationArgs{ApiId: g.API.ID(), IntegrationType: pulumi.String("AWS_PROXY"), IntegrationUri: function.InvokeArn, PayloadFormatVersion: pulumi.String("2.0")}, integrationOptions...)
	if err != nil {
		return err
	}
	route := g.Prefix + "/" + action
	routeKey := "POST " + route
	permission, err := newAPIPermission(ctx, name, action, migration, &lambda.PermissionArgs{
		Action: pulumi.String("lambda:InvokeFunction"), Function: function.Name,
		Principal: pulumi.String("apigateway.amazonaws.com"),
		SourceArn: pulumi.Sprintf("%s/%s/POST%s", g.API.ExecutionArn, g.Stage, route),
	}, opts...)
	if err != nil {
		return err
	}
	routeOptions := append(append([]pulumi.ResourceOption{}, opts...), pulumi.DependsOn([]pulumi.Resource{permission}))
	_, err = apigatewayv2.NewRoute(ctx, name+"-"+action, &apigatewayv2.RouteArgs{
		ApiId: g.API.ID(), RouteKey: pulumi.String(routeKey), AuthorizationType: pulumi.String("JWT"),
		AuthorizerId: g.Authorizer.ID(), Target: pulumi.Sprintf("integrations/%s", integration.ID()),
	}, routeOptions...)
	if err != nil {
		return err
	}
	return nil
}

func newAPIPermission(ctx *pulumi.Context, base, action string, migration *Migration, args *lambda.PermissionArgs, opts ...pulumi.ResourceOption) (*lambda.Permission, error) {
	logical := base + "-" + action + "-permission"
	if action == "start" && migration != nil {
		// Start adopts the old API Lambda, so its existing grant can follow it.
		logical = base + "-permission-start"
		opts = append(append([]pulumi.ResourceOption{}, opts...), pulumi.Aliases([]pulumi.Alias{{Parent: migration.Parent, Name: pulumi.String(logical)}}))
	}
	name := strings.ReplaceAll(logical, ".", "-")
	if err := awsnames.ValidateLambdaStatementID(name); err != nil {
		return nil, err
	}
	if action != "start" || migration == nil {
		// The old confirm/status grants belong to the shared API Lambda.
		args.StatementId = pulumi.String(name)
	}
	return lambda.NewPermission(ctx, name, args, opts...)
}
