package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	hcplugin "github.com/hashicorp/go-plugin"
	"google.golang.org/grpc"

	"sub2api.local/cache-manager/internal/adminapi"
	"sub2api.local/cache-manager/internal/config"
	pluginv1 "sub2api.local/cache-manager/internal/hostapi"
	"sub2api.local/cache-manager/internal/monitor"
	"sub2api.local/cache-manager/internal/transport"
	"sub2api.local/cache-manager/internal/updates"
)

const ID = "local.cache-rate-manager"
const Capability = "openai.oauth.outbound_transport.v1"

type Server struct {
	pluginv1.UnimplementedTransportPluginServer
	version            string
	engine             *monitor.Engine
	forward            *transport.Forwarder
	cancel             context.CancelFunc
	mu                 sync.Mutex
	broker             *hcplugin.GRPCBroker
	hostConn           *grpc.ClientConn
	ctx                context.Context
	applyMu            sync.Mutex
	requestMu          sync.Mutex
	pendingRequest     config.AccountRequest
	requestState       *monitor.AccountRequestStatus
	fingerprintHistory map[int64]*monitor.FingerprintResult
	requestRetired     bool
	requestCancel      context.CancelFunc
	configApplied      bool
	pendingUpdate      string
	pendingPanel       panelAction
	feishuTest         *panelStatus
	statistics         *panelStatus
	sendTest           func(context.Context, config.Config) (string, error)
	updateState        *updateStatus
	checkLatest        func(context.Context, string) (updates.Release, error)
}

func New(version, hostname string) *Server {
	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{ctx: ctx, version: version, engine: monitor.New(version, hostname),
		forward: transport.New(), cancel: cancel, checkLatest: updates.Check, sendTest: monitor.TestFeishu}
	go s.engine.Run(ctx)
	return s
}

func (s *Server) Close() {
	s.cancel()
	s.forward.Close()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.hostConn != nil {
		_ = s.hostConn.Close()
	}
}

func (s *Server) SetHostBroker(broker *hcplugin.GRPCBroker) {
	s.mu.Lock()
	s.broker = broker
	s.mu.Unlock()
}

func (s *Server) GetInfo(context.Context, *pluginv1.GetInfoRequest) (*pluginv1.GetInfoResponse, error) {
	return &pluginv1.GetInfoResponse{PluginId: ID, PluginVersion: s.version,
		ProtocolVersion: pluginv1.ProtocolVersion, TransportApiVersion: pluginv1.TransportAPIVersion,
		Capabilities: []string{Capability}}, nil
}

func (s *Server) Health(context.Context, *pluginv1.HealthRequest) (*pluginv1.HealthResponse, error) {
	snapshot := struct {
		monitor.Status
		UpdateCheck *updateStatus `json:"update_check,omitempty"`
		FeishuTest  *panelStatus  `json:"feishu_test,omitempty"`
		Statistics  *panelStatus  `json:"statistics,omitempty"`
	}{Status: s.engine.Snapshot()}
	s.requestMu.Lock()
	snapshot.UpdateCheck = s.updateState
	snapshot.FeishuTest = s.feishuTest
	if result := s.statistics; result != nil && (result.expires.IsZero() || time.Now().Before(result.expires)) {
		snapshot.Statistics = result
	}
	if result := s.requestState; result != nil && !s.requestRetired {
		copy := *result
		snapshot.AccountRequest = &copy
	}
	s.requestMu.Unlock()
	status, _ := json.Marshal(snapshot)
	// Management API failures must never disable an otherwise working transport.
	return &pluginv1.HealthResponse{Healthy: true, Message: "传输已就绪；管理状态见插件面板", StatusJson: string(status)}, nil
}

