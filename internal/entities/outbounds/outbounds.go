package outbounds

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/MalenkiySolovey/solovey-backend/storage/model"
	dbschema "github.com/MalenkiySolovey/solovey-ui/database/schema"
	entitycapabilities "github.com/MalenkiySolovey/solovey-ui/internal/entities/capabilities"
	entityidentity "github.com/MalenkiySolovey/solovey-ui/internal/entities/identity"
	"github.com/MalenkiySolovey/solovey-ui/internal/entities/jsonvalue"
	entityorder "github.com/MalenkiySolovey/solovey-ui/internal/entities/order"
	"github.com/MalenkiySolovey/solovey-ui/internal/entities/outbounds/composition"
	entityprotocol "github.com/MalenkiySolovey/solovey-ui/internal/entities/protocol"
	runtimeprojection "github.com/MalenkiySolovey/solovey-ui/internal/entities/runtimeprojection"
	"github.com/MalenkiySolovey/solovey-ui/internal/entities/saveeligibility"
	singboxapply "github.com/MalenkiySolovey/solovey-ui/internal/singbox/apply"
	"github.com/MalenkiySolovey/solovey-ui/internal/singbox/diagnostics"
	"github.com/MalenkiySolovey/solovey-ui/internal/singbox/tagrefs"
	"github.com/MalenkiySolovey/solovey-ui/util/common"
	"gorm.io/gorm"
)

type Core interface {
	IsRunning() bool
	RemoveOutbound(tag string) error
	AddOutbound(config []byte) error
}

func GetAll(db *gorm.DB) (*[]map[string]interface{}, error) {
	outbounds := []*model.Outbound{}
	err := db.Model(model.Outbound{}).Order(entityorder.Clause).Scan(&outbounds).Error
	if err != nil {
		return nil, err
	}
	var data []map[string]interface{}
	for _, outbound := range outbounds {
		var restFields map[string]json.RawMessage
		outData := map[string]interface{}{
			"id":        outbound.Id,
			"sortOrder": outbound.SortOrder,
			"type":      outbound.Type,
			"tag":       outbound.Tag,
		}
		if outbound.Options != nil {
			if err := json.Unmarshal(outbound.Options, &restFields); err != nil {
				return nil, err
			}
			for k, v := range restFields {
				if _, fixed := outData[k]; !fixed {
					outData[k] = v
				}
			}
		}
		outData[zapretBindingRevisionField] = zapretBindingRevision(*outbound, restFields[zapretOption])
		if len(managedCredentialFields(outbound.Type)) != 0 {
			if err := projectManagedCredentials(*outbound, &outData); err != nil {
				return nil, err
			}
		}
		if err := projectTransportCredentials(*outbound, &outData); err != nil {
			return nil, err
		}
		data = append(data, outData)
	}
	if err := annotateMetadata(db, data); err != nil {
		return nil, err
	}
	return &data, nil
}

func GetAllConfig(db *gorm.DB) ([]json.RawMessage, error) {
	return getAllConfig(db, false)
}

func getAllConfig(db *gorm.DB, heldRestoreValidation bool) ([]json.RawMessage, error) {
	return getAllRuntimeConfig(db, heldRestoreValidation, nil)
}

func GetAllRuntimeConfig(db *gorm.DB, admit ZapretBatchAdmitter) ([]json.RawMessage, error) {
	return getAllRuntimeConfig(db, false, admit)
}

