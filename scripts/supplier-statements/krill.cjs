// Read the signed-in billing page using an isolated deployment profile.
const fs = require('node:fs/promises')
const path = require('node:path')

const url = 'https://www.krill-code.com/app/logs'
const numeric = /^[0-9]+(?:\.[0-9]+)?$/
function parseTotals(text) {
  const count = text.match(/总请求数[：:]\s*([\d,]+)/)
  const total = text.match(/费用[：:]\s*\$([\d,]+(?:\.\d+)?)/)
  if (!count || !total) throw Error('Missing statement summary')
  const reported_count = Number(count[1].replaceAll(',', ''))
  if (reported_count > 10000)
    throw Error('Statement exceeds supported window size')
  return { reported_count, reported_total: total[1].replaceAll(',', '') }
}
function parseRow(r, indexes) {
  const [time, model, group, endpoint, usage, fee, status] = indexes.map(
    (i) => r[i]
  )
  const amount = fee?.split(/\s+/)[0]
  if (!time || !model || !numeric.test(amount))
    throw Error('Missing time, model or precise amount')
  return { time, model, group, endpoint, usage, amount, status }
}
async function stable(page) {
  await page.waitForLoadState('networkidle', { timeout: 20000 })
  if (new URL(page.url()).origin !== new URL(url).origin)
    throw Error('Krill session requires login')
}

async function scan(page, keyLabel) {
  await page.goto(url)
  const main = page.getByRole('main')
  await main.getByRole('button', { name: /\d{4}-\d\d-\d\d.*~/ }).click()
  await page.getByRole('button', { name: '最近1周', exact: true }).click()
  await main.getByRole('button', { name: '全部 Key', exact: true }).click()
  await page.getByRole('option', { name: keyLabel, exact: true }).click()
  await main.getByRole('button', { name: '搜索', exact: true }).click()
  await stable(page)
  // The selected option includes both the public Key prefix and its display name.
  const buttons = await main.getByRole('button').allTextContents()
  const prefix = keyLabel.split(' ')[0]
  if (
    !buttons.some((s) => s.includes(prefix)) &&
    !buttons.some((s) =>
      s.includes(keyLabel.match(/\((.*)\)$/)?.[1] || keyLabel)
    )
  )
    throw Error('Key filter was not applied')
  const window =
    buttons.find((b) => /\d{4}-\d\d-\d\d.*~/.test(b)) ??
    '最近1周 · ' + new Date().toISOString().slice(0, 10)
  const text = await main.innerText()
  const { reported_count, reported_total } = parseTotals(text)
  const table = main.getByRole('table')
  const headers = await table.getByRole('columnheader').allTextContents()
  const indexes = [
    '请求时间',
    '模型',
    '渠道',
    '接入点',
    'Tokens',
    '费用',
    '状态',
  ].map((h) => headers.indexOf(h))
  if (indexes.includes(-1)) throw Error('Krill billing table layout changed')
  const rows = []
  const seenPages = new Set()
  for (let p = 1; rows.length < reported_count; p++) {
    if (p > 1) {
      await main.getByRole('button', { name: String(p), exact: true }).click()
      await stable(page)
    }
    const cells = await table
      .locator('tbody tr')
      .evaluateAll((rr) =>
        rr.map((r) =>
          Array.from(r.querySelectorAll('td'), (c) => c.innerText.trim())
        )
      )
    const hash = JSON.stringify(cells)
    if (!cells.length || seenPages.has(hash))
      throw Error('Statement pagination did not advance')
    seenPages.add(hash)
    for (const r of cells) {
      rows.push(parseRow(r, indexes))
    }
  }
  if (rows.length !== reported_count)
    throw Error('Statement count changed during pagination')
  return {
    source: 'krill_web',
    key_label: keyLabel,
    window,
    reported_count,
    reported_total,
    rows,
  }
}

async function main() {
  const [profile, channel, keyLabel, directory, mode] = process.argv.slice(2)
  if (
    !profile ||
    !/^[1-9]\d*$/.test(channel) ||
    !keyLabel ||
    !directory ||
    (mode && mode !== '--login')
  )
    throw Error(
      'Usage: node krill.cjs DEDICATED_PROFILE CHANNEL_ID "PREFIX (KEY NAME)" OUTPUT_DIR [--login]'
    )
  const { chromium } = require('playwright')
  const ctx = await chromium.launchPersistentContext(profile, {
    chromiumSandbox: true,
    headless: mode !== '--login',
    locale: 'zh-CN',
    args: [],
    ...(process.env.OB_CHROME_EXECUTABLE
      ? { executablePath: process.env.OB_CHROME_EXECUTABLE }
      : {}),
  })
  try {
    const page = await ctx.newPage()
    if (mode === '--login') {
      await page.goto(url)
      await page
        .getByRole('button', { name: '全部 Key', exact: true })
        .waitFor({ timeout: 300000 })
      return
    }
    const result = await scan(page, keyLabel)
    const verify = await scan(page, keyLabel)
    if (JSON.stringify(result) !== JSON.stringify(verify))
      throw Error('Statement changed during collection')
    const dest = path.join(directory, channel + '.json')
    const temp = dest + '.' + process.pid + '.tmp'
    await fs.writeFile(
      temp,
      JSON.stringify({ ...result, observed_at: Math.floor(Date.now() / 1000) }),
      { flag: 'wx', mode: 0o600 }
    )
    try {
      await fs.rename(temp, dest)
    } finally {
      await fs.rm(temp, { force: true })
    }
  } finally {
    await ctx.close()
  }
}
module.exports = { scan, parseRow, parseTotals }
if (require.main === module)
  main().catch((e) => {
    console.error(e.message)
    process.exitCode = 1
  })
