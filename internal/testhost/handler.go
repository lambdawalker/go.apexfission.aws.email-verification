package testhost

import (
	"context"
	"encoding/json"

	"github.com/aws/aws-lambda-go/events"
	v "github.com/lambdawalker/go.apexfission.aws.email-verification"
)

// APIHandler binds one deployment-selected operation to a Lambda. Neither an
// HTTP route nor a direct invocation can select a different operation.
func APIHandler(action string, execute func(context.Context, Input) (Output, error)) (func(context.Context, json.RawMessage) (any, error), error) {
	if (action != "start" && action != "confirm" && action != "status") || execute == nil {
		return nil, v.ErrInvalid
	}
	handle := func(ctx context.Context, in Input) (Output, error) {
		if in.Action != action {
			return Output{Code: "invalid"}, nil
		}
		return execute(ctx, in)
	}
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		var envelope struct {
			Version string `json:"version"`
		}
		if err := json.Unmarshal(raw, &envelope); err != nil {
			return nil, err
		}
		if envelope.Version == "2.0" {
			var event events.APIGatewayV2HTTPRequest
			if err := json.Unmarshal(raw, &event); err != nil {
				return nil, err
			}
			return Mobile(ctx, event, handle), nil
		}
		var in Input
		if err := json.Unmarshal(raw, &in); err != nil {
			return nil, err
		}
		return handle(ctx, in)
	}, nil
}
