package outbounds

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strings"

	"github.com/MalenkiySolovey/solovey-backend/storage/model"
	hostoutbounds "github.com/MalenkiySolovey/solovey-host/outbounds"
	"github.com/MalenkiySolovey/solovey-ui/internal/entities/jsonvalue"
	singboxapply "github.com/MalenkiySolovey/solovey-ui/internal/singbox/apply"
	singboxconfig "github.com/MalenkiySolovey/solovey-ui/internal/singbox/config"
	"github.com/MalenkiySolovey/solovey-ui/internal/zapretactivation"
	"github.com/MalenkiySolovey/solovey-ui/network/planner"
	"github.com/sagernet/sing-box/option"
	"gorm.io/gorm"
)

const zapretOption = "zapret"
const zapretBindingRevisionField = "zapretBindingRevision"

var (
	ErrZapretPacketPathUnqualified   = errors.New("ZAPRET_PACKET_PATH_UNQUALIFIED: a ready installed Zapret profile is required for this outbound")
	errZapretBindingInvalid          = errors.New("ZAPRET_BINDING_INVALID: expected an outbound strategy binding")
	errZapretChangeRequired          = errors.New("ZAPRET_BINDING_EDIT_REQUIRED: include the binding explicitly when editing the outbound")
	errZapretBindingRevisionConflict = errors.New("ZAPRET_BINDING_REVISION_CONFLICT: Zapret binding changed. Refresh Outbounds and reopen the editor before saving.")
)

func zapretBindingRevision(row model.Outbound, raw json.RawMessage) string {
	// This precondition covers attachment intent, not unrelated protocol edits or credentials.
	return fmt.Sprintf("%x", sha256.Sum256(fmt.Appendf(nil, "%d\n%q\n%q\n%s", row.Id, row.Tag, row.Type, raw)))
}

func checkZapretBindingRevision(row model.Outbound, expected string) error {
	var fields map[string]json.RawMessage
	if len(row.Options) != 0 {
		if err := json.Unmarshal(row.Options, &fields); err != nil {
			return err
		}
	}
	if zapretBindingRevision(row, fields[zapretOption]) != expected {
		return errZapretBindingRevisionConflict
	}
	return nil
}

