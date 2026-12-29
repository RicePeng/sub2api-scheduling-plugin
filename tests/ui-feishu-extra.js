(async (page) => {
  'use strict';
  // Run on a fresh Playwright page with the repository's local fixture server.
  const assert = (value, message) => { if (!value) throw new Error(message); };
  const base = new URL(page.url());
  assert(['127.0.0.1', 'localhost', '[::1]'].includes(base.hostname), 'Use the local Bridge fixture only');
  const errors = [], checks = [];
  page.on('pageerror', (error) => errors.push(error.message));
  page.setDefaultTimeout(8000);
  await page.clock.install();
  await page.goto(base.origin + '/tests/ui-harness.html');
  const ui = page.frameLocator('#plugin');
  const field = (id) => ui.locator('#feishu-' + id);
  const send = field('test-send'), status = field('test-status'), hour = field('summary-hour');
  const config = () => page.evaluate(() => window.mock.config);
  const ready = () => ui.locator('#top-version').getByText('v0.1.1-test', { exact: true }).waitFor();
  await ready();
  await page.evaluate(() => {
    // The harness defers config.save to this responder after the initial settings save.
    window.mock.commands = [];
    window.addEventListener('message', (event) => {
      const request = event.data;
      if (event.source !== document.querySelector('#plugin').contentWindow ||
          request?.type !== 'config.save' || !request.config?.feishu_test) return;
      window.mock.commands.push(request.config);
      window.mock.snapshot.feishu_test = { token: request.config.feishu_test, state: 'running' };
      window.respond(request, { config: window.mock.config });
    });
  });

  const optional = ['notify-recovery', 'notify-switch', 'notify-unavailable', 'daily-summary'];
  for (const name of optional) assert(!(await field(name).isChecked()), name + ' must be opt-in');
  assert(await send.isDisabled() && await hour.isDisabled() && await hour.inputValue() === '9', 'empty configuration and default hour');
  const secret = 'feishu-fixture-key';
  await field('app-id').fill('cli_example');
  await field('app-secret').fill(secret);
  await field('receive-id').fill('oc_group');
  for (const name of optional) await field(name).check();
  assert(await send.isDisabled() && (await field('test-hint').innerText()).includes('先保存'), 'block unsaved credentials');
  const save = ui.locator('#save-rules');
  await hour.fill('24');
  await save.click();
  assert(!(await config()).feishu_app_id && (await ui.locator('#action-message').textContent()).includes('0 至 23'), 'hour 24 must not save');
  await hour.fill('0');
  await save.click();
  await ui.locator('#feishu-test-send:enabled').waitFor();
  const saved = await config();
  await page.evaluate(() => window.mock.holdTypes.push('config.save'));
  assert(saved.feishu_summary_hour === 0 && await hour.inputValue() === '0' &&
    optional.every((name) => saved['feishu_' + name.replaceAll('-', '_')]) &&
    !saved.feishu_notify_enabled && !saved.automation_enabled, 'persist optional settings and midnight without enabling alerts');
  assert((await field('test-target').innerText()).includes('oc_group'), 'show the saved group before sending');
  await field('receive-id').fill('oc_other');
  assert(await send.isDisabled() && (await field('test-target').innerText()).includes('oc_group'), 'never show the draft as the saved group');
  await field('receive-id').fill('oc_group');
  await field('notify-switch').uncheck();
  assert(await send.isDisabled(), 'unsaved notification switches also block a test');
  await field('notify-switch').check();
  checks.push('Opt-in defaults, hour validation, midnight and saved target');

  const sendTest = async (count) => {
    await send.click();
    await page.waitForFunction((n) => window.mock.commands.length === n, count);
    await ui.locator('#feishu-test-status[data-state="running"]').waitFor();
    return page.evaluate(() => window.mock.commands.at(-1));
  };
  const deliver = async (result) => {
    await page.evaluate((value) => { window.mock.snapshot.feishu_test = value; }, result);
    await page.clock.runFor(1300);
  };
  const draft = ui.locator('#account-collection-seconds');
  await draft.fill('42');
  const first = await sendTest(1);
  assert(first.feishu_test && first.account_collection_seconds === saved.account_collection_seconds &&
    !first.account_request && !first.update_check && await draft.inputValue() === '42', 'test submits only saved settings and keeps unrelated edits');
  await deliver({ token: 'stale', state: 'done' });
  assert(await send.isDisabled() && await status.getAttribute('data-state') === 'running', 'ignore unrelated test results');
  await deliver({ token: first.feishu_test, state: 'done' });
  await ui.locator('#feishu-test-status[data-state="done"]').waitFor();
  assert(await send.isEnabled() && await draft.inputValue() === '42', 'release the send button on success');
  const second = await sendTest(2);
  assert(first.feishu_test !== second.feishu_test, 'explicit retry needs a fresh token');
  await deliver({ token: second.feishu_test, state: 'failed', error: secret + ' rejected' });
  await ui.locator('#feishu-test-status[data-state="failed"]').waitFor();
  assert(!(await status.innerText()).includes(secret) && (await status.innerText()).includes('rejected'), 'redact credentials from a failed response');
  await sendTest(3);
  await page.clock.runFor(21500);
  assert(await send.isEnabled() && (await status.innerText()).includes('超时'), 'timeout releases the button without automatic resend');
  checks.push('One-shot commands, no draft overwrite, token matching, redaction and timeout');

  const reload = async (settings) => {
    await page.evaluate((value) => {
      Object.assign(window.mock.config, value);
      document.querySelector('#plugin').src = '../ui/index.html?mode=' + Date.now() + '#bridge_token=ui-test-token';
    }, settings);
    await ready();
  };
  await reload({ automation_enabled: true, feishu_receive_id_type: 'open_id', feishu_receive_id: 'ou_person' });
  await field('test-target').getByText(/ou_person/).waitFor();
  assert(await send.isEnabled() && await save.isDisabled(), 'monitoring allows tests while settings are locked');
  const third = await sendTest(4);
  await deliver({ token: third.feishu_test, state: 'done' });
  await ui.locator('#feishu-test-status[data-state="done"]').waitFor();
  await reload({ automation_enabled: false, preview_mode: true });
  await field('test-hint').getByText(/预演/).waitFor();
  assert(await send.isDisabled(), 'preview prevents all Feishu tests');
  assert(await page.evaluate(() => window.mock.commands.length === 4 && !window.mock.config.feishu_test &&
    window.mock.requests.filter((request) => request.type === 'config.save').length === 5 &&
    !window.mock.requests.some((request) => request.type === 'config.test' || request.config?.account_request)),
  'explicit clicks only, no diagnostic or account requests');
  assert(!errors.length, errors.join('; '));
  checks.push('Manual testing during monitoring, personal recipient and preview blocking');
  return { passed: checks };
})
