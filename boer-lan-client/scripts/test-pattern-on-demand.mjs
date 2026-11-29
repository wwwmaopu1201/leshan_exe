// Exercise the actual Vue page methods with deferred network responses.
import assert from 'node:assert/strict'
import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..')
for (const client of [true, false]) {
  const name = client ? 'boer-lan-client/src/views/file/PatternList.vue' : 'boer-lan-server/src/views/Patterns.vue'
  const source = fs.readFileSync(path.join(root, name), 'utf8').match(/<script>([\s\S]*?)<\/script>/)[1]
    .replace(/^import[\s\S]*?from\s+['"][^'"]+['"]\s*$/gm, '').replace('export default', 'return')
  const pending = []
  const post = deviceId => new Promise(resolve => pending.push({ deviceId, resolve }))
  const get = async deviceId => ({ code: 0, data: { list: [{ id: deviceId }], total: 1, lastUpdatedAt: '2026-11-29T01:02:03Z' } })
  const options = new Function('DeviceTreePanel', 'refreshDevicePatternFiles', 'getDevicePatternFiles', source)(
    {}, post, params => get(params.deviceId))
  const ctx = { ...options.data(), ...options.methods, canDevicePatterns: true,
    $refs: {}, $nextTick: cb => cb(), syncTableHeights() {}, $message: { error: assert.fail },
    $axios: { post: (url, body, config) => post(config.params.deviceId), get: (url, config) => get(config.params.deviceId) }
  }
  ctx.deviceOptions = [{ id: 7, name: 'A' }, { id: 8, name: 'B' }]
  ctx.selectedPatternDeviceIds = [7, 8]
  ctx.deviceFileQuery.deviceId = 7
  await ctx.fetchDeviceFileList()
  assert.equal(pending.length, 0, 'cache query must not read the device')
  const click = client ? ctx.handleDeviceNameClick : ctx.selectDeviceFiles
  const invoke = id => click.call(ctx, client ? { deviceId: id } : id)
  const first = invoke(7)
  await invoke(7)
  assert.equal(pending.length, 1, 'repeated click while pending must not duplicate request')
  const second = invoke(8)
  assert.deepEqual(pending.map(item => item.deviceId), [7, 8])
  pending[1].resolve({ code: 0 })
  await second
  assert.equal(ctx.deviceFileList[0].id, 8)
  pending[0].resolve({ code: 0 })
  await first
  assert.equal(ctx.deviceFileList[0].id, 8, 'late reply for A must not overwrite B')
  assert.ok(ctx.deviceFilesLastUpdatedAt)
  const repeat = invoke(8)
  assert.equal(pending.length, 3, 'clicking same device again after completion must refresh')
  pending[2].resolve({ code: 0 })
  await repeat
  assert.equal(ctx.deviceFileLoading, false)
  console.log(`PASS ${name}: cache queries, repeated clicks, request deduplication, device switching, timestamp`)
}
