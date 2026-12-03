//go:build !minimal

package settings

import (
	settingsvalidation "github.com/AviaryDevs/solovey-backend/settings/validation"
	canonical "github.com/AviaryDevs/solovey-component-telegram/settings"
)

func Validate(key, value, storedSecretMarker string) error {
	return canonical.Validate(key, value, storedSecretMarker, settingsvalidation.ValidateProxyURLValue)
}
