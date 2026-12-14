# Optional Linux integration test, run from the project root. Requires Python 3,
# pexpect, jsonschema and an unused local 127.0.0.1:11434. Fake responses only.
import os,sys,tempfile,json,threading,subprocess,re,pathlib,hashlib,contextlib
import pexpect
import jsonschema as js
from http.server import BaseHTTPRequestHandler,HTTPServer
from pathlib import Path
root=Path.cwd()
dcl=str(root/"bin/linux-amd64/dcl")
scratch=tempfile.TemporaryDirectory()
work=Path(scratch.name)
env={"PATH":"/usr/bin:/bin","HOME":str(work),"XDG_CONFIG_HOME":str(work),"TERM":"xterm","LC_ALL":"C.UTF-8","NO_COLOR":"1"}
calls=[]
scan_inputs=[]
validated=0
cli_runs=0
def run(*args,code=0,raw=False,stdin=None):
 global cli_runs
 cli_runs+=1
 p=subprocess.run([dcl,*args],env=env,timeout=10,capture_output=True,input=stdin)
 assert p.returncode==code,(args,p.returncode,p.stderr[:1000],p.stdout[:300])
 if raw:return p.stdout
 if p.stderr:
  assert p.stdout==b"" and code!=0,(p.stderr,p.stdout)
  o=json.loads(p.stderr)
  validate('error',o)
  return o
 o=json.loads(p.stdout)
 if args[0] in ['demo','check','gate']:validate('report',o)
 if args[0]=='scan':validate('scan',o)
 if args[0]=='policy':validate('policy',o)
 return o
def save(name,data):
 p=work/name
 p.write_bytes(data if type(data)==bytes else json.dumps(data,ensure_ascii=False).encode())
 return str(p)
def validate(kind,obj):
 global validated
 schemas[kind].validate(obj)
 validated+=1
schemas={}
for name in ['policy','error','evidence','preset','report','scan']:
 item=run('schema',name)
 js.Draft202012Validator.check_schema(item)
 schemas[name]=js.Draft202012Validator(item)
class Mock(BaseHTTPRequestHandler):
 def log_message(self,*args): pass
 def send(self,data):
  b=json.dumps(data).encode()
  self.send_response(200);self.send_header('Content-Type','application/json');self.send_header('Content-Length',str(len(b)));self.end_headers();self.wfile.write(b)
 def do_GET(self):
  assert self.path=='/api/tags'
  calls.append('tags')
  self.send({'models':[{'name':'nimble:latest','digest':'sha256:'+'a'*64}]})
 def do_POST(self):
  assert self.path=='/v1/systemone'
  assert 'Authorization' not in self.headers
  q=json.loads(self.rfile.read(int(self.headers['Content-Length'])))
  assert q['model']=='nimble'
  calls.append('decision')
  a={}
  for k,v in q['questions'].items():
   score=0.02
   inst=v['instructions']
   if 'SLOP' in q['state']:
    state=json.loads(q['state'])
    scan_inputs.append(state)
    if 'SLOP' in state['target']:score=.91
   if 'every environment' in q['state'] and 'broader set' in inst and 'S3 ' in inst:score=.9435
   if 'Unknown information' in q['state'] and 'neither establish' in inst:score=.92
   if 'third attempt failed' in q['state'] and 'directly contradict' in inst:score=.98
   if 'Missing condition' in q['state'] and 'required fact untested?' in inst:score=.97
   if 'invalid response' in q['state']:continue
   a[k]={'type':'noul','noul':score}
  self.send({'model':'nimble','answers':a,'usage':{'input_tokens':120,'output_tokens':9}})
