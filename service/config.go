package service

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/MalenkiySolovey/solovey-backend/realtime"
	dbsqlite "github.com/MalenkiySolovey/solovey-backend/storage/sqlite"
	corebox "github.com/MalenkiySolovey/solovey-ui/core/box"
	"github.com/MalenkiySolovey/solovey-ui/core/inboundidentity"
	coreruntime "github.com/MalenkiySolovey/solovey-ui/core/runtime"
	"github.com/MalenkiySolovey/solovey-ui/internal/entities/inbounds/sessionidentity"
	"github.com/MalenkiySolovey/solovey-ui/internal/entities/outbounds"
	runtimeprojection "github.com/MalenkiySolovey/solovey-ui/internal/entities/runtimeprojection"
	singboxapply "github.com/MalenkiySolovey/solovey-ui/internal/singbox/apply"
	"github.com/MalenkiySolovey/solovey-ui/internal/singbox/assembly"
	logger "github.com/MalenkiySolovey/solovey-ui/logger"
	"github.com/MalenkiySolovey/solovey-ui/service/coreinboundcontrol"
	"github.com/MalenkiySolovey/solovey-ui/util/common"
	"github.com/MalenkiySolovey/solovey-ui/util/redact"
	"gorm.io/gorm"
)

type ConfigService struct {
	ClientService
	TlsService
	SettingService
	InboundService
	OutboundService
	ServicesService
	EndpointService
	Runtime              *Runtime
	coreObjectApplier    singboxapply.ObjectApplier
	coreLifecycle        configCoreLifecycle
	coreInboundControlMu sync.Mutex
	coreInboundControl   *coreinboundcontrol.Service
	coreInboundControlDB *gorm.DB
}

type SingBoxConfig struct {
	Log          json.RawMessage   `json:"log"`
	Dns          json.RawMessage   `json:"dns"`
	Ntp          json.RawMessage   `json:"ntp"`
	Inbounds     []json.RawMessage `json:"inbounds"`
	Outbounds    []json.RawMessage `json:"outbounds"`
	Services     []json.RawMessage `json:"services"`
	Endpoints    []json.RawMessage `json:"endpoints"`
	Route        json.RawMessage   `json:"route"`
	Experimental json.RawMessage   `json:"experimental"`
}

func NewConfigServiceWithRuntime(runtime *Runtime) *ConfigService {
	runtime = runtimeOrDefault(runtime)
	return &ConfigService{
		ClientService:   ClientService{Runtime: runtime},
		TlsService:      TlsService{Runtime: runtime, InboundService: InboundService{Runtime: runtime, ClientService: ClientService{Runtime: runtime}}, ServicesService: ServicesService{Runtime: runtime}},
		SettingService:  SettingService{},
		InboundService:  InboundService{Runtime: runtime, ClientService: ClientService{Runtime: runtime}},
		OutboundService: OutboundService{Runtime: runtime},
		ServicesService: ServicesService{Runtime: runtime},
		EndpointService: EndpointService{Runtime: runtime},
		Runtime:         runtime,
	}
}

func (s *ConfigService) GetConfig(data string) (*[]byte, error) {
	rawConfig, err := s.singBoxConfigBuilder().Build(data)
	if err != nil {
		return nil, err
	}
	return &rawConfig, nil
}

// Render and bind from one SQLite view. Only stable IDs and authenticated
// principals enter Box; credentials remain in the existing desired-state owner.
func (s *ConfigService) coreCandidate() ([]byte, []inboundidentity.Binding, error) {
	return s.coreCandidateContext(context.Background())
}

func (s *ConfigService) coreCandidateContext(ctx context.Context) ([]byte, []inboundidentity.Binding, error) {
	return s.buildCoreCandidate(ctx, nil)
}