func (s *Server) ValidateConfig(_ context.Context, request *pluginv1.ValidateConfigRequest) (*pluginv1.ValidateConfigResponse, error) {
	c, err := config.Decode(request.ConfigJson)
	s.requestMu.Lock()
	defer s.requestMu.Unlock()
	// The host serializes validation and application. A subsequent validation
	// supersedes an unconsumed check, including when restoring an earlier config.
	s.pendingUpdate = ""
	s.pendingPanel = panelAction{}
	s.pendingRequest = config.AccountRequest{}
	if err != nil {
		return &pluginv1.ValidateConfigResponse{Valid: false, Message: err.Error()}, nil
	}
	if c.FeishuTest != "" || c.StatisticsRequest.Token != "" {
		if err := s.preparePanel(&c); err != nil {
			return &pluginv1.ValidateConfigResponse{Message: err.Error()}, nil
		}
	}
	if token := c.UpdateCheck; token != "" {
		c.UpdateCheck = ""
		// A disabled plugin's temporary validation process has no active
		// configuration and will exit before it can serve a health result.
		if !s.configApplied {
			return &pluginv1.ValidateConfigResponse{Message: "请先在宿主中启用插件，再检查更新"}, nil
		}
		if !s.engine.MatchesConfig(c) {
			return &pluginv1.ValidateConfigResponse{Message: "当前配置与运行节点不一致，请刷新后再检查更新"}, nil
		}
		if state := s.updateState; state != nil && (state.State == "running" || state.Token == token) {
			return &pluginv1.ValidateConfigResponse{Message: "正在检查更新或该请求已提交，请查看检查结果"}, nil
		}
		// Only the live plugin retains the token. The host persists its ordinary
		// configuration, so a restart or downgrade cannot replay the request.
		s.pendingUpdate = token
	}
	if r := c.AccountRequest; r.IsCommand() {
		c.AccountRequest = config.AccountRequest{}
		if !s.engine.MatchesConfig(c) {
			return &pluginv1.ValidateConfigResponse{Message: "当前配置与运行节点不一致，请刷新后再发送"}, nil
		}
		if state := s.requestState; state != nil && (state.State == "running" || state.Token == r.Token) {
			return &pluginv1.ValidateConfigResponse{Message: "已有账号请求正在执行或该请求已提交，请先查看结果"}, nil
		}
		// The host applies and stores the normalized JSON. Only the matching
		// ApplyConfig on this live process can consume the in-memory payload.
		s.pendingRequest = r
		c.AccountRequest.Token = r.Token
	}
	return &pluginv1.ValidateConfigResponse{Valid: true, NormalizedConfigJson: c.JSON()}, nil
}

