// Package teststack provisions only the isolated repository test host.
package teststack

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/mail"
	"regexp"
	"strings"

	"github.com/lambdawalker/go.apexfission.aws.email-verification/config"
	"github.com/lambdawalker/go.apexfission.aws.email-verification/feature"
	infra "github.com/lambdawalker/go.apexfission.aws.email-verification/infrastructure"
	composer "github.com/lambdawalker/go.infra.composer"
	adapter "github.com/lambdawalker/go.infra.composer/adapters/pulumi"
	"github.com/lambdawalker/go.infra.composer/adapters/pulumi/awslabels"
	"github.com/lambdawalker/go.infra.composer/adapters/pulumi/awsnames"
	names "github.com/lambdawalker/go.infra.composer/awsnames"
	"github.com/lambdawalker/go.infra.composer/ownership"
	"github.com/pulumi/pulumi-aws/sdk/v6/go/aws/cloudwatch"
	"github.com/pulumi/pulumi-aws/sdk/v6/go/aws/dynamodb"
	"github.com/pulumi/pulumi-aws/sdk/v6/go/aws/iam"
	"github.com/pulumi/pulumi-aws/sdk/v6/go/aws/lambda"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

const kind = "apexfission:email-verification:TestHost"

type Settings struct {
	Project, Environment               string
	Domain, Sender, Recipient, Archive string
	Policy                             config.Config
	Mobile                             MobileSettings
}

func (s Settings) Validate() error {
	if err := s.Policy.Validate(); err != nil {
		return err
	}
	if s.Policy.TimeoutSeconds > 30 {
		return fmt.Errorf("test host timeout must be at most 30 seconds")
	}
	for _, value := range []string{s.Sender, s.Recipient} {
		a, e := mail.ParseAddress(value)
		if e != nil || a.Address != value {
			return fmt.Errorf("sender and recipient must be plain email addresses")
		}
	}
	if s.Archive == "" {
		return fmt.Errorf("Lambda archive required")
	}
	archive, err := zip.OpenReader(s.Archive)
	if err != nil {
		return fmt.Errorf("readable Lambda ZIP required")
	}
	defer archive.Close()
	for _, entry := range archive.File {
		if entry.Name == "bootstrap" && entry.UncompressedSize64 > 0 {
			return nil
		}
	}
	return fmt.Errorf("Lambda ZIP must contain bootstrap")
}

var deploymentName = regexp.MustCompile(`^[a-z][a-z0-9]*(?:[.-][a-z0-9]+)*$`)

// Match the pinned Composer deployment registry. Never adopt a stack just
// because its suffix happens to match the requested environment.
func (s Settings) scope(project, stack string) (ownership.Metadata, error) {
	m := ownership.Metadata{Application: project, Feature: "verification"}
	if s.Mobile.PrimaryHostname != "" && (!s.Mobile.Named || s.Mobile.PrimaryHostname != s.Mobile.BaseDomain || s.Mobile.Hostname != s.Environment+"."+s.Mobile.BaseDomain) {
		return m, fmt.Errorf("primary hostname must be the named deployment base domain")
	}
	if s.Project == "" && s.Environment == "" && !s.Mobile.Named && s.Mobile.Hostname == "" && strings.HasPrefix(stack, "test-") {
		m.Environment, m.Domain, m.Deployment, m.Owner = stack, s.Domain, project+"-"+stack, "email-verification-testhost"
		return m, m.Validate()
	}
	if len(s.Project) > 120 || !deploymentName.MatchString(s.Project) || !demoEnvironment.MatchString(s.Environment) || s.Environment == "prod" || s.Environment == "production" {
		return m, fmt.Errorf("test host requires a dedicated test-* stack or a named non-production deployment")
	}
	suffix := s.Project[strings.LastIndexAny(s.Project, ".-")+1:]
	digest := sha256.Sum256([]byte(s.Project))
	slug := fmt.Sprintf("%s-%x", suffix[:min(12, len(suffix))], digest[:6])
	legacyHost := "env-" + s.Environment + "-" + slug + "." + s.Mobile.BaseDomain
	shortHost := s.Mobile.Named && s.Mobile.Hostname == s.Environment+"."+s.Mobile.BaseDomain
	if stack != slug+"-"+s.Environment || (!shortHost && s.Mobile.Hostname != legacyHost) || s.Mobile.DNSZone != s.Mobile.BaseDomain {
		return m, fmt.Errorf("stack or API hostname does not match the named deployment")
	}
	// Composer supplies the full repository owner through AWS default tags.
	m.Environment, m.Domain, m.Deployment = s.Environment, s.Mobile.BaseDomain, stack
	return m, m.Validate()
}