func (s *ConfigService) buildCoreCandidate(ctx context.Context, admit outbounds.ZapretBatchAdmitter) ([]byte, []inboundidentity.Binding, error) {
	db := configDatabase()
	if db == nil {
		return nil, nil, errors.New("configuration database is not initialized")
	}
	var config []byte
	var bindings []inboundidentity.Binding
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := dbsqlite.ReserveWrite(tx); err != nil {
			return err
		}
		var err error
		config, err = assembly.BuildCoreStartupFromDB(tx, admit)
		if err != nil {
			return err
		}
		bindings, err = sessionidentity.Capture(tx, config)
		return err
	})
	return config, bindings, err
}

func (s *ConfigService) singBoxConfigBuilder() SingBoxConfigBuilder {
	if s == nil {
		return NewSingBoxConfigBuilder(DefaultRuntime())
	}
	return SingBoxConfigBuilder{
		SettingService:  s.SettingService,
		InboundService:  s.InboundService,
		OutboundService: s.OutboundService,
		ServicesService: s.ServicesService,
		EndpointService: s.EndpointService,
	}
}

// startCore starts sing-box. When force is true, the cool-down between failed
// starts is bypassed, which is required for user-initiated restarts so the API
// reflects the real start status instead of silently succeeding.
func (s *ConfigService) startCore(force bool) error {
	manager := s.runtime().restart()
	if manager == nil {
		return common.NewError("restart manager not initialized")
	}
	return manager.Run(func() error {
		return s.startCoreLocked(force)
	})
}

func (s *ConfigService) startCoreLocked(force bool) error {
	return s.startCoreLockedContext(context.Background(), force)
}

func (s *ConfigService) startCoreLockedContext(ctx context.Context, force bool) error {
	return s.startCoreWithZapretBrokerLocked(ctx, force, s.runtime().zapretComponentStarted, invokePanelZapret)
}

func (s *ConfigService) startCoreWithZapretBrokerLocked(ctx context.Context, force bool, zapretReady func() bool, invoke zapretBrokerCall) error {
	coreInstance := s.coreInstance()
	if coreInstance == nil {
		return common.NewError("core not initialized")
	}
	if held, err := s.maintenanceHeldLockedContext(ctx); err != nil || held {
		return err
	}
	if coreInstance.IsRunning() {
		return nil
	}
	runtime := s.runtime()
	if !force && runtime.startCooldownActive() {
		logger.Info("start core cooldown ", runtime.coreStartCooldownDuration()/time.Second, " seconds")
		return nil
	}

	if err := runtime.retireZapretBatchWith(invoke); err != nil {
		runtime.markCoreStartFailed()
		return err
	}
	logger.Info("starting core")
	var admitted string
	defer func() {
		if admitted != "" {
			runtime.zapretBatch = admitted
			if err := runtime.retireZapretBatchWith(invoke); err != nil {
				logger.Warning(err)
			}
		}
	}()
	var device *corebox.PreparedTUN
	var marks corebox.PreparedRoutingMarks
	rawConfig, bindings, err := s.buildCoreCandidate(ctx, installedZapretAdmitter(ctx, zapretReady, invoke, &admitted, &device, &marks))
	if err != nil {
		if ctx.Err() == nil {
			runtime.markCoreStartFailed()
		}
		return err
	}
	err = coreInstance.StartPrepared(rawConfig, bindings, device, marks)
	if err != nil {
		runtime.markCoreStartFailed()
		logger.Error("start sing-box err:", err.Error())
		return err
	}
	runtime.zapretBatch, admitted = admitted, ""
	runtime.markCoreStartSucceeded()
	logger.Info("sing-box started")
	realtime.Publish(realtime.TopicCoreState, map[string]any{"state": "running"})
	return nil
}

// StartCore is the cron-friendly variant: it respects the cooldown so a
// failing core does not get hammered every 5 seconds.
func (s *ConfigService) StartCore() error {
	return s.startCore(false)
}

