(async (page) => {
  'use strict';
  const assert = (ok, message) => { if (!ok) throw new Error(message); };
  const errors = [], passed = [];
  page.on('pageerror', (error) => errors.push(error.message));
  page.setDefaultTimeout(10000);
  await page.clock.install();
  await page.goto(new URL('/tests/ui-harness.html', page.url()).href);
  const ui = page.frameLocator('#plugin');
  const query = ui.locator('#statistics-query');
  const days = ui.locator('#statistics-days');
  const table = ui.locator('#statistics-table');
  const tab = (name) => ui.locator(`#statistics-groups [data-dimension="${name}"]`).click();
  await ui.locator('#bridge-state').getByText('已连接宿主').waitFor();
  assert(await query.isDisabled(), 'query requires a saved connection and accounts');

  // Limit the fixture override to this page and to the one-shot query command.
  await page.evaluate(() => {
    const frame = document.getElementById('plugin');
    const ids = [201, 202, 203, 204, 205];
    Object.assign(window.mock.config, {
      admin_url: 'https://saved.example.invalid', admin_api_key: 'ui-secret-canary',
      executor_hostname: window.mock.snapshot.hostname, account_ids: ids,
      account_settings: ids.map((account_id) => ({ account_id, platform: 'openai', group: 'temporary', rate_mode: 'upstream' })),
    });
    window.mock.snapshot.mode = 'monitoring';
    window.mock.queries = [];
    window.addEventListener('message', (event) => {
      const message = event.data;
      if (event.source !== frame.contentWindow || message?.type !== 'config.save' || !message.config.statistics_request) return;
      event.stopImmediatePropagation();
      const command = message.config.statistics_request;
      window.mock.queries.push(message.config);
      window.mock.snapshot.statistics = { token: command.token, state: 'running' };
      window.respond(message, { config: window.mock.config });
    }, true);
    frame.src = frame.src.replace('?run=', '?statistics=1&run=');
  });
  await ui.locator('#statistics-query:enabled').waitFor();
  await ui.locator('.section-nav a[href="#view-statistics"]').click();
  await tab('models');
  assert((await ui.locator('#statistics-title').innerText()).includes('请求模型') &&
    await ui.locator('#statistics-copy').isHidden(), 'dimension can be chosen before the first query');
  await tab('accounts');
  await days.selectOption('30');
  await days.selectOption('7');
  assert(await page.evaluate(() => !window.mock.queries.length), 'navigation and range selection never query');
  await ui.locator('#admin-url').fill('https://draft.example.invalid');
  const start = async (period, index) => {
    await days.selectOption(period);
    await query.click();
    await page.waitForFunction((n) => window.mock.queries.length === n, index);
    assert(await query.isDisabled() && await days.isDisabled(), 'query and range are locked during a request');
    return page.evaluate(() => window.mock.queries.at(-1));
  };
  const finish = async (payload) => {
    await page.evaluate((result) => Object.assign(window.mock.snapshot.statistics, result), payload);
    await page.clock.runFor(3000);
    await ui.locator('#statistics-query:enabled').waitFor();
  };
  const submitted = await start('7', 1);
  assert(submitted.statistics_request.days === 7 && submitted.statistics_request.token &&
    submitted.admin_url === 'https://saved.example.invalid', 'only the saved connection is queried');
  await page.evaluate(() => { window.mock.snapshot.statistics = { token: 'older-result', state: 'failed', error: '旧查询失败' }; });
  await page.clock.runFor(2500);
  assert(await query.isDisabled() && !(await ui.locator('#statistics-status').innerText()).includes('旧查询失败'), 'ignores a stale result token');
  const totals = { requests: 12, total_tokens: 140, input_tokens: 30, output_tokens: 40, cache_creation_tokens: 10,
    cache_read_tokens: 60, cache_ratio: .6, actual_cost: .21, total_cost: .28, account_cost: null };
  const report = {
    days: 7, generated_at: '2026-12-29T03:45:00Z', start_date: '2026-12-23', end_date: '2026-12-29', timezone: '宿主时区',
    summary: totals, complete: false, total_accounts: 5, covered_accounts: 4, warnings: ['部分模型明细缺失'],
    accounts: [
      { account_id: 201, name: '  =1+1', platform: 'openai', requests: 6, complete: true, upstream_errors: 2, avg_duration_ms: 850, first_token_samples: 4, avg_first_token_ms: 305 },
      { account_id: 202, name: '<b>ui-secret-canary</b>', platform: 'openai', requests: 3, complete: true, upstream_errors: 0 },
      { account_id: 203, name: '+Test,"B"', platform: 'openai', requests: 3, complete: false, detail_error: '模型明细未同步', upstream_errors: 0 },
      { account_id: 204, name: '@idle', platform: 'openai', requests: 0, complete: true, upstream_errors: 0 },
      { account_id: 205, name: '-offline', platform: 'openai', requests: null, error: '统计暂不可用', complete: false },
    ],
    platforms: [{ ...totals, platform: 'openai' }], models: [{ ...totals, model: 'model-a' }],
    daily: [{ date: '2026-12-28', requests: 3 }, { date: '2026-12-29', requests: 9 }],
  };
  await finish({ token: submitted.statistics_request.token, state: 'success', report });
  await ui.locator('#statistics-report').waitFor();
  const summary = await ui.locator('#statistics-summary dd').allTextContents();
  assert(summary.join('|') === '12|140|60%|0.21|0.28|未知' &&
    (await ui.locator('#statistics-status').innerText()).includes('4 / 5') &&
    (await ui.locator('#statistics-warnings').innerText()).includes('统计不完整') &&
    (await table.innerText()).includes('模型明细未同步') && (await table.innerText()).includes('统计暂不可用') &&
    await table.locator('b').count() === 0 && !(await table.innerText()).includes('ui-secret-canary'),
    'separate costs, unknown fields, partial coverage, plain text and redaction');
  assert(await ui.locator('#admin-url').inputValue() === 'https://draft.example.invalid', 'query leaves unsaved edits intact');
  passed.push('manual query only, saved connection, coverage and missing metrics');

  await query.evaluate(() => Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText: async () => { throw new Error('sandbox'); } } }));
  await ui.locator('#statistics-copy').click();
  const area = ui.locator('#statistics-csv');
  await area.waitFor();
  assert(await area.evaluate((el) => el.selectionStart === 0 && el.selectionEnd === el.value.length), 'blocked clipboard selects all CSV');
  const csv = await area.inputValue();
  assert(["'  =1+1", "'+Test,\"\"B\"\"", "'@idle", "'-offline", '不完整', '宿主开始日期', '宿主结束日期',
    '"2026-12-23","2026-12-29"'].every((part) => csv.includes(part)) &&
    !csv.includes('ui-secret-canary'), 'CSV escapes quotes, formulas and secrets and includes completeness');
  await tab('platforms');
  assert(await area.isHidden() && await area.inputValue() === '' && (await table.innerText()).includes('openai'), 'switching dimensions clears old CSV');
  await tab('models');
  assert((await table.innerText()).includes('model-a') && (await table.locator('th').first().innerText()) === '请求模型', 'requested model dimension');
  await query.evaluate(() => { navigator.clipboard.writeText = async (text) => { window.copiedStatistics = text; }; });
  await ui.locator('#statistics-copy').click();
  assert(await query.evaluate(() => window.copiedStatistics.includes('model-a') && !window.copiedStatistics.includes('offline')) &&
    await area.isHidden(), 'clipboard receives only the current table');
  await tab('daily');
  assert((await table.locator('meter').evaluateAll((bars) => bars.map((bar) => bar.value / bar.max))).join(',') === [1 / 3, 1].join(','), 'daily bars scale to peak');
  await tab('stability');
  assert((await table.locator('tbody tr td:first-child').allTextContents()).join('|') === '1|1|3|未排名|未排名' &&
    (await table.innerText()).includes('305'), 'equal error counts tie, no requests and missing error data are unranked');
  assert(await page.evaluate(() => window.mock.queries.length === 1), 'all dimensions use the same report');
  for (const width of [320, 780, 1280]) {
    await page.setViewportSize({ width, height: 860 });
    assert(await ui.locator('#view-statistics').evaluate((section) => section.scrollWidth <= section.clientWidth + 1 &&
      document.documentElement.scrollWidth <= innerWidth), `statistics fits ${width}px without page overflow`);
  }
  passed.push('all dimensions, stability ties, sandbox CSV fallback, safe values and narrow layouts');

  await start('1', 2);
  assert(await ui.locator('#statistics-report').isHidden(), 'range change removes stale data');
  await finish({ state: 'failed', error: '用量查询超时' });
  assert((await ui.locator('#statistics-status').innerText()).includes('超时'), 'failure is visible');
  await start('30', 3);
  await finish({ state: 'success', report: { days: 30, complete: true, summary: { requests: 0 }, accounts: [],
    platforms: [{ platform: 'openai', requests: 0 }], covered_accounts: 5, total_accounts: 5 } });
  assert(await ui.locator('#statistics-empty').isVisible() && await ui.locator('#statistics-copy').isDisabled() &&
    await ui.locator('#statistics-warnings').isHidden(), 'empty retry has no stale table or warnings');
  await tab('platforms');
  await ui.locator('#statistics-copy').click();
  assert(await query.evaluate(() => window.copiedStatistics.includes('"近 30 天","","",')), 'unknown host dates are exported as blank cells');
  assert(errors.length === 0, errors.join('; '));
  passed.push('range invalidation, errors and empty retry');
  return { passed };
})
