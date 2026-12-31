"""Export only the public sample pages of a fresh TagProof server. Requires beautifulsoup4."""
import argparse
import http.client
import os
from pathlib import Path
import secrets
import socket
import subprocess
import tempfile
import time
import zipfile
from urllib.parse import urlsplit

from bs4 import BeautifulSoup

repo = Path(__file__).resolve().parents[1]
assets = repo / 'server/internal/api/web/static'
routes = ['/audit', '/demo', '/demo/report', '/demo/monitoring', '/demo/orders',
          '/demo/scan-report', '/demo/orders-report', '/audit/example']


def snapshots(binary):
    env = {k: v for k, v in os.environ.items() if not k.upper().startswith('TAGPROOF_')}
    env['TAGPROOF_API_TOKEN'] = secrets.token_hex(32)
    env['TAGPROOF_PUBLIC_AUDIT'] = '1'  # Read the original interactive illustration on loopback.
    with socket.socket() as sock:
        sock.bind(('127.0.0.1', 0))
        port = sock.getsockname()[1]
    with tempfile.TemporaryDirectory() as data:
        process = subprocess.Popen([binary, '-addr', f'127.0.0.1:{port}', '-data', data,
                                    '-cli', str(repo / 'dist/cli.js')], env=env)
        try:
            for path in routes:
                for attempt in range(30):
                    if process.poll() is not None:
                        raise RuntimeError('Demo server exited')
                    conn = http.client.HTTPConnection('127.0.0.1', port, timeout=5)
                    try:
                        conn.request('GET', path)
                        response = conn.getresponse()
                        if response.status != 200:
                            raise RuntimeError(f'{path} returned {response.status}')
                        yield path, response.read().decode()
                        break
                    except ConnectionRefusedError:
                        if attempt == 29:
                            raise
                        time.sleep(.2)
                    finally:
                        conn.close()
        finally:
            process.terminate()
            process.wait()


# The live Go templates read the theme cookie, static Pages has no server to do that.
theme = """
(function () {
  function restore() {
    const match = document.cookie.match(/(?:^|; *)tagproof_theme=(light|dark|system)(?:;|$)/);
    const current = match ? match[1] : 'system';
    document.documentElement.dataset.theme = current;
    const next = {system: 'light', light: 'dark', dark: 'system'}[current];
    for (const form of document.querySelectorAll('.theme-form')) {
      form.elements.theme.value = next;
      const b = form.querySelector('.theme-btn');
      b.title = 'Theme: ' + current + '. Switch to ' + next;
      b.setAttribute('aria-label', b.title);
    }
  }
  restore();
  window.addEventListener('pageshow', restore);
  document.addEventListener('DOMContentLoaded', restore);
})();
"""
parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument('server', type=Path)
parser.add_argument('output', type=Path)
parser.add_argument('--audit-origin', default='', help='HTTPS origin of the approved-sites audit server')
args = parser.parse_args()
origin = args.audit_origin.rstrip('/')
if origin:
    parsed = urlsplit(origin)
    if (parsed.scheme != 'https' or not parsed.hostname or parsed.username is not None
            or parsed.path or parsed.query or parsed.fragment or any(c in origin for c in " \\<>")):
        parser.error('--audit-origin must be an HTTPS origin without a path or credentials')

pages = dict(snapshots(args.server.resolve()))
# Keep the visitor artwork and typography. Never export the audit endpoint or its form.
landing = BeautifulSoup(pages.pop('/audit'), 'html.parser').select_one('section.land')
if not landing or len(landing.select('[data-film]')) != 4 or not landing.select_one('#pull'):
    raise ValueError('Missing audit illustration. Rebuild the TagProof server.')

files = {'static/theme.js': theme.encode()}
for name in ['app.css','sheet.css','workspace.css','motion.css','app.js',*[f'fonts/{p.name}' for p in (assets/'fonts').iterdir() if p.is_file()]]:
    files['static/'+name]=(assets/name).read_bytes()