// RestartCore is invoked from user actions; it bypasses the cooldown so the
// caller observes the true start status. It waits for in-flight core operations
// instead of silently skipping the restart.
func (s *ConfigService) RestartCore() error {
	manager := s.runtime().restart()
	if manager == nil {
		return common.NewError("restart manager not initialized")
	}
	return manager.RunBlocking(s.restartCoreLocked)
}

func (s *ConfigService) restartCoreLocked() error {
	if s.coreInstance() == nil {
		return common.NewError("core not initialized")
	}
	if held, err := s.maintenanceHeldLocked(); err != nil || held {
		return err
	}
	// Reject an unavailable dependency before stopping the currently running core.
	db := configDatabase()
	if db == nil {
		return errors.New("configuration database is not initialized")
	}
	if err := assembly.ValidateCoreRestartFromDB(db, s.runtime().zapretComponentStarted()); err != nil {
		return err
	}
	if bound, err := outbounds.CheckZapretStartup(db, true); err != nil {
		return err
	} else if bound {
		if err := validateInstalledZapret(db); err != nil {
			return err
		}
	}
	if err := s.stopCoreLocked(); err != nil {
		return err
	}
	return s.startCoreLocked(true)
}

func (s *ConfigService) StopCore() error {
	manager := s.runtime().restart()
	if manager == nil {
		return common.NewError("restart manager not initialized")
	}
	return manager.RunBlocking(s.stopCoreLocked)
}

func (s *ConfigService) stopCoreLocked() error {
	coreInstance := s.coreInstance()
	if coreInstance == nil {
		return common.NewError("core not initialized")
	}
	stopErr := coreInstance.Stop()
	retireErr := s.runtime().retireZapretBatch()
	logger.Info("sing-box stopped")
	realtime.Publish(realtime.TopicCoreState, map[string]any{"state": "stopped"})
	return errors.Join(stopErr, retireErr)
}

func (s *ConfigService) IsCoreRunning() bool {
	coreInstance := s.coreInstance()
	return coreInstance != nil && coreInstance.IsRunning()
}

func (s *ConfigService) CheckOutbound(tag string, link string) coreruntime.CheckOutboundResult {
	return s.CheckOutboundWithContext(context.Background(), tag, link)
}

func (s *ConfigService) CheckOutboundWithContext(ctx context.Context, tag string, link string) coreruntime.CheckOutboundResult {
	return s.CheckOutboundWithSource(ctx, tag, link, coreruntime.ProbeSourceManual)
}

func (s *ConfigService) CheckOutboundWithSource(ctx context.Context, tag string, link string, source coreruntime.ProbeSource) coreruntime.CheckOutboundResult {
	if tag == "" {
		return coreruntime.CheckOutboundResult{Error: coreruntime.CheckOutboundErrorInvalidRequest}
	}
	coreInstance := s.coreInstance()
	if coreInstance == nil || !coreInstance.IsRunning() {
		return coreruntime.CheckOutboundResult{Error: coreruntime.CheckOutboundErrorCoreUnavailable}
	}
	return coreInstance.CheckOutboundWithSource(ctx, tag, link, source)
}

func (s *ConfigService) Save(obj string, act string, data json.RawMessage, initUsers string, loginUser string, hostname string) (objs []string, err error) {
	if obj != "outbounds" {
		return s.save(obj, act, data, initUsers, loginUser, hostname, false)
	}
	manager := s.runtime().restart()
	if manager == nil {
		return nil, errors.New("outbound configuration lifecycle is unavailable")
	}
	returnObjs := []string(nil)
	err = manager.RunBlocking(func() error {
		var saveErr error
		returnObjs, saveErr = s.save(obj, act, data, initUsers, loginUser, hostname, true)
		return saveErr
	})
	return returnObjs, err
}

func (s *ConfigService) save(obj string, act string, data json.RawMessage, initUsers string, loginUser string, hostname string, coreLocked bool) (objs []string, err error) {
	return s.saveWithMutation(obj, act, data, loginUser, coreLocked, func(tx *gorm.DB, plan *configSavePlan) error {
		return s.applyConfigSaveMutation(tx, plan, obj, act, data, initUsers, hostname)
	})
}

