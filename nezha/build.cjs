const fs=require('node:fs'), path=require('node:path'), cp=require('node:child_process')
const root=__dirname
const repo=path.resolve(root,'..'), chat=path.join(repo,'apps/chat')
const out=path.join(root,'dist'), tmp=path.join(root,'build')
for(const d of [tmp,out])fs.mkdirSync(d,{recursive:true})
const rev='52a2ac04b6490462d154294eff7e8796df07e8ca'
const git=(...args)=>cp.execFileSync('git',args,{cwd:repo,encoding:'utf8'}).trim()
const paths=['apps/chat','apps/client','pkg']
if(git('diff','--name-only',rev,'--',...paths)||git('ls-files','--others','--exclude-standard','--',...paths))throw Error('Open-XiaoAI source differs from pinned revision')
const work=process.argv[2]?path.resolve(process.argv[2]):tmp
const tool=process.argv[2]?path.join(work,'go/bin',process.platform==='win32'?'go.exe':'go'):'go'
const env={...process.env,GOENV:'off',GOWORK:'off',GOTOOLCHAIN:'local',GOTELEMETRY:'off',USERPROFILE:tmp,APPDATA:tmp,LOCALAPPDATA:tmp,TEMP:tmp,TMP:tmp,TMPDIR:tmp,GOPATH:path.join(work,'gopath'),GOCACHE:path.join(work,'cache'),CGO_ENABLED:'0'}
const run=(args,cwd,extra={})=>cp.execFileSync(tool,args,{cwd,env:{...env,...extra},stdio:'inherit'})
const Replace={}
function overlay(file,edits){
 const src=path.join(chat,file),dst=path.join(tmp,file)
 let body=fs.readFileSync(src,'utf8').replaceAll('\r\n','\n')
 for(const [from,to] of edits){
  const next=body.replace(from,to)
  if(next===body)throw Error('Unmatched patch '+file+': '+from)
  body=next
 }
 fs.writeFileSync(dst,body);Replace[src]=dst
}
Replace[path.join(chat,'main.go')]=path.join(root,'server.go')
Replace[path.join(chat,'nezha_guard.go')]=path.join(root,'guard.go')
Replace[path.join(chat,'nezha_health.go')]=path.join(root,'health.go')
Replace[path.join(chat,'pico.go')]=path.join(root,'pico.go')
overlay('server.go',[
 [/admin := newAdminServer\(app\)[\s\S]*?mux.HandleFunc\("\/",/,`mux.HandleFunc("/",`],
 ['if !authorizeAppRequest(app, w, r) {','if r.URL.Path != "/" || r.Method != "GET" { http.NotFound(w,r); return }; if !authorizeAppRequest(app, w, r) {'],
 ['InsecureSkipVerify: true','InsecureSkipVerify: false'],
 ['handleConnection(conn, r, app)',`ctx, cancel := context.WithCancel(r.Context())
  defer cancel()
  peers.Add(1)
  defer peers.Add(-1)
  go watchPeer(ctx,conn)
  handleConnection(conn, r, app)`],
 ['return server.Serve(listener)','return servePaired(server,listener)']
])
overlay('speaker.go',[
 [/script := fmt.Sprintf\("\/usr\/sbin\/tts_play.sh[\s\S]*?return err\n}/,`return fmt.Errorf("unscoped playback disabled")
}`]
])
overlay('engine.go',[
 ['e.handleInstruction(data)', 'e.handleInstruction(event.ID, data)'],
 ['handleInstruction(data []byte)', 'handleInstruction(turn string, data []byte)'],
 ['decision, keyword := cfg.instructionDecision(text)',`decision, keyword := cfg.instructionDecision(text)
 if cfg.LLM.Model == "offline" {
   offlineTurn(cfg, turn, text, decision)
   return
 }`]
])
const overlayFile=path.join(tmp,'overlay.json')
fs.writeFileSync(overlayFile,JSON.stringify({Replace}))
const client=['client.go','native.go','check.go','tail.go','guard.go','health.go'].map(name=>path.join(root,name))
const build=(file,arch,source)=>run(['build','-trimpath','-buildvcs=false','-mod=readonly','-ldflags=-s -w','-o',path.join(out,file),...source],chat,{GOOS:'linux',GOARCH:arch,...(arch==='arm'?{GOARM:'7'}:{GORISCV64:'rva20u64'})})
build('oh2p-client','arm',client)
build('test-client','riscv64',client)
build('oh2p-audio','riscv64',[path.join(root,'audio.go')])
build('chat','riscv64',['-overlay',overlayFile,'.'])
run(['run',path.join(root,'clock.go')],out)
for(const name of ['oh2p-client','chat-d1','test-client-d1','oh2p-audio-d1']){
 const b=fs.readFileSync(path.join(out,name))
 if(b.readUInt16LE(18)!==(name==='oh2p-client'?40:243))throw Error('wrong architecture')
 console.log(name,b.length,require('node:crypto').createHash('sha256').update(b).digest('hex'))
}
