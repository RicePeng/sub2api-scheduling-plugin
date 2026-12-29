package plugin

import (
	"context"
	"errors"
	"fmt"
	"math"

	lmfpd "github.com/Ikaleio/dubias/sdk/go"

	"sub2api.local/cache-manager/internal/adminapi"
	"sub2api.local/cache-manager/internal/config"
	"sub2api.local/cache-manager/internal/fingerprint"
	"sub2api.local/cache-manager/internal/monitor"
)

// The SDK only generates challenges and scores replies. The host owns the
// account credentials and is the sole path for every billable request.
func (s *Server) runFingerprint(ctx context.Context, c config.Config, client *adminapi.Client, request config.AccountRequest) (*monitor.FingerprintResult, error) {
	detector, err := fingerprint.Load(ctx)
	if err != nil {
		return nil, errors.New("未发送：无法加载本地 Dubias 指纹库，请检查插件包和临时目录权限")
	}
	challenges, err := lmfpd.GenerateChallenges(request.Samples)
	if err != nil {
		return nil, errors.New("未发送：无法生成 Dubias 指纹问题")
	}
	model := request.Model
	outputs := make([]lmfpd.Output, 0, len(challenges))
	var usage *adminapi.RequestUsage
	for i, challenge := range challenges {
		if ctx.Err() != nil {
			return nil, errors.New("指纹检测已中止，请核对已产生的用量")
		}
		s.requestMu.Lock()
		retired := s.requestRetired
		s.requestMu.Unlock()
		if retired || !s.engine.MatchesConfig(c) {
			return nil, errors.New("运行配置已变化，已停止后续指纹请求")
		}
		reply, err := client.RunAccountText(ctx, request.AccountID, adminapi.AccountRequest{
			Model: model, Prompt: challenge.Prompt, Fingerprint: true,
		})
		if err != nil {
			return nil, fmt.Errorf("指纹检测第 %d/%d 次：%w", i+1, len(challenges), err)
		}
		// Pin the request ID, even if the host reports a different mapped name.
		model = reply.RequestedModel
		if i == 0 {
			usage = reply.Usage
		} else {
			usage = combinedUsage(usage, reply.Usage)
		}
		// Apply the SDK's minimum before spending quota on another challenge.
		minimum := max(80, int(math.Ceil(float64(challenge.ExpectedCount)*0.55)))
		if n := len(lmfpd.ParseNumbers(reply.Text)); n < minimum {
			return nil, fmt.Errorf("第 %d 次回复只有 %d 个有效数字，至少需要 %d 个。检测已停止，请检查模型或输出长度限制", i+1, n, minimum)
		}
		outputs = append(outputs, lmfpd.Output{Text: reply.Text, ExpectedCount: challenge.ExpectedCount})
		s.requestMu.Lock()
		s.requestState.Model = model
		s.requestState.Completed = len(outputs)
		if len(outputs) == len(challenges) {
			s.requestState.Usage = usage
		}
		s.requestMu.Unlock()
	}
	analysis, err := detector.Analyze(outputs, false)
	if err != nil {
		return nil, errors.New("本地 Dubias 评分失败，未自动重试")
	}
	if analysis.Decision == "not_model" {
		return nil, errors.New("回复中的数字排列不符合参考库样本特征，无法生成可靠排名")
	}
	if len(analysis.Results) == 0 || analysis.UsedOutputs != len(challenges) {
		return nil, errors.New("有效指纹样本不足，无法生成排名")
	}
	report := &monitor.FingerprintResult{BankVersion: detector.BuiltAt()}
	if analysis.Decision == "scored" {
		report.Confidence = analysis.Probability
	}
	for _, candidate := range analysis.Results[:min(5, len(analysis.Results))] {
		report.Matches = append(report.Matches, monitor.FingerprintMatch{Model: candidate.Model, Score: candidate.Score})
	}
	return report, nil
}
