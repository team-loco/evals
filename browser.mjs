// Measure trusted static builds without starting app servers or using a login.
import {createHash} from 'node:crypto'
import {readFile, realpath} from 'node:fs/promises'
import {extname, join, sep} from 'node:path'
import {chromium} from 'playwright-core'

const [before, after, selector, byteLimit, timeLimit] = process.argv.slice(2)
if (process.argv.length !== 7 || !selector.trim() ||
    [byteLimit,timeLimit].some(v => !Number.isFinite(Number(v)) || Number(v) <= 0)) {
  throw new Error('Expected baseline directory, candidate directory, ready selector, byte limit and millisecond limit')
}
const origin = 'https://fixture.invalid'
const types = {'.html':'text/html', '.js':'text/javascript', '.mjs':'text/javascript',
  '.css':'text/css', '.json':'application/json', '.svg':'image/svg+xml', '.wasm':'application/wasm'}

async function measure(browser, root) {
  const context = await browser.newContext({serviceWorkers:'block'})
  try {
    const page = await context.newPage()
    page.setDefaultTimeout(10000)
    const assets = new Set()
    const pending = new Set()
    let sampling = true
    let bytes = 0
    let failure
    page.on('pageerror', error => { failure ??= error })
    context.on('page', () => { failure ??= new Error('Unexpected popup') })
    await context.routeWebSocket('**/*', socket => {
      failure ??= new Error('Unexpected WebSocket')
      return socket.close()
    })
    async function serve(route) {
      try {
        const request = route.request()
        const url = new URL(request.url())
        if (url.origin !== origin) throw new Error('Blocked external request')
        if (request.isNavigationRequest() && request.frame() === page.mainFrame() && assets.size) {
          throw new Error('Expected a single document navigation')
        }
        if (request.method() !== 'GET') throw new Error('Expected static GET')
        const path = await realpath(join(root, decodeURIComponent(url.pathname)))
        if (!path.startsWith(root+sep)) throw new Error('Asset outside build directory')
        const body = await readFile(path)
        assets.add(JSON.stringify([url.pathname, createHash('sha256').update(body).digest('hex')]))
        if (request.resourceType() === 'script') bytes += body.length
        await route.fulfill({body, contentType:types[extname(path)] ?? 'application/octet-stream'})
      } catch (error) {
        failure ??= error
        await route.abort().catch(() => {})
      }
    }
    await context.route('**/*', route => {
      if (!sampling) return route.abort().catch(() => {})
      const work = serve(route)
      pending.add(work)
      return work.finally(() => pending.delete(work))
    })
    try {
      const start = performance.now()
      await page.goto(origin+'/index.html',{waitUntil:'commit'})
      await page.locator(selector).waitFor({state:'visible'})
      const ready = performance.now() - start
      await page.waitForTimeout(500)
      sampling = false
      await Promise.all(pending)
      if (failure) throw failure
      const digest = createHash('sha256').update(JSON.stringify([...assets].sort())).digest('hex')
      return {bytes, ready, digest}
    } catch (error) {
      throw failure ?? error
    }
  } finally {
    await context.close()
  }
}

const roots = {baseline:await realpath(before), candidate:await realpath(after)}
const browser = await chromium.launch({channel:'chrome'})
try {
  const digests = {baseline:[], candidate:[]}
  const bytes = {name:'startup scripts',metric:'uncompressed bytes',max:Number(byteLimit),baseline:[],candidate:[]}
  const time = {name:'startup readiness',metric:'ms',max:Number(timeLimit),baseline:[],candidate:[]}
  const order = Object.keys(roots)
  for (let i=0; i<3; i++) {
    for (const side of order) {
      const sample = await measure(browser,roots[side])
      digests[side].push(sample.digest)
      bytes[side].push(sample.bytes)
      time[side].push(sample.ready)
    }
    order.reverse()
  }
  const protocol = 'Chrome '+browser.version()+', cold contexts, alternating order, local static assets. '+
    'Ready selector '+JSON.stringify(selector)+'. External script body bytes through 500 ms after readiness. '+
    'Loaded asset SHA-256 per sample '+JSON.stringify(digests)
  bytes.protocol = time.protocol = protocol
  process.stdout.write(JSON.stringify({experiments:[bytes,time]})+'\n')
} finally {
  await browser.close()
}
