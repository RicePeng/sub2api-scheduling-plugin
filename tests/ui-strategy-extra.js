(async (page) => {
  'use strict';
  const passed = [];
  const check = (value, description) => {
    if (!value) throw new Error(description);
    passed.push(description);
  };
  const base = new URL(page.url()).origin;
  await page.goto(`${base}/tests/ui-harness.html?run=${Date.now()}`);
  const ui = page.frameLocator('#plugin');
  const strategy = ui.locator('#scheduling-strategy');
  const platform = ui.locator('#platform-select');
  const minimum = ui.locator('#scheduling-minimum-available');
  const rounds = ui.locator('#scheduling-switch-rounds');
  const recovery = ui.locator('#scheduling-recovery-windows');
  const controls = ui.locator('.scheduling-fields :is(input, select)');
  const readSettings = () => controls.evaluateAll((items) => items.map((item) => item.value).join(','));
  const save = async () => {
    const count = await page.evaluate(() => window.mock.requests.filter((r) => r.type === 'config.save').length);
    await ui.locator('#save-rules').click();
    await page.waitForFunction((n) => window.mock.requests.filter((r) => r.type === 'config.save').length > n, count);
    await ui.locator('#save-rules:not(:disabled)').waitFor();
    return page.evaluate(() => window.mock.config.platform_scheduling);
  };
  await ui.locator('#save-rules:not(:disabled)').waitFor();
  await platform.selectOption('openai');
  check(await readSettings() === 'group,1,1,1' && await ui.locator('#exclusive-controls').isVisible(),
    'platform defaults retain group scheduling and low-rate exclusive controls');
  await strategy.selectOption('score');
  const note = await ui.locator('#scheduling-score-note').innerText();
  check(await ui.locator('#exclusive-controls').isHidden() && ['35', '25', '20', '样本不足'].every((part) => note.includes(part)),
    'scoring replaces exclusivity and explains weights and insufficient samples');
  await minimum.fill('11');
  await platform.selectOption('anthropic');
  check(await platform.inputValue() === 'openai', 'invalid capacity prevents leaving the current draft');
  await minimum.fill('4');
  await rounds.fill('5');
  await recovery.fill('3');
  await platform.selectOption('anthropic');
  check(await readSettings() === 'group,1,1,1', 'a second platform has independent defaults');
  await minimum.fill('2');
  const anthropic = await save();
  check(anthropic.anthropic.minimum_available === 2 && !anthropic.openai, 'save only commits the selected platform');
  await platform.selectOption('openai');
  check(await readSettings() === 'score,4,5,3', 'switching platforms preserves an unsaved draft');
  const settings = await save();
  check(settings.openai.strategy === 'score' && settings.openai.minimum_available === 4 &&
    settings.openai.switch_rounds === 5 && settings.openai.recovery_windows === 3 && settings.anthropic.minimum_available === 2,
    'all scheduling fields round-trip through the host');
  const viewport = page.viewportSize();
  await page.setViewportSize({ width: 360, height: 800 });
  check(await controls.evaluateAll((items) => items.every((item) => {
    const rect = item.getBoundingClientRect();
    return rect.width > 0 && rect.left >= 0 && rect.right <= innerWidth && item.closest('.setting-row').scrollWidth <= item.closest('.setting-row').clientWidth;
  })), 'scheduling inputs fit a 360px viewport');
  if (viewport) await page.setViewportSize(viewport);
  await ui.locator('#reset-rules').click();
  check(await readSettings() === 'group,1,1,1' && await ui.locator('#exclusive-controls').isVisible(),
    'reset restores strategy and thresholds before saving');
  const reset = await save();
  check(!reset.openai && reset.anthropic.minimum_available === 2, 'reset clears only the current platform override');

  // Reload only the sandboxed plugin with a local fixture as a running host.
  await page.evaluate((saved) => {
    const accounts = [
      { id: 31, group: 'excellent', state: 'ready', schedulable: true, scheduling_score: 82.15, reason: '连续领先 1 / 5 轮，继续使用当前账号' },
      { id: 32, group: 'excellent', state: 'score_wait', schedulable: false, scheduling_score: 0, reason: '优先组按综合评分选择账号 #31' },
      { id: 33, group: 'excellent', state: 'maintenance', schedulable: false, reason: '维护期间暂停调用' },
      { id: 34, group: 'good', state: 'capacity_fill', schedulable: true, reason: '可用账号不足，按顺序补位' },
      { id: 35, group: 'good', state: 'recovering', schedulable: true, recovery_trial: true, quality_good_windows: 2 },
      { id: 36, group: 'excellent', state: 'score_wait', schedulable: false, reason: '有效样本不足' },
    ];
    Object.assign(window.mock.config, { platform_scheduling: saved, automation_enabled: true,
      account_ids: accounts.map((item) => item.id),
      account_settings: accounts.map(({ id, group }) => ({ account_id: id, platform: 'openai', group, rate_mode: 'fixed', fixed_rate: .1 })) });
    Object.assign(window.mock.snapshot, { version: 'strategy-test', mode: 'automatic', sampling_active: true,
      sampling_since: new Date().toISOString(), accounts: accounts.map((item) => ({
        ...item, name: `账号 ${item.id}`, platform: 'openai', type: 'apikey', read_ok: true,
      })) });
    document.getElementById('plugin').src = '../ui/index.html?run=strategy#bridge_token=ui-test-token';
  }, settings);
  const monitor = (id) => ui.locator(`[data-monitor-account-id="${id}"] .monitor-status`);
  await monitor(32).filter({ hasText: '评分待机' }).waitFor();
  check(await readSettings() === 'score,4,5,3' && await controls.evaluateAll((items) => items.every((item) => item.disabled)),
    'monitoring locks the saved scheduling controls without hiding them');
  check(await monitor(33).innerText() === '维护停用' && await monitor(34).innerText() === '补位调用' &&
    await monitor(34).evaluate((button) => !button.closest('.exception-area')), 'maintenance and live capacity fill are distinguished');
  const detail = (key) => ui.locator(`#runtime-detail-${key}`);
  const close = () => ui.locator('[data-close-runtime]').first().click();
  await monitor(31).click();
  check((await detail('score').innerText()).includes('82.15') && (await detail('reason').innerText()).includes('1 / 5'),
    'runtime details show the score and switch confirmation reason');
  await close();
  await monitor(32).click();
  check(await detail('score').innerText() === '0 / 100' && (await detail('reason').innerText()).includes('#31'),
    'a valid zero score is shown for a waiting account');
  await close();
  await monitor(36).click();
  check(await detail('score').innerText() === '暂无评分' && (await detail('reason').innerText()).includes('样本不足'),
    'missing samples do not produce a fake zero score');
  await close();
  await monitor(33).click();
  check(await detail('score').isHidden() && (await detail('reason').innerText()).includes('维护期间'),
    'maintenance details display the actual pause reason without a stale score');
  await close();
  await monitor(35).click();
  check((await detail('quality-windows').innerText()).includes('2 / 3') && (await detail('recovery').innerText()).includes('2 / 3'),
    'trial progress uses the effective platform recovery threshold');
  await close();
  await page.evaluate(() => {
    Object.assign(window.mock.config, { automation_enabled: false, preview_mode: true });
    window.mock.snapshot.mode = 'preview';
    document.getElementById('plugin').src = '../ui/index.html?run=preview#bridge_token=ui-test-token';
  });
  await ui.locator('#preview-toggle[aria-pressed="true"]').waitFor();
  check(await controls.evaluateAll((items) => items.length === 4 && items.every((item) => item.disabled)),
    'scheduling controls are also read-only in preview mode');
  return { passed };
})