func (s *Server) ApplyConfig(_ context.Context, request *pluginv1.ApplyConfigRequest) (*pluginv1.ApplyConfigResponse, error) {
	// An old receipt must not start a probe while a connection change is
	// waiting for the previous monitoring cycle to stop.
	s.applyMu.Lock()
	defer s.applyMu.Unlock()
	c, err := config.Decode(request.ConfigJson)
	if err != nil {
		return &pluginv1.ApplyConfigResponse{Message: err.Error()}, nil
	}
	receipt := c.AccountRequest
	c.AccountRequest = config.AccountRequest{}
	panelReceipt := c.PanelReceipt
	c.PanelReceipt = ""
	if c.FeishuTest != "" || c.StatisticsRequest.Token != "" {
		return &pluginv1.ApplyConfigResponse{Message: "飞书测试和用量统计须先由宿主校验"}, nil
	}
	if receipt.IsCommand() {
		return &pluginv1.ApplyConfigResponse{Message: "账号请求须先由宿主校验"}, nil
	}
	if c.UpdateCheck != "" {
		return &pluginv1.ApplyConfigResponse{Message: "检查更新须先由宿主校验"}, nil
	}
	s.requestMu.Lock()
	pending := s.pendingRequest
	s.pendingRequest = config.AccountRequest{}
	action := s.pendingPanel
	s.pendingPanel = panelAction{}
	if panelReceipt != "" && panelReceipt == action.token {
		defer s.requestMu.Unlock()
		if !s.engine.MatchesConfig(c) {
			return &pluginv1.ApplyConfigResponse{Message: "运行配置已变化，请刷新后再试"}, nil
		}
		s.startPanel(c, action)
		return &pluginv1.ApplyConfigResponse{Applied: true, Message: "操作已提交"}, nil
	}
	if token := s.pendingUpdate; token != "" {
		s.pendingUpdate = ""
		if receipt.Token != "" || panelReceipt != "" || !s.engine.MatchesConfig(c) {
			s.requestMu.Unlock()
			return &pluginv1.ApplyConfigResponse{Message: "运行配置已变化，请刷新后再检查更新"}, nil
		}
		s.updateState = &updateStatus{Token: token, State: "running"}
		s.requestMu.Unlock()
		go s.runUpdateCheck(token)
		return &pluginv1.ApplyConfigResponse{Applied: true, Message: "正在检查更新"}, nil
	}
	if receipt.Token != "" && receipt.Token == pending.Token {
		if !s.engine.MatchesConfig(c) {
			s.requestMu.Unlock()
			return &pluginv1.ApplyConfigResponse{Message: "运行配置已变化，请刷新后再发送"}, nil
		}
		s.requestRetired = false
		s.requestState = &monitor.AccountRequestStatus{Token: pending.Token, AccountID: pending.AccountID,
			Mode: pending.Mode, Samples: pending.Samples,
			Model: pending.Model, State: "running", StartedAt: time.Now().UTC()}
		ctx, cancel := context.WithTimeout(s.ctx, 5*time.Minute)
		s.requestCancel = cancel
		s.requestMu.Unlock()
		go s.runAccountRequest(ctx, c, pending)
		return &pluginv1.ApplyConfigResponse{Applied: true, Message: "账号请求已提交"}, nil
	}
	s.requestMu.Unlock()
	connectionChanged := !s.engine.MatchesConnection(c)
	if err := s.engine.Apply(c); err != nil {
		return &pluginv1.ApplyConfigResponse{Message: err.Error()}, nil
	}
	// Account IDs can be reused by another host. Hide retired results, while
	// retaining the single-flight lock until an existing request has finished.
	s.requestMu.Lock()
	s.configApplied = true
	if previous := s.statistics; previous != nil && (connectionChanged || !slices.Equal(previous.ids, c.AccountIDs)) {
		previous.cancel()
		s.statistics = nil
	}
	if previous := s.feishuTest; previous != nil && (connectionChanged || c.PreviewMode || !previous.sameDestination(c)) {
		previous.cancel()
		s.feishuTest = nil
	}
	if connectionChanged {
		clear(s.fingerprintHistory)
	} else {
		for id := range s.fingerprintHistory {
			if !slices.Contains(c.AccountIDs, id) {
				delete(s.fingerprintHistory, id)
			}
		}
	}
	if state := s.requestState; state != nil && (connectionChanged || !slices.Contains(c.AccountIDs, state.AccountID)) {
		s.requestRetired = true
		if s.requestCancel != nil {
			s.requestCancel()
		}
	}
	s.requestMu.Unlock()
	return &pluginv1.ApplyConfigResponse{Applied: true, Message: "配置已应用；优先级与调度将在后台采集周期同步"}, nil
}

func (s *Server) runAccountRequest(ctx context.Context, c config.Config, request config.AccountRequest) {
	client := adminapi.New(c.AdminURL, c.AdminAPIKey, 5*time.Minute)
	defer client.Close()
	var result adminapi.AccountRequestResult
	var models []adminapi.AccountModel
	var report *monitor.FingerprintResult
	var err error
	switch request.Mode {
	case config.RequestModeModels:
		listCtx, cancel := context.WithTimeout(ctx, time.Duration(c.TimeoutSeconds)*time.Second)
		models, err = client.AccountTextModels(listCtx, request.AccountID)
		cancel()
	case config.RequestModeDubias:
		report, err = s.runFingerprint(ctx, c, client, request)
	default:
		result, err = client.RunAccountRequest(ctx, request.AccountID,
			adminapi.AccountRequest{Model: request.Model, Prompt: request.Prompt})
	}
	s.requestMu.Lock()
	defer s.requestMu.Unlock()
	s.requestCancel()
	s.requestCancel = nil
	state := s.requestState
	now := time.Now().UTC()
	state.EndedAt = &now
	state.DurationMs = now.Sub(state.StartedAt).Milliseconds()
	if err != nil {
		state.State, state.Error = "failed", err.Error()
		return
	}
	state.State = "done"
	switch request.Mode {
	case config.RequestModeModels:
		// Keep the periodic health snapshot small even for very large catalogs.
		const limit = 500
		if len(models) > limit {
			models = slices.Clone(models[:limit])
			state.Notice = "仅展示前 500 个文本模型，其他模型可手动填写。"
		}
		state.Models = models
	case config.RequestModeDubias:
		if !s.requestRetired {
			s.recordFingerprint(state, report, now)
		}
	default:
		state.Model, state.HTML = result.Model, result.HTML
		state.Text, state.Format, state.Notice = result.Text, result.Format, result.Notice
		state.Usage = result.Usage
	}
}