// zapretOptions reads the attachment retained in the Outbound's desired options.
// It never needs the optional component, including when validating a backup.
func zapretOptions(row model.Outbound) (map[string]json.RawMessage, *hostoutbounds.ZapretBinding, error) {
	if len(row.Options) == 0 {
		return nil, nil, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(row.Options, &fields); err != nil {
		return nil, nil, err
	}
	for key := range fields {
		if strings.EqualFold(key, "protect_path") {
			return nil, nil, errors.New("protect_path is reserved for installed Core socket admission")
		}
	}
	raw, present := fields[zapretOption]
	if !present {
		return nil, nil, nil
	}
	for key := range fields {
		if key != "detour" && strings.EqualFold(key, "detour") {
			return nil, nil, errZapretBindingInvalid
		}
	}
	if len(raw) > 1024 || jsonvalue.StrictObject(row.Options) != nil {
		return nil, nil, errZapretBindingInvalid
	}
	var keys map[string]json.RawMessage
	if json.Unmarshal(raw, &keys) != nil || keys == nil {
		return nil, nil, errZapretBindingInvalid
	}
	for key := range keys {
		if key != "outboundRef" && key != "enabled" && key != "strategyRef" {
			return nil, nil, errZapretBindingInvalid
		}
	}
	var binding hostoutbounds.ZapretBinding
	var enabled *bool
	var detour string
	if json.Unmarshal(raw, &binding) != nil || json.Unmarshal(keys["enabled"], &enabled) != nil || enabled == nil ||
		(fields["detour"] != nil && json.Unmarshal(fields["detour"], &detour) != nil) {
		return nil, nil, errZapretBindingInvalid
	}
	if err := binding.Validate(row.Tag, row.Type, detour); err != nil {
		return nil, nil, err
	}
	return fields, &binding, nil
}

// Native schema validation excludes the validated, Product-owned attachment.
// The caller retains the complete options for persistence and lifecycle checks.
func zapretNativeValidationOptions(row model.Outbound) (json.RawMessage, error) {
	fields, binding, err := zapretOptions(row)
	if err != nil || binding == nil {
		return row.Options, err
	}
	delete(fields, zapretOption)
	return json.Marshal(fields)
}

func requireExplicitZapretChange(previous, candidate model.Outbound) error {
	_, binding, err := zapretOptions(previous)
	if err != nil || binding == nil {
		return err
	}
	_, incoming, err := zapretOptions(candidate)
	if err != nil {
		return err
	}
	if incoming == nil {
		return errZapretChangeRequired
	}
	return nil
}

func zapretLifecycleChange(allowed bool, rows ...model.Outbound) (*singboxapply.Change, error) {
	for _, row := range rows {
		_, binding, err := zapretOptions(row)
		if err != nil {
			return nil, err
		}
		if binding != nil && binding.Enabled {
			if !allowed {
				return nil, ErrZapretPacketPathUnqualified
			}
			return &singboxapply.Change{NeedsRestart: true, QuiesceCore: true, RestartReason: "Zapret binding changed"}, nil
		}
	}
	return nil, nil
}

// CheckZapretStartup validates desired intent without reserving a broker
// generation. It is also used by the component disable dependency check.
func CheckZapretStartup(db *gorm.DB, ready bool) (bool, error) {
	if !db.Migrator().HasTable(&model.Outbound{}) {
		return false, nil
	}
	var rows []model.Outbound
	if err := db.Find(&rows).Error; err != nil {
		return false, err
	}
	found := false
	for _, row := range rows {
		fields, binding, err := zapretOptions(row)
		if err != nil {
			return false, err
		}
		if binding == nil || !binding.Enabled {
			continue
		}
		if !ready || row.RemoteMissing {
			return false, fmt.Errorf("outbound %q: %w", binding.OutboundRef, ErrZapretPacketPathUnqualified)
		}
		if _, err := zapretDialBinding(fields, zapretRouteDefaults{}); err != nil {
			return false, fmt.Errorf("outbound %q: %w", binding.OutboundRef, err)
		}
		if _, err := zapretOuterSocket(row); err != nil {
			return false, fmt.Errorf("outbound %q: %w", binding.OutboundRef, err)
		}
		found = true
	}
	return found, nil
}

func zapretDialBinding(fields map[string]json.RawMessage, defaults zapretRouteDefaults) (zapretactivation.DialBinding, error) {
	var dial zapretactivation.DialBinding
	useDefaultInterface := true
	for key, raw := range fields {
		field := strings.ToLower(key)
		switch field {
		case "protect_path":
			return dial, fmt.Errorf("%w: protect_path is reserved for installed Core socket admission", ErrZapretPacketPathUnqualified)
		case "routing_mark":
			var mark option.FwMark
			if key != field || json.Unmarshal(raw, &mark) != nil {
				return dial, fmt.Errorf("%w: invalid Dial field %s", ErrZapretPacketPathUnqualified, field)
			}
			if bits := uint32(mark) &^ planner.ZapretRoutingMarkMask; bits != 0 {
				return dial, fmt.Errorf("%w: routing_mark overlaps Zapret socket or packet mark bits 0x%x", ErrZapretPacketPathUnqualified, bits)
			}
			dial.RoutingMark = uint32(mark)
		case "netns":
			var namespace *string
			if key != field || json.Unmarshal(raw, &namespace) != nil || namespace == nil {
				return dial, fmt.Errorf("%w: invalid Dial field %s", ErrZapretPacketPathUnqualified, field)
			}
			if *namespace != "" {
				return dial, fmt.Errorf("%w: netns selects a namespace outside this broker's packet admission", ErrZapretPacketPathUnqualified)
			}
		case "bind_interface", "inet4_bind_address", "inet6_bind_address":
			var entered *string
			if key != field || json.Unmarshal(raw, &entered) != nil {
				return dial, fmt.Errorf("%w: invalid Dial field %s", ErrZapretPacketPathUnqualified, field)
			}
			if entered == nil {
				continue // The native option is unset; preserve the original JSON.
			}
			if field == "bind_interface" {
				dial.Interface = *entered
				continue
			}
			// A native source option suppresses the provider's default device
			// even when the entered address is unspecified.
			useDefaultInterface = false
			addr, err := netip.ParseAddr(*entered)
			if err != nil || field == "inet4_bind_address" && !addr.Is4() ||
				field == "inet6_bind_address" && (!addr.Is6() || addr.Is4In6() || addr.Zone() != "") {
				return dial, fmt.Errorf("%w: invalid Dial field %s", ErrZapretPacketPathUnqualified, field)
			}
			if !addr.IsUnspecified() {
				if addr.Is4() {
					dial.IPv4 = addr
				} else {
					dial.IPv6 = addr
				}
			}
		}
	}
	if dial.Interface == "" && useDefaultInterface {
		dial.Interface = defaults.bindInterface
		dial.AutoDetectInterface = dial.Interface == "" && defaults.autoDetectInterface
	}
	if !dial.Valid() {
		return dial, fmt.Errorf("%w: use a valid Linux interface and unicast source addresses", ErrZapretPacketPathUnqualified)
	}
	return dial, nil
}

// projectZapretOutbound is used outside authorized Core startup. Returning an
// error for ON is intentional: omitting A or passing its unmarked Direct to
// sing-box could select a different outbound and silently change user intent.
func projectZapretOutbound(row model.Outbound) (model.Outbound, error) {
	return projectZapretOptions(row, false)
}

func projectZapretOptions(row model.Outbound, heldRestoreValidation bool) (model.Outbound, error) {
	return projectZapretRuntime(row, heldRestoreValidation, zapretRouteDefaults{}, nil)
}

// The installed broker admits the complete set in one operation. Projection
// reads the resulting grants; offline and hot reload do not receive them.
type ZapretBatchAdmitter func(zapretactivation.Validation) ([]zapretactivation.Grant, error)

type ZapretAdmitter func(zapretactivation.Request) (zapretactivation.Grant, error)

func zapretRequest(row model.Outbound) (zapretactivation.Request, bool, error) {
	fields, binding, err := zapretOptions(row)
	if err != nil || binding == nil || !binding.Enabled {
		return zapretactivation.Request{}, false, err
	}
	request, err := zapretBoundRequest(row, fields, binding, zapretRouteDefaults{})
	return request, err == nil, err
}

type zapretRouteDefaults struct {
	mark                uint32
	bindInterface       string
	autoDetectInterface bool
}

func zapretBoundRequest(row model.Outbound, fields map[string]json.RawMessage, binding *hostoutbounds.ZapretBinding, defaults zapretRouteDefaults) (zapretactivation.Request, error) {
	if row.RemoteMissing {
		return zapretactivation.Request{}, fmt.Errorf("outbound %q: %w", binding.OutboundRef, ErrZapretPacketPathUnqualified)
	}
	dial, err := zapretDialBinding(fields, defaults)
	if err != nil {
		return zapretactivation.Request{}, fmt.Errorf("outbound %q: %w", binding.OutboundRef, err)
	}
	if dial.RoutingMark == 0 {
		dial.RoutingMark = defaults.mark
	}
	serialized, err := json.Marshal(row)
	if err != nil {
		return zapretactivation.Request{}, err
	}
	outer, err := zapretOuterSocket(row)
	if err != nil {
		return zapretactivation.Request{}, fmt.Errorf("outbound %q: %w", binding.OutboundRef, err)
	}
	return zapretactivation.Request{OutboundRef: binding.OutboundRef, OutboundRevision: fmt.Sprintf("%x", sha256.Sum256(serialized)),
		StrategyRef: binding.StrategyRef, Dial: dial, Outer: outer}, nil
}

func ZapretRequests(db *gorm.DB) ([]zapretactivation.Request, error) {
	var rows []*model.Outbound
	if err := db.Order("id").Find(&rows).Error; err != nil {
		return nil, err
	}
	requests, _, err := zapretRequests(db, rows)
	return requests, err
}

func zapretRequests(db *gorm.DB, rows []*model.Outbound) ([]zapretactivation.Request, zapretRouteDefaults, error) {
	var requests []zapretactivation.Request
	var defaults zapretRouteDefaults
	for _, row := range rows {
		fields, binding, err := zapretOptions(*row)
		if err != nil {
			return nil, defaults, err
		}
		if binding == nil || !binding.Enabled {
			continue
		}
		if len(requests) == 0 {
			defaults, err = readZapretRouteDefaults(db)
			if err != nil {
				return nil, defaults, err
			}
		}
		request, err := zapretBoundRequest(*row, fields, binding, defaults)
		if err != nil {
			return nil, defaults, err
		}
		requests = append(requests, request)
	}
	return requests, defaults, nil
}

func readZapretRouteDefaults(db *gorm.DB) (zapretRouteDefaults, error) {
	var defaults zapretRouteDefaults
	var base model.Setting
	if err := db.Where("key = ?", "config").Limit(1).Find(&base).Error; err != nil {
		return defaults, err
	}
	if base.Key == "" {
		base.Value = singboxconfig.DefaultBaseConfig
	}
	var config struct {
		Route map[string]json.RawMessage
	}
	if err := json.Unmarshal([]byte(base.Value), &config); err != nil {
		return defaults, err
	}
	mark, err := singboxconfig.RouteDefaultMark(config.Route)
	if err != nil {
		return defaults, fmt.Errorf("%w: %w", ErrZapretPacketPathUnqualified, err)
	}
	if bits := mark &^ planner.ZapretRoutingMarkMask; bits != 0 {
		return defaults, fmt.Errorf("%w: route.default_mark overlaps Zapret bits 0x%x", ErrZapretPacketPathUnqualified, bits)
	}
	name, autoDetect, err := singboxconfig.RouteInterfaceDefaults(config.Route)
	if err != nil {
		return defaults, fmt.Errorf("%w: %w", ErrZapretPacketPathUnqualified, err)
	}
	return zapretRouteDefaults{mark: mark, bindInterface: name, autoDetectInterface: autoDetect}, nil
}

func admitZapretRows(db *gorm.DB, rows []*model.Outbound, admit ZapretBatchAdmitter) (ZapretAdmitter, zapretRouteDefaults, error) {
	requests, defaults, err := zapretRequests(db, rows)
	if err != nil || len(requests) == 0 {
		return nil, defaults, err
	}
	input, err := ZapretValidation(db, requests)
	if err != nil {
		return nil, defaults, err
	}
	grants, err := admit(input)
	if err != nil {
		refs := make([]string, len(requests))
		for i, request := range requests {
			refs[i] = fmt.Sprintf("outbound %q", request.OutboundRef)
		}
		return nil, defaults, fmt.Errorf("%s: %w", strings.Join(refs, ", "), err)
	}
	if len(grants) != len(requests) {
		return nil, defaults, ErrZapretPacketPathUnqualified
	}
	byRef := make(map[string]zapretactivation.Grant, len(requests))
	generations := make(map[string]bool, len(grants))
	for i, grant := range grants {
		if _, ok := grant.ProtectPath(requests[i]); !ok || generations[grant.Generation] {
			return nil, defaults, ErrZapretPacketPathUnqualified
		}
		if raw := input.Definitions[requests[i].StrategyRef]; raw != nil {
			var definition struct{ Revision string }
			if json.Unmarshal(raw, &definition) != nil || definition.Revision != grant.StrategyRevision {
				return nil, defaults, ErrZapretPacketPathUnqualified
			}
		}
		generations[grant.Generation] = true
		if _, exists := byRef[grant.OutboundRef]; exists {
			return nil, defaults, ErrZapretPacketPathUnqualified
		}
		byRef[grant.OutboundRef] = grant
	}
	return func(request zapretactivation.Request) (zapretactivation.Grant, error) {
		grant := byRef[request.OutboundRef]
		if _, ok := grant.ProtectPath(request); !ok {
			return zapretactivation.Grant{}, ErrZapretPacketPathUnqualified
		}
		return grant, nil
	}, defaults, nil
}

func projectZapretRuntime(row model.Outbound, heldRestoreValidation bool, defaults zapretRouteDefaults, admit ZapretAdmitter) (model.Outbound, error) {
	fields, binding, err := zapretOptions(row)
	if err != nil || binding == nil {
		return row, err
	}
	if binding.Enabled && !heldRestoreValidation {
		fail := func(cause error) (model.Outbound, error) {
			return model.Outbound{}, fmt.Errorf("outbound %q: %w", binding.OutboundRef, cause)
		}
		// Only a fresh socket in the normal namespace can enter the broker.
		if admit == nil {
			return fail(ErrZapretPacketPathUnqualified)
		}
		request, err := zapretBoundRequest(row, fields, binding, defaults)
		if err != nil {
			return model.Outbound{}, err
		}
		grant, err := admit(request)
		if err != nil {
			return fail(err)
		}
		path, ok := grant.ProtectPath(request)
		if !ok {
			return fail(ErrZapretPacketPathUnqualified)
		}
		fields["protect_path"], _ = json.Marshal(path)
		if request.Dial.RoutingMark != 0 {
			// The exact grant carries this value. Let the broker set it with
			// the generation mark on the same unconnected descriptor.
			delete(fields, "routing_mark")
		}
	}
	delete(fields, zapretOption)
	row.Options, err = json.Marshal(fields)
	return row, err
}
