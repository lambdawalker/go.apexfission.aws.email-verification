// Command testhost reads Pulumi configuration for one demo environment. It
// loads the verification policy and resolves mobile DNS settings before handing
// the deployment to teststack.
package main

import (
	"strings"

	"github.com/lambdawalker/go.apexfission.aws.email-verification/config"
	"github.com/lambdawalker/go.apexfission.aws.email-verification/demo/infrastructure/internal/teststack"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
	pc "github.com/pulumi/pulumi/sdk/v3/go/pulumi/config"
)

func main() {
	pulumi.Run(func(ctx *pulumi.Context) error {
		c := pc.New(ctx, "")
		policy, e := config.Load(strings.NewReader(c.Require("policyJSON")))
		if e != nil {
			return e
		}
		return teststack.Deploy(ctx, teststack.Settings{
			Project: c.Get("deploymentProject"), Environment: c.Get("deploymentEnvironment"),
			Domain: c.Get("domain"), Sender: c.Require("sender"),
			Archive: c.Require("archive"), Policy: policy,
			Mobile: mobileSettings(c.Get),
		})
	})
}

func mobileSettings(get func(string) string) teststack.MobileSettings {
	if get("deploymentDomain") != "" || get("deploymentHostname") != "" || get("deploymentDNSProvider") != "" || get("deploymentDNSZoneID") != "" {
		zoneID := get("deploymentDNSZoneID")
		if get("deploymentDNSProvider") == "cloudflare" {
			zoneID = strings.ToLower(zoneID)
		}
		return teststack.MobileSettings{
			Named: true, PrimaryHostname: get("deploymentPrimaryHostname"), BaseDomain: get("deploymentDomain"), Hostname: get("deploymentHostname"),
			DNSProvider: get("deploymentDNSProvider"), DNSZone: get("deploymentDomain"),
			DNSZoneID: zoneID,
		}
	}
	s := teststack.MobileSettings{
		BaseDomain: get("mobileBaseDomain"),
		DNSZone:    get("mobileDNSZone"),
		DNSZoneID:  get("mobileDNSZoneID"),
	}
	s.DNSProvider = get("mobileDNSProviderOverride")
	if s.DNSProvider != "" {
		return s
	}

	selected := get("dnsprovider")
	legacy := get("mobileDNSProvider")
	// Older wizards wrote route53 even when the user selected Cloudflare.
	// Keep legacy provider choices that came with a separate DNS configuration.
	switch {
	case legacy == "":
		s.DNSProvider = selected
	case legacy == "route53" && selected != "" && s.BaseDomain == "" && s.DNSZone == "" && s.DNSZoneID == "":
		s.DNSProvider = selected
	default:
		s.DNSProvider = legacy
	}
	return s
}
