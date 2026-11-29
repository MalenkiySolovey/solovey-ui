package singboxconfig

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/sagernet/sing-box/option"
)

// RouteDefaultInterface reads the fixed native device used before auto-detection.
func RouteDefaultInterface(route map[string]json.RawMessage) (string, error) {
	var name string
	for key, raw := range route {
		if strings.EqualFold(key, "default_interface") && (key != "default_interface" || json.Unmarshal(raw, &name) != nil) {
			return "", fmt.Errorf("invalid route.%s", key)
		}
	}
	return name, nil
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
