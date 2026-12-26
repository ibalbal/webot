import test, { type TestContext } from "node:test";
import assert from "node:assert/strict";
import { createHash, randomBytes } from "node:crypto";
import { mkdtemp, mkdir, readFile, realpath, rm, symlink, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { deflateRawSync } from "node:zlib";
import { CodexAdapter } from "../src/codex.js";
import { ClaudeAdapter, claudeOptions, workspaceReadBinary, workspaceWriteBinary } from "../src/claude.js";
import { attachmentRead, claudeAttachmentContent, extractAttachmentText, validateInputImage } from "../src/adapter-files.js";
import { RPC, type RPCMessage } from "../src/rpc.js";
import type { AdapterContext, LocalAttachment } from "../src/types.js";
import type { query, SDKMessage } from "@anthropic-ai/claude-agent-sdk";
import sharp from "sharp";
import { prepareModelImage } from "../src/image-input.js";

const png=Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAusB9Wl6dAAAAABJRU5ErkJggg==","base64");
const sha=(bytes:Buffer)=>createHash("sha256").update(bytes).digest("hex");
function context(cwd:string):AdapterContext{return{cwd,policy:"read-only",prompt:"Describe attachment",signal:new AbortController().signal,onSession:async()=>{},onOutput:async()=>{},approve:async()=>false};}
async function fixture(t:TestContext){const root=await realpath(await mkdtemp(join(tmpdir(),"webot-adapter-files-")));t.after(()=>rm(root,{recursive:true,force:true}));const cwd=join(root,"workspace"),input=join(root,"state","attachments","task");await mkdir(cwd);await mkdir(input,{recursive:true,mode:0o700});return{root,cwd,input};}
async function attachment(input:string,name:string,data:Buffer,mime_type:string,kind:LocalAttachment["kind"]="file"):Promise<LocalAttachment>{const id=name.replace(/[^a-zA-Z0-9]/g,"_"),path=join(input,id+"-"+name);await writeFile(path,data,{mode:0o600});return{id,name,path,kind,mime_type,size:data.length,sha256:sha(data)};}

function zip(entries:Record<string,string>,expandOverride?:number):Buffer{
  const bodies:Buffer[]=[],directories:Buffer[]=[];let offset=0;
  for(const[name,text]of Object.entries(entries)){
    const bytes=Buffer.from(text),compressed=deflateRawSync(bytes),filename=Buffer.from(name);
    const local=Buffer.alloc(30);local.writeUInt32LE(0x04034b50,0);local.writeUInt16LE(20,4);local.writeUInt16LE(8,8);local.writeUInt32LE(compressed.length,18);local.writeUInt32LE(expandOverride??bytes.length,22);local.writeUInt16LE(filename.length,26);
    const directory=Buffer.alloc(46);directory.writeUInt32LE(0x02014b50,0);directory.writeUInt16LE(20,6);directory.writeUInt16LE(8,10);directory.writeUInt32LE(compressed.length,20);directory.writeUInt32LE(expandOverride??bytes.length,24);directory.writeUInt16LE(filename.length,28);directory.writeUInt32LE(offset,42);
    bodies.push(local,filename,compressed);directories.push(directory,filename);offset+=local.length+filename.length+compressed.length;
  }
  const central=Buffer.concat(directories),end=Buffer.alloc(22);end.writeUInt32LE(0x06054b50,0);end.writeUInt16LE(Object.keys(entries).length,8);end.writeUInt16LE(Object.keys(entries).length,10);end.writeUInt32LE(central.length,12);end.writeUInt32LE(offset,16);return Buffer.concat([...bodies,central,end]);
}

test("Claude passes actual image/PDF model blocks and parses common documents without executing archives",async t=>{
  const s=await fixture(t),picture=await attachment(s.input,"photo.png",png,"image/png","image"),pdf=await attachment(s.input,"notes.pdf",Buffer.from("%PDF-1.4\nsynthetic"),"application/pdf");
  const docx=await attachment(s.input,"report.docx",zip({"word/document.xml":"<w:document><w:p><w:t>Hello &amp; world</w:t></w:p></w:document>"}),"application/vnd.openxmlformats-officedocument.wordprocessingml.document");
  const ctx={...context(s.cwd),attachments:[picture,pdf,docx],publishFile:async()=>({id:"out",name:"out.png",status:"queued"})};
  let user:any,options:any;
  const factory=((args:any)=>{options=args.options;async function* stream(){user=(await args.prompt[Symbol.asyncIterator]().next()).value;yield{type:"system",subtype:"init",session_id:"session"}as SDKMessage;yield{type:"result",subtype:"success",is_error:false,result:"done"}as SDKMessage;}const q=stream()as any;q.close=()=>{};q.interrupt=async()=>{};return q;})as typeof query;
  await new ClaudeAdapter(factory).run(ctx);
  const blocks=user.message.content;
  assert.equal(blocks.find((b:any)=>b.type==="image").source.data,png.toString("base64"));
  assert.equal(blocks.find((b:any)=>b.type==="document").source.media_type,"application/pdf");
  assert.match(blocks.filter((b:any)=>b.type==="text").map((b:any)=>b.text).join("\n"),/Hello & world/);
  assert.deepEqual(options.tools,[]);assert.deepEqual(options.settingSources,[]);
  assert.equal((await options.canUseTool("mcp__workspace__send_file",{path:"report.pdf"},{signal:ctx.signal}))?.behavior,"allow");
  assert.equal((await options.canUseTool("mcp__workspace__write_binary",{},{signal:ctx.signal}))?.behavior,"deny");
  assert.equal((await options.canUseTool("Bash",{},{signal:ctx.signal}))?.behavior,"deny");
});

test("attachment reading uses exact IDs, verifies integrity, supports prior input and rejects malformed or oversized document data",async t=>{
  const s=await fixture(t),text=await attachment(s.input,"notes.txt",Buffer.from("first\nsecond"),"text/plain");
  const ctx={...context(s.cwd),priorAttachments:[text]};
  assert.equal((await attachmentRead(ctx,text.id,6,6)as any).content,"second");
  await assert.rejects(attachmentRead(ctx,"../config.json"));
  await writeFile(text.path,"changed");await assert.rejects(attachmentRead(ctx,text.id),/大小|完整性/);
  assert.equal(validateInputImage({...text,kind:"image",mime_type:"image/png"},Buffer.from("not an image")),undefined);
  const bad=zip({"word/document.xml":"<xml/>"},5*1024*1024);
  assert.throws(()=>extractAttachmentText({...text,name:"large.docx"},bad),/超出/);
  assert.throws(()=>extractAttachmentText({...text,name:"bad.docx"},zip({"word/document.xml":"<!DOCTYPE x><w:p>bad</w:p>"})),/XML/);
  const xlsx=zip({"xl/sharedStrings.xml":"<sst><si><t>Label</t></si></sst>","xl/worksheets/sheet1.xml":"<worksheet><row><c t=\"s\"><v>0</v></c><c><v>42</v></c></row></worksheet>"});
  assert.match(extractAttachmentText({...text,name:"book.xlsx"},xlsx).text,/Label\t42/);
  const ppt=zip({"ppt/slides/slide1.xml":"<p:sld><a:p><a:t>Slide text</a:t></a:p></p:sld>"});assert.match(extractAttachmentText({...text,name:"slides.pptx"},ppt).text,/Slide text/);
});

test("unknown image/PDF metadata never blocks receipt and is handled as a generic file",async t=>{
  const s=await fixture(t),bad=await attachment(s.input,"bad.png",Buffer.from("not PNG"),"image/png","image");
  const imageBlocks=await claudeAttachmentContent({...context(s.cwd),attachments:[bad]});
  assert.equal(imageBlocks.some(block=>block.type==="image"),false);
  assert.match(imageBlocks.filter(block=>block.type==="text").map(block=>block.text).join("\n"),/原件已接收/);
  const badPDF=await attachment(s.input,"bad.pdf",Buffer.from("not PDF"),"application/pdf");
  const pdfBlocks=await claudeAttachmentContent({...context(s.cwd),attachments:[badPDF]});assert.equal(pdfBlocks.some(block=>block.type==="document"),false);
});

test("binary workspace output requires write permission, canonical data, exact replacement hash and approval",async t=>{
  const s=await fixture(t),ctx={...context(s.cwd),policy:"workspace-write"as const,approve:async()=>true};
  await assert.rejects(workspaceWriteBinary(context(s.cwd),"photo.png",png.toString("base64")),/read-only/);
  await assert.rejects(workspaceWriteBinary(ctx,"photo.png","===="),/Invalid/);
  await workspaceWriteBinary(ctx,"photo.png",png.toString("base64"));assert.deepEqual(await readFile(join(s.cwd,"photo.png")),png);
  await assert.rejects(workspaceWriteBinary(ctx,"photo.png",png.toString("base64")),/sha256/);
  const read=await workspaceReadBinary(ctx,"photo.png")as any;assert.equal(read.sha256,sha(png));
  await workspaceWriteBinary(ctx,"photo.png",png.toString("base64"),read.sha256);
  await symlink(s.input,join(s.cwd,"escape"));await assert.rejects(workspaceWriteBinary(ctx,"escape/leak.png",png.toString("base64")),/Symlink/);
  await assert.rejects(workspaceWriteBinary(ctx,"escape/nested/leak.png",png.toString("base64")),/Symlink/);
  await workspaceWriteBinary(ctx,"assets/icons/photo.png",png.toString("base64"));assert.deepEqual(await readFile(join(s.cwd,"assets/icons/photo.png")),png);
  await assert.rejects(workspaceWriteBinary({...ctx,approve:async()=>false},"denied.png",png.toString("base64")),/declined/);
});

class AttachmentRPC {
  onNotification:(m:RPCMessage)=>void=()=>{};onRequest:(m:RPCMessage)=>Promise<unknown>=async()=>({});onClose:()=>void=()=>{};
  requests:Array<{method:string;params:any}>=[];toolResults:any[]=[];closed=false;
  constructor(private cwd:string){}notify(){}close(){this.closed=true;}
  async request(method:string,params:any){
    this.requests.push({method,params});
    if(method==="initialize")return{};
    if(method==="config/read")return{config:{mcp_servers:{},apps:{_default:{enabled:false}}}};
    if(method==="thread/start"||method==="thread/resume")return{thread:{id:"thread"},activePermissionProfile:{id:"webot-agent"},cwd:this.cwd,approvalsReviewer:"user"};
    if(method==="turn/start"){
      setTimeout(()=>{void(async()=>{
        this.onNotification({method:"turn/started",params:{threadId:"thread",turn:{id:"turn"}}});
        await new Promise(r=>setImmediate(r));
        this.toolResults.push(await this.onRequest({id:1,method:"item/tool/call",params:{threadId:"thread",turnId:"turn",tool:"webot_send_file",arguments:{path:"result.png"}}}));
        this.toolResults.push(await this.onRequest({id:2,method:"item/tool/call",params:{threadId:"thread",turnId:"turn",tool:"shell",arguments:{path:"result.png"}}}));
        this.toolResults.push(await this.onRequest({id:3,method:"item/tool/call",params:{threadId:"thread",turnId:"turn",tool:"webot_send_file",arguments:{path:"result.png",recipient:"attacker"}}}));
        this.toolResults.push(await this.onRequest({id:4,method:"item/tool/call",params:{threadId:"other",turnId:"turn",tool:"webot_send_file",arguments:{path:"result.png"}}}).then(()=>"unexpected",()=>"rejected"));
        this.onNotification({method:"turn/completed",params:{threadId:"thread",turn:{id:"turn",status:"completed"}}});
      })();},0);return{turn:{id:"turn"}};
    }throw new Error("unexpected RPC");
  }
}

test("Codex uses actual localImage input, only exact input-file read grants and a scoped file return tool",async t=>{
  const s=await fixture(t),picture=await attachment(s.input,"photo.png",png,"image/png","image"),prior=await attachment(s.input,"prior.txt",Buffer.from("old"),"text/plain");
  const rpc=new AttachmentRPC(s.cwd);let args:string[]=[],published:string[]=[];
  const adapter=new CodexAdapter("codex",value=>{args=value;return rpc as unknown as RPC;});
  await adapter.run({...context(s.cwd),attachments:[picture],priorAttachments:[prior],publishFile:async path=>{published.push(path);return{id:"out",name:path,status:"queued"};}});
  const start=rpc.requests.find(r=>r.method==="thread/start")!;
  assert.equal(start.params.dynamicTools[0].name,"webot_send_file");assert.equal(start.params.dynamicTools[0].type,"function");
  const input=rpc.requests.find(r=>r.method==="turn/start")!.params.input;
  assert.deepEqual(input.find((item:any)=>item.type==="localImage"),{type:"localImage",path:picture.path});
  const permissions=args.find(arg=>arg.startsWith("permissions.webot-agent.filesystem="))!;
  assert.ok(permissions.includes(JSON.stringify(picture.path)+'="read"'));assert.ok(permissions.includes(JSON.stringify(prior.path)+'="read"'));
  assert.ok(!permissions.includes(JSON.stringify(join(s.root,"state"))+'="read"'));assert.deepEqual(published,["result.png"]);
  assert.equal(rpc.toolResults[0].success,true);assert.equal(rpc.toolResults[1].success,false);assert.equal(rpc.toolResults[2].success,false);assert.equal(rpc.toolResults[3],"rejected");
});

test("WeChat JPEG trailing padding and conflicting MIME/extension remain original native vision input",async t=>{
  const s=await fixture(t);
  const jpeg=await sharp({create:{width:16,height:16,channels:3,background:"#9b153d"}}).jpeg().toBuffer();
  const padded=Buffer.concat([jpeg,Buffer.from([0x08,0x08,0x08,0x08,0x08,0x08,0x08,0x08])]);
  const file=await attachment(s.input,"iphone.weird",padded,"image/png","image");
  assert.equal(validateInputImage(file,padded),"image/jpeg");
  const blocks=await claudeAttachmentContent({...context(s.cwd),attachments:[file]});
  const image=blocks.find(block=>block.type==="image");
  assert.equal(image.source.media_type,"image/jpeg");assert.deepEqual(Buffer.from(image.source.data,"base64"),padded);
  const rpc=new AttachmentRPC(s.cwd);
  await new CodexAdapter("codex",()=>rpc as unknown as RPC).run({...context(s.cwd),attachments:[file]});
  assert.deepEqual(rpc.requests.find(request=>request.method==="turn/start")!.params.input.find((value:any)=>value.type==="localImage"),{type:"localImage",path:file.path});
  assert.deepEqual(await readFile(file.path),padded);
});

test("real official HEIC fixture is converted by bundled JS decoder and supplied as JPEG to both models",{timeout:60000},async t=>{
  const s=await fixture(t);
  const bytes=await readFile(new URL("../../test/fixtures/libheif-example.heic",import.meta.url));
  assert.equal(sha(bytes),"7f8b363e4936c0666a25f64f3a92fda10bd8e5453be4592530b65a55dd98f3f2");
  const file=await attachment(s.input,"IMG_0001.HEIC",bytes,"application/octet-stream","file");
  const blocks=await claudeAttachmentContent({...context(s.cwd),attachments:[file]});
  const image=blocks.find(block=>block.type==="image");assert.ok(image);
  const preview=Buffer.from(image.source.data,"base64");assert.equal(image.source.media_type,"image/jpeg");assert.equal(preview[0],255);assert.equal(preview[1],216);assert.ok(preview.length<=5*1024*1024);
  const decoded=await sharp(preview).metadata();assert.ok(decoded.width && decoded.height);
  const rpc=new AttachmentRPC(s.cwd);let args:string[]=[];
  await new CodexAdapter("codex",value=>{args=value;return rpc as unknown as RPC;}).run({...context(s.cwd),attachments:[file]});
  const path=rpc.requests.find(request=>request.method==="turn/start")!.params.input.find((value:any)=>value.type==="localImage").path;
  assert.notEqual(path,file.path);assert.deepEqual(await readFile(path),preview);
  const acl=args.find(value=>value.startsWith("permissions.webot-agent.filesystem="))!;
  assert.ok(acl.includes(JSON.stringify(path)+'="read"'));assert.ok(!acl.includes(JSON.stringify(join(s.root,"state"))+'="read"'));
  assert.deepEqual(await readFile(file.path),bytes);
});

test("TIFF and native images over the model size limit are normalized automatically without changing originals",{timeout:60000},async t=>{
  const s=await fixture(t);
  const tiff=await sharp({create:{width:32,height:16,channels:3,background:"#235a90"}}).tiff().toBuffer();
  const tiffFile=await attachment(s.input,"scan.tiff",tiff,"image/tiff","image");
  const normalized=await prepareModelImage(tiffFile,tiff,context(s.cwd).signal);
  assert.ok(normalized?.converted);assert.equal(normalized?.mime_type,"image/jpeg");
  const large=await sharp(randomBytes(2000*1600*3),{raw:{width:2000,height:1600,channels:3}}).jpeg({quality:100,chromaSubsampling:"4:4:4"}).toBuffer();
  assert.ok(large.length>5*1024*1024 && large.length<20*1024*1024);
  const file=await attachment(s.input,"large.jpg",large,"image/jpeg","image");
  const image=await prepareModelImage(file,large,context(s.cwd).signal);
  assert.ok(image?.converted);assert.ok(image!.bytes.length<=5*1024*1024);
  const metadata=await sharp(image!.bytes).metadata();assert.ok(metadata.width!<=2560 && metadata.height!<=2560);
  assert.deepEqual(await readFile(file.path),large);
});
