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
        if (ring) el.append(ring);
        const word = el.parentElement.querySelector('.wd'), said = then[i].parentElement.querySelector('.wd');
        word.className = said.className; word.textContent = said.textContent;
      });
      const sheet = board.querySelector('[data-sheet]');
      sheet.classList.remove('print');
      sheet.classList.add('turned');
    };
    const name = document.querySelector('[data-run-name]');
    const show = (run) => {
      const tpl = document.getElementById(run.dataset.run);
      if (!tpl) return;
      turn(tpl.content.firstElementChild.cloneNode(true));
      runs.forEach((x) => { if (x === run) x.setAttribute('aria-current', 'true'); else x.removeAttribute('aria-current'); });
      const words = [run.querySelector('b'), run.querySelector('b + span'), run.querySelector('.dep')].map((x) => x.textContent.trim()).filter(Boolean);
      name.textContent = 'The check of ' + words.join(', ') + '. ';
      name.append(Object.assign(document.createElement('a'), { href: run.href, className: 'open-run', textContent: 'Open it' }));
      const strip = run.parentElement; // moves only the row, never the page
      if (run.offsetLeft < strip.scrollLeft || run.offsetLeft + run.offsetWidth > strip.scrollLeft + strip.clientWidth) strip.scrollLeft = run.offsetLeft - 20;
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
        const step = (i) => { show(runs[i]); timer = i + 1 < runs.length ? setTimeout(step, 1400, i + 1) : setTimeout(stop, 600); };
        step(0);
      });
    }
    const strip = runs[0].parentElement;
    strip.scrollLeft = strip.scrollWidth;
  }

  // A square leads to its finding and flies there, and the open finding is marked on the sheet. So do the parts of the score.
  const findings = $$('.issues .rcard');
  if (findings.length) {
    const mark = () => $$('[data-find]').forEach((a) => { a.classList.toggle('hit', !!document.getElementById(a.dataset.find)?.open); });
    const open = (card, square) => {
      const from = square?.getBoundingClientRect();
      card.open = true;
      document.querySelector('#findings').scrollIntoView();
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
      f.querySelector('summary').addEventListener('click', (e) => { if (f.open && matchMedia('(min-width: 761px)').matches) e.preventDefault(); });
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

  const projects = document.querySelector('.project-filters');
  if (projects) {
    const rows = $$('.project-list tbody tr');
    const query = projects.querySelector('input');
    const seg = $$('.seg button', projects);
    const none = document.querySelector('.none-left');
    let need = '';
    const apply = () => {
      const q = query.value.trim().toLowerCase();
      let count = 0;
      for (const row of rows) {
        row.hidden = (need && !row.dataset.needs) || !row.cells[0].textContent.toLowerCase().includes(q);
        if (!row.hidden) count++;
      }
      projects.querySelector('output').textContent = count + ' of ' + rows.length + ' shops shown';
      none.hidden = count > 0;
    };
    const pick = (b) => { need = b.dataset.need; seg.forEach((x) => x.setAttribute('aria-pressed', String(x === b))); apply(); };
    seg.forEach((b) => b.addEventListener('click', () => pick(b)));
    query.addEventListener('input', apply);
    none.querySelector('button').addEventListener('click', () => { query.value = ''; pick(seg[0]); query.focus(); });
    projects.hidden = false;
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
