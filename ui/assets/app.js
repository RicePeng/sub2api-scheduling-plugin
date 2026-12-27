(() => {
  'use strict';

  const groups = [
    { id: 'always_on', name: '常用组', priority: 5, color: '#a74439', soft: '#f8eae7', alwaysOn: true },
    { id: 'excellent', name: '优先组', priority: 6, color: '#14775f', soft: '#e7f3ee', special: true },
    { id: 'good', name: '次选组', priority: 7, color: '#2e7b83', soft: '#e8f2f2' },
    { id: 'general', name: '待选组', priority: 8, color: '#966515', soft: '#f7f0df' },
    { id: 'reserve', name: '备用组', priority: 9, color: '#446f99', soft: '#ebf1f7' },
    { id: 'temporary', name: '临时组', priority: 99, color: '#a64c2c', soft: '#f8ece6', callable: false },
  ];
  const callGroups = groups.filter((group) => group.callable !== false);
  const qualityWindowSize = 20;
  const qualityAverageSize = qualityWindowSize;
  const qualityAverageHint = '缓存比例和首字时间均值仅作诊断。质量等级按每次有效调用的缓存与首字同时分档，默认至少 16 次达标。';
  const qualityGradeLabels = { healthy: '优秀', good: '良好', fair: '一般', abnormal: '异常', pending: '待评估' };
  const defaultQualityGrades = {
    healthy: { min_cache_ratio: .9, max_first_token_ms: 8000 },
    good: { min_cache_ratio: .85, max_first_token_ms: 12000 },
    fair: { min_cache_ratio: .8, max_first_token_ms: 20000 },
  };
  const rankedGrades = Object.keys(defaultQualityGrades);
  const confirmWindows = (count) => Math.max(2, Number(count) || 2);
  const groupPriorityDefaults = Object.fromEntries(groups.map(({ id, priority }) => [id, priority]));
  const knownPlatforms = ['openai', 'anthropic', 'gemini', 'vertex', 'antigravity', 'grok', 'deepseek', 'qwen', 'moonshot', 'zhipu', 'minimax', 'siliconflow', 'ollama', 'openrouter', 'openai_compatible'];
  const platformNames = { openai: 'OpenAI', anthropic: 'Anthropic', gemini: 'Gemini', vertex: 'Vertex', antigravity: 'Antigravity', grok: 'Grok', deepseek: 'DeepSeek', qwen: 'Qwen', moonshot: 'Moonshot', zhipu: '智谱', minimax: 'MiniMax', siliconflow: '硅基流动', ollama: 'Ollama', openrouter: 'OpenRouter', openai_compatible: 'OpenAI Compatible', unknown: '待识别' };
  const defaultRule = (group) => ({ min_cache_ratio: .8, max_average_first_token_ms: 10000, quality_window_seconds: 1800,
    instant_eviction_enabled: true, instant_eviction_samples: 5, instant_eviction_ttft_ms: 60000,
    instant_eviction_cache_ratio: .5, instant_eviction_hits: 3,
    exclusive_rate_below: group === 'excellent' ? .05 : 0,
    exclusive_min_cache_ratio: .8, exclusive_max_average_first_token_ms: 10000, max_rate_multiplier: .2,
    min_requests: qualityWindowSize, min_input_tokens: 40000, trigger_samples: 2, recovery_samples: 1, recovery_seconds: 0,
    cooldown_seconds: 300, action: 'pause', priority_penalty: 10 });

  let accounts = [];
  let activePlatform = 'unknown';
  let baseGroupPriorities = { ...groupPriorityDefaults };
  let platformGroupPriorities = {};
  let groupRules = Object.fromEntries(groups.map((group) => [group.id, defaultRule(group.id)]));
  let platformGroupRules = {};
  let platformQualityGrades = {};
  let platformFallbackLimits = {};
  let platformSelected = false;

  const $ = (id) => document.getElementById(id);
  const groupFor = (id) => groups.find((group) => group.id === id);
  const number = (value) => Number.isFinite(value) ? `${value.toLocaleString('en-US', { minimumFractionDigits: 1, maximumFractionDigits: 6, useGrouping: false })}×` : '未知';
  const sortedGroups = () => groups;
  let draggedAccountId = null;
  const collapsedGroups = new Set();
  let editingAccount = null;
  let removingAccount = null;
  let automationEnabled = false;
  let previewMode = false;
  const monitorEnabled = () => automationEnabled || previewMode;
  let samplingActive = false;
  let samplingRevision = 0;
  let samplingSession = '';
  let resetSessionPending = false;
  let runtimePolling = false;
  let nextPollAt = null;
  let manualRequestBusy = false;
  let countdownTimer = null;
  let detailAccountId = null;
  let monitoringMetrics = null;
  let monitoringTimeline = null;
  let configAudit = null;
  let renderedHistory = null;
  let renderedPreviewActions = null;
  let eventFilters = { account: '', category: '', keyword: '' };
  let configLoaded = false;
  let runtimeReady = false;
  let busy = false;
  let statusBusy = false;
  let disposed = false;
  let savedConfig = null;
  let runtimeHostname = '';
  let overallMonitoring = { state: 'idle', reason: '监控未启动' };
  let sequence = 0;
  let pollTimer = null;
  let eventLog = [];
  let renderedEventRows = [];
  const hiddenEventKeys = new Set();
  const expandedMonitorAccounts = new Set();
  let eventPage = 1;
  const eventPageSize = 10;
  let accountEventPage = 1;
  const accountEventPageSize = 10;
  const accountEventLimit = 30;
  let savedBridgeConfig = null;
  let runtimeAccountRequest = null;
  let requestMode = '';
  let requestValidation = '';
  let submittingRequest = null;
  const pending = new Map();
  const secrets = new Set();
  const token = new URLSearchParams(window.location.hash.slice(1)).get('bridge_token') || '';
  const available = token !== '' && window.parent !== window;
  const defaults = { admin_url: '', admin_api_key: '', account_ids: [], poll_seconds: 60, window_minutes: 15,
    preview_mode: false, account_collection_seconds: 20, cycle_collection_seconds: 90,
    feishu_notify_enabled: false, feishu_app_id: '', feishu_app_secret: '', feishu_cooldown_seconds: 300,
    feishu_receive_id_type: 'chat_id', feishu_receive_id: '', feishu_webhook_secret: '', feishu_secret: '',
    timeout_seconds: 15, upstream_rates_enabled: true, automation_enabled: false, executor_hostname: '',
    account_settings: [], group_priorities: { ...groupPriorityDefaults },
    group_rules: Object.fromEntries(groups.map((group) => [group.id, defaultRule(group.id)])), platform_group_priorities: {},
    platform_group_rules: {}, platform_quality_grades: {}, platform_fallback_limit: {},
    rule: { ...defaultRule('general'), quality_grades: defaultQualityGrades } };
  const savedQualityGrades = (platform = activePlatform) => savedConfig?.platform_quality_grades?.[platform] || savedConfig?.rule.quality_grades || defaultQualityGrades;
  const ruleSettings = {
    'account-collection-seconds': 'account_collection_seconds', 'cycle-collection-seconds': 'cycle_collection_seconds',
    'feishu-notify-enabled': 'feishu_notify_enabled', 'feishu-app-id': 'feishu_app_id',
    'feishu-app-secret': 'feishu_app_secret', 'feishu-receive-id-type': 'feishu_receive_id_type',
    'feishu-receive-id': 'feishu_receive_id', 'feishu-cooldown-seconds': 'feishu_cooldown_seconds',
  };
  const cachePercent = (ratio) => Number((ratio * 100).toPrecision(15));
  const msToSeconds = (value) => Number.isFinite(Number(value)) ? Number((Number(value) / 1000).toFixed(3)) : 0;
  const secondsToMs = (value) => Math.round(Number(value) * 1000);
  const setText = (id, value) => { const element = $(id); if (element && element.textContent !== String(value)) element.textContent = value; };
  const sectionNav = document.querySelector('.section-nav');
  const sectionNavLinks = [...document.querySelectorAll('.section-nav a')];
  // CSS places the monitor view before the management view. Active-section
  // detection must use rendered document order rather than source order.
  const sectionNavSections = sectionNavLinks.map((link) => $(link.hash.slice(1))).filter(Boolean)
    .sort((a, b) => a.getBoundingClientRect().top - b.getBoundingClientRect().top);
  let navTarget = '';

  const visibleAccounts = () => accounts.filter((account) => account.platform === activePlatform);
  const groupPriority = (id, platform = activePlatform) => id === 'temporary' ? 99 : platformGroupPriorities[platform]?.[id] ?? baseGroupPriorities[id];
  const currentRule = (group, platform = activePlatform) => {
    const rule = { ...groupRules[group], ...platformGroupRules[platform]?.[group] };
    return { ...rule, min_input_tokens: rule.min_input_tokens || 40000,
      quality_window_seconds: rule.quality_window_seconds || 1800,
      instant_eviction_samples: rule.instant_eviction_samples || 5, instant_eviction_ttft_ms: rule.instant_eviction_ttft_ms || 60000,
      instant_eviction_cache_ratio: Number.isFinite(rule.instant_eviction_cache_ratio) ? rule.instant_eviction_cache_ratio : .5,
      instant_eviction_hits: rule.instant_eviction_hits || 3, recovery_seconds: 0 };
  };
  const stateLabels = { paused: '异常停用', deprioritized: '异常停用', temporary: '临时组不调用', temporary_retry: '恢复退避中', recovery_wait: '重试到期 · 等待前序组', sampling: '等待采样',
    needs_rate: '待设置倍率', group_wait: '等待前序组', collection_wait: '采集未完成', exclusive_wait: '独占等待', unavailable: '不可调用',
    account_error: '账号异常需人工处理', manual_change: '人工变更', unsupported: '不支持的账号', unknown: '等待采集', recovering: '恢复试运行', pending: '异常确认中',
    ready: '可调用', observing: '仅监控' };
  function accountState(account) {
    if (account.type && account.type !== 'apikey') return '不支持的账号';
    if (!automationEnabled) return account.group === 'temporary' ? '临时组 · 待启用管理'
      : account.desiredSchedulable === false ? '已停止调用' : '未启用管理';
    if (account.state === 'account_error') return '账号异常 · 需人工处理';
    if (account.state === 'manual_change') return `手动操作 · 调度${account.schedulable ? '开启' : '关闭'}`;
    if (account.group === 'temporary' && account.status !== 'exception') return automationEnabled ? '临时组不调用' : '临时组 · 待启用管理';
    if (account.desiredSchedulable === false) return '已停止调用';
    if (account.state === 'unavailable') return '不可调用';
    if (account.status === 'exception') return account.reason || '异常停用';
    if (account.state === 'recovering') return '恢复试运行';
    if (account.state === 'pending') return '异常确认中';
    if (account.state === 'unsupported') return '不支持的账号';
    if (effectiveRate(account) === null) return '待设置倍率';
    return stateLabels[account.state] || '等待采集';
  }
  function renderPlatformOptions() {
    const detected = accounts.map((account) => account.platform).filter((platform) => platform !== 'unknown');
    if (!platformSelected && activePlatform === 'unknown' && !accounts.some((account) => account.platform === 'unknown') && detected.length) activePlatform = detected[0];
    const platforms = [...new Set([...knownPlatforms, ...Object.keys(platformGroupRules), ...Object.keys(platformGroupPriorities), ...accounts.map((account) => account.platform), activePlatform])];
    $('platform-select').replaceChildren(...platforms.map((platform) => new Option(platformNames[platform] || platform, platform)));
    $('platform-select').value = activePlatform;
  }
  function renderRuleEditor() {
    setQualityGradeFields(platformQualityGrades[activePlatform] || savedConfig?.rule.quality_grades || defaultQualityGrades);
    setField('platform-fallback-limit', platformFallbackLimits[activePlatform] ?? 2);
    renderQualityGradeLegend();
    setText('rules-platform', `${platformNames[activePlatform] || activePlatform} · 五组独立设置`);
    $('group-rules-list').replaceChildren(...callGroups.map((group, index) => {
      const rule = currentRule(group.id);
      const card = document.createElement('section');
      card.className = 'rule-section group-rule-card';
      card.dataset.ruleGroup = group.id;
      card.style.setProperty('--group-color', group.color);
      card.innerHTML = `<div class="rule-section-head"><div><h3>${String(index + 1).padStart(2, '0')} ${group.name}</h3><p>${group.alwaysOn ? '独立调用 · 不执行质量规则' : '独立优先级、异常确认与恢复'}</p></div><label class="group-priority"><span>组内优先级</span><input data-field="priority" type="number" min="0" max="10000" step="1" aria-label="${group.name}优先级"></label></div>
        <div class="setting-row setting-row-input"><div><strong>最小输入上下文</strong><span>输入、缓存创建与缓存读取 Token 合计达到此值才采样；40K = 40000 Token。</span></div><div class="unit-input"><input data-field="min-input-tokens" type="number" min="1" max="1000000000" step="1" aria-label="${group.name}最小采样输入上下文"><span>Token</span></div></div>
        <div class="setting-row setting-row-input"><div><strong>采样窗口最长时长</strong><span>未满 20 次有效调用就超过此时长时，丢弃当前尾窗并重新累计。</span></div><div class="unit-input"><input data-field="window-seconds" type="number" min="60" max="86400" step="1" aria-label="${group.name}采样窗口最长时长（秒）"><span>秒</span></div></div>
        ${group.alwaysOn ? '' : `
        <div class="condition-row"><label class="check-line"><input data-field="rate-enabled" type="checkbox" aria-label="${group.name}启用倍率上限条件"><span>有效倍率超过上限</span></label><div class="unit-input"><input data-field="rate-maximum" type="number" min="0.01" max="1000000" step="0.01" aria-label="${group.name}有效倍率上限"><span>×</span></div></div>
        <div class="setting-row setting-row-input"><div><strong>连续异常窗口</strong><span>账号窗口总体指标至少连续异常 2 次才停用。</span></div><div class="unit-input"><input data-field="trigger-samples" type="number" min="2" max="100" step="1" aria-label="${group.name}连续异常窗口数"><span>个</span></div></div>
        <p class="rule-footnote">恢复试运行需通过一个达到“一般”或以上的完整账号窗口。</p>`}
        <div class="setting-row setting-row-input"><div><strong>失败重试基准</strong><span>默认 300 秒；连续失败后间隔每次加倍，最长 24 小时。</span></div><div class="unit-input"><input data-field="retry-seconds" type="number" min="30" max="86400" step="1" aria-label="${group.name}失败重试基准（秒）"><span>秒</span></div></div>
        ${group.special ? '<div class="condition-row"><label class="check-line"><input data-field="elite-enabled" type="checkbox" aria-label="优先组启用独占策略"><span>倍率低于下限时独占调用</span></label><div class="unit-input"><input data-field="elite-minimum" type="number" min="0.01" max="1000000" step="0.01" aria-label="优先组独占倍率下限"><span>×</span></div></div>' +
          '<div class="setting-row setting-row-input"><div><strong>独占缓存下限</strong><span>最近 20 次有效调用的平均缓存比例低于此值时退出独占。</span></div><div class="unit-input"><input data-field="elite-cache-minimum" type="number" min="0.1" max="100" step="0.1" aria-label="优先组独占缓存下限"><span>%</span></div></div>' +
          '<div class="setting-row setting-row-input"><div><strong>独占首字时间上限</strong><span>保留兼容配置；质量窗口本身按请求级分档判断。</span></div><div class="unit-input"><input data-field="elite-ttft-maximum" type="number" min="0.001" max="3600" step="0.001" aria-label="优先组独占首字时间上限（秒）"><span>秒</span></div></div>' +
          '<p class="rule-footnote">独占仅保留倍率最低的合格账号。达到判断所需样本后，触发任一质量条件即按本组普通规则继续调用。</p>' : ''}
        ${group.alwaysOn ? '<p class="rule-footnote">常用组和当前普通调用组可同时开启，不因质量指标停用。立即尝试清除宿主限流、过载或临时不可调度标记；持续或反复失败则退避。宿主账号错误需人工处理，不会自动清除。</p>' : ''}`;
      const ruleDefaults = defaultRule(group.id);
      const fieldDefaults = { priority: group.priority, 'retry-seconds': ruleDefaults.cooldown_seconds, 'min-input-tokens': ruleDefaults.min_input_tokens, 'window-seconds': ruleDefaults.quality_window_seconds,
        'rate-enabled': true, 'rate-maximum': ruleDefaults.max_rate_multiplier,
        'trigger-samples': ruleDefaults.trigger_samples,
        'elite-enabled': ruleDefaults.exclusive_rate_below > 0, 'elite-minimum': ruleDefaults.exclusive_rate_below,
        'elite-cache-minimum': ruleDefaults.exclusive_min_cache_ratio * 100, 'elite-ttft-maximum': msToSeconds(ruleDefaults.exclusive_max_average_first_token_ms) };
      const set = (name, value) => {
        const field = card.querySelector(`[data-field="${name}"]`);
        field.dataset.defaultValue = fieldDefaults[name];
        field.title = `默认值：${field.type === 'checkbox' ? fieldDefaults[name] ? '启用' : '关闭' : fieldDefaults[name]}`;
        if (field.type === 'checkbox') field.checked = value;
        else field.value = value;
      };
      set('priority', groupPriority(group.id));
      set('retry-seconds', rule.cooldown_seconds);
      set('min-input-tokens', rule.min_input_tokens);
      set('window-seconds', rule.quality_window_seconds);
      if (group.alwaysOn) return card;
      set('rate-enabled', rule.max_rate_multiplier > 0);
      set('rate-maximum', rule.max_rate_multiplier || .2);
      set('trigger-samples', confirmWindows(rule.trigger_samples));
      if (group.special) {
        set('elite-enabled', rule.exclusive_rate_below > 0);
        set('elite-minimum', rule.exclusive_rate_below || 0.05);
        set('elite-cache-minimum', Number(((rule.exclusive_min_cache_ratio || .8) * 100).toFixed(1)));
        set('elite-ttft-maximum', msToSeconds(rule.exclusive_max_average_first_token_ms || 10000));
      }
      return card;
    }));
    updateRuleInputs();
  }
  function initializeQualityGradeFields() {
    $('quality-grade-fields').innerHTML = rankedGrades.map((key) => {
      const label = qualityGradeLabels[key];
      return `<div class="setting-row quality-grade-rule-row"><strong>${label}</strong>
        <label><span>缓存下限</span><span class="unit-input"><input id="quality-${key}-cache" type="number" min="0" max="100" step="any" aria-label="${label}缓存下限（百分比）" data-default-value="${cachePercent(defaultQualityGrades[key].min_cache_ratio)}"><span>%</span></span></label>
        <label><span>首字上限</span><span class="unit-input"><input id="quality-${key}-ttft" type="number" min="0.001" max="3600" step="0.001" aria-label="${label}首字上限（秒）" data-default-value="${msToSeconds(defaultQualityGrades[key].max_first_token_ms)}"><span>秒</span></span></label></div>`;
    }).join('');
    setQualityGradeFields(defaultQualityGrades);
  }
  function setQualityGradeFields(grades) {
    for (const key of rankedGrades) {
      setField(`quality-${key}-cache`, cachePercent(grades[key].min_cache_ratio));
      setField(`quality-${key}-ttft`, msToSeconds(grades[key].max_first_token_ms));
    }
  }
  function readQualityGradeFields() {
    const grades = Object.fromEntries(rankedGrades.map((key) => {
      const cache = $(`quality-${key}-cache`);
      const ttft = $(`quality-${key}-ttft`);
      const invalid = [cache, ttft].find((input) => !input.value.trim() || !input.checkValidity());
      if (invalid) { invalid.focus(); throw new Error('质量等级缓存下限须为 0–100%，首字上限须为 0.001–3600 秒，最多 3 位小数。'); }
      return [key, { min_cache_ratio: cache.valueAsNumber / 100, max_first_token_ms: secondsToMs(ttft.valueAsNumber) }];
    }));
    if (rankedGrades.slice(1).some((key, i) => {
      const higher = grades[rankedGrades[i]];
      return grades[key].min_cache_ratio > higher.min_cache_ratio || grades[key].max_first_token_ms < higher.max_first_token_ms;
    })) throw new Error('质量等级从优秀、良好到一般，缓存下限不得递增，首字上限不得递减。');
    return grades;
  }
  function renderQualityGradeLegend() {
    const grades = savedQualityGrades();
    const thresholds = rankedGrades.map((key) =>
      `${qualityGradeLabels[key]}：缓存 ≥${cachePercent(grades[key].min_cache_ratio)}% 且首字 ≤${grades[key].max_first_token_ms / 1000} 秒`);
    setText('quality-grade-legend', `${thresholds.join('；')}；每窗口至少 16/20 请求达标，取最高等级；其余为异常，首字缺失为待评估。`);
  }
  function updateRuleInputs() {
    const instantEnabled = $('instant-eviction-enabled').checked;
    for (const id of ['instant-eviction-samples', 'instant-eviction-hits', 'instant-eviction-cache', 'instant-eviction-ttft']) {
      $(id).disabled = !configLoaded || busy || !runtimeReady || monitorEnabled() || !instantEnabled;
    }
    for (const card of document.querySelectorAll('[data-rule-group]')) {
      const field = (name) => card.querySelector(`[data-field="${name}"]`);
      for (const [enabled, input] of [['rate-enabled', 'rate-maximum'], ['elite-enabled', 'elite-minimum'], ['elite-enabled', 'elite-cache-minimum'], ['elite-enabled', 'elite-ttft-maximum']]) {
        if (field(input)) field(input).disabled = !configLoaded || busy || !runtimeReady || monitorEnabled() || !field(enabled).checked;
      }
      for (const input of card.querySelectorAll('[data-field]')) {
        const customized = input.type === 'checkbox' ? String(input.checked) !== input.dataset.defaultValue
          : !input.value.trim() || Number(input.value) !== Number(input.dataset.defaultValue);
        input.classList.toggle('rule-customized', customized);
        if (input.type === 'checkbox') input.closest('.check-line').classList.toggle('rule-customized', customized);
      }
    }
    for (const input of document.querySelectorAll('#quality-grade-fields input')) {
      input.classList.toggle('rule-customized', !input.value.trim() || input.valueAsNumber !== Number(input.dataset.defaultValue));
    }
    $('platform-fallback-limit').classList.toggle('rule-customized', $('platform-fallback-limit').value !== '2');
  }
  function capturePlatformRules() {
    const limit = $('platform-fallback-limit');
    if (!limit.value || !limit.checkValidity()) {
      limit.reportValidity();
      throw new Error('托底次数须为 0–2 次。');
    }
    const grades = readQualityGradeFields();
    captureRuleEditor();
    const inherited = savedConfig?.rule.quality_grades || defaultQualityGrades;
    if (sameData(grades, inherited)) delete platformQualityGrades[activePlatform];
    else platformQualityGrades[activePlatform] = grades;
    if (limit.valueAsNumber === 2) delete platformFallbackLimits[activePlatform];
    else platformFallbackLimits[activePlatform] = limit.valueAsNumber;
  }
  function captureRuleEditor() {
    const rules = { ...platformGroupRules[activePlatform] };
    const priorities = { ...platformGroupPriorities[activePlatform], temporary: 99 };
    const instantEnabled = $('instant-eviction-enabled').checked;
    const instantSamples = Number($('instant-eviction-samples').value);
    const instantHits = Number($('instant-eviction-hits').value);
    const instantCache = Number($('instant-eviction-cache').value) / 100;
    const instantTTFT = secondsToMs(Number($('instant-eviction-ttft').value));
    if (!instantSamples || instantSamples < 1 || instantSamples > qualityWindowSize ||
      !instantHits || instantHits < 1 || instantHits > instantSamples ||
      !Number.isFinite(instantCache) || instantCache < 0 || instantCache > 1 ||
      !instantTTFT || instantTTFT < 1000 || instantTTFT > 3600000) {
      throw new Error('请填写有效的实时切除小窗口、命中数、缓存和首字时间门限。');
    }
    for (const card of document.querySelectorAll('[data-rule-group]')) {
      const group = card.dataset.ruleGroup;
      const field = (name) => card.querySelector(`[data-field="${name}"]`);
      const fields = ['priority', 'retry-seconds', 'min-input-tokens', 'window-seconds'];
      if (group !== 'always_on') fields.push('trigger-samples');
      if (field('rate-enabled')?.checked) fields.push('rate-maximum');
      if (group === 'excellent' && field('elite-enabled').checked) fields.push('elite-minimum', 'elite-cache-minimum', 'elite-ttft-maximum');
      const invalid = fields.map(field).find((input) => !input.value.trim() || !input.checkValidity());
      if (invalid) { invalid.reportValidity(); throw new Error(`请填写有效的${groupFor(group).name}异常条件。`); }
      priorities[group] = Number(field('priority').value);
      rules[group] = { ...currentRule(group), cooldown_seconds: Number(field('retry-seconds').value), min_input_tokens: Number(field('min-input-tokens').value), quality_window_seconds: Number(field('window-seconds').value),
        instant_eviction_enabled: instantEnabled, instant_eviction_samples: instantSamples, instant_eviction_ttft_ms: instantTTFT,
        instant_eviction_cache_ratio: instantCache, instant_eviction_hits: instantHits };
      if (group === 'always_on') continue;
      Object.assign(rules[group], { max_rate_multiplier: field('rate-enabled').checked ? Number(field('rate-maximum').value) : 0, action: 'pause',
        min_requests: qualityWindowSize, trigger_samples: Number(field('trigger-samples').value),
        recovery_samples: 1, recovery_seconds: 0 });
      if (group === 'excellent') {
        rules[group].exclusive_rate_below = field('elite-enabled').checked ? Number(field('elite-minimum').value) : 0;
        rules[group].exclusive_min_cache_ratio = Number(field('elite-cache-minimum').value) / 100;
        rules[group].exclusive_max_average_first_token_ms = secondsToMs(Number(field('elite-ttft-maximum').value));
      }
    }
    platformGroupRules[activePlatform] = rules;
    platformGroupPriorities[activePlatform] = priorities;
  }

  function setActiveSection(id) {
    sectionNavLinks.forEach((link) => {
      const active = link.hash === `#${id}`;
      link.classList.toggle('active', active);
      if (active) link.setAttribute('aria-current', 'page');
      else link.removeAttribute('aria-current');
    });
  }

  function updateActiveNav() {
    if (!sectionNav || sectionNavSections.length === 0) return;
    if (navTarget) return;
    const threshold = sectionNav.getBoundingClientRect().bottom + 1;
    const best = sectionNavSections.filter((section) => section.getBoundingClientRect().top <= threshold).at(-1) || sectionNavSections[0];
    setActiveSection(best.id);
  }

  sectionNavLinks.forEach((link) => link.addEventListener('click', () => {
    navTarget = link.hash.slice(1);
    setActiveSection(navTarget);
  }));
  window.addEventListener('hashchange', () => {
    if (!navTarget) updateActiveNav();
  });
  window.addEventListener('scroll', () => { if (!navTarget) updateActiveNav(); }, { passive: true });
  for (const type of ['wheel', 'touchmove']) {
    window.addEventListener(type, () => { navTarget = ''; }, { passive: true });
  }
  window.addEventListener('keydown', (event) => {
    if (['PageDown', 'PageUp', 'Home', 'End', 'ArrowDown', 'ArrowUp', ' '].includes(event.key)) navTarget = '';
  });
  window.addEventListener('resize', updateActiveNav);

  function groupAccounts(groupId) {
    const direction = $('sort-direction').value === 'desc' ? -1 : 1;
    return visibleAccounts().filter((account) => account.group === groupId)
      .sort((a, b) => {
        const aRate = effectiveRate(a);
        const bRate = effectiveRate(b);
        if (aRate === null && bRate === null) return a.id.localeCompare(b.id);
        if (aRate === null) return 1;
        if (bRate === null) return -1;
        return (aRate - bRate) * direction;
      });
  }

  function adoptedRate(account) {
    if (account.rateMode === 'fixed') return { mode: 'fixed', value: account.fixedRate ?? null };
    if (account.rateMode === 'default') return { mode: 'default', value: 1 };
    if (Number.isFinite(account.upstreamRate)) return { mode: 'upstream', value: account.upstreamRate };
    return { mode: 'default', value: 1 };
  }
  const effectiveRate = (account) => adoptedRate(account).value;

  function fallbackStatusText(account) {
    if (!account?.fallback) return '';
    if (account.fallbackLimit === 0 && (!account.fallbackState || account.fallbackState === '已停用')) return '托底已停用';
    return `托底${account.fallbackState || '待命'}`;
  }

  function makeIdentity(account, draggable = false) {
    const identity = document.createElement('div');
    identity.className = 'account-identity';
    if (draggable) {
      const grip = document.createElement('span');
      grip.className = 'account-drag-grip';
      grip.title = '拖动账号到其他分组';
      grip.textContent = '↕';
      identity.append(grip);
    }
    const avatar = document.createElement('span');
    avatar.className = 'avatar-mark';
    avatar.textContent = account.letter || account.name.slice(0, 1).toUpperCase();
    const labels = document.createElement('span');
    const name = document.createElement('strong');
    name.textContent = account.name;
    const id = document.createElement('small');
    const fallback = fallbackStatusText(account);
    id.textContent = `ID ${account.id} · ${platformNames[account.platform] || account.platform} · ${account.type && account.type !== 'apikey' ? '不支持的账号' : 'API Key'}${fallback ? ` · ${fallback}` : ''}`;
    labels.append(name, id);
    if (account.baseUrl) {
      const address = document.createElement('a');
      address.className = 'account-base-url';
      address.href = account.baseUrl;
      address.target = '_blank';
      address.rel = 'noopener noreferrer';
      address.title = account.baseUrl;
      address.textContent = account.baseUrl;
      labels.append(address);
    }
    identity.append(avatar, labels);
    return identity;
  }

  function makeRatePair(account) {
    const pair = document.createElement('div');
    pair.className = 'rate-pair';
    const { mode, value: rate } = adoptedRate(account);
    const source = document.createElement('span');
    source.textContent = { default: '上游不支持', waiting: '上游', upstream: '上游', fixed: '固定' }[mode];
    const value = document.createElement('strong');
    value.textContent = mode === 'waiting' ? '等待获取' : mode === 'default' ? `默认 ${number(rate)}` : number(rate);
    pair.classList.add(mode);
    pair.append(source, value);
    return pair;
  }

  function isUnavailable(account) {
    return account.state === 'unsupported' || monitorEnabled() && !isCallable(account);
  }

  function renderMonitorGroups() {
    const collecting = monitorEnabled() && samplingActive;
    setText('monitor-poll-label', collecting ? `每 ${savedConfig.poll_seconds} 秒采集` : monitorEnabled() ? '等待采样启动' : '采样未启用');
    const monitoredGroups = groups
      .map((group, index) => ({ group, rank: index, members: groupAccounts(group.id) }))
      .filter(({ members }) => members.length > 0);
    const visible = monitoredGroups.flatMap(({ members }) => members);
    if (expandedMonitorAccounts.size) {
      const byID = new Map(visible.map((account) => [account.id, account]));
      for (const id of expandedMonitorAccounts) {
        const account = byID.get(id);
        if (!collecting || !account || monitorWindowHistory(account).length < 2) expandedMonitorAccounts.delete(id);
      }
    }
    renderAccountOverview(visible);
    renderRouteOrder(monitoredGroups.filter(({ group }) => group.callable !== false));
    $('monitor-empty').hidden = monitoredGroups.length > 0;
    $('monitor-group-list').replaceChildren(...monitoredGroups.map(({ group, members }) => {
      const unavailable = members.filter(isUnavailable);
      const normal = members.filter((account) => !isUnavailable(account));
      const card = document.createElement('section');
      card.className = 'monitor-group-card';
      card.dataset.monitorGroup = group.id;
      card.style.setProperty('--group-color', group.color);
      card.style.setProperty('--group-soft', group.soft);
      const header = document.createElement('header');
      const title = document.createElement('h3');
      title.textContent = group.name;
      const count = document.createElement('span');
      count.textContent = group.callable === false ? `${members.length} 个账号 · 不参与自动调用` : `${normal.filter(isCallable).length} / ${members.length} 可调用`;
      header.append(title, count);
      card.append(header);
      if (normal.length) {
        const table = $('monitor-table-template').content.cloneNode(true);
        table.querySelector('table').setAttribute('aria-label', `${group.name}账号监控`);
        table.querySelector('tbody').append(...normal.map((account) => renderMonitorRow(account, collecting)));
        card.append(table);
      } else {
        const empty = document.createElement('p');
        empty.className = 'monitor-group-empty';
        empty.textContent = automationEnabled ? '当前组暂无参与调用的账号' : '暂无可展示账号';
        card.append(empty);
      }
      card.append(renderExceptionArea(unavailable, collecting));
      return card;
    }));
  }

  function renderMonitorRow(account, collecting, unavailable = false) {
    const history = collecting ? monitorWindowHistory(account) : [];
    const currentWindow = collecting ? monitorCurrentWindows(account)[0] : undefined;
    const row = document.createElement('tr');
    const identityCell = document.createElement('td');
    const identity = document.createElement('span');
    identity.className = 'monitor-identity';
    const name = document.createElement('strong');
    name.textContent = account.name;
    const meta = document.createElement('small');
    meta.textContent = `ID ${account.id}`;
    const fallback = fallbackStatusText(account);
    if (fallback) meta.append(' · ', fallback);
    const quality = accountQualityGrade(account, collecting);
    const grade = document.createElement('span');
    grade.className = `quality-grade ${quality.key}`;
    grade.textContent = quality.label;
    grade.title = quality.reason;
    grade.setAttribute('aria-label', `账号质量：${quality.label}，${quality.reason}`);
    meta.append(' · ', grade);
    identity.append(name, meta);
    if (account.baseUrl) {
      const address = document.createElement('a');
      address.className = 'account-base-url';
      address.href = account.baseUrl;
      address.target = '_blank';
      address.rel = 'noopener noreferrer';
      address.title = account.baseUrl;
      address.textContent = account.baseUrl;
      identity.append(address);
    }
    identityCell.append(identity);

    const rateCell = document.createElement('td');
    rateCell.append(makeRatePair(account));

    const scheduleCell = document.createElement('td');
    scheduleCell.append(makeScheduleStatus(account));

    const currentProgressCell = makeMonitorCurrentCell(account, collecting, currentWindow);
    const currentCacheCell = makeMonitorCurrentCacheCell(account, collecting, currentWindow);
    const currentTTFTCell = makeMonitorCurrentTTFTCell(account, collecting, currentWindow);
    const statusCell = document.createElement('td');
    const runtimeState = runtimeGroupState(account);
    if (unavailable) {
      row.className = `exception-row ${runtimeState.key === 'exception' ? 'recoverable' : runtimeState.key}`;
      runtimeState.label = ({ exception: '可自动恢复', manual: '用户手动操作' })[runtimeState.key] || runtimeState.label;
    }
    row.classList.add('monitor-window-row');
    row.dataset.monitorAccountId = account.id;
    const status = document.createElement('button');
    status.type = 'button';
    status.className = `monitor-status ${runtimeState.key}`;
    const statusLabel = document.createElement('span');
    statusLabel.className = 'monitor-status-label';
    statusLabel.textContent = runtimeState.label;
    status.append(statusLabel);
    status.title = `${runtimeState.label} · 点击查看运行详情`;
    status.setAttribute('aria-label', `${account.name}：${runtimeState.label}，查看运行详情`);
    if (automationEnabled && samplingActive && !resetSessionPending &&
      ['paused', 'deprioritized', 'temporary_retry', 'recovery_wait'].includes(account.state) && Number.isFinite(account.diagnostics?.nextRetryAt)) {
      const countdown = document.createElement('span');
      countdown.className = 'monitor-retry-countdown';
      countdown.dataset.retryAt = account.diagnostics.nextRetryAt;
      status.append(countdown);
    }
    status.addEventListener('click', () => showRuntimeDetails(account));
    statusCell.append(status);
    row.append(identityCell, rateCell, scheduleCell, currentProgressCell, currentCacheCell, currentTTFTCell, statusCell);
    const countdown = status.querySelector('.monitor-retry-countdown');
    if (countdown) updateMonitorRetry(countdown);
    const rows = document.createDocumentFragment();
    rows.append(row);
    if (!history.length) return rows;
    const historyRows = history.map((window, index) => makeMonitorHistoryRow(account, collecting, window, index + 1));
    const toggle = historyRows[0].querySelector('.monitor-history-toggle');
    const hiddenRows = historyRows.slice(1);
    if (!hiddenRows.length && toggle) toggle.remove();
    const updateHistory = (expanded) => {
      for (const older of hiddenRows) older.hidden = !expanded;
      if (toggle) {
        toggle.setAttribute('aria-expanded', String(expanded));
        toggle.textContent = `${expanded ? '收起' : '展开'}周期 ${hiddenRows.map((_, index) => index + 2).join('、')}`;
      }
    };
    updateHistory(expandedMonitorAccounts.has(account.id));
    if (toggle) toggle.addEventListener('click', () => {
      const expanded = !expandedMonitorAccounts.has(account.id);
      if (expanded) expandedMonitorAccounts.add(account.id);
      else expandedMonitorAccounts.delete(account.id);
      updateHistory(expanded);
    });
    rows.append(...historyRows);
    return rows;
  }

  const requestTypeName = (type) => ({ sync: '同步', stream: '流式', ws_v2: 'WebSocket v2' })[type] || safeText(type, '未知');
  const tokenMinimum = (value) => Number.isInteger(value) && value > 0 ? `${value >= 1000 && value % 1000 === 0 ? `${value / 1000}K` : value.toLocaleString('en-US')}` : '—';

  function monitorWindowHistory(account) {
    const history = account.diagnostics?.sampling?.history;
    return (Array.isArray(history) ? history : []).filter((window) => Number.isInteger(window?.requests) && window.requests > 0)
      .sort((a, b) => (Date.parse(b.window_end) - Date.parse(a.window_end) || Date.parse(b.recorded_at) - Date.parse(a.recorded_at) || 0))
      .slice(0, 3);
  }

  function monitorCurrentWindows(account) {
    if (['failed', 'unconfirmed', 'timeout', 'skipped'].includes(account.sampleState)) return [];
    const sampling = account.diagnostics?.sampling;
    return sampling ? [{ ...sampling, isCurrent: true }] : [];
  }

  function windowQualityGrade(window) {
    const key = window?.quality_grade;
    return Object.hasOwn(qualityGradeLabels, key) ? key : null;
  }

  function qualityCountText(key, { excellent, good, fair, abnormal, unknown }) {
    if (key === 'pending') return unknown > 0 ? `首字缺失 ${unknown}` : '';
    const counts = [excellent, good, fair, abnormal];
    if (!counts.every(Number.isInteger) || counts.reduce((sum, n) => sum + n, 0) !== qualityWindowSize) return '';
    const qualified = key === 'healthy' ? excellent : key === 'good' ? excellent + good : excellent + good + fair;
    return `${qualified}/${qualityWindowSize} 达标 · 异常 ${abnormal}`;
  }

  function windowQualityCountText(window, key) {
    return qualityCountText(key, { excellent: window.excellent_requests, good: window.good_requests,
      fair: window.fair_requests, abnormal: window.abnormal_requests, unknown: window.unknown_requests });
  }

  function accountQualityGrade(account, collecting) {
    if (!collecting) return { key: 'pending', label: '未采集', reason: '开启监控并完成采样后评估账号质量。' };
    const runtimeGrade = Object.hasOwn(qualityGradeLabels, account.qualityGrade) ? account.qualityGrade : null;
    const previousWindow = monitorWindowHistory(account)[0];
    if (runtimeGrade) {
      const detail = qualityCountText(runtimeGrade, account.qualityCounts || {});
      const reason = detail || (runtimeGrade === 'pending' ? '等待完整窗口的首字样本。' : '最近已完成质量窗口');
      return { key: runtimeGrade, label: qualityGradeLabels[runtimeGrade], reason };
    }
    const previousKey = windowQualityGrade(previousWindow);
    if (previousKey) {
      const reason = windowQualityCountText(previousWindow, previousKey) || '最近已完成质量窗口';
      return { key: previousKey, label: qualityGradeLabels[previousKey], reason };
    }
    const live = account.diagnostics?.sampling;
    if (live && live.window_known !== false && Number(live.requests) < qualityWindowSize) {
      return { key: 'pending', label: '待评估', reason: `当前窗口未完成 ${Number(live.requests) || 0}/${qualityWindowSize} 次有效调用。` };
    }
    return { key: 'pending', label: '待评估', reason: '等待完整窗口的逐请求质量结果。' };
  }

  function makeSamplingExclusions(window) {
    const excluded = document.createElement('small');
    excluded.className = 'monitor-filter-count';
    const small = count(window.excluded_small_requests);
    const unknown = count(window.excluded_unknown_requests);
    const total = Number.isInteger(small) && Number.isInteger(unknown) ? small + unknown : '—';
    excluded.textContent = `剔除 ${total}：小请求 ${small} / 容量未知 ${unknown}`;
    return excluded;
  }

  function windowSampleLabel(window) {
    if (window.isCurrent) return `有效 ${count(window.requests)}/${qualityWindowSize}`;
    if (window.requests !== qualityWindowSize) return `采样 ${window.requests}`;
    const hasCache = Number.isFinite(window.cache_ratio);
    const hasTTFT = Number.isFinite(window.average_first_token_ms) && window.first_token_samples >= qualityWindowSize;
    const mean = hasCache && hasTTFT ? '均值' : hasCache ? '缓存均值' : hasTTFT ? '首字均值' : '';
    return `采样 ${window.requests}${mean ? ` · ${mean} ${qualityAverageSize}` : ''}`;
  }

  function makeMonitorCurrentCell(account, collecting, window) {
    const cell = document.createElement('td');
    cell.className = 'monitor-sample monitor-current-progress';
    if (!collecting) {
      cell.textContent = '—';
      return cell;
    }
    const unknown = window?.window_known === false;
    const progress = document.createElement('span');
    const stateLabel = sampleStateLabel(account.sampleState);
    progress.textContent = stateLabel || (unknown ? '进度未知' : window ? `有效 ${count(window.requests)}/${qualityWindowSize}` : '等待采样');
    cell.append(progress);
    if (window && !unknown && !['failed', 'unconfirmed', 'timeout', 'skipped'].includes(account.sampleState)) cell.append(makeSamplingExclusions(window));
    return cell;
  }

  function makeMonitorCurrentCacheCell(account, collecting, window) {
    const cell = document.createElement('td');
    cell.className = 'monitor-window-cache';
    const cache = document.createElement('div');
    cache.className = 'monitor-cache';
    const unknown = window?.window_known === false;
    const ratio = unknown || (account.sampleState && account.sampleState !== 'collecting') ? null
      : Number.isFinite(window?.cache_ratio) ? window.cache_ratio * 100 : account.sampleState ? null : account.cache;
    const sampleCount = window ? Number(window.requests) || 0 : Number(account.calls) || 0;
    const value = document.createElement('strong');
    value.textContent = !collecting ? '未采集' : Number.isFinite(ratio) && sampleCount > 0 ? `${ratio.toFixed(1)}%` : '—';
    cache.append(value);
    if (collecting && Number.isFinite(ratio) && sampleCount > 0) {
      const meter = document.createElement('span');
      meter.className = 'meter';
      const fill = document.createElement('span');
      fill.style.width = `${Math.max(0, Math.min(100, ratio))}%`;
      meter.append(fill);
      cache.append(meter);
    } else cache.classList.add('unknown');
    cell.append(cache);
    return cell;
  }

  function makeMonitorCurrentTTFTCell(account, collecting, window) {
    const cell = document.createElement('td');
    cell.className = 'monitor-sample monitor-window-ttft';
    if (!collecting) {
      cell.textContent = '未采集';
      return cell;
    }
    const unknown = window?.window_known === false;
    if (account.sampleState && account.sampleState !== 'collecting') {
      cell.textContent = '—';
      return cell;
    }
    const value = Number.isFinite(window?.average_first_token_ms) ? window.average_first_token_ms
      : account.sampleState ? null : account.averageFirstTokenMs;
    const samples = Number.isFinite(window?.first_token_samples) ? window.first_token_samples : account.firstTokenSamples;
    if (!unknown && Number.isFinite(value) && samples > 0) cell.textContent = `${Math.round(value)}ms`;
    else if (!unknown && samples > 0) cell.textContent = `样本不足 ${count(samples)}/${qualityWindowSize}`;
    else cell.textContent = '—';
    return cell;
  }

  function makeMonitorHistoryRow(account, collecting, window, position) {
    const row = document.createElement('tr');
    row.className = 'monitor-history-row';
    row.dataset.historyAccountId = account.id;
    row.dataset.period = String(position);
    row.append(document.createElement('td'), document.createElement('td'), document.createElement('td'),
      makeMonitorPeriodCell(position, window), makeMonitorPeriodCacheCell(account, collecting, window),
      makeMonitorWindowTTFTCell(account, collecting, window), document.createElement('td'));
    return row;
  }

  function makeMonitorPeriodCell(position, window) {
    const periodCell = document.createElement('td');
    periodCell.className = 'monitor-period-cell';
    const label = document.createElement('strong');
    label.className = 'monitor-window-label';
    label.textContent = `周期 ${position}`;
    periodCell.append(label);
    const gradeKey = windowQualityGrade(window) || 'pending';
    const grade = document.createElement('span');
    grade.className = `quality-grade ${gradeKey}`;
    const detail = windowQualityCountText(window, gradeKey);
    grade.textContent = qualityGradeLabels[gradeKey];
    grade.title = detail;
    grade.setAttribute('aria-label', `周期 ${position} 健康状态：${grade.textContent}`);
    periodCell.append(grade);
    if (detail) {
      const counts = document.createElement('small');
      counts.className = 'monitor-window-label';
      counts.textContent = detail;
      periodCell.append(counts);
    }
    if (position === 1) {
      const toggle = document.createElement('button');
      toggle.type = 'button';
      toggle.className = 'monitor-history-toggle';
      toggle.textContent = '展开周期 2、3';
      toggle.setAttribute('aria-expanded', 'false');
      periodCell.append(toggle);
    }
    return periodCell;
  }

  function makeMonitorPeriodCacheCell(account, collecting, window, position) {
    const cacheCell = document.createElement('td');
    cacheCell.className = 'monitor-window-cache';
    const cache = document.createElement('div');
    cache.className = 'monitor-cache';
    const cacheValue = document.createElement('strong');
    const ratio = Number.isFinite(window?.cache_ratio) ? window.cache_ratio * 100 : null;
    cacheValue.textContent = collecting && Number.isFinite(ratio) ? `${ratio.toFixed(1)}%` : '—';
    cache.append(cacheValue);
    if (collecting && Number.isFinite(ratio)) {
      const meter = document.createElement('span');
      meter.className = `meter${ratio < cachePercent(savedQualityGrades().fair.min_cache_ratio) ? ' low' : ''}`;
      const fill = document.createElement('span');
      fill.style.width = `${Math.max(0, Math.min(100, ratio))}%`;
      meter.append(fill);
      cache.append(meter);
    } else cache.classList.add('unknown');
    cacheCell.append(cache);
    if (collecting) cacheCell.append(makeMonitorWindowSampleCell(account, collecting, window));
    return cacheCell;
  }

  function makeMonitorWindowSampleCell(account, collecting, window) {
    const sampleCell = document.createElement('div');
    sampleCell.className = 'monitor-sample monitor-window-sample';
    const sampleCount = Number(window?.requests) || 0;
    const valid = document.createElement('span');
    valid.textContent = !collecting ? '—' : `有效 ${count(sampleCount)}/${qualityWindowSize} · ≥${tokenMinimum(window?.min_input_tokens)}`;
    valid.title = qualityAverageHint;
    sampleCell.append(valid);
    if (collecting) sampleCell.append(makeSamplingExclusions(window));
    return sampleCell;
  }

  function makeMonitorWindowTTFTCell(account, collecting, window) {
    const ttftCell = document.createElement('td');
    ttftCell.className = 'monitor-sample monitor-window-ttft';
    const time = document.createElement('small');
    time.className = 'monitor-window-time';
    const start = new Date(window.window_start);
    const end = new Date(window.window_end);
    const dateOptions = { month: '2-digit', day: '2-digit' };
    const timeOptions = { hour: '2-digit', minute: '2-digit', hour12: false };
    const startDate = start.toLocaleDateString('zh-CN', dateOptions);
    const endDate = end.toLocaleDateString('zh-CN', dateOptions);
    time.textContent = `${startDate} ${start.toLocaleTimeString('zh-CN', timeOptions)}–${startDate === endDate ? '' : `${endDate} `}${end.toLocaleTimeString('zh-CN', timeOptions)}`;
    ttftCell.append(time);
    const ttft = window.average_first_token_ms;
    const ttftSamples = window.first_token_samples;
    if (collecting && Number.isFinite(ttft) && ttftSamples >= qualityWindowSize) {
      const value = document.createElement('span');
      value.textContent = `${Math.round(ttft)}ms`;
      ttftCell.append(value);
    }
    return ttftCell;
  }

  function makeScheduleStatus(account) {
    const badge = document.createElement('span');
    const known = !resetSessionPending && account.resolved && typeof account.schedulable === 'boolean';
    badge.className = `schedule-state ${!known ? 'pending' : account.schedulable ? 'enabled' : 'disabled'}`;
    badge.textContent = !known ? '待同步' : account.schedulable ? '调度中' : '未调度';
    badge.title = !known ? '等待同步宿主调度状态' : account.schedulable ? '宿主调度已开启' : '宿主调度已关闭';
    badge.setAttribute('aria-label', `调度情况：${badge.textContent}`);
    return badge;
  }

  function makeEventAction(action, fallback) {
    const labels = { pause: '暂停调度', paused: '异常停用', priority: '同步优先级', ready: '开放调用', temporary: '临时组暂停',
      group_wait: '等待前序组', collection_wait: '采集未完成', exclusive_wait: '独占等待', unavailable: '宿主不可用', needs_rate: '等待倍率', pending: '异常确认中',
      deprioritize: '降低优先级', restored: '恢复调用', manual_change: '检测人工变更', skipped: '跳过动作',
      temporary_retry: '临时异常重试', account_error: '账号异常', account_repaired: '人工修复', recovery_wait: '等待恢复',
      recovery_trial: '恢复试运行', recovering: '恢复中', recovered: '恢复通过', fallback: '托底恢复', policy_wait: '策略等待',
      manually_disabled: '手动停用', observing: '采样观察', unknown: '状态未知' };
    const badge = document.createElement('span');
    badge.className = 'event-action';
    if (['restored', 'recovered', 'account_repaired'].includes(action)) badge.classList.add('restore');
    else if (['manual_change', 'account_error'].includes(action)) badge.classList.add('danger');
    else if (action === 'skipped') badge.classList.add('warning');
    badge.textContent = labels[action] || fallback || safeText(action, '记录');
    return badge;
  }

  function renderEventPage() {
    const body = $('event-rows');
    const empty = $('event-empty');
    const pagination = $('event-pagination');
    const pageLabel = $('event-page-label');
    const previous = $('event-prev');
    const next = $('event-next');
    if (!body || !empty || !pagination || !pageLabel || !previous || !next) return;
    const filtered = filteredEvents();
    const totalPages = Math.max(1, Math.ceil(filtered.length / eventPageSize));
    eventPage = Math.min(Math.max(1, eventPage), totalPages);
    const pageItems = filtered.slice((eventPage - 1) * eventPageSize, eventPage * eventPageSize).map((event) => {
      const accountID = Number(event.account_id);
      const accountName = typeof event.account_name === 'string' && event.account_name.trim()
        ? event.account_name.trim() : accounts.find((item) => Number(item.id) === accountID)?.name || '账号';
      return { time: event.time, account: accountID > 0 ? `${accountName} · ID ${accountID}` : '系统',
        action: event.action, safeAction: safeText(event.action, '记录'), message: safeText(event.message, '—') };
    });
    if (!sameData(renderedEventRows, pageItems)) {
      body.replaceChildren(...pageItems.map((event) => {
        const row = document.createElement('tr');
        const time = document.createElement('td');
        time.className = 'event-time';
        time.textContent = event.time ? new Date(event.time).toLocaleString('zh-CN', { hour12: false }) : '—';
        const account = document.createElement('td');
        account.className = 'event-account';
        account.textContent = event.account;
        const action = document.createElement('td');
        action.append(makeEventAction(event.action, event.safeAction));
        const message = document.createElement('td');
        message.className = 'event-message';
        message.textContent = event.message;
        row.append(time, account, action, message);
        return row;
      }));
      renderedEventRows = pageItems;
    }
    empty.hidden = pageItems.length > 0;
    if (!pageItems.length && eventLog.length) {
      empty.querySelector('strong').textContent = '没有匹配的记录';
      empty.querySelector('span').textContent = '调整账号、类型或关键词筛选后重试。';
    } else {
      empty.querySelector('strong').textContent = '暂无操作记录';
      empty.querySelector('span').textContent = '启用自动管理或检测到人工变更后，记录会显示在这里。';
    }
    pagination.hidden = filtered.length === 0;
    pageLabel.textContent = `第 ${eventPage} / ${totalPages} 页`;
    previous.disabled = eventPage <= 1;
    next.disabled = eventPage >= totalPages;
  }

  function filteredEvents() {
    const keyword = eventFilters.keyword.trim().toLowerCase();
    return eventLog.filter((event) => {
      if (eventFilters.account && String(event.account_id) !== eventFilters.account) return false;
      if (eventFilters.category && (event.category || 'state') !== eventFilters.category) return false;
      if (!keyword) return true;
      return `${event.action || ''} ${event.message || ''}`.toLowerCase().includes(keyword);
    });
  }

  function renderEvents(events) {
    const incoming = Array.isArray(events) ? events : [];
    const visible = incoming.filter((event) => !hiddenEventKeys.has(eventKey(event))).reverse();
    const changed = !sameData(eventLog, visible);
    if (changed) eventLog = visible;
    renderEventAccountFilter();
    renderEventPage();
    return changed;
  }

  function renderEventAccountFilter() {
    const select = $('event-account-filter');
    if (!select) return;
    const selected = eventFilters.account;
    const ids = [...new Set(eventLog.map((event) => Number(event.account_id)).filter((id) => id > 0))]
      .sort((a, b) => a - b);
    const options = [new Option('全部账号', '')];
    for (const id of ids) {
      const account = accounts.find((item) => Number(item.id) === id);
      options.push(new Option(`${account?.name || '账号'} · ID ${id}`, String(id)));
    }
    select.replaceChildren(...options);
    select.value = options.some((option) => option.value === selected) ? selected : '';
    eventFilters.account = select.value;
  }

  function eventKey(event) {
    return [event?.time || '', event?.account_id || 0, event?.action || '', event?.message || ''].join('|');
  }

  function renderAccountEvents(account) {
    const events = eventLog.filter((event) => String(event.account_id) === account.id).slice(0, accountEventLimit);
    const totalPages = Math.max(1, Math.ceil(events.length / accountEventPageSize));
    accountEventPage = Math.min(Math.max(1, accountEventPage), totalPages);
    const pageEvents = events.slice((accountEventPage - 1) * accountEventPageSize, accountEventPage * accountEventPageSize);
    $('runtime-account-events').replaceChildren(...pageEvents.map((event) => {
      const item = document.createElement('li');
      const heading = document.createElement('div');
      const time = document.createElement('time');
      time.textContent = runtimeTime(Date.parse(event.time));
      heading.append(makeEventAction(event.action), time);
      const message = document.createElement('p');
      message.textContent = safeText(event.message, '—');
      item.append(heading, message);
      return item;
    }));
    $('runtime-account-events-empty').hidden = events.length > 0;
    $('runtime-account-events-pagination').hidden = events.length <= accountEventPageSize;
    setText('runtime-account-events-page-label', events.length ? `共 ${events.length} 条` : '');
    setText('runtime-account-events-page', `第 ${accountEventPage} / ${totalPages} 页`);
    $('runtime-account-events-prev').disabled = accountEventPage <= 1;
    $('runtime-account-events-next').disabled = accountEventPage >= totalPages;
  }

  function editButton(account) {
    const button = document.createElement('button');
    button.className = 'row-edit';
    button.type = 'button';
    button.textContent = '信息修改';
    button.disabled = !configLoaded || busy || !runtimeReady;
    button.addEventListener('click', () => openAccountDialog(account));
    return button;
  }

  function removeButton(account) {
    const button = document.createElement('button');
    button.className = 'row-remove';
    button.type = 'button';
    button.textContent = '删除';
    button.title = '从插件监控列表删除，不删除 Sub2API 源账号';
    button.disabled = !configLoaded || busy || !runtimeReady || automationEnabled;
    button.addEventListener('click', () => {
      if (automationEnabled) return;
      removingAccount = account;
      $('delete-account-title').textContent = `删除账号 ${account.id}`;
      $('delete-account-dialog').showModal();
    });
    return button;
  }

  function accountActions(account) {
    const actions = document.createElement('div');
    actions.className = 'account-actions';
    actions.append(scheduleButton(account), editButton(account), removeButton(account));
    return actions;
  }

  function scheduleButton(account) {
    const button = document.createElement('button');
    const enabled = account.desiredSchedulable !== false;
    button.className = `row-schedule ${enabled ? 'on' : 'off'}`;
    button.type = 'button';
    button.dataset.resolved = String(account.resolved === true);
    button.textContent = enabled ? '停止调用' : '恢复调用';
    button.setAttribute('aria-pressed', String(enabled));
    button.title = enabled ? '保留在当前组，自动管理启用后不参与该组调用' : '允许此账号参与当前组调用';
    button.disabled = !configLoaded || busy || automationEnabled || !account.resolved;
    button.addEventListener('click', async () => {
      if (automationEnabled || busy) return;
      const previous = copy(accounts);
      account.desiredSchedulable = !enabled;
      renderGroups();
      if (!await saveConfig(false)) {
        accounts = previous;
        renderGroups();
      }
    });
    return button;
  }

  function renderAccountRow(account) {
    const row = document.createElement('div');
    row.className = 'account-row';
    enableAccountDrag(row, account);
    row.append(makeIdentity(account, true), makeRatePair(account), accountActions(account));
    return row;
  }

  function resetAccountQualityAfterPlacementChange(account) {
    if (!automationEnabled || !account) return;
    const cleared = clearAccountSession(account);
    Object.assign(account, cleared);
  }

  function showRuntimeDetails(account) {
    detailAccountId = account.id;
    accountEventPage = 1;
    if ($('account-request-slot').firstElementChild) $('runtime-diagnostics').before($('runtime-account-request'));
    resetRequestFields();
    renderRuntimeDetails(account);
    $('runtime-detail-dialog').showModal();
  }

  const unknownErrorCount = '宿主暂不提供，不能统计502';
  const sampleStateLabel = (state) => ({ failed: '采集失败', timeout: '采集超时', skipped: '整轮超时 · 已跳过', unconfirmed: '进度未确认', no_samples: '暂无有效样本' })[state] || '';
  function usageErrorText(metrics, sampleState) {
    if (!metrics || !Number.isInteger(metrics.samples) || metrics.samples < 1) {
      if (['failed', 'timeout', 'skipped'].includes(sampleState)) return '本轮未完成，未统计';
      if (sampleState === 'no_samples') return '当前无用量记录';
      return unknownErrorCount;
    }
    const parts = [];
    if (Number.isInteger(metrics.http_502) && Number.isInteger(metrics.http_5xx)) {
      parts.push(`502 ${metrics.http_502} · 5xx ${metrics.http_5xx}`);
    } else {
      parts.push(unknownErrorCount);
    }
    if (Number.isInteger(metrics.marked_errors)) parts.push(`错误标记 ${metrics.marked_errors}`);
    parts.push(`本轮最近 ${metrics.samples} 条用量 · HTTP 字段 ${count(metrics.http_status_samples)}/${metrics.samples} · 错误标记字段 ${count(metrics.error_flag_samples)}/${metrics.samples}`);
    return parts.join(' · ');
  }
  const count = (value) => Number.isInteger(value) && value >= 0 ? value : '—';
  const runtimeTime = (value) => Number.isFinite(value) ? new Date(value).toLocaleString('zh-CN', { hour12: false }) : '—';
  const duration = (seconds) => {
    const whole = Math.ceil(seconds);
    const hours = Math.floor(whole / 3600);
    const minutes = Math.floor(whole / 60) % 60;
    return `${hours ? `${hours} 小时 ` : ''}${minutes ? `${minutes} 分 ` : ''}${whole % 60 || !hours && !minutes ? `${whole % 60} 秒` : ''}`.trim();
  };

  function renderRuntimeDetails(account) {
    const state = runtimeGroupState(account);
    const status = $('runtime-detail-status');
    $('runtime-detail-title').textContent = `${account.name} · 运行详情`;
    $('runtime-detail-name').textContent = account.name;
    $('runtime-detail-meta').textContent = `ID ${account.id} · ${platformNames[account.platform] || account.platform} · API Key`;
    const baseURL = $('runtime-detail-base-url');
    if (account.baseUrl) {
      baseURL.href = account.baseUrl;
      baseURL.textContent = account.baseUrl;
      baseURL.title = account.baseUrl;
    } else {
      baseURL.removeAttribute('href');
      baseURL.textContent = '未提供';
      baseURL.removeAttribute('title');
    }
    $('runtime-detail-avatar').textContent = account.letter || account.name.slice(0, 1).toUpperCase();
    status.textContent = state.label;
    status.className = `runtime-detail-status ${state.key}`;
    renderAccountEvents(account);
    $('runtime-account-request').hidden = false;
    renderAccountRequest();
    const group = groupFor(account.group);
    const configuredPriority = groupPriority(account.group, account.platform);
    const fallback = fallbackStatusText(account);
    $('runtime-detail-group').textContent = `${group.name}${group.alwaysOn ? ' · 独立并行' : ''}${fallback ? ` · ${fallback}` : ''}`;
    $('runtime-detail-host').textContent = previewMode && account.resolved
      ? `实际调度${account.schedulable ? '开启' : '关闭'}${account.availability ? ` · ${account.availability}` : ''}`
      : !automationEnabled ? '未启用管理，调度由宿主控制'
      : resetSessionPending || !account.resolved ? '等待同步宿主状态'
        : account.availability || (account.state === 'account_error' ? '宿主账号状态为 error'
          : account.state === 'unavailable' ? account.reason || '宿主暂不可调用' : '未报告宿主异常');
    const rate = makeRatePair(account);
    $('runtime-detail-rate').textContent = [...rate.children].map((part) => part.textContent).join(' · ');
    $('runtime-detail-priority').textContent = `当前 ${!resetSessionPending && account.resolved && Number.isFinite(account.priority) ? account.priority : '待同步'} · 配置 ${configuredPriority}`;
    const collecting = monitorEnabled() && samplingActive;
    const rule = currentRule(account.group, account.platform);
    const grade = accountQualityGrade(account, collecting);
    const quality = $('runtime-detail-quality-grade');
    quality.textContent = grade.label;
    quality.className = `quality-grade ${grade.key}`;
    setText('runtime-detail-quality-basis', grade.reason);
    const live = account.diagnostics?.sampling;
    const samplingLabel = sampleStateLabel(account.sampleState);
    const cacheRatio = account.sampleState ? Number.isFinite(live?.cache_ratio) ? live.cache_ratio * 100 : null : account.cache;
    const cache = Number.isFinite(cacheRatio) ? `${cacheRatio.toFixed(1)}%` : '—';
    setText('runtime-detail-sampling', !collecting ? '未采集' : samplingLabel || (live?.window_known
      ? `有效 ${count(live.requests)}/${qualityWindowSize}` : '等待采样'));
    $('runtime-detail-cache').textContent = !collecting ? '未采集' : samplingLabel ? '—' : `${cache} · ${(account.sampleState ? live?.requests : account.calls) || 0} 次`;
    const ttftLimit = account.firstTokenLimitReached ? ' · 已达 5000 条扫描上限' : '';
    const ttftSamples = (account.sampleState ? live?.first_token_samples : account.firstTokenSamples) || 0;
    const ttftSampleProgress = `${ttftSamples} / ${qualityWindowSize}`;
    const decisionAverage = account.sampleState ? live?.average_first_token_ms : account.averageFirstTokenMs;
    const ttftReady = Number.isFinite(decisionAverage) && (account.sampleState ? ttftSamples > 0 : ttftSamples >= qualityWindowSize);
    $('runtime-detail-ttft').textContent = !collecting ? '未采集' : samplingLabel ? '—' : ttftReady
      ? `${Math.round(decisionAverage)} ms · 当前窗口均值 · ${ttftSampleProgress}${ttftLimit}` : `样本不足 · ${ttftSampleProgress}${ttftLimit}`;
    setText('runtime-detail-filter', collecting ? `≥${tokenMinimum(account.minimumInputTokens ?? rule.min_input_tokens)} Token` : '未采集');
    const reason = collecting ? account.reason || account.availability : '';
    $('runtime-detail-reason').textContent = reason || '当前状态没有异常说明。';
    const syncError = monitorEnabled() && !resetSessionPending ? account.syncError || '' : '';
    setText('runtime-detail-error', syncError);
    $('runtime-sync-error').hidden = !syncError;
    const recovery = $('runtime-detail-recovery');
    recovery.textContent = recoveryText(account);
    recovery.parentElement.hidden = !recovery.textContent;
    const runtime = collecting ? account.diagnostics : null;
    const checkQuality = !group.alwaysOn && group.callable !== false;
    $('runtime-diagnostics').hidden = !runtime;
    setText('runtime-detail-error-requests', usageErrorText(runtime?.usageErrors, account.sampleState));
    setText('runtime-detail-recovery-failure', runtime ? recoveryFailureLabel(runtime.recoveryFailureKind) : '—');
    setText('runtime-detail-status-since', runtimeTime(runtime?.statusSince));
    setText('runtime-detail-failure-kind', runtime ? ({ temporary: '宿主临时异常', quality: '质量异常', account: '账号异常', policy: '策略限制' })[runtime.failureKind] || '无' : '—');
    setText('runtime-detail-failure-counts', `${count(runtime?.failureCount)} / ${count(runtime?.temporaryFailures)}`);
    setText('runtime-detail-recovery-counts', `${count(runtime?.recoveryAttempts)} / ${count(runtime?.recoveryFailures)}`);
    setText('runtime-detail-last-failure', runtimeTime(runtime?.lastFailureAt));
    setText('runtime-detail-last-attempt', runtimeTime(runtime?.lastRecoveryAttemptAt));
    setText('runtime-detail-degradation', runtime && Number.isInteger(runtime.tier) ? `${runtime.tier} 级 · 仅影响重试间隔，不改组或优先级` : '—');
    setText('runtime-detail-recovery-start', runtimeTime(runtime?.recoveryStartedAt));
    const instantWindow = runtime?.sampling || {};
    const instantConfig = rule.instant_eviction_enabled
      ? `${instantWindow.instant_window || rule.instant_eviction_samples} 次窗口 · 命中 ${instantWindow.instant_hits || rule.instant_eviction_hits} 次 · 缓存 <${Number(((instantWindow.instant_cache_ratio ?? rule.instant_eviction_cache_ratio) * 100).toFixed(1))}% · 首字 >${instantWindow.instant_ttft_ms || rule.instant_eviction_ttft_ms}ms`
      : '未启用';
    const instant = runtime ? `实时 ${instantConfig}${runtime.instantTrigger ? ` · 已触发：${runtime.instantTrigger}` : ''}` : '';
    setText('runtime-detail-quality-windows', !runtime ? '—' : checkQuality
      ? `异常 ${count(runtime.badWindows)} / ${confirmWindows(rule.trigger_samples)} · 恢复需 1 个完整非异常窗口 · ${instant}`
      : group.alwaysOn ? '常用组不执行质量规则' : '临时组不参与调用');
    renderQualityWindows(account, collecting && group.callable !== false, rule, checkQuality);
    renderInstantEviction(runtime?.sampling, runtime?.instantTrigger);
    $('runtime-detail-error-requests').title = runtime?.usageErrors ? '仅统计宿主已返回的用量记录，不含未记入用量的请求；502 包含在 5xx 内。' : '';
    updateDetailRetry(account);
    renderRetryTimeline(runtime);
  }

  function resetRequestFields() {
    const current = submittingRequest || runtimeAccountRequest;
    const previous = String(current?.account_id) === requestAccountID() ? current : null;
    requestValidation = '';
    requestMode = previous?.mode === 'dubias' ? 'dubias' : '';
    setField('dubias-samples', ['submitting', 'running'].includes(previous?.state) && previous.samples === 3 ? 3 : 1);
    setField('runtime-account-request-model', previous?.model || '');
    setField('runtime-account-request-prompt', '');
  }

  function requestAccountID() {
    return $('account-request-dialog').open ? $('request-account-select').value : detailAccountId;
  }

  function updateRequestAccounts(opening = false) {
    const select = $('request-account-select');
    const saved = new Set(savedConfig?.account_ids?.map(String));
    const choices = accounts.filter((account) => saved.has(account.id) && account.type === 'apikey');
    const labels = choices.map((account) => `${account.name} · #${account.id} · ${platformNames[account.platform] || account.platform}`);
    if (!opening && select.options.length === choices.length + 1 &&
        choices.every((account, i) => select.options[i + 1].value === account.id && select.options[i + 1].text === labels[i])) return;
    const previous = opening ? String((submittingRequest || runtimeAccountRequest)?.account_id || '') : select.value;
    const hint = choices.length ? '选择要发送请求的账号' : '暂无可用的 API Key 账号';
    select.replaceChildren(new Option(hint, ''), ...choices.map((account, i) => new Option(labels[i], account.id)));
    select.disabled = !choices.length;
    // Never switch the target of an existing draft as a side effect of polling.
    if (choices.some((account) => account.id === previous)) select.value = previous;
    else if (opening && choices.length === 1) select.value = choices[0].id;
  }

  function openAccountRequest() {
    // Both entry points share the same form, pending command and sandboxed preview.
    const form = $('runtime-account-request');
    $('account-request-slot').append(form);
    form.hidden = false;
    updateRequestAccounts(true);
    $('account-request-dialog').showModal();
    resetRequestFields();
    renderAccountRequest();
  }

  function renderFingerprint(result) {
    const panel = $('dubias-result');
    const report = result?.state === 'done' && result.fingerprint;
    if (!report?.matches?.length) {
      panel.hidden = true;
      delete panel.dataset.token;
      $('dubias-matches').replaceChildren();
      return;
    }
    if (!panel.hidden && panel.dataset.token === result.token) return;
    panel.dataset.token = result.token;
    const full = result.samples === 3 && result.completed === 3;
    const confidence = full && Number.isFinite(report.confidence) ? report.confidence : null;
    setText('dubias-summary', full ? '上次完整检测 · 候选排名' : '上次快速检测 · 初步排名');
    if (confidence !== null) {
      const percent = confidence > 0.999 ? '>99.9%' : `${(confidence * 100).toFixed(1)}%`;
      setText('dubias-confidence', `首位库内置信度 ${percent}`);
    } else {
      setText('dubias-confidence', full ? '本轮无校准置信度' : '单次检测不提供置信度');
    }
    const date = safeText(report.bank_version, '').split('T')[0];
    setText('dubias-source', `请求模型 ${safeText(result.model)} · ${result.completed} 份有效样本 · 指纹库 ${date}`);
    $('dubias-matches').replaceChildren(...report.matches.map((match) => {
      const row = document.createElement('li');
      const name = document.createElement('span');
      const score = document.createElement('span');
      name.textContent = safeText(match.model);
      score.textContent = Number.isFinite(match.score) ? match.score.toFixed(3) : '—';
      row.append(name, score);
      return row;
    }));
    panel.hidden = false;
  }

  function renderAccountRequest() {
    const current = submittingRequest || runtimeAccountRequest;
    const accountID = requestAccountID();
    const dubias = requestMode === 'dubias';
    const result = current && String(current.account_id) === accountID && (current.mode || '') === requestMode ? current : null;
    const running = ['submitting', 'running'].includes(current?.state);
    const labels = { submitting: '提交中…', running: '请求中…', done: '已完成', failed: dubias ? '检测失败' : '请求失败' };
    if (dubias && result?.state === 'running') labels.running = `检测中 · 已完成 ${result.completed || 0}/${result.samples}`;
    setText('runtime-account-request-state', result ? labels[result.state] : running ? '已有请求执行中' : '未发送');
    $('request-mode-custom').setAttribute('aria-pressed', String(!dubias));
    $('request-mode-dubias').setAttribute('aria-pressed', String(dubias));
    $('custom-request-options').hidden = dubias;
    $('dubias-options').hidden = !dubias;
    $('dubias-samples').disabled = running;
    $('runtime-account-request-model').disabled = running;
    $('runtime-account-request-model').placeholder = dubias ? '留空使用该账号首个可用文本模型' : '留空使用该账号首个可用模型';
    const button = $('runtime-account-request-send');
    const account = accounts.find((item) => item.id === accountID);
    const unavailable = !runtimeReady ? '请先启动插件并等待运行状态就绪。'
      : !savedBridgeConfig?.admin_url ? '请先在「管理连接与运行状态」中保存管理连接。'
      : accountID && account?.type !== 'apikey' ? '请等待宿主确认该账号为 API Key 账号。'
      : dubias && accountID && account?.platform !== 'openai' ? 'Dubias 指纹仅支持 OpenAI Chat Completions 文本账号。'
      : !accountID && $('request-account-select').disabled ? '请在「账号管理」添加 API Key 账号，等宿主识别后再试。' : '';
    button.disabled = busy || running || !accountID || Boolean(unavailable);
    const times = $('dubias-samples').value === '3' ? '最多 3 次' : '1 次';
    setText('runtime-account-request-send', running ? '请求中…' : dubias ? `开始检测 · ${times}` : '发送请求');
    button.title = unavailable || (!accountID ? '请先选择账号' : '');
    const error = requestValidation || safeText(result?.error, '') || unavailable;
    $('runtime-account-request-error').hidden = !error;
    setText('runtime-account-request-error', error);
    renderFingerprint(dubias ? result : null);
    const preview = $('runtime-account-request-preview');
    if (!dubias && result?.state === 'done' && result.html) {
      if (preview.dataset.token !== result.token) {
        preview.srcdoc = result.html;
        preview.dataset.token = result.token;
      }
      preview.hidden = false;
    } else if (preview.hasAttribute('srcdoc')) {
      preview.hidden = true;
      preview.removeAttribute('srcdoc');
      delete preview.dataset.token;
    }
  }

  async function sendAccountRequest() {
    const accountID = requestAccountID();
    if (!accountID || $('runtime-account-request-send').disabled || busy) return;
    const dubias = requestMode === 'dubias';
    const prompt = dubias ? '' : $('runtime-account-request-prompt').value.trim();
    if (!dubias && !prompt) {
      requestValidation = '请填写自定义提示词。';
      renderAccountRequest();
      $('runtime-account-request-prompt').focus();
      return;
    }
    requestValidation = '';
    const draft = {
      account_id: Number(accountID),
      model: $('runtime-account-request-model').value.trim(),
      token: crypto.getRandomValues(new Uint32Array(4)).join('-'),
      ...(dubias ? { mode: 'dubias', samples: Number($('dubias-samples').value) } : { prompt }),
    };
    submittingRequest = { account_id: draft.account_id, token: draft.token, model: draft.model,
      mode: draft.mode, samples: draft.samples, state: 'submitting' };
    const previousToken = runtimeAccountRequest?.previousToken ?? runtimeAccountRequest?.token;
    busy = true;
    renderAccountRequest();
    try {
      // Never include unsaved connection fields or rule drafts in a one-shot command.
      await request('config.save', { config: { ...savedBridgeConfig, account_request: draft } });
      if (runtimeAccountRequest?.token !== draft.token) {
        runtimeAccountRequest = { ...submittingRequest, previousToken, state: 'running' };
      }
    } catch (error) {
      if (runtimeAccountRequest?.token !== draft.token) {
        runtimeAccountRequest = { ...submittingRequest, previousToken, state: 'failed', error: error.message || '请求提交失败。' };
      }
    } finally {
      // Discard a status read that began before the save finished.
      if (statusBusy) samplingRevision++;
      submittingRequest = null;
      busy = false;
      updateAddAccountControls();
      if ($('runtime-detail-dialog').open || $('account-request-dialog').open) renderAccountRequest();
      refreshStatus();
    }
  }

  function renderRetryTimeline(runtime) {
    const next = runtime?.nextRetryAt;
    const events = [
      [runtime?.lastFailureAt, '最近故障'],
      [runtime?.lastRecoveryAttemptAt, '最近恢复尝试'],
      [runtime?.recoveryStartedAt, '试运行开始 · 等待一个完整质量窗口'],
      [runtime?.trial ? null : next, Date.now() >= next ? '重试已到期 · 等待调度' : '预计重试'],
    ].filter(([at]) => Number.isFinite(at)).sort(([left], [right]) => left - right);
    $('runtime-retry-timeline').hidden = events.length === 0;
    $('runtime-retry-timeline-list').replaceChildren(...events.map(([at, label]) => {
      const row = document.createElement('li');
      const heading = document.createElement('strong');
      heading.textContent = label;
      if (at === next && !runtime.trial) heading.id = 'runtime-retry-timeline-next';
      const detail = document.createElement('p');
      detail.textContent = `${runtimeTime(at)}${runtime.tier > 0 ? ` · 当前退避 ${runtime.tier} 级` : ''}`;
      row.append(heading, detail);
      return row;
    }));
  }

  function recoveryFailureLabel(kind) {
    return ({ quality_window: '质量窗口未达标', host: '宿主状态未恢复', permission: '权限不足',
      manual: '人工中止', unknown: '其他原因' })[kind] || '无';
  }

  function renderInstantEviction(sampling, trigger) {
    const section = $('runtime-instant-eviction');
    const samples = Array.isArray(sampling?.instant_samples) ? sampling.instant_samples : [];
    section.hidden = samples.length === 0 && !trigger;
    setText('runtime-instant-reason', trigger ? safeText(trigger) : '最近滚动窗口样本');
    $('runtime-instant-samples').replaceChildren(...samples.map((sample) => {
      const item = document.createElement('li');
      const cache = Number.isFinite(sample.cache_ratio) ? `${(sample.cache_ratio * 100).toFixed(1)}%` : '未知';
      const ttft = Number.isInteger(sample.first_token_ms) ? `${sample.first_token_ms} ms` : '首字缺失';
      item.textContent = `缓存 ${cache} · 首字 ${ttft}`;
      return item;
    }));
  }

  function renderQualityWindows(account, collecting, rule, checkQuality) {
    const section = $('runtime-quality');
    const sampled = collecting ? account : {};
    const history = monitorWindowHistory(sampled);
    const current = monitorCurrentWindows(sampled);
    const scanLimitReached = sampled.diagnostics?.scanLimitReached === true;
    section.hidden = history.length === 0 && current.length === 0 && !scanLimitReached;
    $('runtime-quality-scan-limit').hidden = !scanLimitReached;
    $('runtime-quality-windows').replaceChildren(...history.map(makeRuntimeWindow));
    $('runtime-quality-empty').hidden = history.length > 0;
    $('runtime-quality-current').hidden = current.length === 0;
    const sampling = current[0];
    setText('runtime-quality-current-summary', sampling ? `当前采样 · ${sampling.window_known === false ? '进度未知' : `${count(sampling.requests)}/${qualityWindowSize}`}` : '当前采样');
    $('runtime-quality-current-windows').replaceChildren(...current.map((window, index) => {
      const entry = makeRuntimeWindow(window, index);
      if (checkQuality) {
        const progress = document.createElement('p');
        progress.textContent = `连续异常 ${count(window.bad_windows)}/${confirmWindows(rule.trigger_samples)} · 恢复需 1 个完整非异常窗口`;
        const evaluated = document.createElement('p');
        evaluated.textContent = `最近评估 ${runtimeTime(Date.parse(window.last_evaluated_at))}`;
        entry.append(progress, evaluated);
      }
      return entry;
    }));
  }

  function makeRuntimeWindow(window, index) {
    const entry = document.createElement('li');
    const heading = document.createElement('strong');
    const unknown = window.isCurrent && window.window_known === false;
    const gradeKey = windowQualityGrade(window) || 'pending';
    const result = window.isCurrent ? unknown ? '未知' : '采样中' : qualityGradeLabels[gradeKey];
    heading.className = `monitor-window-label ${window.isCurrent ? 'unknown' : gradeKey}`;
    heading.textContent = `${window.isCurrent ? '当前窗口' : `窗口 ${index + 1}`} · ${result}`;
    entry.append(heading);
    if (!window.isCurrent) {
      const time = document.createElement('p');
      time.className = 'runtime-window-line runtime-window-time';
      time.textContent = runtimeTime(Date.parse(window.window_start));
      entry.append(time);
    }
    const details = document.createElement('p');
    details.className = 'runtime-window-line runtime-window-progress';
    if (unknown) {
      details.textContent = '进度与剔除数未知';
    } else {
      const sample = document.createElement('span');
      sample.textContent = `${windowSampleLabel(window)} · ≥${tokenMinimum(window.min_input_tokens)}`;
      const excluded = makeSamplingExclusions(window);
      excluded.className += ' runtime-window-exclusions';
      details.append(sample, ' · ', excluded);
    }
    if (!window.isCurrent && window.requests === qualityWindowSize) details.title = qualityAverageHint;
    entry.append(details);
    if (unknown) {
      const note = document.createElement('p');
      note.className = 'runtime-window-line';
      note.textContent = '未完整扫描至封窗边界';
      entry.append(note);
    } else {
      if (!window.isCurrent) {
        const counts = windowQualityCountText(window, gradeKey);
        if (counts) {
          const grade = document.createElement('p');
          grade.className = 'runtime-window-line runtime-window-grade';
          grade.textContent = `${result} · ${counts}`;
          entry.append(grade);
        }
      }
      const metrics = document.createElement('p');
      metrics.className = 'runtime-window-line runtime-window-metrics';
      const ratio = Number.isFinite(window.cache_ratio) ? `${(window.cache_ratio * 100).toFixed(1)}%` : '—';
      const required = window.isCurrent ? qualityWindowSize : window.requests;
      const ttft = Number.isFinite(window.average_first_token_ms) && window.first_token_samples >= required
        ? `${Math.round(window.average_first_token_ms)} ms` : `样本不足 ${count(window.first_token_samples)}/${required}`;
      metrics.textContent = `缓存 ${ratio} · 首字 ${ttft}`;
      entry.append(metrics);
      const statistics = document.createElement('p');
      statistics.className = 'runtime-window-line runtime-window-statistics';
      statistics.textContent = windowStatisticsText(window);
      entry.append(statistics, makeWindowTokenBreakdown(window));
      const models = makeWindowModels(window);
      if (models) entry.append(models);
    }
    if (window.reason) {
      const reason = document.createElement('p');
      reason.className = 'runtime-window-line';
      reason.textContent = safeText(window.reason, '');
      entry.append(reason);
    }
    return entry;
  }

  function compactNumber(value) {
    if (!Number.isFinite(value) || value < 0) return '—';
    if (value >= 1e6) return `${(value / 1e6).toFixed(value >= 1e7 ? 0 : 1)}M`;
    if (value >= 1e3) return `${(value / 1e3).toFixed(value >= 1e4 ? 0 : 1)}K`;
    return String(Math.round(value));
  }

  function windowTokens(window) {
    const input = Number(window.input_tokens);
    const output = Number(window.output_tokens);
    const creation = Number(window.cache_creation_tokens);
    const read = Number(window.cache_read_tokens);
    if (![input, output, creation, read].every((value) => Number.isFinite(value) && value >= 0)) {
      return { input: null, output: null, creation: null, read: null, total: null };
    }
    return { input, output, creation, read, total: input + output + creation + read };
  }

  function windowStatisticsText(window) {
    const tokens = windowTokens(window);
    const actual = Number.isFinite(window.actual_cost) ? `$${window.actual_cost.toFixed(4)}` : '—';
    const reference = Number.isFinite(window.total_cost) ? `$${window.total_cost.toFixed(4)}` : '—';
    const averageDuration = window.duration_samples > 0 ? window.duration_ms / window.duration_samples : null;
    const speed = window.duration_samples > 0 && window.duration_ms > 0 && Number.isFinite(tokens.output)
      ? tokens.output / (window.duration_ms / 1000) : null;
    const average = averageDuration === null ? '—' : `${Math.round(averageDuration)}ms`;
    const speedText = speed === null ? '样本不足' : speed >= 1000 ? `${(speed / 1000).toFixed(1)}k tok/s` : `${speed.toFixed(1)} tok/s`;
    const speedLabel = window.duration_samples > 0 && window.duration_samples < window.requests ? '（部分耗时样本）' : '';
    return `Token ${compactNumber(tokens.total)} · 平均耗时 ${average} · 速度 ${speedText}${speedLabel} · 参考 ${reference} / 实际 ${actual}`;
  }

  function makeWindowTokenBreakdown(window) {
    const tokens = windowTokens(window);
    const detail = document.createElement('p');
    detail.className = 'runtime-window-line runtime-window-token-detail';
    detail.textContent = `输入 ${compactNumber(tokens.input)} · 输出 ${compactNumber(tokens.output)} · 缓存写入 ${compactNumber(tokens.creation)} · 缓存读取 ${compactNumber(tokens.read)}`;
    detail.title = 'Token 为本质量窗口内全部有效请求的累计值；速度按输出 Token / 平均请求耗时计算。';
    return detail;
  }

  function makeWindowModels(window) {
    const models = Array.isArray(window.models) ? window.models : [];
    if (!models.length) return null;
    const usage = document.createElement('div');
    usage.className = 'runtime-window-models';
    const heading = document.createElement('p');
    heading.textContent = '模型调用 · 全量统计';
    usage.append(heading);
    for (const model of models) {
      const row = document.createElement('div');
      row.className = 'runtime-window-model';
      const label = document.createElement('p');
      label.textContent = `${safeText(model.model, '未知模型')} · ${requestTypeName(model.request_type)} · ${count(model.requests)} 次有效`;
      const metrics = document.createElement('p');
      const ratio = Number.isFinite(model.cache_ratio) ? `${(model.cache_ratio * 100).toFixed(1)}%` : '—';
      const ttft = Number.isFinite(model.average_first_token_ms) && model.first_token_samples > 0
        ? `${Math.round(model.average_first_token_ms)} ms（${count(model.first_token_samples)}/${count(model.requests)}）`
        : `均值未知（${count(model.first_token_samples)}/${count(model.requests)}）`;
      metrics.textContent = `缓存 ${ratio} · 首字 ${ttft}`;
      const tokens = windowTokens(model);
      const speed = model.duration_samples > 0 && model.duration_ms > 0 && Number.isFinite(Number(model.output_tokens))
        ? Number(model.output_tokens) / (model.duration_ms / 1000) : null;
      const stats = document.createElement('p');
      const speedText = speed === null ? '样本不足' : speed >= 1000 ? `${(speed / 1000).toFixed(1)}k tok/s` : `${speed.toFixed(1)} tok/s`;
      stats.textContent = `Token ${compactNumber(tokens.total)} · 平均 ${model.duration_samples > 0 ? `${Math.round(model.duration_ms / model.duration_samples)}ms` : '—'} · 速度 ${speedText}`;
      row.append(label, metrics, stats);
      usage.append(row);
    }
    return usage;
  }

  function updateDetailRetry(account) {
    const runtime = monitorEnabled() && samplingActive ? account?.diagnostics : null;
    let text = '—';
    if (Number.isFinite(runtime?.nextRetryAt)) {
      const seconds = (runtime.nextRetryAt - Date.now()) / 1000;
      setText('runtime-retry-timeline-next', seconds > 0 ? '预计重试' : '重试已到期 · 等待调度');
      const start = Math.max(...[runtime.lastFailureAt, runtime.lastRecoveryAttemptAt, runtime.statusSince]
        .filter((at) => Number.isFinite(at) && at < runtime.nextRetryAt));
      const interval = Number.isFinite(start) && account.state !== 'recovery_wait'
        ? ` · 本次等待 ${duration((runtime.nextRetryAt - start) / 1000)}` : '';
      text = `${runtimeTime(runtime.nextRetryAt)} · ${seconds > 0 ? `还剩 ${duration(seconds)}` : '已到期'}${interval}`;
    }
    setText('runtime-detail-next-retry', text);
  }

  function updateMonitorRetry(countdown) {
    const seconds = (Number(countdown.dataset.retryAt) - Date.now()) / 1000;
    countdown.textContent = seconds > 0 ? `重试剩余 ${duration(seconds)}` : '重试已到期';
    const status = countdown.parentElement;
    const label = status.querySelector('.monitor-status-label').textContent;
    status.title = `${label} · ${countdown.textContent} · 点击查看运行详情`;
    const accountName = status.closest('tr').querySelector('.monitor-identity strong').textContent;
    status.setAttribute('aria-label', `${accountName}：${label}，${countdown.textContent}，查看运行详情`);
  }

  function recoveryText(account) {
    if (!automationEnabled) return '';
    if (account.state === 'account_error') return '需人工检查账号凭证或配置；插件不会自动清除宿主账号错误。';
    if (account.state === 'manual_change') return `当前调度：${account.schedulable ? '开启' : '关闭'} · 本轮由人工控制，插件不自动修改`;
    if (account.group === 'temporary') return `当前调度：${account.schedulable ? '开启' : '关闭'} · 临时组不参与自动调用`;
    if (account.state === 'recovery_wait') return '重试已到期，正在等待前序普通组；暂不开始试运行。';
    if (account.diagnostics?.trial) {
      return `按原组配置优先级 ${groupPriority(account.group, account.platform)} 试运行；较低兜底组保持开启，确认恢复后才退出兜底。`;
    }
    if (account.state === 'temporary_retry') return '临时异常退避中；到期后自动重试。';
    if (account.state === 'paused') return '质量异常退避中；到期且前序组不可用时按原组优先级试运行。';
    return '';
  }

  function renderExceptionArea(exceptions, collecting) {
    const details = document.createElement('section');
    details.className = exceptions.length ? 'exception-area has-exceptions' : 'exception-area';
    const summary = document.createElement('h4');
    const icon = document.createElement('span');
    icon.className = 'exception-alert-icon';
    icon.textContent = '!';
    icon.setAttribute('aria-hidden', 'true');
    const heading = document.createElement('span');
    heading.className = 'exception-heading';
    const title = document.createElement('strong');
    title.textContent = '不可调用区';
    const note = document.createElement('small');
    note.textContent = exceptions.length ? `${exceptions.length} 个账号需要关注` : '当前没有需要关注的账号';
    heading.append(title, note);
    const count = document.createElement('span');
    count.className = 'exception-count';
    count.textContent = String(exceptions.length);
    summary.append(icon, heading, count);
    summary.setAttribute('aria-label', `不可调用区，${exceptions.length} 个账号`);
    details.append(summary);
    if (!exceptions.length) {
      const empty = document.createElement('p');
      empty.className = 'monitor-group-empty';
      empty.textContent = '暂无不可调用账号';
      details.append(empty);
    }
    if (exceptions.length) {
      const table = $('monitor-table-template').content.cloneNode(true);
      table.querySelector('table').setAttribute('aria-label', '不可调用账号监控');
      table.querySelector('tbody').append(...exceptions.map((account) => renderMonitorRow(account, collecting, true)));
      details.append(table);
    }
    return details;
  }

  function renderGroup(group, index) {
    const section = document.createElement('article');
    section.className = 'group-section';
    section.dataset.groupId = group.id;
    section.style.setProperty('--group-color', group.color);
    section.style.setProperty('--group-soft', group.soft);
    const manageable = groupAccounts(group.id);
    const header = document.createElement('div');
    header.className = 'group-header';

    const title = document.createElement('div');
    title.className = 'group-title';
    const order = document.createElement('span');
    order.className = 'group-order-number';
    order.textContent = String(index + 1).padStart(2, '0');
    const titleText = document.createElement('div');
    const heading = document.createElement('h3');
    heading.textContent = group.name;
    const note = document.createElement('p');
    note.textContent = group.callable === false ? '不参与调用 · 自动管理时关闭调度' : group.alwaysOn ? '持续开启 · 宿主临时状态自动恢复' : '前序组无可用账号后调用';
    titleText.append(heading, note);
    title.append(order, titleText);

    const priority = document.createElement('span');
    priority.className = 'group-badge';
    priority.textContent = `优先级 ${groupPriority(group.id)}`;

    const availability = document.createElement('div');
    availability.className = 'group-availability';
    availability.textContent = `${manageable.length} 个账号`;

    const actions = document.createElement('div');
    actions.className = 'group-actions';
    const expand = document.createElement('button');
    expand.className = 'expand-button';
    expand.type = 'button';
    expand.dataset.expanded = 'true';
    expand.setAttribute('aria-label', `折叠${group.name}`);
    actions.append(expand);
    header.append(title, priority, availability, actions);

    const content = document.createElement('div');
    content.className = 'group-content';
    content.id = `group-content-${group.id}`;
    content.hidden = collapsedGroups.has(group.id);
    expand.dataset.expanded = String(!content.hidden);
    expand.setAttribute('aria-controls', content.id);
    expand.setAttribute('aria-expanded', String(!content.hidden));
    expand.setAttribute('aria-label', `${content.hidden ? '展开' : '折叠'}${group.name}`);
    for (const account of manageable) content.append(renderAccountRow(account));
    if (manageable.length === 0) {
      const empty = document.createElement('p');
      empty.className = 'empty-group';
      empty.textContent = group.callable === false ? '新添加的账号默认放在这里；拖入调用组后才参与调用。' : '当前组暂无账号。';
      content.append(empty);
    }
    expand.addEventListener('click', () => {
      content.hidden = !content.hidden;
      if (content.hidden) collapsedGroups.add(group.id);
      else collapsedGroups.delete(group.id);
      expand.dataset.expanded = String(!content.hidden);
      expand.setAttribute('aria-expanded', String(!content.hidden));
      expand.setAttribute('aria-label', `${content.hidden ? '展开' : '折叠'}${group.name}`);
    });
    section.append(header, content);
    const summary = document.createElement('p');
    summary.className = 'group-settings-summary';
    const rule = currentRule(group.id);
    summary.textContent = group.callable === false ? '不参与调用 · 自动管理时关闭调度 · 优先级 99'
      : group.alwaysOn ? `独立并行 · 重试基准 ${rule.cooldown_seconds} 秒 · 优先级 ${groupPriority(group.id)}`
        : `连续 ${confirmWindows(rule.trigger_samples)} 个完整异常窗口停用 · 1 个完整非异常窗口恢复 · 实时 ${rule.instant_eviction_enabled ? `${rule.instant_eviction_samples} 次窗口命中 ${rule.instant_eviction_hits} 次` : '未启用'} · 重试基准 ${rule.cooldown_seconds} 秒${group.special && rule.exclusive_rate_below > 0 ? ` · 独占倍率 < ${rule.exclusive_rate_below}× · 独占缓存 ≥ ${Number(((rule.exclusive_min_cache_ratio || .8) * 100).toFixed(1))}% · 独占首字 ≤ ${rule.exclusive_max_average_first_token_ms || 10000} ms` : ''}`;
    header.after(summary);
    section.addEventListener('dragover', (event) => {
      if (draggedAccountId && accounts.some((account) => account.id === draggedAccountId && account.group !== group.id)) {
        event.preventDefault();
        section.classList.add('drag-over');
      }
    });
    section.addEventListener('dragleave', () => section.classList.remove('drag-over'));
    section.addEventListener('drop', async (event) => {
      if (!draggedAccountId) return;
      event.preventDefault();
      section.classList.remove('drag-over');
      const account = accounts.find((item) => item.id === draggedAccountId);
      if (account && !busy && configLoaded && runtimeReady && account.group !== group.id) {
        const oldGroup = account.group;
        account.group = group.id;
        if (!await saveConfig(false)) {
          account.group = oldGroup;
        } else if (account) {
          const saved = accounts.find((item) => item.id === account.id);
          if (saved) resetAccountQualityAfterPlacementChange(saved);
        }
        renderGroups();
      }
    });
    return section;
  }

  function enableAccountDrag(row, account) {
    row.draggable = configLoaded && !busy && runtimeReady;
    row.dataset.accountId = account.id;
    row.addEventListener('dragstart', (event) => {
      draggedAccountId = account.id;
      event.dataTransfer.effectAllowed = 'move';
      event.dataTransfer.setData('text/plain', account.id);
      row.classList.add('dragging');
    });
    row.addEventListener('dragend', () => {
      draggedAccountId = null;
      row.classList.remove('dragging');
      document.querySelectorAll('.group-section.drag-over').forEach((section) => section.classList.remove('drag-over'));
    });
  }

  function renderGroups() {
    renderPlatformOptions();
    const list = $('groups-list');
    list.replaceChildren(...sortedGroups().map(renderGroup));
    $('account-count').textContent = String(visibleAccounts().length);
    $('runtime-account-count').textContent = String(accounts.length);
    renderMonitorGroups();
    renderFlowSteps();
    setText('runtime-platform', platformNames[activePlatform] || activePlatform);
    if ($('account-request-dialog').open) {
      updateRequestAccounts();
      renderAccountRequest();
    }
    if ($('runtime-detail-dialog').open) {
      const account = accounts.find((item) => item.id === detailAccountId);
      if (account) renderRuntimeDetails(account);
      else $('runtime-detail-dialog').close();
    }
    updateAutomationGate();
  }

  function isCallable(account) {
    if (previewMode) return account.resolved && account.type === 'apikey' && account.schedulable && !account.availability;
    return automationEnabled && account.group !== 'temporary' && account.schedulable &&
      (['ready', 'sampling', 'pending'].includes(account.state) || account.state === 'collection_wait' && !account.availability ||
        account.diagnostics?.trial === true && account.state === 'recovering');
  }

  function runtimeGroupState(account) {
    if (account.state === 'unsupported') return { key: 'unsupported', label: '不支持的账号' };
    if (previewMode) {
      if (!account.resolved) return { key: 'waiting', label: '等待读取宿主状态' };
      return isCallable(account) ? { key: 'calling', label: '宿主可调用' } : { key: 'unavailable', label: '宿主不可调用' };
    }
    if (!automationEnabled) return account.group === 'temporary' ? { key: 'inactive', label: '待定不调用' }
      : account.desiredSchedulable === false ? { key: 'stopped', label: '组内停止调用' } : { key: 'monitor', label: '未启用管理' };
    if (account.state === 'manual_change') return { key: 'manual', label: `手动操作 · 调度${account.schedulable ? '开启' : '关闭'}` };
    if (account.state === 'account_error') return { key: 'account-error', label: '账号异常 · 需人工处理' };
    if (account.state === 'temporary_retry') return { key: 'retrying', label: '临时异常 · 退避重试' };
    if (account.state === 'recovery_wait') return { key: 'waiting', label: '重试到期 · 等待前序组' };
    if (account.state === 'unavailable') return { key: 'unavailable', label: '宿主不可调用' };
    if (account.group === 'temporary') return { key: 'inactive', label: '待定不调用' };
    if (account.desiredSchedulable === false) return { key: 'stopped', label: '组内停止调用' };
    if (account.status === 'exception' || account.state === 'paused' || account.state === 'deprioritized') return { key: 'exception', label: '规则异常停用' };
    if (account.state === 'recovering') return { key: 'recovering', label: account.diagnostics?.trial ? '原组恢复试运行' : '恢复宿主设置' };
    if (account.state === 'pending') return { key: 'pending', label: account.schedulable ? '异常确认中 · 可调用' : '异常确认中 · 未开放' };
    if (account.state === 'needs_rate') return { key: 'needs-rate', label: '倍率不可用' };
    if (account.state === 'sampling') return { key: 'sampling', label: account.schedulable ? '等待采样 · 可调用' : '等待采样 · 未开放' };
    if (account.state === 'observing') return { key: 'sampling', label: '等待本轮采样' };
    if (account.state === 'collection_wait') return { key: 'sampling', label: isCallable(account) ? '采集未完成 · 可调用' : '采集未完成 · 未开放' };
    if (account.schedulable && account.state === 'ready') return { key: 'calling', label: '可调用' };
    if (account.state === 'group_wait') return { key: 'waiting', label: '等待前序组' };
    if (account.state === 'exclusive_wait') return { key: 'waiting', label: '独占等待' };
    if (account.state === 'ready') return { key: 'waiting', label: '等待调用' };
    return { key: 'waiting', label: '等待采集' };
  }

  function renderAccountOverview(visible) {
    const exceptions = visible.filter(isUnavailable).length;
    const needsRate = visible.filter((account) => account.status !== 'exception' && effectiveRate(account) === null).length;
    const callable = visible.filter(isCallable).length;
    $('overview-total').textContent = String(visible.length);
    $('overview-callable').textContent = String(callable);
    $('overview-exception').textContent = String(exceptions);
    $('overview-needs-rate').textContent = String(needsRate);
    const labels = { stable: '稳定', watch: '关注', degrading: '退化', frequent_switch: '频繁切换',
      anomaly_detected: '检测到异常', unavailable: '无可调用账号', idle: '未启动', standby: '待机',
      error: '运行异常', unknown: '待确认', preview: '调度预演' };
    const overall = $('overview-state');
    if (overall) {
      overall.textContent = labels[overallMonitoring.state] || '待确认';
      overall.title = overallMonitoring.reason || '';
    }
    setText('overview-reason', overallMonitoring.reason || '');
    const metrics = monitoringMetrics || {};
    setText('overview-switches', count(metrics.switch_count ?? 0));
    $('overview-switches').title = `最近 ${count(metrics.window_minutes)} 分钟确认的主调度切换次数`;
    setText('overview-recovery-failures', count(metrics.recovery_failures ?? 0));
    setText('overview-temporary-failures', count(metrics.temporary_failures ?? 0));
    setText('overview-fallback-count', count(metrics.fallback_count ?? 0));
    setText('overview-abnormal-ratio', Number.isFinite(metrics.abnormal_ratio) ? `${(metrics.abnormal_ratio * 100).toFixed(0)}%` : '—');
    if (['stable', 'unknown'].includes(overallMonitoring.state) && ['watch', 'degrading'].includes(metrics.trend)) {
      overall.textContent = labels[metrics.trend];
    }
    renderMonitoringTrend(metrics.history);
  }

  function renderMonitoringTrend(history) {
    const points = Array.isArray(history) ? history : [];
    if (sameData(renderedHistory, points)) return;
    renderedHistory = points;
    $('monitoring-trend-empty').hidden = points.length > 0;
    if (!points.length) {
      $('monitoring-trend-list').replaceChildren();
      return;
    }
    const latest = points[points.length - 1];
    const percent = (value) => Number.isFinite(value) ? `${Math.round(value * 100)}%` : '—';
    const charts = [
      { icon: '↻', label: '窗口切换', value: latest.switch_count ?? 0, detail: '统计窗口内主调度切换', key: 'switch_count', colour: 'var(--blue)' },
      { icon: '▦', label: '账号总数', value: latest.managed_accounts ?? '—', detail: '全部平台的监控账号', key: 'managed_accounts', colour: 'var(--blue)' },
      { icon: '⚠', label: '异常率', value: percent(latest.abnormal_ratio), detail: `${latest.abnormal_accounts ?? 0} 个账号异常`, key: 'abnormal_ratio', colour: 'var(--gold)' },
      { icon: '●', label: '可调用率', value: percent(latest.callable_ratio), detail: `${latest.callable_accounts ?? 0} 个账号可调用`, key: 'callable_ratio', colour: 'var(--green)' },
    ];
    $('monitoring-trend-list').replaceChildren(...charts.map((chart) => {
      const item = document.createElement('li');
      const icon = document.createElement('span');
      icon.className = 'monitoring-trend-icon';
      icon.textContent = chart.icon;
      icon.style.color = chart.colour;
      const label = document.createElement('strong');
      label.textContent = chart.label;
      const value = document.createElement('span');
      value.className = 'monitoring-trend-value';
      value.textContent = String(chart.value);
      const detail = document.createElement('span');
      detail.className = 'monitoring-trend-detail';
      detail.textContent = chart.detail;
      detail.title = runtimeTime(Date.parse(latest.time));
      item.append(icon, label, value, detail, makeTrendChart(points, chart.key, chart.colour));
      return item;
    }));
  }

  function makeTrendChart(points, key, colour) {
    const width = 220, height = 42, padding = 3;
    const samples = points.filter((point) => Number.isFinite(point[key]) && Number.isFinite(Date.parse(point.time)));
    const values = samples.map((point) => point[key]);
    if (!values.length) return document.createElement('span');
    const max = Math.max(1, ...values);
    const start = Date.parse(samples[0].time), span = Date.parse(samples.at(-1).time) - start;
    const x = (index) => span <= 0 ? width / 2 : padding + (Date.parse(samples[index].time) - start) * (width - padding * 2) / span;
    const y = (value) => height - padding - value / max * (height - padding * 2);
    const line = values.map((value, index) => `${index ? 'L' : 'M'}${x(index).toFixed(1)} ${y(value).toFixed(1)}`).join(' ');
    const area = `${line} L${x(values.length - 1).toFixed(1)} ${height - padding} L${x(0).toFixed(1)} ${height - padding} Z`;
    const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
    svg.setAttribute('class', 'monitoring-trend-chart');
    svg.setAttribute('viewBox', `0 0 ${width} ${height}`);
    svg.setAttribute('role', 'img');
    svg.setAttribute('aria-label', `${key} 最近 ${values.length} 个周期趋势`);
    svg.style.color = colour;
    const baseline = document.createElementNS('http://www.w3.org/2000/svg', 'path');
    baseline.setAttribute('class', 'trend-baseline');
    baseline.setAttribute('d', `M${padding} ${height - padding}H${width - padding}`);
    const areaPath = document.createElementNS('http://www.w3.org/2000/svg', 'path');
    areaPath.setAttribute('class', 'trend-area');
    areaPath.setAttribute('d', area);
    areaPath.style.fill = colour;
    const linePath = document.createElementNS('http://www.w3.org/2000/svg', 'path');
    linePath.setAttribute('d', line);
    linePath.style.stroke = colour;
    svg.append(baseline, areaPath, linePath);
    return svg;
  }

  function renderTimeline(timeline) {
    const entries = Array.isArray(timeline) ? timeline : [];
    if (sameData(monitoringTimeline, entries)) return;
    monitoringTimeline = entries;
    $('monitoring-timeline-count').textContent = `${monitoringTimeline.length} 条`;
    $('monitoring-timeline-empty').hidden = monitoringTimeline.length > 0;
    $('monitoring-timeline-list').replaceChildren(...monitoringTimeline.map((item) => {
      const entry = document.createElement('li');
      const heading = document.createElement('strong');
      heading.textContent = `${item.previous_name || `账号 ${item.previous_account_id || '—'}`} → ${item.selected_name || `账号 ${item.selected_account_id}`}`;
      const detail = document.createElement('p');
      const duration = Number.isInteger(item.duration_ms) && item.duration_ms >= 0 ? `${item.duration_ms} ms` : '耗时未知';
      detail.textContent = `${runtimeTime(Date.parse(item.time))} · ${platformNames[item.platform] || item.platform || '平台'} · ${duration} · ${safeText(item.reason, '')}`;
      entry.append(heading, detail);
      return entry;
    }));
  }

  function renderConfigAudit(entries) {
    const audit = Array.isArray(entries) ? entries : [];
    if (sameData(configAudit, audit)) return;
    configAudit = audit;
    $('audit-empty').hidden = configAudit.length > 0;
    $('audit-list').replaceChildren(...configAudit.map((entry) => {
      const section = document.createElement('article');
      section.className = 'audit-entry';
      const heading = document.createElement('strong');
      heading.textContent = `${runtimeTime(Date.parse(entry.time))} · ${entry.executor || '执行节点'}`;
      const list = document.createElement('ul');
      for (const change of Array.isArray(entry.changes) ? entry.changes : []) {
        const item = document.createElement('li');
        const scope = document.createElement('strong');
        scope.textContent = `${change.scope} / ${change.field}`;
        const before = document.createElement('code');
        before.textContent = change.before;
        const after = document.createElement('code');
        after.textContent = change.after;
        item.append(scope, '：', before, ' → ', after);
        list.append(item);
      }
      section.append(heading, list);
      return section;
    }));
  }

  function renderRouteOrder(monitoredGroups) {
    const route = $('route-order');
    route.parentElement.hidden = monitoredGroups.length === 0;
    route.replaceChildren(...monitoredGroups.map(({ group, rank }) => {
      const item = document.createElement('span');
      item.className = group.alwaysOn ? 'route-item parallel' : 'route-item';
      item.style.color = group.color;
      item.innerHTML = group.alwaysOn ? `${group.name} · 并行` : `<span class="route-rank">${rank}</span>${group.name}`;
      return item;
    }));
  }

  function renderFlowSteps() {
    const target = $('flow-steps');
    target.replaceChildren();
    callGroups.forEach((group) => {
      const step = document.createElement('span');
      step.className = group.alwaysOn ? 'flow-step parallel' : 'flow-step';
      step.style.color = group.color;
      step.innerHTML = `${group.name}${group.alwaysOn ? ' · 并行' : ''}<span>P${groupPriority(group.id)}</span>`;
      target.append(step);
    });
  }

  function updateAutomationGate() {
    const missing = accounts.filter((account) => account.group !== 'temporary' && effectiveRate(account) === null).length;
    const managementDisabled = !configLoaded || busy || !runtimeReady;
    const settingsDisabled = managementDisabled || monitorEnabled();
    const accountConfigDisabled = managementDisabled;
    const button = $('automation-toggle');
    button.disabled = managementDisabled || previewMode || (!automationEnabled && (accounts.length === 0 || missing > 0));
    const previewButton = $('preview-toggle');
    previewButton.disabled = managementDisabled || automationEnabled || (!previewMode && (!accounts.length || !savedConfig?.admin_url));
    previewButton.textContent = previewMode ? '停止预演' : '调度预演';
    previewButton.setAttribute('aria-pressed', String(previewMode));
    $('preview-panel').hidden = !previewMode;
    button.textContent = automationEnabled ? '停止监控' : '启动监控';
    button.classList.toggle('is-on', automationEnabled);
    button.classList.toggle('is-off', !automationEnabled);
    button.title = automationEnabled ? '账号分组与倍率可调整；监控规则和调度开关仍锁定' : missing ? `还有 ${missing} 个非临时组账号需要有效倍率` : accounts.length ? '启用自动管理并同步组优先级' : '先添加监控账号';
    $('automation-status').textContent = automationEnabled ? '自动管理已启用' : missing ? `${missing} 个账号待设置倍率` : '自动管理未启用';
    $('runtime-automation-state').textContent = automationEnabled ? '已启用' : '未启用';
    $('new-account-id').disabled = accountConfigDisabled;
    $('add-account-button').disabled = accountConfigDisabled;
    for (const control of document.querySelectorAll('#view-rules input, #feishu-receive-id-type, #save-rules, #reset-rules, #sort-direction, #delete-account-confirm')) control.disabled = settingsDisabled;
    for (const control of document.querySelectorAll('#edit-group, #edit-fallback, input[name="rate_mode"], #edit-fixed-rate, #edit-save-button, .row-edit')) control.disabled = accountConfigDisabled;
    for (const control of document.querySelectorAll('.row-remove')) control.disabled = settingsDisabled;
    for (const control of document.querySelectorAll('#view-connection input, #save-config, #test-connection')) control.disabled = settingsDisabled;
    for (const control of document.querySelectorAll('.row-schedule')) control.disabled = settingsDisabled || control.dataset.resolved !== 'true';
    updateRuleInputs();
    updatePollControls();
  }

  function openAccountDialog(account) {
    if (!configLoaded || busy || (automationEnabled && !runtimeReady)) return;
    editingAccount = account;
    $('dialog-title').textContent = `编辑账号 ${account.id}`;
    $('dialog-name').textContent = account.name;
    $('dialog-meta').textContent = `ID ${account.id} · ${platformNames[account.platform] || account.platform} · API Key`;
    $('dialog-avatar').textContent = account.letter || account.name.slice(0, 1).toUpperCase();
    $('dialog-status').textContent = accountState(account);
    const hasUpstream = Number.isFinite(account.upstreamRate);
    $('dialog-upstream').textContent = hasUpstream ? `当前上游倍率：${number(account.upstreamRate)}`
      : '上游不支持或尚未返回有效倍率时，使用默认 1.0×';
    $('edit-group').replaceChildren(...groups.map((group) => new Option(`${group.name} · 优先级 ${groupPriority(group.id)}`, group.id)));
    $('edit-group').value = account.group;
    $('edit-fallback').checked = account.fallback === true;
    const mode = account.rateMode === 'fixed' ? 'fixed' : 'upstream';
    const upstreamChoice = document.querySelector('input[name="rate_mode"][value="upstream"]');
    upstreamChoice.disabled = false;
    document.querySelector(`input[name="rate_mode"][value="${mode}"]`).checked = true;
    $('edit-fixed-rate').value = Number.isFinite(account.fixedRate) ? account.fixedRate : 1;
    $('edit-fixed-rate').disabled = mode !== 'fixed';
    $('edit-rate-error').hidden = true;
    $('account-dialog').showModal();
  }

  function addAccount(id) {
    if (!configLoaded || busy) return '正在加载或保存配置，请稍后添加账号。';
    if (automationEnabled && !savedConfig?.admin_url) return '启用监控后，请先配置并保存管理连接再添加账号。';
    if (!/^[1-9]\d*$/.test(id) || !Number.isSafeInteger(Number(id))) return '账号 ID 需为有效正整数。';
    if (accounts.some((account) => account.id === id)) return `账号 ${id} 已在监控列表中。`;
    accounts.push({ id, name: `监控账号 ${id}`, platform: 'unknown', group: 'temporary', fallback: false, status: 'ready', fixedRate: 1, accountRate: null, upstreamRate: null, cache: null, calls: 0, letter: id.slice(-2), rateMode: 'upstream', desiredSchedulable: null, resolved: false });
    activePlatform = 'unknown';
    platformSelected = false;
    renderGroups();
    return '';
  }

  function normalizeNewAccount(account) {
    if (!account || account.resolved) return account;
    return { ...account, rateMode: 'fixed', fixedRate: Number.isFinite(account.fixedRate) ? account.fixedRate : 1 };
  }

  function copy(value) { return JSON.parse(JSON.stringify(value)); }
  function isObject(value) { return value !== null && typeof value === 'object' && !Array.isArray(value); }
  function sameData(a, b) {
    if (Object.is(a, b)) return true;
    if (!a || !b || typeof a !== 'object' || typeof b !== 'object' || Array.isArray(a) !== Array.isArray(b)) return false;
    const keys = Object.keys(a);
    return keys.length === Object.keys(b).length &&
      keys.every((key) => Object.prototype.hasOwnProperty.call(b, key) && sameData(a[key], b[key]));
  }
  function safeText(value, fallback = '未知') {
    if (typeof value !== 'string' || !value.trim()) return fallback;
    let result = value;
    for (const secret of [...secrets].sort((a, b) => b.length - a.length)) result = result.split(secret).join('[密钥已隐藏]');
    return result.replace(/Bearer\s+[A-Za-z0-9._~+\/-]+=*/gi, 'Bearer [已隐藏]').slice(0, 1500);
  }
  function safeHttpURL(value) {
    const text = typeof value === 'string' ? value.trim() : '';
    if (!text || [...secrets].some((secret) => text.includes(secret))) return '';
    try {
      const parsed = new URL(text);
      return ['http:', 'https:'].includes(parsed.protocol) && parsed.hostname && !parsed.username && !parsed.password && !parsed.hash ? text : '';
    } catch (_) {
      return '';
    }
  }
  function showMessage(message, kind = '') {
    const target = $('action-message');
    target.textContent = message;
    target.className = `inline-error ${kind}`.trim();
    target.hidden = !message;
  }
  function notify(type, extra = {}) {
    if (!available || disposed) return;
    window.parent.postMessage({ ...extra, source: 'sub2api-plugin-ui', bridge_token: token, type }, '*');
  }
  function request(type, extra = {}) {
    if (!available || disposed) return Promise.reject(new Error('未连接宿主，请从插件配置入口打开此页。'));
    const requestID = `account-ui-${Date.now()}-${++sequence}`;
    return new Promise((resolve, reject) => {
      const timer = window.setTimeout(() => { pending.delete(requestID); reject(new Error('宿主请求超时，请重试。')); }, type === 'plugin.status' || type === 'config.load' ? 20000 : 120000);
      pending.set(requestID, { resolve, reject, timer, type });
      notify(type, { ...extra, request_id: requestID });
    });
  }
  function receiveMessage(event) {
    const message = event.data;
    if (disposed || event.source !== window.parent || !isObject(message) || message.source !== 'sub2api-plugin-host' || message.bridge_token !== token || typeof message.request_id !== 'string') return;
    const entry = pending.get(message.request_id);
    if (!entry || message.type !== `${entry.type}.result`) return;
    pending.delete(message.request_id);
    window.clearTimeout(entry.timer);
    if (message.ok === true) entry.resolve(message);
    else {
      const detail = typeof message.error === 'string' && message.error.trim() ? safeText(message.error.trim()) : '';
      entry.reject(new Error(detail || (entry.type === 'config.test' ? '连接诊断未通过，请核对管理地址、密钥和权限。' : '宿主未完成请求，请稍后重试。')));
    }
  }
  function normalizeConfig(value) {
    const config = copy(defaults);
    if (!isObject(value)) return config;
    for (const key of Object.keys(config)) {
      if (key === 'rule' || value[key] === undefined) continue;
      config[key] = Array.isArray(config[key]) ? (Array.isArray(value[key]) ? value[key].slice() : []) : value[key];
    }
    config.upstream_rates_enabled = true;
    if (!config.feishu_receive_id_type) config.feishu_receive_id_type = 'chat_id';
    if (config.feishu_webhook_secret && !config.feishu_app_id && !config.feishu_app_secret && !config.feishu_receive_id) {
      config.feishu_notify_enabled = false;
    }
    if (isObject(value.rule)) Object.assign(config.rule, value.rule);
    const { quality_grades: gradeOverrides, ...baseRule } = config.rule;
    config.group_priorities = { ...defaults.group_priorities, ...(isObject(value.group_priorities) ? value.group_priorities : {}), temporary: 99 };
    config.group_rules = Object.fromEntries(groups.map((group) => [group.id, { ...defaultRule(group.id),
      ...(isObject(value.group_rules) ? value.group_rules[group.id] : baseRule), max_rate_multiplier: value.group_rules?.[group.id]?.max_rate_multiplier ?? baseRule.max_rate_multiplier ?? .2 }]));
    config.rule.quality_grades = Object.fromEntries(rankedGrades.map((key) =>
      [key, { ...defaultQualityGrades[key], ...gradeOverrides?.[key] }]));
    config.platform_group_priorities = isObject(value.platform_group_priorities) ? copy(value.platform_group_priorities) : {};
    config.platform_group_rules = isObject(value.platform_group_rules) ? copy(value.platform_group_rules) : {};
    config.platform_quality_grades = isObject(value.platform_quality_grades) ? copy(value.platform_quality_grades) : {};
    config.platform_fallback_limit = isObject(value.platform_fallback_limit) ? copy(value.platform_fallback_limit) : {};
    return config;
  }
  function setField(id, value) {
    const field = $(id);
    if (!field) return;
    if (field.type === 'checkbox') field.checked = Boolean(value);
    else field.value = value == null ? '' : String(value);
  }
  function updateAddAccountControls() {
    updateAutomationGate();
    if ($('event-clear')) $('event-clear').disabled = !configLoaded || busy || eventLog.length === 0;
  }
  function clearAccountSession(account) {
    return { ...account, calls: 0, cache: null, complete: false, qualityGrade: null, firstTokenSamples: 0,
      minimumInputTokens: null, excludedSmall: null, excludedUnknown: null,
      averageFirstTokenMs: null, firstTokenLimitReached: false, diagnostics: null,
      state: account.state === 'unsupported' ? 'unsupported' : 'observing', status: 'ready',
      reason: '', availability: '', syncError: '', schedulable: null, priority: null };
  }
  function applyConfig(value) {
    savedBridgeConfig = copy(value || {});
    delete savedBridgeConfig.account_request;
    // The host masks secret-named fields in its audit log. Do not send an
    // existing webhook back under the older, unmasked field name.
    if (savedBridgeConfig.feishu_webhook) {
      savedBridgeConfig.feishu_webhook_secret = savedBridgeConfig.feishu_webhook;
      delete savedBridgeConfig.feishu_webhook;
    }
    const config = normalizeConfig(savedBridgeConfig);
    if (savedConfig && (savedConfig.admin_url !== config.admin_url || savedConfig.admin_api_key !== config.admin_api_key ||
        savedConfig.executor_hostname !== config.executor_hostname)) {
      // A numeric account ID on a new host can refer to a different account.
      samplingRevision++;
      accounts = [];
      runtimeAccountRequest = null;
      if ($('account-request-dialog').open) $('account-request-dialog').close();
      if ($('runtime-detail-dialog').open) $('runtime-detail-dialog').close();
    }
    if (runtimeAccountRequest && !config.account_ids.map(String).includes(String(runtimeAccountRequest.account_id))) runtimeAccountRequest = null;
    if (savedConfig?.automation_enabled !== config.automation_enabled || savedConfig?.preview_mode !== config.preview_mode) {
      resetSessionPending = configLoaded && (config.automation_enabled || config.preview_mode);
      samplingRevision++;
      samplingActive = false;
      runtimePolling = false;
      nextPollAt = null;
      accounts = accounts.map(clearAccountSession);
      renderPreview(null);
    }
    savedConfig = copy(config);
    rememberConfigSecrets(config);
    for (const [id, key] of Object.entries(ruleSettings)) setField(id, config[key]);
    $('feishu-migration-note').hidden = !config.feishu_webhook_secret && !config.feishu_secret;
    updateFeishuReceiver();
    renderEventAccountFilter();
    setField('admin-url', config.admin_url);
    setField('admin-api-key', config.admin_api_key);
    setField('account-ids', config.account_ids.join(', '));
    setField('poll-seconds', config.poll_seconds);
    setField('window-minutes', config.window_minutes);
    setField('timeout-seconds', config.timeout_seconds);
    setField('collect-cache', true);
    setField('cooldown-seconds', config.rule.cooldown_seconds);
    setField('action', config.rule.action);
    setField('priority-penalty', config.rule.priority_penalty);
    setField('rate-source', config.rule.rate_source);
    setField('automation-enabled', config.automation_enabled);
    const instant = config.group_rules.excellent || config.rule;
    setField('instant-eviction-enabled', instant.instant_eviction_enabled !== false);
    setField('instant-eviction-samples', instant.instant_eviction_samples || 5);
    setField('instant-eviction-hits', instant.instant_eviction_hits || 3);
    setField('instant-eviction-cache', Number.isFinite(instant.instant_eviction_cache_ratio) ? instant.instant_eviction_cache_ratio * 100 : 50);
    setField('instant-eviction-ttft', msToSeconds(instant.instant_eviction_ttft_ms || 60000));
    baseGroupPriorities = copy(config.group_priorities);
    platformGroupPriorities = copy(config.platform_group_priorities);
    groupRules = copy(config.group_rules);
    platformGroupRules = copy(config.platform_group_rules);
    platformQualityGrades = copy(config.platform_quality_grades || {});
    platformFallbackLimits = copy(config.platform_fallback_limit || {});
    automationEnabled = Boolean(config.automation_enabled);
    previewMode = Boolean(config.preview_mode);
    const settingByID = new Map((Array.isArray(config.account_settings) ? config.account_settings : [])
      .filter((setting) => setting && setting.account_id != null).map((setting) => [String(setting.account_id), setting]));
    const configured = new Set(config.account_ids.map(String));
    accounts = accounts.filter((account) => configured.has(account.id));
    for (const id of config.account_ids) {
      const key = String(id);
      const setting = settingByID.get(key);
      const group = groupFor(setting?.group)?.id || 'temporary';
      const rateMode = setting?.rate_mode === 'fixed' ? 'fixed' : 'upstream';
      const fixedRate = typeof setting?.fixed_rate === 'number' ? setting.fixed_rate : null;
      const desiredSchedulable = typeof setting?.desired_schedulable === 'boolean' ? setting.desired_schedulable : null;
      const fallback = setting?.fallback === true;
      if (!accounts.some((account) => account.id === key)) accounts.push({ id: key, name: `账号 ${id}`, platform: setting?.platform || 'unknown', group, fallback, status: 'ready', state: 'unknown', fixedRate: fixedRate ?? 1, accountRate: null, upstreamRate: null, cache: null, calls: 0, letter: key.slice(-2), rateMode, desiredSchedulable });
      else {
        const account = accounts.find((item) => item.id === key);
        account.group = group;
        account.fallback = fallback;
        account.rateMode = rateMode;
        account.fixedRate = fixedRate ?? 1;
        account.desiredSchedulable = desiredSchedulable;
      }
    }
    configLoaded = true;
    renderGroups();
    renderRuleEditor();
    updateAddAccountControls();
    $('connection-message').textContent = config.admin_url ? '连接配置已加载。' : '尚未配置管理连接。';
    updateAutomationGate();
  }
  function rememberConfigSecrets(config) {
    for (const secret of [config.admin_api_key, config.feishu_app_secret, config.feishu_webhook_secret, config.feishu_secret]) {
      if (secret) secrets.add(secret);
    }
  }

  function updateFeishuReceiver() {
    const group = $('feishu-receive-id-type').value === 'chat_id';
    $('feishu-receive-id').placeholder = group ? 'oc_…' : 'ou_…';
    setText('feishu-receive-hint', group ? '请先将应用机器人加入目标群聊，再填写以 oc_ 开头的群 ID。'
      : '请填写此应用下以 ou_ 开头的个人 Open ID。接收人须在应用可用范围内。');
  }

  function readConfig(rulePlatform = null) {
    if (rulePlatform !== null) capturePlatformRules();
    const config = savedConfig || defaults;
    const settings = {};
    for (const [id, key] of Object.entries(ruleSettings)) {
      const input = $(id);
      if (rulePlatform === null) settings[key] = config[key];
      else if (input.type === 'checkbox') settings[key] = input.checked;
      else if (input.type === 'password') settings[key] = input.value;
      else if (input.type !== 'number') settings[key] = input.value.trim();
      else {
        if (!input.value || !input.checkValidity()) {
          input.reportValidity();
          throw new Error('请检查采集时限和飞书冷却参数。');
        }
        settings[key] = input.valueAsNumber;
      }
    }
    if (settings.cycle_collection_seconds < settings.account_collection_seconds) throw new Error('整轮采集上限不能小于单账号采集上限。');
    if (settings.feishu_notify_enabled && !(settings.feishu_app_id && settings.feishu_app_secret && settings.feishu_receive_id)) {
      throw new Error('启用飞书通知前，请填写 App ID、App Secret 和接收 ID。');
    }
    if (settings.feishu_app_id && !/^cli_[A-Za-z0-9_-]{1,124}$/.test(settings.feishu_app_id)) throw new Error('飞书 App ID 应以 cli_ 开头。');
    if (settings.feishu_app_secret && !/^[!-~]{1,256}$/.test(settings.feishu_app_secret)) throw new Error('飞书 App Secret 格式有误，请检查是否含有空格。');
    const group = settings.feishu_receive_id_type === 'chat_id';
    const receivePattern = group ? /^oc_[A-Za-z0-9_-]{1,125}$/ : /^ou_[A-Za-z0-9_-]{1,125}$/;
    if (settings.feishu_receive_id && !receivePattern.test(settings.feishu_receive_id)) {
      throw new Error(group ? '请填写以 oc_ 开头的飞书群 ID。' : '请填写以 ou_ 开头的飞书个人 Open ID。');
    }
    if (!settings.feishu_notify_enabled) {
      if (config.feishu_webhook_secret) settings.feishu_webhook_secret = config.feishu_webhook_secret;
      if (config.feishu_secret) settings.feishu_secret = config.feishu_secret;
    }
    const platformRules = (saved, drafts) => {
      const result = copy(saved || {});
      if (rulePlatform !== null) {
        if (Object.hasOwn(drafts, rulePlatform)) result[rulePlatform] = copy(drafts[rulePlatform]);
        else delete result[rulePlatform];
      }
      return result;
    };
    for (const id of ['poll-seconds', 'timeout-seconds']) {
      if (!$(id).value.trim() || !$(id).checkValidity()) { $(id).reportValidity(); throw new Error('请填写有效的采集间隔和请求超时。'); }
    }
    const ids = accounts.map((account) => Number(account.id)).filter((id) => Number.isSafeInteger(id) && id > 0);
    const rule = copy(config.rule);
    if (rulePlatform !== null) {
      const source = platformGroupRules[rulePlatform].excellent;
      for (const key of Object.keys(source)) {
        if (key.startsWith('instant_eviction_')) rule[key] = source[key];
      }
    }
    const invalid = accounts.filter((account) => account.group !== 'temporary' && account.rateMode === 'fixed' && !Number.isFinite(account.fixedRate));
    if (invalid.length) throw new Error(`以下账号进入调用组前必须填写固定倍率：${invalid.map((account) => account.id).join('、')}`);
    return {
      admin_url: $('admin-url').value.trim(), admin_api_key: $('admin-api-key').value.trim(), account_ids: ids,
      poll_seconds: Number($('poll-seconds').value) || 60, window_minutes: Number($('window-minutes').value) || 15,
      timeout_seconds: Number($('timeout-seconds').value) || 15, upstream_rates_enabled: true,
      ...settings, automation_enabled: automationEnabled, preview_mode: previewMode,
      executor_hostname: savedConfig?.executor_hostname || runtimeHostname || '',
      account_settings: accounts.map((account) => ({ account_id: Number(account.id), group: groupFor(account.group)?.id || 'temporary',
        platform: account.platform === 'unknown' ? '' : account.platform,
        rate_mode: account.rateMode === 'fixed' ? 'fixed' : 'upstream',
        ...(account.fallback === true ? { fallback: true } : {}),
        ...(typeof account.desiredSchedulable === 'boolean' ? { desired_schedulable: account.desiredSchedulable } : {}),
        ...(Number.isFinite(account.fixedRate) ? { fixed_rate: account.fixedRate } : {}) })),
      group_priorities: copy(baseGroupPriorities), group_rules: copy(groupRules),
      platform_group_priorities: platformRules(config.platform_group_priorities, platformGroupPriorities),
      platform_group_rules: platformRules(config.platform_group_rules, platformGroupRules),
      platform_quality_grades: platformRules(config.platform_quality_grades, platformQualityGrades),
      platform_fallback_limit: platformRules(config.platform_fallback_limit, platformFallbackLimits),
      rule,
    };
  }
  async function saveConfig(test = false, rulePlatform = null) {
    if (!configLoaded || busy || disposed) return false;
    try {
      const config = readConfig(rulePlatform);
      const drafts = [platformGroupRules, platformGroupPriorities, platformQualityGrades, platformFallbackLimits].map(copy);
      if ((config.automation_enabled || config.preview_mode) && (!config.admin_url || !config.admin_api_key || !config.executor_hostname)) throw new Error('请先保存管理连接并等待运行状态就绪。');
      rememberConfigSecrets(config);
      busy = true;
      updateAddAccountControls();
      const response = await request('config.save', { config });
      applyConfig(response.config);
      const applied = [platformGroupRules, platformGroupPriorities, platformQualityGrades, platformFallbackLimits];
      for (const [index, draft] of drafts.entries()) {
        for (const [platform, value] of Object.entries(draft)) {
          if (platform !== rulePlatform) applied[index][platform] = value;
        }
      }
      renderRuleEditor();
      showMessage(test ? '配置已保存，正在测试管理连接。' : !config.admin_url && config.account_ids.length
        ? '账号 ID 已保存。请配置管理连接以读取账号信息。' : '配置已保存，后台将按新设置采集。', 'success');
      if (test) {
        const diagnostic = await request('config.test');
        if (!diagnostic.result || diagnostic.result.success !== true) throw new Error('连接诊断未通过，请检查管理 API 权限。');
        $('connection-message').textContent = '连接诊断通过。';
      }
      return true;
    } catch (error) { showMessage(error.message || '保存失败，请稍后重试。', 'error'); return false; }
    finally {
      busy = false;
      updateAddAccountControls();
      if (!disposed) { renderGroups(); refreshStatus(); }
    }
  }
  function normalizeAccount(raw, previous, setting) {
    const id = String(raw.id);
    const upstream = Number.isFinite(raw.upstream_rate) ? raw.upstream_rate : null;
    const local = Number.isFinite(raw.account_rate) ? raw.account_rate : null;
    const hasSetting = Boolean(setting);
    const mode = hasSetting ? setting.rate_mode === 'fixed' ? 'fixed' : 'upstream' : previous?.rateMode === 'fixed' ? 'fixed' : 'upstream';
    const fixedRate = hasSetting ? Number.isFinite(setting.fixed_rate) ? setting.fixed_rate : 1 : previous?.fixedRate ?? 1;
    const desiredSchedulable = hasSetting ? setting.desired_schedulable ?? null
      : raw.desired_schedulable ?? previous?.desiredSchedulable ?? null;
    const shownMode = mode === 'upstream' && ['default', 'waiting'].includes(raw.rate_mode) ? raw.rate_mode
      : hasSetting ? mode : ['fixed', 'upstream', 'default', 'waiting'].includes(raw.rate_mode) ? raw.rate_mode : mode;
    const shownFixed = hasSetting ? fixedRate : Number.isFinite(raw.fixed_rate) ? raw.fixed_rate : fixedRate;
    const state = samplingActive || raw.state === 'unsupported' ? raw.state : 'observing';
    return { id, name: safeText(raw.name, `账号 ${id}`), baseUrl: safeHttpURL(raw.base_url) || previous?.baseUrl || '',
      platform: raw.platform || previous?.platform || setting?.platform || 'unknown', type: raw.type,
      availability: samplingActive ? safeText(raw.availability_reason, '') : '',
      group: groupFor(setting?.group)?.id || previous?.group || 'temporary', fallback: hasSetting ? setting.fallback === true : raw.fallback === true,
      fallbackState: samplingActive ? safeText(raw.fallback_state, '') : '',
      fallbackLimit: Number.isInteger(raw.fallback_limit) ? raw.fallback_limit : savedConfig?.platform_fallback_limit?.[raw.platform],
      status: ['paused', 'deprioritized', 'manual_change'].includes(state) ? 'exception' : 'ready',
      fixedRate: shownFixed, desiredSchedulable, resolved: raw.read_ok === true,
      accountRate: local, upstreamRate: upstream, cache: samplingActive && Number.isFinite(raw.cache_ratio) ? raw.cache_ratio * 100 : null,
      calls: samplingActive ? Number(raw.requests) || 0 : 0, complete: samplingActive && raw.complete === true, letter: id.slice(-2),
      minimumInputTokens: samplingActive && Number.isInteger(raw.min_input_tokens) ? raw.min_input_tokens : null,
      excludedSmall: samplingActive && Number.isInteger(raw.excluded_small_requests) && raw.excluded_small_requests >= 0 ? raw.excluded_small_requests : null,
      excludedUnknown: samplingActive && Number.isInteger(raw.excluded_unknown_requests) && raw.excluded_unknown_requests >= 0 ? raw.excluded_unknown_requests : null,
      sampleState: samplingActive ? raw.sample_state : null,
      rateMode: shownMode, reason: samplingActive ? safeText(raw.reason, '') : '',
      qualityGrade: samplingActive ? raw.quality_grade : null,
      qualityCounts: samplingActive ? {
        excellent: raw.quality_excellent_requests, good: raw.quality_good_requests,
        fair: raw.quality_fair_requests, abnormal: raw.quality_abnormal_requests,
        unknown: raw.quality_unknown_requests,
      } : null,
      averageFirstTokenMs: samplingActive && Number.isFinite(raw.average_first_token_ms) ? raw.average_first_token_ms : null, firstTokenSamples: samplingActive ? Number(raw.first_token_samples) || 0 : 0,
      firstTokenLimitReached: samplingActive && raw.first_token_limit_reached === true,
      state, schedulable: raw.schedulable, priority: Number.isFinite(raw.priority) ? raw.priority : null,
      syncError: monitorEnabled() && !resetSessionPending && (samplingActive || raw.state === 'unknown' && raw.read_ok === false) ? safeText(raw.error, '') : '',
      diagnostics: samplingActive ? normalizeDiagnostics(raw, true) : null };
  }
  function normalizeDiagnostics(raw, active) {
    const sampling = raw.quality_sampling && typeof raw.quality_sampling === 'object' && !Array.isArray(raw.quality_sampling)
      ? { ...raw.quality_sampling } : null;
    if (sampling && active) {
      const samples = Array.isArray(raw.instant_eviction_samples) ? raw.instant_eviction_samples
        : Array.isArray(sampling.instant_samples) ? sampling.instant_samples : [];
      sampling.instant_samples = samples;
    }
    return {
      statusSince: Date.parse(raw.status_since), badWindows: raw.quality_bad_windows, goodWindows: raw.quality_good_windows,
      sampling,
      instantTrigger: raw.instant_eviction_trigger || '',
      scanLimitReached: raw.quality_scan_limit_reached === true,
      failureKind: raw.failure_kind, failureCount: raw.failure_count, temporaryFailures: raw.temporary_failures,
      recoveryAttempts: raw.recovery_attempts, recoveryFailures: raw.recovery_failures,
      lastFailureAt: Date.parse(raw.last_failure_at), lastRecoveryAttemptAt: Date.parse(raw.last_recovery_attempt_at),
      nextRetryAt: Date.parse(raw.next_retry_at), tier: raw.degradation_level, trial: raw.recovery_trial === true,
      recoveryStartedAt: Date.parse(raw.recovery_started_at),
      usageErrors: active ? raw.usage_errors : null,
      recoveryFailureKind: active ? raw.recovery_failure_kind || '' : '',
    };
  }
  function renderPreview(snapshot) {
    const ready = snapshot?.mode === 'preview' && snapshot.sampling_active === true;
    const actions = ready && Array.isArray(snapshot.preview_actions) ? snapshot.preview_actions : [];
    $('preview-empty').hidden = actions.length > 0;
    setText('preview-empty', ready ? '本轮没有预计变更' : snapshot?.error ? safeText(snapshot.error) : '等待首轮预演');
    if (sameData(renderedPreviewActions, actions)) return;
    renderedPreviewActions = actions;
    const labels = { open: '预计开启', close: '预计关闭', recovery: '预计恢复试运行', priority: '预计调整优先级', clear: '预计清理宿主临时异常' };
    $('preview-actions').replaceChildren(...actions.map((action) => {
      const item = document.createElement('li');
      const title = document.createElement('strong');
      title.textContent = `${safeText(action.name, '账号')} #${action.account_id} · ${labels[action.action] || '预计调整'}${action.action === 'priority' ? ` → ${action.value}` : ''}`;
      const detail = document.createElement('p');
      detail.textContent = [platformNames[action.platform] || safeText(action.platform, ''), safeText(action.reason, '')].filter(Boolean).join(' · ');
      item.append(title, detail);
      return item;
    }));
  }
  function renderStatus(result, fromHealth = false) {
    let snapshot;
    try { snapshot = JSON.parse(result.status_json || '{}'); } catch (_) { throw new Error('运行快照无法解析。'); }
    runtimeHostname = typeof snapshot.hostname === 'string' ? snapshot.hostname : runtimeHostname;
    overallMonitoring = { state: safeText(snapshot.overall_state, 'unknown'), reason: safeText(snapshot.overall_reason, '') };
    runtimeReady = typeof snapshot.version === 'string' && snapshot.version !== '';
    if (fromHealth) {
      // A failed save can leave the preceding successful response on the host.
      // Never present that older response as the result of a fresh command.
      if (snapshot.account_request && snapshot.account_request.token !== runtimeAccountRequest?.previousToken) {
        runtimeAccountRequest = snapshot.account_request;
      } else if (runtimeAccountRequest?.state === 'running' && !submittingRequest) {
        runtimeAccountRequest = { ...runtimeAccountRequest, state: 'failed', error: '运行节点未返回请求状态，请先核对用量再重试。' };
      }
      if ($('runtime-detail-dialog').open || $('account-request-dialog').open) renderAccountRequest();
    }
    const wasResetPending = resetSessionPending;
    const wasSampling = samplingActive;
    const session = typeof snapshot.sampling_since === 'string' ? snapshot.sampling_since : '';
    const sessionChanged = session && session !== samplingSession;
    const modeMatches = monitorEnabled() && snapshot.mode === (previewMode ? 'preview' : 'automatic');
    if (resetSessionPending && modeMatches && session && session !== samplingSession) resetSessionPending = false;
    if (resetSessionPending && snapshot.mode === 'error') resetSessionPending = false;
    if (!resetSessionPending && session) samplingSession = session;
    samplingActive = modeMatches && !resetSessionPending && snapshot.sampling_active === true;
    runtimePolling = !resetSessionPending && snapshot.polling === true;
    const next = Date.parse(snapshot.next_poll);
    nextPollAt = !resetSessionPending && Number.isFinite(next) ? next : null;
    const currentByID = new Map(accounts.map((account) => [account.id, account]));
    const settingByID = new Map((savedConfig?.account_settings || [])
      .filter((setting) => setting?.account_id != null).map((setting) => [String(setting.account_id), setting]));
    const runtimeByID = new Map((Array.isArray(snapshot.accounts) ? snapshot.accounts : []).map((raw) => [String(raw.id), raw]));
    const configuredIDs = Array.isArray(savedConfig?.account_ids) ? savedConfig.account_ids.map(String) : [];
    const nextAccounts = configuredIDs.map((id) => {
      const previous = currentByID.get(id);
      const raw = runtimeByID.get(id);
      const account = raw ? normalizeAccount(raw, previous, settingByID.get(id))
        : previous ? (sessionChanged || !samplingActive ? clearAccountSession(previous) : previous)
        : { id, name: `账号 ${id}`, platform: 'unknown', group: 'temporary', status: 'ready', fixedRate: 1, accountRate: null,
          upstreamRate: null, cache: null, calls: 0, letter: id.slice(-2), rateMode: 'fixed' };
      // Row handlers keep the account reference while the account data stays the same.
      return sameData(previous, account) ? previous : account;
    });
    const accountsChanged = nextAccounts.length !== accounts.length || nextAccounts.some((account, index) => account !== accounts[index]);
    if (accountsChanged) accounts = nextAccounts;
    setText('runtime-mode', ({ unconfigured: '未配置', monitoring: '仅监控', automatic: '自动管理', preview: '调度预演', standby: '待机', error: '运行异常' })[snapshot.mode] || '未知');
    setText('runtime-storage', snapshot.storage_ready ? '可用' : '未就绪');
    const version = runtimeReady ? safeText(snapshot.version).replace(/^v/, '') : '';
    setText('runtime-version', version || '未知');
    if (version) setText('top-version', `v${version}`);
    setText('runtime-last-poll', snapshot.last_poll ? new Date(snapshot.last_poll).toLocaleString('zh-CN', { hour12: false }) : '尚未采集');
    setText('runtime-next-poll', snapshot.next_poll ? new Date(snapshot.next_poll).toLocaleString('zh-CN', { hour12: false }) : '未知');
    const collection = samplingActive ? snapshot.collection : null;
    setText('runtime-collection', collection
      ? `${count(collection.duration_ms)} ms · 用量 ${count(collection.usage_pages)} 页${collection.slowest_account_id
        ? ` · 最慢 #${collection.slowest_account_id}（${count(collection.slowest_duration_ms)} ms）` : ''} · 超时 ${count(collection.timeout_accounts)} · 跳过 ${count(collection.skipped_accounts)}` : '—');
    const delivery = snapshot.feishu_delivery;
    setText('runtime-feishu-delivery', !$('feishu-migration-note').hidden ? '旧 Webhook 已暂停，请配置应用机器人'
      : !savedConfig?.feishu_notify_enabled ? '未启用'
      : previewMode ? '预演暂停通知' : delivery
        ? `${safeText(delivery.message)} · ${runtimeTime(Date.parse(delivery.time))}` : '暂无投递');
    $('snapshot-error').hidden = !snapshot.snapshot_error;
    setText('snapshot-error', safeText(snapshot.snapshot_error, ''));
    if (previewMode) renderPreview(samplingActive || snapshot.mode === 'error' ? snapshot : null);
    setText('runtime-automation-state', automationEnabled ? '已启用' : '未启用');
    $('runtime-error').hidden = !snapshot.error;
    setText('runtime-error', safeText(snapshot.error, ''));
    const eventsChanged = renderEvents(snapshot.events);
    monitoringMetrics = snapshot.metrics && typeof snapshot.metrics === 'object' ? snapshot.metrics : null;
    renderTimeline(snapshot.switch_timeline);
    renderConfigAudit(snapshot.config_audit);
    if (accountsChanged || sessionChanged || wasResetPending !== resetSessionPending || wasSampling !== samplingActive) {
      const oldPlatform = activePlatform;
      renderGroups();
      if (oldPlatform !== activePlatform) renderRuleEditor();
    } else {
      if (eventsChanged && $('runtime-detail-dialog').open) renderAccountEvents({ id: detailAccountId });
      renderAccountOverview(visibleAccounts());
    }
    updateAddAccountControls();
  }
  async function refreshStatus() {
    if (!available || disposed || statusBusy) return;
    statusBusy = true;
    const revision = samplingRevision;
    try {
      const response = await request('plugin.status');
      if (revision === samplingRevision) renderStatus(response.result, true);
    }
    catch (error) {
      if (!disposed && revision === samplingRevision) {
        $('runtime-error').hidden = false;
        setText('runtime-error', '运行状态未更新，正在显示上次结果。' + safeText(error.message, ''));
      }
    }
    finally {
      statusBusy = false;
      if (!disposed) {
        window.clearTimeout(pollTimer);
        const delay = runtimeAccountRequest?.state === 'running' ? 2000 : 10000;
        pollTimer = window.setTimeout(refreshStatus, revision === samplingRevision ? delay : 0);
      }
    }
  }
  function updatePollControls() {
    const button = $('manual-poll');
    if (!button) return;
    const requesting = manualRequestBusy || runtimePolling;
    button.disabled = !available || !configLoaded || !runtimeReady || !monitorEnabled() || busy || requesting || resetSessionPending;
    button.textContent = requesting && monitorEnabled() ? '采集中…' : '手动采集';
    button.title = monitorEnabled() ? '立即采集本轮监控数据' : '启用监控后可手动采集';
    let label = '未启用采集';
    if (monitorEnabled()) {
      if (requesting) label = '正在采集…';
      else if (nextPollAt !== null) {
        const seconds = Math.max(0, Math.ceil((nextPollAt - Date.now()) / 1000));
        label = seconds > 0 ? `下次采集 ${String(Math.floor(seconds / 60)).padStart(2, '0')}:${String(seconds % 60).padStart(2, '0')}` : '等待下一轮采集';
      } else label = '等待本轮采集';
    }
    setText('monitor-countdown', label);
  }
  async function requestManualPoll() {
    if ($('manual-poll').disabled) return;
    manualRequestBusy = true;
    const revision = samplingRevision;
    updatePollControls();
    try {
      const response = await request('config.test');
      if (!response.result?.success) throw new Error(response.result?.message || '手动采集失败。');
      if (revision === samplingRevision) {
        if (response.result.status_json) renderStatus(response.result);
        showMessage('已请求立即采集，结果将在本轮完成后更新。', 'success');
        if (!response.result.status_json) await refreshStatus();
      }
    } catch (error) { if (!disposed) showMessage(error.message || '手动采集失败。', 'error'); }
    finally { manualRequestBusy = false; updatePollControls(); }
  }
  function scheduleInitialBridge() {
    if (!available) { $('bridge-state').textContent = '未连接宿主'; $('connection-message').textContent = '请从 Sub2API 插件配置入口打开此页。'; return; }
    runtimeReady = false;
    notify('sub2api.plugin.ready');
    request('config.load').then((response) => { applyConfig(response.config); $('bridge-state').textContent = '已连接宿主'; refreshStatus(); }).catch((error) => showMessage(error.message, 'error'));
  }

  async function clearEventLog() {
    if (!configLoaded || busy || disposed) return;
    for (const event of eventLog) hiddenEventKeys.add(eventKey(event));
    eventLog = [];
    eventFilters = { account: '', category: '', keyword: '' };
    setField('event-account-filter', '');
    setField('event-category-filter', '');
    setField('event-keyword-filter', '');
    eventPage = 1;
    renderEventPage();
    if ($('runtime-detail-dialog').open) renderAccountEvents({ id: detailAccountId });
    $('clear-events-dialog').close();
    showMessage('当前页面记录已清空。', 'success');
  }

  async function submitAddAccount() {
    const input = $('new-account-id');
    if (!configLoaded || busy) {
      $('add-account-error').textContent = !configLoaded ? '正在加载插件配置，请稍后添加。' : '正在保存配置，请稍后再试。';
      $('add-account-error').hidden = false;
      return;
    }
    const id = input.value.trim();
    const message = addAccount(id);
    $('add-account-error').textContent = message;
    $('add-account-error').hidden = !message;
    if (!message) {
      if (await saveConfig(false)) {
        input.value = '';
        scheduleAddRefresh();
      }
      else {
        accounts = accounts.filter((account) => account.id !== id);
        renderGroups();
      }
    }
  }

  function scheduleAddRefresh() {
    for (const delay of [1000, 3000, 8000]) {
      window.setTimeout(() => { if (!disposed && !statusBusy) refreshStatus(); }, delay);
    }
  }

  $('sort-direction').addEventListener('change', renderGroups);
  $('platform-select').addEventListener('change', (event) => {
    try { if (configLoaded && !monitorEnabled()) capturePlatformRules(); }
    catch (error) { $('platform-select').value = activePlatform; showMessage(error.message, 'error'); return; }
    activePlatform = event.target.value;
    platformSelected = true;
    renderGroups();
    renderRuleEditor();
    updateAddAccountControls();
  });
  $('add-account-button').addEventListener('click', submitAddAccount);
  $('new-account-id').addEventListener('keydown', (event) => {
    if (event.key === 'Enter') {
      event.preventDefault();
      submitAddAccount();
    }
  });
  document.querySelectorAll('[data-close-dialog]').forEach((button) => button.addEventListener('click', () => $('account-dialog').close()));
  document.querySelectorAll('[data-close-runtime]').forEach((button) => button.addEventListener('click', () => $('runtime-detail-dialog').close()));
  document.querySelectorAll('input[name="rate_mode"]').forEach((radio) => radio.addEventListener('change', () => {
    $('edit-fixed-rate').disabled = !document.querySelector('input[name="rate_mode"][value="fixed"]').checked;
  }));
  async function saveAccountEdits(event) {
    event.preventDefault();
    if (!editingAccount || busy || !configLoaded || !runtimeReady) return;
    const mode = document.querySelector('input[name="rate_mode"]:checked').value;
    const rawRate = $('edit-fixed-rate').value.trim();
    const fixedRate = Number(rawRate);
    const requiresFixed = mode === 'fixed';
    if (requiresFixed && (!rawRate || !Number.isFinite(fixedRate) || fixedRate < 0 || fixedRate > 1000000)) {
      $('edit-rate-error').textContent = '请填写 0–1000000 之间的固定倍率。';
      $('edit-rate-error').hidden = false;
      $('edit-fixed-rate').focus();
      return;
    }
    const id = editingAccount.id;
    const account = accounts.find((item) => item.id === id);
    if (!account) return;
    const previous = { group: account.group, fallback: account.fallback, rateMode: account.rateMode, fixedRate: account.fixedRate };
    const nextGroup = $('edit-group').value;
    const fallback = $('edit-fallback').checked;
    if (fallback && nextGroup === 'temporary') {
      $('edit-rate-error').textContent = '临时组账号不能设置托底资格。';
      $('edit-rate-error').hidden = false;
      return;
    }
    if (fallback) {
      const selected = accounts.filter((item) => item.id !== id && item.fallback);
      selected.push({ platform: account.platform || 'unknown' });
      const unknown = selected.filter((item) => !item.platform || item.platform === 'unknown').length;
      const counts = new Map();
      selected.forEach((item) => {
        if (item.platform && item.platform !== 'unknown') counts.set(item.platform, (counts.get(item.platform) || 0) + 1);
      });
      if (unknown > 2 || [...counts.values()].some((count) => count + unknown > 2)) {
        $('edit-rate-error').textContent = '未知平台账号也会占用名额；每个平台最多设置 2 个托底账号。';
        $('edit-rate-error').hidden = false;
        return;
      }
    }
    if (nextGroup !== 'temporary' && mode === 'fixed' && !Number.isFinite(fixedRate)) {
      $('edit-rate-error').textContent = '进入调用组前必须填写固定倍率。';
      $('edit-rate-error').hidden = false;
      $('edit-fixed-rate').focus();
      return;
    }
    account.group = nextGroup;
    account.fallback = fallback;
    account.rateMode = mode;
    if (mode === 'fixed') account.fixedRate = fixedRate;
    $('edit-rate-error').hidden = true;
    if (await saveConfig(false)) {
      if (nextGroup !== previous.group) {
        const saved = accounts.find((item) => item.id === id);
        if (saved) resetAccountQualityAfterPlacementChange(saved);
      }
      $('account-dialog').close();
      editingAccount = null;
    } else {
      const current = accounts.find((item) => item.id === id);
      if (current) Object.assign(current, previous);
      $('edit-rate-error').textContent = '保存未成功，请保留当前输入并重试。';
      $('edit-rate-error').hidden = false;
    }
    renderGroups();
  }
  $('edit-save-button').addEventListener('click', saveAccountEdits);
  $('account-edit-form').addEventListener('submit', (event) => event.preventDefault());
  $('account-edit-form').addEventListener('keydown', (event) => {
    if (event.key === 'Enter' && event.target.id === 'edit-fixed-rate') { event.preventDefault(); saveAccountEdits(event); }
  });
  document.querySelectorAll('[data-close-delete]').forEach((button) => button.addEventListener('click', () => $('delete-account-dialog').close()));
  document.querySelectorAll('[data-close-clear]').forEach((button) => button.addEventListener('click', () => $('clear-events-dialog').close()));
  $('event-clear').addEventListener('click', () => $('clear-events-dialog').showModal());
  $('clear-events-confirm').addEventListener('click', clearEventLog);
  $('delete-account-form').addEventListener('submit', (event) => event.preventDefault());
  $('delete-account-confirm').addEventListener('click', async (event) => {
    event.preventDefault();
    if (!removingAccount || busy || !configLoaded || automationEnabled) return;
    const previous = accounts.slice();
    const wasEnabled = automationEnabled;
    const index = accounts.findIndex((account) => account.id === removingAccount.id);
    if (index !== -1) accounts.splice(index, 1);
    if (accounts.length === 0) automationEnabled = false;
    if (await saveConfig(false)) { $('delete-account-dialog').close(); removingAccount = null; }
    else { accounts = previous; automationEnabled = wasEnabled; }
    renderGroups();
  });
  $('edit-fixed-rate').addEventListener('input', () => { $('edit-rate-error').hidden = true; });
  $('automation-toggle').addEventListener('click', async () => {
    const previous = automationEnabled;
    automationEnabled = !automationEnabled;
    $('automation-enabled').checked = automationEnabled;
    renderGroups();
    if (!await saveConfig(false)) automationEnabled = previous;
    renderGroups();
  });
  $('preview-toggle').addEventListener('click', async () => {
    if ($('preview-toggle').disabled) return;
    const previous = previewMode;
    previewMode = !previewMode;
    if (!await saveConfig(false)) previewMode = previous;
    renderGroups();
  });
  $('open-account-request').addEventListener('click', openAccountRequest);
  $('close-account-request').addEventListener('click', () => $('account-request-dialog').close());
  $('request-account-select').addEventListener('change', () => {
    requestValidation = '';
    const current = submittingRequest || runtimeAccountRequest;
    const selected = current && String(current.account_id) === requestAccountID();
    setField('runtime-account-request-model', selected ? current.model : '');
    if (selected && ['submitting', 'running'].includes(current.state)) {
      requestMode = current.mode || '';
      setField('dubias-samples', current.samples || 1);
    }
    renderAccountRequest();
  });
  for (const [id, mode] of [['request-mode-custom', ''], ['request-mode-dubias', 'dubias']]) {
    $(id).addEventListener('click', () => {
      requestMode = mode;
      requestValidation = '';
      renderAccountRequest();
    });
  }
  $('dubias-samples').addEventListener('change', renderAccountRequest);
  $('runtime-account-request-prompt').addEventListener('input', () => {
    if (!requestValidation) return;
    requestValidation = '';
    renderAccountRequest();
  });
  $('runtime-account-request-send').addEventListener('click', sendAccountRequest);
  function closeAccountRequest() {
    if ($('runtime-detail-dialog').open || $('account-request-dialog').open) return;
    const preview = $('runtime-account-request-preview');
    preview.hidden = true;
    preview.removeAttribute('srcdoc');
    delete preview.dataset.token;
    renderFingerprint(null);
    resetRequestFields();
  }
  $('runtime-detail-dialog').addEventListener('close', closeAccountRequest);
  $('account-request-dialog').addEventListener('close', closeAccountRequest);
  $('test-connection').addEventListener('click', () => saveConfig(true));
  $('feishu-receive-id-type').addEventListener('change', updateFeishuReceiver);
  $('manual-poll').addEventListener('click', requestManualPoll);
  $('save-config').addEventListener('click', () => saveConfig(false));
  $('group-rules-list').addEventListener('input', updateRuleInputs);
  $('group-rules-list').addEventListener('change', updateRuleInputs);
  initializeQualityGradeFields();
  renderQualityGradeLegend();
  $('quality-grade-fields').addEventListener('input', updateRuleInputs);
  $('platform-fallback-limit').addEventListener('input', updateRuleInputs);
  for (const id of ['instant-eviction-enabled', 'instant-eviction-samples', 'instant-eviction-hits', 'instant-eviction-cache', 'instant-eviction-ttft']) {
    const control = $(id);
    control.addEventListener('input', updateRuleInputs);
    control.addEventListener('change', updateRuleInputs);
  }
  $('reset-rules').addEventListener('click', () => {
    if ($('reset-rules').disabled) return;
    for (const input of document.querySelectorAll('[data-rule-group] [data-field]')) {
      if (input.type === 'checkbox') input.checked = input.dataset.defaultValue === 'true';
      else input.value = input.dataset.defaultValue;
    }
    setField('instant-eviction-enabled', true);
    setField('instant-eviction-samples', 5);
    setField('instant-eviction-hits', 3);
    setField('instant-eviction-cache', 50);
    setField('instant-eviction-ttft', 60);
    setQualityGradeFields(savedConfig?.rule.quality_grades || defaultQualityGrades);
    setField('platform-fallback-limit', 2);
    updateRuleInputs();
    $('save-message').textContent = `${platformNames[activePlatform] || activePlatform} 的规则已恢复默认，保存后生效。`;
  });
  $('save-rules').addEventListener('click', async () => {
    const success = await saveConfig(false, activePlatform);
    $('save-message').textContent = success ? '当前平台规则、采集和告警设置已保存。' : '未保存成功，请检查设置并重试。';
  });
  $('event-prev').addEventListener('click', () => { eventPage -= 1; renderEventPage(); });
  $('event-next').addEventListener('click', () => { eventPage += 1; renderEventPage(); });
  $('event-account-filter').addEventListener('change', (event) => {
    eventFilters.account = event.target.value;
    eventPage = 1;
    renderEventPage();
  });
  $('event-category-filter').addEventListener('change', (event) => {
    eventFilters.category = event.target.value;
    eventPage = 1;
    renderEventPage();
  });
  $('event-keyword-filter').addEventListener('input', (event) => {
    eventFilters.keyword = event.target.value;
    eventPage = 1;
    renderEventPage();
  });
  $('event-filter-reset').addEventListener('click', () => {
    eventFilters = { account: '', category: '', keyword: '' };
    setField('event-account-filter', '');
    setField('event-category-filter', '');
    setField('event-keyword-filter', '');
    eventPage = 1;
    renderEventPage();
  });
  $('runtime-account-events-prev').addEventListener('click', () => {
    if (!detailAccountId) return;
    accountEventPage -= 1;
    renderAccountEvents({ id: detailAccountId });
  });
  $('runtime-account-events-next').addEventListener('click', () => {
    if (!detailAccountId) return;
    accountEventPage += 1;
    renderAccountEvents({ id: detailAccountId });
  });

  window.addEventListener('message', receiveMessage);
  window.addEventListener('pagehide', () => {
    disposed = true;
    window.clearTimeout(pollTimer);
    window.clearInterval(countdownTimer);
    for (const entry of pending.values()) { window.clearTimeout(entry.timer); entry.reject(new Error('页面已关闭。')); }
    pending.clear();
  });
  renderGroups();
  renderRuleEditor();
  updateAddAccountControls();
  countdownTimer = window.setInterval(() => {
    updatePollControls();
    document.querySelectorAll('.monitor-retry-countdown').forEach(updateMonitorRetry);
    if ($('runtime-detail-dialog').open) updateDetailRetry(accounts.find((account) => account.id === detailAccountId));
  }, 1000);
  scheduleInitialBridge();
})();
