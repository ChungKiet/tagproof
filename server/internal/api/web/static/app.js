// Progressive enhancement for the TagProof console. Every page works without it.
(() => {
  const $$ = (sel, root = document) => [...root.querySelectorAll(sel)];

  const calm = matchMedia('(prefers-reduced-motion: reduce)');

  // A sheet that is printed once waits until somebody can see it.
  if (!calm.matches && 'IntersectionObserver' in window) {
    const seen = new IntersectionObserver((list) => list.forEach((x) => {
      if (!x.isIntersecting) return;
      x.target.classList.remove('hold'); seen.unobserve(x.target);
      setTimeout(() => x.target.classList.remove('print'), 4000); // so that it is not printed again when it changes
    }), { rootMargin: '0px 0px -120px' });
    $$('.print').forEach((el) => { el.classList.add('hold'); seen.observe(el); });
  }

  // Two buttons of which one is pressed.
  const choose = (box, pick) => {
    const buttons = $$('button', box);
    buttons.forEach((b) => b.addEventListener('click', () => {
      buttons.forEach((x) => x.setAttribute('aria-pressed', String(x === b)));
      pick(b.dataset);
    }));
    box.hidden = false;
  };
  // One by one: every tool has a lane of its own.
  $$('[data-apart-switch]').forEach((box) => choose(box, (d) => { box.closest('.table').dataset.apart = d.to; }));
  $$('[data-lift-switch]').forEach((box) => choose(box, (d) => { box.closest('.table').classList.toggle('lifted', d.to === 'yes'); }));

  // From check to check: the squares of the table turn into those of another day. Where the plan asked for other steps then,
  // the whole sheet is laid anew.
  const board = document.querySelector('[data-sheet-at]');
  const runs = $$('[data-run]');
  if (board && runs.length) {
    const heads = (el) => $$('thead, tbody th', el).map((x) => x.textContent.trim()).join('|');
    const turn = (next) => {
      const now = $$('.pr td .ptw', board), then = $$('.pr td .ptw', next);
      if (heads(board) !== heads(next) || now.length !== then.length) { board.replaceChildren(next); return; }
      now.forEach((el, i) => {
        const pt = el.querySelector('.pt'), to = then[i].querySelector('.pt');
        const inks = [...pt.children];
        [...to.children].forEach((ink) => {
          const old = inks.find((x) => x.classList[0] === ink.classList[0]);
          if (old) { old.className = ink.className; inks.splice(inks.indexOf(old), 1); } else pt.append(ink.cloneNode());
        });
        inks.forEach((x) => x.remove());
        pt.className = to.className;
        const ring = then[i].querySelector('.ring');
        el.querySelector('.ring')?.remove();
        if (ring) { ring.classList.add('drawn'); el.append(ring); }
        const word = el.parentElement.querySelector('.wd'), said = then[i].parentElement.querySelector('.wd');
        word.className = said.className; word.textContent = said.textContent;
      });
      const sheet = board.querySelector('[data-sheet]');
      sheet.classList.remove('print');
      sheet.classList.add('turned');
      board.classList.add('replayed');
    };
    const name = document.querySelector('[data-run-name]');
    const strip = runs[0].closest('ol, .runs');
    const toRun = (run) => { // moves only the row, never the page
      const a = run.getBoundingClientRect(), b = strip.getBoundingClientRect();
      if (a.left < b.left || a.right > b.right) strip.scrollLeft += a.left - b.left - (b.width - a.width) / 2;
    };
    // While they are played, the sheet of the check before is taken off the pile.
    const lift = () => {
      const paper = board.closest('.pile .sheet');
      if (!paper || calm.matches) return;
      const old = paper.cloneNode(true);
      old.className = 'sheet leaving'; old.setAttribute('aria-hidden', 'true');
      paper.append(old);
      old.animate([{ transform: 'none' }, { transform: 'translate(-104%, -3%) rotate(-5deg)' }], { duration: 380, easing: 'cubic-bezier(.5, 0, .1, 1)' }).finished.finally(() => old.remove());
    };
    const show = (run) => {
      const tpl = document.getElementById(run.dataset.run);
      if (!tpl) return;
      turn(tpl.content.firstElementChild.cloneNode(true));
      runs.forEach((x) => { if (x === run) x.setAttribute('aria-current', 'true'); else x.removeAttribute('aria-current'); });
      const words = [run.querySelector('b'), run.querySelector('b + span'), run.querySelector('.dep')].map((x) => x?.textContent.trim()).filter(Boolean);
      name.textContent = (run.dataset.name ?? 'The check of ' + words.join(', ') + '.') + ' ';
      name.append(Object.assign(document.createElement('a'), { href: run.href, className: 'open-run', textContent: 'Open it' }));
      toRun(run);
    };
    let timer = 0;
    const play = document.querySelector('[data-play]');
    const stop = () => { clearTimeout(timer); timer = 0; if (play) play.textContent = 'Play them in order'; };
    runs.forEach((run) => run.addEventListener('click', (e) => {
      if (e.ctrlKey || e.metaKey || e.shiftKey) return; // a new tab gets the scan itself
      e.preventDefault(); stop(); show(run);
    }));
    if (play) {
      play.hidden = false;
      play.addEventListener('click', () => {
        if (timer) { stop(); return; }
        play.textContent = 'Stop';
        const step = (i) => { lift(); show(runs[i]); timer = i + 1 < runs.length ? setTimeout(step, calm.matches ? 1400 : 760, i + 1) : setTimeout(stop, 600); };
        step(0);
      });
    }
    toRun(runs.find((x) => x.hasAttribute('aria-current')) ?? runs.at(-1));
  }

  // A square leads to its finding and flies there, and the open finding is marked on the sheet. So do the parts of the score.
  const findings = $$('.issues .rcard');
  let openCard; // for what comes later on the page
  if (findings.length) {
    const mark = () => $$('[data-find]').forEach((a) => { a.classList.toggle('hit', !!document.getElementById(a.dataset.find)?.open); });
    const open = (card, square) => {
      const from = square?.getBoundingClientRect();
      card.open = true;
      (document.querySelector('#findings') ?? card.closest('.issues')).scrollIntoView();
      const line = card.querySelector('summary');
      if (!matchMedia('(min-width: 761px)').matches) line.scrollIntoView();
      line.focus({ preventScroll: true });
      const to = card.querySelector('.duo .ptw')?.getBoundingClientRect();
      if (!from || !to || calm.matches) return;
      const copy = square.cloneNode(true);
      copy.classList.add('flying');
      copy.style.setProperty('--s', from.width + 'px');
      card.closest('.rep').append(copy);
      copy.animate([
        { transform: `translate(${from.left}px, ${from.top}px)` },
        { transform: `translate(${to.left}px, ${to.top}px) scale(${to.width / from.width})` },
      ], { duration: 550, easing: 'cubic-bezier(.5, 0, .1, 1)' }).finished.finally(() => copy.remove());
    };
    findings.forEach((f, i) => {
      f.addEventListener('toggle', mark);
      // Side by side there is always one open: a click on the open one does not close it.
      f.querySelector('summary').addEventListener('click', (e) => { if (f.open && !f.closest('.flat') && matchMedia('(min-width: 761px)').matches) e.preventDefault(); });
      const next = f.querySelector('[data-next]');
      if (findings.length < 2) next?.remove();
      next?.addEventListener('click', () => open(findings[(i + 1) % findings.length]));
    });
    $$('[data-find]').forEach((a) => a.addEventListener('click', (e) => {
      const f = document.getElementById(a.dataset.find);
      if (!f || e.ctrlKey || e.metaKey || e.shiftKey) return;
      e.preventDefault();
      open(f, a.querySelector('.ptw'));
      history.replaceState(null, '', a.hash); // the address still names the finding
    }));
    mark();
    openCard = open;
  }

  // The list of files closes when somebody looks elsewhere.
  const papers = document.querySelector('.rfiles');
  if (papers) {
    document.addEventListener('click', (e) => { if (!papers.contains(e.target)) papers.open = false; });
    papers.addEventListener('keydown', (e) => { if (e.key === 'Escape') { papers.open = false; papers.querySelector('summary').focus(); } });
  }

  // The page of a shop pulled apart into what each tool was told.
  const stage = document.querySelector('[data-stage]');
  if (stage) {
    const pull = document.querySelector('#pull');
    const ease = (x) => { const v = Math.min(1, Math.max(0, x)); return v < .5 ? 4 * v ** 3 : 1 - (-2 * v + 2) ** 3 / 2; };
    const put = (v) => {
      const t = ease(v / .6), e = ease((v - .3) / .7);
      stage.style.setProperty('--e', e);
      $$('[data-film]', stage).forEach((f) => { f.style.transform = `translate(0,${(f.dataset.film - 1.5) * 126 * e}px) scale(${1.18 - .18 * t},${1.18 - .72 * t}) rotate(${-38 * t}deg)`; });
      $$('[data-tag]', stage).forEach((p) => { p.style.opacity = Math.min(1, Math.max(0, (v - .8) * 5)); });
      stage.dataset.lit = v > .88 ? 'yes' : 'no';
      pull.value = v * 100;
    };
    let wait = 0, frame = 0;
    const halt = () => { clearTimeout(wait); cancelAnimationFrame(frame); };
    pull.parentElement.hidden = false;
    pull.addEventListener('input', () => { halt(); put(pull.value / 100); });
    if (!calm.matches) {
      put(0);
      wait = setTimeout(() => {
        const from = performance.now();
        const go = () => { const v = Math.min(1, (performance.now() - from) / 1900); put(v); if (v < 1) frame = requestAnimationFrame(go); };
        go();
      }, 1500);
    }
    calm.addEventListener('change', () => { if (calm.matches) { halt(); put(1); } });
  }

  // Signing in brings the inks into register, field by field.
  const press = document.querySelector('.press');
  if (press) {
    const fields = $$('.login-form input:not([type=hidden])');
    const at = () => { press.dataset.at = String(Math.min(2, fields.filter((f) => f.value || f === document.activeElement).length)); };
    fields.forEach((f) => ['focus', 'blur', 'input'].forEach((ev) => f.addEventListener(ev, at)));
    const go = document.querySelector('.login-form [type=submit]');
    ['pointerenter', 'focus'].forEach((ev) => go?.addEventListener(ev, () => { press.dataset.at = '3'; }));
    ['pointerleave', 'blur'].forEach((ev) => go?.addEventListener(ev, at));
    at();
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
          if (track && from) { // the bar goes on from where it stood
            const to = track.style.getPropertyValue('--p');
            track.style.setProperty('--p', from); track.getBoundingClientRect(); track.style.setProperty('--p', to);
          }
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
  const scrollers = $$('.table-wrap, .matrix, .rep .scroll');
  const reach = () => scrollers.forEach((el) => {
    const wide = el.scrollWidth > el.clientWidth + 1;
    el.tabIndex = wide ? 0 : -1;
    el.setAttribute('role', wide ? 'region' : 'presentation');
    el.setAttribute('aria-label', wide ? (el.closest('.panel, .issue')?.querySelector('h2, h4')?.textContent.trim() || 'Table') + ', scrolls sideways' : '');
  });
  reach();
  window.addEventListener('resize', reach);
  document.addEventListener('toggle', reach, true);

  // Copy buttons: <button data-copy="#input-id">
  $$('[data-copy]').forEach((btn) => btn.addEventListener('click', async () => {
    const el = document.querySelector(btn.dataset.copy);
    if (!el) return;
    let copied = false;
    try { await navigator.clipboard.writeText(el.value || el.textContent); copied = true; }
    catch {
      if (el.select) {
        el.focus();
        el.select();
        try { copied = document.execCommand?.('copy'); } catch { /* leave the text selected */ }
      }
    }
    const old = btn.textContent;
    btn.textContent = copied ? 'Copied' : 'Select and copy manually';
    setTimeout(() => { btn.textContent = old; }, 1500);
  }));

  // Show / hide a password field: <button data-reveal="#input-id">
  $$('[data-reveal]').forEach((btn) => btn.addEventListener('click', () => {
    const el = document.querySelector(btn.dataset.reveal);
    if (!el) return;
    el.type = el.type === 'password' ? 'text' : 'password';
    const next = el.type === 'password' ? 'Show' : 'Hide';
    btn.setAttribute('aria-label', `${next} ${el.id === 'token' ? 'token' : 'password'}`);
    if (!btn.firstElementChild) btn.textContent = next;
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

  // The list of shops: a group of them, and a search by name or website.
  const groups = document.querySelector('[data-shop-pick]');
  if (groups) {
    const rows = $$('tr[data-shop]'), buttons = $$('button', groups), none = document.querySelector('.no-shop');
    const find = document.querySelector('[data-shop-find]'), query = find.querySelector('input');
    const apply = () => {
      const show = buttons.find((b) => b.getAttribute('aria-pressed') === 'true').dataset.show, q = query.value.trim().toLowerCase();
      rows.forEach((row) => { row.hidden = (show === 'needs' ? !('needs' in row.dataset) : show && row.dataset.status !== show) || !row.cells[0].textContent.toLowerCase().includes(q); });
      const n = rows.filter((row) => !row.hidden).length;
      document.querySelector('[data-shop-count]').textContent = `${n} of ${rows.length} shops shown`;
      none.hidden = n > 0;
    };
    choose(groups, apply);
    query.addEventListener('input', apply);
    none.querySelector('button').addEventListener('click', () => { query.value = ''; buttons[0].click(); query.focus(); });
    find.hidden = false;
  }

  // What was done since the last look: an entry that is no longer on the list is named once, and only when the list itself
  // does not hide it behind something more pressing.
  const shops = $$('tr[data-shop]');
  if (shops.length) {
    const now = $$('[data-todo]').map(({ dataset: d, children }) => ({ key: d.todo, rank: Number(d.rank), done: d.done, name: children[1].querySelector('h3').textContent, own: !/-\d+$/.test(d.todo) }));
    let before = [];
    try { before = JSON.parse(sessionStorage.getItem('todos')) ?? []; sessionStorage.setItem('todos', JSON.stringify(now)); } catch { /* no storage, nothing to compare */ }
    const gone = (x) => {
      if (now.some((y) => y.key === x.key)) return false;
      if (x.own) return true;
      const [kind, id] = x.key.split('-'), row = shops.find((r) => r.dataset.shop === id);
      if (!row || 'paused' in row.dataset) return false;
      return kind === 'alerts' ? !('silent' in row.dataset) && 'told' in row.dataset : Number(row.dataset.rank) < (x.done.startsWith('has no') ? 1 : x.rank);
    };
    const was = before.find(gone);
    if (was) {
      const p = document.createElement('p');
      p.className = 'just'; p.setAttribute('role', 'status');
      p.innerHTML = '<span class="ptw"><span class="pt ok" aria-hidden="true"><i class="y"></i><i class="c" style="--at:1"></i></span></span><span><b>Done.</b> </span>';
      p.lastChild.append(was.own ? was.done + '.' : `${was.name} ${was.done}.`);
      let list = document.querySelector('.asks');
      if (!list) {
        list = Object.assign(document.createElement('section'), { className: 'rin asks' });
        document.querySelector('#shops').before(list);
      }
      list.prepend(p);
    }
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

  // One finding as a text to hand over. The server wrote it; older reports have none.
  for (const copy of $$('.ticket-tools')) {
    const status = copy.querySelector('[role=status]');
    const manual = copy.querySelector('textarea');
    const text = manual.value;
    copy.hidden = false;
    if (!text) { copy.querySelector('button').remove(); continue; }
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

  // The problems of a scan: a search, errors and warnings, and all of them open at once.
  const sift = document.querySelector('[data-sift]');
  if (sift) {
    const list = document.querySelector('.issues');
    const words = sift.querySelector('[data-sift-text]');
    const kinds = $$('[data-sift-sev]', sift);
    const all = sift.querySelector('[data-open-all]');
    const nothing = document.querySelector('.nothing');
    let before; // the card that was open when the search began
    const apply = () => {
      const q = words.value.trim().toLowerCase();
      const on = new Set(kinds.filter((c) => c.checked).map((c) => c.dataset.siftSev));
      before ??= findings.find((f) => f.open);
      findings.forEach((card) => {
        const head = (card.querySelector('summary').textContent + card.querySelector('.at').textContent).toLowerCase();
        let n = 0;
        $$('[data-case]', card).forEach((li) => {
          li.hidden = !on.has(li.dataset.case) || !!q && !head.includes(q) && !li.textContent.toLowerCase().includes(q);
          if (!li.hidden) n++;
        });
        $$('.cases ul', card).forEach((ul) => { const none = !ul.querySelector('li:not([hidden])'); ul.hidden = none; if (ul.previousElementSibling?.matches('.step-at')) ul.previousElementSibling.hidden = none; });
        $$('.cases .rf', card).forEach((d) => { d.hidden = !d.querySelector('li:not([hidden])'); if (q && !d.hidden) d.open = true; });
        card.hidden = !n;
        card.querySelector('[data-n]').textContent = n;
      });
      const left = findings.filter((f) => !f.hidden);
      nothing.hidden = left.length > 0;
      if (!list.classList.contains('flat') && !left.some((f) => f.open) && left.length) left[0].open = true;
      if (!q && kinds.every((c) => c.checked)) { if (before && !list.classList.contains('flat')) before.open = true; before = undefined; }
    };
    words.addEventListener('input', apply);
    kinds.forEach((c) => c.addEventListener('change', apply));
    if (findings.length < 2) all.remove();
    all.addEventListener('click', () => {
      const flat = list.classList.toggle('flat');
      all.textContent = flat ? 'One at a time' : 'Open all';
      all.setAttribute('aria-pressed', flat);
      const first = findings.find((f) => !f.hidden);
      findings.forEach((f) => { if (flat) { f.removeAttribute('name'); f.open = true; } else { f.open = f === first; } });
      if (!flat) findings.forEach((f) => { f.name = 'issue'; });
    });
    sift.hidden = false;
  }

  // The problems of a shop, or of all shops: a cause is opened from the board, sifted, and given to somebody.
  const pick = document.querySelector('[data-pick]');
  const forms = $$('form[data-give]');
  const chips = (root) => $$('label.chip', root);
  const count = (form) => {
    const all = chips(form), on = all.filter((c) => !c.hidden && c.control.checked).length;
    const words = form.querySelector('[data-ticked]');
    if (words) words.textContent = all.length === 1 && on ? 'this place' : on === all.length ? `all ${on} places` : `${on} ${on === 1 ? 'place' : 'places'}`;
    $$('[type=submit]:not([name])', form).forEach((b) => { b.disabled = !on; });
  };
  let everything = () => {};
  if (pick) {
    const whose = $$('[data-whose]', pick), boxes = $$('[name=focus]', pick), nothing = document.querySelector('.nothing');
    const sieve = (say = true) => {
      const who = whose.find((a) => a.ariaCurrent)?.dataset.whose ?? '';
      const person = who === 'me' ? pick.dataset.me : who && '0';
      const [errors, repeat] = boxes.map((b) => b.checked);
      const cards = forms.map((f) => f.closest('.rcard'));
      cards.forEach((card, i) => {
        const all = chips(forms[i]);
        all.forEach((c) => { c.hidden = !!person && c.dataset.who !== person; c.control.disabled = c.hidden; if (!c.hidden && c.wasHidden) c.control.checked = true; c.wasHidden = c.hidden; });
        $$('.same > li', forms[i]).forEach((li) => { li.hidden = chips(li).every((c) => c.hidden); });
        const n = all.filter((c) => !c.hidden).length;
        card.hidden = !n || errors && !('error' in card.dataset) || repeat && !('recurring' in card.dataset);
        card.querySelector('[data-n-of]').textContent = n || all.length;
        count(forms[i]);
      });
      // A shop, or the group of what is open, goes with the last of its causes.
      new Set(cards.map((c) => { let h = c; while (h && h.tagName !== 'H3') h = h.previousElementSibling; return h; })).forEach((h) => {
        let some = false;
        for (let c = h.nextElementSibling; c && c.tagName !== 'H3'; c = c.nextElementSibling) some ||= !c.hidden;
        h.hidden = !some;
      });
      const left = cards.filter((c) => !c.hidden);
      nothing.hidden = left.length > 0;
      if (left.length && !findings.some((f) => f.open && !f.hidden)) left[0].open = true;
      if (!say) return;
      pick.elements.who.value = who;
      const q = new URLSearchParams([...new FormData(pick)].filter(([, v]) => v)).toString();
      history.replaceState(null, '', location.pathname + (q && '?' + q));
    };
    const choose = (a) => { whose.forEach((x) => { x.ariaCurrent = x === a ? 'true' : null; }); };
    whose.forEach((a) => a.addEventListener('click', (e) => { if (e.ctrlKey || e.metaKey || e.shiftKey) return; e.preventDefault(); choose(a); sieve(); }));
    boxes.forEach((b) => b.addEventListener('change', () => sieve()));
    everything = () => { if (whose.length) choose(whose[0]); boxes.forEach((b) => { b.checked = false; }); sieve(); };
    document.querySelector('[data-pick-all]').addEventListener('click', (e) => { e.preventDefault(); everything(); pick.querySelector('a, input:not([type=hidden])').focus(); });
    chips(document).forEach((c) => { c.wasHidden = c.hidden; });
    sieve(false); // the boxes may be ticked from before when somebody comes back
  }
  const lanes = document.querySelector('.lanes-by');
  forms.forEach((form) => {
    form.addEventListener('change', (e) => { if (e.target.name === 'problem') count(form); });
    form.addEventListener('submit', (e) => {
      const note = form.elements.text;
      if (e.submitter?.matches('[data-note]') && !note.value.trim()) { e.preventDefault(); note.focus(); return; }
      // Where the squares are now: after the answer of the server they move from here.
      if (!lanes || e.submitter !== form.querySelector('.give [type=submit]')) return;
      const at = lanes.getBoundingClientRect(), from = {};
      chips(form).filter((c) => c.control.checked && !c.hidden).forEach((c) => {
        const r = lanes.querySelector(`[data-p="${c.control.value}"]`)?.getBoundingClientRect();
        if (r) from[c.control.value] = [r.left - at.left, r.top - at.top];
      });
      try { sessionStorage.setItem('given', JSON.stringify(from)); } catch { /* no storage: they are simply there */ }
    });
  });
  $$('a[data-card]').forEach((a) => a.addEventListener('click', (e) => {
    const card = document.getElementById(a.dataset.card);
    if (!card || e.ctrlKey || e.metaKey || e.shiftKey) return;
    e.preventDefault();
    if (card.hidden) everything();
    openCard(card, [...$$('.ptw:has(.pt)', a), ...$$('.ptw:has(.pt)', a.parentElement)][0]);
  }));
  let given = null;
  try { given = JSON.parse(sessionStorage.getItem('given')); sessionStorage.removeItem('given'); } catch { /* nothing was given */ }
  if (lanes && given && new URLSearchParams(location.search).get('done') === 'task') {
    const at = lanes.getBoundingClientRect(), slide = 'cubic-bezier(.5, 0, .1, 1)';
    const moved = $$('[data-p]', lanes).filter((x) => given[x.dataset.p]);
    lanes.classList.add('moved'); // they are printed already
    if (!calm.matches) {
      moved.forEach((x, i) => {
        const r = x.getBoundingClientRect(), [left, top] = given[x.dataset.p];
        x.animate([{ transform: `translate(${left - (r.left - at.left)}px, ${top - (r.top - at.top)}px)` }, { transform: 'none' }], { duration: 560, delay: 320 + Math.min(i, 24) * 45, easing: slide, fill: 'backwards' });
      });
      new Set(moved.map((x) => x.closest('.heap'))).forEach((h) => h.querySelector('.loop')?.animate([{ clipPath: 'inset(-6px 100% -6px -6px)' }, { clipPath: 'inset(-6px)' }], { duration: 400, delay: 800 + Math.min(moved.length, 24) * 45, easing: slide, fill: 'backwards' }));
    }
    // To the board and not to the card: the squares are on their way. The browser goes to the card once more when all is loaded.
    const up = () => document.querySelector('#board').scrollIntoView();
    up(); addEventListener('load', () => requestAnimationFrame(up), { once: true });
  }
  // Who is taken off the list folds away first.
  $$('form[data-take-off]').forEach((form) => form.addEventListener('submit', (e) => {
    const way = form.closest('.route');
    if (calm.matches || way.classList.contains('off-list')) return;
    e.preventDefault(); way.classList.add('off-list'); setTimeout(() => form.submit(), 340);
  }));

  // New check: a link to one of the four, such as /start#daily, chooses it.
  const four = document.querySelector('[data-checks]');
  if (four) {
    const pick = () => { const one = document.getElementById('check-' + location.hash.slice(1)); if (one && four.contains(one)) one.checked = true; };
    addEventListener('hashchange', pick);
    four.addEventListener('change', (e) => { if (e.target.name === 'check') history.replaceState(null, '', '#' + e.target.value); });
    pick();
  }

  // On a small screen the bar scrolls: show where you are.
  const stops = document.querySelector('#workspace-links'), here = stops?.querySelector('.on');
  if (here && stops.scrollWidth > stops.clientWidth) stops.scrollLeft = here.offsetLeft - (stops.clientWidth - here.offsetWidth) / 2;
  const sections = document.querySelector('.tabsbar'), at = sections?.querySelector('.on');
  if (at && sections.scrollWidth > sections.clientWidth) sections.scrollLeft += at.getBoundingClientRect().left - sections.getBoundingClientRect().left - (sections.clientWidth - at.offsetWidth) / 2;

  // The head of a report as it will look: the name while it is typed, and the logo that was chosen.
  const head = document.querySelector('.letterhead');
  if (head) {
    const name = document.querySelector('#brand-name');
    const logo = document.querySelector('#brand-logo');
    const plate = head.querySelector('[data-plate]');
    const shown = head.querySelector('[data-plate-name]');
    name.addEventListener('input', () => {
      const v = name.value.trim();
      shown.textContent = v || shown.dataset.none;
      if (!plate) return;
      plate.textContent = shown.textContent.split(/\s+/).slice(0, 2).map((w) => [...w][0] ?? '').join('').toUpperCase();
      plate.hidden = !!head.querySelector('img');
    });
    logo.addEventListener('change', () => {
      const file = logo.files[0];
      if (!file) return;
      const r = new FileReader();
      r.onload = () => {
        let img = head.querySelector('img');
        if (!img) { img = new Image(); img.alt = ''; head.prepend(img); }
        img.src = r.result;
        if (plate) plate.hidden = true;
      };
      r.readAsDataURL(file);
    });
  }

  // Delete confirmation: enable the button once the project name is typed.
  const confirmInput = document.querySelector('#confirm-name');
  const confirmBtn = document.querySelector('#confirm-delete');
  if (confirmInput && confirmBtn) {
    const check = () => { confirmBtn.disabled = confirmInput.value.trim() !== confirmInput.dataset.expect; };
    confirmInput.addEventListener('input', check);
    check();
  }
  // Making an account: says at once what is wrong with a field, and lets the ink of its film rise. The server has the last word.
  const door = document.querySelector('[data-door]');
  if (door) {
    const MIN = 10;
    const [email, site, password] = ['email', 'site', 'password'].map((id) => door.querySelector(`#${id}`));
    const wrong = {
      email: (v) => (/^[^\s@,]+@[^\s@,]+\.[^\s@,.]+$/.test(v.trim()) ? '' : 'Type one email address.'),
      site: (raw) => {
        const v = raw.trim();
        if (!v) return 'Type the address of a site, for example shop.example.com.';
        if (/^[^/:]*@[^/:]*$/.test(v)) return 'This is an email address. Type the address of the website, for example shop.example.com.';
        return /^([a-z]+:\/\/)?[^\s/?#]+\.[^\s/?#]+([/?#]\S*)?$/i.test(v) ? '' : `"${v.slice(0, 80)}" is not a web address. It should look like shop.example.com.`;
      },
      password: (v) => {
        if ([...v].length < MIN) return `Use at least ${MIN} characters. A few words in a row are fine.`;
        const mine = (email || door.elements.username).value.trim().toLowerCase();
        return v.toLowerCase() === mine || new Set(v).size === 1 ? 'That password is too easy to guess.' : '';
      },
    };
    const say = (input, text) => {
      const p = document.querySelector(`#${input.id}-err`), help = document.querySelector(`#${input.id}-help`);
      p.textContent = text; p.hidden = !text;
      if (text) input.setAttribute('aria-invalid', 'true'); else input.removeAttribute('aria-invalid');
      const ids = [help?.id, text && p.id].filter(Boolean).join(' ');
      if (ids) input.setAttribute('aria-describedby', ids); else input.removeAttribute('aria-describedby');
    };
    const shown = {
      email: (v) => v.trim(),
      site: (v) => v.trim().replace(/^[a-z]+:\/\//i, '').replace(/[/?#].*$/, ''),
      password: () => 'long enough',
    };
    const fields = [email, site, password].filter(Boolean);
    const waits = new Map(fields.map((f) => [f, { email: password ? 'to sign in with' : 'to send you the link', site: 'to check it first' }[f.id]]));
    const paint = (f) => {
      const film = document.querySelector(`.plate .${f.id}`), n = [...f.value].length;
      const ok = f.getAttribute('aria-invalid') !== 'true' && !wrong[f.id](f.value);
      film.classList.toggle('given', ok);
      film.style.setProperty('--level', ok ? 1 : f === password ? Math.min(1, n / MIN) : 0);
      film.querySelector('strong').textContent = ok ? shown[f.id](f.value) : f !== password ? waits.get(f) : n < MIN ? `${n} of ${MIN} characters` : 'too easy to guess';
    };
    door.noValidate = true; // the messages under the fields say more than those of the browser
    fields.forEach((f) => { paint(f); f.addEventListener('input', () => { say(f, ''); fields.forEach(paint); }); });
    door.addEventListener('submit', (e) => {
      const bad = fields.filter((f) => { const text = wrong[f.id](f.value); say(f, text); return text; });
      if (bad.length) { e.preventDefault(); bad[0].focus(); }
    });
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
