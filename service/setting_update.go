package service

import (
	settingcatalog "github.com/AviaryDevs/solovey-backend/settings/catalog"
	configupdate "github.com/AviaryDevs/solovey-ui/config/update"
)

func (s *SettingService) GetUpdateChannel() string {
	value, err := s.getString(settingcatalog.UpdateChannelKey)
	if err != nil {
		return configupdate.ChannelMain
	}
	return configupdate.NormalizeChannel(value)
}

func (s *SettingService) SetUpdateChannel(channel string) error {
	return s.setString(settingcatalog.UpdateChannelKey, configupdate.NormalizeChannel(channel))
}
