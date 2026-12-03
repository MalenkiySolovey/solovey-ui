package resources

import (
	canonical "github.com/AviaryDevs/solovey-host/componenthost/resources"
)

func Fingerprint(resource ProtectableResource) string { return canonical.Fingerprint(resource) }

func Revision(value any) string { return canonical.Revision(value) }
