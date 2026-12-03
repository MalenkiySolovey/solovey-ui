package service

import settingsschema "github.com/AviaryDevs/solovey-backend/settings/schema"

func (s *SettingService) GetSettingSchema() []settingsschema.Field {
	return currentSettingsSchema().PublicFields()
}

func (s *SettingService) GetAllSettingSchema() []settingsschema.Field {
	return currentSettingsSchema().Fields()
}
