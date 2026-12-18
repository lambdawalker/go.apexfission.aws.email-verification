// Command testhost starts the demo Lambda with the demo access policy. All
// seven functions share this executable. Each function selects its own task
// through VERIFICATION_MODE.
package main

import (
	"log"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/lambdawalker/go.apexfission.aws.email-verification/demo/internal/testhost"
	"github.com/lambdawalker/go.apexfission.aws.email-verification/verificationapi"
)

func main() {
	handler, err := verificationapi.NewHandler(testhost.Hooks())
	if err != nil {
		log.Fatal("invalid verification configuration")
	}
	lambda.Start(handler)
}
