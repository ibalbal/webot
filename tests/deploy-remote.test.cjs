const {test}=require('node:test');const assert=require('node:assert/strict');const fs=require('node:fs');const os=require('node:os');const path=require('node:path');const crypto=require('node:crypto');const {spawnSync}=require('node:child_process');
const project=path.resolve(__dirname,'..');const hash=p=>crypto.createHash('sha256').update(fs.readFileSync(p)).digest('hex');
const fake=`#!/usr/bin/env node
const fs=require('node:fs'),path=require('node:path'),cp=require('node:child_process'),crypto=require('node:crypto');const file=process.env.WEBOT_REMOTE_TEST_STATE;const s=JSON.parse(fs.readFileSync(file));const a=process.argv.slice(2);const kind=path.basename(process.argv[1]);
function done(code=0,out=''){fs.writeFileSync(file,JSON.stringify(s));if(out)console.log(out);process.exit(code)}
if(kind==='timeout'){const child=cp.spawnSync(a[1],a.slice(2),{env:process.env,stdio:'inherit'});process.exit(child.status??1);}
if(kind==='uname')done(0,'Linux');
if(kind==='sha256sum'){for(const line of fs.readFileSync(a[1],'utf8').trim().split('\\n')){const m=line.match(/^([a-f0-9]{64})  (.+)$/);if(!m||crypto.createHash('sha256').update(fs.readFileSync(m[2])).digest('hex')!==m[1])done(1)}done(0,'OK');}
if(kind==='ssh'){s.ssh.push(a);fs.writeFileSync(file,JSON.stringify(s));if(s.sshFailure)done(255);let i=0;while(a[i]==='-p'||a[i]==='-o')i+=2;const cmd=a.slice(i+1).join(' ');const p=cp.spawnSync('/bin/sh',['-c',cmd],{env:process.env,encoding:'utf8'});if(cmd.includes('mktemp -d /tmp/webot-upload.')&&p.status===0){const latest=JSON.parse(fs.readFileSync(file));latest.stages.push(p.stdout.trim());fs.writeFileSync(file,JSON.stringify(latest))}process.stdout.write(p.stdout||'');process.stderr.write(p.stderr||'');process.exit(p.status??1);}
if(kind==='scp'){s.scp.push(a);fs.writeFileSync(file,JSON.stringify(s));if(s.uploadFailure)done(1);let i=0;while(a[i]==='-P'||a[i]==='-o')i+=2;const strip=p=>p.startsWith('root@')?p.slice(p.indexOf(':')+1):p;const args=a.slice(i),dest=strip(args.pop());for(const f of args)fs.copyFileSync(strip(f),dest.endsWith('/')?path.join(dest,path.basename(f)):dest);done();}
s.calls.push(a);const name=a.at(-1),c=s.containers[name];
if(a[0]==='manifest')done(s.allRegistriesDown?1:0);
if(a[0]==='info')done();if(a[0]==='build')done(s.buildFailure?(s.buildExit||1):0,s.buildFailure?'403 Forbidden (registry test)':'');
if(a[0]==='container'&&a[1]==='inspect'){if(!c)done(1);const f=a[3]||'';if(f.includes('Labels'))done(0,c.owner);if(f.includes('Mounts'))done(0,c.data);if(f.includes('Health'))done(0,c.state+' '+c.health);done(0,'{}');}
if(a[0]==='run'){const n=a[a.indexOf('--name')+1];s.containers[n]={owner:'deploy.sh',state:'running',health:'healthy',data:a[a.indexOf('--volume')+1].split(':/data')[0]};done(0,'fake-id');}
if(a[0]==='stop'){c.state='exited';done();}if(a[0]==='rename'){s.containers[a[2]]=s.containers[a[1]];delete s.containers[a[1]];done();}if(a[0]==='rm'){delete s.containers[name];done();}if(a[0]==='logs')done(0,'private startup log');done(2);
`;
function fixture(t,options={}){const root=fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(),'webot-remote-test-')));const state=path.join(root,'state.json');t.after(()=>{if(fs.existsSync(state))for(const p of JSON.parse(fs.readFileSync(state)).stages)if(/^\/tmp\/webot-upload\.[A-Za-z0-9]+$/.test(p))fs.rmSync(p,{recursive:true,force:true});fs.rmSync(root,{recursive:true,force:true});});
 const bin=path.join(root,'bin');fs.mkdirSync(bin);for(const name of ['ssh','scp','docker','uname','sha256sum','timeout'])fs.writeFileSync(path.join(bin,name),fake,{mode:0o755});
 const payload=path.join(root,'webot-source');fs.mkdirSync(payload);for(const name of ['deploy.sh','.env.docker.example'])fs.copyFileSync(path.join(project,name),path.join(payload,name));fs.writeFileSync(path.join(payload,'Dockerfile'),'FROM fake\n');fs.writeFileSync(path.join(payload,'go.mod'),'module fake\n');fs.writeFileSync(path.join(payload,'SOURCE-SHA256SUMS'),fs.readdirSync(payload).map(n=>hash(path.join(payload,n))+'  '+n).join('\n')+'\n');
 const archive=path.join(root,'source.tar.gz');assert.equal(spawnSync('tar',['-czf',archive,'-C',root,'webot-source'],{env:{...process.env,COPYFILE_DISABLE:'1'}}).status,0);fs.writeFileSync(archive+'.sha256',hash(archive)+'  source.tar.gz\n');
 const remoteRoot=path.join(root,'server');const containers={'wechatbot-api':{owner:'original',state:'running',health:'healthy',data:'/original-data'}};
 if(options.existing){fs.mkdirSync(path.join(remoteRoot,'data'),{recursive:true});fs.writeFileSync(path.join(remoteRoot,'data','keep'),'bound account data');fs.writeFileSync(path.join(remoteRoot,'.env.docker'),'DEPLOY_CONTAINER=webot\nDEPLOY_IMAGE=webot:remote\nDEPLOY_DATA='+path.join(remoteRoot,'data')+'\nDEPLOY_PORT=9800\nRP_ORIGIN=https://bot.example.com\nRP_ID=bot.example.com\n');containers.webot={owner:'deploy.sh',state:'running',health:'healthy',data:path.join(remoteRoot,'data')};}
 fs.writeFileSync(state,JSON.stringify({calls:[],ssh:[],scp:[],stages:[],containers,...options}));
 const env={...process.env,PATH:bin+path.delimiter+process.env.PATH,WEBOT_REMOTE_TEST_STATE:state,DEPLOY_WAIT_SECONDS:'1',...(options.serverEnv||{})};
 return {root,archive,remoteRoot,state:()=>JSON.parse(fs.readFileSync(state)),run:(extra=[])=>spawnSync(options.shell||'/bin/sh',[path.join(project,'scripts/deploy-remote.sh'),'--package',archive,'--remote-root',remoteRoot,...extra],{env,encoding:'utf8',timeout:30000})};
}
test('local command uploads verified source and deploys isolated webot on 3.2',t=>{const f=fixture(t);const r=f.run();assert.equal(r.status,0,r.stdout+r.stderr);const s=f.state();assert.equal(s.scp.length,2);assert.ok(s.ssh.every(a=>a.includes('StrictHostKeyChecking=yes')));assert.ok(s.ssh.some(a=>a.includes('root@10.10.3.2')));assert.equal(s.containers.webot.health,'healthy');assert.equal(s.containers['wechatbot-api'].state,'running');assert.ok(!s.calls.some(a=>a[0]==='stop'&&a.at(-1)==='wechatbot-api'));assert.ok(r.stdout.includes('19801'));});
test('upgrades preserve server configuration, data mount and snapshots',t=>{const f=fixture(t,{existing:true});const before=fs.readFileSync(path.join(f.remoteRoot,'.env.docker'),'utf8');const r=f.run();assert.equal(r.status,0,r.stdout+r.stderr);assert.equal(fs.readFileSync(path.join(f.remoteRoot,'.env.docker'),'utf8'),before);assert.equal(fs.readFileSync(path.join(f.remoteRoot,'data/keep'),'utf8'),'bound account data');const s=f.state();assert.ok(s.calls.findIndex(a=>a[0]==='build')<s.calls.findIndex(a=>a[0]==='stop'));assert.ok(s.calls.find(a=>a[0]==='run').includes(path.join(f.remoteRoot,'data')+':/data'));});
for(const option of ['sshFailure','uploadFailure','buildFailure'])test(option+' never stops existing service',t=>{const f=fixture(t,{existing:true,[option]:true});const r=f.run();assert.notEqual(r.status,0,r.stdout+r.stderr);assert.equal(f.state().containers.webot.state,'running');assert.ok(!f.state().calls.some(a=>a[0]==='stop'));});
test('checksum failure stops before upload',t=>{const f=fixture(t);fs.appendFileSync(f.archive,'bad');assert.notEqual(f.run().status,0);assert.equal(f.state().scp.length,0);});
test('original container cannot be selected',t=>{const f=fixture(t);assert.notEqual(f.run(['--container','wechatbot-api']).status,0);assert.equal(f.state().ssh.length,0);});
test('source packager excludes local databases, keys, environments and dependencies',t=>{const f=fixture(t);const root=path.join(f.root,'package-project');fs.mkdirSync(path.join(root,'scripts'),{recursive:true});fs.copyFileSync(path.join(project,'scripts/package-source.py'),path.join(root,'scripts/package-source.py'));fs.mkdirSync(path.join(root,'web/node_modules'),{recursive:true});fs.mkdirSync(path.join(root,'data'));fs.writeFileSync(path.join(root,'main.go'),'package main\n');fs.writeFileSync(path.join(root,'.env.docker'),'PRIVATE=value');fs.writeFileSync(path.join(root,'web/.env.production'),'PRIVATE=value');fs.writeFileSync(path.join(root,'data/secret.txt'),'PRIVATE');fs.writeFileSync(path.join(root,'web/node_modules/dependency'),'PRIVATE');const out=path.join(f.root,'safe.tar.gz');const p=spawnSync('python3',[path.join(root,'scripts/package-source.py'),out],{encoding:'utf8'});assert.equal(p.status,0,p.stderr);const names=spawnSync('tar',['-tzf',out],{encoding:'utf8'}).stdout;assert.ok(names.includes('main.go'));assert.ok(!names.includes('.env'));assert.ok(!names.includes('node_modules'));assert.ok(!names.includes('secret.txt'));assert.ok(!names.includes('/data/'));});