func Deploy(ctx *pulumi.Context, s Settings) error {
	meta, err := s.scope(ctx.Project(), ctx.Stack())
	if err != nil {
		return err
	}
	if err := s.Validate(); err != nil {
		return err
	}
	s.Mobile = s.Mobile.withOwnershipDefaults(meta.Domain)
	var mobileHost string
	if s.Mobile.BaseDomain != "" {
		var err error
		mobileHost, err = s.Mobile.hostname(ctx.Stack())
		if err != nil {
			return err
		}
		s.Mobile, err = s.Mobile.resolveDNSZone(ctx, mobileHost)
		if err != nil {
			return err
		}
	}
	// Exact scope is explicit in the program configuration; this is never the
	// parent application's default stack entry point.
	vf, e := feature.Declare("verification", s.Policy)
	if e != nil {
		return e
	}
	inputs := map[string]composer.Value{}
	for field := range feature.Contract().Fields {
		inputs[field] = composer.RequirementRef("testhost", "verification", field)
	}
	host := &composer.Feature{ID: "testhost", Requirements: []composer.Requirement{{ID: "verification", Contract: feature.Contract()}}, Resources: []composer.Resource{{ID: "app", Kind: kind, Inputs: inputs}}}
	app := composer.NewApplication(ctx.Project(), vf, host)
	if e = app.Inject("testhost", "verification", "verification", "infrastructure"); e != nil {
		return e
	}
	plan, e := app.Plan(composer.Environment{Name: meta.Environment})
	if e != nil {
		return e
	}
	if _, e = feature.Configuration(meta.Environment, "testhost", "testhost-role", "deployment-role", s.Policy); e != nil {
		return e
	}
	group, e := infra.NewFeatureGroup(ctx, "email-verification")
	if e != nil {
		return e
	}
	_, e = infra.Deploy(ctx, plan, meta, adapter.Registry{kind: factory(s, mobileHost, group)}, group.ChildOptions()...)
	if e == nil && s.Project != "" {
		ctx.Export("deploymentIdentity", pulumi.String(s.Project+"-"+s.Environment))
	}
	return e
}

func factory(s Settings, mobileHost string, group *infra.FeatureGroup) adapter.Factory {
	return func(ctx *pulumi.Context, name string, in pulumi.Map, opts ...pulumi.ResourceOption) (adapter.Registered, error) {
		ctx, err := awslabels.ForFeature(ctx, "testhost")
		if err != nil {
			return adapter.Registered{}, err
		}
		component := &pulumi.ResourceState{}
		if err = ctx.RegisterComponentResource(kind, name, component, opts...); err != nil {
			return adapter.Registered{}, err
		}
		child := []pulumi.ResourceOption{pulumi.Parent(component), awslabels.Option(ctx)}
		table, err := awsnames.NewAutoNamed(ctx, names.DynamoDBTable, dynamodb.NewTable, name+"-records", &dynamodb.TableArgs{BillingMode: pulumi.String("PAY_PER_REQUEST"), HashKey: pulumi.String("pk"), Attributes: dynamodb.TableAttributeArray{&dynamodb.TableAttributeArgs{Name: pulumi.String("pk"), Type: pulumi.String("S")}}, PointInTimeRecovery: &dynamodb.TablePointInTimeRecoveryArgs{Enabled: pulumi.Bool(true)}, ServerSideEncryption: &dynamodb.TableServerSideEncryptionArgs{Enabled: pulumi.Bool(true)}}, append(child, pulumi.Protect(true))...)
		if err != nil {
			return adapter.Registered{}, err
		}
		hostID := ctx.Project() + "-" + ctx.Stack()
		issuer := "urn:email-verification:test:" + hostID
		backend := infra.Backend{TableName: in["table_name"].(pulumi.StringOutput), TableARN: in["table_arn"].(pulumi.StringOutput), KeyID: in["key_id"].(pulumi.StringOutput), KeyARN: in["key_arn"].(pulumi.StringOutput)}
		verificationScope, err := awslabels.ForFeature(ctx, "verification")
		if err != nil {
			return adapter.Registered{}, err
		}
		runtime, err := infra.NewRuntime(verificationScope, "verification.runtime", infra.RuntimeArgs{Backend: backend, Policy: s.Policy, Sender: s.Sender, AllowedRecipients: []string{s.Recipient}, WorkerCode: pulumi.NewFileArchive(s.Archive), HostID: hostID, Issuer: issuer, Migration: &infra.Migration{Parent: component, Prefix: name}}, group.ChildOptions(awslabels.Option(verificationScope))...)
		if err != nil {
			return adapter.Registered{}, err
		}
		hostPolicy := table.Arn.ApplyT(func(arn string) (string, error) {
			raw, err := json.Marshal(map[string]any{"Version": "2012-10-17", "Statement": []any{map[string]any{"Effect": "Allow", "Action": []string{"dynamodb:GetItem", "dynamodb:PutItem"}, "Resource": []string{arn}}}})
			return string(raw), err
		}).(pulumi.StringOutput)
		acceptance, err := infra.NewAcceptance(ctx, name+"-acceptance", infra.AcceptanceArgs{Backend: backend, Policy: s.Policy, HostID: hostID, Issuer: issuer, Code: pulumi.NewFileArchive(s.Archive), HostEnvironment: pulumi.StringMap{"HOST_TABLE": table.Name}, HostPolicy: hostPolicy}, child...)
		if err != nil {
			return adapter.Registered{}, err
		}
		functions := map[string]*lambda.Function{}
		for _, action := range []string{"start", "confirm", "status"} {
			function, logs, err := deployAPIAction(ctx, name, action, s, hostID, table, runtime, child)
			if err != nil {
				return adapter.Registered{}, err
			}
			functions[action] = function
			output := "testHost" + strings.ToUpper(action[:1]) + action[1:]
			ctx.Export(output+"Function", function.Name)
			ctx.Export(output+"FunctionArn", function.Arn)
			ctx.Export(output+"Logs", logs.Name)
		}
		if mobileHost != "" {
			if err := deployMobile(ctx, name, s.Mobile, mobileHost, functions, child); err != nil {
				return adapter.Registered{}, err
			}
		}
		for _, task := range []struct {
			name    string
			runtime *infra.TaskRuntime
		}{{"Email", runtime.Email}, {"Signing", runtime.Signing}, {"Cleanup", runtime.Cleanup}, {"Acceptance", acceptance}} {
			ctx.Export("testHost"+task.name+"Function", task.runtime.Function.Name)
			ctx.Export("testHost"+task.name+"FunctionArn", task.runtime.Function.Arn)
			ctx.Export("testHost"+task.name+"Logs", task.runtime.Logs.Name)
		}
		ctx.Export("testHostTable", table.Name)
		ctx.Export("senderVerificationRequired", pulumi.String(s.Sender))
		return adapter.Registered{Resource: component}, nil
	}
}

