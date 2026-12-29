package plugin

import (
	"context"
	"errors"
	"time"

	"sub2api.local/cache-manager/internal/adminapi"
	"sub2api.local/cache-manager/internal/config"
)

// Only the live process retains the action. A saved receipt on its own never
// resends a message or runs another report, including after a plugin restart.
type panelAction struct {
	token          string
	statisticsDays int
}

type panelStatus struct {
	Token   string                     `json:"token"`
	State   string                     `json:"state"`
	Message string                     `json:"message,omitempty"`
	Error   string                     `json:"error,omitempty"`
	Report  *adminapi.StatisticsReport `json:"report,omitempty"`

	cancel                        context.CancelFunc
	expires                       time.Time
	ids                           []int64
	appID, receiveType, receiveID string
}

func (p *panelStatus) sameDestination(c config.Config) bool {
	return p.appID == c.FeishuAppID && p.receiveType == c.FeishuReceiveIDType && p.receiveID == c.FeishuReceiveID
}

// preparePanel and startPanel are called with requestMu held.
func (s *Server) preparePanel(c *config.Config) error {
	action := panelAction{token: c.FeishuTest}
	previous := s.feishuTest
	if r := c.StatisticsRequest; r.Token != "" {
		if c.AdminURL == "" || c.AdminAPIKey == "" || len(c.AccountIDs) == 0 {
			return errors.New("请先保存管理连接和需要统计的监控账号")
		}
		action = panelAction{token: r.Token, statisticsDays: r.Days}
		previous = s.statistics
	} else if c.PreviewMode || c.FeishuAppID == "" || c.FeishuAppSecret == "" || c.FeishuReceiveID == "" {
		return errors.New("请先退出预演并保存飞书应用凭据和接收对象")
	}
	c.FeishuTest, c.StatisticsRequest = "", config.StatisticsRequest{}
	if !s.configApplied || !s.engine.MatchesConfig(*c) {
		return errors.New("请先启用插件并刷新页面，使用运行节点已保存的配置")
	}
	if previous != nil && (previous.State == "running" || previous.Token == action.token) {
		return errors.New("操作正在执行或该请求已提交，请先查看结果")
	}
	s.pendingPanel = action
	c.PanelReceipt = action.token
	return nil
}

func (s *Server) startPanel(c config.Config, action panelAction) {
	slot := &s.feishuTest
	timeout := 15 * time.Second
	if action.statisticsDays != 0 {
		slot = &s.statistics
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(s.ctx, timeout)
	current := &panelStatus{Token: action.token, State: "running", cancel: cancel}
	if action.statisticsDays != 0 {
		current.ids = c.AccountIDs
	} else {
		current.appID, current.receiveType, current.receiveID = c.FeishuAppID, c.FeishuReceiveIDType, c.FeishuReceiveID
	}
	*slot = current
	go func() {
		defer cancel()
		result := *current
		var err error
		if action.statisticsDays != 0 {
			client := adminapi.New(c.AdminURL, c.AdminAPIKey, time.Duration(c.TimeoutSeconds)*time.Second)
			defer client.Close()
			var report adminapi.StatisticsReport
			report, err = client.Statistics(ctx, c.AccountIDs, action.statisticsDays, time.Now().UTC())
			if err == nil {
				result.State, result.Report = "success", &report
			}
			// The panel keeps its own copy. Avoid repeating a potentially large
			// aggregate in every subsequent heartbeat for the life of the process.
			result.expires = time.Now().Add(time.Minute)
		} else {
			result.State = "done"
			result.Message, err = s.sendTest(ctx, c)
		}
		if err != nil {
			result.State, result.Error = "failed", err.Error()
		}
		s.requestMu.Lock()
		defer s.requestMu.Unlock()
		if *slot == current {
			*slot = &result
		}
	}()
}
