package testhost

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/aws/aws-lambda-go/events"
	v "github.com/lambdawalker/go.apexfission.aws.email-verification"
)

func TestAPIHandlerIsBoundToOneOperation(t *testing.T) {
	op, err := v.ID()
	if err != nil {
		t.Fatal(err)
	}
	for _, fixed := range []string{"start", "confirm", "status"} {
		t.Run(fixed, func(t *testing.T) {
			calls := 0
			handler, err := APIHandler(fixed, func(_ context.Context, in Input) (Output, error) {
				calls++
				return Output{Operation: in.Operation, State: fixed}, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			for _, action := range []string{"start", "confirm", "status", "tick"} {
				calls = 0
				raw, _ := json.Marshal(Input{Action: action, Operation: op})
				out, err := handler(context.Background(), raw)
				if err != nil {
					t.Fatal(err)
				}
				if action == fixed {
					if calls != 1 || out.(Output).State != fixed {
						t.Fatal("bound action not executed")
					}
				} else if calls != 0 || out.(Output).Code != "invalid" {
					t.Fatal("direct event switched API operation")
				}
				calls = 0
				body, _ := json.Marshal(map[string]string{"operation": op})
				event := events.APIGatewayV2HTTPRequest{Version: "2.0", RouteKey: "POST /v1/verification/" + action, Headers: map[string]string{"content-type": "application/json"}, Body: string(body), RequestContext: events.APIGatewayV2HTTPRequestContext{Authorizer: &events.APIGatewayV2HTTPRequestContextAuthorizerDescription{JWT: &events.APIGatewayV2HTTPRequestContextAuthorizerJWTDescription{Claims: map[string]string{"token_use": "access", "sub": "demo-user"}}}}}
				raw, _ = json.Marshal(event)
				out, err = handler(context.Background(), raw)
				if err != nil {
					t.Fatal(err)
				}
				if action == fixed {
					if calls != 1 || out.(events.APIGatewayV2HTTPResponse).StatusCode != 200 {
						t.Fatal("bound route not executed")
					}
				} else if calls != 0 {
					t.Fatal("HTTP route switched API operation")
				}
			}
		})
	}
	for _, mode := range []string{"", "api", "worker", "signing"} {
		if _, err := APIHandler(mode, func(context.Context, Input) (Output, error) { return Output{}, nil }); err == nil {
			t.Fatal("invalid deployment mode accepted")
		}
	}
}
