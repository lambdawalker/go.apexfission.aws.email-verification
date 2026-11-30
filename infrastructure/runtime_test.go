package infrastructure

import (
	"github.com/lambdawalker/go.apexfission.aws.email-verification/config"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
	"strings"
	"testing"
)

func runtimeArgs() RuntimeArgs {
	return RuntimeArgs{Backend: Backend{TableName: pulumi.String("transactions"), TableARN: pulumi.String("arn:table"), KeyARN: pulumi.String("arn:key"), KeyID: pulumi.String("id")}, Policy: config.Defaults(), HostID: "host", Issuer: "issuer", Sender: "mail@example.com", WorkerCode: pulumi.NewAssetArchive(map[string]interface{}{"bootstrap": pulumi.NewStringAsset("binary")})}
}
func TestIndependentConsumerCanReuseIdentityAndSecret(t *testing.T) {
	m := &monitor{}
	err := pulumi.RunErr(func(ctx *pulumi.Context) error {
		a := runtimeArgs()
		a.SecretARN = pulumi.String("arn:existing-secret")
		a.SenderARN = pulumi.String("arn:existing-identity")
		first, err := NewRuntime(ctx, "first", a)
		if err != nil {
			return err
		}
		if _, err = first.GrantAPI(ctx, "api-grants", "start", pulumi.String("existing-api-role")); err != nil {
			return err
		}
		_, err = NewRuntime(ctx, "second", a)
		return err
	}, pulumi.WithMocks("consumer", "test", m))
	if err != nil {
		t.Fatal(err)
	}
	functions := 0
	for _, r := range m.calls {
		switch r.TypeToken {
		case "aws:secretsmanager/secret:Secret", "aws:secretsmanager/secretVersion:SecretVersion", "aws:ses/emailIdentity:EmailIdentity", "random:index/randomBytes:RandomBytes":
			t.Fatal("recreated supplied identity or secret")
		case "aws:lambda/function:Function":
			functions++
		case "aws:iam/rolePolicy:RolePolicy":
			if r.Name == "api-grants" {
				policy := r.Inputs["policy"].StringValue()
				for _, forbidden := range []string{"kms:", "ses:", "dynamodb:Scan", "arn:existing-identity"} {
					if strings.Contains(policy, forbidden) {
						t.Fatal("worker capability leaked to API")
					}
				}
			}
		}
	}
	if functions != 6 {
		t.Fatalf("expected independent workers, got %d", functions)
	}
}
func TestRuntimeRejectsUnsafeSettingsBeforeResources(t *testing.T) {
	for _, kind := range []string{"policy", "sender", "host", "archive"} {
		t.Run(kind, func(t *testing.T) {
			a := runtimeArgs()
			switch kind {
			case "policy":
				a.Policy.RetentionSeconds = 1
			case "sender":
				a.Sender = "bad"
			case "host":
				a.HostID = ""
			case "archive":
				a.WorkerCode = nil
			}
			m := &monitor{}
			err := pulumi.RunErr(func(ctx *pulumi.Context) error { _, err := NewRuntime(ctx, "invalid", a); return err }, pulumi.WithMocks("consumer", "test", m))
			if err == nil {
				t.Fatal("accepted invalid settings")
			}
			for _, r := range m.calls {
				if r.TypeToken != "pulumi:pulumi:Stack" {
					t.Fatal("registered resources before validation")
				}
			}
		})
	}
}

func TestAcceptanceRejectsReservedEnvironmentBeforeResources(t *testing.T) {
	for _, key := range []string{"VERIFICATION_MODE", "VERIFIER_TABLE", "HOST_ID", "ISSUER", "KEY_ARN", "KEY_ID", "EMAIL_VERIFICATION_POLICY", "SECRET_ARN", "SENDER", "ALLOWED_RECIPIENTS"} {
		t.Run(key, func(t *testing.T) {
			base := runtimeArgs()
			m := &monitor{}
			err := pulumi.RunErr(func(ctx *pulumi.Context) error {
				_, err := NewAcceptance(ctx, "invalid", AcceptanceArgs{Backend: base.Backend, Policy: base.Policy, HostID: base.HostID, Issuer: base.Issuer, Code: base.WorkerCode, HostEnvironment: pulumi.StringMap{key: pulumi.String("override")}})
				return err
			}, pulumi.WithMocks("consumer", "test", m))
			if err == nil {
				t.Fatal("accepted reserved environment override")
			}
			for _, r := range m.calls {
				if r.TypeToken != "pulumi:pulumi:Stack" {
					t.Fatal("registered resources before validation")
				}
			}
		})
	}
}
