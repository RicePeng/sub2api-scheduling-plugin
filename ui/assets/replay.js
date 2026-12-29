(() => {
  'use strict';

  const groupNames = new Map([['excellent', '优先组'], ['good', '次选组'], ['general', '待选组'], ['reserve', '备用组']]);
  const windowSize = 20, baseline = 16;
  const transition = (from, to) => from === to ? String(from) : `${from} → ${to}`;
  const formatTime = new Intl.DateTimeFormat('zh-CN', {
    year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false,
  });

  function sample(window) {
    const end = Date.parse(window?.window_end);
    // qualified_requests counts the best matching grade. For a pass at
    // "fair or better" we need the three mutually exclusive grade counts.
    const bins = [window?.excellent_requests, window?.good_requests, window?.fair_requests, window?.abnormal_requests];
    const complete = Number.isFinite(end) && window?.requests === windowSize && window.first_token_samples === windowSize &&
      window.unknown_requests === 0 &&
      bins.every((count) => Number.isInteger(count) && count >= 0) && bins.reduce((sum, count) => sum + count, 0) === windowSize;
    return { end, count: complete ? windowSize - window.abnormal_requests : null };
  }

  function classify(windows, minimum, trigger, recovery) {
    let passed = 0, failed = 0;
    return windows.map(({ count }) => {
      if (count === null) {
        passed = failed = 0;
        return '待评估';
      }
      if (count >= minimum) {
        failed = 0;
        return ++passed >= recovery ? '满足恢复窗口数' : '合格，继续观察';
      }
      passed = 0;
      return ++failed >= trigger ? '满足异常窗口数' : '异常，等待确认';
    });
  }

  function append(parent, type, text, className = '') {
    const element = document.createElement(type);
    element.textContent = text;
    element.className = className;
    parent.append(element);
    return element;
  }

  window.initReplay = (safeText) => {
    const get = (id) => document.getElementById(id);
    const panel = get('rule-replay'), results = get('replay-results');
    const summary = get('replay-summary'), emptySummary = summary.textContent;
    const minimum = get('replay-minimum'), trigger = get('replay-trigger'), recovery = get('replay-recovery'), filter = get('replay-filter');
    for (let n = 1; n <= windowSize; n++) {
      minimum.add(new Option(`${n}/20（${n * 5}%）`, n, false, n === 18));
    }
    let rows = [];

    function compare() {
      const content = document.createDocumentFragment();
      let comparable = 0, pending = 0, covered = 0, changed = 0;
      for (const row of rows) {
        const { windows } = row;
        const proposedTrigger = Number(trigger.value) || row.trigger;
        const proposedRecovery = Number(recovery.value) || row.recovery;
        const before = classify(windows, baseline, row.trigger, row.recovery);
        const after = classify(windows, Number(minimum.value), proposedTrigger, proposedRecovery);
        const differences = before.filter((label, index) => label !== after[index]).length;
        const known = windows.filter((window) => window.count !== null).length;
        comparable += known;
        pending += windows.length - known;
        if (known) covered++;
        if (differences) changed++;
        if (!panel.open || !windows.length || (filter.value === 'changed' && !differences)) continue;

        const item = append(content, 'section', '', 'replay-account');
        const heading = append(item, 'div', '', 'replay-account-head');
        const identity = append(heading, 'div', '', 'replay-identity');
        append(identity, 'h4', row.name);
        append(identity, 'span', row.detail);
        const label = differences ? `${differences} 个窗口变化` : known ? '可比窗口一致' : '待评估';
        append(heading, 'span', label, differences ? 'replay-count is-changed' : 'replay-count');
        append(item, 'p', `每窗合格 ${transition(baseline, Number(minimum.value))} 次 · 连续异常 ${transition(row.trigger, proposedTrigger)} 窗 · 连续恢复 ${transition(row.recovery, proposedRecovery)} 窗`);
        windows.forEach(({ end, count }, i) => {
          const line = append(item, 'div', '', 'replay-window');
          if (before[i] !== after[i]) line.classList.add('is-changed');
          append(line, 'span', Number.isFinite(end) ? formatTime.format(end) : '结束时间缺失');
          append(line, 'span', count === null ? '分档数据不足' : `合格 ${count}/20`);
          append(line, 'span', `基准 · ${before[i]}`);
          append(line, 'strong', `模拟 · ${after[i]}`);
        });
      }
      summary.textContent = comparable || pending
        ? `可比较 ${covered}/${rows.length} 个账号 · ${comparable} 个窗口 · ${pending} 个待评估 · ${changed} 个账号判定变化`
        : emptySummary;
      if (panel.open && !content.childElementCount) {
        append(content, 'p', comparable ? '当前模拟条件下，已记录窗口的判定一致。' : '暂无可比较窗口。请在监控或预演中等待普通组账号完成 20 次含首字数据的有效调用。');
      }
      results.replaceChildren(content);
    }

    panel.addEventListener('toggle', compare);
    panel.addEventListener('change', compare);

    return {
      render(snapshot, config) {
        const ids = Array.isArray(config?.account_ids) ? new Set(config.account_ids.map(Number)) : null;
        const settings = new Map((config?.account_settings || []).filter((entry) => entry?.account_id != null)
          .map((entry) => [Number(entry.account_id), entry.group]));
        const next = [];
        for (const account of Array.isArray(snapshot?.accounts) ? snapshot.accounts : []) {
          const id = Number(account?.id);
          if (!Number.isSafeInteger(id) || id < 1 || (ids && !ids.has(id))) continue;
          const { platform, group } = account;
          if (!groupNames.has(group) || (settings.has(id) && settings.get(id) !== group)) continue;
          const rule = config?.platform_group_rules?.[platform]?.[group] || config?.group_rules?.[group] || config?.rule;
          const history = account.quality_sampling?.history;
          // Runtime history is newest first. Keep that ordering for ties when
          // the host timestamps multiple consecutive windows to the same second.
          const windows = Array.isArray(history) ? history.map(sample).reverse().sort((a, b) => a.end - b.end).slice(-3) : [];
          next.push({
            name: safeText(account.name, '账号', 120),
            detail: `#${id} · ${safeText(platform, '待识别', 60)} / ${groupNames.get(group)}`,
            trigger: Math.max(2, Number(rule?.trigger_samples) || 2),
            recovery: config?.platform_scheduling?.[platform]?.recovery_windows || 1,
            windows,
          });
        }
        if (JSON.stringify(rows) === JSON.stringify(next)) return;
        rows = next;
        compare();
      },
    };
  };
})();
