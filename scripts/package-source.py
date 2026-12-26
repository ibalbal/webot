#!/usr/bin/env python3
"""Package this source tree, excluding runtime data and local tool caches."""
import hashlib, io, os, pathlib, re, sys, tarfile
root=pathlib.Path(__file__).resolve().parent.parent
output=pathlib.Path(sys.argv[1] if len(sys.argv)>1 else root/'.deploy/packages/webot-source.tar.gz').resolve()
output.parent.mkdir(parents=True,exist_ok=True,mode=0o700)
roots=['main.go','go.mod','go.sum','Dockerfile','.dockerignore','deploy.sh','.env.docker.example','LICENSE','internal','web','scripts']
ignored={'node_modules','dist','data','.git','.deploy','.impeccable','__pycache__'}
private={'.key','.pem','.p12','.pfx','.db','.log','.pyc'}
files=[]
for name in roots:
 base=root/name
 if not base.exists():continue
 candidates=base.rglob('*') if base.is_dir() else [base]
 for p in candidates:
  relative=p.relative_to(root)
  if any(part in ignored or (part.startswith('.') and part not in {'.dockerignore','.env.docker.example'}) for part in relative.parts):continue
  if p.suffix in private or p.name.endswith(('.db-wal','.db-shm')) or p.name in {'secret.txt','secret.json','config.yaml','config.yml'}:continue
  if p.is_symlink():raise SystemExit('Source symlinks are not supported: '+str(relative))
  if not p.is_file():continue
  if not re.fullmatch(r'[A-Za-z0-9_./-]+',relative.as_posix()):raise SystemExit('Unsupported source filename')
  files.append(p)
files=sorted(set(files));manifest=''
for p in files:manifest+=hashlib.sha256(p.read_bytes()).hexdigest()+'  '+p.relative_to(root).as_posix()+'\n'
os.environ['COPYFILE_DISABLE']='1'
with tarfile.open(output,'w:gz') as archive:
 for p in files:archive.add(p,arcname='webot-source/'+p.relative_to(root).as_posix(),recursive=False)
 data=manifest.encode();info=tarfile.TarInfo('webot-source/SOURCE-SHA256SUMS');info.size=len(data);info.mode=0o600;archive.addfile(info,io.BytesIO(data))
output.chmod(0o600)
digest=hashlib.sha256(output.read_bytes()).hexdigest()
sidecar=pathlib.Path(str(output)+'.sha256');sidecar.write_text(digest+'  source.tar.gz\n');sidecar.chmod(0o600)
print('Archive: '+str(output));print('SHA256: '+digest);print('Source files: '+str(len(files)))