func getAllRuntimeConfig(db *gorm.DB, heldRestoreValidation bool, admit ZapretBatchAdmitter) ([]json.RawMessage, error) {
	if err := validateTransportReferences(db); err != nil {
		return nil, err
	}
	var outboundsJSON []json.RawMessage
	var rows []*model.Outbound
	err := db.Model(model.Outbound{}).Order(entityorder.Clause).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	directTag := DirectFallbackTag(db)
	view, err := loadRuntimeOutboundView(db)
	if err != nil {
		return nil, err
	}
	var grant ZapretAdmitter
	var defaults zapretRouteDefaults
	if admit != nil {
		for _, row := range rows {
			if !view.facts[row.Tag].Available {
				if _, bound, err := zapretRequest(*row); err != nil || bound {
					return nil, fmt.Errorf("outbound %q: %w", row.Tag, ErrZapretPacketPathUnqualified)
				}
			}
		}
		grant, defaults, err = admitZapretRows(db, rows, admit)
		if err != nil {
			return nil, err
		}
	}
	failoverRejectSupportAdded := false
	for _, outbound := range rows {
		native, err := projectZapretRuntime(*outbound, heldRestoreValidation, defaults, grant)
		if err != nil {
			return nil, err
		}
		if !view.facts[outbound.Tag].Available {
			continue
		}
		if outbound.Type == FailoverType {
			configs, err := AssembleFailoverOutboundsForCore(*outbound, directTag)
			if err != nil {
				return nil, err
			}
			for _, config := range configs {
				if isFailoverRejectSupportConfig(config) {
					if failoverRejectSupportAdded {
						continue
					}
					failoverRejectSupportAdded = true
				}
				outboundsJSON = append(outboundsJSON, config)
			}
			continue
		} else {
			outboundJSON, err := view.render(db, native)
			if err != nil {
				return nil, err
			}
			outboundsJSON = append(outboundsJSON, outboundJSON)
		}
	}
	return outboundsJSON, nil
}

func ValidateStored(db *gorm.DB) error {
	if db == nil {
		return common.NewError("outbound persistence is unavailable")
	}
	if !db.Migrator().HasTable(&model.Outbound{}) {
		return nil
	}
	var rows []model.Outbound
	if err := db.Order("id").Find(&rows).Error; err != nil {
		return err
	}
	for _, row := range rows {
		if err := jsonvalue.OptionalObject("outbound options", row.Options); err != nil {
			return fmt.Errorf("stored outbound row %d: %w", row.Id, err)
		}
		if _, _, err := zapretOptions(row); err != nil {
			return fmt.Errorf("stored outbound row %d: %w", row.Id, err)
		}
		if row.Type == FailoverType {
			if err := validateFailoverGroup(db, row); err != nil {
				return fmt.Errorf("stored outbound row %d: %w", row.Id, err)
			}
		}
	}
	if _, err := composition.Build(rows); err != nil {
		return err
	}
	return tagrefs.ValidateNativeOutboundGroups(rows)
}

func Save(tx *gorm.DB, act string, data json.RawMessage) (*singboxapply.Change, error) {
	return save(tx, act, data, false)
}

// SaveForCoreLifecycle is only for the ConfigService transaction that
// retires the old Core before publishing a new binding.
func SaveForCoreLifecycle(tx *gorm.DB, act string, data json.RawMessage) (*singboxapply.Change, error) {
	return save(tx, act, data, true)
}

func save(tx *gorm.DB, act string, data json.RawMessage, coreLifecycle bool) (*singboxapply.Change, error) {
	switch act {
	case "new", "edit":
		return saveUpsert(tx, act, data, coreLifecycle)
	case "del":
		return saveDelete(tx, data, coreLifecycle)
	default:
		return nil, common.NewErrorf("unknown action: %s", act)
	}
}

