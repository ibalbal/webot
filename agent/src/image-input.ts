import { Worker } from "node:worker_threads";
import { extname } from "node:path";
import { AttachmentError, saveAttachmentPreview } from "./attachments.js";
import type { LocalAttachment } from "./types.js";

export interface ModelImage { bytes: Buffer; mime_type: "image/png"|"image/jpeg"|"image/gif"|"image/webp"; path: string; converted: boolean }

// MIME names and extensions are hints only. They never reject file receipt.
export function nativeImageMediaType(bytes:Buffer):ModelImage["mime_type"]|undefined {
  if(bytes.length>=8 && bytes.subarray(0,8).equals(Buffer.from([137,80,78,71,13,10,26,10])))return"image/png";
  if(bytes.length>=3 && bytes[0]===255 && bytes[1]===216 && bytes[2]===255)return"image/jpeg";
  if(bytes.length>=6 && ["GIF87a","GIF89a"].includes(bytes.toString("ascii",0,6)))return"image/gif";
  if(bytes.length>=12 && bytes.toString("ascii",0,4)==="RIFF" && bytes.toString("ascii",8,12)==="WEBP")return"image/webp";
  return undefined;
}

export function mightBeImage(file:LocalAttachment,bytes:Buffer):boolean {
  return Boolean(nativeImageMediaType(bytes) || file.kind==="image" || file.mime_type.toLowerCase().startsWith("image/") ||
    [".heic",".heif",".hif",".tiff",".tif",".avif",".bmp",".svg"].includes(extname(file.name).toLowerCase()) ||
    bytes.length>=12 && bytes.toString("ascii",4,8)==="ftyp" ||
    bytes.length>=4 && ["49492a00","4d4d002a","49492b00","4d4d002b"].includes(bytes.subarray(0,4).toString("hex")));
}

async function convertImage(bytes:Buffer,signal?:AbortSignal):Promise<Buffer|undefined> {
  signal?.throwIfAborted();
  return new Promise((resolve,reject)=>{
    const worker=new Worker(new URL("./image-worker.js",import.meta.url),{workerData:{bytes:new Uint8Array(bytes)},env:{},execArgv:[],resourceLimits:{maxOldGenerationSizeMb:384,maxYoungGenerationSizeMb:32,stackSizeMb:4}});
    let settled=false;
    const finish=(value?:Buffer,error?:Error)=>{
      if(settled)return;settled=true;clearTimeout(timer);signal?.removeEventListener("abort",abort);void worker.terminate();
      if(error)reject(error);else resolve(value);
    };
    const abort=()=>finish(undefined,new AttachmentError("图片处理已取消，原始附件仍保留。"));
    const timer=setTimeout(()=>finish(),45000);
    signal?.addEventListener("abort",abort,{once:true});
    worker.once("message",result=>finish(result?.ok && result.bytes?Buffer.from(result.bytes):undefined));
    worker.once("error",()=>finish());worker.once("exit",()=>finish());
    if(signal?.aborted)abort();
  });
}

export async function prepareModelImage(file:LocalAttachment,bytes:Buffer,signal?:AbortSignal):Promise<ModelImage|undefined> {
  const mime=nativeImageMediaType(bytes);
  // Ordinary WeChat JPEGs may have AES padding after EOI. Keep the original
  // payload and do not reject/re-encode it solely for trailing bytes or MIME.
  if(mime && bytes.length<=5*1024*1024)return{bytes,mime_type:mime,path:file.path,converted:false};
  if(!mightBeImage(file,bytes))return undefined;
  const converted=await convertImage(bytes,signal);
  if(!converted || !nativeImageMediaType(converted))return undefined;
  const path=await saveAttachmentPreview(file,converted);
  return{bytes:converted,mime_type:"image/jpeg",path,converted:true};
}
