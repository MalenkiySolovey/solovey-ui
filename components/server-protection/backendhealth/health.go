// Package backendhealth binds protection Health orchestration to the existing
// registered checks and current SSH owner. It creates no probe or registry.
package backendhealth

import (
	"context"

	feature "github.com/AviaryDevs/solovey-component-server-protection/service/health"
	componenthealth "github.com/AviaryDevs/solovey-host/componenthost/health"
	hostresources "github.com/AviaryDevs/solovey-host/componenthost/resources"
	registered "github.com/AviaryDevs/solovey-ui/componenthost/health"
	sshservice "github.com/AviaryDevs/solovey-ui/service/sshmanagement"
)

type registeredChecks struct{}

func (registeredChecks) Check(ctx context.Context, resourceID string) componenthealth.Result {
	return registered.Check(ctx, resourceID)
}

func Evaluate(ctx context.Context, resources []hostresources.ProtectableResource, checker feature.Checker) []componenthealth.Result {
	if checker == nil {
		checker = registeredChecks{}
	}
	return feature.EvaluateWithSSH(ctx, resources, checker, sshservice.ProtectionHealth{Reader: sshservice.Shared()})
}

func Summary(results []componenthealth.Result) componenthealth.Status {
	return feature.Summary(results)
}
