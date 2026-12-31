// The artwork is drawn in a 700 px square. Scale the entire diagram, labels included.
(() => {
  const art = document.querySelector('.demo-illustration');
  const stage = art.querySelector('[data-stage]');
  const fit = () => { stage.style.zoom = Math.min(1, art.clientWidth / 700); };
  fit();
  new ResizeObserver(fit).observe(art);

  const copy = document.getElementById('copy');
  const message = document.getElementById('message');
  copy.addEventListener('click', async () => {
    try {
      await navigator.clipboard.writeText(message.textContent);
      copy.textContent = 'Copied';
    } catch {
      const range = document.createRange();
      range.selectNodeContents(message);
      const selection = window.getSelection();
      selection.removeAllRanges();
      selection.addRange(range);
      copy.textContent = 'Copy the selected text';
    }
  });
  window.addEventListener('hashchange', () => {
    if (location.hash === '#live') document.getElementById('live').focus();
    else copy.textContent = 'Copy message';
  });
})();
