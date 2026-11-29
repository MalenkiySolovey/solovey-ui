package singboxconfig

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/sagernet/sing-box/option"
)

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
