(() => {
  'use strict';

  const amount = new Intl.NumberFormat('zh-CN', { maximumFractionDigits: 8 });
  const percent = new Intl.NumberFormat('zh-CN', { style: 'percent', maximumFractionDigits: 2 });
  const duration = new Intl.NumberFormat('zh-CN', { maximumFractionDigits: 1 });
  const costs = [['actual_cost', '实际扣费 (USD)'], ['total_cost', '参考费用 (USD)'], ['account_cost', '账号成本 (USD)']];
  const count = ['requests', '请求数'];
  const tokens = ['total_tokens', '总 Token'];
  const ratio = ['cache_ratio', '缓存占比'];
  const metrics = [count, tokens, ratio, ...costs];
  const detail = [...metrics, ['input_tokens', '输入'], ['output_tokens', '输出'], ['cache_read_tokens', '缓存读取'], ['cache_creation_tokens', '缓存写入']];
  const account = [['name', '账号'], ['account_id', 'ID'], ['platform', '平台']];
  const errors = ['upstream_errors', '上游错误事件'];
  const views = {
    accounts: ['账号用量明细', '查看各账号的请求数、Token 用量、缓存占比和费用。'],
    platforms: ['平台用量汇总', '按账号所属平台比较请求量、缓存占比和费用。'],
    models: ['请求模型用量', '按请求模型查看用量，按请求数从多到少排列。'],
    daily: ['每日用量趋势', '按天比较请求量、Token 用量、费用和上游错误事件。'],
    stability: ['账号稳定性排行', '按上游错误事件数排序，同时查看请求量、平均耗时和首字时间。'],
  };
  const tables = {
    accounts: [...account, ['status', '查询结果'], ...detail],
    platforms: [['platform', '平台'], ...detail],
    models: [['model', '请求模型'], ...detail],
    daily: [['date', '日期'], count, tokens, ...costs, errors],
    stability: [['rank', '名次'], ...account, errors, count, ['avg_duration_ms', '平均耗时 (ms)'],
      ['avg_first_token_ms', '平均首字 (ms)'], ['first_token_samples', '首字样本'], ['status', '查询结果']],
  };

  function node(tag, value) {
    const element = document.createElement(tag);
    if (value !== undefined) element.textContent = value;
    return element;
  }

  function csvCell(value) {
    // Quoting alone does not stop a spreadsheet from evaluating a formula.
    let text = String(value).replace(/[\t\r\n]/g, ' ');
    if (typeof value === 'string' && /^[\s\p{Cf}\p{Cc}]*[=+\-@＝＋－＠]/u.test(text)) text = "'" + text;
    return '"' + text.replace(/"/g, '""') + '"';
  }

  function ranked(rows) {
    const score = (row) => row.requests > 0 && Number.isFinite(row.upstream_errors) ? row.upstream_errors : Infinity;
    const sorted = rows.slice().sort((a, b) => score(a) - score(b));
    let rank;
    return sorted.map((row, index) => {
      if (!index || score(row) !== score(sorted[index - 1])) rank = index + 1;
      return { ...row, rank: Number.isFinite(score(row)) ? rank : '未排名' };
    });
  }

  window.initStatistics = (query, safeText) => {
    const $ = (id) => document.getElementById('statistics-' + id);
    const groups = [...$('groups').querySelectorAll('button')];
    const days = $('days');
    const button = $('query');
    const status = $('status');
    const missing = status.textContent;
    let enabled = false;
    let pending = false;
    let generation = 0;
    let report = null;
    let dimension = 'accounts';
    let rows = [];

    function value(row, key, csv = false) {
      const raw = row[key];
      if (key === 'status') {
        const problem = row.error || (dimension === 'stability' && row.sample_error) || row.detail_error;
        return problem ? safeText(problem) : row.complete === true ? '已汇总' : '不完整';
      }
      if (key === 'first_token_samples' && (row.error || row.sample_error)) return '未知';
      if (typeof raw === 'string') return safeText(raw);
      if (!Number.isFinite(raw)) return '未知';
      if (csv || key === 'account_id') return raw;
      if (key === 'cache_ratio') return percent.format(raw);
      if (key.endsWith('_ms')) return duration.format(raw);
      return amount.format(raw);
    }

    function clearCopy() {
      $('csv').value = '';
      $('csv').hidden = $('copy-status').hidden = true;
    }

    function showTable() {
      clearCopy();
      // Keep the identity and any failure visible while scrolling across metrics.
      const byAccount = dimension === 'accounts' || dimension === 'stability';
      const columns = tables[dimension].filter(([key]) => !byAccount || !['account_id', 'platform', 'status'].includes(key));
      rows = dimension === 'stability' ? ranked(report.accounts || []) : report[dimension] || [];
      $('note').textContent = {
        accounts: '包含全部已保存账号，可横向滚动查看 Token 明细。',
        platforms: '按账号所属平台汇总。',
        models: Number.isFinite(report.model_count) ? `已核对 ${value(report, 'model_count')} 个请求模型，按请求数从多到少展示。` : '按宿主返回的请求模型汇总。',
        daily: '条形表示当日请求数，最长为本期单日峰值。',
        stability: '按上游错误事件数从少到多排列，同数并列。事件数不代表失败率。无请求或缺少事件数时不排名。首字时间仅取每个账号最近至多 50 条用量中的有效样本。',
      }[dimension];
      $('copy').disabled = $('frame').hidden = !rows.length;
      $('empty').hidden = Boolean(rows.length);
      const table = $('table');
      table.replaceChildren();
      if (!rows.length) return;
      const heading = table.createTHead().insertRow();
      for (const [, label] of columns) {
        const cell = node('th', label);
        cell.scope = 'col';
        heading.append(cell);
      }
      const body = table.createTBody();
      const peak = dimension === 'daily' ? Math.max(0, ...rows.map((row) => row.requests || 0)) : 0;
      for (const row of rows) {
        const tr = body.insertRow();
        for (const [key] of columns) {
          const td = tr.insertCell();
          td.textContent = value(row, key);
          if (typeof row[key] === 'string') td.className = 'statistics-text';
          if (key === 'name') {
            td.append(node('small', `#${value(row, 'account_id')} · ${value(row, 'platform')}`));
            if (!row.complete || (dimension === 'stability' && row.sample_error)) td.append(node('small', value(row, 'status')));
          }
          if (peak > 0 && key === 'requests' && Number.isFinite(row.requests)) {
            const bar = node('meter');
            bar.max = peak;
            bar.value = row.requests;
            bar.setAttribute('aria-hidden', 'true');
            td.prepend(bar);
          }
        }
      }
      $('frame').scrollTo(0, 0);
    }

    function showReport(data) {
      if (!data?.summary || data.days !== Number(days.value)) throw new Error('统计结果缺失或周期不匹配，请重新查询。');
      report = data;
      const range = data.start_date && data.end_date
        ? `${safeText(data.start_date)} 至 ${safeText(data.end_date)}` : days.selectedOptions[0].text;
      const time = Date.parse(data.generated_at);
      status.replaceChildren(node('span', `覆盖 ${value(data, 'covered_accounts')} / ${value(data, 'total_accounts')} 个账号`),
        node('span', `${range}（${safeText(data.timezone, '宿主时区')}）`));
      if (Number.isFinite(time)) status.append(node('span', `本地更新时间 ${new Date(time).toLocaleString('zh-CN', { hour12: false })}`));
      const warnings = (data.warnings || []).map((warning) => safeText(warning));
      const notices = $('warnings');
      notices.replaceChildren();
      if (!data.complete) notices.append(node('strong', '统计不完整'));
      if (!data.complete && !warnings.length) warnings.push('仅展示已取得的数据。');
      for (const warning of warnings) notices.append(node('span', warning));
      notices.hidden = !notices.childElementCount;
      $('summary').replaceChildren(...metrics.map(([key, label]) => {
        const item = node('div');
        item.append(node('dt', label), node('dd', value(data.summary, key)));
        return item;
      }));
      showTable();
      $('report').hidden = false;
    }

    function controls() {
      button.disabled = !enabled || pending;
      button.textContent = pending ? '查询中…' : '查询';
      days.disabled = pending;
      $('copy').hidden = !report;
      if (!pending && !report && !status.classList.contains('error')) {
        const hint = enabled ? '点击查询，' + views[dimension][1] : missing;
        if (status.textContent !== hint) status.textContent = hint;
      }
    }

    function reset() {
      generation++;
      pending = false;
      report = null;
      rows = [];
      $('report').hidden = true;
      $('table').replaceChildren();
      $('summary').replaceChildren();
      $('warnings').textContent = '';
      clearCopy();
      status.classList.remove('error');
      controls();
    }

    days.addEventListener('change', reset);
    button.addEventListener('click', async () => {
      if (!enabled || pending) return;
      reset();
      const id = generation;
      pending = true;
      status.textContent = '正在查询宿主用量…';
      controls();
      try {
        const result = await query(Number(days.value));
        if (generation === id) showReport(result);
      } catch (error) {
        if (generation !== id) return;
        status.classList.add('error');
        status.textContent = safeText(error.message, '查询未完成，请稍后重试。');
      } finally {
        if (generation === id) {
          pending = false;
          controls();
        }
      }
    });

    for (const tab of groups) tab.addEventListener('click', () => {
      if (dimension === tab.dataset.dimension) return;
      dimension = tab.dataset.dimension;
      groups.forEach((item) => item.setAttribute('aria-pressed', String(item === tab)));
      $('title').textContent = views[dimension][0];
      if (report) showTable();
      else controls();
    });

    $('copy').addEventListener('click', async () => {
      const selected = rows;
      const columns = tables[dimension];
      const header = ['统计周期', '宿主开始日期', '宿主结束日期', '生成时间', '账号覆盖', '汇总及请求模型完整性',
        ...columns.map(([key, label]) => key === 'cache_ratio' ? '缓存占比 (0–1)' : label)];
      const meta = [days.selectedOptions[0].text, safeText(report.start_date, ''), safeText(report.end_date, ''), safeText(report.generated_at),
        `${value(report, 'covered_accounts')}/${value(report, 'total_accounts')}`, report.complete ? '完整' : '不完整'];
      const csv = [header, ...rows.map((row) => [...meta, ...columns.map(([key]) => value(row, key, true))])]
        .map((line) => line.map(csvCell).join(',')).join('\r\n');
      const feedback = $('copy-status');
      try {
        await navigator.clipboard.writeText(csv);
        if (selected !== rows) return;
        feedback.textContent = `已复制 ${rows.length} 行，可粘贴到 CSV 文件。`;
        $('csv').hidden = true;
      } catch {
        if (selected !== rows) return;
        const area = $('csv');
        area.value = csv;
        area.hidden = false;
        area.focus();
        area.select();
        feedback.textContent = '当前页面无法自动复制，已选中 CSV 全文，请手动复制。';
      }
      feedback.hidden = false;
    });
    return { reset, setAvailable(available) { enabled = available; controls(); } };
  };
})();
