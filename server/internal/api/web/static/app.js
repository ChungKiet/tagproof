// Progressive enhancement for the TagProof console. Every page works without it.
(() => {
  const $$ = (sel, root = document) => [...root.querySelectorAll(sel)];

  // The board: when it says something else than it said here last time, its letters turn over, from left to right, until
  // they stand. The sentence itself stays in the page for whoever has it read out.
  const calm = matchMedia('(prefers-reduced-motion: reduce)');
  const reel = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789';
  const said = (key, text) => {
    try { const old = sessionStorage.getItem(key); sessionStorage.setItem(key, text); return old === text; } catch { return true; }
  };
  const turn = (el) => {
    const text = el.textContent.trim();
    if (!text || el.children.length || said(`board ${location.pathname}`, text) || calm.matches || document.hidden) return;
    const read = Object.assign(document.createElement('span'), { className: 'sr-only', textContent: text });
    const show = document.createElement('span');
    show.setAttribute('aria-hidden', 'true');
    const step = Math.min(1, 24 / text.length); // a long sentence takes as long as a short one
    let frame = 0;
    const draw = () => {
      show.textContent = [...text].map((c, i) => (c === ' ' || frame >= 5 + i * step ? c : reel[(i * 7 + frame * 11) % reel.length])).join('');
    };
    draw();
    el.replaceChildren(read, show);
    const timer = setInterval(() => {
      if (!el.isConnected) { clearInterval(timer); return; }
      if (++frame > 5 + text.length * step) { clearInterval(timer); el.textContent = text; } else draw();
    }, 32);
  };
  const boards = (root) => $$('.led, .head .say, .head h1, .land h1, .login-l h1', root).filter((el) => getComputedStyle(el).fontFamily.includes('Departure')).slice(0, 1);
  document.fonts.load('33px "Departure Mono"').finally(() => boards(document).forEach(turn));

  // A line that is drawn once waits until somebody can see it.
  if (!calm.matches && 'IntersectionObserver' in window) {
    const seen = new IntersectionObserver((list) => list.forEach((x) => { if (x.isIntersecting) { x.target.classList.remove('hold'); seen.unobserve(x.target); setTimeout(() => x.target.classList.remove('draw'), 1500 + 500 * x.target.style.getPropertyValue('--n')); } }), { rootMargin: '0px 0px -120px' });
    $$('.lines.draw').forEach((el) => { el.classList.add('hold'); seen.observe(el); });
  }

  // Pages with forms refresh while work is running, but never while somebody is filling something in.
  const soft = document.querySelector('meta[name=soft-refresh]');
  if (soft) {
    let touched = false;
    document.addEventListener('input', () => { touched = true; });
    const next = () => setTimeout(() => {
      const el = document.activeElement;
      const typing = el && el.matches('input, textarea, select');
      if (touched || typing || document.hidden) next(); else window.location.replace(window.location.pathname);
    }, Number(soft.content) * 1000);
    next();
  }

  // A page that waits for a result fetches itself and changes only the part that moves, so scrolling, focus and what a
  // screen reader is saying stay where they are. When the server does not answer, it says so and goes on trying.
  const live = document.querySelector('meta[name=live-refresh]');
  if (live) {
    const every = Number(live.content) * 1000;
    let lost = null;
    const again = (ms) => setTimeout(update, ms);
    const update = async () => {
      if (document.hidden) { again(every); return; }
      try {
        const res = await fetch(location.href, { cache: 'no-store', signal: AbortSignal.timeout(10000) });
        if (res.status >= 500) throw new Error();
        const next = new DOMParser().parseFromString(await res.text(), 'text/html');
        const now = $$('[data-live]'), then = [...next.querySelectorAll('[data-live]')];
        const over = !next.querySelector('meta[name=live-refresh]');
        const typing = document.activeElement?.matches('input, textarea, select'); // a new page would lose what they type
        if (res.redirected || (over && !typing) || !now.length || now.length !== then.length) { location.replace(location.pathname); return; }
        lost?.remove(); lost = null;
        now.forEach((el, i) => {
          if (el.innerHTML === then[i].innerHTML) return;
          const from = el.querySelector('.track')?.style.getPropertyValue('--p');
          el.innerHTML = then[i].innerHTML;
          const track = el.querySelector('.track');
          if (track && from) { // the train goes on from where it stood
            const to = track.style.getPropertyValue('--p');
            track.style.setProperty('--p', from); track.getBoundingClientRect(); track.style.setProperty('--p', to);
          }
          boards(el).forEach(turn);
        });
        if (!over) again(every);
      } catch {
        if (!lost) {
          lost = document.createElement('div');
          lost.className = 'banner banner-amber'; lost.setAttribute('role', 'status');
          lost.innerHTML = '<p><b>The server does not answer.</b> Your check is saved. This page goes on trying, so you can leave it open or come back later.</p>';
          const first = document.querySelector('[data-live]') ?? document.querySelector('.content');
          first?.before(lost);
        }
        again(5000);
      }
    };
    again(every);
  }

  // A table that is wider than the screen can be scrolled with the keyboard too.
  const scrollers = $$('.table-wrap, .matrix');
  const reach = () => scrollers.forEach((el) => {
    const wide = el.scrollWidth > el.clientWidth + 1;
    el.tabIndex = wide ? 0 : -1;
    el.setAttribute('role', wide ? 'region' : 'presentation');
    el.setAttribute('aria-label', wide ? (el.closest('.panel')?.querySelector('h2')?.textContent.trim() || 'Table') + ', scrolls sideways' : '');
  });
  reach();
  window.addEventListener('resize', reach);
  document.addEventListener('toggle', reach, true);

  // Copy buttons: <button data-copy="#input-id">
  $$('[data-copy]').forEach((btn) => btn.addEventListener('click', async () => {
    const el = document.querySelector(btn.dataset.copy);
    if (!el) return;
    try { await navigator.clipboard.writeText(el.value || el.textContent); } catch { el.select?.(); document.execCommand?.('copy'); }
    const old = btn.textContent;
    btn.textContent = 'Copied';
    setTimeout(() => { btn.textContent = old; }, 1500);
  }));

  // Show / hide a password field: <button data-reveal="#input-id">
  $$('[data-reveal]').forEach((btn) => btn.addEventListener('click', () => {
    const el = document.querySelector(btn.dataset.reveal);
    if (!el) return;
    el.type = el.type === 'password' ? 'text' : 'password';
    btn.setAttribute('aria-label', el.type === 'password' ? 'Show token' : 'Hide token');
    el.focus();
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
    const text = tpl.content ? tpl.content.textContent : tpl.textContent;
    if (target.value.trim() && target.value.trim() !== text.trim()) {
      if (!window.confirm('Replace the current content with the starter template?')) return;
    }
    target.value = text.trim() + '\n';
    target.focus();
  }));

  // A new schedule is read in the time zone of the person who makes it. The field stays open to change.
  $$('input[data-zone]').forEach((input) => {
    if (!input.value) input.value = Intl.DateTimeFormat().resolvedOptions().timeZone || '';
  });

  // New project: where the journeys and plan come from.
  const files = document.querySelector('#files');
  $$('input[data-src]').forEach((r) => r.addEventListener('change', () => {
    if (!r.checked || !files) return;
    const editors = [['#journeys-yaml', 'tpl-journeys'], ['#plan-yaml', 'tpl-plan']];
    if (r.value === 'template') {
      editors.forEach(([sel, tpl]) => {
        const ta = document.querySelector(sel);
        const t = document.getElementById(tpl);
        if (ta && t && !ta.value.trim()) ta.value = t.content.textContent;
      });
      return;
    }
    files.open = true;
    if (r.value === 'paste') {
      editors.forEach(([sel]) => { const ta = document.querySelector(sel); if (ta) ta.value = ''; });
      document.querySelector('#journeys-yaml')?.focus();
    }
  }));

  const projects = document.querySelector('.project-filters');
  if (projects) {
    const rows = Array.from(document.querySelectorAll('.project-list tbody tr'));
    const status = projects.querySelector('select');
    const query = projects.querySelector('input');
    const clear = projects.querySelector('button');
    const apply = () => {
      let count = 0;
      const q = query.value.trim().toLowerCase();
      for (const row of rows) {
        const text = row.cells[0].textContent;
        row.hidden = (status.value && status.value !== row.dataset.status) || !text.toLowerCase().includes(q);
        if (!row.hidden) count++;
      }
      projects.querySelector('output').textContent = count ? count + ' of ' + rows.length : 'No matches';
      clear.hidden = !status.value && !q;
    };
    query.addEventListener('input', apply);
    status.addEventListener('change', apply);
    clear.addEventListener('click', () => {
      status.value = query.value = '';
      apply();
      query.focus();
    });
    projects.hidden = false;
    apply();
  }

  // A link to a closed part of the page opens it.
  const openTarget = () => {
    const el = location.hash.length > 1 && document.getElementById(decodeURIComponent(location.hash.slice(1)));
    if (!el) return;
    const closed = [];
    for (let d = el.closest('details'); d; d = d.parentElement?.closest('details')) if (!d.open) closed.push(d);
    if (closed.length || el.tagName === 'DETAILS') { closed.forEach((d) => { d.open = true; }); el.scrollIntoView(); }
  };
  window.addEventListener('hashchange', openTarget);
  document.addEventListener('click', (e) => { if (e.target.closest?.('a[href^="#"]')) setTimeout(openTarget); });
  openTarget();

  // The report stays readable without JS. Filter on the evidence as well as the title.
  const tools = document.querySelector('.audit-tools');
  if (tools) {
    const cards = $$('.audit-issues > .fcard');
    const buttons = $$('[data-kind]', tools);
    const search = tools.querySelector('input');
    const reset = tools.querySelector('.clear-issues');
    const output = tools.querySelector('output');
    let kind = 'all';
    const matches = (card, k) => k === 'all' || card.classList.contains(k);
    const rows = cards.map(card => ({
      card, text: $$('summary:first-child, .af > p, .howto, .ev', card).map(el => el.textContent).join(' ').toLowerCase(),
    }));
    function filterIssues() {
      const query = search.value.trim().toLowerCase();
      let count = 0;
      for (const {card, text} of rows) {
        card.hidden = !matches(card, kind) || !text.includes(query);
        if (!card.hidden) count++;
      }
      for (const button of buttons) button.setAttribute('aria-pressed', String(kind === button.dataset.kind));
      output.textContent = count ? count + ' of ' + cards.length + ' shown' : 'No matching issues';
      reset.hidden = kind === 'all' && !query;
    }
    for (const button of buttons) {
      const n = cards.filter(card => matches(card, button.dataset.kind)).length;
      button.textContent += ' ' + n;
      button.disabled = !n;
      button.addEventListener('click', () => { kind = button.dataset.kind; filterIssues(); });
    }
    function clearIssues() {
      search.value = '';
      kind = 'all';
      filterIssues();
    }
    reset.addEventListener('click', () => { clearIssues(); search.focus(); });
    search.addEventListener('input', filterIssues);
    document.querySelector('.audit-jump')?.addEventListener('click', () => {
      clearIssues();
      cards[0].open = true;
    });
    tools.hidden = !cards.length;
    filterIssues();
  }

  // One finding as a text to hand over. The server wrote it; older reports have none, so it is put together from the page.
  for (const copy of $$('.ticket-tools')) {
    // The summary shortcut always copies the original priority finding, even after filtering.
    const card = copy.closest('.fcard') || document.querySelector('.audit-issues > .fcard');
    if (!card) continue;
    const status = copy.querySelector('[role=status]');
    const manual = copy.querySelector('textarea');
    const read = selector => card.querySelector(selector)?.textContent.trim();
    const text = card.querySelector('.ticket-tools textarea').value || [
      '[' + read('.pn') + '] ' + read('.pt'),
      'Site: ' + document.querySelector('h1').textContent.trim(),
      'Category: ' + read('.pv'),
      'Observed: ' + read('.observed'),
      ...$$('.howto', card).map(box => box.querySelector('b').textContent + ': ' + box.querySelector('p').textContent),
      read('.ev .muted') || '',
    ].filter(Boolean).join('\n');
    copy.hidden = false;
    copy.querySelector('button').addEventListener('click', async () => {
      try {
        await navigator.clipboard.writeText(text);
        manual.hidden = true;
        status.textContent = 'Issue copied. Email addresses and keys are masked.';
      } catch {
        manual.value = text;
        manual.hidden = false;
        manual.select();
        status.textContent = 'Select and copy the text below.';
      }
    });
  }

  // Findings: severity chips + text search; counts per card.
  const list = document.querySelector('[data-findings]');
  if (list) {
    const search = document.querySelector('#finding-search');
    const chips = $$('input[data-sev]');
    const empty = document.querySelector('#no-results');
    const cards = $$('.fcard', list);
    const apply = () => {
      const q = (search?.value || '').trim().toLowerCase();
      const sevs = new Set(chips.filter((c) => c.checked).map((c) => c.dataset.sev));
      let shown = 0;
      cards.forEach((card) => {
        const head = card.querySelector('summary').textContent.toLowerCase();
        let n = 0;
        $$('li', card).forEach((li) => {
          const ok = sevs.has(li.dataset.sev) && (!q || head.includes(q) || li.textContent.toLowerCase().includes(q));
          li.classList.toggle('no-match', !ok);
          if (ok) n++;
        });
        card.classList.toggle('no-match', n === 0);
        const label = card.querySelector('[data-n]');
        if (label) label.textContent = String(n);
        if (q && n) card.open = true;
        shown += n;
      });
      if (empty) empty.hidden = shown > 0;
    };
    search?.addEventListener('input', apply);
    chips.forEach((c) => c.addEventListener('change', apply));
    document.querySelector('#expand-all')?.addEventListener('click', () => cards.forEach((c) => { c.open = true; }));
    document.querySelector('#collapse-all')?.addEventListener('click', () => cards.forEach((c) => { c.open = false; }));
  }

  // Delete confirmation: enable the button once the project name is typed.
  const confirmInput = document.querySelector('#confirm-name');
  const confirmBtn = document.querySelector('#confirm-delete');
  if (confirmInput && confirmBtn) {
    const check = () => { confirmBtn.disabled = confirmInput.value.trim() !== confirmInput.dataset.expect; };
    confirmInput.addEventListener('input', check);
    check();
  }
  // Theme toggle: switch in place (no reload, so unsaved form input stays). Without JS the form posts to /theme.
  const themes = ['system', 'light', 'dark'];
  document.querySelectorAll('.theme-form').forEach((form) => {
    form.addEventListener('submit', (e) => {
      e.preventDefault();
      const t = form.elements.theme.value;
      const secure = location.protocol === 'https:' ? '; Secure' : '';
      document.cookie = `tagproof_theme=${t}; Path=/; Max-Age=31536000; SameSite=Lax${secure}`;
      document.documentElement.dataset.theme = t;
      const next = themes[(themes.indexOf(t) + 1) % themes.length];
      document.querySelectorAll('.theme-form').forEach((f) => {
        f.elements.theme.value = next;
        const b = f.querySelector('.theme-btn');
        b.title = `Theme: ${t} · switch to ${next}`;
        b.setAttribute('aria-label', `Theme: ${t}. Switch to ${next}`);
      });
    });
  });
})();
