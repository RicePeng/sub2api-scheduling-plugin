(async (page) => {
  'use strict';
  // Runs only against the local mock Bridge in ui-harness.html.
  page.setDefaultTimeout(10000);
  const errors = [], checks = [];
  await page.clock.install();
  page.on('pageerror', (error) => errors.push(error.message));
  const assert = (ok, message) => { if (!ok) throw new Error(message); };
  await page.goto(new URL('/tests/ui-harness.html', page.url()).href);
  const ui = page.frameLocator('#plugin');
  const field = (id) => ui.locator('#' + id);
  const row = (id) => ui.locator(`.account-row[data-account-id="${id}"]`);
  const saved = () => page.evaluate(() => window.mock.config);
  const count = () => page.evaluate(() => window.mock.requests.filter((item) => item.type === 'config.save').length);
  const confirm = async (dialog = 'batch-dialog') => {
    await field('confirm-account-impact').click();
    await field(dialog).waitFor({ state: 'hidden' });
  };
  await field('batch-add').waitFor();
  await page.evaluate(() => {
    const settings = [
      { account_id: 301, platform: 'openai', group: 'good', rate_mode: 'fixed', fixed_rate: 0, desired_schedulable: false },
      { account_id: 302, platform: 'openai', group: 'reserve', rate_mode: 'upstream' },
      { account_id: 303, platform: 'openai', group: 'excellent', rate_mode: 'fixed', fixed_rate: 1.25 },
      { account_id: 304, platform: 'anthropic', group: 'good', rate_mode: 'upstream', fallback: true },
    ];
    Object.assign(window.mock.config, { account_ids: settings.map((s) => s.account_id), account_settings: settings,
      admin_url: 'https://admin.example', admin_api_key: 'fixture-only', executor_hostname: 'test-executor-01', automation_enabled: true });
    Object.assign(window.mock.snapshot, { mode: 'automatic', sampling_active: true,
      accounts: settings.map((s, index) => ({ ...s, id: s.account_id, name: ['东区 A', '东区 B', '西区 C', '南区 D'][index],
        type: 'apikey', read_ok: true, state: index === 1 ? 'account_error' : 'ready',
        base_url: 'https://api' + s.account_id + '.example/v1', schedulable: index !== 1 })) });
    document.getElementById('plugin').src = '../ui/index.html?case=batch#bridge_token=ui-test-token';
  });
  await row(301).waitFor();
  const original = await saved();
  await field('batch-add').click();
  await field('batch-ids').fill(Array.from({ length: 97 }, (_, index) => index + 1).join(','));
  await field('batch-preview').click();
  assert((await field('batch-error').innerText()).includes('100'), 'whole batch is blocked above 100');
  await field('batch-ids').fill('301 401,401，402；0、-5\nbad 9007199254740992');
  const summary = await field('batch-id-summary').innerText();
  assert(['可新增 2', '重复 1', '无效 4', '已存在 1'].every((text) => summary.includes(text)), 'classify and deduplicate pasted IDs');
  await field('batch-preview').click();
  assert((await field('account-impact-warning').innerText()).includes('关闭') && await ui.locator('#account-impact-list li').count() === 2, 'temporary group impact and exact additions');
  await field('cancel-account-impact').click();
  assert(await count() === 0 && await field('batch-dialog').isVisible(), 'cancel keeps draft and sends nothing');
  await field('batch-preview').click();
  await confirm();
  const added = await saved();
  assert(await count() === 1 && added.account_ids.join(',') === '301,302,303,304,401,402' &&
    added.account_settings.slice(4).every((s) => s.group === 'temporary' && s.rate_mode === 'upstream'), 'one save for unique valid additions');
  checks.push('paste, cap, temporary impact, cancel and single save');

  await field('platform-select').selectOption('openai');
  await field('account-search').fill('API301.EXAMPLE');
  assert(await ui.locator('.account-row').count() === 1 && await row(301).isVisible(), 'match upstream address');
  await field('account-search').fill('303');
  assert(await row(303).isVisible() && await ui.locator('.account-row').count() === 1, 'match ID');
  await field('clear-account-filter').click();
  await field('account-filter').selectOption('attention');
  assert(await row(302).isVisible() && await ui.locator('.account-row').count() === 1, 'filter account errors');
  await field('account-select-all').check();
  await field('clear-account-filter').click();
  assert(await field('batch-edit').isDisabled(), 'filter changes discard hidden selections');
  await field('account-select-all').check();
  await field('batch-edit').click();
  await field('batch-fallback').selectOption('yes');
  await field('batch-preview').click();
  assert((await field('batch-error').innerText()).includes('最多设置 2') && await count() === 1, 'check platform fallback cap before saving');
  await ui.locator('[data-close-batch]').last().click();
  await field('account-search').fill('东区');
  await field('account-select-all').check();
  await field('batch-edit').click();
  await field('batch-group').selectOption('general');
  await field('batch-rate').selectOption('fixed');
  await field('batch-fixed-rate').fill('0.125');
  await field('batch-fallback').selectOption('yes');
  await field('batch-maintenance').selectOption('set');
  await field('batch-until').fill('2001-01-01T09:00');
  await field('batch-preview').click();
  assert((await field('batch-error').innerText()).includes('晚于'), 'reject expired maintenance');
  const future = await page.evaluate(() => {
    const next = new Date(Date.now() + 7200000);
    return new Date(next.getTime() - next.getTimezoneOffset() * 60000).toISOString().slice(0, 16);
  });
  await field('batch-until').fill(future);
  await field('batch-preview').click();
  const preview = await field('account-impact-list').innerText();
  assert(preview.includes('0.125×') && preview.includes('→') && preview.includes('维护至') &&
    (await field('account-impact-warning').innerText()).includes('重置'), 'old and new settings, maintenance time and reset warning');
  await page.evaluate(() => { window.mock.rejectTypes = ['config.save']; });
  await field('confirm-account-impact').click();
  await field('batch-error').waitFor();
  assert(JSON.stringify(await saved()) === JSON.stringify(added) && await field('batch-fixed-rate').inputValue() === '0.125' &&
    await ui.locator('[data-group-id="good"] .account-row[data-account-id="301"]').count() === 1, 'failed batch keeps original rows and retry draft');
  await page.evaluate(() => { window.mock.rejectTypes = []; });
  await field('batch-preview').click();
  await confirm();
  const edited = await saved();
  assert(await count() === 3 && edited.account_settings.slice(0, 2).every((s) => s.group === 'general' && s.fallback &&
    s.fixed_rate === .125 && s.maintenance_until > Date.now() / 1000) && edited.account_settings[0].desired_schedulable === false &&
    JSON.stringify(edited.account_settings.slice(2)) === JSON.stringify(added.account_settings.slice(2)) &&
    JSON.stringify(edited.group_rules) === JSON.stringify(original.group_rules), 'only selected account settings changed');
  checks.push('search, filter, selection, fallback limit, retry and exact batch scope');

  await field('clear-account-filter').click();
  await field('account-filter').selectOption('maintenance');
  assert(await ui.locator('.account-row').count() === 2 && (await row(301).innerText()).includes('维护至'), 'maintenance filter and visible local deadline');
  await row(301).locator('.row-edit').click();
  await field('edit-maintenance').selectOption('clear');
  await field('edit-save-button').click();
  await confirm('account-dialog');
  assert((await saved()).account_settings[0].maintenance_until === 0 && await row(301).count() === 0 && await row(302).isVisible(), 'early end only affects one account');
  await field('clear-account-filter').click();
  await row(301).locator('.row-edit').click();
  await field('edit-maintenance').selectOption('set');
  await field('edit-until').fill(future);
  await field('edit-save-button').click();
  await confirm('account-dialog');
  assert((await saved()).account_settings[0].maintenance_until === edited.account_settings[0].maintenance_until, 'manual maintenance uses the same local-to-Unix conversion');
  await field('account-filter').selectOption('maintenance');
  const beforeExpiry = await count();
  await page.clock.fastForward(7210000);
  await row(301).waitFor({ state: 'detached' });
  assert(await ui.locator('.account-row').count() === 0 && await count() === beforeExpiry, 'expiry clears the maintenance filter without writing a new config');
  checks.push('maintenance deadline, early end, single-account edit and expiry');
  assert(!errors.length, errors.join('\n'));
  return { passed: checks };
})