files['LICENSE.txt']=(repo/'LICENSE').read_bytes()
files['_headers']=b'/*\n  X-Content-Type-Options: nosniff\n  Referrer-Policy: no-referrer\n  X-Frame-Options: DENY\n'
for path,html in pages.items():
    s = BeautifulSoup(html, 'html.parser')
    s.head.insert(1, s.new_tag('script', src='/static/theme.js'))
    for a in s.select('a[href="/login"],footer.pub-f a[href="/privacy"],footer.pub-f span:first-child'):
        a.decompose()
    for a in s.select('a[href^="https://github.com/"],a[href="/audit"]'):
        a['href']='/#live'
        if 'btn' in a.get('class', []):
            a['rel'] = 'noopener'
        a.string='Request Live Demo'
    if s.select_one('.demo-own'):
        s.select_one('.demo-own .panel-b div').clear()
        s.select_one('.demo-own .panel-b div').string='Want to see a live check? Ask for a walkthrough in Upwork Messages.'
    if s.select_one('.theme-form'):
        s.select_one('.theme-form')['action']='#'
        s.select_one('.theme-form')['method']='get'
    if path=='/demo':
        s.title.string='TagProof | Ecommerce tracking QA'
        style = s.new_tag('style')
        style.string = (repo / 'scripts/demo-home.css').read_text(encoding='utf8')
        s.head.append(style)
        sample = s.new_tag('a', href='/demo/report')
        sample.string = 'Sample report'
        s.select_one('.pub-r').insert(0, sample)
        s.select_one('.lede').decompose()
        s.select_one('a.btn-ink').parent.decompose()
        landing.select_one('.lede').string = (
            'A shopper clicks Add to cart. Meta and TikTok see it. GA4 misses it. '
            'See how TagProof finds the gap and shows your developer what to fix.'
        )
        landing.select_one('[data-stage]').parent['class'] = 'demo-illustration'
        for shape in landing.select('[data-film] svg [style]'):
            shape['style'] = shape['style'].replace('#fff', 'var(--paper)').replace('#000', 'var(--ink)')
        landing.select_one('.pull-l label').string = 'Drag to compare what each tool recorded.'
        landing.select_one('.audit-entry').replace_with(BeautifulSoup("""
<div>
  <div class="demo-actions">
    <a class="btn btn-ink" href="/demo/report">Try Interactive Demo</a>
    <a class="btn" href="#live" aria-controls="live">Request Live Demo</a>
  </div>
  <p class="demo-note">Explore a sample shop. No sign-in required.</p>
</div>
<section id="live" aria-labelledby="walkthrough" tabindex="-1">
  <h2 id="walkthrough">Request a live walkthrough</h2>
  <p>Copy this message and send it in our Upwork conversation. We can explore the sample shop or a storefront you have permission to test.</p>
  <blockquote id="message">Hi, I tried the TagProof demo. Could we schedule a 15-minute walkthrough on Upwork?</blockquote>
  <div class="demo-actions">
    <button type="button" class="btn btn-ink" id="copy" aria-live="polite">Copy message</button>
    <a class="btn" href="#">Close</a>
  </div>
</section>""", 'html.parser'))
        s.h1.replace_with(landing)
        cards = s.select_one('.demo-cards')
        explore = cards.wrap(s.new_tag('section', attrs={'class': 'demo-explore'}))
        heading = s.new_tag('h2')
        heading.string = 'Inside the sample shop'
        explore.insert(0, heading)
        for item, (name, text) in zip(cards.select('li'), [
            ('Tracking report', 'See which events went missing and copy a fix for your developer.'),
            ('Daily monitoring', 'Trace a drop in tracking to a change in Google Tag Manager.'),
            ('Order comparison', 'Match 9,000 sample orders against the purchases GA4 and Meta recorded.'),
        ], strict=True):
            item.b.string = name
            item.span.string = text
        s.main.select_one('p.muted').string = (
            'TagProof scanned a test shop with deliberately introduced errors. '
            'The monitoring dates, orders and purchase records are simulated.'
        )
        script = s.new_tag('script')
        script.string = (repo / 'scripts/demo-home.js').read_text(encoding='utf8')
        s.body.append(script)
        if origin:
            live = s.select_one('a[href="#live"].btn')
            free = s.new_tag('button', type='button', id='free-audit', disabled='', **{'class':'btn', 'data-origin':origin, 'aria-describedby':'free-availability'})
            free.string = 'Try Free Website Audit'
            live.insert_after(free)
            status = s.new_tag('p', id='free-availability', role='status', **{'class':'small'})
            status.string = 'Free audits are offline. You can still explore the sample or request a live demo.'
            live.parent.insert_after(status)
            s.body.append(s.new_tag('script', src='/static/free-audit.js'))
    for a in s.select('a[href]'):
        if a['href']=='/demo': a['href']='/'
    files[path[1:]+'.html']=str(s).encode()
files['index.html']=files['demo.html']
if origin:
    files['static/free-audit.js'] = (repo / 'scripts/free-audit.js').read_bytes()
files['404.html']=b'<!doctype html><title>TagProof</title><a href="/">Return to the TagProof demo</a>'
for name,content in files.items():
    if name.endswith('.html'):
        s=BeautifulSoup(content,'html.parser')
        for el in s.select('[href],[src]'):
            link=el.get('href',el.get('src')).split('#')[0]
            if not link or link.startswith('data:') or link=='/':continue
            if link[1:] not in files and link[1:]+'.html' not in files:
                raise ValueError(f'Unresolved link in {name}')
with zipfile.ZipFile(args.output,'w',zipfile.ZIP_DEFLATED) as z:
    for name,data in files.items():z.writestr(name,data)
print(len(files), 'files, all links resolved')
