const { createCanvas } = require("@napi-rs/canvas");
const sharp = require("sharp");
const { dirname, join, sep } = require("node:path");
const [width, height, quality, size, page] = process.argv.slice(2).map(Number);
async function run() {
  if (!Number.isSafeInteger(size) || size < 1 || size > 268435456)
    throw Error();
  const data = new Uint8Array(size);
  let n = 0;
  for await (const part of process.stdin) {
    data.set(part, n);
    n += part.length;
  }
  if (n !== size) throw Error();
  const pdf = await import("pdfjs-dist/legacy/build/pdf.mjs");
  const root = dirname(require.resolve("pdfjs-dist/package.json"));
  const doc = await pdf.getDocument({
    data,
    isEvalSupported: false,
    enableXfa: false,
    useSystemFonts: false,
    verbosity: 0,
    maxImageSize: 64000000,
    canvasMaxAreaInBytes: 128 << 20,
    cMapUrl: join(root, "cmaps").replaceAll(sep, "/") + "/",
    cMapPacked: true,
    standardFontDataUrl:
      join(root, "standard_fonts").replaceAll(sep, "/") + "/",
    wasmUrl: join(root, "wasm").replaceAll(sep, "/") + "/",
  }).promise;
  const p = await doc.getPage(page);
  const box = p.getViewport({ scale: 1 });
  const scale = Math.min(
    width / box.width,
    height / box.height,
    Math.sqrt(16000000 / (box.width * box.height)),
  );
  const viewport = p.getViewport({ scale });
  const canvas = createCanvas(
    Math.max(1, Math.floor(viewport.width)),
    Math.max(1, Math.floor(viewport.height)),
  );
  await p.render({ canvasContext: canvas.getContext("2d"), viewport }).promise;
  const result = await sharp(canvas.data(), {
    raw: { width: canvas.width, height: canvas.height, channels: 4 },
  })
    .webp({ quality })
    .toBuffer();
  await doc.destroy();
  process.stdout.write(result);
}
run().catch((e) => {
  console.error(e.name, e.message);
  process.exitCode = 1;
});
