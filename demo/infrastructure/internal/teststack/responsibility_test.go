// Pulumi mocks check that each Lambda has a distinct task and execution role.
// The tests also check task permissions and adoption of existing function
// identities.

package teststack

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/lambdawalker/go.apexfission.aws.email-verification/config"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

func TestEveryLambdaHasOneResponsibility(t *testing.T) {
	m := &mocks{}
	err := pulumi.RunErr(func(ctx *pulumi.Context) error {
		return Deploy(ctx, Settings{Domain: "example.test", Sender: "sender@example.test", Archive: archive(t), Policy: config.Defaults()})
	}, pulumi.WithMocks("email-verification-testhost", "test-ci", m))
	if err != nil {
		t.Fatal(err)
	}
	expected := map[string]bool{"email": false, "signing": false, "cleanup": false, "acceptance": false, "start": false, "confirm": false, "status": false}
	roles := map[string]bool{}
	for _, r := range m.rows {
		if r.TypeToken != "aws:lambda/function:Function" {
			continue
		}
		vars := r.Inputs["environment"].ObjectValue()["variables"].ObjectValue()
		task := vars["VERIFICATION_MODE"].StringValue()
		if seen, ok := expected[task]; !ok || seen {
			t.Fatalf("unexpected or duplicate Lambda responsibility %q", task)
		}
		expected[task] = true
		role := r.Inputs["role"].StringValue()
		if roles[role] {
			t.Fatalf("shared execution role for %s", task)
		}
		roles[role] = true
		runtimeWorker := task == "email" || task == "signing" || task == "cleanup"
		parent := "verification.api"
		if runtimeWorker {
			parent = "verification.runtime"
		} else if task == "acceptance" {
			parent = "verification.acceptance"
		}
		if !strings.HasSuffix(r.RegisterRPC.GetParent(), "::"+parent) {
			t.Fatalf("incorrect owner for %s", task)
		}
		_, secret := vars["SECRET_ARN"]
		if secret != (task == "email" || task == "start" || task == "confirm") {
			t.Fatalf("incorrect secret access configuration for %s", task)
		}
		_, hostTable := vars["HOST_TABLE"]
		if hostTable == runtimeWorker {
			t.Fatalf("host storage crossed feature boundary for %s", task)
		}
	}
	for task, seen := range expected {
		if !seen {
			t.Errorf("missing %s Lambda", task)
		}
	}
}

func TestExecutionRolesHaveOnlyTaskPermissions(t *testing.T) {
	m := &mocks{}
	err := pulumi.RunErr(func(ctx *pulumi.Context) error {
		return Deploy(ctx, Settings{Domain: "example.test", Sender: "sender@example.test", Archive: archive(t), Policy: config.Defaults()})
	}, pulumi.WithMocks("email-verification-testhost", "test-ci", m))
	if err != nil {
		t.Fatal(err)
	}
	roles := map[string]string{}
	for _, r := range m.rows {
		if r.TypeToken == "aws:lambda/function:Function" {
			vars := r.Inputs["environment"].ObjectValue()["variables"].ObjectValue()
			roles[strings.TrimPrefix(r.Inputs["role"].StringValue(), "arn:aws:mock::123:")+"-id"] = vars["VERIFICATION_MODE"].StringValue()
		}
	}
	allowed := map[string]map[string]bool{}
	for _, task := range []string{"email", "signing", "cleanup", "acceptance", "start", "confirm", "status"} {
		actions := map[string]bool{"dynamodb:GetItem": true, "logs:CreateLogStream": true, "logs:PutLogEvents": true}
		if task != "status" {
			actions["dynamodb:PutItem"] = true
		}
		if task == "email" || task == "signing" || task == "cleanup" || task == "acceptance" {
			actions["dynamodb:Scan"] = true
		}
		if task == "email" || task == "start" || task == "confirm" {
			actions["secretsmanager:GetSecretValue"] = true
		}
		if task == "email" {
			actions["ses:SendEmail"] = true
		}
		if task == "signing" {
			actions["kms:Sign"] = true
		}
		if task == "acceptance" {
			actions["kms:GetPublicKey"], actions["kms:DescribeKey"] = true, true
		}
		allowed[task] = actions
	}
	seen := map[string]map[string]bool{}
	for _, r := range m.rows {
		if r.TypeToken == "aws:iam/rolePolicy:RolePolicy" {
			task := roles[r.Inputs["role"].StringValue()]
			if task == "" {
				t.Fatal("policy attached to unknown task role")
			}
			var doc struct {
				Statement []struct{ Action, Resource []string }
			}
			if err := json.Unmarshal([]byte(r.Inputs["policy"].StringValue()), &doc); err != nil {
				t.Fatal(err)
			}
			if seen[task] == nil {
				seen[task] = map[string]bool{}
			}
			for _, statement := range doc.Statement {
				for _, action := range statement.Action {
					if !allowed[task][action] {
						t.Fatalf("%s received %s", task, action)
					}
					seen[task][action] = true
					for _, resource := range statement.Resource {
						if resource == "*" {
							t.Fatal("wildcard task resource")
						}
						if strings.HasPrefix(action, "dynamodb:") && strings.Contains(resource, "testhost.app-records") {
							if task == "email" || task == "signing" || task == "cleanup" || (task == "confirm" && action != "dynamodb:GetItem") {
								t.Fatalf("%s received host write/access", task)
							}
						}
					}
				}
			}
		}
	}
	for task, actions := range allowed {
		for action := range actions {
			if !seen[task][action] {
				t.Errorf("%s missing required %s", task, action)
			}
		}
	}
}

func TestExistingFunctionIdentitiesAreAdopted(t *testing.T) {
	m := &mocks{}
	err := pulumi.RunErr(func(ctx *pulumi.Context) error {
		return Deploy(ctx, Settings{Domain: "example.test", Sender: "sender@example.test", Archive: archive(t), Policy: config.Defaults()})
	}, pulumi.WithMocks("email-verification-testhost", "test-ci", m))
	if err != nil {
		t.Fatal(err)
	}
	expected := map[string]string{"testhost-app-start-lambda": "testhost-app-lambda", "testhost.app-start-role": "testhost.app-role", "testhost.app-start-logs": "testhost.app-logs", "verification-runtime-email-lambda": "verification-runtime-worker-lambda", "verification.runtime-email-role": "verification.runtime-worker-role", "verification.runtime-email-logs": "verification.runtime-worker-logs", "verification.runtime-email": "verification.runtime-worker"}
	for _, r := range m.rows {
		if old, ok := expected[r.Name]; ok {
			found := false
			for _, alias := range r.RegisterRPC.GetAliases() {
				if alias.GetSpec().GetName() == old {
					found = true
				}
			}
			if !found {
				t.Fatalf("%s lost alias %s", r.Name, old)
			}
			delete(expected, r.Name)
		}
	}
	if len(expected) > 0 {
		t.Fatalf("missing migrated functions/resources: %v", expected)
	}
}