func (s *Server) TestConfig(ctx context.Context, request *pluginv1.TestConfigRequest) (*pluginv1.TestConfigResponse, error) {
	start := time.Now()
	c, err := config.Decode(request.ConfigJson)
	if err == nil && (c.AdminURL == "" || len(c.AccountIDs) == 0) {
		err = errors.New("请先保存管理连接和至少一个账号 ID")
	}
	if err == nil && (c.AutomationEnabled || c.PreviewMode) {
		err = s.engine.RequestPoll()
		message := "已请求立即采集，本轮完成后重新开始自动采集倒计时"
		if err != nil {
			message = err.Error()
		}
		status, _ := json.Marshal(s.engine.Snapshot())
		return &pluginv1.TestConfigResponse{Success: err == nil, Message: message,
			LatencyMs: time.Since(start).Milliseconds(), StatusJson: string(status)}, nil
	}
	if err == nil {
		client := adminapi.New(c.AdminURL, c.AdminAPIKey, time.Duration(c.TimeoutSeconds)*time.Second)
		defer client.Close()
		account, readErr := client.Account(ctx, c.AccountIDs[0])
		err = readErr
		if err == nil && account.Type != "apikey" {
			err = errors.New("仅支持 API Key 账号，请检查添加的账号 ID")
		}
		if err == nil {
			window, usageErr := client.RecentUsage(ctx, account.ID, start)
			err = usageErr
			if account.RateMultiplier == nil {
				account.RateMultiplier = window.AccountRate
			}
		}
		if err == nil && c.UpstreamRatesEnabled {
			_, rateErr := client.Rates(ctx)
			err = rateErr
		}
	}
	message := "管理连接、首个账号和缓存读取权限正常；未执行任何管理动作"
	if err != nil {
		message = err.Error()
	}
	status, _ := json.Marshal(s.engine.Snapshot())
	return &pluginv1.TestConfigResponse{Success: err == nil, Message: message,
		LatencyMs: time.Since(start).Milliseconds(), StatusJson: string(status)}, nil
}

func (s *Server) Forward(stream pluginv1.TransportPlugin_ForwardServer) error {
	return s.forward.Forward(stream)
}

func (s *Server) InitHostServices(_ context.Context, request *pluginv1.InitHostServicesRequest) (*pluginv1.InitHostServicesResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.broker == nil || request.HostServiceId == 0 || request.HostServiceApiVersion < 1 {
		return &pluginv1.InitHostServicesResponse{Ready: false, Message: "宿主 KV 不可用；仅允许监控"}, nil
	}
	connection, err := s.broker.Dial(request.HostServiceId)
	if err != nil {
		return &pluginv1.InitHostServicesResponse{Ready: false, Message: "宿主 KV 连接失败；仅允许监控"}, nil
	}
	if s.hostConn != nil {
		_ = s.hostConn.Close()
	}
	s.hostConn = connection
	s.engine.SetStore(&hostStore{client: pluginv1.NewHostServiceClient(connection)})
	return &pluginv1.InitHostServicesResponse{Ready: true, Message: "管理记录存储已连接"}, nil
}

type hostStore struct{ client pluginv1.HostServiceClient }

func (h *hostStore) Get(ctx context.Context, key string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	result, err := h.client.KVGet(ctx, &pluginv1.KVGetRequest{Namespace: "manager", Key: key})
	if err != nil {
		return nil, fmt.Errorf("宿主状态读取失败")
	}
	if !result.Found {
		return nil, nil
	}
	return result.Value, nil
}
func (h *hostStore) Set(ctx context.Context, key string, value []byte) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, err := h.client.KVSet(ctx, &pluginv1.KVSetRequest{Namespace: "manager", Key: key, Value: value})
	if err != nil {
		return errors.New("宿主状态保存失败")
	}
	return nil
}
