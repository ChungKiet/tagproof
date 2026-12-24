// Builds the Chrome extension from dist/ (run `npm run build` first): the modules it imports are
// copied as they are, so the code in the store is the code in this repository.
//   build/extension/                    load it with "Load unpacked"
//   build/tagproof-extension-X.zip      upload it to the Chrome Web Store
import { cp, mkdir, readdir, readFile, rm, writeFile } from 'node:fs/promises';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import zlib from 'node:zlib';

const root = path.join(path.dirname(fileURLToPath(import.meta.url)), '..');
const out = path.join(root, 'build', 'extension');
await rm(out, { recursive: true, force: true });
await cp(path.join(root, 'extension'), out, { recursive: true, filter: (f) => !f.endsWith('.md') });

const todo = ['extension/background.js', 'extension/panel.js'];
const done = new Set();
while (todo.length) {
  const file = todo.pop();
  if (done.has(file)) continue;
  done.add(file);
  const code = (await readFile(path.join(root, 'dist', file), 'utf8')).replace(/^\/\/# sourceMappingURL=.*$/m, '');
  for (const [, spec] of code.matchAll(/^(?:import|export)[^'"]*?from ['"]([^'"]+)['"]/gm)) {
    if (!spec.startsWith('.')) throw new Error(`${file} imports ${spec}: the extension can only use modules without dependencies`);
    todo.push(path.posix.join(path.posix.dirname(file), spec));
  }
  await mkdir(path.dirname(path.join(out, 'js', file)), { recursive: true });
  await writeFile(path.join(out, 'js', file), code);
}

const manifest = JSON.parse(await readFile(path.join(out, 'manifest.json'), 'utf8'));
const files = (await readdir(out, { recursive: true, withFileTypes: true })).filter((f) => f.isFile())
  .map((f) => path.relative(out, path.join(f.parentPath ?? f.path, f.name)).split(path.sep).join('/')).sort();

// A plain zip; fixed dates make the same source give the same file.
const DATE = ((2026 - 1980) << 9) | (1 << 5) | 1;
const parts = [], central = [];
let offset = 0;
for (const name of files) {
  const data = await readFile(path.join(out, name));
  const packed = zlib.deflateRawSync(data, { level: 9 });
  const head = Buffer.alloc(26);
  head.writeUInt16LE(20, 0); head.writeUInt16LE(0x800, 2); head.writeUInt16LE(8, 4); head.writeUInt16LE(DATE, 8);
  head.writeUInt32LE(zlib.crc32(data), 10); head.writeUInt32LE(packed.length, 14); head.writeUInt32LE(data.length, 18); head.writeUInt16LE(Buffer.byteLength(name), 22);
  const local = Buffer.concat([Buffer.from('PK\x03\x04', 'latin1'), head, Buffer.from(name), packed]);
  const tail = Buffer.alloc(14);
  tail.writeUInt32LE(offset, 10);
  central.push(Buffer.concat([Buffer.from('PK\x01\x02\x14\x00', 'latin1'), head, tail, Buffer.from(name)]));
  parts.push(local);
  offset += local.length;
}
const dir = Buffer.concat(central);
const end = Buffer.alloc(18);
end.writeUInt16LE(files.length, 4); end.writeUInt16LE(files.length, 6); end.writeUInt32LE(dir.length, 8); end.writeUInt32LE(offset, 12);
const zip = path.join(root, 'build', `tagproof-extension-${manifest.version}.zip`);
await writeFile(zip, Buffer.concat([...parts, dir, Buffer.from('PK\x05\x06', 'latin1'), end]));
console.log(`build/extension (${files.length} files), ${path.relative(root, zip)}`);
