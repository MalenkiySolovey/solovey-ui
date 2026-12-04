import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import test from 'node:test'

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')
const inputs = ['go.mod', 'go.sum', 'scripts/ssm-integration-provenance.mjs', 'deploy/dependencies/sing-box-ssm-integration.json',
  'scripts/core-source-provenance.mjs', 'deploy/dependencies/sing-quic-integration.json',
  'scripts/source-references.mjs', '.github/solovey-sources.json']
function fixture(t) {
  const scratch = fs.mkdtempSync(path.join(os.tmpdir(), 'solovey-ssm-proof-test-'))
  for (const file of inputs) {
    fs.mkdirSync(path.dirname(path.join(scratch, file)), { recursive: true })
    fs.copyFileSync(path.join(root, file), path.join(scratch, file))
  }
  t.after(() => {
    const actual = fs.realpathSync(scratch)
    assert.equal(path.dirname(actual), fs.realpathSync(os.tmpdir()))
    assert.ok(path.basename(actual).startsWith('solovey-ssm-proof-test-'))
    fs.rmSync(actual, { recursive: true, force: true })
  })
  return scratch
}
function run(source, command = 'check') {
  return spawnSync(process.execPath, [path.join(source, 'scripts/ssm-integration-provenance.mjs'), command], { encoding: 'utf8' })
}

test('package metadata identifies the actual patched dependency', t => {
  const source = fixture(t)
  const result = run(source, 'manifest')
  assert.equal(result.status, 0, result.stderr)
  const manifest = JSON.parse(result.stdout)
  assert.equal(manifest.patched, true)
  assert.equal(manifest.officialByteIdentical, false)
  assert.equal(manifest.semanticBaseline.version, 'v1.14.2')
  const buildInfo = run(source, 'build-info')
  assert.equal(buildInfo.status, 0, buildInfo.stderr)
  assert.ok(buildInfo.stdout.includes(`ssm_source_commit=${manifest.replacement.commit}`))
  assert.ok(buildInfo.stdout.includes(`ssm_module_sum=${manifest.replacement.sum}`))
  assert.deepEqual(manifest.scopes, ['ssm-cache', 'naive-http3-lifecycle', 'websocket-path-early-data', 'guarded-stream-dispatch'])
  assert.equal(manifest.additionalIntegrations.guardedStream.scope, 'per-stream-post-route-pre-dispatch')
  assert.equal(manifest.additionalIntegrations.naiveHttp3.selectivePrincipalParentControl, false)
  assert.equal(manifest.additionalIntegrations.websocket.configuredMaximumEnforcedBeforeHandler, true)
  assert.ok(buildInfo.stdout.includes('naive_h3_parent_control=inbound-lifecycle-only'))
})

for (const scenario of ['Git series', 'module pin', 'checksum']) {
  test(`source provenance fails closed after ${scenario} tampering`, t => {
    const source = fixture(t)
    if (scenario === 'Git series') {
      const filename=path.join(source, inputs[3])
      const manifest=JSON.parse(fs.readFileSync(filename,'utf8'))
      manifest.patchSeries.patchedTree='0'.repeat(40)
      fs.writeFileSync(filename,JSON.stringify(manifest))
    }
    if (scenario === 'module pin') {
      const mod = path.join(source, 'go.mod')
      const manifest = JSON.parse(fs.readFileSync(path.join(source, inputs[3]), 'utf8'))
      fs.writeFileSync(mod, fs.readFileSync(mod, 'utf8').replace(manifest.replacement.module, 'github.com/other/sing-box'))
    }
    if (scenario === 'checksum') fs.writeFileSync(path.join(source, 'go.sum'), '')
    const result = run(source)
    assert.notEqual(result.status, 0)
    assert.match(result.stderr, /mismatch|differs|missing/)
  })
}

for (const scenario of ['companion pin', 'transport', 'selective capability', 'source inventory']) {
  test(`Naive integration provenance rejects ${scenario} tampering`, t => {
    const source = fixture(t)
    const manifestPath = path.join(source, inputs[3])
    const manifest = JSON.parse(fs.readFileSync(manifestPath, 'utf8'))
    const naive = manifest.additionalIntegrations.naiveHttp3
    if (scenario === 'companion pin') naive.companion.commit = '0'.repeat(40)
    if (scenario === 'transport') naive.transport.version = 'v0.61.0-unreviewed'
    if (scenario === 'selective capability') naive.selectivePrincipalParentControl = true
    if (scenario === 'source inventory') naive.files.pop()
    fs.writeFileSync(manifestPath, JSON.stringify(manifest))
    const result = run(source)
    assert.notEqual(result.status, 0)
    assert.match(result.stderr, /mismatch|differs/)
  })
}
