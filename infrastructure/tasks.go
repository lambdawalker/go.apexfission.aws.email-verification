package infrastructure

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/lambdawalker/go.apexfission.aws.email-verification/config"
	"github.com/lambdawalker/go.infra.composer/adapters/pulumi/awsnames"
	names "github.com/lambdawalker/go.infra.composer/awsnames"
	"github.com/pulumi/pulumi-aws/sdk/v6/go/aws/cloudwatch"
	"github.com/pulumi/pulumi-aws/sdk/v6/go/aws/iam"
	"github.com/pulumi/pulumi-aws/sdk/v6/go/aws/lambda"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

type TaskRuntime struct {
	Function *lambda.Function
	Role     *iam.Role
	Logs     *cloudwatch.LogGroup
}

type AcceptanceArgs struct {
	Backend         Backend
	Policy          config.Config
	HostID, Issuer  string
	Code            pulumi.ArchiveInput
	HostEnvironment pulumi.StringMap
	HostPolicy      pulumi.StringInput
}

// NewAcceptance deploys the application's acceptance adapter under the supplied
// host parent. It has public-key verification access, never signing or mail access.
func NewAcceptance(ctx *pulumi.Context, name string, a AcceptanceArgs, opts ...pulumi.ResourceOption) (*TaskRuntime, error) {
	if err := a.Policy.Validate(); err != nil {
		return nil, err
	}
	if a.Policy.TimeoutSeconds > 30 || a.Backend.TableName == nil || a.Backend.TableARN == nil || a.Backend.KeyARN == nil || a.Code == nil || a.HostID == "" || a.Issuer == "" {
		return nil, fmt.Errorf("acceptance backend, code, host and bounded policy required")
	}
	raw, _ := json.Marshal(a.Policy)
	env := pulumi.StringMap{"VERIFIER_TABLE": a.Backend.TableName, "KEY_ARN": a.Backend.KeyARN, "HOST_ID": pulumi.String(a.HostID), "ISSUER": pulumi.String(a.Issuer), "EMAIL_VERIFICATION_POLICY": pulumi.String(raw), "VERIFICATION_MODE": pulumi.String("acceptance")}
	for key, value := range a.HostEnvironment {
		if _, reserved := env[key]; reserved || key == "SECRET_ARN" || key == "SENDER" || key == "KEY_ID" || key == "ALLOWED_RECIPIENTS" {
			return nil, fmt.Errorf("acceptance environment cannot override %s", key)
		}
		env[key] = value
	}
	return newScheduledTask(ctx, name, a.Code, env, capabilityPolicy(a.Backend, pulumi.String(""), pulumi.String(""), "", nil, "acceptance"), a.HostPolicy, taskAliases{}, opts...)
}

type taskAliases struct {
	Previous string
	Legacy   *Migration
}

