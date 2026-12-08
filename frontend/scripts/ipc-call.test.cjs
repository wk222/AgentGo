const { test } = require('node:test')
const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const ts = require('typescript')
const file = path.resolve(__dirname, '../src/shared/ipc/call.ts')
const tr = f => ts.transpileModule(fs.readFileSync(f, 'utf8'), { compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2020 } }).outputText
const compiled = tr(file)
function loadHeal() {
 const m = {exports:{}}
 new Function('require','module','exports',tr(path.resolve(__dirname, '../src/shared/ipc/heal.ts')))(()=>({}),m,m.exports)
 return m.exports
}
function client(byName, timers = []) {
 const mod = {exports:{}}
 const heal = loadHeal()
 const req = id => id === './runtime' ? {SVC:'svc',loadRuntime:async()=>({Call:{ByName:byName}})} : id === './heal' ? heal : {mockCall:()=>{throw Error('unexpected mock')}}
 const set = (fn, ms) => { timers.push(ms); return setTimeout(fn, ms) }
 new Function('require','module','exports','setTimeout','clearTimeout',compiled)(req,mod,mod.exports,set,clearTimeout)
 return mod.exports
}
const tick = () => new Promise(resolve => setImmediate(resolve))

test('long mutation does not block an unrelated read or mutation', async () => {
 let release
 const called=[]
 const ipc=client(name=>{called.push(name);return name==='svc.SlowMutation'?new Promise(r=>{release=r}):Promise.resolve('ok')})
 const slow=ipc.wailsCallRaw('SlowMutation')
 await tick()
 assert.equal(await ipc.wailsCallRaw('GetSessionMessages'),'ok')
 assert.equal(await ipc.wailsCallRaw('OtherMutation'),'ok')
 assert.deepEqual(called,['svc.SlowMutation','svc.GetSessionMessages','svc.OtherMutation'])
 release('done'); await slow
})

test('same method mutations remain ordered and recover after rejection', async () => {
 let release
 let count=0
 const ipc=client(()=>++count===1?new Promise((_,reject)=>{release=()=>reject(Error('failure'))}):Promise.resolve('second'))
 const first=ipc.wailsCallRaw('UpdateState')
 const rejection=assert.rejects(first,/failure/)
 const second=ipc.wailsCallRaw('UpdateState')
 await tick(); assert.equal(count,1)
 release(); await rejection
 assert.equal(await second,'second'); assert.equal(count,2)
})

test('custom timeout replaces the default deadline', async () => {
 const timers=[]
 const ipc=client(()=>Promise.resolve('ok'),timers)
 assert.equal(await ipc.wailsCallWithTimeout('SlowMutation',60000),'ok')
 assert.deepEqual(timers,[60000])
})

test('approving or answering waits for the whole resumed run, not 15 seconds', async () => {
 const timers=[]
 const ipc=client(()=>Promise.resolve('ok'),timers)
 await ipc.wailsCallRaw('ResolveApproval','a',true,'','')
 await ipc.wailsCallRaw('AnswerQuestion','q','x')
 await ipc.wailsCallRaw('SomeOtherMutation')
 assert.deepEqual(timers,[960000,960000,15000])
})

test('timeout forwards cancellation to the actual Wails promise', async () => {
 let canceled=0
 const pending=new Promise(()=>{})
 pending.cancel=()=>{canceled++}
 const ipc=client(()=>pending)
 await assert.rejects(ipc.wailsCallUrgent('CancelTest',20),/已请求取消/)
 assert.equal(canceled,1)
})

test('late runtime availability does not dispatch an expired mutation', async () => {
 let release,called=0
 const mod={exports:{}}
 const heal=loadHeal()
 const req=id=>id==='./runtime'?{SVC:'svc',loadRuntime:()=>new Promise(r=>{release=r})}:id==='./heal'?heal:{mockCall:()=>{}}
 new Function('require','module','exports','setTimeout','clearTimeout',compiled)(req,mod,mod.exports,setTimeout,clearTimeout)
 await assert.rejects(mod.exports.wailsCallUrgent('Expired',10),/超时/)
 release({Call:{ByName:()=>{called++;return Promise.resolve()}}})
 await tick();assert.equal(called,0)
})

test('self-heal: binding type mismatch before execution is coerced and retried once', async () => {
 const calls=[]
 const ipc=client((name,...a)=>{calls.push(a); return a[3]===''||Array.isArray(a[3])?(Array.isArray(a[3])?Promise.resolve('ok'):Promise.reject(new Error('could not parse argument #3: json: cannot unmarshal string into Go value of type []string'))):Promise.resolve('ok')})
 assert.equal(await ipc.wailsCallRaw('Drift','a',true,'n',''),'ok')
 assert.equal(calls.length,2)
 assert.deepEqual(calls[1][3],[])
})

test('self-heal: wrong number/bool strings are fixed; unknown errors are never retried', async () => {
 let n=0
 const ipc=client((name,...a)=>{n++; return typeof a[0]==='string'?Promise.reject(new Error('could not parse argument #0: json: cannot unmarshal string into Go value of type int')):Promise.resolve(a[0])})
 assert.equal(await ipc.wailsCallRaw('Num','42'),42); assert.equal(n,2)
 n=0
 const ipc2=client(()=>{n++;return Promise.reject(new Error('boom: side effect happened'))})
 await assert.rejects(ipc2.wailsCallRaw('Mut','x'),/boom/); assert.equal(n,1)
})

