// Command testhost supplies demo policy to the public seven-mode handler.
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
