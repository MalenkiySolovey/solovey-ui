import assert from 'node:assert/strict'
import { lstatSync, readFileSync } from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const root = fileURLToPath(new URL('../', import.meta.url))
export const updateChannelGenerationFile = 'config/identity/update-channel-generation'

export function releaseChannelSuffix(checkout = root, { historicalRecovery = false } = {}) {
  const filename = path.join(checkout, updateChannelGenerationFile)
  const item = lstatSync(filename, { throwIfNoEntry: false })
  // Only an interrupted publication of pre-generation source keeps its old tags.
  if (!item && historicalRecovery) return ''
  assert.ok(item?.isFile() && item.size <= 3, 'Missing or invalid update channel generation')
  assert.equal(readFileSync(filename, 'utf8').trim(), '2', 'Unsupported update channel generation')
  return '-v2'
}

export function releaseChannelTag(channel, checkout = root, options) {
  assert.ok(channel === 'main' || channel === 'beta', 'Unsupported signed release channel')
  return `channel-${channel}${releaseChannelSuffix(checkout, options)}`
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  try {
    const [, , channel, checkout, mode, ...extra] = process.argv
    assert.ok(checkout && (!mode || mode === '--historical-recovery') && extra.length === 0,
      'Usage: release-channel-route.mjs main|beta CHECKOUT [--historical-recovery]')
    console.log(releaseChannelTag(channel, checkout, { historicalRecovery: mode === '--historical-recovery' }))
  } catch (error) {
    console.error(error.message)
    process.exitCode = 1
  }
}
