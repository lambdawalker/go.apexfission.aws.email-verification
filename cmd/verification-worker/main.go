// Command verification-worker deploys the reusable email, signing or cleanup
// handler. Each Lambda fixes VERIFICATION_MODE to exactly one responsibility.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/lambdawalker/go.apexfission.aws.email-verification/adapters/awsruntime"
	"github.com/lambdawalker/go.apexfission.aws.email-verification/worker"
)

func main() {
	task := worker.Task(os.Getenv("VERIFICATION_MODE"))
	if !task.Valid() || task == worker.Acceptance {
		log.Fatal("expected email, signing or cleanup VERIFICATION_MODE")
	}
	lambda.Start(func(ctx context.Context, raw json.RawMessage) (map[string]string, error) {
		w, err := awsruntime.WorkerFromEnvironment(ctx, task, os.Getenv)
		if err != nil {
			return nil, errors.New("worker initialization failed")
		}
		return w.Handle(ctx, raw)
	})
}