func deployAPIAction(ctx *pulumi.Context, name, action string, s Settings, hostID string, table *dynamodb.Table, runtime *infra.Runtime, child []pulumi.ResourceOption) (*lambda.Function, *cloudwatch.LogGroup, error) {
	base := name + "-" + action
	options := func(suffix string, sanitized bool) []pulumi.ResourceOption {
		out := append([]pulumi.ResourceOption{}, child...)
		if action == "start" {
			previous := name + suffix
			aliases := []pulumi.Alias{{Name: pulumi.String(previous)}}
			if sanitized {
				aliases = append(aliases, pulumi.Alias{Name: pulumi.String(strings.ReplaceAll(previous, ".", "-"))})
			}
			out = append(out, pulumi.Aliases(aliases))
		}
		return out
	}
	role, err := awsnames.NewAutoNamed(ctx, names.IAMRole, iam.NewRole, base+"-role", &iam.RoleArgs{AssumeRolePolicy: pulumi.String(`{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"Service":"lambda.amazonaws.com"},"Action":"sts:AssumeRole"}]}`)}, options("-role", false)...)
	if err != nil {
		return nil, nil, err
	}
	logs, err := awsnames.NewAutoNamed(ctx, names.CloudWatchLogGroup, cloudwatch.NewLogGroup, base+"-logs", &cloudwatch.LogGroupArgs{RetentionInDays: pulumi.Int(7)}, options("-logs", false)...)
	if err != nil {
		return nil, nil, err
	}
	access, err := runtime.GrantAPI(ctx, base+"-verification-access", action, role.ID(), options("-verification-access", false)...)
	if err != nil {
		return nil, nil, err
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
		return nil, nil, err
	}
	env, err := runtime.APIEnvironmentFor(action)
	if err != nil {
		return nil, nil, err
	}
	env["HOST_TABLE"], env["HOST_ID"] = table.Name, pulumi.String(hostID)
	if action == "start" {
		env["RECIPIENT"] = pulumi.String(s.Recipient)
	}
	logical := strings.ReplaceAll(base+"-lambda", ".", "-")
	physical, err := awsnames.LambdaFunctionName(logical, nil)
	if err != nil {
		return nil, nil, err
	}
	function, err := lambda.NewFunction(ctx, logical, &lambda.FunctionArgs{Name: physical, Role: role.Arn, Runtime: pulumi.String("provided.al2023"), Handler: pulumi.String("bootstrap"), Architectures: pulumi.StringArray{pulumi.String("arm64")}, MemorySize: pulumi.Int(256), Timeout: pulumi.Int(30), Code: pulumi.NewFileArchive(s.Archive), Environment: &lambda.FunctionEnvironmentArgs{Variables: env}, LoggingConfig: &lambda.FunctionLoggingConfigArgs{LogFormat: pulumi.String("Text"), LogGroup: logs.Name}}, append(options("-lambda", true), pulumi.DependsOn([]pulumi.Resource{permissions, access}))...)
	return function, logs, err
}
