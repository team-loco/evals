import assert from 'node:assert/strict'
import {execFileSync, spawnSync} from 'node:child_process'
import {mkdtempSync, rmSync, writeFileSync} from 'node:fs'
import {tmpdir} from 'node:os'
import {join} from 'node:path'
import {chromium} from 'playwright-core'

// Produce a real export through the CLI. Only the ACP response is synthetic.
const dir = mkdtempSync(join(tmpdir(), 'evals-browser-'))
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
  await page.getByText(/pending reviews/).first().waitFor()
  await page.locator('input[type=file]').setInputFiles('package.json')
  await page.getByRole('alert').waitFor()
  await page.getByText('partial.json',{exact:true}).waitFor()
  assert.deepEqual(errors,[])
} finally {
  await browser?.close()
  rmSync(dir,{recursive:true,force:true})
}