test('relative server data paths resolve from persistent config directory',t=>{const f=fixture(t,{existing:true});const p=path.join(f.remoteRoot,'.env.docker');fs.writeFileSync(p,fs.readFileSync(p,'utf8').replace('DEPLOY_DATA='+path.join(f.remoteRoot,'data'),'DEPLOY_DATA=./data'));const r=f.run();assert.equal(r.status,0,r.stdout+r.stderr);assert.ok(f.state().calls.find(a=>a[0]==='run').includes(path.join(f.remoteRoot,'data')+':/data'));});

test('server environment cannot redirect deployment to original container or image',t=>{const f=fixture(t,{serverEnv:{DEPLOY_CONTAINER:'wechatbot-api',DEPLOY_IMAGE:'wechatbot-api:bad',RP_ORIGIN:'http://wrong.invalid'}});const r=f.run();assert.equal(r.status,0,r.stdout+r.stderr);const run=f.state().calls.find(a=>a[0]==='run');assert.equal(run.at(-1),'webot:remote');assert.ok(run.includes('RP_ORIGIN=http://localhost:19801'));assert.equal(f.state().containers['wechatbot-api'].owner,'original');});


test('UTF-8 Bash failure keeps original exit code, build log and useful diagnostics',t=>{
 const f=fixture(t,{existing:true,buildFailure:true,buildExit:42,shell:'/bin/bash',serverEnv:{LC_ALL:'en_US.UTF-8'}});
 const r=f.run();assert.equal(r.status,42,r.stdout+r.stderr);
 assert.match(r.stderr,/镜像构建阶段/);assert.match(r.stderr,/退出码42/);
 assert.doesNotMatch(r.stderr,/unbound variable|startup-failure\.log/);
 const release=fs.readdirSync(path.join(f.remoteRoot,'releases'))[0];const dir=path.join(f.remoteRoot,'releases',release,'webot-source','.deploy');
 assert.match(fs.readFileSync(path.join(dir,'build.log'),'utf8'),/403 Forbidden/);
 assert.equal(fs.readFileSync(path.join(dir,'failure-stage'),'utf8').trim(),'build');
 assert.equal(f.state().containers.webot.state,'running');assert.ok(!f.state().calls.some(a=>a[0]==='stop'));
 assert.equal(fs.existsSync(path.join(f.remoteRoot,'.remote-deploy.lock')),false);
});
test('base registry override reaches server build without rewriting existing configuration',t=>{
 const f=fixture(t,{existing:true});const file=path.join(f.remoteRoot,'.env.docker');const before=fs.readFileSync(file,'utf8');
 const r=f.run(['--base-registry','registry.example.com:5000/library']);assert.equal(r.status,0,r.stdout+r.stderr);
 assert.ok(f.state().calls.find(a=>a[0]==='build').includes('BASE_REGISTRY=registry.example.com:5000/library'));
 assert.equal(fs.readFileSync(file,'utf8'),before);
});
test('persisted server registry is used when local override is absent',t=>{
 const f=fixture(t,{existing:true});fs.appendFileSync(path.join(f.remoteRoot,'.env.docker'),'DEPLOY_BASE_REGISTRY=registry.example.com/library\n');
 const r=f.run();assert.equal(r.status,0,r.stdout+r.stderr);
 assert.ok(f.state().calls.find(a=>a[0]==='build').includes('BASE_REGISTRY=registry.example.com/library'));
});
test('invalid registry fails before any SSH connection',t=>{
 const f=fixture(t);const r=f.run(['--base-registry','https://bad.invalid/library']);assert.notEqual(r.status,0);assert.equal(f.state().ssh.length,0);
});

test('remote automatic registry selection reaches build with official ECR source',t=>{const f=fixture(t);const r=f.run();assert.equal(r.status,0,r.stdout+r.stderr);assert.ok(f.state().calls.find(a=>a[0]==='build').includes('BASE_REGISTRY=public.ecr.aws/docker/library'));});
test('remote registry outage reports diagnosis without a fake startup log or stopping service',t=>{const f=fixture(t,{existing:true,allRegistriesDown:true});const r=f.run();assert.notEqual(r.status,0);assert.match(r.stderr,/仓库网络检查阶段/);assert.doesNotMatch(r.stderr,/unbound variable|startup-failure\.log/);assert.ok(!f.state().calls.some(a=>['build','stop','run'].includes(a[0])));});
