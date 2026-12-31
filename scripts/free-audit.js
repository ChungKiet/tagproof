// The sample walkthrough stays available even if the separate audit service stops.
(() => {
  const button = document.getElementById('free-audit');
  const status = document.getElementById('free-availability');
  const offline = status.textContent;
  const origin = button.dataset.origin;
  let current;
  async function check(open) {
    current?.abort();
    const controller = new AbortController();
    current = controller;
    const timeout = setTimeout(() => controller.abort(), 4000);
    let ready = false;
    try {
      const response = await fetch(origin + '/audit/status', {
        cache: 'no-store', credentials: 'omit', redirect: 'error',
        referrerPolicy: 'no-referrer', signal: controller.signal,
      });
      ready = response.ok && (await response.json()).freeAudit === true;
    } catch {
      // A timeout, offline backend or invalid response keeps the button disabled.
    } finally {
      clearTimeout(timeout);
    }
    if (current !== controller) return;
    button.disabled = !ready;
    status.textContent = ready
      ? 'Free audits are available for approved sites. Request access in Upwork Messages.'
      : offline;
    if (open && ready) location.assign(origin + '/audit');
  }
  button.addEventListener('click', () => check(true));
  window.addEventListener('pageshow', () => check(false));
  setInterval(() => { if (!document.hidden) check(false); }, 30000);
})();
