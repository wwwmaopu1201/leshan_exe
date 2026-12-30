import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { runInNewContext } from 'node:vm'

// Exercise the Vue options with injected transport, without mounting ECharts.
function home(path, globals = {}) {
  const source = readFileSync(new URL(path, import.meta.url), 'utf8')
    .split('<script>')[1].split('</script>')[0]
    .replace(/^import .*$/gm, '').replace('export default {', 'const page = {')
  const page = runInNewContext(source + '\npage', globals)
  return { ...page.data(), ...page.methods, refreshCharts() {} }
}

test('client retains good panels and clears the warning after recovery', async () => {
  let failed = true
  const page = home('../src/views/Home.vue', {
    getDeviceList: async () => ({ code: 0, data: { list: [{ id: 1 }] } }),
    getDeviceGroups: async () => ({ code: 0, data: [] }),
    getHomeStats: async () => {
      if (failed) throw new Error('timeout')
      return { code: 0, data: { totalDevices: 44 } }
    }
  })
  page.homeStats.totalDevices = 43
  await page.fetchPageData()
  assert.equal(page.homeStats.totalDevices, 43)
  assert.equal(page.stale, '首页统计')
  assert.equal(page.deviceCatalog.length, 1)
  assert.equal(page.lastGood, '')
  failed = false
  await page.fetchPageData()
  assert.equal(page.homeStats.totalDevices, 44)
  assert.equal(page.stale, '')
  assert.ok(page.lastGood)
})

test('server prevents overlapping polls and retains previous stats on failure', async () => {
  const page = home('../../boer-lan-server/src/views/Home.vue')
  let requests = 0
  page.stats.deviceCount = 44
  page.$axios = { get: async url => {
    requests++
    if (url.endsWith('stats')) throw new Error('timeout')
    return { code: 0, data: [{ message: 'ok' }] }
  } }
  await Promise.all([page.reloadAll(), page.reloadAll()])
  assert.equal(requests, 2)
  assert.equal(page.stats.deviceCount, 44)
  assert.equal(page.debugLogs[0].message, 'ok')
  assert.equal(page.lastUpdatedAt, '')
  assert.equal(page.stale, '系统统计')
  assert.ok(page.retryAt > Date.now())
})

test('salary device selection with no records makes one request within the selected dates', async () => {
  const calls = []
  const page = home('../src/views/statistics/SalaryStats.vue', {
    DeviceTreePanel: {},
    getSalaryStats: async params => {
      calls.push(params)
      return { code: 0, data: { list: [] } }
    }
  })
  page.$nextTick = () => {}
  page.searchForm.dateRange = ['2026-12-01', '2026-12-30']
  page.searchForm.deviceFilter = { nodeType: 'device', deviceId: 29, label: '0504020' }
  page.tableData = [{ salary: 10 }]
  await page.fetchData()
  assert.equal(calls.length, 1)
  assert.equal(calls[0].deviceId, 29)
  assert.equal(calls[0].startDate, '2026-12-01')
  assert.equal(calls[0].endDate, '2026-12-30')
  assert.notEqual(calls[0].fallbackLatest, 1)
  assert.equal(page.tableData.length, 0)
  assert.equal(page.summaryData.totalSalary, 0)
  assert.deepEqual(page.searchForm.dateRange, ['2026-12-01', '2026-12-30'])
})

test('salary keeps the latest device when responses arrive out of order', async () => {
  const pending = []
  const page = home('../src/views/statistics/SalaryStats.vue', {
    DeviceTreePanel: {},
    getSalaryStats: () => new Promise(resolve => pending.push(resolve))
  })
  page.$nextTick = () => {}
  page.searchForm.deviceFilter = { nodeType: 'device', deviceId: 12 }
  const first = page.fetchData()
  page.searchForm.deviceFilter.deviceId = 29
  const second = page.fetchData()
  pending[1]({ code: 0, data: { list: [{ deviceId: 29 }], summary: { totalSalary: 36 } } })
  await second
  pending[0]({ code: 0, data: { list: [] } })
  await first
  assert.equal(page.tableData[0].deviceId, 29)
  assert.equal(page.summaryData.totalSalary, 36)
  assert.equal(page.loading, false)
})

test('dashboard deduplicates refresh, ignores a superseded response and keeps the last good scope on failure', async () => {
  const calls = []
  const page = home('../src/views/Dashboard.vue', {
    DeviceTreePanel: {}, AbortController,
    getDashboardData: (params, signal) => new Promise((resolve, reject) => calls.push({ signal, resolve, reject }))
  })
  page.$nextTick = () => {}
  const first = page.loadDashboardData({ deviceId: 1 })
  await page.loadDashboardData({ deviceId: 1 })
  assert.equal(calls.length, 1)
  const second = page.loadDashboardData({ deviceId: 2 })
  assert.ok(calls[0].signal.aborted)
  calls[1].resolve({ code: 0, data: { totalPieces: 321 } })
  await second
  calls[0].resolve({ code: 0, data: { totalPieces: 100 } })
  await first
  assert.equal(page.dashboardData.totalPieces, 321)
  const refresh = page.loadDashboardData({ deviceId: 2 })
  calls[2].reject(new Error('503'))
  await refresh
  assert.equal(page.dashboardData.totalPieces, 321)
  assert.ok(page.lastGood && page.dashboardWarning.includes(page.lastGood))
  const change = page.loadDashboardData({ deviceId: 3 })
  assert.equal(page.lastGood, '')
  calls[3].resolve({ code: 0, data: { totalPieces: 45 } })
  await change
  assert.equal(page.dashboardData.totalPieces, 45)
  assert.equal(page.dashboardWarning, '')
})