with HTTPServer(('127.0.0.1',11434),Mock) as server:
 thread=threading.Thread(target=server.serve_forever,daemon=True)
 thread.start()
 assert run('version')['cli']=='1.3.0'
 assert run('capabilities','--json')['report_version']==2
 assert 'template' in run('help','--json')
 for name in ['evidence','check','eval','gate']:
  run('help',name,'--json')
 for lang in ['en','ja']:
  kit=run('help','preset','--lang',lang,'--json')
  tpl=kit['template']
  validate('preset',tpl)
  a,b=re.findall(r'```json\n(.*?)\n```',kit['guide_markdown'],re.S)
  assert json.loads(a)==tpl
  x=save('z.json',tpl)
  assert run('eval','--provider','ollama','--dry-run','-p',x,'--cases','-',stdin=b.encode())['pairs']==2
 for action in ['created','reused']:assert run('preset','ensure','-',stdin=a.encode())['action']==action
 assert run('preset','export','scope-review')==tpl
 assert run('preset','remove','scope-review','--yes')['removed']=='scope-review'
 assert run('preset','validate','-',stdin=b'{"oops":true}',code=2)['code']=='invalid_preset'
 for pr in ['security-report','plain-language','scope-review','reviewer-feedback','report-review']:
  validate('preset',json.loads(Path('examples/'+pr+'.json').read_text()))
 validate('evidence',json.loads(Path('examples/evidence.json').read_text()))
 assert run('demo','--text','--focus',code=1)['units'][0]['results'][0]['percent']==96
 before=save('demo-A.json',run('demo','--all',code=1))
 after=save('demo-B.json',run('demo','--all','--after'))
 assert run('diff',before,after)['reason']=='demo_only'
 assert run('usage',before,after)['actual_runs']==0
 for sep in [' ','\n']:
  b=('I tested the patch on one'+sep+'setup. All three runs passed.\n')*24
  r=run('check','--provider','ollama','--dry-run','-',stdin=b.encode())
  assert (r['unit_count'],r['questions'],r['requests'])==(48,144,3)
 x=run('check','--dry-run','--all','--unit','clause','--text','-',stdin="1,200回試したが、全ては記録していない。".encode())
 assert len(x['units'])==2
 for name in ['google','openai','jev','ollama']:
  r=run('check','--dry-run','--provider',name,'examples/before.txt')
  assert r['provider']==name and r['questions']==15
 assert run('check','--dry-run','--max-questions','2','examples/before.txt',code=2)['details']['sent']==0
 assert run('check','--provider','openai','--allow-cloud','--evidence','examples/evidence.json','examples/after.txt',code=2)['code']=='evidence_permission'
 assert run('check','--provider','openai','--local','examples/before.txt',code=2)['code']=='provider_permission'
 assert run('check','--dry-run','--bytes','107:124','examples/before.txt')['unit']=='range'
 assert run('eval','--dry-run')['questions']==180
 b=run('benchmark','--dry-run','--providers','ollama,google,openai,jev')
 assert (b['questions'],b['requests'])==(720,144)
 assert run('eval','--provider','ollama','--dry-run','-p','examples/report-review.json','--cases','examples/eval-review.json')['pairs']==5
 assert run('eval','--provider','ollama','--dry-run','-p','plain-language','--cases','examples/eval-plain.json')['pairs']==4
 ev='examples/evidence.json'
 orig=save('protected.md',b'Check `version 7`.')
 policy=save('p.json',run('policy','--provider','ollama','--evidence',ev,'--model-digest','a'*64))
 pin=run('policy','hash',policy,raw=True).decode().strip()
 assert run('check','--policy',policy,'--dry-run','--evidence',ev,'examples/before.txt')['policy_sha256']==pin
 gate=['gate','--local','--policy',policy,'--expect-policy',pin,'--evidence',ev]
 assert run(*gate,'--reuse',before,'examples/before.txt',code=2)['status']=='error'
 assert run(*gate,'--dry-run','examples/before.txt',code=2)['status']=='error'
 assert run('check','--protect-from',orig,'--local','-',stdin=b'Check `changed`.',code=1)['code']=='protected_changed'
 assert run('gate','--local','--policy',policy,'--expect-policy','e'*64,'--evidence',ev,'examples/before.txt',code=2)['code']=='policy_mismatch'
 numeric=save('original.txt',b'Measurement was 25 ms.')
 pn=save('numeric.json',run('policy','--provider','ollama','--protect-numbers-from',numeric,'--protect-from',numeric))
 assert run('check','--policy',pn,'--local','-',stdin=b'Measurement was 25 s.',code=1)['code']=='numbers_changed'
 assert calls==[],calls
 assert run('doctor','--local')['ollama']['state']=='reachable'
 assert calls==['tags']
 args=['check','--all','--local','--policy',policy,'--evidence',ev]
 r1=run(*args,'examples/before.txt',code=1)
 assert r1['units'][2]['results'][0]['percent']==94.35
 assert 'every environment' not in json.dumps(r1)
 assert r1['complete'] and r1['questions']==33
 f1=save('a.json',r1)
 r2=run(*args,'examples/after.txt')
 assert r2['status']=='pass' and r2['questions']==21 and r2['units'][0]['support']=='supported'
 f2=save('b.json',r2)
 assert run('diff',f1,f2)['next']=='gate'
 assert run('usage','--input-per-million','1','--output-per-million','2',f1,f2)['estimated_usd']==0.000552
 again=run(*args,'--reuse',f2,'examples/after.txt')
 assert again['questions']==0 and again['reused']==21
 prev=len(calls)
 g=run(*gate,'examples/after.txt')
 assert calls[prev:]==['tags','decision','decision','tags']
 assert g['complete'] and g['gate'] and g['status']=='pass' and g['units']==[]
 assert run(*gate,'-',stdin=b"Unknown information.",code=2)['status']=='incomplete'
 assert run(*gate,'-',stdin=b"The third attempt failed.",code=1)['units'][0]['support']=='contradicted'
 omission=run(*gate,'-',stdin=b'Missing condition.',code=1)['units'][0]
 assert omission['draft_span']==None and 'start_byte' not in omission and omission['fact_id']=='untested'
 assert run(*gate,'-',stdin=b'invalid response.',code=2)['code']=='provider_response'
 assert run('eval','--local','--provider','ollama','--min-pair','0.7','--all',code=1)['status']=='below_threshold'
 assert run('benchmark','--local','--providers','ollama','--repeat','2')['status']=='completed'

 # Two overlapping initial targets contain the marker. An adjacent window
 # also sees it, but only in its context. Return one localized suggestion.
 sample=''.join(chr(0x4e00+i) for i in range(160))
 sample=sample[:65]+'SLOP'+sample[69:]
 scan=['scan','--json','--provider','ollama','--window','64','--step','32',
       '--min-window','16','--context','12']
 prev=len(calls)
 assert run(*scan,'--dry-run','--max-requests','100','-',stdin=sample.encode())['status']=='planned'
 assert run(*scan,'--local','--max-requests','1','-',stdin=sample.encode(),code=2)['code']=='budget_exceeded'
 assert len(calls)==prev
 result=run(*scan,'--local','--max-requests','100','--text','-',stdin=sample.encode(),code=1)
 assert result['status']=='revise' and result['score_kind']=='p_yes'
 hit,=result['findings']
 assert hit['rule']=='slop' and 'SLOP' in hit['text'] and len(hit['text'])<64
 assert sample.encode()[hit['start_byte']:hit['end_byte']].decode()==hit['text']
 assert sample[hit['start_char']-1:hit['last_char']]==hit['text']
 assert any('SLOP' in s['after'] for s in scan_inputs)
 assert any('SLOP' in s['target'] and len(s['target'])==16 for s in scan_inputs)
 for s in scan_inputs:
  assert len(s['before'])<=12 and len(s['after'])<=12
  assert s['before']+s['target']+s['after'] in sample
 direct=[*scan[1:], '--local','--max-requests','100','-']
 first=run(*direct,stdin=sample.encode(),code=1)
 prev=len(calls)
 resumed=run(*direct,'--resume',stdin=sample.encode(),code=1)
 assert resumed['findings']==first['findings'] and resumed['reused']>0 and len(calls)==prev
 assert resumed['requests']==0
 assert 'original options' in run('--resume',code=2)['message']
 advice=run('--suggest','--prompt','duplicate wording','--local')
 assert advice['method']=='decision_model' and len(calls)==prev+1
 server.shutdown()
tty=pexpect.spawn(dcl,['tui','--simple'],env=env,cwd=str(work),encoding='utf8',timeout=10)
tty.expect('選択')
tty.sendline('s')
tty.expect('dcl-policy.json')
tty.sendline('')
tty.expect(pexpect.EOF)
tty.close()
assert tty.exitstatus==0
tui=work/'dcl-policy.json'
assert (tui.stat().st_mode & 0o777)==0o600
validate('policy',json.loads(tui.read_text()))
tty=pexpect.spawn(dcl,['tui','--simple','--policy',pn],env=env,cwd=str(work),encoding='utf8',timeout=10)
tty.expect('選択')
tty.sendline('s')
tty.expect('dcl-policy.json')
tty.sendline('copy.json')
tty.expect(pexpect.EOF)
tty.close()
assert tty.exitstatus==0
assert json.loads((work/'copy.json').read_text())==json.loads(Path(pn).read_text())
print('Success' ,cli_runs,'CLI calls,',validated,'schema validations,',calls.count('decision'),'mock decision requests,',calls.count('tags'),'mock model inventory queries and 2 interactive TUI saves')

