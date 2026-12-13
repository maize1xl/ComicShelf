const { createWorker, PSM } = require('tesseract.js');
const sharp = require('sharp');
async function recognize() {
  const lang = process.argv[2];
  if (!['eng','jpn','jpn_vert','chi_sim','chi_tra'].includes(lang)) throw Error();
  const { langPath } = require('@tesseract.js-data/' + lang);
  const input = [];
  for await (const chunk of process.stdin) input.push(chunk);
  const image = await sharp(Buffer.concat(input), { limitInputPixels: 20000000 }).greyscale().normalize().png().toBuffer();
  const worker = await createWorker(lang, 1, { langPath, cacheMethod: 'none', gzip: true });
  try {
    await worker.setParameters({ tessedit_pageseg_mode: lang === 'jpn_vert' ? PSM.SINGLE_BLOCK_VERT_TEXT : PSM.SPARSE_TEXT });
    const {data} = await worker.recognize(image);
    // Preserve line breaks and Latin word boundaries, remove OCR gaps within CJK runs.
    const text = data.text.trim().replace(/(?<=[\p{Script=Han}\p{Script=Hiragana}\p{Script=Katakana}])[ \t　]+(?=[\p{Script=Han}\p{Script=Hiragana}\p{Script=Katakana}])/gu, '');
    process.stdout.write(text);
  } finally { await worker.terminate(); }
}
recognize().catch(() => process.exit(1));
