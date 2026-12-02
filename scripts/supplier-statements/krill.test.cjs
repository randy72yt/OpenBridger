const test = require('node:test')
const assert = require('node:assert/strict')
const { scan, parseRow, parseTotals } = require('./krill.cjs')

test('retains visible precision and rejects missing money rather than recording zero', () => {
  assert.deepEqual(parseTotals('总请求数：54 费用：$12.4791'), {
    reported_count: 54,
    reported_total: '12.4791',
  })
  const cells = [
    '2026-11-30 20:32',
    'm',
    'g',
    'e',
    '5',
    '0.000061\nx0.13',
    '200',
  ]
  assert.equal(parseRow(cells, [0, 1, 2, 3, 4, 5, 6]).amount, '0.000061')
  cells[5] = '—'
  assert.throws(() => parseRow(cells, [0, 1, 2, 3, 4, 5, 6]))
  assert.throws(() => parseTotals('总请求数：54'))
})
test('collects every filtered page and keeps the amount separate from its rate', async () => {
  const { chromium } = require('playwright')
  const browser = await chromium.launch(
    process.env.OB_CHROME_EXECUTABLE
      ? { executablePath: process.env.OB_CHROME_EXECUTABLE }
      : {}
  )
  try {
    const page = await browser.newPage()
    await page.route('https://www.krill-code.com/app/logs', (r) =>
      r.fulfill({
        contentType: 'text/html; charset=utf-8',
        body: `
      <main><button>2026-11-24 ~ 2026-11-30</button><button>最近1周</button>
      <button id="key">全部 Key</button><div role="option" onclick="document.getElementById('key').textContent=this.textContent">prefix (test)</div>
      <button>搜索</button><p>总请求数：2</p><p>费用：$1.2500</p>
      <table><thead><tr>${['请求时间', '模型', '渠道', '接入点', 'Tokens', '费用', '状态'].map((h) => '<th>' + h + '</th>').join('')}</tr></thead>
      <tbody><tr><td>2026-11-30 20:00</td><td>m</td><td>g</td><td>e</td><td>5</td><td id="fee">0.04<br>x0.13</td><td>200</td></tr></tbody></table>
      <button onclick="document.getElementById('fee').textContent='0'">2</button></main>`,
      })
    )
    const result = await scan(page, 'prefix (test)')
    assert.deepEqual(
      result.rows.map((r) => r.amount),
      ['0.04', '0']
    )
    assert.equal(result.reported_total, '1.2500')
  } finally {
    await browser.close()
  }
})
