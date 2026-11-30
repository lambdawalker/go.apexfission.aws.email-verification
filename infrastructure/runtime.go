package infrastructure

import (
	"encoding/json"
	"fmt"
	"net/mail"

	"github.com/lambdawalker/go.apexfission.aws.email-verification/config"
	"github.com/lambdawalker/go.apexfission.aws.email-verification/worker"
	"github.com/lambdawalker/go.infra.composer/adapters/pulumi/awsnames"
	names "github.com/lambdawalker/go.infra.composer/awsnames"
	"github.com/pulumi/pulumi-aws/sdk/v6/go/aws/iam"
	"github.com/pulumi/pulumi-aws/sdk/v6/go/aws/secretsmanager"
	"github.com/pulumi/pulumi-aws/sdk/v6/go/aws/ses"
	"github.com/pulumi/pulumi-random/sdk/v4/go/random"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

// Backend contains native outputs from feature.Contract().
type Backend struct{ TableName, TableARN, KeyID, KeyARN pulumi.StringInput }

// Migration adopts resources previously registered under another component.
// Aliases preserve their physical identities and the existing secret bytes.
type Migration struct {
	Parent pulumi.Resource
	Prefix string
}
type RuntimeArgs struct {
	Backend Backend
	Policy  config.Config
	Sender  string
	// Existing identity/secret references are never managed or deleted here.
	SenderARN         pulumi.StringInput
	SecretARN         pulumi.StringInput
	AllowedRecipients []string
	WorkerCode        pulumi.ArchiveInput
	HostID, Issuer    string
	Migration         *Migration
}
type Runtime struct {
	pulumi.ResourceState
	SecretARN               pulumi.StringOutput
	SenderARN               pulumi.StringOutput
	Email, Signing, Cleanup *TaskRuntime
	APIEnvironment          pulumi.StringMap
	backend                 Backend
}

func (a RuntimeArgs) validate() error {
	if err := a.Policy.Validate(); err != nil {
		return err
	}
	if a.Migration != nil && (a.Migration.Parent == nil || a.Migration.Prefix == "") {
		return fmt.Errorf("migration requires the former parent and resource prefix")
	}
	if a.Policy.TimeoutSeconds > 30 {
		return fmt.Errorf("Lambda worker external-call timeout must be at most 30 seconds")
	}
	if a.Backend.TableName == nil || a.Backend.TableARN == nil || a.Backend.KeyID == nil || a.Backend.KeyARN == nil || a.WorkerCode == nil {
		return fmt.Errorf("backend outputs and worker archive required")
	}
	for _, address := range append([]string{a.Sender}, a.AllowedRecipients...) {
		p, err := mail.ParseAddress(address)
		if err != nil || p.Address != address {
			return fmt.Errorf("plain sender/recipient email address required")
		}
	}
	if a.HostID == "" || a.Issuer == "" {
		return fmt.Errorf("host ID and issuer required")
	}

	return nil
}

// NewRuntime adds separate email, signing and cleanup Lambdas to an existing
// storage/signing feature. Host acceptance is deployed with NewAcceptance.
// Call in the feature's ownership scope, with the parent's AWS provider options.
func NewRuntime(ctx *pulumi.Context, name string, a RuntimeArgs, opts ...pulumi.ResourceOption) (*Runtime, error) {
	if err := a.validate(); err != nil {
		return nil, err
	}
	r := &Runtime{backend: a.Backend}
	if err := ctx.RegisterComponentResource("apexfission:email-verification:Runtime", name, r, opts...); err != nil {
		return nil, err
	}
	children := []pulumi.ResourceOption{pulumi.Parent(r)}
	child := func(suffix string, protect bool) []pulumi.ResourceOption {
		o := append([]pulumi.ResourceOption{}, children...)
		if protect {
			o = append(o, pulumi.Protect(true))
		}
		if a.Migration != nil {
			o = append(o, pulumi.Aliases([]pulumi.Alias{{Name: pulumi.String(a.Migration.Prefix + suffix), Parent: a.Migration.Parent}}))
		}
		return o
	}
	if a.SecretARN != nil {
		r.SecretARN = a.SecretARN.ToStringOutput()
	} else {
		h, err := random.NewRandomBytes(ctx, name+"-hmac", &random.RandomBytesArgs{Length: pulumi.Int(32)}, child("-hmac", false)...)
		if err != nil {
			return nil, err
		}
		e, err := random.NewRandomBytes(ctx, name+"-encryption", &random.RandomBytesArgs{Length: pulumi.Int(32)}, child("-encryption", false)...)
		if err != nil {
			return nil, err
		}
		secret, err := awsnames.NewAutoNamed(ctx, names.SecretsManager, secretsmanager.NewSecret, name+"-secrets", &secretsmanager.SecretArgs{RecoveryWindowInDays: pulumi.Int(7)}, child("-secrets", true)...)
		if err != nil {
			return nil, err
		}
		payload := pulumi.All(h.Base64, e.Base64).ApplyT(func(x []any) (string, error) {
			b, err := json.Marshal(map[string]string{"hmac": x[0].(string), "encryption": x[1].(string)})
			return string(b), err
		}).(pulumi.StringOutput)
		version, err := secretsmanager.NewSecretVersion(ctx, name+"-secret-values", &secretsmanager.SecretVersionArgs{SecretId: secret.ID(), SecretString: pulumi.ToSecret(payload).(pulumi.StringOutput)}, child("-secret-values", false)...)
		if err != nil {
			return nil, err
		}
		// Both API and worker depend on the populated version, not only its container.
		r.SecretARN = pulumi.All(secret.Arn, version.ID()).ApplyT(func(x []any) string { return x[0].(string) }).(pulumi.StringOutput)
	}
	if a.SenderARN != nil {
		r.SenderARN = a.SenderARN.ToStringOutput()
	} else {
		sender, err := ses.NewEmailIdentity(ctx, name+"-sender", &ses.EmailIdentityArgs{Email: pulumi.String(a.Sender)}, child("-sender", false)...)
		if err != nil {
			return nil, err
		}
		r.SenderARN = sender.Arn
	}
	policyJSON, _ := json.Marshal(a.Policy)
	r.APIEnvironment = pulumi.StringMap{"VERIFIER_TABLE": a.Backend.TableName, "SECRET_ARN": r.SecretARN, "EMAIL_VERIFICATION_POLICY": pulumi.String(policyJSON)}
	baseEnvironment := pulumi.StringMap{"VERIFIER_TABLE": a.Backend.TableName, "EMAIL_VERIFICATION_POLICY": pulumi.String(policyJSON), "HOST_ID": pulumi.String(a.HostID), "ISSUER": pulumi.String(a.Issuer)}
	for _, task := range []worker.Task{worker.Email, worker.Signing, worker.Cleanup} {
		env := pulumi.StringMap{}
		for key, value := range baseEnvironment {
			env[key] = value
		}
		env["VERIFICATION_MODE"] = pulumi.String(task)
		switch task {
		case worker.Email:
			recipients, _ := json.Marshal(a.AllowedRecipients)
			env["SECRET_ARN"], env["SENDER"], env["ALLOWED_RECIPIENTS"] = r.SecretARN, pulumi.String(a.Sender), pulumi.String(recipients)
		case worker.Signing:
			env["KEY_ARN"], env["KEY_ID"] = a.Backend.KeyARN, a.Backend.KeyID
		}
		var aliases taskAliases
		if task == worker.Email {
			aliases = taskAliases{Previous: name + "-worker", Legacy: a.Migration}
		}
		function, err := newScheduledTask(ctx, name+"-"+string(task), a.WorkerCode, env, capabilityPolicy(a.Backend, r.SecretARN, r.SenderARN, a.Sender, a.AllowedRecipients, string(task)), nil, aliases, children...)
		if err != nil {
			return nil, err
		}
		switch task {
		case worker.Email:
			r.Email = function
		case worker.Signing:
			r.Signing = function
		case worker.Cleanup:
			r.Cleanup = function
		}
	}
	if err := ctx.RegisterResourceOutputs(r, pulumi.Map{"secret_arn": r.SecretARN, "sender_arn": r.SenderARN, "email_arn": r.Email.Function.Arn, "signing_arn": r.Signing.Function.Arn, "cleanup_arn": r.Cleanup.Function.Arn}); err != nil {
		return nil, err
	}
	return r, nil
}

func capabilityPolicy(b Backend, secret, sender pulumi.StringInput, address string, recipients []string, task string) pulumi.StringOutput {
	return pulumi.All(b.TableARN, b.KeyARN, secret, sender).ApplyT(func(x []any) (string, error) {
		stmt := func(actions []string, resource any) map[string]any {
			return map[string]any{"Effect": "Allow", "Action": actions, "Resource": []any{resource}}
		}
		actions := []string{"dynamodb:GetItem"}
		if task != "status" {
			actions = append(actions, "dynamodb:PutItem")
		}
		if worker.Task(task).Valid() {
			actions = append(actions, "dynamodb:Scan")
		}
		statements := []any{stmt(actions, x[0])}
		switch task {
		case "start", "confirm":
			statements = append(statements, stmt([]string{"secretsmanager:GetSecretValue"}, x[2]))
		case string(worker.Email):
			conditions := map[string]any{"StringEquals": map[string]any{"ses:FromAddress": address}}
			if len(recipients) > 0 {
				conditions["ForAllValues:StringEquals"] = map[string]any{"ses:Recipients": recipients}
			}
			mail := stmt([]string{"ses:SendEmail"}, x[3])
			mail["Condition"] = conditions
			statements = append(statements, stmt([]string{"secretsmanager:GetSecretValue"}, x[2]), mail)
		case string(worker.Signing):
			statements = append(statements, stmt([]string{"kms:Sign"}, x[1]))
		case string(worker.Acceptance):
			statements = append(statements, stmt([]string{"kms:GetPublicKey", "kms:DescribeKey"}, x[1]))
		}
		raw, err := json.Marshal(map[string]any{"Version": "2012-10-17", "Statement": statements})
		return string(raw), err
	}).(pulumi.StringOutput)
}

func validAPIAction(action string) bool {
	return action == "start" || action == "confirm" || action == "status"
}

// APIEnvironmentFor omits proof-secret configuration from the read-only status function.
func (r *Runtime) APIEnvironmentFor(action string) (pulumi.StringMap, error) {
	if !validAPIAction(action) {
		return nil, fmt.Errorf("invalid API action")
	}
	env := pulumi.StringMap{}
	for key, value := range r.APIEnvironment {
		if action != "status" || key != "SECRET_ARN" {
			env[key] = value
		}
	}
	env["VERIFICATION_MODE"] = pulumi.String(action)
	return env, nil
}

// GrantAPI scopes each API function independently; status has no write or secret access.
func (r *Runtime) GrantAPI(ctx *pulumi.Context, name, action string, role pulumi.StringInput, opts ...pulumi.ResourceOption) (*iam.RolePolicy, error) {
	if !validAPIAction(action) {
		return nil, fmt.Errorf("invalid API action")
	}
	return awsnames.NewAutoNamed(ctx, names.IAMInlinePolicy, iam.NewRolePolicy, name, &iam.RolePolicyArgs{Role: role, Policy: capabilityPolicy(r.backend, r.SecretARN, r.SenderARN, "", nil, action)}, opts...)
}