func newScheduledTask(ctx *pulumi.Context, name string, code pulumi.ArchiveInput, env pulumi.StringMap, policy, hostPolicy pulumi.StringInput, aliases taskAliases, opts ...pulumi.ResourceOption) (*TaskRuntime, error) {
	logical := strings.ReplaceAll(name+"-lambda", ".", "-")
	physical, err := awsnames.LambdaFunctionName(logical, nil)
	if err != nil {
		return nil, err
	}
	permissionName := strings.ReplaceAll(name+"-permission", ".", "-")
	if err := awsnames.ValidateLambdaStatementID(permissionName); err != nil {
		return nil, err
	}
	options := func(suffix string, sanitized bool) []pulumi.ResourceOption {
		out := append([]pulumi.ResourceOption{}, opts...)
		var prior []pulumi.Alias
		if aliases.Previous != "" {
			previous := aliases.Previous + suffix
			if sanitized {
				previous = strings.ReplaceAll(previous, ".", "-")
			}
			prior = append(prior, pulumi.Alias{Name: pulumi.String(previous)})
		}
		if aliases.Legacy != nil && (suffix == "" || suffix == "-target" || suffix == "-permission") {
			previous := aliases.Legacy.Prefix + "-worker" + suffix
			prior = append(prior, pulumi.Alias{Name: pulumi.String(previous), Parent: aliases.Legacy.Parent})
			if sanitized {
				prior = append(prior, pulumi.Alias{Name: pulumi.String(strings.ReplaceAll(previous, ".", "-")), Parent: aliases.Legacy.Parent})
			}
		}
		if len(prior) > 0 {
			out = append(out, pulumi.Aliases(prior))
		}
		return out
	}
	role, err := awsnames.NewAutoNamed(ctx, names.IAMRole, iam.NewRole, name+"-role", &iam.RoleArgs{AssumeRolePolicy: pulumi.String(`{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"Service":"lambda.amazonaws.com"},"Action":"sts:AssumeRole"}]}`)}, options("-role", false)...)
	if err != nil {
		return nil, err
	}
	logs, err := awsnames.NewAutoNamed(ctx, names.CloudWatchLogGroup, cloudwatch.NewLogGroup, name+"-logs", &cloudwatch.LogGroupArgs{RetentionInDays: pulumi.Int(14)}, options("-logs", false)...)
	if err != nil {
		return nil, err
	}
	access, err := awsnames.NewAutoNamed(ctx, names.IAMInlinePolicy, iam.NewRolePolicy, name+"-access", &iam.RolePolicyArgs{Role: role.ID(), Policy: policy}, options("-access", false)...)
	if err != nil {
		return nil, err
	}
	logging, err := awsnames.NewAutoNamed(ctx, names.IAMInlinePolicy, iam.NewRolePolicy, name+"-logging", &iam.RolePolicyArgs{Role: role.ID(), Policy: pulumi.Sprintf(`{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":["logs:CreateLogStream","logs:PutLogEvents"],"Resource":[%q]}]}`, pulumi.Sprintf("%s:*", logs.Arn))}, options("-logging", false)...)
	if err != nil {
		return nil, err
	}
	dependencies := []pulumi.Resource{access, logging}
	if hostPolicy != nil {
		grant, err := awsnames.NewAutoNamed(ctx, names.IAMInlinePolicy, iam.NewRolePolicy, name+"-host-access", &iam.RolePolicyArgs{Role: role.ID(), Policy: hostPolicy}, opts...)
		if err != nil {
			return nil, err
		}
		dependencies = append(dependencies, grant)
	}
	function, err := lambda.NewFunction(ctx, logical, &lambda.FunctionArgs{Name: physical, Role: role.Arn, Runtime: pulumi.String("provided.al2023"), Handler: pulumi.String("bootstrap"), Architectures: pulumi.StringArray{pulumi.String("arm64")}, MemorySize: pulumi.Int(256), Timeout: pulumi.Int(120), Code: code, Environment: &lambda.FunctionEnvironmentArgs{Variables: env}, LoggingConfig: &lambda.FunctionLoggingConfigArgs{LogFormat: pulumi.String("Text"), LogGroup: logs.Name}}, append(options("-lambda", true), pulumi.DependsOn(dependencies))...)
	if err != nil {
		return nil, err
	}
	schedule, err := awsnames.NewAutoNamed(ctx, names.EventBridgeRule, cloudwatch.NewEventRule, name, &cloudwatch.EventRuleArgs{ScheduleExpression: pulumi.String("rate(1 minute)")}, options("", false)...)
	if err != nil {
		return nil, err
	}
	permission, err := lambda.NewPermission(ctx, permissionName, &lambda.PermissionArgs{StatementId: pulumi.String(permissionName), Action: pulumi.String("lambda:InvokeFunction"), Function: function.Name, Principal: pulumi.String("events.amazonaws.com"), SourceArn: schedule.Arn}, options("-permission", true)...)
	if err != nil {
		return nil, err
	}
	_, err = awsnames.NewAutoNamed(ctx, names.EventBridgeTarget, cloudwatch.NewEventTarget, name+"-target", &cloudwatch.EventTargetArgs{Rule: schedule.Name, Arn: function.Arn, Input: pulumi.String(`{"action":"tick"}`), RetryPolicy: &cloudwatch.EventTargetRetryPolicyArgs{MaximumRetryAttempts: pulumi.Int(2), MaximumEventAgeInSeconds: pulumi.Int(120)}}, append(options("-target", false), pulumi.DependsOn([]pulumi.Resource{permission}))...)
	if err != nil {
		return nil, err
	}
	return &TaskRuntime{Function: function, Role: role, Logs: logs}, nil
}
