package singboxconfig

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/sagernet/sing-box/option"
)

// RouteInterfaceDefaults reads the native interface settings used by the dialer.
func RouteInterfaceDefaults(route map[string]json.RawMessage) (name string, autoDetect bool, err error) {
	for key, raw := range route {
		switch strings.ToLower(key) {
		case "default_interface":
			if key != "default_interface" || json.Unmarshal(raw, &name) != nil {
				return "", false, fmt.Errorf("invalid route.%s", key)
			}
		case "auto_detect_interface":
			if key != "auto_detect_interface" || json.Unmarshal(raw, &autoDetect) != nil {
				return "", false, fmt.Errorf("invalid route.%s", key)
			}
		}
	}
	return name, autoDetect, nil
}

// RouteDefaultMark decodes the pinned Core's numeric and string formats.
func RouteDefaultMark(route map[string]json.RawMessage) (uint32, error) {
	var mark option.FwMark
	for key, raw := range route {
		if strings.EqualFold(key, "default_mark") && (key != "default_mark" || json.Unmarshal(raw, &mark) != nil) {
			return 0, fmt.Errorf("invalid route.%s", key)
		}
	}
	return uint32(mark), nil
}