test('self-heal: uncoercible value is reported as is, no retry loop', async () => {
 let n=0
 const ipc=client(()=>{n++;return Promise.reject(new Error('could not parse argument #0: json: cannot unmarshal string into Go value of type int'))})
 await assert.rejects(ipc.wailsCallRaw('Num','abc'),/could not parse/); assert.equal(n,1)
})
// 这些报错文本由真实 Go encoding/json 生成（与 Wails bindings.go 的 "could not parse argument #%d: %s" 同格式）。
const GO_MSG = p => 'could not parse argument #3: json: cannot unmarshal ' + p
test('heal: parses real Go decode errors (golden) and rejects unrelated ones', () => {
 const h = loadHeal()
 const cases = [
  ['string into Go value of type []string','[]string'],
  ['number into Go value of type string','string'],
  ['bool into Go value of type string','string'],
  ['array into Go value of type string','string'],
  ['object into Go value of type string','string'],
  ['string into Go value of type bool','bool'],
  ['number 1.5 into Go value of type int','int'],
  ['string into Go value of type int64','int64'],
  ['string into Go value of type float64','float64'],
  ['string into Go value of type map[string]interface {}','map[string]interface {}'],
  ['string into Go value of type []interface {}','[]interface {}'],
  ['number into Go value of type []uint8','[]uint8'],
 ]
 for (const [tail, want] of cases) assert.deepEqual(h.parseBindMismatch(new Error(GO_MSG(tail))), {index:3,want}, tail)
 assert.equal(h.parseBindMismatch(new Error("could not parse argument #3: invalid character 'b' looking for beginning of object key string")), null)
 assert.equal(h.parseBindMismatch(new Error('svc.X expects 4 arguments, got 3')), null)
 assert.equal(h.parseBindMismatch(new Error('boom')), null)
 assert.equal(h.parseBindMismatch(undefined), null)
})

test('heal: coerceArg table', () => {
 const h = loadHeal()
 const c = (v, w) => h.coerceArg(v, w)?.value
 assert.deepEqual(c('', '[]string'), [])
 assert.deepEqual(c('a', '[]string'), ['a'])
 assert.deepEqual(c('["x","y"]', '[]string'), ['x','y'])
 assert.deepEqual(c(null, '[]string'), [])
 assert.equal(c(['a'], '[]string'), undefined)
 assert.equal(c(5, '[]uint8'), undefined)
 assert.equal(c(5, 'string'), '5'); assert.equal(c(true, 'string'), 'true')
 assert.equal(c({a:1}, 'string'), '{"a":1}'); assert.equal(c([], 'string'), '')
 assert.equal(c('true', 'bool'), true); assert.equal(c('yes', 'bool'), undefined)
 assert.equal(c('42', 'int'), 42); assert.equal(c('4x', 'int'), undefined); assert.equal(c('', 'int'), undefined)
 assert.equal(c('0.5', 'float64'), 0.5); assert.equal(c('1', 'int64'), 1)
 assert.deepEqual(c('{"a":1}', 'map[string]interface {}'), {a:1}); assert.equal(c('x', 'map[string]string'), undefined)
 assert.equal(c('x', 'struct'), undefined)
})

test('heal: out-of-range index, repeated failure, and count mismatch are not retried', async () => {
 let n = 0
 const ipc = client(() => { n++; return Promise.reject(new Error('could not parse argument #9: json: cannot unmarshal string into Go value of type int')) })
 await assert.rejects(ipc.wailsCallRaw('X','1'), /#9/); assert.equal(n,1)
 n = 0
 const ipc2 = client(() => { n++; return Promise.reject(new Error('svc.X expects 4 arguments, got 3')) })
 await assert.rejects(ipc2.wailsCallRaw('X','a','b','c'), /expects 4/); assert.equal(n,1)
 n = 0
 const ipc3 = client(() => { n++; return Promise.reject(new Error('could not parse argument #0: json: cannot unmarshal string into Go value of type int')) })
 await assert.rejects(ipc3.wailsCallRaw('X','7'), /could not parse/); assert.equal(n,2) // coerced once, still failing -> thrown, no third try
})

test('heal: argument array given to the runtime is not mutated and healed call keeps other args', async () => {
 const seen=[]
 const ipc = client((name,...a)=>{ seen.push(a); return typeof a[1]==='string'?Promise.reject(new Error('could not parse argument #1: json: cannot unmarshal string into Go value of type bool')):Promise.resolve('ok') })
 assert.equal(await ipc.wailsCallRaw('M','keep','true','tail'),'ok')
 assert.deepEqual(seen[1],['keep',true,'tail'])
})

test('heal: records persist across reloads (localStorage), capped and resettable', async () => {
 const store = new Map()
 globalThis.localStorage = {
  getItem: k => (store.has(k) ? store.get(k) : null),
  setItem: (k, v) => store.set(k, String(v)),
  removeItem: k => store.delete(k),
 }
 try {
  const h = loadHeal()
  h.resetHeals()
  let n = 0
  const call = () => { n++; return n === 1 ? Promise.reject(new Error('could not parse argument #0: json: cannot unmarshal string into Go value of type int')) : Promise.resolve('ok') }
  assert.equal(await h.callWithHeal('Persisted', ['7'], call), 'ok')
  const saved = JSON.parse(store.get('agentgo:ipc-heals:v1'))
  assert.equal(saved.length, 1)
  assert.equal(saved[0].method, 'Persisted')
  assert.equal(saved[0].want, 'int')
  // 模拟重启：重新加载模块后仍能读到上次的自愈记录
  const h2 = loadHeal()
  assert.equal(h2.recentHeals().length, 1)
  assert.equal(h2.recentHeals()[0].method, 'Persisted')
  h2.resetHeals()
  assert.equal(store.has('agentgo:ipc-heals:v1'), false)
  assert.equal(loadHeal().recentHeals().length, 0)
 } finally {
  delete globalThis.localStorage
 }
})