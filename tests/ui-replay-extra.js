(async (page) => {
  'use strict';
  const assert = (value, message) => { if (!value) throw new Error(message); };
  const errors = [];
  page.on('pageerror', (error) => errors.push(error.message));
  page.setDefaultTimeout(8000);
  const base = new URL(page.url()).origin;
  await page.goto(`${base}/tests/ui-harness.html?replay=${Date.now()}`);
  const ui = page.frameLocator('#plugin');
  await ui.locator('#bridge-state').getByText('已连接宿主').waitFor();
  await page.evaluate(() => {
    const windowAt = (minute, count, unknown = 0) => window.qualityWindow(new Date(Date.UTC(2026, 10, 19, 6, minute)).toISOString(), {
      quality_grade: unknown ? 'pending' : 'good', excellent_requests: 10, good_requests: 6, fair_requests: count - 16,
      abnormal_requests: 20 - count - unknown, unknown_requests: unknown, first_token_samples: 20 - unknown,
      qualified_requests: 16,
    });
    const row = (id, group, history) => ({
      id, group, platform: 'openai', type: 'apikey', status: 'active', name: `<b>账号 ${id}</b> ui-secret-canary`,
      quality_sampling: { history, requests: 18, window_known: true },
    });
    const rows = [
      row(101, 'excellent', [windowAt(30, 17), windowAt(10, 20), windowAt(20, 16)]),
      row(102, 'general', [windowAt(30, 20), windowAt(20, 19, 1), windowAt(10, 20)]),
      row(103, 'always_on', [windowAt(30, 20)]), row(104, 'temporary', [windowAt(30, 20)]),
      row(105, 'general', []),
    ];
    Object.assign(window.mock.config, {
      admin_url: 'https://fixture.invalid', admin_api_key: 'ui-secret-canary', automation_enabled: true,
      account_ids: rows.map((item) => item.id),
      account_settings: rows.map(({ id, group }) => ({ account_id: id, group, rate_mode: 'fixed', fixed_rate: 1 })),
      platform_scheduling: { openai: { recovery_windows: 2 } },
      platform_group_rules: { openai: { excellent: { trigger_samples: 3 } } },
    });
    Object.assign(window.mock.snapshot, { version: 'replay-fixture', mode: 'automatic', sampling_active: true, accounts: rows });
    document.querySelector('#plugin').src = '../ui/index.html?replay=sample#bridge_token=ui-test-token';
  });
  await ui.locator('#runtime-version').getByText('replay-fixture').waitFor({ state: 'attached' });
  const panel = ui.locator('#rule-replay');
  await panel.locator('summary').click();
  const summary = panel.locator('#replay-summary');
  const cards = panel.locator('.replay-account');
  await cards.first().waitFor();
  assert((await summary.innerText()).includes('2/3 个账号 · 5 个窗口 · 1 个待评估 · 1 个账号判定变化'), 'all ordinary accounts and only recorded windows counted');
  assert(await cards.count() === 2, 'no temporary, always-on or empty history cards');
  assert((await cards.first().locator('p').innerText()).includes('16 → 18 次') &&
    !(await cards.first().locator('p').innerText()).includes('3 → 3'), 'account comparison identifies changed thresholds');
  const lines = cards.first().locator('.replay-window');
  assert((await lines.first().innerText()).includes('合格 20/20') && (await lines.last().innerText()).includes('合格 17/20'), 'ordered by end time, counted with grade bins');
  assert((await lines.last().innerText()).includes('异常，等待确认'), 'saved platform group trigger takes precedence');
  assert((await cards.last().locator('.replay-window').last().innerText()).includes('合格，继续观察'), 'missing sample resets recovery streak');
  await panel.locator('#replay-trigger').selectOption('2');
  assert((await lines.last().innerText()).includes('满足异常窗口数'), 'two consecutive failing windows reach proposed trigger');
  await panel.locator('#replay-filter').selectOption('changed');
  assert(await cards.count() === 1, 'only changed accounts');
  await panel.locator('#replay-minimum').selectOption('16');
  assert(await cards.count() === 0 && (await panel.innerText()).includes('判定一致'), 'matching rules produce no changes');
  await panel.locator('#replay-recovery').selectOption('1');
  assert(await cards.count() === 2, 'recovery observation switch applies without resetting other controls');
  assert(!(await panel.innerText()).includes('ui-secret-canary') && await panel.locator('b').count() === 0, 'account names rendered as masked text');
  await page.setViewportSize({ width: 390, height: 800 });
  assert(await panel.evaluate((node) => node.scrollWidth <= node.clientWidth + 1), 'narrow replay layout fits');
  assert(await page.evaluate(() => !window.mock.requests.some(({ type }) => type === 'config.save' || type === 'config.test')), 'local replay never saves or sends test requests');
  assert(!errors.length, errors.join(', '));
  return { passed: ['历史窗口分档、平台规则、连续异常和恢复对比、未知样本、变化过滤、脱敏、窄屏及只读行为'] };
})
