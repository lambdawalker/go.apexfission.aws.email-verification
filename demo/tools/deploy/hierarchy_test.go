// This test follows the demo component hierarchy from Pulumi state and preview
// events into the standalone HTML report. It checks that moving a resource
// under the feature leaves one entry with the correct parent.

package deploy_test

import (
	"bytes"
	"encoding/json"
	"regexp"
	"testing"
	"time"

	"github.com/lambdawalker/go.infra.composer/reporting"
	"github.com/lambdawalker/go.infra.composer/reporting/pulumicli"
)

// Exercise the reporting version actually pinned by deploy.sh.
func TestModuleAncestorSurvivesPreviewStateAndHTML(t *testing.T) {
	const scope = "urn:pulumi:test-ci::email-verification-testhost::"
	const moduleType = "apexfission:email-verification:Feature"
	const backendType = "apexfission:email-verification:StorageAndSigner"
	const runtimeType = "apexfission:email-verification:Runtime"
	const apiType = "apexfission:email-verification:API"
	const acceptType = "apexfission:email-verification:Acceptance"
	const hostType = "apexfission:email-verification:TestHost"
	module := scope + moduleType + "::email-verification"
	backend := scope + moduleType + "$" + backendType + "::verification.backend"
	oldBackend := scope + backendType + "::verification.backend"
	runtime := scope + moduleType + "$" + runtimeType + "::verification.runtime"
	api := scope + moduleType + "$" + apiType + "::verification.api"
	acceptance := scope + moduleType + "$" + acceptType + "::verification.acceptance"
	host := scope + hostType + "::testhost.app"
	// Child-first order also checks that hierarchy does not depend on event order.
	resources := []map[string]any{
		{"urn": backend, "type": backendType, "custom": false, "parent": module},
		{"urn": runtime, "type": runtimeType, "custom": false, "parent": module},
		{"urn": api, "type": apiType, "custom": false, "parent": module},
		{"urn": acceptance, "type": acceptType, "custom": false, "parent": module},
		{"urn": host, "type": hostType, "custom": false},
		{"urn": module, "type": moduleType, "custom": false},
	}
	raw, err := json.Marshal(map[string]any{"deployment": map[string]any{"resources": resources}})
	if err != nil {
		t.Fatal(err)
	}
	state, err := pulumicli.ReadState(bytes.NewReader(raw), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var stream bytes.Buffer
	for _, resource := range resources {
		metadata := map[string]any{"urn": resource["urn"], "type": resource["type"], "op": "same", "new": resource}
		if resource["urn"] == backend {
			metadata["old"] = map[string]any{"urn": oldBackend, "type": backendType, "custom": false}
		}
		event := map[string]any{"resourcePreEvent": map[string]any{"metadata": metadata}}
		if err := json.NewEncoder(&stream).Encode(event); err != nil {
			t.Fatal(err)
		}
	}
	// Existing stacks still record the former root URN. The preview must move
	// that entry, rather than display it alongside the newly parented component.
	legacy := []reporting.Artifact{{Key: oldBackend, Name: "verification.backend", Type: backendType, Component: true}}
	preview, err := pulumicli.ApplyPreview(legacy, &stream)
	if err != nil {
		t.Fatal(err)
	}
	for _, artifacts := range [][]reporting.Artifact{state, preview} {
		found := map[string]bool{}
		for _, a := range artifacts {
			if !a.Component {
				t.Fatalf("lost component marker for %s", a.Name)
			}
			if (a.Key == backend || a.Key == runtime || a.Key == api || a.Key == acceptance) && a.Parent != module {
				t.Fatalf("lost common ancestor for %s", a.Name)
			}
			if (a.Key == host || a.Key == module) && a.Parent != "" {
				t.Fatalf("unexpected parent for %s", a.Name)
			}
			found[a.Key] = true
		}
		if len(found) != 6 {
			t.Fatalf("incomplete hierarchy: %v", found)
		}
		var html bytes.Buffer
		if err := reporting.WriteHTML(&html, reporting.Report{Artifacts: artifacts}); err != nil {
			t.Fatal(err)
		}
		// The self-contained report encodes ancestry as nested details elements;
		// its tree and topology reconstruct parent relationships from this DOM.
		tags := regexp.MustCompile(`<details\b[^>]*>|</details>`)
		keys := regexp.MustCompile(`data-key="([^"]+)"`)
		var stack []string
		parents := map[string]string{}
		for _, tag := range tags.FindAllString(html.String(), -1) {
			if tag == "</details>" {
				if len(stack) == 0 {
					t.Fatal("unbalanced report hierarchy")
				}
				stack = stack[:len(stack)-1]
				continue
			}
			key := ""
			if match := keys.FindStringSubmatch(tag); match != nil {
				key = match[1]
				parent := ""
				for i := len(stack) - 1; i >= 0; i-- {
					if stack[i] != "" {
						parent = stack[i]
						break
					}
				}
				parents[key] = parent
			}
			stack = append(stack, key)
		}
		if len(stack) != 0 || len(parents) != 6 || parents[api] != module || parents[acceptance] != module || parents[backend] != module || parents[runtime] != module || parents[host] != "" || parents[module] != "" {
			t.Fatalf("HTML report lost module hierarchy: %v", parents)
		}
	}
}
