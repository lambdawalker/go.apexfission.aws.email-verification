// These tests inspect the resources registered by the demo stack through Pulumi
// mocks. They check wiring, policy validation, component parents and aliases
// that preserve existing resources during migrations.

package teststack

import (
	"archive/zip"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/lambdawalker/go.apexfission.aws.email-verification/config"
	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

type mocks struct {
	mu            sync.Mutex
	rows          []pulumi.MockResourceArgs
	zoneLookupErr error
	cloudflareIDs []string
	invocations   []pulumi.MockCallArgs
}

func (m *mocks) Call(a pulumi.MockCallArgs) (resource.PropertyMap, error) {
	m.mu.Lock()
	m.invocations = append(m.invocations, a)
	m.mu.Unlock()
	switch a.Token {
	case "aws:route53/getZone:getZone":
		if m.zoneLookupErr != nil {
			return nil, m.zoneLookupErr
		}
		return resource.PropertyMap{"zoneId": resource.NewStringProperty("ZTESTHOST")}, nil
	case "cloudflare:index/getZones:getZones":
		if m.zoneLookupErr != nil {
			return nil, m.zoneLookupErr
		}
		ids := m.cloudflareIDs
		if ids == nil {
			ids = []string{strings.Repeat("a", 32)}
		}
		var matches []resource.PropertyValue
		for _, id := range ids {
			matches = append(matches, resource.NewObjectProperty(resource.PropertyMap{
				"id": resource.NewStringProperty(id), "name": a.Args["name"], "status": resource.NewStringProperty("active"),
			}))
		}
		return resource.PropertyMap{"results": resource.NewArrayProperty(matches)}, nil
	default:
		return a.Args, nil
	}
}
func (m *mocks) NewResource(a pulumi.MockResourceArgs) (string, resource.PropertyMap, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rows = append(m.rows, a)
	out := a.Inputs.Copy()
	out["name"] = resource.NewStringProperty(a.Name)
	out["arn"] = resource.NewStringProperty("arn:aws:mock::123:" + a.Name)
	out["keyId"] = resource.NewStringProperty("key-id")
	switch a.TypeToken {
	case "aws:lambda/function:Function":
		out["invokeArn"] = resource.NewStringProperty("invoke:" + a.Name)
	case "aws:acm/certificate:Certificate":
		name := a.Inputs["domainName"].StringValue()
		out["domainValidationOptions"] = resource.NewArrayProperty([]resource.PropertyValue{resource.NewObjectProperty(resource.PropertyMap{
			"domainName": resource.NewStringProperty(name), "resourceRecordName": resource.NewStringProperty("_proof." + name),
			"resourceRecordType": resource.NewStringProperty("CNAME"), "resourceRecordValue": resource.NewStringProperty("_token.acm-validations.aws."),
		})})
	case "aws:route53/record:Record":
		out["fqdn"] = a.Inputs["name"]
	case "cloudflare:index/dnsRecord:DnsRecord":
		out["name"] = a.Inputs["name"]
	case "aws:cognito/userPool:UserPool":
		out["endpoint"] = resource.NewStringProperty("cognito-idp.us-east-2.amazonaws.com/demo-pool")
	case "aws:apigatewayv2/api:Api":
		out["executionArn"] = resource.NewStringProperty("arn:aws:execute-api:us-east-2:123456789012:demo")
	case "aws:apigatewayv2/domainName:DomainName":
		fields := a.Inputs["domainNameConfiguration"].ObjectValue().Copy()
		fields["hostedZoneId"] = resource.NewStringProperty("ZAPIGW")
		fields["targetDomainName"] = resource.NewStringProperty("d-demo.execute-api.us-east-2.amazonaws.com")
		out["domainNameConfiguration"] = resource.NewObjectProperty(fields)
	}
	if a.TypeToken == "random:index/randomBytes:RandomBytes" {
		out["base64"] = resource.NewStringProperty(base64.StdEncoding.EncodeToString([]byte(strings.Repeat("x", 32))))
	}
	return a.Name + "-id", out, nil
}
func archive(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.zip")
	f, e := os.Create(path)
	if e != nil {
		t.Fatal(e)
	}
	z := zip.NewWriter(f)
	w, _ := z.Create("bootstrap")
	w.Write([]byte("test"))
	z.Close()
	f.Close()
	return path
}
func TestIsolatedStackWiring(t *testing.T) {
	m := &mocks{}
	s := Settings{Domain: "example.test", Sender: "sender@example.test", Archive: archive(t), Policy: config.Defaults()}
	e := pulumi.RunErr(func(ctx *pulumi.Context) error { return Deploy(ctx, s) }, pulumi.WithMocks("email-verification-testhost", "test-ci", m))
	if e != nil {
		t.Fatal(e)
	}
	tables, functions, schedules, signers, secrets, identities, permissions := 0, 0, 0, 0, 0, 0, 0
	for _, r := range m.rows {
		switch r.TypeToken {
		case "aws:dynamodb/table:Table":
			tables++
			if _, ok := r.Inputs["ttl"]; ok {
				t.Fatal("unsafe TTL")
			}
		case "aws:kms/key:Key":
			signers++
		case "aws:secretsmanager/secretVersion:SecretVersion":
			secrets++
			if !r.Inputs["secretString"].IsSecret() {
				t.Fatal("unprotected secret state")
			}
		case "aws:ses/emailIdentity:EmailIdentity":
			identities++
		case "aws:lambda/function:Function":
			functions++
			if strings.Contains(r.Name, ".") {
				t.Fatalf("Lambda logical name must produce a valid AWS function name, got %q", r.Name)
			}
			foundAlias := false
			for _, alias := range r.RegisterRPC.GetAliases() {
				if alias.GetSpec().GetName() == "testhost.app-lambda" {
					foundAlias = true
				}
			}
			if r.Name == "testhost-app-start-lambda" && !foundAlias {
				t.Fatal("Lambda registration must retain the former dotted name as an alias")
			}
			vars := r.Inputs["environment"].ObjectValue()["variables"].ObjectValue()
			if host, ok := vars["HOST_TABLE"]; ok && host.StringValue() == vars["VERIFIER_TABLE"].StringValue() {
				t.Fatal("shared records")
			}
			mode := vars["VERIFICATION_MODE"].StringValue()
			switch mode {
			case "signing", "acceptance":
				if vars["KEY_ARN"].StringValue() != "arn:aws:mock::123:verification.backend-signing" {
					t.Fatal("wrong signing key binding")
				}
			case "email":
				if vars["SENDER"].StringValue() != s.Sender {
					t.Fatal("wrong sender")
				}
			case "start":
				if _, ok := vars["RECIPIENT"]; ok {
					t.Fatal("start must use the request address")
				}
			case "confirm", "status", "cleanup":
			default:
				t.Fatal("missing explicit Lambda responsibility")
			}
			for name := range vars {
				if strings.Contains(strings.ToLower(string(name)), "hmac") || strings.Contains(strings.ToLower(string(name)), "encryption") {
					t.Fatal("raw secret in environment")
				}
			}
		case "aws:lambda/permission:Permission":
			permissions++
			base := strings.TrimSuffix(r.Name, "-permission")
			if r.Inputs["function"].StringValue() != base+"-lambda" || r.Inputs["principal"].StringValue() != "events.amazonaws.com" {
				t.Fatal("schedule not restricted to its task")
			}
			if r.Name == "verification-runtime-email-permission" && len(r.RegisterRPC.GetAliases()) != 0 {
				t.Fatal("email must get its own permission even when the former worker schedule is adopted")
			}
		case "aws:cloudwatch/eventTarget:EventTarget":
			schedules++
			base := strings.TrimSuffix(r.Name, "-target")
			if r.Inputs["input"].StringValue() != `{"action":"tick"}` || r.Inputs["arn"].StringValue() != "arn:aws:mock::123:"+strings.ReplaceAll(base, ".", "-")+"-lambda" {
				t.Fatal("wrong task event")
			}
			assertDependsOn(t, r, strings.ReplaceAll(base, ".", "-")+"-permission")
		case "aws:iam/rolePolicy:RolePolicy":
			var doc struct {
				Statement []struct {
					Action    []string
					Resource  []string
					Condition map[string]any
				}
			}
			if e = json.Unmarshal([]byte(r.Inputs["policy"].StringValue()), &doc); e != nil {
				t.Fatal(e)
			}
			for _, stmt := range doc.Statement {
				for _, res := range stmt.Resource {
					if res == "*" {
						t.Fatal("unscoped runtime access")
					}
				}
				for _, action := range stmt.Action {
					if strings.HasPrefix(r.Name, "testhost.") && !strings.Contains(r.Name, "-acceptance-") && (strings.HasPrefix(action, "kms:") || strings.HasPrefix(action, "ses:") || action == "dynamodb:Scan") {
						t.Fatal("API role contains worker privileges")
					}

					if action == "ses:SendEmail" {
						from, _ := stmt.Condition["StringEquals"].(map[string]any)
						if len(stmt.Condition) != 1 || len(from) != 1 || from["ses:FromAddress"] != s.Sender {
							t.Fatal("expected only the sender restriction", stmt.Condition)
						}
					}
				}
			}
		case "aws:lambda/functionUrl:FunctionUrl", "aws:apigatewayv2/api:Api":
			t.Fatal("public test endpoint")
		}
	}
	if tables != 2 || functions != 7 || schedules != 4 || signers != 1 || secrets != 1 || identities != 1 || permissions != 4 {
		t.Fatalf("unexpected isolated resources: %d %d %d %d %d %d %d", tables, functions, schedules, signers, secrets, identities, permissions)
	}
}
func TestUnsafePolicyCannotProvision(t *testing.T) {
	m := &mocks{}
	c := config.Defaults()
	c.RetentionSeconds = 1
	e := pulumi.RunErr(func(ctx *pulumi.Context) error {
		return Deploy(ctx, Settings{Domain: "example.test", Sender: "sender@example.test", Archive: archive(t), Policy: c})
	}, pulumi.WithMocks("email-verification-testhost", "test-ci", m))
	if e == nil {
		t.Fatal("unsafe policy accepted")
	}
	for _, r := range m.rows {
		if r.TypeToken != "pulumi:pulumi:Stack" {
			t.Fatal("resource registered before rejection")
		}
	}
}

func assertDependsOn(t *testing.T, r pulumi.MockResourceArgs, name string) {
	t.Helper()
	for _, dependency := range r.RegisterRPC.GetDependencies() {
		if strings.HasSuffix(dependency, "::"+name) {
			return
		}
	}
	t.Fatalf("%s must wait for %s", r.Name, name)
}

func assertAPIPermission(t *testing.T, r pulumi.MockResourceArgs, action string) {
	t.Helper()
	if r.Inputs["action"].StringValue() != "lambda:InvokeFunction" ||
		r.Inputs["function"].StringValue() != "testhost-app-"+action+"-lambda" ||
		r.Inputs["principal"].StringValue() != "apigateway.amazonaws.com" ||
		r.Inputs["sourceArn"].StringValue() != "arn:aws:execute-api:us-east-2:123456789012:demo/$default/POST/v1/verification/"+action {
		t.Fatalf("incorrect invocation scope for %q", r.Name)
	}
	if action != "start" {
		for _, alias := range r.RegisterRPC.GetAliases() {
			if alias.GetSpec().GetName() != "" {
				t.Fatalf("must not adopt old combined Lambda grant for %s", action)
			}
		}
		if r.Inputs["statementId"].StringValue() != r.Name {
			t.Fatalf("%s permission must have a new identity and statement ID", action)
		}
		return
	}
	const previousName = "testhost.app-demo-permission-start"
	for _, alias := range r.RegisterRPC.GetAliases() {
		if alias.GetSpec().GetName() == previousName {
			return
		}
	}
	t.Fatalf("Lambda permission %q lacks alias %q", r.Name, previousName)
}

func TestMigrationPreservesSecretsAndRehomesVerificationResources(t *testing.T) {
	m := &mocks{}
	err := pulumi.RunErr(func(ctx *pulumi.Context) error {
		return Deploy(ctx, Settings{Domain: "example.test", Sender: "sender@example.test", Archive: archive(t), Policy: config.Defaults()})
	}, pulumi.WithMocks("email-verification-testhost", "test-ci", m))
	if err != nil {
		t.Fatal(err)
	}
	expected := map[string]string{}
	for _, suffix := range []string{"hmac", "encryption", "secrets", "secret-values", "sender"} {
		expected["verification.runtime-"+suffix] = "testhost.app-" + suffix
	}
	expected["verification.runtime-email"] = "testhost.app-worker"
	expected["verification.runtime-email-target"] = "testhost.app-worker-target"
	for _, r := range m.rows {
		old, ok := expected[r.Name]
		if !ok {
			continue
		}
		found := false
		for _, a := range r.RegisterRPC.GetAliases() {
			spec := a.GetSpec()
			if spec.GetName() == old && strings.HasSuffix(spec.GetParentUrn(), "::testhost.app") {
				found = true
			}
		}
		if !found {
			t.Fatalf("%s must adopt %s with its former parent", r.Name, old)
		}
		if strings.HasPrefix(r.TypeToken, "aws:") && r.TypeToken != "aws:secretsmanager/secretVersion:SecretVersion" && r.TypeToken != "aws:cloudwatch/eventTarget:EventTarget" {
			if tags, ok := r.Inputs["tags"]; ok && tags.ObjectValue()["ic:feature"].StringValue() != "verification" {
				t.Fatal("moved resource still owned by test host")
			}
		}
		delete(expected, r.Name)
	}
	if len(expected) != 0 {
		t.Fatalf("missing migrated resources: %v", expected)
	}
}

func TestFeatureComponentsShareModuleAncestor(t *testing.T) {
	m := &mocks{}
	err := pulumi.RunErr(func(ctx *pulumi.Context) error {
		return Deploy(ctx, Settings{Domain: "example.test", Sender: "sender@example.test", Archive: archive(t), Policy: config.Defaults()})
	}, pulumi.WithMocks("email-verification-testhost", "test-ci", m))
	if err != nil {
		t.Fatal(err)
	}
	const scope = "urn:pulumi:test-ci::email-verification-testhost::"
	const groupType = "apexfission:email-verification:Feature"
	groupURN := scope + groupType + "::email-verification"
	seen := map[string]bool{}
	for _, r := range m.rows {
		switch r.Name {
		case "email-verification":
			if r.TypeToken != groupType || r.RegisterRPC.GetCustom() {
				t.Fatal("module ancestor must be a logical component")
			}
			seen[r.Name] = true
		case "verification.backend", "verification.runtime":
			if r.RegisterRPC.GetParent() != groupURN {
				t.Fatalf("%s parent = %s", r.Name, r.RegisterRPC.GetParent())
			}
			rootAlias := false
			for _, alias := range r.RegisterRPC.GetAliases() {
				if alias.GetSpec().GetNoParent() {
					rootAlias = true
				}
			}
			if !rootAlias {
				t.Fatalf("%s lost its former root identity", r.Name)
			}
			seen[r.Name] = true
		case "testhost.app":
			if r.RegisterRPC.GetParent() == groupURN {
				t.Fatal("host application nested inside reusable feature")
			}
			seen[r.Name] = true
		case "verification.backend-transactions", "verification.backend-signing":
			want := scope + groupType + "$apexfission:email-verification:StorageAndSigner::verification.backend"
			if r.RegisterRPC.GetParent() != want || !r.RegisterRPC.GetProtect() {
				t.Fatal("storage/signing ancestry or deletion protection lost")
			}
			seen[r.Name] = true
		case "verification.runtime-secrets":
			want := scope + groupType + "$apexfission:email-verification:Runtime::verification.runtime"
			if r.RegisterRPC.GetParent() != want || !r.RegisterRPC.GetProtect() {
				t.Fatal("secret ancestry or deletion protection lost")
			}
			seen[r.Name] = true
		}
	}
	if len(seen) != 7 {
		t.Fatalf("missing hierarchy members: %v", seen)
	}
}

func TestCompleteAPIReparentsEveryDemoResource(t *testing.T) {
	m := &mocks{}
	err := pulumi.RunErr(func(ctx *pulumi.Context) error {
		return Deploy(ctx, Settings{Domain: "example.test", Sender: "sender@example.test", Archive: archive(t), Policy: config.Defaults(), Mobile: MobileSettings{DNSProvider: "route53"}})
	}, pulumi.WithMocks("email-verification-testhost", "test-ci", m))
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, r := range m.rows {
		for _, group := range []string{"verification.api", "verification.acceptance"} {
			if r.Name == group && !strings.HasSuffix(r.RegisterRPC.GetParent(), "::email-verification") {
				t.Fatal("wrong feature group", r.Name)
			}
			if !strings.HasSuffix(r.RegisterRPC.GetParent(), "::"+group) {
				continue
			}
			counts[group]++
			adopted := false
			for _, a := range r.RegisterRPC.GetAliases() {
				spec := a.GetSpec()
				if strings.HasSuffix(spec.GetParentUrn(), "::testhost.app") && spec.GetName() == "" {
					adopted = true
				}
			}
			if !adopted {
				t.Errorf("missing former parent alias for %s", r.Name)
			}
		}
	}
	if counts["verification.api"] != 24 || counts["verification.acceptance"] != 9 {
		t.Fatalf("unexpected migrated resources %v", counts)
	}
}
