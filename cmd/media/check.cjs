(async () => {
  const sharp = require('sharp');
  const canvas = require('@napi-rs/canvas');
  const pdf = await import('pdfjs-dist/legacy/build/pdf.mjs');
  if (typeof canvas.createCanvas !== 'function' || typeof pdf.getDocument !== 'function') throw new Error();
  await sharp({create:{width:1,height:1,channels:3,background:'white'}}).webp().toBuffer();
  process.stdout.write(JSON.stringify({node:process.version,sharp:sharp.versions.sharp,libvips:sharp.versions.vips,pdfjs:pdf.version,webp:true}));
})().catch(() => {process.exitCode = 1;});
