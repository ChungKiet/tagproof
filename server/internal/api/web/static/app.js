// Progressive enhancement for the TagProof UI. Every page works without it.
(() => {
  const $$ = (sel, root = document) => [...root.querySelectorAll(sel)];

  // Copy buttons: <button data-copy="#input-id">
  $$('[data-copy]').forEach((btn) => btn.addEventListener('click', async () => {
    const el = document.querySelector(btn.dataset.copy);
    if (!el) return;
    try { await navigator.clipboard.writeText(el.value || el.textContent); } catch { el.select?.(); document.execCommand?.('copy'); }
    const old = btn.textContent;
    btn.textContent = 'Copied';
    setTimeout(() => { btn.textContent = old; }, 1500);
  }));

  // Load a local file into an editor: <input type="file" data-load="#textarea-id">
  $$('input[type=file][data-load]').forEach((input) => input.addEventListener('change', async () => {
    const file = input.files?.[0];
    const target = document.querySelector(input.dataset.load);
    if (!file || !target) return;
    target.value = await file.text();
    target.dispatchEvent(new Event('input'));
    const name = input.closest('.editor')?.querySelector('.file');
    if (name) name.textContent = file.name;
    input.value = '';
  }));

  // Insert a starter template: <button data-template="tpl-id" data-target="#textarea-id">
  $$('[data-template]').forEach((btn) => btn.addEventListener('click', () => {
    const tpl = document.getElementById(btn.dataset.template);
    const target = document.querySelector(btn.dataset.target);
    if (!tpl || !target) return;
    if (target.value.trim() && target.value.trim() !== tpl.textContent.trim()) {
      if (!window.confirm('Replace the current content with the starter template?')) return;
    }
    target.value = tpl.textContent.trim() + '\n';
    target.focus();
  }));

  // Schedule presets fill the cron field; "custom" reveals it.
  const preset = document.querySelector('#schedule-preset');
  const cron = document.querySelector('#schedule');
  const cronRow = document.querySelector('#schedule-custom');
  if (preset && cron && cronRow) {
    const sync = () => {
      cronRow.hidden = preset.value !== 'custom';
      if (preset.value !== 'custom') cron.value = preset.value;
    };
    preset.addEventListener('change', () => { sync(); if (preset.value === 'custom') cron.focus(); });
    sync();
  }

  // Findings: severity chips + text search, counts per group.
  const list = document.querySelector('[data-findings]');
  if (list) {
    const search = document.querySelector('#finding-search');
    const chips = $$('input[data-sev]');
    const empty = document.querySelector('#no-results');
    const apply = () => {
      const q = (search?.value || '').trim().toLowerCase();
      const sevs = new Set(chips.filter((c) => c.checked).map((c) => c.dataset.sev));
      let shown = 0;
      $$('.rule-group', list).forEach((g) => {
        let n = 0;
        $$('.finding', g).forEach((f) => {
          const ok = sevs.has(f.dataset.sev) && (!q || f.textContent.toLowerCase().includes(q) || g.dataset.rule.includes(q));
          f.classList.toggle('no-match', !ok);
          if (ok) n++;
        });
        g.classList.toggle('no-match', n === 0);
        const label = g.querySelector('[data-n]');
        if (label) label.textContent = `${n} finding${n === 1 ? '' : 's'}`;
        if (q && n) g.open = true;
        shown += n;
      });
      if (empty) empty.hidden = shown > 0;
    };
    search?.addEventListener('input', apply);
    chips.forEach((c) => c.addEventListener('change', apply));
    document.querySelector('#expand-all')?.addEventListener('click', () => $$('.rule-group', list).forEach((g) => { g.open = true; }));
    document.querySelector('#collapse-all')?.addEventListener('click', () => $$('.rule-group', list).forEach((g) => { g.open = false; }));
  }

  // Delete confirmation: enable the button once the project name is typed.
  const confirmInput = document.querySelector('#confirm-name');
  const confirmBtn = document.querySelector('#confirm-delete');
  if (confirmInput && confirmBtn) {
    const check = () => { confirmBtn.disabled = confirmInput.value.trim() !== confirmInput.dataset.expect; };
    confirmInput.addEventListener('input', check);
    check();
  }
})();
