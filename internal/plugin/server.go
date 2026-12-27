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
)

const ID = "local.cache-rate-manager"
const Capability = "openai.oauth.outbound_transport.v1"

type Server struct {
	pluginv1.UnimplementedTransportPluginServer
	version        string
	engine         *monitor.Engine
	forward        *transport.Forwarder
	cancel         context.CancelFunc
	mu             sync.Mutex
	broker         *hcplugin.GRPCBroker
	hostConn       *grpc.ClientConn
	ctx            context.Context
	applyMu        sync.Mutex
	requestMu      sync.Mutex
	pendingRequest config.AccountRequest
	requestState   *monitor.AccountRequestStatus
	requestRetired bool
	requestCancel  context.CancelFunc
}

func New(version, hostname string) *Server {
	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{ctx: ctx, version: version, engine: monitor.New(version, hostname),
		forward: transport.New(), cancel: cancel}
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
	snapshot := s.engine.Snapshot()
	s.requestMu.Lock()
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
	if err != nil {
		return &pluginv1.ValidateConfigResponse{Valid: false, Message: err.Error()}, nil
	}
	if r := c.AccountRequest; r.IsCommand() {
		c.AccountRequest = config.AccountRequest{}
		if !s.engine.MatchesConfig(c) {
			return &pluginv1.ValidateConfigResponse{Message: "当前配置与运行节点不一致，请刷新后再发送"}, nil
		}
		s.requestMu.Lock()
		defer s.requestMu.Unlock()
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
	if receipt.IsCommand() {
		return &pluginv1.ApplyConfigResponse{Message: "账号请求须先由宿主校验"}, nil
	}
	s.requestMu.Lock()
	pending := s.pendingRequest
	s.pendingRequest = config.AccountRequest{}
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
	var report *monitor.FingerprintResult
	var err error
	if request.Mode == config.RequestModeDubias {
		report, err = s.runFingerprint(ctx, c, client, request)
	} else {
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
	if err != nil {
		state.State, state.Error = "failed", err.Error()
		return
	}
	state.State = "done"
	if report != nil {
		state.Fingerprint = report
	} else {
		state.Model, state.HTML = result.Model, result.HTML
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