func saveUpsert(tx *gorm.DB, action string, data json.RawMessage, coreLifecycle bool) (*singboxapply.Change, error) {
	outbound, expectedBindingRevision, err := decodeSaveOutbound(data)
	if err != nil {
		return nil, err
	}
	if _, _, err := zapretOptions(outbound); err != nil {
		return nil, err
	}
	if err := saveeligibility.Validate(tx, action, outbound.Id, &model.Outbound{}, "outbounds", outbound.Type); err != nil {
		return nil, err
	}
	previous, err := previousOutbound(tx, outbound.Id)
	if err != nil {
		return nil, err
	}
	if action == "edit" && expectedBindingRevision != "" {
		if err := checkZapretBindingRevision(previous, expectedBindingRevision); err != nil {
			return nil, err
		}
	}
	if fact := entitycapabilities.ResolveResource("outbounds", outbound.Type, outbound.Options); !fact.Available {
		return nil, &saveeligibility.Rejection{Capability: fact}
	}
	if err := entityidentity.ValidateTypeTag(outbound.Type, outbound.Tag); err != nil {
		return nil, err
	}
	if _, _, err := PrepareOptionsUpgrade(outbound.Type, "outbound.options", outbound.Options); err != nil {
		return nil, err
	}
	if err := entityidentity.EnsureOutboundTagAvailable(tx, outbound.Tag, outbound.Id, 0); err != nil {
		return nil, err
	}
	if len(managedCredentialFields(outbound.Type)) != 0 {
		if err := prepareManagedCredentials(tx, &outbound); err != nil {
			return nil, err
		}
	}
	if err := prepareTransportCredentials(tx, &outbound); err != nil {
		return nil, err
	}
	legacy, err := dbschema.LegacyProjection(tx)
	if err != nil {
		return nil, err
	}
	if outbound.Type == "hysteria2" && action == "new" && legacy {
		var fields map[string]json.RawMessage
		if json.Unmarshal(outbound.Options, &fields) == nil && fields != nil {
			if _, explicit := fields["disable_chrome_parrot"]; !explicit {
				fields["disable_chrome_parrot"] = json.RawMessage("false")
				outbound.Options, _ = json.Marshal(fields)
			}
		}
	}
	prepared := entityprotocol.Projection{Candidate: outbound.Options}
	if outbound.Type != "hysteria2" || legacy {
		prepared, err = entityprotocol.PrepareUpgrade(outbound.Type, "outbound", "outbound.options", outbound.Options)
	}
	if err != nil {
		return nil, err
	}
	outbound.Options = prepared.Candidate
	nativeOptions, err := zapretNativeValidationOptions(outbound)
	if err != nil {
		return nil, err
	}
	if err := diagnostics.FirstError(entityprotocol.StoredOutboundFindings(outbound.Type, "outbound.options", nativeOptions)); err != nil {
		return nil, err
	}
	if err := validateNativeGroupCandidate(tx, outbound); err != nil {
		return nil, err
	}
	if outbound.Type == FailoverType {
		if err := validateFailoverGroup(tx, outbound); err != nil {
			return nil, err
		}
	}
	if err := requireExplicitZapretChange(previous, outbound); err != nil {
		return nil, err
	}
	bindingChange, err := zapretLifecycleChange(coreLifecycle, previous, outbound)
	if err != nil {
		return nil, err
	}
	oldTag := previous.Tag
	renamed := oldTag != "" && oldTag != outbound.Tag
	if renamed {
		refs, err := tagrefs.Outbound(tx, oldTag, outbound.Id, 0)
		if err != nil {
			return nil, err
		}
		if len(refs) > 0 {
			return nil, tagrefs.FormatError("outbound", oldTag, refs)
		}
	}

	outbound.SortOrder, err = entityorder.ForSave(tx, &model.Outbound{}, outbound.Id)
	if err != nil {
		return nil, err
	}
	if err := tx.Save(&outbound).Error; err != nil {
		return nil, err
	}
	if err := validateTransportReferences(tx); err != nil {
		return nil, err
	}
	if bindingChange != nil {
		return bindingChange, nil
	}
	if outbound.Type == FailoverType || composition.IsGroup(outbound.Type) || composition.IsLimiter(outbound.Type) {
		return &singboxapply.Change{
			NeedsRestart:  true,
			RestartReason: fmt.Sprintf("outbound group %q captures its selected members", outbound.Tag),
		}, nil
	}

	refs, err := tagrefs.Outbound(tx, outbound.Tag, outbound.Id, 0)
	if err != nil {
		return nil, err
	}
	if eager := tagrefs.Eager(refs); len(eager) > 0 {
		return &singboxapply.Change{
			NeedsRestart:  true,
			RestartReason: fmt.Sprintf("outbound %q is captured at construction by %s", outbound.Tag, eager[0].Locator),
		}, nil
	}
	change := &singboxapply.Change{ReloadIDs: []uint{outbound.Id}}
	if renamed {
		change.RemoveTags = []string{oldTag}
	}
	return change, nil
}

