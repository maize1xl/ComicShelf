const sharp = require('sharp');
sharp.cache(false);
sharp.concurrency(1);
const [width, height, quality, size] = process.argv.slice(2).map(Number);
async function render() {
  if (!Number.isSafeInteger(size) || size < 1 || size > 96 * 1024 ** 2) throw Error();
  const input = Buffer.allocUnsafe(size);
  let offset = 0;
  for await (const chunk of process.stdin) {
    if (chunk.length > size - offset) throw Error();
    offset += chunk.copy(input, offset);
  }
  if (offset !== size) throw Error();
  const img = sharp(input, { limitInputPixels: 260000000, sequentialRead: true, pages: 1 });
  const meta = await img.metadata();
  if (!['jpeg','png','webp','gif','heif'].includes(meta.format)) throw Error();
  if (meta.format === 'heif' && meta.compression !== 'av1') throw Error();
  // Progressive JPEG needs coefficient buffers even with shrink-on-load.
  const pixels = meta.width * meta.height;
  const available = Math.min(require('node:os').freemem(), process.availableMemory?.() ?? 0);
  const required = pixels * (2 * meta.channels + 2) + 512 * 1024 ** 2;
  if (!Number.isSafeInteger(pixels) || pixels < 1 || pixels > 260000000 || Math.max(meta.width, meta.height) > 32768 || (pixels > 40000000 && (meta.format !== 'jpeg' || (meta.isProgressive && (meta.channels > 3 || available < required))))) {
    process.exitCode = 42;
    return;
  }
  const result = await img.rotate().resize({width, height, fit:'inside', withoutEnlargement:true, fastShrinkOnLoad:true})
    .flatten({background:'white'}).webp({quality, effort:3}).timeout({seconds:15}).toBuffer();
  if (result.length > 24 * 1024 ** 2) throw Error();
  process.stdout.write(result);
}
render().catch(() => { process.exitCode = 1; });
