const { test } = require('node:test')
const assert = require('node:assert/strict')
const { scan, ledgerPage, verifyWindow } = require('./dddai.cjs')
const row = (i) => ({
  request_id: 'r' + i,
  token_id: i === 1 ? 20 : 10,
  user_id: 7,
  type: 2,
  created_at: 100 + i,
  model_name: 'm',
  group: 'g',
  quota: '0.000000123456789123',
  prompt_tokens: 9,
  completion_tokens: 1,
  other:
    '{"cache_tokens":0,"private_field":"omit","group_ratio":0.230000000000000001}',
})
const rows = Array.from({ length: 104 }, (_, i) => row(i))
rows[2] = { ...rows[2], type: 5, quota: '0' }
function page(n) {
  return {
    page: n,
    page_size: 100,
    total: 104,
    items: rows.slice((n - 1) * 100, n * 100),
  }
}
test('reads true decimal quota, scoped rows and a terminal page', async () => {
  let calls = 0
  const res = await scan(
    (n) => {
      calls++
      return page(n)
    },
    10,
    100,
    400,
  )
  assert.equal(calls, 3)
  assert.equal(res.rows.length, 102)
  assert.equal(res.accountId, 7)
  assert.deepEqual(res.rows[0].other, {
    group_ratio: '0.230000000000000001',
    cache_tokens: 0,
  })
  assert.equal(
    ledgerPage(
      '{"success":true,"data":{"items":[{"quota":0.000000123456789123}]}}',
    ).items[0].quota,
    '0.000000123456789123',
  )
})
test('rejects stale pages, truncated counts, repeated identity, mixed account and undisclosed fees', async () => {
  for (const modify of [
    (p) => ({ ...p, page: 1 }),
    (p) => ({ ...p, total: 5 }),
    (p) => ({ ...p, items: [rows[0], ...p.items.slice(1)] }),
    (p) => ({ ...p, items: p.items.map((r) => ({ ...r, user_id: 8 })) }),
    (p) => ({ ...p, items: p.items.map((r) => ({ ...r, type: 5 })) }),
    (p) => ({ ...p, items: p.items.map((r) => ({ ...r, created_at: 99 })) }),
  ])
    await assert.rejects(() =>
      scan((n) => (n === 2 ? modify(page(n)) : page(n)), 10, 100, 400),
    )
})

test('checks a nonempty zero-total window against short independently filtered pages', async () => {
  const fetch = (n, start, end, size) => ({
    page: n,
    page_size: size,
    total: 0,
    items: rows
      .filter((r) => r.created_at >= start && r.created_at <= end)
      .slice((n - 1) * size, n * size),
  })
  const full = await scan(fetch, 10, 100, 400)
  assert.equal(full.declaredTotal, 0)
  assert.equal(full.total, 104)
  await verifyWindow(fetch, 10, 100, 400, full)
  for (const change of [
    (items) => items.filter((r) => r.request_id !== 'r1'),
    (items) =>
      items.map((r) =>
        r.request_id === 'r1' ? { ...r, quota: '0.000000123456789124' } : r,
      ),
    (items) =>
      items.map((r) =>
        r.request_id === 'r1' ? { ...r, completion_tokens: 9 } : r,
      ),
  ]) {
    await assert.rejects(() =>
      verifyWindow(
        (...args) => {
          const page = fetch(...args)
          return { ...page, items: change(page.items) }
        },
        10,
        100,
        400,
        full,
      ),
    )
  }
})
