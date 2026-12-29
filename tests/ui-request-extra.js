(async (page) => {
  'use strict';
  // Exercise the production form through the local demo Bridge, with no external account or key.
  const assert = (ok, message) => { if (!ok) throw new Error(message); };
  const passed = [];
  const base = new URL(page.url()).origin;
  const viewport = page.viewportSize();
  await page.addInitScript(() => {
    if (window.top !== window || !location.search.includes('request-extra=1')) return;
    window.addEventListener('message', (event) => {
      const command = event.data;
      if (event.source !== document.querySelector('#plugin')?.contentWindow ||
          command?.source !== 'sub2api-plugin-ui' || command.bridge_token !== 'ui-demo-token') return;
      if (command.type === 'config.load') {
        window.mock.config.admin_url = 'https://saved.example.test';
        window.mock.config.automation_enabled = false;
        window.mock.snapshot.mode = 'stopped';
        window.mock.snapshot.sampling_active = false;
      }
      if (command.type !== 'config.save' || !command.config.account_request) return;
      event.stopImmediatePropagation();
      window.mock.requests.push(command);
      const { account_id, token, mode, model, samples } = command.config.account_request;
      window.completeCommand = (response) => {
        window.mock.config.account_request = { token };
        window.mock.snapshot.account_request = { account_id, token, mode, model, samples, state: 'done', ...response };
        window.respond(command, { config: window.mock.config });
      };
      if (window.nextResult) window.completeCommand(window.nextResult);
    }, true);
  });
  await page.goto(base + '/tests/ui-demo.html?request-extra=1');
  const ui = page.frameLocator('#plugin');
  const el = (id) => ui.locator('#' + id);
  const select = el('request-account-select');
  const model = el('runtime-account-request-model');
  const prompt = el('runtime-account-request-prompt');
  const send = el('runtime-account-request-send');
  const load = el('request-load-models');
  const models = el('request-model-list');
  const text = el('request-output-text');
  const metrics = el('request-metrics');
  const submit = async (button, result) => {
    const before = await page.evaluate((next) => {
      window.nextResult = next;
      return window.mock.requests.length;
    }, result);
    await button.click();
    await page.waitForFunction((n) => window.mock.requests.slice(n).some((r) => r.type === 'config.save'), before);
    return page.evaluate(() => window.mock.requests.filter((r) => r.type === 'config.save').at(-1).config);
  };

  await el('bridge-state').filter({ hasText: '已连接宿主' }).waitFor();
  await el('admin-url').fill('https://unsaved.example.test');
  await el('open-account-request').click();
  await select.selectOption('3001');
  await model.fill('typed-model');
  await prompt.fill('do not send this draft when listing models');
  assert(await page.evaluate(() => !window.mock.requests.some((r) => r.type === 'config.save')), 'no automatic model lookup');
  const lookup = await submit(load, null);
  assert(lookup.admin_url === 'https://saved.example.test' && lookup.account_request.mode === 'models' &&
    lookup.account_request.account_id === 3001 && lookup.account_request.token &&
    Object.keys(lookup.account_request).sort().join() === 'account_id,mode,token', 'model query sends only saved settings and the scoped command');
  assert(await send.isDisabled() && await load.isDisabled(), 'mutual exclusion while fetching models');
  await page.evaluate(() => window.completeCommand({ mode: 'models', models: [
    { id: 'text-a', name: 'Text A' }, { id: 'text-b' }], notice: '仅展示部分模型，可手动填写。' }));
  await models.waitFor();
  assert(await model.inputValue() === 'typed-model' && await prompt.inputValue() === 'do not send this draft when listing models' &&
    /仅展示/.test(await el('request-model-status').innerText()), 'model lookup preserves draft, manual model and list notice');
  await models.selectOption('text-b');
  assert(await model.inputValue() === 'text-b', 'model selection populates editable field');
  await model.fill('manual-after-list');
  const plain = '<strong>literal</strong>' + '尾'.repeat(1800);
  const sent = await submit(send, { format: 'text', text: plain, duration_ms: 42 });
  await text.waitFor();
  assert(sent.account_request.model === 'manual-after-list' && sent.account_request.token !== lookup.account_request.token &&
    (await text.textContent()) === plain && !(await text.locator('strong').count()) &&
    await metrics.innerText() === '耗时 42 ms', 'manual override, literal long text, no invented usage');
  passed.push('explicit model query with saved connection, command exclusion, draft preservation and manual overrides');

  const json = '{"message":"<em>literal</em>","ok":true}';
  await submit(send, { format: 'json', text: json, duration_ms: 1550, usage: { input_tokens: 0, output_tokens: 7 } });
  await el('request-output-json').waitFor();
  assert(await el('request-output-json').textContent() === JSON.stringify(JSON.parse(json), null, 2) &&
    /输入 0 tokens.*输出 7 tokens/.test(await metrics.innerText()) && !(await metrics.innerText()).includes('合计'), 'JSON formatting and partial usage including zero');
  await el('request-view-raw').click();
  assert(await text.textContent() === json, 'JSON raw source is unchanged');
  const html = '<!doctype html><html><body><p id="fixture">preview</p></body></html>';
  await submit(send, { format: 'html', html });
  const preview = el('runtime-account-request-preview');
  await preview.waitFor();
  assert(await preview.getAttribute('sandbox') === 'allow-scripts' && await metrics.isHidden(), 'isolated HTML and no stale metrics');
  await el('request-view-raw').click();
  assert(await text.textContent() === html && await preview.isHidden() && !(await text.locator('#fixture').count()), 'HTML source is literal text');
  await el('request-view-preview').click();
  await preview.waitFor();
  await submit(load, { state: 'failed', error: '模型列表暂不可用' });
  await el('runtime-account-request-error').filter({ hasText: '模型列表暂不可用' }).waitFor();
  assert(await models.isHidden() && await preview.isVisible() && await model.inputValue() === 'manual-after-list' &&
    await send.isEnabled(), 'failed model refresh preserves the response and permits manual sending');
  passed.push('text, JSON and HTML rendering, raw mode, partial usage, failed model query');

  await el('request-mode-dubias').click();
  await el('dubias-samples').selectOption('3');
  const report = { model: 'manual-after-list', bank_version: 'bank-v2', samples: 3, confidence: .82,
    checked_at: '2026-12-01T15:15:00Z', matches: [{ model: 'candidate-new', score: .81 }] };
  const fingerprint = await submit(send, { completed: 3, fingerprint: report, previous_fingerprint: {
    ...report, model: 'earlier-model', samples: 1, bank_version: 'bank-v1', checked_at: '2026-12-01T15:00:00Z',
    matches: [{ model: 'candidate-old', score: .78 }] } });
  await el('dubias-previous').waitFor();
  assert(!('prompt' in fingerprint.account_request) && (await el('dubias-matches').innerText()).includes('candidate-new') &&
    (await el('dubias-previous-matches').innerText()).includes('candidate-old') && (await el('dubias-previous-source').innerText()).includes('earlier-model') &&
    (await el('dubias-previous-confidence').innerText()).includes('单次') && await el('dubias-differences').isVisible(),
    'two scoped fingerprint reports, single-sample confidence suppressed and differing conditions flagged');
  await page.setViewportSize({ width: 360, height: 800 });
  assert(await el('account-request-dialog').evaluate((node) => node.scrollWidth <= node.clientWidth + 1), 'request dialog fits a narrow screen');
  await select.selectOption('3002');
  assert(await el('dubias-result').isHidden() && await models.isHidden() && await el('request-output').isHidden(), 'account switch hides previous data');
  await submit(load, { token: 'stale-command', models: [{ id: 'unrelated-model' }] });
  await el('runtime-account-request-error').filter({ hasText: '未返回模型列表' }).waitFor();
  assert(await models.isHidden() && await load.isEnabled(), 'a different command token cannot complete a pending model lookup');
  await el('close-account-request').click();
  if (viewport) await page.setViewportSize(viewport);
  passed.push('Dubias report comparison, account separation and narrow screen');
  return { passed };
})
