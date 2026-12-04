import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import test from 'node:test'

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')
const inputs = ['go.mod', 'go.sum', 'scripts/anytls-integration-provenance.mjs', 'deploy/dependencies/sing-anytls-integration.json',
  'scripts/core-source-provenance.mjs', 'scripts/source-references.mjs', '.github/solovey-sources.json']
function fixture(t) {
  const scratch = fs.mkdtempSync(path.join(os.tmpdir(), 'solovey-anytls-proof-test-'))
  for (const file of inputs) {
    fs.mkdirSync(path.dirname(path.join(scratch, file)), { recursive: true })
    fs.copyFileSync(path.join(root, file), path.join(scratch, file))
  }
  t.after(() => {
    const actual = fs.realpathSync(scratch)
    assert.equal(path.dirname(actual), fs.realpathSync(os.tmpdir()))
    assert.ok(path.basename(actual).startsWith('solovey-anytls-proof-test-'))
    fs.rmSync(actual, { recursive: true, force: true })
  })
  return scratch
}
function run(source, command = 'check') {
  return spawnSync(process.execPath, [path.join(source, 'scripts/anytls-integration-provenance.mjs'), command], { encoding: 'utf8' })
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
  assert.ok(buildInfo.stdout.includes(`anytls_source_commit=${manifest.replacement.commit}`))
  assert.ok(buildInfo.stdout.includes(`anytls_module_sum=${manifest.replacement.sum}`))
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
      fs.writeFileSync(mod, fs.readFileSync(mod, 'utf8').replace(manifest.replacement.module, 'github.com/other/sing-anytls'))
    }
    if (scenario === 'checksum') fs.writeFileSync(path.join(source, 'go.sum'), '')
    const result = run(source)
    assert.notEqual(result.status, 0)
    assert.match(result.stderr, /mismatch|differs|missing/)
  })
}