func previousOutbound(tx *gorm.DB, id uint) (model.Outbound, error) {
	var previous model.Outbound
	if id == 0 {
		return previous, nil
	}
	err := tx.Select("id", "tag", "type", "options").Where("id = ?", id).Find(&previous).Error
	return previous, err
}

func saveDelete(tx *gorm.DB, data json.RawMessage, coreLifecycle bool) (*singboxapply.Change, error) {
	var tag string
	if err := json.Unmarshal(data, &tag); err != nil {
		return nil, err
	}
	if err := entityidentity.ValidateTag(tag); err != nil {
		return nil, err
	}
	ownID, err := IDByTag(tx, tag)
	if err != nil {
		return nil, err
	}
	refs, err := tagrefs.Outbound(tx, tag, ownID, 0)
	if err != nil {
		return nil, err
	}
	if len(refs) > 0 {
		return nil, tagrefs.FormatError("outbound", tag, refs)
	}
	previous, err := previousOutbound(tx, ownID)
	if err != nil {
		return nil, err
	}
	bindingChange, err := zapretLifecycleChange(coreLifecycle, previous)
	if err != nil {
		return nil, err
	}
	if err := runDeleteHooks(tx, tag); err != nil {
		return nil, err
	}
	if err := tx.Where("tag = ?", tag).Delete(model.Outbound{}).Error; err != nil {
		return nil, err
	}
	if bindingChange != nil {
		return bindingChange, nil
	}
	return &singboxapply.Change{RemoveTags: []string{tag}}, nil
}

func IDByTag(tx *gorm.DB, tag string) (uint, error) {
	var id uint
	err := tx.Model(model.Outbound{}).Select("id").Where("tag = ?", tag).Scan(&id).Error
	return id, err
}

func Restart(tx *gorm.DB, ids []uint, core Core) error {
	if core == nil || !core.IsRunning() {
		return nil
	}
	if _, err := runtimeprojection.ValidateReferences(tx, nil); err != nil {
		return err
	}
	view, err := loadRuntimeOutboundView(tx)
	if err != nil {
		return err
	}
	var rows []*model.Outbound
	if err := tx.Model(model.Outbound{}).Where("id IN ?", ids).Find(&rows).Error; err != nil {
		return err
	}
	type prepared struct {
		tag     string
		configs []json.RawMessage
	}
	ready := []prepared{}
	// Complete capability/serialization preflight for the whole batch before
	// the first removal. Unavailable historical rows do not mutate live state.
	for _, row := range rows {
		native, err := projectZapretOutbound(*row)
		if err != nil {
			return err
		}
		if !view.facts[row.Tag].Available {
			continue
		}

		var configs []json.RawMessage
		if row.Type == FailoverType {
			var err error
			configs, err = AssembleFailoverOutboundsForCore(*row, DirectFallbackTag(tx))
			if err != nil {
				return err
			}
		} else {
			config, err := view.render(tx, native)
			if err != nil {
				return err
			}
			configs = []json.RawMessage{config}
		}
		ready = append(ready, prepared{row.Tag, configs})
	}
	rejectAdded := false
	for _, row := range ready {
		if err := core.RemoveOutbound(row.tag); err != nil && err != os.ErrInvalid {
			return err
		}

		for _, config := range row.configs {
			if isFailoverRejectSupportConfig(config) {
				if rejectAdded {
					continue
				}
				rejectAdded = true
			}
			if err := core.AddOutbound(config); err != nil {
				return err
			}
		}
	}
	return nil
}

func RemoveFromCore(tags []string, core Core) error {
	if core == nil || !core.IsRunning() {
		return nil
	}
	for _, tag := range tags {
		if err := core.RemoveOutbound(tag); err != nil && err != os.ErrInvalid {
			return err
		}
	}
	return nil
}
