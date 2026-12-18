import assert from 'node:assert/strict'
import {execFileSync, spawnSync} from 'node:child_process'
import {mkdtempSync, mkdirSync, readFileSync, rmSync, writeFileSync} from 'node:fs'
import {tmpdir} from 'node:os'
import {join} from 'node:path'
import test from 'node:test'

test('only loaded external scripts count, failed routes produce no evidence', t => {
  const dir = mkdtempSync(join(tmpdir(), 'evals-load-'))
  t.after(() => rmSync(dir, {recursive:true, force:true}))
  const baseline = join(dir, 'base')
  const candidate = join(dir, 'candidate')
  const boot = 'document.body.innerHTML = "<main>Ready</main>"'
  const route = 'window.routeLoaded = true'
  for (const root of [baseline, candidate]) {
    mkdirSync(root)
    writeFileSync(join(root,'index.html'), '<body><script type=module src="/boot.js"></script>')
    writeFileSync(join(root,'boot.js'), boot)
    writeFileSync(join(root,'optional.js'), route)
  }
  const eager = 'import "./optional.js";await new Promise(resolve=>setTimeout(resolve,150));'+boot
  writeFileSync(join(candidate,'boot.js'), eager)
  const limit = Buffer.byteLength(boot)
  const args = ['browser.mjs', baseline, candidate, 'main', String(limit), '5000']
  const config = execFileSync(process.execPath,args)
  const [bytes, ready] = JSON.parse(config).experiments
  assert.deepEqual(bytes.baseline, [limit,limit,limit])
  assert.deepEqual(bytes.candidate, Array(3).fill(Buffer.byteLength(eager+route)))
  assert.equal(ready.candidate.length,3)
  assert(ready.candidate.every(ms => ms >= 145))
  assert.match(ready.protocol,/Ready selector "main"/)
  assert(!ready.protocol.includes(dir))
  const hashes = JSON.parse(ready.protocol.slice(ready.protocol.indexOf('{')))
  assert.notEqual(hashes.baseline[0], hashes.candidate[0])
  assert.equal(new Set(hashes.baseline).size,1)
  const path = join(dir,'config.json')
  const report = join(dir,'review.json')
  writeFileSync(path,config)
  const run = spawnSync('./evals',['-config',path,'-cache',dir,'-out',report,'-batch','-max-calls','0','testdata/broken.txt'])
  assert.equal(run.status,1)
  const result = JSON.parse(readFileSync(report))
  assert.match(result.experiments[0],/exceeded=true/)
  assert.equal(result.usage.tokens,0)
  writeFileSync(join(candidate,'boot.js'),boot+';fetch("https://remote.invalid/data")')
  const failed = spawnSync(process.execPath,args)
  assert.notEqual(failed.status,0)
  assert.equal(failed.stdout.length,0)
  assert.match(failed.stderr.toString(), /external request/)
})
