package service

import (
	settingcatalog "github.com/AviaryDevs/solovey-backend/settings/catalog"
	settingsschema "github.com/AviaryDevs/solovey-backend/settings/schema"
	configidentity "github.com/AviaryDevs/solovey-ui/config/identity"
	"github.com/AviaryDevs/solovey-ui/internal/zapretactivation"
)

var defaultValueMap = settingcatalog.MergeDefaultMaps(
	defaultWebSettingValues,
	defaultSessionSettingValues,
	defaultRuntimeSettingValues,
	defaultSubscriptionSettingValues,
	defaultIpCertSettingValues,
	defaultInternalSettingValues,
)

var internalSettingKeys = settingcatalog.MergeKeySets(
	settingKeySet(
		settingcatalog.SecretKey,
		settingcatalog.InstallSaltKey,
		settingcatalog.SessionGenerationKey,
		settingcatalog.SessionLifetimePolicyKey,
		settingcatalog.CoreSchemaVersionKey,
		settingcatalog.ConfigKey,
		settingcatalog.VersionKey,
		settingcatalog.CoreMaintenanceKey,
		zapretactivation.CatalogKey,
	),
	ipCertInternalSettingKeySet,
)

var coreFieldMetadata = settingsschema.DefaultFieldMetadata()

func defaultSettingValue(key string) (string, bool) {
	value, ok := currentSettingsSchema().Default(key)
	if !ok {
		return "", false
	}
	if key == settingcatalog.VersionKey {
		return configidentity.GetVersion(), true
	}
	return value, true
}

func settingKeySet(keys ...string) map[string]struct{} {
	return settingcatalog.KeySet(keys...)
}
