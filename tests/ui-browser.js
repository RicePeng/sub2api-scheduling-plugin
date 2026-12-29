(async (page) => {
  'use strict';
  // Local Bridge fixture only: no real admin or model request is made.
  const assert = (value, message) => { if (!value) throw new Error(message); };
  const checks = [], errors = [];
  page.on('pageerror', (error) => errors.push(error.message));
  const base = new URL(page.url()).origin;
  page.setDefaultTimeout(10000);
  await page.clock.install();
  await page.goto(`${base}/tests/ui-harness.html?run=${Date.now()}`);
  const ui = page.frameLocator('#plugin');
  const saved = () => page.evaluate(() => window.mock.config);
  const save = async (action) => {
    const count = await page.evaluate(() => window.mock.requests.filter((r) => r.type === 'config.save').length);
    await action();
    await page.waitForFunction((n) => window.mock.requests.filter((r) => r.type === 'config.save').length > n, count);
    await ui.locator('#automation-toggle:not(:disabled), #add-account-button:not(:disabled)').first().waitFor();
  };
  const poll = async () => {
    const count = await page.evaluate(() => window.mock.requests.filter((r) => r.type === 'plugin.status').length);
    await page.clock.runFor(10001);
    await page.waitForFunction((n) => window.mock.requests.filter((r) => r.type === 'plugin.status').length > n, count);
  };
  const stampStatus = () => page.evaluate(() => {
    const stamp = new Date();
    window.mock.snapshot.last_poll = stamp.toISOString();
    return stamp.toLocaleString('zh-CN', { hour12: false });
  });
  const waitForStatus = (stamp) => ui.locator('#runtime-last-poll').getByText(stamp, { exact: true }).waitFor({ state: 'attached' });
  const field = (group, name) => ui.locator(`[data-rule-group="${group}"] [data-field="${name}"]`);
  const row = (id) => ui.locator(`[data-account-id="${id}"]`);
  await ui.locator('#bridge-state').getByText('已连接宿主', { exact: true }).waitFor();
  const inner = page.frames().find((frame) => frame.url().includes('/ui/index.html'));
  await ui.locator('#top-version').getByText('v0.1.1-test', { exact: true }).waitFor();
  assert((await ui.locator('#runtime-version').innerText()) === '0.1.1-test', 'both version labels read the runtime snapshot');
  assert(await ui.locator('.nav-monitor-actions > #automation-toggle:last-child').innerText() === '启动监控', 'monitor control is the last item on the navigation bar');
  await ui.locator('.section-nav a[href=\"#view-monitor\"]').click();
  await page.clock.runFor(1500);
  await page.clock.runFor(10000);
  assert(await ui.locator('.section-nav a[href=\"#view-monitor\"]').evaluate((node) => node.classList.contains('active')), 'monitor nav remains active after smooth scrolling');
  await page.mouse.wheel(0, 1);
  await page.clock.runFor(100);
  assert(await ui.locator('.section-nav a[href=\"#view-monitor\"]').evaluate((node) => node.classList.contains('active')), 'monitor nav remains active after automated refresh');
  await ui.locator('.section-nav a[href=\"#view-groups\"]').click();
  await page.clock.runFor(1500);
  assert(await ui.locator('.section-nav a[href=\"#view-groups\"]').evaluate((node) => node.classList.contains('active')), 'management nav remains active after smooth scrolling');
  assert(await ui.locator('[data-rule-group]').count() === 5 && await ui.locator('#rule-group').count() === 0, 'four rule cards plus always-on, no group dropdown');
  assert((await ui.locator('[data-rule-group=always_on] input').evaluateAll((inputs) => inputs.map((input) => input.dataset.field).sort())).join('|') === 'min-input-tokens|priority|retry-seconds|window-seconds', 'always-on offers priority, retry base, sampling threshold and window duration');
  assert(await field('always_on', 'priority').inputValue() === '5' && await field('always_on', 'retry-seconds').inputValue() === '300', 'always-on uses priority 5 and a 300s default');
  assert(await field('always_on', 'window-seconds').inputValue() === '1800' && await field('excellent', 'window-seconds').inputValue() === '1800', 'quality windows default to a 30-minute maximum duration');
  const tokenFields = ui.locator('[data-rule-group] [data-field="min-input-tokens"]');
  assert(await tokenFields.count() === 5 && (await tokenFields.evaluateAll((inputs) => inputs.map((input) => input.value))).every((value) => value === '40000'), 'all five call groups default to a 40,000-input-token sampling threshold');
  assert(await field('excellent', 'trigger-samples').inputValue() === '2' &&
    await field('excellent', 'trigger-samples').getAttribute('min') === '2' && await field('excellent', 'sample-count').count() === 0 &&
    await field('excellent', 'recovery-samples').count() === 0 && await field('excellent', 'recovery-seconds').count() === 0,
    'legacy one-window rules are floored to two and recovery uses one complete window');
  assert(await ui.locator('#instant-eviction-enabled').isChecked() && await ui.locator('#instant-eviction-samples').inputValue() === '5' &&
    await ui.locator('#instant-eviction-hits').inputValue() === '3' && await ui.locator('#instant-eviction-cache').inputValue() === '50' &&
    await ui.locator('#instant-eviction-ttft').inputValue() === '60', 'instant eviction defaults to a five-request roll with three hits');
  const samplingRule = await ui.locator('#view-rules > .rules-sampling-note').first().innerText();
  assert(samplingRule.includes('逐条分档统计') &&
    samplingRule.includes('16/20 次达到所在等级或更高') &&
    (await ui.locator('[data-rule-group=excellent] .setting-row').filter({ hasText: '独占缓存下限' }).innerText()).includes('最近 20 次有效调用'),
    'regular quality windows and exclusive rules explain their respective sample requirements');
  assert(await ui.locator('#view-groups input[type=number]').count() === 0, 'priorities edited only in rule cards');
  assert(await ui.locator('.group-section').count() === 6 && await ui.locator('#flow-steps .flow-step').count() === 5 &&
    (await ui.locator('#flow-steps .parallel').innerText()).replace(/\s/g, '') === '常用组·并行P5', 'the always-on group uses the new parallel route label');
  assert((await ui.locator('.group-section h3').allTextContents()).join('|') === '常用组|优先组|次选组|待选组|备用组|临时组' &&
    await ui.locator('[data-group-id=excellent] .expand-button').getAttribute('aria-label') === '折叠优先组',
    'the management headings and accessible controls use the new group names');
  assert(await ui.locator('#monitor-empty').isVisible() && await ui.locator('#monitor-group-list .monitor-group-card').count() === 0, 'monitor shows a single empty state when there are no accounts');
  const collapseButton = ui.locator('[data-group-id=excellent] .expand-button');
  const collapseBox = await collapseButton.boundingBox();
  assert(collapseBox && collapseBox.width >= 27 && collapseBox.height >= 27, 'collapse control has a stable hit target');
  assert(await collapseButton.innerText() === '', 'collapse control does not depend on a fallback glyph');
  assert(await collapseButton.getAttribute('aria-expanded') === 'true', 'collapse control exposes the expanded state');
  await collapseButton.click();
  assert(await ui.locator('[data-group-id=excellent] .group-content').isHidden(), 'collapse control hides group content');
  await poll();
  assert(await collapseButton.getAttribute('aria-expanded') === 'false' && await ui.locator('[data-group-id=excellent] .group-content').isHidden(), 'polling preserves the collapsed state');
  await collapseButton.click();
  assert(await collapseButton.getAttribute('aria-expanded') === 'true' && await ui.locator('[data-group-id=excellent] .group-content').isVisible(), 'collapse control restores group content');
  checks.push('live version, monitor CTA, five rule cards and parallel always-on routing');
  await ui.locator('#admin-url').fill('https://admin.example.invalid');
  await ui.locator('#admin-api-key').fill('ui-secret-canary');
  const updateActions = () => page.evaluate(() => window.mock.requests.filter((r) => r.type === 'config.save' && r.config.update_check));
  const checkUpdate = async (selector) => {
    const previous = await page.evaluate(() => window.mock.snapshot.update_check?.token);
    await ui.locator(selector).click();
    await page.waitForFunction((token) => window.mock.snapshot.update_check?.token && window.mock.snapshot.update_check.token !== token, previous);
  };
  const finishUpdate = async (result) => {
    await page.evaluate((value) => Object.assign(window.mock.snapshot.update_check, value), result);
    await page.clock.runFor(1500);
    await ui.locator('#update-retry:not(:disabled)').waitFor();
  };
  const updateStatus = ui.locator('#update-status');
  const beforeCheck = await saved();
  assert((await updateActions()).length === 0, 'ordinary status polling never starts an update check');
  await checkUpdate('#check-update');
  assert(await ui.locator('#update-retry').isDisabled(), 'a pending check locks retries');
  await ui.locator('#close-update').click();
  await ui.locator('#check-update').click();
  const submittedChecks = await updateActions();
  const { update_check: checkToken, ...checkConfig } = submittedChecks[0].config;
  assert(submittedChecks.length === 1 && typeof checkToken === 'string' && checkToken &&
    JSON.stringify(checkConfig) === JSON.stringify(beforeCheck), 'reopening only resumes the pending check using saved settings');
  const releaseRoot = 'https://github.com/RicePeng/sub2api-scheduling-plugin/releases';
  const releaseInfo = { state: 'done', latest_version: '0.1.7', release_url: `${releaseRoot}/tag/v0.1.7`,
    download_url: `${releaseRoot}/download/v0.1.7/sub2api-scheduling-plugin-0.1.7.s2plugin`,
    notes: '### 本版变化\n**<b>正式版更新说明</b>** [使用指南](https://example.invalid/guide)' };
  await finishUpdate({ ...releaseInfo, available: true });
  assert((await updateStatus.innerText()).includes('发现新版本') && await ui.locator('#update-current').innerText() === 'v0.1.1-test' &&
    await ui.locator('#update-latest').innerText() === 'v0.1.7' && await ui.locator('#update-notes h4').innerText() === '本版变化' &&
    await ui.locator('#update-notes p').innerText() === '<b>正式版更新说明</b> 使用指南' &&
    await ui.locator('#update-notes b, #update-notes a').count() === 0 && await ui.locator('#update-release-url').inputValue() === releaseInfo.release_url &&
    await ui.locator('#update-download-url').inputValue() === releaseInfo.download_url, 'update results show both versions, literal notes and official links');
  await checkUpdate('#update-retry');
  await finishUpdate({ state: 'failed', error: '连接 GitHub 超时' });
  assert((await updateStatus.innerText()).includes('超时') && await ui.locator('#update-download-url').isHidden(),
    'failed checks explain the error without offering stale downloads');
  await page.evaluate(() => { window.mock.snapshot.version = '0.1.7'; });
  await checkUpdate('#update-retry');
  await finishUpdate({ ...releaseInfo, available: false });
  assert((await updateStatus.innerText()).includes('已是最新正式版'), 'retry matches the updated runtime against the latest stable version');
  await ui.locator('#close-update').click();
  assert(JSON.stringify(await saved()) === JSON.stringify(beforeCheck) && await ui.locator('#admin-url').inputValue() === 'https://admin.example.invalid' &&
    await ui.locator('#admin-api-key').inputValue() === 'ui-secret-canary' && !await page.evaluate(() => window.mock.requests.some((r) => r.type === 'config.test')),
    'version checks neither persist drafts nor clear edits or trigger manual collection');
  checks.push('manual version checks, single-flight, safe release notes and retry without saving drafts');
  assert(await ui.locator('#collect-upstream, #upstream-rates-enabled').count() === 0, 'upstream snapshot switch is removed');
  for (const id of ['2081', '2082', '2083']) {
    await ui.locator('#new-account-id').fill(id);
    await save(() => ui.locator('#add-account-button').click());
  }
  assert((await saved()).account_settings.every((a) => a.group === 'temporary' && a.rate_mode === 'upstream'), 'new accounts default temporary/upstream');
  assert((await saved()).upstream_rates_enabled === true, 'legacy disabled snapshot config is normalized on save');
  await row('2082').locator('.row-edit').click();
  await ui.locator('#edit-group').selectOption('good');
  await save(() => ui.locator('#edit-save-button').click());
  await ui.locator('#account-dialog').waitFor({ state: 'hidden' });
  await row('2081').locator('.row-edit').click();
  await ui.locator('#edit-group').selectOption('excellent');
  await save(() => ui.locator('#edit-save-button').click());
  await ui.locator('#account-dialog').waitFor({ state: 'hidden' });
  await page.evaluate(() => {
    const a = { type: 'apikey', status: 'active', schedulable: true, read_ok: true, priority: 5, group: 'temporary', state: 'ready',
      rate_mode: 'upstream', fixed_rate: null, account_rate: 1, upstream_rate: null, requests: 20,
      cache_ratio: .78, complete: true, average_first_token_ms: 850, first_token_samples: 20 };
    window.mock.snapshot = { ...window.mock.snapshot, version: '0.1.2-Beta1', mode: 'monitoring',
      metrics: { window_minutes: 15, switch_count: 3, recovery_failures: 2, temporary_failures: 1,
        fallback_triggered: true, fallback_count: 1, abnormal_accounts: 1, callable_accounts: 1,
        managed_accounts: 2, abnormal_ratio: .5, trend: 'degrading', history: [
          { time: new Date().toISOString(), switch_count: 3, recovery_failures: 2, temporary_failures: 1,
            abnormal_accounts: 1, callable_accounts: 1, managed_accounts: 2, callable_ratio: .5, abnormal_ratio: .5 }] },
      switch_timeline: [{ time: new Date().toISOString(), platform: 'openai', previous_account_id: 2082,
        previous_name: '备用 API Key', selected_account_id: 2081, selected_name: '主力 API Key',
        reason: '备用 API Key 宿主不可用；主力 API Key 接管', duration_ms: 42 }],
      config_audit: [{ time: new Date().toISOString(), executor: 'test-executor-01', changes: [
        { scope: '调度组 excellent', field: '优先级', before: '6', after: '7' }] }], accounts: [
      { ...a, id: 2081, name: '主力 API Key', platform: 'openai', upstream_rate: 1.3, base_url: 'https://relay.example.com/v1' },
      { ...a, id: 2082, name: '备用 API Key', platform: 'openai', group: 'good', state: 'unavailable', schedulable: false,
        effective_rate: 1,
        availability_reason: '账号过载至 2026-11-18T07:00:00Z', reason: '账号过载至 2026-11-18T07:00:00Z', requests: 0, cache_ratio: null, average_first_token_ms: null, first_token_samples: 14 },
      { ...a, id: 2083, name: 'Claude API Key', platform: 'anthropic' }],
      events: [
        ...Array.from({ length: 31 }, (_, i) => ({ time: '2026-11-18T06:45:00Z', account_id: 2081,
          account_name: '主力 API Key', action: 'priority', message: `操作 ${i}` })),
        ...Array.from({ length: 9 }, (_, i) => ({ time: '2026-11-18T06:46:00Z', account_id: 2082,
          account_name: '备用 API Key', action: 'priority', message: `备用操作 ${i}` }))] };
  });
  await poll();
  await ui.locator('#top-version').getByText('v0.1.2-Beta1', { exact: true }).waitFor();
  assert(await ui.locator('#overview-switches').innerText() === '3' &&
    (await ui.locator('#overview-switches').getAttribute('title')).includes('15 分钟') &&
    await ui.locator('#overview-recovery-failures').innerText() === '2' &&
    await ui.locator('#overview-temporary-failures').innerText() === '1' &&
    await ui.locator('#overview-fallback-count').innerText() === '1' &&
    await ui.locator('#overview-abnormal-ratio').innerText() === '50%' &&
    await ui.locator('#overview-state').innerText() === '退化',
    'overview shows one unified run state plus switching, recovery, temporary, fallback and abnormal metrics');
  assert(await ui.locator('#monitoring-timeline-list > li').count() === 1 &&
    (await ui.locator('#monitoring-timeline-list').innerText()).includes('备用 API Key → 主力 API Key') &&
    (await ui.locator('#monitoring-timeline-list').innerText()).includes('42 ms'),
    'scheduling timeline explains the confirmed winner change and cycle duration');
  assert(await ui.locator('#monitoring-trend-list > li').count() === 4 &&
    await ui.locator('#monitoring-trend-list .monitoring-trend-icon').count() === 4 &&
    await ui.locator('#monitoring-trend-list svg.monitoring-trend-chart').count() === 4 &&
    (await ui.locator('#monitoring-trend-list').innerText()).includes('窗口切换') &&
    (await ui.locator('#monitoring-trend-list').innerText()).includes('异常率') &&
    (await ui.locator('#monitoring-trend-list').innerText()).includes('50%'),
    'monitoring trend renders metric icons, current values and mini charts');
  assert(await ui.locator('#overview-state').evaluate((node) => {
    return getComputedStyle(node).whiteSpace === 'nowrap' && node.scrollWidth <= node.clientWidth + 1;
  }), 'run state label does not wrap');
  assert(await ui.locator('#overview-abnormal-ratio').evaluate((node) => {
    return node.getBoundingClientRect().height <= parseFloat(getComputedStyle(node).lineHeight) * 1.3;
  }), 'percentage metric stays on a single line');
  assert(await ui.locator('#monitoring-trend-list > li').first().evaluate((node) => {
    const box = node.getBoundingClientRect();
    return box.width > 0 && box.height > 0 && node.querySelector('.monitoring-trend-value')?.textContent === '3';
  }), 'trend card shows a stable icon/value layout');
  assert(await ui.locator('#audit-list .audit-entry').count() === 1 &&
    (await ui.locator('#audit-list').innerText()).includes('调度组 excellent / 优先级') &&
    (await ui.locator('#audit-list').innerText()).includes('6 → 7'),
    'configuration audit displays before and after values');
  await ui.locator('#audit-list').evaluate((node) => {
    window.unchangedPanels = [node.firstElementChild, document.querySelector('#monitoring-trend-list svg'),
      document.querySelector('#monitoring-timeline-list li')].filter(Boolean);
  });
  await page.evaluate(() => { window.mock.snapshot.error = '短暂采集失败'; });
  await poll();
  await ui.locator('#runtime-error').getByText('短暂采集失败').waitFor();
  await page.evaluate(() => { window.mock.snapshot.error = ''; });
  await poll();
  await ui.locator('#runtime-error').waitFor({ state: 'hidden' });
  assert(await ui.locator('#audit-list').evaluate(() => window.unchangedPanels.every((node) => node.isConnected)),
    'unchanged trend, audit and timeline panels survive status refreshes');
  checks.push('stable monitoring panels and cleared transient errors');
  await ui.locator('#platform-select').selectOption('openai');
  await row('2081').getByText('主力 API Key', { exact: true }).waitFor();
  assert(await row('2081').locator('.account-base-url').getAttribute('href') === 'https://relay.example.com/v1' &&
    await row('2081').locator('.account-base-url').getAttribute('target') === '_blank' &&
    await row('2081').locator('.account-base-url').getAttribute('rel') === 'noopener noreferrer',
    'account address is a safe external link');
  assert(await ui.locator('.account-row').count() === 2, 'management lists every configured account regardless of host availability');
  const monitor = ui.locator('#monitor-group-list');
  const monitorRow = (id) => monitor.locator(`[data-monitor-account-id="${id}"]`);
  const historyRows = (id) => monitor.locator(`tr.monitor-history-row[data-history-account-id="${id}"]`);
  const monitorButton = (id) => monitorRow(id).locator('.monitor-status');
  const unavailable = (group) => monitor.locator(`[data-monitor-group="${group}"] .exception-area`);
  const schedule = (id) => monitor.locator(`[data-monitor-account-id="${id}"] .schedule-state`);
  assert((await monitor.locator('.monitor-table thead').first().innerText()).includes('调度情况'), 'monitor has an explicit scheduling column');
  assert(await ui.locator('#manual-poll').isDisabled() && await ui.locator('#monitor-countdown').innerText() === '未启用采集', 'manual collection is disabled while monitoring is off');
  assert(await monitor.locator('.monitor-group-card').count() === 2 && await monitor.locator('.exception-area').count() === 2, 'only populated call groups render, including an unavailable-only group');
  assert(await monitor.locator('.exception-area').evaluateAll((nodes) => nodes.every((node) => {
    const heading = node.querySelector('.exception-heading strong');
    const icon = node.querySelector('.exception-alert-icon');
    const count = node.querySelector('.exception-count');
    return heading?.textContent === '不可调用区' && Boolean(icon) && Boolean(count) &&
      count.textContent === String(node.querySelectorAll('.exception-row').length);
  })), 'unavailable area exposes a consistent alert icon, heading and count');
  assert(await ui.locator('#overview-total').innerText() === '2' && await ui.locator('#monitor-empty').isHidden(), 'monitor counts the displayed groups');
  assert((await monitor.locator('[data-monitor-account-id="2082"] .rate-pair.default').innerText()).replace(/\s/g, '') === '上游不支持默认1.0×', 'missing upstream snapshot explicitly identifies the default fallback');
  assert(!(await monitor.innerText()).match(/850ms|14 \/ 20|78%|采样 20/), 'disabled monitor hides old usage');
  assert(await ui.locator('#monitor-poll-label').innerText() === '采样未启用', 'disabled monitor has an inactive sampling label');
  assert(await ui.locator('#view-groups .exception-area, #view-groups .account-overview').count() === 0, 'management contains only account configuration');
  assert(await ui.locator('#runtime-group-list, .runtime-groups').count() === 0 && !(await ui.locator('.runtime-section').innerText()).includes('调用组运行情况'), 'lower runtime section does not duplicate account groups');
  assert(await ui.locator('#runtime-platform').innerText() === 'OpenAI' && await ui.locator('#runtime-account-count').innerText() === '3', 'runtime summary retains the current platform and total managed account count');
  assert(await unavailable('good').locator('.exception-row').count() === 0, 'disabled monitoring does not expose stale runtime exceptions');
  await monitorButton('2082').click();
  assert(await ui.locator('#runtime-detail-dialog').isVisible() && await ui.locator('#account-dialog').isHidden(), 'runtime details use a separate dialog');
  assert((await ui.locator('#runtime-detail-host').innerText()).includes('未启用管理') && !(await ui.locator('#runtime-detail-reason').innerText()).includes('账号过载至'), 'disabled details do not retain the previous runtime diagnosis');
  assert(await ui.locator('#runtime-detail-cache').innerText() === '未采集' && await ui.locator('#runtime-detail-ttft').innerText() === '未采集', 'disabled details hide old metrics');
  await ui.locator('[data-close-runtime]').last().click();
  await ui.locator('#platform-select').selectOption('anthropic');
  await row('2083').waitFor();
  await monitorButton('2083').click();
  assert(await ui.locator('#runtime-account-events > li').count() === 0 &&
    await ui.locator('#runtime-account-events-empty').isVisible(), 'an account with no operation records shows an explicit empty state');
  await ui.locator('[data-close-runtime]').last().click();
  await ui.locator('#platform-select').selectOption('openai');
  await page.evaluate(() => {
    Object.assign(window.mock.snapshot.accounts[1], { state: 'observing', schedulable: true, availability_reason: '', reason: '' });
  });
  await poll();
  await row('2082').waitFor();
  checks.push('ID addition, account names, platform filtering and TTFT');
  await row('2081').locator('.row-edit').click();
  await ui.locator('input[name=rate_mode][value=fixed]').check();
  await ui.locator('#edit-group').selectOption('general');
  await ui.locator('#edit-fixed-rate').fill('');
  await ui.locator('#edit-save-button').click();
  assert(await ui.locator('#account-dialog').isVisible() && await ui.locator('#edit-rate-error').isVisible(), 'blank fixed rate rejected');
  await ui.locator('#edit-fixed-rate').fill('1.25');
  await ui.locator('#edit-save-button').click();
  assert((await ui.locator('#account-impact-warning').innerText()).includes('重置') &&
    (await ui.locator('#account-impact-list').innerText()).includes('1.25×'), 'move preview shows window reset and simultaneous rate change');
  await save(() => ui.locator('#confirm-account-impact').click());
  await ui.locator('#account-dialog').waitFor({ state: 'hidden' });
  await poll();
  assert((await saved()).account_settings.find((a) => a.account_id === 2081).fixed_rate === 1.25 && (await row('2081').innerText()).includes('1.25×'), 'exact fixed rate persists across old runtime snapshot');
  await row('2081').locator('.row-edit').click();
  assert(await ui.locator('#edit-fixed-rate').inputValue() === '1.25', 'edit round trip');
  assert(!(await ui.locator('input[name=rate_mode][value=upstream]').isDisabled()), 'upstream mode remains selectable after fixed mode');
  await ui.locator('input[name=rate_mode][value=upstream]').check();
  await save(() => ui.locator('#edit-save-button').click());
  await ui.locator('#account-dialog').waitFor({ state: 'hidden' });
  assert((await saved()).account_settings.find((a) => a.account_id === 2081).rate_mode === 'upstream', 'can switch fixed back to upstream');
  await row('2081').locator('.row-edit').click();
  assert(await ui.locator('input[name=rate_mode][value=upstream]').isChecked(), 'upstream mode round trip');
  await ui.locator('input[name=rate_mode][value=fixed]').check();
  assert(await ui.locator('#edit-fixed-rate').inputValue() === '1.25', 'fixed value retained when returning from upstream');
  await ui.locator('#edit-fixed-rate').fill('2');
  await page.evaluate(() => { window.mock.rejectTypes = ['config.save']; });
  await ui.locator('#edit-save-button').click();
  await ui.locator('#edit-rate-error').getByText(/保存未成功/).waitFor();
  assert(await ui.locator('#account-dialog').isVisible() && await ui.locator('#edit-fixed-rate').inputValue() === '2', 'failed save retains input');
  await page.evaluate(() => { window.mock.rejectTypes = []; });
  await ui.locator('[data-close-dialog]').last().click();
  checks.push('sandbox-safe fixed-rate save, blank validation and failure retention');
  await page.evaluate(() => { window.mock.rejectTypes = ['config.save']; });
  await ui.locator('#save-config').click();
  await ui.locator('#action-message').getByText(/permission denied/).waitFor();
  assert(!(await ui.locator('#action-message').innerText()).includes('ui-secret-canary') && !(await ui.locator('#action-message').innerText()).includes('宿主未完成请求'), 'specific host error is shown without leaking the key');
  await page.evaluate(() => { window.mock.rejectTypes = []; });
  checks.push('specific host errors are shown');
  // A failed connection save must not be silently retried by an unrelated action.
  const oldPoll = await ui.locator('#poll-seconds').inputValue();
  await ui.locator('#poll-seconds').fill('84');
  await ui.locator('#feishu-app-id').fill('cli_unsaved');
  await ui.locator('#feishu-notify-switch').check();
  await save(() => ui.locator('#save-config').click());
  const savedConnection = await saved();
  assert(savedConnection.admin_url === 'https://admin.example.invalid' && savedConnection.admin_api_key === 'ui-secret-canary' &&
    savedConnection.poll_seconds === Number(oldPoll) && !savedConnection.feishu_app_id && !savedConnection.feishu_notify_switch &&
    await ui.locator('#poll-seconds').inputValue() === '84' && await ui.locator('#feishu-app-id').inputValue() === 'cli_unsaved' &&
    await ui.locator('#feishu-notify-switch').isChecked(), 'saving a connection preserves and excludes rule and notification drafts');
  await ui.locator('#poll-seconds').fill(oldPoll);
  await ui.locator('#feishu-app-id').fill('');
  await ui.locator('#feishu-notify-switch').uncheck();
  await ui.locator('#admin-url').fill('https://unsaved.invalid');
  await save(() => ui.locator('#save-rules').click());
  assert((await saved()).admin_url === savedConnection.admin_url && await ui.locator('#admin-url').inputValue() === 'https://unsaved.invalid',
    'saving rules never attaches an existing management key to a draft address');
  await ui.locator('#admin-url').fill(savedConnection.admin_url);
  checks.push('separate management connection, rule and notification drafts');
  const gradeCache = (grade) => ui.locator(`#quality-${grade}-cache`);
  const gradeTTFT = (grade) => ui.locator(`#quality-${grade}-ttft`);
  const gradeLegend = ui.locator('#quality-grade-legend');
  assert(await ui.locator('[data-field=cache-enabled], [data-field=ttft-enabled], [data-field=confirmation-seconds]').count() === 0,
    'legacy per-group limits and abnormal confirmation duration are removed');
  assert(await gradeCache('healthy').inputValue() === '90' && await gradeTTFT('fair').inputValue() === '20' &&
    (await gradeLegend.textContent()).includes('优秀：缓存 ≥90% 且首字 ≤8 秒'), 'shared grade fields and legend use the default policy');
  const beforeInvalidGrades = JSON.stringify(await saved());
  for (const [input, invalid, restored, message] of [
    [gradeCache('healthy'), '101', '90', '须为 0–100%'],
    [gradeTTFT('fair'), '19.9995', '20', '秒，最多 3 位小数'],
    [gradeCache('healthy'), '79', '90', '缓存下限不得递增'],
    [gradeTTFT('fair'), '11.999', '20', '首字上限不得递减'],
  ]) {
    await input.fill(invalid);
    await ui.locator('#save-rules').click();
    await ui.locator('#action-message').getByText(new RegExp(message)).waitFor();
    assert(JSON.stringify(await saved()) === beforeInvalidGrades, 'an invalid grade policy is not saved');
    await input.fill(restored);
  }
  await gradeCache('healthy').fill('92.5');
  await gradeCache('good').fill('85');
  await gradeTTFT('good').fill('18');
  assert((await gradeLegend.textContent()).includes('优秀：缓存 ≥90% 且首字 ≤8 秒'), 'unsaved threshold edits do not affect the monitor legend');
  await field('excellent', 'priority').fill('80');
  await field('excellent', 'window-seconds').fill('1200');
  await field('excellent', 'retry-seconds').fill('151');
  await ui.locator('#instant-eviction-samples').fill('6');
  await ui.locator('#instant-eviction-hits').fill('4');
  await ui.locator('#instant-eviction-cache').fill('45');
  await ui.locator('#instant-eviction-ttft').fill('55');
  await field('always_on', 'retry-seconds').fill('320');
  const excellentThreshold = field('excellent', 'min-input-tokens');
  for (const invalid of ['0', '40000.5']) {
    await excellentThreshold.fill(invalid);
    assert(!await excellentThreshold.evaluate((input) => input.checkValidity()), `rejects nonpositive or fractional token threshold ${invalid}`);
  }
  await excellentThreshold.fill('56000');
  await field('always_on', 'min-input-tokens').fill('48000');
  assert(await field('excellent', 'elite-cache-minimum').inputValue() === '80' && await field('excellent', 'elite-ttft-maximum').inputValue() === '10', 'independent exclusive thresholds default to 80 percent and 10 seconds');
  await field('excellent', 'elite-enabled').check();
  await field('excellent', 'elite-cache-minimum').fill('85');
  await field('excellent', 'elite-ttft-maximum').fill('8');
  await field('good', 'priority').fill('1');
  assert(await gradeCache('healthy').evaluate((node) => node.classList.contains('rule-customized') && getComputedStyle(node).color === 'rgb(20, 119, 95)') &&
    await excellentThreshold.evaluate((node) => node.classList.contains('rule-customized') && getComputedStyle(node).color === 'rgb(20, 119, 95)') &&
    !await gradeTTFT('healthy').evaluate((node) => node.classList.contains('rule-customized')), 'changed parameters turn green while default values retain their normal style');
  await save(() => ui.locator('#save-rules').click());
  let c = await saved();
  const openaiGrades = c.platform_quality_grades.openai;
  assert(openaiGrades.healthy.min_cache_ratio === .925 && openaiGrades.good.min_cache_ratio === .85 &&
    openaiGrades.good.max_first_token_ms === 18000 && c.rule.quality_grades.healthy.min_cache_ratio === .9 &&
    (await gradeLegend.textContent()).includes('优秀：缓存 ≥92.5% 且首字 ≤8 秒'), 'OpenAI grade thresholds save independently and drive the monitor legend');
  assert(c.platform_group_rules.openai.excellent.min_requests === 20 && c.platform_group_rules.openai.excellent.cooldown_seconds === 151 &&
    c.platform_group_rules.openai.excellent.quality_window_seconds === 1200 &&
    c.platform_group_rules.openai.excellent.recovery_samples === 1 && c.platform_group_rules.openai.excellent.recovery_seconds === 0 && c.platform_group_rules.openai.always_on.cooldown_seconds === 320, 'quality rules and always-on retry seconds saved exactly');
  assert(['excellent', 'good', 'general', 'reserve'].every((group) => {
    const rule = c.platform_group_rules.openai[group];
    return rule.instant_eviction_samples === 6 && rule.instant_eviction_hits === 4 && rule.instant_eviction_cache_ratio === .45 && rule.instant_eviction_ttft_ms === 55000;
  }), 'instant eviction settings are shared across all ordinary groups');
  assert(c.platform_group_rules.openai.excellent.min_input_tokens === 56000 && c.platform_group_rules.openai.always_on.min_input_tokens === 48000, 'sampling thresholds are saved as exact token counts for both group types');
  assert(c.platform_group_priorities.openai.excellent === 80, 'independent group rules and priority');
  assert(c.platform_group_rules.openai.excellent.exclusive_min_cache_ratio === .85 && c.platform_group_rules.openai.excellent.exclusive_max_average_first_token_ms === 8000, 'exclusive thresholds save independently of ordinary thresholds');
  assert((await ui.locator('#route-order').innerText()).replace(/\s/g, '') === '2次选组3待选组', 'populated groups keep their fixed route order and renamed labels');
  assert((await ui.locator('[data-group-id=excellent] .group-settings-summary').innerText()).includes('2 个完整异常窗口') && (await ui.locator('[data-group-id=excellent] .group-badge').innerText()).includes('80'), 'management settings summary');
  await ui.locator('#platform-select').selectOption('anthropic');
  assert(await gradeCache('healthy').inputValue() === '90' && await gradeTTFT('good').inputValue() === '12', 'Anthropic inherits the default grade thresholds');
  assert(await excellentThreshold.inputValue() === '40000' && await field('always_on', 'min-input-tokens').inputValue() === '40000', 'OpenAI threshold changes do not affect the Anthropic platform');
  assert(await ui.locator('#runtime-platform').innerText() === 'Anthropic', 'runtime summary follows platform selection without a group renderer');
  assert(await ui.locator('.account-row').count() === 1 && await field('excellent', 'priority').inputValue() === '6', 'platform defaults independent');
  assert(await field('excellent', 'elite-cache-minimum').inputValue() === '80' && await field('excellent', 'elite-ttft-maximum').inputValue() === '10', 'exclusive thresholds are isolated by platform');
  assert(await monitor.locator('.monitor-group-card').count() === 1 && await ui.locator('#overview-total').innerText() === '1' &&
    await ui.locator('#monitor-empty').isHidden() && await ui.locator('#route-order').isHidden() && (await monitor.innerText()).includes('待定不调用'), 'temporary accounts show status in monitoring without entering routing');
  await field('excellent', 'priority').fill('60');
  await excellentThreshold.fill('52000');
  await save(() => ui.locator('#save-rules').click());
  await ui.locator('#platform-select').selectOption('openai');
  assert(await field('excellent', 'priority').inputValue() === '80' &&
    await field('excellent', 'window-seconds').inputValue() === '1200', 'platform round trip');
  assert(await excellentThreshold.inputValue() === '56000' && await field('always_on', 'min-input-tokens').inputValue() === '48000', 'thresholds survive platform round trip independently');
  assert(await field('excellent', 'priority').evaluate((node) => node.classList.contains('rule-customized')), 'saved non-default parameters stay highlighted after a platform round trip');
  assert(await field('excellent', 'elite-cache-minimum').inputValue() === '85' && await field('excellent', 'elite-ttft-maximum').inputValue() === '8', 'exclusive thresholds round trip');
  checks.push('platform/group rule isolation, priorities and management summaries');
  const transfer = await inner.evaluateHandle(() => new DataTransfer());
  await row('2082').dispatchEvent('dragstart', { dataTransfer: transfer });
  await ui.locator('[data-group-id=reserve]').dispatchEvent('drop', { dataTransfer: transfer });
  await ui.locator('#cancel-account-impact').click();
  assert((await saved()).account_settings.find((a) => a.account_id === 2082)?.group === 'good', 'cancelling a drop preserves the original group');
  await row('2082').dispatchEvent('dragstart', { dataTransfer: transfer });
  await ui.locator('[data-group-id=reserve]').dispatchEvent('drop', { dataTransfer: transfer });
  await save(() => ui.locator('#confirm-account-impact').click());
  await page.waitForFunction(() => window.mock.config.account_settings.find((a) => a.account_id === 2082)?.group === 'reserve');
  assert((await ui.locator('#automation-toggle').innerText()) === '启动监控', 'explicit start-monitor label');
  assert(!(await ui.locator('#automation-toggle').isDisabled()), 'default 1.0 multiplier is available when upstream rate is missing');
  await row('2082').locator('.row-edit').click();
  await ui.locator('input[name=rate_mode][value=fixed]').check();
  await ui.locator('#edit-fixed-rate').fill('0');
  await save(() => ui.locator('#edit-save-button').click());
  await ui.locator('#account-dialog').waitFor({ state: 'hidden' });
  assert(!(await ui.locator('#automation-toggle').isDisabled()), 'explicit fixed zero accepted');
  assert((await row('2082').locator('.row-schedule').innerText()) === '停止调用', 'account schedule switch is visible');
  await poll();
  const originalManagementRow = await row('2082').elementHandle();
  const beforeToggleStamp = await stampStatus();
  await poll();
  await waitForStatus(beforeToggleStamp);
  assert(await originalManagementRow.evaluate((node) => node.isConnected), 'a metadata-only poll retains the management row and its handlers');
  await save(() => row('2082').locator('.row-schedule').click());
  assert((await saved()).account_settings.find((a) => a.account_id === 2082).desired_schedulable === false, 'account schedule switch saves off');
  assert(await ui.locator('[data-group-id="reserve"] [data-account-id="2082"]').count() === 1, 'stop-call keeps the account in its group');
  assert((await row('2082').locator('.row-schedule').innerText()) === '恢复调用', 'account schedule switch shows stopped');
  await save(() => row('2082').locator('.row-schedule').click());
  assert((await row('2082').locator('.row-schedule').innerText()) === '停止调用', 'account schedule switch resumes group membership');
  await ui.locator('#new-account-id').fill('2084');
  await save(() => ui.locator('#add-account-button').click());
  await page.evaluate(() => {
    window.mock.snapshot.accounts.push({ ...window.mock.snapshot.accounts[0], id: 2084, name: '常开 API Key', priority: 5 });
  });
  await poll();
  await row('2084').getByText('常开 API Key', { exact: true }).waitFor();
  await row('2084').locator('.row-edit').click();
  await ui.locator('#edit-group').selectOption('always_on');
  await save(() => ui.locator('#edit-save-button').click());
  await ui.locator('#account-dialog').waitFor({ state: 'hidden' });
  assert((await ui.locator('#route-order .parallel').innerText()) === '常用组 · 并行', 'always-on account creates a parallel route');
  const setFallback = async (id, eligible) => {
    await row(id).locator('.row-edit').click();
    await ui.locator('#edit-fallback').setChecked(eligible);
    await save(() => ui.locator('#edit-save-button').click());
    await ui.locator('#account-dialog').waitFor({ state: 'hidden' });
  };
  await setFallback('2081', true);
  await setFallback('2082', true);
  await row('2084').locator('.row-edit').click();
  await ui.locator('#edit-fallback').check();
  await ui.locator('#edit-save-button').click();
  assert((await ui.locator('#edit-rate-error').innerText()).includes('每个平台最多设置 2 个托底账号') &&
    (await saved()).account_settings.filter((a) => a.fallback).map((a) => a.account_id).join(',') === '2081,2082',
    'the third same-platform fallback fails before replacing the two saved entries');
  await ui.locator('#account-dialog').press('Escape');
  await save(() => ui.locator('#automation-toggle').click());
  assert((await saved()).automation_enabled, 'automation saved');
  assert((await ui.locator('#automation-toggle').innerText()) === '停止监控', 'explicit stop-monitor label');
  assert(await ui.locator('#save-rules').isDisabled() && await ui.locator('#reset-rules').isDisabled() && await field('excellent', 'priority').isDisabled(), 'save, restore defaults and parameters lock while automation is enabled');
  assert((await tokenFields.evaluateAll((inputs) => inputs.map((input) => input.disabled))).every(Boolean), 'all token thresholds lock while monitoring runs');
  assert(!(await ui.locator('#new-account-id').isDisabled()) &&
    await ui.locator('#add-account-button').isEnabled() &&
    !(await row('2081').locator('.row-edit').isDisabled()), 'account additions and edits remain available while automation is enabled');
  assert(await ui.locator('#save-config').isDisabled() && await ui.locator('#admin-url').isDisabled(), 'connection settings lock while automation is enabled');
  assert(await row('2081').evaluate((node) => node.draggable === true), 'account group movement remains available while automation is enabled');
  assert(await row('2081').locator('.row-schedule').isDisabled(), 'stop-call configuration locks while automation is enabled');
  assert(await field('excellent', 'elite-cache-minimum').isDisabled() && await field('excellent', 'elite-ttft-maximum').isDisabled(), 'exclusive settings lock while running');
  assert(!(await monitor.innerText()).includes('850ms'), 'old monitoring snapshot stays hidden after enable');
  await poll();
  assert(!(await monitor.innerText()).includes('850ms') && await ui.locator('#manual-poll').isDisabled(), 'old session snapshots cannot restore previous samples or enable collection controls');
  await page.evaluate(() => {
    Object.assign(window.mock.snapshot, { mode: 'automatic', sampling_active: true,
      sampling_since: new Date(Date.now()).toISOString(), polling: false, next_poll: new Date(Date.now() + 60000).toISOString() });
    Object.assign(window.mock.snapshot.accounts[0], { state: 'sampling', requests: 0, complete: false,
      cache_ratio: null, average_first_token_ms: null, first_token_samples: 0, fallback: true, fallback_state: '待命' });
    Object.assign(window.mock.snapshot.accounts[1], { fallback: true, fallback_state: '恢复中' });
  });
  await poll();
  assert(await monitorButton('2081').innerText() === '等待采样 · 可调用', 'new session exposes live sampling state');
  const newSamplingCell = await monitorRow('2081').locator('.monitor-current-progress').innerText();
  assert(newSamplingCell === '等待采样' && !newSamplingCell.includes('0/20'), 'no discovered bucket yet does not imply a known empty window');
  assert(await schedule('2084').innerText() === '调度中' && await monitorButton('2084').innerText() === '可调用', 'always-on and ordinary winner run together');
  assert(await schedule('2081').innerText() === '调度中' && await schedule('2081').evaluate((node) => getComputedStyle(node).color) === 'rgb(20, 119, 95)', 'current scheduling is shown in green');
  assert((await monitorRow('2081').locator('.monitor-identity > small').innerText()).includes('托底待命') &&
    (await row('2082').locator('.account-identity small').innerText()).includes('托底恢复中'),
    'fallback standby remains eligible for ordinary scheduling and recovery renders independently');
  await page.evaluate(() => { window.mock.snapshot.accounts[1].fallback_state = '退避'; });
  await poll();
  await row('2082').locator('.account-identity small').getByText('托底退避', { exact: false }).waitFor({ state: 'attached' });
  await setFallback('2081', false);
  await setFallback('2082', false);
  await poll();
  assert(!(await monitorRow('2081').locator('.monitor-identity > small').innerText()).includes('托底') &&
    !(await row('2082').locator('.account-identity small').innerText()).includes('托底'),
    'after saving removed eligibility, a stale status poll cannot restore the fallback labels');
  checks.push('account fallback cap, standby, recovery, backoff and eligibility removal');
  assert(!(await ui.locator('#manual-poll').isDisabled()), 'manual collection becomes available in the new session');
  assert(await monitor.locator('tr.monitor-history-row[data-history-account-id="2081"]').count() === 0,
    'account history is empty before moving a live account');
  await row('2081').locator('.row-edit').click();
  await ui.locator('#edit-group').selectOption('excellent');
  await ui.locator('#edit-save-button').click();
  await save(() => ui.locator('#confirm-account-impact').click());
  await ui.locator('#account-dialog').waitFor({ state: 'hidden' });
  await row('2081').locator('.row-edit').click();
  await ui.locator('#edit-group').selectOption('general');
  await ui.locator('#edit-save-button').click();
  await save(() => ui.locator('#confirm-account-impact').click());
  await ui.locator('#account-dialog').waitFor({ state: 'hidden' });
  const movedConfig = await saved();
  await poll();
  assert(movedConfig.account_settings.find((setting) => setting.account_id === 2081)?.group === 'general' &&
    await ui.locator('[data-group-id="general"] [data-account-id="2081"]').count() === 1,
    'live account can be moved to another group without stopping monitoring');
  assert(movedConfig.automation_enabled, 'moving an account does not stop monitoring');
  await ui.locator('#new-account-id').fill('2085');
  await ui.locator('#add-account-button').click();
  assert((await ui.locator('#account-impact-warning').innerText()).includes('关闭'), 'live single addition warns about temporary group shutdown');
  await save(() => ui.locator('#confirm-account-impact').click());
  await page.evaluate(() => window.mock.snapshot.accounts.push({ ...window.mock.snapshot.accounts[0], id: 2085,
    name: '新增 API Key', platform: 'openai', group: 'temporary', state: 'observing' }));
  await poll();
  assert((await saved()).account_ids.includes(2085) && await row('2085').count() === 1,
    'new account can be added while automation is enabled');
  const beforeCountdown = await ui.locator('#monitor-countdown').innerText();
  const beforeManual = await page.evaluate(() => ({ tests: window.mock.requests.filter((r) => r.type === 'config.test').length,
    saves: window.mock.requests.filter((r) => r.type === 'config.save').length,
    polls: window.mock.requests.filter((r) => r.type === 'plugin.status').length, session: window.mock.snapshot.sampling_since }));
  await page.clock.runFor(2100);
  const afterCountdown = await ui.locator('#monitor-countdown').innerText();
  const afterPolls = await page.evaluate(() => window.mock.requests.filter((r) => r.type === 'plugin.status').length);
  assert(afterCountdown !== beforeCountdown && afterPolls === beforeManual.polls, `countdown updates independently of status polling (${beforeCountdown} -> ${afterCountdown}, ${beforeManual.polls} -> ${afterPolls})`);
  const manualMonitorRow = await monitorRow('2081').elementHandle();
  const manualStamp = await stampStatus();
  await ui.locator('#manual-poll').click();
  await ui.locator('#monitor-countdown').getByText('正在采集…').waitFor();
  await waitForStatus(manualStamp);
  assert(await ui.locator('#manual-poll').isDisabled() && await manualMonitorRow.evaluate((node) => node.isConnected),
    'manual snapshot updates polling controls without rebuilding the monitor row');
  assert(await page.evaluate((before) => window.mock.requests.filter((r) => r.type === 'config.test').length === before.tests + 1 &&
    window.mock.requests.filter((r) => r.type === 'config.save').length === before.saves &&
    window.mock.requests.filter((r) => r.type === 'plugin.status').length === before.polls &&
    window.mock.snapshot.sampling_since === before.session, beforeManual), 'manual request uses its returned snapshot without an extra status read, save or session reset');
  await page.evaluate(() => Object.assign(window.mock.snapshot, { polling: false, last_poll: new Date().toISOString(), next_poll: new Date(Date.now() + 60000).toISOString() }));
  await poll();
  assert(!(await ui.locator('#manual-poll').isDisabled()) && (await ui.locator('#monitor-countdown').innerText()).startsWith('下次采集 '), 'completion restores manual collection and countdown');
  const fallbackPolls = await page.evaluate(() => {
    window.mock.omitTestSnapshot = true;
    return window.mock.requests.filter((r) => r.type === 'plugin.status').length;
  });
  const fallbackStamp = await stampStatus();
  await ui.locator('#manual-poll').click();
  await waitForStatus(fallbackStamp);
  assert(await page.evaluate((before) => window.mock.requests.filter((r) => r.type === 'plugin.status').length === before + 1, fallbackPolls) &&
    await ui.locator('#manual-poll').isDisabled(), 'manual response without a snapshot falls back to one status read and updates the busy state');
  await page.evaluate(() => {
    window.mock.omitTestSnapshot = false;
    window.mock.snapshot.polling = false;
    window.mock.snapshot.next_poll = new Date(Date.now() + 60000).toISOString();
  });
  checks.push('manual collection, session boundary and live countdown');
  await page.evaluate(() => {
    Object.assign(window.mock.snapshot.accounts[1], { state: 'unavailable', schedulable: false,
      availability_reason: '账号过载至 2026-11-19T11:05:00Z', reason: '账号过载至 2026-11-19T11:05:00Z' });
  });
  await poll();
  assert(await row('2082').count() === 1 && !(await row('2082').locator('.row-edit').isDisabled()), 'host-unavailable account remains listed and editable during monitoring');
  assert(await unavailable('reserve').locator('.exception-row[data-monitor-account-id="2082"]').count() === 1 && await monitorButton('2082').evaluate((node) => node.classList.contains('unavailable')), 'running host-unavailable state remains visible in account monitoring');
  assert(await schedule('2082').innerText() === '未调度' && await schedule('2082').evaluate((node) => getComputedStyle(node).color) === 'rgb(105, 118, 110)', 'closed scheduling is shown in gray in the unavailable list');
  assert((await unavailable('reserve').locator('thead').innerText()).includes('调度情况'), 'unavailable lists also have a scheduling column');
  await monitorButton('2082').click();
  assert((await ui.locator('#runtime-detail-host').innerText()).includes('账号过载至') && (await ui.locator('#runtime-detail-reason').innerText()).includes('账号过载至'), 'running details show the exact host reason');
  await ui.locator('[data-close-runtime]').last().click();
  await page.evaluate(() => {
    const at = (secs) => new Date(Date.now() + secs * 1000).toISOString();
    Object.assign(window.mock.snapshot.accounts[0], { state: 'ready', requests: 20, complete: true,
      cache_ratio: .78, average_first_token_ms: 850, first_token_samples: 20 });
    window.mock.snapshot.accounts[0].quality_sampling = { ...window.mock.snapshot.accounts[0].quality_sampling, history: [
      window.qualityWindow(at(-60), { requests: 20, cache_ratio: .78, average_first_token_ms: 850, first_token_samples: 20 }),
    ] };
    Object.assign(window.mock.snapshot.accounts[1], { state: 'group_wait', schedulable: false,
      reason: '', availability_reason: '', first_token_limit_reached: true });
  });
  await poll();
  assert(await monitorButton('2081').innerText() === '可调用', 'ready account returns to the callable list');
  assert((await monitor.innerText()).includes('850ms') && await unavailable('reserve').locator('.exception-row.waiting[data-monitor-account-id="2082"]').count() === 1, 'active metrics render and group-wait accounts move to the unavailable area');
  await monitorButton('2082').click();
  assert((await ui.locator('#runtime-detail-ttft').innerText()).includes('14 / 20 · 已达 5000 条扫描上限'), 'unavailable account retains independent sampling details');
  await ui.locator('[data-close-runtime]').last().click();
  for (const state of ['exclusive_wait', 'manually_disabled', 'unknown', 'recovering']) {
    await page.evaluate((value) => Object.assign(window.mock.snapshot.accounts[1], { state: value, read_ok: value !== 'unknown',
      error: value === 'unknown' ? '管理 API 权限不足：当前密钥未开放此操作' : '' }), state);
    await poll();
    assert(await unavailable('reserve').locator('[data-monitor-account-id="2082"]').count() === 1 && await monitor.locator('[data-monitor-account-id="2082"]').count() === 1, `${state} appears once in its group unavailable area`);
    if (state === 'unknown') {
      assert(await schedule('2082').innerText() === '待同步', 'an unread account does not claim scheduling is closed');
      await monitorButton('2082').click();
      assert((await ui.locator('#runtime-detail-error').innerText()).includes('管理 API 权限不足') &&
        await ui.locator('#runtime-detail-error-requests').innerText() === '宿主暂不提供，不能统计502',
        'unread account exposes management permission diagnostics without inferring model errors');
      await ui.locator('[data-close-runtime]').last().click();
    }
  }
  await monitorButton('2081').click();
  assert(await ui.locator('#runtime-detail-base-url').getAttribute('href') === 'https://relay.example.com/v1' &&
    await ui.locator('#runtime-detail-base-url').innerText() === 'https://relay.example.com/v1',
    'runtime details expose the same account address');
  assert(await ui.locator('#runtime-detail-cache').innerText() === '78.0% · 20 次' &&
    (await ui.locator('#runtime-detail-ttft').innerText()).includes('850 ms · 当前窗口均值 · 20 / 20'),
    'monitor displays all-sample cache and TTFT means');
  await ui.locator('[data-close-runtime]').last().click();
  await page.evaluate(() => {
    const since = new Date().toISOString();
    const previous = new Date(Date.now() - 200000).toISOString();
    const at = (secs) => new Date(Date.now() + secs * 1000).toISOString();
    Object.assign(window.mock.snapshot.accounts[0], {
      state: 'paused', schedulable: false, reason: '缓存命中低于下限',
      error: '管理 API 连接失败或超时：ui-secret-canary <em>transport</em>', priority: 8,
      requests: 20, complete: true, cache_ratio: .58, average_first_token_ms: 1122, first_token_samples: 20,
      min_input_tokens: 40000, excluded_small_requests: 9, excluded_unknown_requests: 2,
      status_since: since, failure_kind: 'quality', failure_count: 5, temporary_failures: 1,
      recovery_attempts: 4, recovery_failures: 3, last_failure_at: since, last_recovery_attempt_at: previous,
      next_retry_at: new Date(Date.now() + 600000).toISOString(), degradation_level: 2,
      recovery_failure_kind: 'quality_window', recovery_failure_at: since,
      quality_bad_windows: 2, quality_good_windows: 0, quality_scan_limit_reached: true, error_metrics_available: false,
      quality_sampling: { window_known: true, requests: 6, first_token_samples: 6,
        cache_ratio: null, average_first_token_ms: null, bad_windows: 2, good_windows: 0,
        min_input_tokens: 40000, excluded_small_requests: 2, excluded_unknown_requests: 1,
        input_tokens: 120000, output_tokens: 18000, cache_creation_tokens: 4000,
        cache_read_tokens: 90000, total_cost: .08, actual_cost: .06, duration_ms: 9000, duration_samples: 6,
        last_evaluated_at: since, reason: '缓存命中低于下限',
        instant_trigger: 'TTFT above 60000 ms hit 3/5', instant_samples: [
          { cache_ratio: .62, first_token_ms: 61000 }, { cache_ratio: .64, first_token_ms: 62000 },
          { cache_ratio: .66, first_token_ms: 63000 }, { cache_ratio: .61, first_token_ms: 64000 },
          { cache_ratio: .63, first_token_ms: 65000 }],
        models: [
          { model: 'gpt-fixture', request_type: 'stream', requests: 4, cache_ratio: .8, average_first_token_ms: 810, first_token_samples: 4 },
          { model: 'other-model-fixture', request_type: 'sync', requests: 2, cache_ratio: .6, average_first_token_ms: 840, first_token_samples: 2 },
        ],
        history: [
          window.qualityWindow(at(-60), { cache_ratio: .451, average_first_token_ms: 902, excluded_small_requests: 4,
            excluded_unknown_requests: 1, result: 'abnormal', reason: '账号窗口整体缓存过低', models: [
              { model: 'gpt-fixture', request_type: 'stream', requests: 12, cache_ratio: .4, average_first_token_ms: 900, first_token_samples: 12,
                input_tokens: 240000, output_tokens: 60000, cache_creation_tokens: 6000, cache_read_tokens: 180000,
                total_cost: .24, actual_cost: .2, duration_ms: 18000, duration_samples: 12 },
              { model: 'other-model-fixture', request_type: 'sync', requests: 8, cache_ratio: .7, average_first_token_ms: 906, first_token_samples: 8 },
            ], input_tokens: 400000, output_tokens: 120000, cache_creation_tokens: 10000, cache_read_tokens: 300000,
            total_cost: .42, actual_cost: .37, duration_ms: 32000, duration_samples: 20 }),
          window.qualityWindow(at(-280), { cache_ratio: .733, average_first_token_ms: null,
            first_token_samples: 4, result: 'unknown', reason: '账号窗口首字样本不足', models: [
              { model: '<img src=x onerror=alert(1)> ui-secret-canary', request_type: 'stream', requests: 20,
                cache_ratio: .733, average_first_token_ms: null, first_token_samples: 4 },
            ] }),
          window.qualityWindow(at(-170), { cache_ratio: .922, average_first_token_ms: 812, excluded_small_requests: 6, recorded_at: at(-8),
            quality_grade: 'good', excellent_requests: 7, good_requests: 10, fair_requests: 0, abnormal_requests: 3, models: [
            { model: 'other-model-fixture', request_type: 'sync', requests: 20, cache_ratio: .922, average_first_token_ms: 812, first_token_samples: 20 },
          ] }),
          window.qualityWindow(at(-390), { cache_ratio: .614, average_first_token_ms: 617 }),
        ] },
    });
    Object.assign(window.mock.snapshot.accounts[1], { state: 'manual_change', reason: '运行监控后检测到宿主将账号设为不可调度；已进入手动操作组，保持调度关闭' });
    Object.assign(window.mock.snapshot.accounts[3], { min_input_tokens: 48000, requests: 20, complete: true,
      cache_ratio: .6, average_first_token_ms: 950, first_token_samples: 20, excluded_small_requests: 5, excluded_unknown_requests: 1,
      quality_sampling: { window_known: true, min_input_tokens: 48000, requests: 9, first_token_samples: 8,
        excluded_small_requests: 7, excluded_unknown_requests: 0, bad_windows: 0, good_windows: 0,
        history: [window.qualityWindow(at(-42), { min_input_tokens: 48000, cache_ratio: .335, average_first_token_ms: 1510,
          excluded_small_requests: 5, excluded_unknown_requests: 1, result: 'unknown', reason: '常用组仅观察', models: [
            { model: 'always-fixture', request_type: 'stream', requests: 20, cache_ratio: .335, average_first_token_ms: 1510, first_token_samples: 20 },
          ] })] },
    });
  });
  await poll();
  await unavailable('general').locator('.exception-row.recoverable[data-monitor-account-id="2081"]').waitFor();
  await unavailable('reserve').locator('.exception-row.manual[data-monitor-account-id="2082"]').waitFor();
  assert(await unavailable('general').evaluate((node) => node.classList.contains('has-exceptions') &&
    getComputedStyle(node).boxShadow.includes('rgb(191, 81, 70)') &&
    getComputedStyle(node.querySelector('.exception-alert-icon')).backgroundColor === 'rgb(167, 68, 57)' &&
    getComputedStyle(node.querySelector('.exception-count')).backgroundColor === 'rgb(167, 68, 57)'),
    'unavailable area with accounts uses strong alert border, icon and count');
  const yellow = 'rgb(150, 101, 21)';
  assert(await unavailable('reserve').locator('.exception-row.manual').evaluate((node) => getComputedStyle(node).backgroundColor) === 'rgb(255, 251, 235)' &&
    await monitorButton('2082').evaluate((node) => getComputedStyle(node).color) === yellow, 'manual area and account status use yellow');
  assert(await row('2081').count() === 1 && await row('2082').count() === 1, 'rule and manual exceptions remain listed in account management');
  assert(await monitorButton('2082').innerText() === '用户手动操作' && await monitorButton('2081').locator('.monitor-status-label').innerText() === '可自动恢复' &&
    (await monitorButton('2081').locator('.monitor-retry-countdown').innerText()).startsWith('重试剩余 ') &&
    await monitorButton('2082').locator('.monitor-retry-countdown').count() === 0 &&
    !(await unavailable('reserve').innerText()).includes('运行监控后检测到宿主'), 'unavailable rows use recovery/manual status labels without repeating the full explanation');
  assert((await unavailable('reserve').locator('.monitor-identity').innerText()).startsWith('备用 API Key\nID 2082 ·') &&
    (await unavailable('reserve').locator('thead th').allTextContents()).join('|') === '账号|采用倍率|调度情况|当前进度|缓存比例|平均首字时间|运行状态', 'unavailable rows reuse the current and period layout');
  assert(!(await row('2081').locator('.row-edit').isDisabled()) && await row('2082').locator('.row-schedule').isDisabled(), 'account configuration stays editable while stop-call remains locked during monitoring');
  assert(await monitorRow('2081').count() === 1 && await monitorRow('2081').evaluate((node) =>
    node.classList.contains('monitor-window-row') && node.cells.length === 7),
  'current and previous rows share one identity, rate, schedule and state');
  assert(await historyRows('2081').count() === 3 &&
    (await historyRows('2081').nth(0).innerText()).includes('45.1%') &&
    await historyRows('2081').nth(0).locator('.monitor-period-cell .quality-grade').innerText() === '异常' &&
    await historyRows('2081').nth(1).locator('.monitor-period-cell .quality-grade').innerText() === '良好' &&
    (await historyRows('2081').nth(1).locator('.monitor-period-cell').textContent()).includes('17/20 达标 · 异常 3') &&
    await historyRows('2081').nth(2).locator('.monitor-period-cell .quality-grade').innerText() === '待评估' &&
    await historyRows('2081').nth(0).isVisible() && await historyRows('2081').nth(1).isHidden() &&
    await historyRows('2081').nth(2).isHidden(), 'period one is visible and later periods are collapsed');
  const windowMetric = (row, name) => row.locator(`.monitor-window-${name}`).innerText();
  const newestCache = await monitorRow('2081').locator('.monitor-window-cache').innerText();
  const newestSample = await monitorRow('2081').locator('.monitor-current-progress').innerText();
  const previousCache = await windowMetric(historyRows('2081').nth(1), 'cache');
  const previousSample = await historyRows('2081').nth(1).innerText();
  assert(newestCache === '58.0%' &&
    (await monitorRow('2081').locator('.monitor-window-ttft').innerText()).includes('1122ms') &&
    newestSample.includes('有效 6/20') &&
    previousCache.includes('92.2%') && previousSample.includes('周期 2') && previousSample.includes('有效 20/20') &&
    (await windowMetric(historyRows('2081').nth(1), 'ttft')).includes('812ms') &&
    !(await monitor.innerText()).includes('gpt-fixture') && !(await monitor.innerText()).includes('scan-capped-fixture') &&
    await monitorRow('2081').locator('.monitor-identity strong').innerText() === '主力 API Key' &&
    (await monitorRow('2081').locator('.monitor-identity small').innerText()).startsWith('ID 2081 ·'), `cycle labels and times live with TTFT (${newestCache}|${previousCache}|${previousSample})`);
  const currentProgress = monitorRow('2081').locator('.monitor-current-progress');
  const currentSample = await currentProgress.innerText();
  assert(currentSample.includes('有效 6/20') && currentSample.includes('剔除 3：小请求 2 / 容量未知 1') &&
    !currentSample.includes('均值 16') && !currentSample.includes('小请求 9') && !currentSample.includes('gpt-fixture'),
    'sampling-cell shows the latest completed window without model details');
  const originalProgress = await currentProgress.elementHandle();
  const originalEvent = await ui.locator('#event-rows > tr').first().elementHandle();
  const unchangedDataStamp = await stampStatus();
  await poll();
  await waitForStatus(unchangedDataStamp);
  assert(await originalProgress.evaluate((node) => node.isConnected) &&
    await originalEvent.evaluate((node) => node.isConnected), 'unchanged account and event data retain the open sampling disclosure and event row');
  for (const [state, label] of [['failed', '采集失败'], ['timeout', '采集超时'], ['skipped', '整轮超时 · 已跳过'], ['unconfirmed', '进度未确认'], ['no_samples', '暂无有效样本']]) {
    await page.evaluate((sampleState) => {
      window.mock.snapshot.accounts[0].sample_state = sampleState;
    }, state);
    await poll();
    assert((await currentProgress.innerText()).includes(label) &&
      await windowMetric(monitorRow('2081'), 'cache') === '—' &&
      await windowMetric(monitorRow('2081'), 'ttft') === '—' &&
      await historyRows('2081').nth(0).locator('.quality-grade').innerText() === '异常',
      `${state} hides unconfirmed live data and retains the previous window`);
    if (state === 'failed') {
      await monitorButton('2081').click();
      assert(await ui.locator('#runtime-detail-error-requests').innerText() === '本轮未完成，未统计',
        'failed collection is distinct from missing host fields');
      await ui.locator('[data-close-runtime]').last().click();
    }
  }
  await page.evaluate(() => {
    const snapshot = window.mock.snapshot;
    snapshot.collection = { duration_ms: 420, usage_pages: 4, slowest_account_id: 2081, slowest_duration_ms: 300, timeout_accounts: 1, skipped_accounts: 2 };
    Object.assign(snapshot.accounts[0], { sample_state: 'collecting', usage_errors: {
      samples: 8, http_status_samples: 8, error_flag_samples: 6, http_502: 0, http_5xx: 2,
    } });
  });
  await poll();
  await monitorButton('2081').click();
  assert((await ui.locator('#runtime-detail-sampling').innerText()).includes('6/20') &&
    (await ui.locator('#runtime-detail-error-requests').innerText()).includes('502 0 · 5xx 2 · 本轮最近 8 条用量') &&
    (await ui.locator('#runtime-detail-error-requests').innerText()).includes('错误标记字段 6/8') &&
    (await ui.locator('#runtime-collection').textContent()).includes('420 ms · 用量 4 页 · 最慢 #2081（300 ms） · 超时 1 · 跳过 2'),
    'current sampling, HTTP coverage and collection diagnostics are distinct');
  await ui.locator('[data-close-runtime]').last().click();
  await page.evaluate(() => {
    const snapshot = window.mock.snapshot;
    delete snapshot.accounts[0].sample_state;
    delete snapshot.accounts[0].usage_errors;
    delete snapshot.collection;
  });
  await page.evaluate(() => {
    const at = (secs) => new Date(Date.now() + secs * 1000).toISOString();
    const account = window.mock.snapshot.accounts[0];
    account.quality_sampling = {
      ...account.quality_sampling,
      requests: 0,
      first_token_samples: 0,
      cache_ratio: null,
      average_first_token_ms: null,
      models: [],
      history: [window.qualityWindow(at(-20), {
        requests: 20,
        cache_ratio: .812,
        average_first_token_ms: 912,
        first_token_samples: 20,
        excluded_small_requests: 2,
        excluded_unknown_requests: 0,
      })],
    };
    Object.assign(account, { requests: 0, cache_ratio: null, average_first_token_ms: null, first_token_samples: 0 });
  });
  await poll();
  assert(await historyRows('2081').count() === 1 &&
    (await historyRows('2081').first().innerText()).includes('周期 1') &&
    (await historyRows('2081').first().innerText()).includes('81.2%') &&
    (await monitorRow('2081').locator('.monitor-current-progress').innerText()).includes('有效 0/20'),
    'the first just-sealed window remains visible after the live window resets');
  await page.evaluate(() => {
    const at = (secs) => new Date(Date.now() + secs * 1000).toISOString();
    const account = window.mock.snapshot.accounts[0];
    account.quality_sampling = {
      ...account.quality_sampling,
      requests: 6,
      first_token_samples: 6,
      models: [
        { model: 'gpt-fixture', request_type: 'stream', requests: 4, cache_ratio: .8, average_first_token_ms: 810, first_token_samples: 4 },
        { model: 'other-model-fixture', request_type: 'sync', requests: 2, cache_ratio: .6, average_first_token_ms: 840, first_token_samples: 2 },
      ],
      history: [
        window.qualityWindow(at(-60), { cache_ratio: .451, average_first_token_ms: 902, excluded_small_requests: 4,
          excluded_unknown_requests: 1, result: 'abnormal', reason: '账号窗口整体缓存过低', models: [
            { model: 'gpt-fixture', request_type: 'stream', requests: 12, cache_ratio: .4, average_first_token_ms: 900, first_token_samples: 12,
              input_tokens: 240000, output_tokens: 60000, cache_creation_tokens: 6000, cache_read_tokens: 180000,
              total_cost: .24, actual_cost: .2, duration_ms: 18000, duration_samples: 12 },
            { model: 'other-model-fixture', request_type: 'sync', requests: 8, cache_ratio: .7, average_first_token_ms: 906, first_token_samples: 8 },
          ], input_tokens: 400000, output_tokens: 120000, cache_creation_tokens: 10000, cache_read_tokens: 300000,
          total_cost: .42, actual_cost: .37, duration_ms: 32000, duration_samples: 20 }),
        window.qualityWindow(at(-280), { cache_ratio: .733, average_first_token_ms: null, first_token_samples: 4,
          result: 'unknown', reason: '账号窗口首字样本不足', models: [
            { model: '<img src=x onerror=alert(1)> ui-secret-canary', request_type: 'stream', requests: 20,
              cache_ratio: .733, average_first_token_ms: null, first_token_samples: 4 },
          ] }),
        window.qualityWindow(at(-170), { cache_ratio: .922, average_first_token_ms: 812, excluded_small_requests: 6,
          quality_grade: 'good', excellent_requests: 7, good_requests: 9, fair_requests: 1, abnormal_requests: 3,
          recorded_at: at(-8), models: [
            { model: 'other-model-fixture', request_type: 'sync', requests: 20, cache_ratio: .922, average_first_token_ms: 812, first_token_samples: 20 },
          ] }),
      ],
    };
    Object.assign(account, { requests: 6, cache_ratio: .58, average_first_token_ms: 1122, first_token_samples: 6 });
  });
  await poll();
  assert(await historyRows('2081').nth(1).isHidden() && await historyRows('2081').nth(2).isHidden(), 'later completed periods remain collapsed');
  assert(
    previousSample.includes('有效 20/20 · ≥40K') && previousSample.includes('剔除 6：小请求 6 / 容量未知 0') &&
    (await historyRows('2081').nth(0).locator('.monitor-window-sample > span').getAttribute('title')).includes('均值仅作诊断') &&
    (await windowMetric(historyRows('2081').nth(1), 'ttft')).includes('812ms'), 'completed periods distinguish cache, exclusions and TTFT');
  assert(await historyRows('2084').count() === 1 && (await historyRows('2084').innerText()).includes('33.5%') &&
    await monitorButton('2084').locator('.monitor-status-label').innerText() === '可调用',
  'one real always-on window is shown with no padded history or quality pause');
  await monitorButton('2081').click();
  const detail = (field) => ui.locator(`#runtime-detail-${field}`).innerText();
  let accountEvents = ui.locator('#runtime-account-events > li');
  const firstCompletedWindow = await ui.locator('#runtime-quality-windows > li').first().elementHandle();
  assert(await accountEvents.count() === 10 &&
    JSON.stringify(await accountEvents.locator('p').allTextContents()) === JSON.stringify(
      ['操作 30', '操作 29', '操作 28', '操作 27', '操作 26', '操作 25', '操作 24', '操作 23', '操作 22', '操作 21']) &&
    await ui.locator('#runtime-account-events-page-label').innerText() === '共 30 条' &&
    await ui.locator('#runtime-account-events-page').innerText() === '第 1 / 3 页' &&
    await ui.locator('#runtime-account-events-empty').isHidden(), 'account details paginate the latest 30 operations, newest first');
  assert(!(await ui.locator('#runtime-instant-reason').innerText()).includes('TTFT above 60000 ms hit 3/5'),
    'instant-eviction snapshot reflects the current rolling samples rather than stale prior trigger text');
  await ui.locator('#runtime-account-events-next').click();
  assert(await ui.locator('#runtime-account-events-page').innerText() === '第 2 / 3 页' &&
    await accountEvents.count() === 10 &&
    await accountEvents.first().locator('p').innerText() === '操作 20', 'account operation pagination advances to the second page');
  await ui.locator('#runtime-account-events-next').click();
  assert(await ui.locator('#runtime-account-events-page').innerText() === '第 3 / 3 页' &&
    await accountEvents.count() === 10 &&
    await accountEvents.first().locator('p').innerText() === '操作 10' &&
    await ui.locator('#runtime-account-events-next').isDisabled(), 'account operation pagination ends at the third page');
  await ui.locator('#runtime-account-events-prev').click();
  await ui.locator('#runtime-account-events-prev').click();
  assert(await ui.locator('#runtime-account-events-page').innerText() === '第 1 / 3 页', 'account operation pagination returns to the first page');
  await page.evaluate(() => window.mock.snapshot.events.push(
    { time: new Date().toISOString(), account_id: '2081', action: 'recovery_trial', message: 'ui-secret-canary <em>按原组优先级恢复</em>' },
    { time: new Date().toISOString(), account_id: 2082, action: 'paused', message: '其他账号的操作', category: 'recovery' }
  ));
  await poll();
  accountEvents = ui.locator('#runtime-account-events > li');
  assert(await accountEvents.count() === 10 &&
    await ui.locator('#runtime-account-events-page-label').innerText() === '共 30 条' &&
    await accountEvents.first().locator('.event-action').innerText() === '恢复试运行' &&
    await accountEvents.first().locator('p').innerText() === '[密钥已隐藏] <em>按原组优先级恢复</em>' &&
    (await accountEvents.first().locator('time').innerText()) !== '—' &&
    await accountEvents.locator('em').count() === 0 &&
    !(await ui.locator('#runtime-account-events').innerText()).includes('其他账号的操作'),
    'open account details refresh their own operation time, localized action and safe reason without mixing other accounts');
  assert(await firstCompletedWindow.evaluate((node) => node.isConnected) && !await originalEvent.evaluate((node) => node.isConnected),
    'event-only changes rebuild the event rows but retain the open account quality windows');
  await ui.locator('#event-rows').getByText('备用 API Key · ID 2082', { exact: true }).first().waitFor({ state: 'attached' });
  checks.push('latest 30 paginated account operations, empty state, live updates and safe display');
  assert((await detail('recovery')).includes('按原组优先级试运行') && (await detail('next-retry')).includes('本次等待 10 分'), 'paused account shows the next retry and actual wait duration');
  assert(await detail('failure-kind') === '质量异常' && await detail('failure-counts') === '5 / 1' && await detail('recovery-counts') === '4 / 3', 'failure and recovery counts are separate');
  assert(await detail('priority') === '当前 8 · 配置 8' && (await detail('degradation')).includes('2 级 · 仅影响重试间隔，不改组或优先级'), 'backoff tier does not change priority');
  assert((await ui.locator('#runtime-retry-timeline-list').innerText()).includes('预计重试') &&
    (await ui.locator('#runtime-retry-timeline-list').innerText()).includes('当前退避 2 级'), 'retry timeline shows the upcoming attempt and tier');
  assert(await detail('error-requests') === '宿主暂不提供，不能统计502' &&
    await detail('recovery-failure') === '质量窗口未达标',
    'missing host error metrics remain unknown; recovery failure is classified');
  assert((await ui.locator('#runtime-sync-error').innerText()).includes('采集 / 同步错误') &&
    await detail('error') === '管理 API 连接失败或超时：[密钥已隐藏] <em>transport</em>' &&
    await ui.locator('#runtime-detail-error em').count() === 0, 'management diagnostics are plain text, redacted and distinct from model-request errors');
  assert((await detail('quality-windows')).includes('异常 2 / 2 · 恢复需 1 个完整非异常窗口'), 'quality progress includes the fault threshold and one-window recovery rule');
  const currentWindows = ui.locator('#runtime-quality-current-windows > li');
  const completedWindows = ui.locator('#runtime-quality-windows > li');
  const detailFilter = await detail('filter');
  assert(detailFilter === '≥40K Token' && await completedWindows.first().locator('.runtime-window-model').count() === 2 &&
    (await completedWindows.first().locator('.runtime-window-model').nth(0).innerText()).includes('gpt-fixture · 流式 · 12 次有效') &&
    (await completedWindows.first().locator('.runtime-window-model').nth(1).innerText()).includes('other-model-fixture · 同步 · 8 次有效') &&
    (await completedWindows.first().locator('.runtime-window-model').nth(0).innerText()).includes('首字 900 ms（12/12）') &&
    'window statistics render cumulative and per-request diagnostics');
  const firstWindowLines = await completedWindows.nth(0).locator('.runtime-window-line').allTextContents();
  assert(await completedWindows.count() === 3 &&
    JSON.stringify(await completedWindows.locator('strong').allTextContents()) === JSON.stringify(['窗口 1 · 异常', '窗口 2 · 良好', '窗口 3 · 待评估']) &&
    (await completedWindows.nth(0).innerText()).includes('账号窗口整体缓存过低') &&
    (await completedWindows.nth(0).innerText()).includes('剔除 5：小请求 4 / 容量未知 1') &&
    (await completedWindows.nth(1).innerText()).includes('缓存 92.2% · 首字 812 ms') &&
    (await completedWindows.nth(2).innerText()).includes('样本不足 4/20') &&
    !(await ui.locator('#runtime-quality').textContent()).includes('缓存 61.4%') &&
    await completedWindows.nth(1).locator('.runtime-window-grade').innerText() === '良好 · 16/20 达标 · 异常 3' &&
    await completedWindows.nth(2).locator('.runtime-window-grade').innerText() === '待评估 · 首字缺失 16' &&
    firstWindowLines.some((line) => line.includes('采样 20') && line.includes('剔除 5：小请求 4 / 容量未知 1')),
    'detail shows the latest three account windows by end time with separate progress and compact metadata');
  const firstWindowText = await completedWindows.first().innerText();
  assert(firstWindowText.includes('Token 830K') &&
    firstWindowText.includes('平均耗时 1600ms') &&
    firstWindowText.includes('速度 3.8k tok/s') &&
    firstWindowText.includes('参考 $0.4200 / 实际 $0.3700'),
    'completed window renders its own cumulative statistics');
  assert((await completedWindows.nth(2).innerText()).includes('<img src=x onerror=alert(1)> [密钥已隐藏]') &&
    (await completedWindows.nth(2).innerText()).includes('首字 均值未知（4/20）') &&
    await completedWindows.nth(2).locator('img').count() === 0, 'window model labels are safe and unavailable averages retain the actual sample count');
  assert(!await ui.locator('#runtime-quality-current').evaluate((node) => node.open), 'unfinished windows are collapsed separately from completed history');
  await ui.locator('#runtime-quality-current-summary').click();
  assert(await currentWindows.count() === 1 && (await currentWindows.nth(0).innerText()).includes('当前窗口 · 采样中') &&
    (await currentWindows.nth(0).innerText()).includes('有效 6/20') &&
    (await currentWindows.nth(0).innerText()).includes('剔除 3：小请求 2 / 容量未知 1') &&
    (await currentWindows.nth(0).innerText()).includes('Token 232K') &&
    (await currentWindows.nth(0).innerText()).includes('平均耗时 1500ms') &&
    (await currentWindows.nth(0).innerText()).includes('速度 2.0k tok/s') &&
    (await currentWindows.nth(0).innerText()).includes('参考 $0.0800 / 实际 $0.0600') &&
    (await currentWindows.nth(0).innerText()).includes('gpt-fixture · 流式 · 4 次有效') &&
    (await currentWindows.nth(0).innerText()).includes('other-model-fixture · 同步 · 2 次有效'),
    'current account window totals six requests across model usage details and keeps its own exclusions');
  const timestamps = await page.evaluate(() => Object.fromEntries(['status_since', 'last_failure_at', 'last_recovery_attempt_at']
    .map((name) => [name, new Date(window.mock.snapshot.accounts[0][name]).toLocaleString('zh-CN', { hour12: false })])));
  assert(await detail('status-since') === timestamps.status_since && await detail('last-failure') === timestamps.last_failure_at &&
    await detail('last-attempt') === timestamps.last_recovery_attempt_at && (await currentWindows.nth(0).innerText()).includes(timestamps.status_since), 'status, failure, attempt and evaluation timestamps come from the snapshot');
  const qualityLabel = monitorRow('2081').locator('.quality-grade');
  assert(await qualityLabel.innerText() === '异常' && await ui.locator('#runtime-detail-quality-grade').innerText() === '异常',
    'account health uses the latest completed period while the current period is incomplete');
  const setQuality = async (cache, ttft, grade) => {
    await page.evaluate(({ cache, ttft, grade }) => {
      const now = Date.now();
      Object.assign(window.mock.snapshot.accounts[0], {
        quality_excellent_requests: grade === 'healthy' ? 20 : 0,
        quality_good_requests: grade === 'good' ? 20 : 0,
        quality_fair_requests: grade === 'fair' ? 20 : 0,
        quality_abnormal_requests: grade === 'abnormal' ? 20 : 0,
        quality_unknown_requests: grade === 'pending' ? 1 : 0,
        quality_grade: grade,
      });
      window.mock.snapshot.accounts[0].quality_sampling.history = [window.qualityWindow(
        new Date(now - 60000).toISOString(), {
          window_start: new Date(now - 150000).toISOString(),
          recorded_at: new Date(now - 55000).toISOString(),
          cache_ratio: cache,
          average_first_token_ms: ttft,
          quality_grade: grade ?? null,
        })];
    }, { cache, ttft, grade });
    const qualityStamp = await stampStatus();
    await poll();
    await waitForStatus(qualityStamp);
  };
  await setQuality(.925, 8000, 'healthy');
  assert(await qualityLabel.innerText() === '优秀', 'the account displays the authoritative top grade');
  await setQuality(.6, 12000, 'good');
  assert(await qualityLabel.innerText() === '良好', 'diagnostic averages do not override a good window');
  await setQuality(.999, 1000, 'abnormal');
  assert(await qualityLabel.innerText() === '异常', 'high diagnostic averages do not override an abnormal window');
  await setQuality(1, 1000);
  assert(await qualityLabel.innerText() === '待评估', 'legacy windows with diagnostic averages only remain pending');
  await setQuality(1, 18000, 'pending');
  assert(await qualityLabel.innerText() === '待评估', 'an authoritative runtime pending grade overrides fallback metrics');
  await setQuality(1, 18000, 'fair');
  assert(await qualityLabel.innerText() === '一般' && await ui.locator('#runtime-detail-quality-grade').innerText() === '一般' &&
    (await ui.locator('#runtime-detail-quality-basis').innerText()).includes('20/20 达标 · 异常 0'),
    'monitor and detail use an authoritative runtime grade');
  assert((await ui.locator('#runtime-quality-scan-limit').innerText()).includes('部分窗口可能未列出') &&
    await ui.locator('#runtime-quality-scan-limit').isVisible(), 'bounded quality scan warns that some windows may be omitted');
  await page.evaluate(() => {
    window.mock.snapshot.accounts[0].quality_sampling.window_known = false;
    window.mock.snapshot.accounts[1].name = '备用 API Key · 已更新';
  });
  await poll();
  await ui.locator('#event-rows').getByText('备用 API Key · 已更新 · ID 2082', { exact: true }).waitFor({ state: 'attached' });
  const unknownWindow = await currentWindows.first().innerText();
  assert(unknownWindow.includes('当前窗口 · 未知') && unknownWindow.includes('进度与剔除数未知') &&
    !unknownWindow.includes('有效 0/20') && !unknownWindow.includes('小请求 0') &&
    await currentWindows.first().locator('.runtime-window-model').count() === 0,
    'scan-capped current account window shows unknown and hides unverified model counts');
  await page.evaluate(() => {
    window.mock.snapshot.accounts[0].quality_sampling.window_known = true;
    window.mock.snapshot.accounts[1].name = '备用 API Key';
  });
  await poll();
  const retryBefore = await detail('next-retry');
  const tableRetryBefore = await monitorButton('2081').locator('.monitor-retry-countdown').innerText();
  const requestsBeforeCountdown = await page.evaluate(() => window.mock.requests.length);
  await page.clock.runFor(2100);
  assert(await detail('next-retry') !== retryBefore && await monitorButton('2081').locator('.monitor-retry-countdown').innerText() !== tableRetryBefore &&
    await page.evaluate(() => window.mock.requests.length) === requestsBeforeCountdown, 'detail and status-column countdowns update locally without a new request');
  for (const width of [1180, 780, 390, 320]) {
    await page.setViewportSize({ width, height: 871 });
    assert(await inner.evaluate(() => {
      const dialog = document.querySelector('#runtime-detail-dialog');
      const box = dialog.getBoundingClientRect();
      return box.left >= 0 && box.right <= innerWidth && dialog.scrollWidth <= dialog.clientWidth + 1;
    }), `runtime detail content fits at ${width}`);
  }
  await page.setViewportSize({ width: 1180, height: 900 });
  await ui.locator('[data-close-runtime]').last().click();
  await monitorButton('2082').click();
  assert((await ui.locator('#runtime-detail-recovery').innerText()).includes('当前调度：关闭') &&
    await ui.locator('#runtime-detail-status').evaluate((node) => getComputedStyle(node).color) === yellow, 'manual details show the actual closed scheduling state in yellow');
  assert((await ui.locator('#runtime-detail-reason').innerText()).includes('运行监控后检测到宿主将账号设为不可调度'), 'full manual reason remains available in the separate detail window');
  await ui.locator('[data-close-runtime]').last().click();
  await page.evaluate(() => { window.mock.snapshot.accounts[1].schedulable = true; });
  await poll();
  assert(await schedule('2082').innerText() === '调度中' && await schedule('2082').evaluate((node) => getComputedStyle(node).color) === 'rgb(20, 119, 95)', 'manual scheduling is reported from the host even when the account is outside automatic management');
  await monitorButton('2082').click();
  assert((await ui.locator('#runtime-detail-status').innerText()).includes('调度开启') && (await ui.locator('#runtime-detail-recovery').innerText()).includes('当前调度：开启'), 'manual details distinguish open scheduling');
  await ui.locator('[data-close-runtime]').last().click();
  await page.evaluate(() => Object.assign(window.mock.snapshot.accounts[2], { platform: 'openai', state: 'manual_change', schedulable: true, reason: '人工开启临时账号调度' }));
  await poll();
  assert(await unavailable('temporary').locator('.exception-row.manual[data-monitor-account-id="2083"]').count() === 1 && !(await ui.locator('#route-order').innerText()).includes('临时'), 'manual temporary account is visible but never enters routing');
  await page.evaluate(() => Object.assign(window.mock.snapshot.accounts[2], { platform: 'anthropic', state: 'temporary', schedulable: false, reason: '临时组不参与调用，优先级固定为 99' }));
  await poll();
  await ui.locator('#platform-select').selectOption('anthropic');
  assert(await unavailable('temporary').locator('.exception-row.inactive[data-monitor-account-id="2083"]').count() === 1 && await schedule('2083').innerText() === '未调度' &&
    (await monitor.locator('[data-monitor-group="temporary"] header').innerText()).includes('1 个账号 · 不参与自动调用') && await ui.locator('#route-order').isHidden(), 'ordinary temporary account remains visible as not participating while running');
  await ui.locator('#platform-select').selectOption('openai');
  await page.evaluate(() => Object.assign(window.mock.snapshot.accounts[0], {
    state: 'recovery_wait', status_since: new Date().toISOString(), next_retry_at: new Date(Date.now() - 10000).toISOString(), reason: '重试到期，等待前序普通组',
  }));
  await poll();
  await monitorButton('2081').getByText('重试到期 · 等待前序组').waitFor();
  assert(await monitorButton('2081').locator('.monitor-retry-countdown').innerText() === '重试已到期', 'expired status-column countdown remains distinguishable from an active cooldown');
  await monitorButton('2081').click();
  assert((await detail('next-retry')).includes('已到期') && (await detail('recovery')).includes('暂不开始试运行'), 'due recovery waiting is not shown as another cooldown or trial');
  await ui.locator('[data-close-runtime]').last().click();
  await page.evaluate(() => {
    const [main, backup] = window.mock.snapshot.accounts;
    const recoveryAttemptAt = Date.now();
    Object.assign(main, { state: 'recovering', schedulable: true, recovery_trial: true, next_retry_at: null,
      quality_good_windows: 1, recovery_started_at: new Date().toISOString(), recovery_deadline: new Date(Date.now() + 900000).toISOString(),
      reason: '恢复试运行：后备组保持开启' });
    Object.assign(backup, { state: 'ready', schedulable: true, priority: 9, reason: '' });
    Object.assign(window.mock.snapshot.accounts[3], { state: 'temporary_retry', schedulable: false, failure_kind: 'temporary',
      last_recovery_attempt_at: new Date(recoveryAttemptAt).toISOString(), next_retry_at: new Date(recoveryAttemptAt + 320000).toISOString(),
      temporary_failures: 2, recovery_attempts: 2, recovery_failures: 1, degradation_level: 1, error_metrics_available: false, error_requests: 0 });
  });
  await poll();
  await monitorButton('2081').getByText('原组恢复试运行').waitFor();
  assert(await monitorButton('2081').locator('.monitor-retry-countdown').count() === 0, 'cooldown countdown clears when recovery trial starts');
  assert(await schedule('2081').innerText() === '调度中' && await schedule('2082').innerText() === '调度中' &&
    await ui.locator('#overview-callable').innerText() === '2', 'trial and lower fallback are both shown as callable');
  await monitorButton('2081').click();
  assert((await detail('recovery')).includes('原组配置优先级 8') && (await detail('recovery')).includes('较低兜底组保持开启') &&
    (await detail('quality-windows')).includes('恢复需 1 个完整非异常窗口') && await detail('recovery-start') !== '—' &&
    await ui.locator('#runtime-detail-recovery-deadline').count() === 0,
    'trial shows original priority, start time and live healthy-window progress');
  await ui.locator('[data-close-runtime]').last().click();
  await monitorButton('2084').getByText('临时异常 · 退避重试').waitFor();
  assert((await monitorButton('2084').locator('.monitor-retry-countdown').innerText()).startsWith('重试剩余 '), 'always-on temporary recovery also shows its countdown in the status column');
  await monitorButton('2084').click();
  assert(await detail('group') === '常用组 · 独立并行' && await detail('priority') === '当前 5 · 配置 5' &&
    await detail('quality-windows') === '常用组不执行质量规则' && await completedWindows.count() === 1 &&
    (await completedWindows.first().innerText()).includes('常用组仅观察') &&
    (await completedWindows.first().innerText()).includes('采样 20 · 均值 20 · ≥48K') &&
    (await completedWindows.first().innerText()).includes('always-fixture · 流式 · 20 次有效') &&
    (await detail('next-retry')).includes('本次等待 5 分 20 秒') && await detail('error-requests') === '宿主暂不提供，不能统计502',
    'always-on temporary faults show actual retry base, observational history, no quality enforcement or false zero errors');
  await ui.locator('[data-close-runtime]').last().click();
  await page.evaluate(() => Object.assign(window.mock.snapshot.accounts[3], {
    state: 'account_error', status: 'error', failure_kind: 'account', next_retry_at: null, reason: '账号状态为 error',
  }));
  await poll();
  assert(await monitorButton('2084').innerText() === '账号异常 · 需人工处理', 'host account error uses the manual-action badge');
  assert(await monitorButton('2084').getAttribute('class') === 'monitor-status account-error', 'host account error is not a manual-change state');
  await monitorButton('2084').click();
  assert(await detail('failure-kind') === '账号异常' && await detail('next-retry') === '—' &&
    (await detail('recovery')).includes('不会自动清除宿主账号错误'), 'host account errors never promise auto-clear or recovery retry');
  await ui.locator('[data-close-runtime]').last().click();
  checks.push('account windows with per-model usage, failure and retry metrics; original-priority trial; manual account-error handling');
  for (const width of [1180, 780, 390, 320]) {
    await page.setViewportSize({ width, height: 871 });
    assert(await inner.evaluate(() => [...document.querySelectorAll('.exception-row')].every((row) => {
      const box = row.getBoundingClientRect();
      return [...row.querySelectorAll('.monitor-status, .rate-pair, .schedule-state')].every((node) => {
        const child = node.getBoundingClientRect();
        return child.left >= box.left - 1 && child.right <= box.right + 1;
      });
    })), `compact exception columns fit inside the list at ${width}`);
    assert(await inner.evaluate(() => {
      if (document.documentElement.clientWidth <= 780) {
        return [...document.querySelectorAll('#monitor-group-list .monitor-window-row')].every((row) =>
          getComputedStyle(row).display === 'grid' && row.cells.length === 7 &&
          [...row.cells].every((cell) => cell.getBoundingClientRect().right <= row.getBoundingClientRect().right + 1));
      }
      const headers = [...document.querySelectorAll('#monitor-group-list .monitor-table thead tr')].map((row) => [...row.children].map((cell) => cell.getBoundingClientRect().left));
      return headers.length > 1 && headers.every((cells) => cells.length === 7 && cells.every((left, index) => Math.abs(left - headers[0][index]) < 1));
    }), `normal and unavailable lists use the same layout at ${width}`);
    assert(await inner.evaluate(() => [...document.querySelectorAll('#monitor-group-list .monitor-table')].every((table) => {
      if (document.documentElement.clientWidth <= 780) {
        const card = table.querySelector('.monitor-window-row');
        return card && [...table.querySelectorAll('.monitor-status')].every((button) =>
          button.scrollWidth <= button.clientWidth + 1 && button.getBoundingClientRect().right <= card.getBoundingClientRect().right + 1);
      }
      const header = table.querySelector('th:last-child');
      return header.getBoundingClientRect().width >= 190 && [...table.querySelectorAll('.monitor-status')].every((button) => {
        const label = button.querySelector('.monitor-status-label');
        return button.scrollWidth <= button.clientWidth + 1 && label.getBoundingClientRect().height <= 2 * parseFloat(getComputedStyle(label).lineHeight) + 1;
      });
    })), `wide status columns keep long states readable within two lines at ${width}`);
  }
  await page.setViewportSize({ width: 1180, height: 900 });
  checks.push('compact monitoring lists and host scheduling colors');
  checks.push('unavailable categories and yellow manual group with scheduling state');
  const eventPageLabel = await ui.locator('#event-page-label').innerText();
  const eventTotalPages = Number(eventPageLabel.match(/第 1 \/ (\d+) 页/)?.[1]);
  assert(eventTotalPages > 1 && await ui.locator('#event-pagination').isVisible(), 'total operation pagination shows multiple pages');
  await ui.locator('#event-next').click();
  await ui.locator('#event-page-label').getByText(`第 2 / ${eventTotalPages} 页`, { exact: true }).waitFor();
  await poll();
  assert(await ui.locator('#event-page-label').innerText() === `第 2 / ${eventTotalPages} 页`, 'log polling preserves page');
  await ui.locator('#event-account-filter').selectOption('2082');
  assert((await ui.locator('#event-rows').innerText()).includes('备用 API Key') &&
    !(await ui.locator('#event-rows').innerText()).includes('主力 API Key'),
    'operation records filter by account');
  await ui.locator('#event-filter-reset').click();
  await ui.locator('#event-keyword-filter').fill('其他账号的操作');
  assert(await ui.locator('#event-rows > tr').count() === 1 &&
    (await ui.locator('#event-rows').innerText()).includes('其他账号的操作'),
    'operation records filter by keyword');
  await ui.locator('#event-filter-reset').click();
  await monitorButton('2081').click();
  const independentAccountEvents = ui.locator('#runtime-account-events > li');
  assert(await ui.locator('#runtime-account-events-page').innerText() === '第 1 / 3 页' &&
    await independentAccountEvents.nth(1).locator('p').innerText() === '操作 30' &&
    !(await ui.locator('#runtime-account-events').innerText()).includes('操作 20'),
    'total operation pagination remains independent from account operation pagination');
  await ui.locator('[data-close-runtime]').last().click();
  assert(!(await ui.locator('#event-clear').isDisabled()), 'clear records is available when records exist');
  await ui.locator('#event-clear').click();
  await ui.locator('#clear-events-confirm').click();
  assert(await ui.locator('#event-page-label').innerText() === '第 1 / 1 页', 'event pagination resets after clear');
  await monitorButton('2081').click();
  assert(await accountEvents.count() === 0 && await ui.locator('#runtime-account-events-empty').isVisible(), 'cleared operation records are also hidden in account details');
  await ui.locator('[data-close-runtime]').last().click();
  checks.push('clear operation records');
  assert(await row('2082').locator('.row-remove').isDisabled(), 'account removal locks while automation is enabled');
  await save(() => ui.locator('#automation-toggle').click());
  assert(!(await saved()).automation_enabled, 'automation can be closed to unlock settings');
  assert(!(await monitor.innerText()).match(/850ms|78\.0%|采样 20/), 'stop hides usage even if the host keeps returning the active snapshot');
  assert(await monitor.locator('.monitor-history-row').count() === 0 && !(await monitor.innerText()).includes('45.1%'), 'stop immediately discards completed-window history for all groups');
  assert(await monitor.locator('.exception-row').count() === 0, 'stop clears runtime exceptions even while the previous snapshot is returned');
  assert(await row('2081').count() === 1 && await row('2082').count() === 1 && !(await row('2081').locator('.row-edit').isDisabled()) && !(await row('2082').locator('.row-schedule').isDisabled()), 'all managed accounts remain editable after stop');
  await monitorButton('2081').click();
  assert(await ui.locator('#runtime-detail-cache').innerText() === '未采集' && await ui.locator('#runtime-detail-ttft').innerText() === '未采集', 'stop also hides metrics in reopened details');
  assert((await ui.locator('#runtime-detail-status').innerText()) === '未启用管理' && await ui.locator('#runtime-detail-recovery').evaluate((node) => node.parentElement.hidden), 'stopped details clear runtime state and recovery countdown');
  assert(await ui.locator('#runtime-diagnostics').isHidden() && await currentWindows.count() === 0 && await completedWindows.count() === 0 &&
    await detail('next-retry') === '—' && await detail('error-requests') === '宿主暂不提供，不能统计502' &&
    await ui.locator('#runtime-sync-error').isHidden() && await ui.locator('#runtime-quality-scan-limit').isHidden(),
    'stop clears prior timestamps, trial, retry, sync errors and bucket diagnostics');
  await ui.locator('[data-close-runtime]').last().click();
  assert(!(await ui.locator('#save-rules').isDisabled()) && !(await ui.locator('#reset-rules').isDisabled()) && !(await ui.locator('#admin-url').isDisabled()) &&
    await monitor.locator('.monitor-retry-countdown').count() === 0, 'settings unlock and status countdowns clear after automation is disabled');
  await save(() => ui.locator('#automation-toggle').click());
  await poll();
  assert(await monitor.locator('.exception-row.manual, .exception-row.recoverable').count() === 0 && !(await monitor.innerText()).includes('缓存命中低于下限'), 're-enable immediately clears old manual and paused states despite old-session snapshot');
  assert(await monitor.locator('.monitor-history-row').count() === 0 && !(await monitor.innerText()).includes('33.5%'), 're-enable hides previous-session ordinary and always-on history');
  await monitorButton('2081').click();
  assert(await ui.locator('#runtime-diagnostics').isHidden() && await currentWindows.count() === 0 && await completedWindows.count() === 0 && await ui.locator('#runtime-sync-error').isHidden(), 're-enable does not reveal previous-session details');
  await ui.locator('[data-close-runtime]').last().click();
  await page.evaluate(() => {
    Object.assign(window.mock.snapshot, { sampling_since: new Date().toISOString(), polling: false });
    for (const account of window.mock.snapshot.accounts) Object.assign(account, { state: 'sampling', schedulable: account.id === 2081,
      reason: '', error: '', availability_reason: '', next_retry_at: null, recovery_trial: false, quality_sampling: null, quality_scan_limit_reached: false, requests: 0, cache_ratio: null, complete: false,
      average_first_token_ms: null, first_token_samples: 0, excluded_small_requests: 0, excluded_unknown_requests: 0 });
  });
  await poll();
  await monitorButton('2081').getByText('等待采样 · 可调用').waitFor();
  assert(!(await monitor.innerText()).includes('缓存命中低于下限') && await monitor.locator('.exception-row.manual, .exception-row.recoverable').count() === 0, 'new session begins with fresh sampling state');
  assert(await monitor.locator('.monitor-history-row').count() === 0 && !(await monitor.innerText()).includes('45.1%'), 'new session does not restore old completed windows');
  await save(() => ui.locator('#automation-toggle').click());
  assert(await ui.locator('#manual-poll').isDisabled(), 'manual collection disables again on stop');
  checks.push('explicit off/on resets every previous monitoring state');
  await row('2082').locator('.row-remove').click();
  await save(() => ui.locator('#delete-account-confirm').click());
  await ui.locator('#delete-account-dialog').waitFor({ state: 'hidden' });
  await poll();
  assert(await row('2082').count() === 0 && !(await saved()).account_ids.includes(2082), 'deleted ID cannot return from old snapshot');
  await row('2081').locator('.row-edit').click();
  await ui.locator('input[name=rate_mode][value=upstream]').check();
  await save(() => ui.locator('#edit-save-button').click());
  await ui.locator('#account-dialog').waitFor({ state: 'hidden' });
  assert((await row('2081').locator('.rate-pair.upstream').innerText()).replace(/\s/g, '') === '上游1.3×', 'upstream selection adopts the snapshot even with a saved fixed rate');
  await page.evaluate(() => Object.assign(window.mock.snapshot.accounts[0], { upstream_rate: null, rate_mode: 'default', effective_rate: 1 }));
  await poll();
  assert((await row('2081').locator('.rate-pair.default').innerText()).replace(/\s/g, '') === '上游不支持默认1.0×', 'unsupported upstream uses default 1 rather than the saved fixed rate');
  assert(!(await ui.locator('body').innerText()).includes('ui-secret-canary'), 'secret not rendered');
  checks.push('account dragging, default-rate fallback, explicit zero, logs and deletion');
  await ui.locator('.section-nav a[href="#view-monitor"]').click();
  await page.clock.runFor(1500);
  for (const width of [1440, 1180, 1050, 980, 800, 781, 780, 766, 480, 390, 320]) {
    await page.setViewportSize({ width, height: 871 });
    assert(await inner.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth), `no page overflow at ${width}`);
    assert(await inner.evaluate(() => {
      const nav = document.querySelector('.section-nav');
      const links = nav.querySelector('.section-nav-links');
      links.scrollLeft = links.scrollWidth;
      const button = document.querySelector('#automation-toggle').getBoundingClientRect();
      const version = document.querySelector('#top-version').getBoundingClientRect();
      const update = document.querySelector('#check-update').getBoundingClientRect();
      return [button, version, update].every((box) => box.width > 0 && box.left >= 0 && box.right <= document.documentElement.clientWidth) &&
        Math.abs(button.right - (nav.getBoundingClientRect().right - parseFloat(getComputedStyle(nav).paddingRight))) < 1;
    }), `monitor CTA stays pinned to the right, version and update control fit at ${width}`);
    assert(await inner.evaluate(() => [...document.querySelectorAll('.group-section')].every((group) => {
      const box = group.getBoundingClientRect();
      return [...group.querySelector('.group-header').children].every((node) => {
        const child = node.getBoundingClientRect();
        return child.left >= box.left && child.right <= box.right;
      });
    })), `group header and collapse control stay inside their own card at ${width}`);
    assert(await inner.evaluate(() => [...document.querySelectorAll('.quality-grade-rule-row')].every((row) => {
      const box = row.getBoundingClientRect();
      return [...row.querySelectorAll('input')].every((input) => {
        const field = input.getBoundingClientRect();
        return field.left >= box.left && field.right <= box.right && field.width >= 50;
      });
    })), `shared grade inputs fit at ${width}`);
    assert(await inner.evaluate(() => [...document.querySelectorAll('.account-row')].every((row) => {
      const box = row.getBoundingClientRect();
      return [...row.querySelectorAll('.account-actions, .row-schedule, .row-edit, .row-remove')].every((node) => {
        const child = node.getBoundingClientRect();
        return child.left >= box.left - 1 && child.right <= box.right + 1;
      });
    })), `account actions stay inside row at ${width}`);
  }
  assert(await inner.evaluate(() => document.querySelector('#view-monitor').getBoundingClientRect().top < document.querySelector('#view-groups').getBoundingClientRect().top), 'monitor first');
  assert(errors.length === 0, errors.join('; '));
  await page.setViewportSize({ width: 1180, height: 900 });
  const configBeforeReset = await saved();
  await ui.locator('#platform-select').selectOption('anthropic');
  assert(await excellentThreshold.inputValue() === '52000', 'previously saved Anthropic threshold remains intact before editing a draft');
  await excellentThreshold.fill('71000');
  await field('excellent', 'priority').fill('71');
  await ui.locator('#platform-select').selectOption('openai');
  await field('good', 'rate-enabled').uncheck();
  assert(await field('good', 'rate-enabled').evaluate((node) => node.closest('.check-line').classList.contains('rule-customized')), 'changed condition toggles are highlighted too');
  await ui.locator('#reset-rules').click();
  assert(await field('always_on', 'priority').inputValue() === '5' && await field('always_on', 'retry-seconds').inputValue() === '300' &&
    await field('excellent', 'priority').inputValue() === '6' &&
    await field('excellent', 'window-seconds').inputValue() === '1800' &&
    await gradeCache('healthy').inputValue() === '90' && await gradeTTFT('good').inputValue() === '12' &&
    await ui.locator('#quality-grade-fields .rule-customized').count() === 0 &&
    await ui.locator('#instant-eviction-samples').inputValue() === '5' && await ui.locator('#instant-eviction-hits').inputValue() === '3' &&
    await ui.locator('#instant-eviction-cache').inputValue() === '50' && await ui.locator('#instant-eviction-ttft').inputValue() === '60' &&
    await field('good', 'rate-enabled').isChecked() &&
    (await tokenFields.evaluateAll((inputs) => inputs.map((input) => input.value))).every((value) => value === '40000') &&
    await ui.locator('[data-rule-group] .rule-customized').count() === 0, 'restore resets all current-platform group parameters and removes green highlights');
  assert(JSON.stringify(await saved()) === JSON.stringify(configBeforeReset), 'restoring defaults leaves the saved configuration intact until save');
  assert((await gradeLegend.textContent()).includes('优秀：缓存 ≥92.5%'), 'restoring defaults does not change applied grades until save');
  await save(() => ui.locator('#save-rules').click());
  const configAfterReset = await saved();
  assert(!configAfterReset.platform_quality_grades.openai && configAfterReset.rule.quality_grades.healthy.min_cache_ratio === .9 &&
    (await gradeLegend.textContent()).includes('优秀：缓存 ≥90%'), 'saving removes the platform override and restores inherited defaults');
  assert(configAfterReset.platform_group_priorities.openai.excellent === 6 && configAfterReset.platform_group_rules.openai.excellent.cooldown_seconds === 300 &&
    configAfterReset.platform_group_rules.openai.excellent.min_input_tokens === 40000 && configAfterReset.platform_group_rules.openai.always_on.min_input_tokens === 40000 &&
    JSON.stringify(configAfterReset.platform_group_rules.anthropic) === JSON.stringify(configBeforeReset.platform_group_rules.anthropic) &&
    JSON.stringify(configAfterReset.platform_group_priorities.anthropic) === JSON.stringify(configBeforeReset.platform_group_priorities.anthropic) &&
    configAfterReset.admin_url === configBeforeReset.admin_url && configAfterReset.poll_seconds === configBeforeReset.poll_seconds &&
    JSON.stringify(configAfterReset.account_settings) === JSON.stringify(configBeforeReset.account_settings), 'saved defaults affect the selected platform groups while preserving other configuration');
  await ui.locator('#platform-select').selectOption('anthropic');
  assert(await excellentThreshold.inputValue() === '71000' && await field('excellent', 'priority').inputValue() === '71' &&
    (await saved()).platform_group_rules.anthropic.excellent.min_input_tokens === 52000 &&
    (await saved()).platform_group_priorities.anthropic.excellent === 60, 'saving the OpenAI restore preserves but never submits the unsaved Anthropic draft');
  await ui.locator('#platform-select').selectOption('openai');
  await field('excellent', 'retry-seconds').fill('301');
  await field('excellent', 'retry-seconds').fill('300');
  assert(!await field('excellent', 'retry-seconds').evaluate((node) => node.classList.contains('rule-customized')), 'manually returning to a default also clears the green highlight');
  checks.push('current-platform restore, unsaved cross-platform draft isolation, and customized token thresholds');
  checks.push('independent platform quality grade bounds, ordering, save/reset, dynamic legend and runtime badges');
  checks.push('latest three completed windows, separate live progress, per-window exclusions, and session-bound history');
  const feishuApp = 'cli_a123456789abcdef';
  const feishuSecret = 'feishu-app-secret-canary';
  const feishuChat = 'oc_0123456789abcdef0123456789abcdef';
  const feishuUser = 'ou_0123456789abcdef0123456789abcdef';
  const receiveType = ui.locator('#feishu-receive-id-type');
  const receiveID = ui.locator('#feishu-receive-id');
  await ui.locator('#feishu-notify-enabled').check();
  assert(await receiveType.inputValue() === 'chat_id' && await ui.locator('#feishu-app-secret').getAttribute('type') === 'password',
    'Feishu defaults to group delivery and masks the app secret');
  await ui.locator('#feishu-app-id').fill(feishuApp);
  await ui.locator('#feishu-app-secret').fill(feishuSecret);
  await receiveID.fill(feishuChat);
  await ui.locator('#feishu-cooldown-seconds').fill('360');
  await ui.locator('#platform-fallback-limit').fill('0');
  await ui.locator('#instant-eviction-hits').fill('4');
  await save(() => ui.locator('#save-rules').click());
  const operationConfig = await saved();
  assert(operationConfig.feishu_notify_enabled && operationConfig.feishu_app_id === feishuApp &&
    operationConfig.feishu_app_secret === feishuSecret && operationConfig.feishu_receive_id_type === 'chat_id' &&
    operationConfig.feishu_receive_id === feishuChat && operationConfig.feishu_cooldown_seconds === 360 &&
    !operationConfig.feishu_webhook && !operationConfig.feishu_secret && operationConfig.platform_fallback_limit.openai === 0 &&
    operationConfig.rule.instant_eviction_hits === 4, 'Feishu app settings, explicit zero fallback and global live eviction survive save');
  await receiveType.selectOption('open_id');
  await receiveID.fill(feishuChat);
  const beforeMismatch = await page.evaluate(() => window.mock.requests.filter((r) => r.type === 'config.save').length);
  await ui.locator('#save-rules').click();
  await ui.locator('#action-message.error').waitFor();
  assert(await page.evaluate(() => window.mock.requests.filter((r) => r.type === 'config.save').length) === beforeMismatch &&
    (await saved()).feishu_receive_id_type === 'chat_id', 'a group ID cannot be saved as an individual Feishu recipient');
  await receiveID.fill(feishuUser);
  await save(() => ui.locator('#save-rules').click());
  assert((await saved()).feishu_receive_id_type === 'open_id' && (await saved()).feishu_receive_id === feishuUser,
    'Feishu can switch to a personal open ID');
  await ui.locator('#platform-select').selectOption('anthropic');
  assert(await ui.locator('#platform-fallback-limit').inputValue() === '2', 'another platform retains its default fallback allowance');
  await ui.locator('#platform-select').selectOption('openai');
  const previewToggle = ui.locator('#preview-toggle');
  await save(() => previewToggle.click());
  const previewConfig = await saved();
  assert(previewConfig.feishu_app_id === feishuApp && previewConfig.feishu_app_secret === feishuSecret &&
    previewConfig.feishu_receive_id_type === 'open_id' && previewConfig.feishu_receive_id === feishuUser &&
    previewConfig.feishu_cooldown_seconds === 360, 'an unrelated configuration save preserves Feishu app and recipient settings');
  assert((await saved()).preview_mode && !(await saved()).automation_enabled && await ui.locator('#automation-toggle').isDisabled(),
    'starting the preview saves only preview mode and locks live automation');
  await page.evaluate(() => {
    Object.assign(window.mock.snapshot, { mode: 'preview', overall_state: 'preview', sampling_active: true, polling: false,
      sampling_since: new Date().toISOString(), preview_actions: [{ account_id: 2081, name: '主力 API Key', platform: 'openai', action: 'close' }] });
    Object.assign(window.mock.snapshot.accounts[0], { schedulable: true, availability_reason: '', state: 'paused' });
  });
  await poll();
  await ui.locator('#preview-actions').getByText(/#2081 · 预计关闭/).waitFor();
  assert(await monitorButton('2081').getByText('宿主可调用').isVisible() &&
    await ui.locator('#runtime-feishu-delivery').innerText() === '预演暂停通知' &&
    await ui.locator('#overview-state').innerText() === '调度预演', 'preview actions are visible beside actual host state and suppress alerts');
  await save(() => previewToggle.click());
  assert(!(await saved()).preview_mode && await ui.locator('#preview-panel').isHidden(), 'stopping the preview hides its simulation output');
  await save(() => ui.locator('#automation-toggle').click());
  await page.evaluate((secret) => {
    Object.assign(window.mock.snapshot, { mode: 'automatic', overall_state: 'anomaly_detected', sampling_active: true, polling: false,
      sampling_since: new Date(Date.now() + 1000).toISOString(), feishu_delivery: { state: 'sent', time: new Date().toISOString(), message: '飞书通知已送达 ' + secret } });
    Object.assign(window.mock.snapshot.accounts[0], { state: 'collection_wait', sample_state: 'timeout', fallback_limit: 0 });
  }, feishuSecret);
  await poll();
  await monitorButton('2081').getByText('采集未完成 · 可调用').waitFor();
  assert((await ui.locator('#runtime-feishu-delivery').innerText()).includes('飞书通知已送达') &&
    await ui.locator('#overview-state').innerText() === '检测到异常', 'delivery and confirmed fallback state remain visible during partial collection');
  assert(!(await ui.locator('body').innerText()).includes(feishuSecret), 'the Feishu app secret is redacted even if echoed in delivery status');
  checks.push('Feishu app group and personal recipients, mismatched ID rejection, saved settings and secret redaction');
  await save(() => ui.locator('#automation-toggle').click());
  checks.push('read-only preview presentation, Feishu delivery, explicit zero fallback and retained scheduling on timeout');
  const savedURL = (await saved()).admin_url;
  await ui.locator('#admin-url').fill('https://unsaved.example.test');
  const beforeOpening = await page.evaluate(() => window.mock.requests.filter((r) => ['config.test', 'config.save'].includes(r.type)).length);
  await ui.locator('#open-account-request').click();
  await ui.locator('#account-request-dialog #runtime-account-request').waitFor();
  const requestAccount = ui.locator('#request-account-select');
  await requestAccount.selectOption('2081');
  assert(await ui.locator('#runtime-detail-dialog').isHidden() &&
    await page.evaluate(() => window.mock.requests.filter((r) => ['config.test', 'config.save'].includes(r.type)).length) === beforeOpening,
    'opening the standalone request picker neither collects data nor submits a model request');
  await ui.locator('#runtime-account-request-model').fill('gpt-test');
  await ui.locator('#runtime-account-request-prompt').fill('create a pelican');
  await save(() => ui.locator('#runtime-account-request-send').click());
  const requestConfig = await page.evaluate(() => window.mock.requests.filter((r) => r.type === 'config.save').at(-1).config);
  assert(requestConfig.account_request?.account_id === 2081 && requestConfig.account_request?.model === 'gpt-test' &&
    requestConfig.account_request?.prompt === 'create a pelican' &&
    requestConfig.account_request?.token && requestConfig.admin_url === savedURL && !(await saved()).account_request.prompt,
    'account request uses saved settings without persisting a prompt or edited URL');
  assert(await ui.locator('#runtime-account-request-send').isDisabled(), 'repeated sends are locked while the model is running');
  await ui.locator('#close-account-request').click();
  await monitorButton('2081').click();
  assert(await ui.locator('#runtime-detail-dialog #runtime-account-request-send').isDisabled(), 'both entry points share in-flight request state');
  await page.evaluate((token) => {
    window.mock.snapshot.account_request = { token, account_id: 2081, state: 'done', model: 'gpt-test',
      html: '<!doctype html><html><body><svg id="pelican-preview"></svg></body></html>' };
  }, requestConfig.account_request.token);
  await poll();
  await ui.locator('#runtime-account-request-preview').waitFor();
  assert(await ui.locator('#runtime-account-request-state').innerText() === '已完成' &&
    (await ui.locator('#runtime-account-request-preview').getAttribute('srcdoc')).includes('pelican-preview'),
    'completed account request renders an isolated HTML preview');
  const previewFrame = ui.frameLocator('#runtime-account-request-preview');
  await previewFrame.locator('#pelican-preview').waitFor({ state: 'attached' });
  await previewFrame.locator('#pelican-preview').evaluate((node) => node.setAttribute('data-kept', 'yes'));
  await poll();
  assert(await previewFrame.locator('#pelican-preview').getAttribute('data-kept') === 'yes',
    'unchanged response does not reload the preview on every poll');
  await ui.locator('[data-close-runtime]').last().click();
  await ui.locator('#open-account-request').click();
  await ui.locator('#account-request-dialog #runtime-account-request-preview').waitFor();
  assert(await requestAccount.inputValue() === '2081', 'the standalone dialog reopens on the account with the last result');
  await requestAccount.selectOption('');
  assert(await ui.locator('#runtime-account-request-preview').isHidden() && await ui.locator('#runtime-account-request-send').isDisabled(),
    'clearing the account hides its preview and prevents sending');
  await ui.locator('#close-account-request').click();
  checks.push('standalone request picker, shared submission state and isolated HTML preview');
  await ui.locator('#open-account-request').click();
  await requestAccount.selectOption('2081');
  const requestPrompt = ui.locator('#runtime-account-request-prompt');
  const requestSend = ui.locator('#runtime-account-request-send');
  const sampleCount = ui.locator('#dubias-samples');
  const dubiasResult = ui.locator('#dubias-result');
  assert(await requestPrompt.isVisible() && await sampleCount.isHidden(), 'ordinary prompts are the default request mode');
  await requestPrompt.fill('private draft must not be sent with a fingerprint');
  await ui.locator('#request-mode-dubias').click();
  assert(await requestPrompt.isHidden() && await ui.locator('#runtime-account-request-preview').isHidden() &&
    await sampleCount.inputValue() === '1', 'fingerprinting starts with a single sample and hides the custom prompt and HTML preview');
  await ui.locator('#runtime-account-request-model').fill('gpt-test');
  let lastToken = requestConfig.account_request.token;
  for (const samples of [1, 3]) {
    if (samples === 3) await sampleCount.selectOption('3');
    await save(() => requestSend.click());
    const command = await page.evaluate(() => window.mock.requests.filter((r) => r.type === 'config.save').at(-1).config.account_request);
    const stored = (await saved()).account_request;
    assert(command.mode === 'dubias' && command.samples === samples && command.model === 'gpt-test' &&
      command.account_id === 2081 && command.token && command.token !== lastToken && !('prompt' in command) &&
      stored.token === command.token && Object.keys(stored).length === 1,
      'a fingerprint sends only the selected account, model, sample count, mode and fresh token and stores only the token');
    lastToken = command.token;
    assert(await requestSend.isDisabled() && await dubiasResult.isHidden(), 'a running fingerprint locks sending and hides older results');
    if (samples === 3) {
      await page.evaluate(() => { window.mock.snapshot.account_request.completed = 1; });
      await poll();
      await ui.locator('#runtime-account-request-state').getByText(/1\s*\/\s*3/).waitFor();
    }
    await page.evaluate(() => {
      const current = window.mock.snapshot.account_request;
      Object.assign(current, { state: 'done', completed: current.samples, fingerprint: {
        matches: [{ model: 'fixture-alpha', score: 0.835 }, { model: 'fixture-beta', score: 0.72 }],
        ...(current.samples === 3 ? { confidence: 0.81 } : {}), bank_version: 'fixture-v1',
      } });
    });
    await poll();
    await dubiasResult.waitFor();
    assert(/fixture-alpha[\s\S]*fixture-beta/.test(await ui.locator('#dubias-matches').innerText()) &&
      /81(?:\.0+)?\s*%/.test(await dubiasResult.innerText()) === (samples === 3) && !await requestSend.isDisabled(),
      'fingerprint results preserve match order and show confidence only for a full three-sample result');
  }
  await ui.locator('#close-account-request').click();
  await ui.locator('#open-account-request').click();
  await dubiasResult.waitFor();
  assert(await requestAccount.inputValue() === '2081' && await sampleCount.isVisible(), 'reopening restores the latest fingerprint and account');
  await ui.locator('#request-mode-custom').click();
  assert(await dubiasResult.isHidden() && await requestPrompt.isVisible(), 'custom mode hides the fingerprint report');
  await ui.locator('#close-account-request').click();
  checks.push('Dubias single and three-sample requests, prompt isolation, progress, confidence and report restoration');
  await ui.locator('#view-rules').scrollIntoViewIfNeeded();
  assert(errors.length === 0, errors.join('; '));
  checks.push('responsive layout and no JS errors');
  return { passed: checks };
})