func (s *ConfigService) saveWithMutation(obj, act string, data json.RawMessage, loginUser string, coreLocked bool,
	mutate func(*gorm.DB, *configSavePlan) error,
) (objs []string, err error) {
	plan := newConfigSavePlan(obj)
	afterCommitEffects, err := s.prepareConfigSaveObserverEffects(obj, data, loginUser)
	if err != nil {
		return nil, err
	}
	componentSettingsChanged, err := componentEnabledSettingsTouched(obj, data)
	if err != nil {
		return nil, err
	}

	db := configDatabase()
	if db == nil {
		return nil, errors.New("configuration database is not initialized")
	}
	tx := db.Begin()
	if tx.Error != nil {
		return nil, tx.Error
	}
	committed := false
	defer func() {
		if recovered := recover(); recovered != nil {
			if !committed {
				_ = tx.Rollback().Error
			}
			panic(recovered)
		}
		if !committed {
			_ = tx.Rollback().Error
		}
	}()

	if err = dbsqlite.ReserveWrite(tx); err != nil {
		return nil, err
	}
	if err = mutate(tx, &plan); err != nil {
		return nil, err
	}
	if obj != "settings" && (plan.HasObjectChanges() || plan.RequiresCoreRestart()) {
		if _, err = runtimeprojection.ValidateReferences(tx, nil); err != nil {
			return nil, err
		}
		if err = s.validateCoreSaveCandidate(tx, obj, plan); err != nil {
			return nil, err
		}
	}
	if err = s.recordConfigChange(tx, loginUser, obj, act, data); err != nil {
		return nil, err
	}

	if componentSettingsChanged {
		if err = validateZapretDisable(tx, data); err != nil {
			return nil, err
		}
	}
	// On a binding change, close the previous serving Core before the new
	// desired row can be observed. In particular an OFF dialer must never
	// continue serving if admission of a committed ON binding fails.
	if plan.RequiresCoreQuiescence() {
		if !coreLocked {
			return nil, errors.New("changing the Zapret binding requires the Core lifecycle lock")
		}
		if err := s.stopCoreLocked(); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit().Error; err != nil {
		return plan.Objects(), err
	}
	committed = true
	s.setLastUpdate(time.Now().Unix())

	if componentSettingsChanged {
		reconcileCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if reconcileErr := reconcileComponentSettings(reconcileCtx); reconcileErr != nil {
			logger.Warning("component settings reconcile failed: ", reconcileErr)
		}
	}
	publishConfigSaveEffects(afterCommitEffects)
	if obj == zapretCatalogObject && !plan.RequiresCoreRestart() {
		return plan.Objects(), nil
	}
	if coreLocked {
		err = s.applyCoreSaveEffectLocked(plan)
	} else {
		err = s.applyCoreSaveEffect(plan)
	}
	return plan.Objects(), err
}

func (s *ConfigService) coreInstance() *coreruntime.Core {
	if s == nil {
		return DefaultRuntime().Core()
	}
	return s.runtime().Core()
}

func (s *ConfigService) runtime() *Runtime {
	if s != nil {
		return runtimeOrDefault(s.Runtime)
	}
	return DefaultRuntime()
}

func redactChangePayload(data json.RawMessage) json.RawMessage {
	var payload any
	if err := json.Unmarshal(data, &payload); err != nil {
		encoded, marshalErr := json.Marshal(redact.String(string(data)))
		if marshalErr != nil {
			return json.RawMessage(`"[REDACTED]"`)
		}
		return encoded
	}
	encoded, err := json.Marshal(redact.Value(payload))
	if err != nil {
		return json.RawMessage(`"[REDACTED]"`)
	}
	return encoded
}

func (s *ConfigService) setLastUpdate(value int64) {
	s.runtime().updates().Set(value)
}

func (s *ConfigService) getLastUpdate() int64 {
	return s.runtime().updates().Get()
}
