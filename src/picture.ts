/**
 * A picture of the page for a report, with personal data covered. Only the screenshot gets temporary styles.
 * What cannot be looked through (a frame that does not answer) is covered as a whole.
 */
import { writeFile } from 'node:fs/promises';
import type { BrowserContext, Frame, Page } from 'playwright';

interface Box { x: number; y: number; w: number; h: number }
/** One line of text or one filled-in field. Texts of the same `block` are read together: a name can be cut in two by a tag. */
interface Piece { text: string; block: number; boxes: Box[]; field?: boolean }

/** Runs in the page. */
function readPieces(): Piece[] {
  const out: Piece[] = [], blocks = new Map<Element, number>();
  const seen = (r: DOMRect) => r.width > 0 && r.height > 0 && r.bottom > 0 && r.right > 0 && r.top < innerHeight && r.left < innerWidth;
  const box = (r: DOMRect) => ({ x: r.left, y: r.top, w: r.width, h: r.height });
  const blockOf = (el: Element | null): number => {
    let e = el;
    while (e?.parentElement && /^inline/.test(getComputedStyle(e).display)) e = e.parentElement;
    if (!e) return -1;
    if (!blocks.has(e)) blocks.set(e, blocks.size);
    return blocks.get(e)!;
  };
  const walk = (root: Node) => {
    const it = document.createTreeWalker(root, NodeFilter.SHOW_ELEMENT | NodeFilter.SHOW_TEXT);
    for (let n = it.nextNode(); n; n = it.nextNode()) {
      if (n instanceof Text) {
        if (!n.data.trim() || /^(SCRIPT|STYLE|NOSCRIPT|TEMPLATE|TEXTAREA|OPTION)$/.test(n.parentElement?.tagName ?? '')) continue;
        const range = document.createRange();
        range.selectNodeContents(n);
        const boxes = [...range.getClientRects()].filter(seen).map(box);
        if (boxes.length) out.push({ text: n.data, block: blockOf(n.parentElement), boxes });
        continue;
      }
      const e = n as HTMLElement;
      if (e.shadowRoot) walk(e.shadowRoot);
      // Pixels have no text nodes we can inspect. Cover their boxes even if page CSS overrides the capture style.
      if (e.matches('canvas,img,video,svg,object,embed,iframe,frame,input[type=image]')) {
        const boxes = [...e.getClientRects()].filter(seen).map(box);
        if (boxes.length) out.push({ text: '', block: -1, field: true, boxes });
        continue;
      }
      if (e instanceof HTMLInputElement || e instanceof HTMLTextAreaElement || e instanceof HTMLSelectElement) {
        const text = e instanceof HTMLSelectElement ? e.selectedOptions[0]?.text ?? '' : e.value, r = e.getBoundingClientRect();
        if (!text || !seen(r) || /^(checkbox|radio|range|color|image|hidden)$/.test(e.type)) continue;
        const personal = /^(password|email|tel)$/.test(e.type) || /name|email|tel|address|postal|cc-|bday|username|password/.test(e.autocomplete ?? '');
        out.push({ text, block: -1, boxes: [box(r)], field: personal && !/^(submit|button|reset)$/.test(e.type) });
      }
    }
  };
  walk(document);
  return out;
}

async function privateBoxes(page: Page, isPrivate: (text: string) => boolean): Promise<Box[]> {
  const of = async (f: Frame): Promise<Box[]> => {
    let at: Box = { x: 0, y: 0, w: 0, h: 0 };
    if (f !== page.mainFrame()) {
      const b = await (await f.frameElement()).boundingBox();
      if (!b || !b.width || !b.height) return [];
      at = { x: b.x, y: b.y, w: b.width, h: b.height };
    }
    let pieces: Piece[];
    try {
      pieces = await Promise.race([f.evaluate(readPieces), new Promise<never>((_, no) => { setTimeout(() => no(new Error('no answer')), 5_000).unref(); })]);
    } catch (err) {
      if (f === page.mainFrame()) throw err;
      return [at];
    }
    const blocks = new Map<number, Piece[]>();
    for (const p of pieces) if (p.block >= 0) blocks.set(p.block, [...(blocks.get(p.block) ?? []), p]);
    const hit = new Set(pieces.filter((p) => p.field || isPrivate(p.text)));
    for (const b of blocks.values()) if (b.length > 1 && !b.some((p) => hit.has(p)) && isPrivate(b.map((p) => p.text).join('').replace(/\s+/g, ' '))) b.forEach((p) => hit.add(p));
    return [...hit].flatMap((p) => p.boxes.map((b) => ({ ...b, x: b.x + at.x, y: b.y + at.y })));
  };
  // A frame that is taken away meanwhile shows nothing.
  return (await Promise.all(page.frames().map((f) => of(f).catch((err) => { if (f === page.mainFrame() || !f.isDetached()) throw err; return [] as Box[]; })))).flat();
}

/** Paints over parts of a picture, in an empty page of its own. */
async function cover(context: BrowserContext, png: Buffer, boxes: Box[], width: number, jpeg: boolean): Promise<Buffer> {
  const own = await context.browser()!.newContext(), page = await own.newPage();
  try {
    const url = await page.evaluate(async ({ src, boxes, width, jpeg }) => {
      const img = new Image();
      img.src = src;
      await img.decode();
      const c = document.createElement('canvas'), k = img.width / width;
      [c.width, c.height] = [img.width, img.height];
      const x = c.getContext('2d')!;
      x.drawImage(img, 0, 0);
      x.fillStyle = '#8a8a8a';
      for (const b of boxes) x.fillRect(Math.floor((b.x - 2) * k), Math.floor((b.y - 2) * k), Math.ceil((b.w + 4) * k), Math.ceil((b.h + 4) * k));
      return jpeg ? c.toDataURL('image/jpeg', 0.45) : c.toDataURL('image/png');
    }, { src: `data:image/png;base64,${png.toString('base64')}`, boxes, width, jpeg });
    return Buffer.from(url.slice(url.indexOf(',') + 1), 'base64');
  } finally { await own.close(); }
}

/** False when no picture was made: rather none than one that may show personal data. */
export async function takePicture(page: Page, context: BrowserContext, file: string, isPrivate: (text: string) => boolean): Promise<boolean> {
  const jpeg = file.endsWith('.jpg');
  try {
    // Looked at before and after: the page may move while the picture is taken.
    const before = await privateBoxes(page, isPrivate);
    // Playwright also applies this temporary stylesheet in shadow roots and child frames.
    const picture = await page.screenshot({
      scale: jpeg ? 'css' : 'device',
      style: `
        canvas,img,video,svg,object,embed,iframe,frame,input[type=image] { opacity: 0 !important; }
        *, *::before, *::after { background-image: none !important; list-style-image: none !important; }
        *::before, *::after { visibility: hidden !important; }
      `,
    });
    const boxes = [...before, ...await privateBoxes(page, isPrivate)];
    const width = await page.evaluate(() => innerWidth);
    await writeFile(file, boxes.length || jpeg ? await cover(context, picture, boxes, width, jpeg) : picture);
    return true;
  } catch { return false; }
}
