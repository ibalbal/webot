import { parentPort, workerData } from "node:worker_threads";
import { createRequire } from "node:module";
import sharp from "sharp";

const require = createRequire(import.meta.url);
const limitPixels = 80_000_000;

async function normalize(): Promise<Buffer> {
  let input = Buffer.from(workerData.bytes as Uint8Array);
  // Keep SVG as ordinary text/file data; do not resolve its external resources
  // or execute any embedded content while making a model preview.
  if (/<svg[\s>]/i.test(input.toString("utf8"))) throw new Error("SVG is kept as source data");
  const heifBrands = /^(?:heic|heix|hevc|hevx|mif1|msf1)$/;
  if (input.length >= 12 && input.toString("ascii",4,8)==="ftyp" && heifBrands.test(input.toString("ascii",8,12))) {
    // heic-convert ships its own JS/WASM decoder, so HEIC works on Linux too
    // without depending on a system libvips compiled with HEVC support.
    const convert = require("heic-convert") as (options: {buffer:Buffer;format:"JPEG";quality:number}) => Promise<ArrayBuffer>;
    const decode = createRequire(require.resolve("heic-convert"))("heic-decode") as {all(options:{buffer:Buffer}):Promise<Array<{width:number;height:number}>&{dispose():void}>};
    const images=await decode.all({buffer:input});
    try {
      if(!images.length || images[0].width<=0 || images[0].height<=0 || images[0].width*images[0].height>limitPixels)throw new Error("image resource limit");
    }finally{images.dispose();}
    input=Buffer.from(await convert({buffer:input,format:"JPEG",quality:0.92}));
  }
  const image=sharp(input,{limitInputPixels:limitPixels,failOn:"none",pages:1});
  const metadata=await image.metadata();
  if(!metadata.width || !metadata.height)throw new Error("image cannot be decoded");
  // JPEG removes metadata and normalizes HEIF/TIFF/large images. A 2560px
  // long edge preserves useful visual detail while keeping API payloads small.
  for(const [size,quality] of [[2560,86],[1920,78],[1440,68],[1024,58]]){
    const bytes=await sharp(input,{limitInputPixels:limitPixels,failOn:"none",pages:1}).rotate().resize({width:size,height:size,fit:"inside",withoutEnlargement:true}).flatten({background:"#ffffff"}).jpeg({quality,mozjpeg:false}).toBuffer();
    if(bytes.length<=5*1024*1024)return bytes;
  }
  throw new Error("image remains too large");
}

void normalize().then(bytes=>parentPort?.postMessage({ok:true,bytes:new Uint8Array(bytes)}),()=>parentPort?.postMessage({ok:false}));
