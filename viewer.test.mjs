import assert from 'node:assert/strict'
import {execFileSync, spawnSync} from 'node:child_process'
import {mkdtempSync, readFileSync, rmSync, writeFileSync} from 'node:fs'
import {tmpdir} from 'node:os'
import {join} from 'node:path'
import {chromium} from 'playwright-core'

// Produce a real export through the CLI. Only the ACP response is synthetic.
const dir = mkdtempSync(join(tmpdir(), 'evals-browser-'))
process.env.HOME = dir
const adapter = join(dir, 'adapter')
const out = join(dir, 'review.json')
const message = 'Release bypass <img src=x onerror=alert(1)>'
const findings = [{severity:'P1',file:'testdata/broken.txt',line:3,quote:'any(checks)',issue:message}]
const update = {params:{update:{sessionUpdate:'agent_message_chunk',content:{text:JSON.stringify({findings})}}}}
let browser
try {
  writeFileSync(adapter, `#!/bin/sh
cat >/dev/null
printf '%s\\n' '${JSON.stringify(update)}' '{"result":{"stopReason":"end_turn","usage":{"totalTokens":20,"inputTokens":11,"cachedReadTokens":2,"cachedWriteTokens":3,"outputTokens":4}}}'
`, {mode:0o700})
  execFileSync('./evals', ['-cache',dir,'-acpx',adapter,'-out',out,'testdata/broken.txt'])
  browser = await chromium.launch({channel:'chrome'})
  const page = await browser.newPage({viewport:{width:390,height:844}})
  const errors = []
  page.on('pageerror', e=>errors.push(e.message))
  page.setDefaultTimeout(4000)
  await page.goto(new URL('./viewer.html', import.meta.url).href)
  await page.locator('input[type=file]').setInputFiles(out)
  await page.getByText(message,{exact:true}).first().waitFor()
  assert.equal(await page.locator('img').count(),0)
  assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth))
  await page.getByLabel('Severity').selectOption('P0')
  await page.getByText('No matching findings.').waitFor()
  await page.getByRole('button',{name:'Usage'}).click()
  await page.getByText('40',{exact:true}).waitFor()
  const totals=page.locator('.model')
  assert.deepEqual(await totals.locator('b').allTextContents(),['20','20'])
  const rows = await page.getByRole('row').all()
  assert.equal(rows.length,3)
  for (const row of rows.slice(1)) {
    const values = await row.getByRole('cell').allTextContents()
    assert.deepEqual(values.slice(3,8),['11','2','3','4','20'])
  }
  await page.getByText(/Provider costs cover 0 of 2 attempts/).waitFor()
  const partial = join(dir,'partial.json')
  const result = spawnSync('./evals',['-cache',dir,'-acpx',adapter,'-system','-batch','-max-calls','0','-out',partial,'testdata/broken.txt'])
  assert.equal(result.status,1)
  await page.locator('input[type=file]').setInputFiles(partial)
  await page.getByText(/Partial ·/).waitFor()
  await page.getByText(message,{exact:true}).first().waitFor()
  await page.getByRole('button',{name:'Coverage'}).click()
  const gaps=page.locator('.fold').filter({hasText:'Coverage gaps'})
  if(!await gaps.locator('p').first().isVisible())await gaps.locator('summary').click()
  await page.getByText(/pending reviews/).first().waitFor()
  const invalid=JSON.parse(readFileSync(out))
  Object.values(invalid.attempts[0].Models)[0].totalTokens='20'
  await page.locator('input[type=file]').setInputFiles({name:'invalid.json',mimeType:'application/json',buffer:Buffer.from(JSON.stringify(invalid))})
  await page.getByText(/Could not open invalid.json/).waitFor()
  await page.locator('input[type=file]').setInputFiles('package.json')
  await page.getByRole('alert').waitFor()
  await page.getByText('partial',{exact:true}).waitFor()
  const fixture=join(dir,'behavior.json')
  const config=join(dir,'scope.json')
  writeFileSync(config,JSON.stringify({flows:{release:['testdata/broken.txt','go.mod']},reviewFlow:'release',productQuestions:{release:'Should one passing check publish?'}}))
  const behaviorClaim={...findings[0],line:1,quote:'requires every required check',issue:'A partial pass can publish.',behavior:{promise:'All checks pass',counterexample:'One of two passes',tradeoff:'Optional checks can block release',decision:'Identify required checks'}}
  const event=f=>JSON.stringify({params:{update:{sessionUpdate:'agent_message_chunk',content:{text:JSON.stringify({findings:[f]})}}}})
  const verdict=event({...findings[0],severity:'P2',line:4,quote:'publish_success()',issue:'SUPPORTED A partial pass publishes.'})
  writeFileSync(adapter,`#!/bin/sh
prompt=$(cat)
case "$prompt" in
 *"Act as an independent challenger"*)
   case "$prompt" in
    *"Identify required checks"*) case "$*" in *" claude exec") ;; *) exit 1 ;; esac ;;
    *"A partial pass can publish."*) exit 1 ;;
   esac
   printf '%s\\n' '${verdict}' ;;
 *"Product behavior for release"*) printf '%s\\n' '${event(behaviorClaim)}' ;;
 *) printf '%s\\n' '${event({...findings[0],issue:'Ordinary review'})}' ;;
esac
printf '%s\\n' '{"result":{"stopReason":"end_turn","usage":{"totalTokens":20,"inputTokens":20}}}'
`)
  const run=spawnSync('./evals',['-cache',dir,'-acpx',adapter,'-config',config,'-out',fixture,'testdata/broken.txt','go.mod'])
  assert.equal(run.status,1)
  const report=JSON.parse(readFileSync(fixture,'utf8'))
  assert.equal(report.gaps.length,1)
  const claim=report.findings.find(f=>f.behavior)
  assert.deepEqual(claim.behavior,behaviorClaim.behavior)
  assert.match(claim.challenge.reviewer,/claude/)
  assert.match(claim.challenge.issue,/^SUPPORTED /)
  await page.locator('input[type=file]').setInputFiles(fixture)
  await page.getByText('Ordinary review',{exact:true}).first().waitFor()
  await page.getByLabel('Review group').selectOption(claim.group)
  assert.equal(await page.locator('article').count(),1)
  await page.getByLabel('Review group').selectOption('')
  const behavior=page.getByRole('button',{name:'Product behavior'})
  await behavior.click()
  assert.equal(await page.locator('article').count(),1)
  assert.equal(claim.originalSeverity,'P1')
  assert.equal(claim.severity,'P2')
  for(const rating of ['P1','P2']){
    await page.getByLabel('Severity').selectOption(rating)
    await page.getByText('P1 → P2',{exact:true}).waitFor()
  }
  await page.getByRole('button',{name:/Supported/}).click()
  await page.getByLabel('Search').fill('acceptance-missing')
  await page.getByText('No matching findings.').waitFor()
  await page.getByRole('button',{name:'Clear filters'}).click()
  await page.locator('article summary').click()
  for(const part of Object.values(claim.behavior))await page.getByText(part,{exact:true}).waitFor()
  await page.getByLabel('Severity').selectOption('P0')
  await page.getByText('No matching findings.').waitFor()
  assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth))
  await page.locator('input[type=file]').setInputFiles(out)
  await behavior.waitFor({state:'hidden'})
  assert.equal(await page.locator('article').count(),2)
  assert.deepEqual(errors,[])
} finally {
  await browser?.close()
  rmSync(dir,{recursive:true,force:true})
}
